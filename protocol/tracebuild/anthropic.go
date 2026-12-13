// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"encoding/json"
	"slices"

	"github.com/tidwall/gjson"
)

func anthropicRequest(root gjson.Result, base string) []Block {
	var out []Block
	system := root.Get("system")
	if system.Type == gjson.String && system.Str != "" {
		out = append(out, Block{Type: BlockSystem, Role: "system", Text: system.Str, Path: at(base, "system")})
	}
	each(system, func(i int, item gjson.Result) {
		out = append(out, withCacheControl([]Block{{Type: BlockSystem, Role: "system", Text: item.Get("text").String(), Path: at(base, "system", i)}}, item)...)
	})
	each(root.Get("tools"), func(i int, tool gjson.Result) {
		block := Block{Type: BlockToolDefinition, Name: tool.Get("name").String(), Text: tool.Get("description").String(), Input: raw(tool.Get("input_schema")), Output: raw(tool), Path: at(base, "tools", i)}
		if typ := tool.Get("type").String(); typ != "" && typ != "custom" {
			block.Meta = map[string]any{"toolType": typ}
		}
		out = append(out, withCacheControl([]Block{block}, tool)...)
	})
	each(root.Get("messages"), func(i int, msg gjson.Result) {
		role := msg.Get("role").String()
		content := msg.Get("content")
		if fields := objectFields(msg, "role", "content"); len(fields) > 0 || emptyArray(content) {
			out = append(out, Block{Type: BlockMessageFields, Role: role, Meta: fields, Path: at(base, "messages", i)})
		}
		if content.Type == gjson.String {
			out = append(out, Block{Type: roleText(role), Role: role, Text: content.Str, Path: at(base, "messages", i, "content")})
			return
		}
		each(content, func(j int, part gjson.Result) {
			out = append(out, anthropicPart(part, role, at(base, "messages", i, "content", j))...)
		})
	})
	return out
}

func anthropicResponse(root gjson.Result, base string) []Block {
	var out []Block
	each(root.Get("content"), func(j int, part gjson.Result) {
		out = append(out, anthropicPart(part, "assistant", at(base, "content", j))...)
	})
	if fields := objectFields(root, "content", "type", "role", "error"); len(fields) > 0 {
		out = append(out, Block{Type: BlockResponseFields, Role: "assistant", Meta: fields, Path: base})
	}
	if root.Get("stop_reason").String() == "refusal" {
		details := root.Get("stop_details")
		out = append(out, Block{Type: BlockRefusal, Role: "assistant", Name: details.Get("category").String(), Text: details.Get("explanation").String(), Path: at(base, "stop_reason")})
	}
	if errObj := root.Get("error"); present(errObj) {
		out = append(out, Block{Type: BlockError, Text: errObj.Get("message").String(), Name: errObj.Get("type").String(), Output: raw(errObj), Path: at(base, "error")})
	}
	return out
}

func objectFields(obj gjson.Result, skip ...string) map[string]any {
	fields := map[string]any{}
	if !obj.IsObject() {
		return fields
	}
	obj.ForEach(func(key, value gjson.Result) bool {
		if name := key.String(); !slices.Contains(skip, name) {
			fields[name] = json.RawMessage(value.Raw)
		}
		return true
	})
	return fields
}

func emptyArray(v gjson.Result) bool {
	if !v.IsArray() {
		return false
	}
	empty := true
	v.ForEach(func(_, _ gjson.Result) bool {
		empty = false
		return false
	})
	return empty
}

func withCacheControl(blocks []Block, item gjson.Result) []Block {
	cacheControl := item.Get("cache_control")
	if len(blocks) == 0 || !present(cacheControl) {
		return blocks
	}
	if blocks[0].Meta == nil {
		blocks[0].Meta = map[string]any{}
	}
	blocks[0].Meta["cacheControl"] = json.RawMessage(cacheControl.Raw)
	return blocks
}

func anthropicPart(part gjson.Result, role, path string) []Block {
	return withCacheControl(anthropicPartBlocks(part, role, path), part)
}

func anthropicPartBlocks(part gjson.Result, role, path string) []Block {
	typ := part.Get("type").String()
	switch typ {
	case "text":
		blocks := []Block{{Type: roleText(role), Role: role, Text: part.Get("text").String(), Path: path}}
		if citations := part.Get("citations"); citations.IsArray() && len(citations.Array()) > 0 {
			blocks = append(blocks, Block{Type: BlockCitation, Role: role, Sources: anthropicCitationSources(citations), Path: at(path, "citations")})
		}
		return blocks
	case "image", "document":
		source := part.Get("source")
		mime := source.Get("media_type").String()
		blockType := BlockFile
		if typ == "image" {
			blockType = BlockImage
		}
		meta := mediaMeta(source.Get("url").String(), len(source.Get("data").String()))
		meta["sourceType"] = source.Get("type").String()
		return []Block{{Type: blockType, Role: role, MediaType: mime, Name: part.Get("title").String(), Meta: meta, Path: path}}
	case "tool_use":
		return []Block{{Type: BlockToolCall, Role: role, ID: part.Get("id").String(), Name: part.Get("name").String(), Input: raw(part.Get("input")), Path: path}}
	case "mcp_tool_use":
		return []Block{{Type: BlockToolCall, Role: role, ID: part.Get("id").String(), Name: part.Get("name").String(), Input: raw(part.Get("input")), Meta: map[string]any{"partType": typ, "serverName": part.Get("server_name").String()}, Path: path}}
	case "tool_result":
		block := Block{Type: BlockToolResult, Role: role, ID: part.Get("tool_use_id").String(), Text: textOf(part.Get("content")), Output: raw(part.Get("content")), Path: path}
		if part.Get("is_error").Bool() {
			block.Meta = map[string]any{"isError": true}
		}
		return []Block{block}
	case "thinking":
		return []Block{{Type: BlockThinking, Role: role, Text: part.Get("thinking").String(), Encrypted: part.Get("signature").String() != "", Path: path}}
	case "redacted_thinking":
		return []Block{{Type: BlockThinking, Role: role, Redacted: true, Encrypted: true, Meta: map[string]any{"dataBytes": len(part.Get("data").String())}, Path: path}}
	case "server_tool_use":
		input := part.Get("input")
		name := part.Get("name").String()
		block := Block{Type: BlockToolCall, Role: role, ID: part.Get("id").String(), Name: name, Input: raw(input), Meta: map[string]any{"partType": typ}, Path: path}
		if name == "web_search" || name == "web_fetch" {
			block.Type = BlockWebSearchCall
			block.Query = input.Get("query").String()
			if block.Query == "" {
				block.Query = input.Get("url").String()
			}
		}
		return []Block{block}
	case "web_search_tool_result", "web_fetch_tool_result":
		content := part.Get("content")
		block := Block{Type: BlockWebSearchResult, Role: role, ID: part.Get("tool_use_id").String(), Output: raw(content), Path: path}
		if content.IsObject() && content.Get("error_code").Exists() {
			block.Type = BlockError
			block.Text = content.Get("error_code").String()
			return []Block{block}
		}
		each(content, func(_ int, item gjson.Result) {
			block.Sources = append(block.Sources, Source{URL: item.Get("url").String(), Title: item.Get("title").String()})
		})
		if content.IsObject() {
			block.Sources = append(block.Sources, Source{URL: content.Get("url").String(), Title: content.Get("content.title").String()})
		}
		return []Block{block}
	case "search_result":
		return []Block{{Type: BlockCitation, Role: role, Sources: []Source{{URL: part.Get("source").String(), Title: part.Get("title").String(), Text: textOf(part.Get("content"))}}, Path: path}}
	default:
		if typ == "" && part.Type == gjson.String {
			return []Block{{Type: roleText(role), Role: role, Text: part.Str, Path: path}}
		}
		if typ != "" && part.Get("tool_use_id").Exists() {
			return []Block{{Type: BlockToolResult, Role: role, ID: part.Get("tool_use_id").String(), Output: raw(part.Get("content")), Meta: map[string]any{"partType": typ}, Path: path}}
		}
		return []Block{{Type: BlockUnknown, Role: role, Output: raw(part), Meta: map[string]any{"partType": typ}, Path: path}}
	}
}

func anthropicCitationSources(citations gjson.Result) []Source {
	var out []Source
	each(citations, func(_ int, c gjson.Result) {
		src := Source{URL: c.Get("url").String(), Title: c.Get("title").String(), Text: c.Get("cited_text").String()}
		if src.Title == "" {
			src.Title = c.Get("document_title").String()
		}
		out = append(out, src)
	})
	return out
}
