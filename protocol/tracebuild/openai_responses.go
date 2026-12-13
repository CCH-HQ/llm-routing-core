// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"strings"

	"github.com/tidwall/gjson"
)

func openAIResponsesRequest(root gjson.Result, base string) []Block {
	var out []Block
	if ins := root.Get("instructions"); ins.Type == gjson.String && ins.Str != "" {
		out = append(out, Block{Type: BlockSystem, Role: "system", Text: ins.Str, Path: at(base, "instructions")})
	}
	each(root.Get("tools"), func(i int, tool gjson.Result) {
		typ := tool.Get("type").String()
		if typ == "namespace" {
			out = append(out, responsesToolDefinitions(tool, at(base, "tools", i), "tools", nil)...)
			return
		}
		block := Block{Type: BlockToolDefinition, Name: tool.Get("name").String(), Text: tool.Get("description").String(), Input: raw(tool.Get("parameters")), Path: at(base, "tools", i)}
		if typ != "function" {

			if block.Name == "" {
				block.Name = typ
			}
			block.Input = raw(tool)
			block.Meta = map[string]any{"toolType": typ}
		}
		out = append(out, block)
	})
	input := root.Get("input")
	inputKey := "input"

	if !input.Exists() && root.Get("messages").IsArray() {
		input = root.Get("messages")
		inputKey = "messages"
	}
	if input.Type == gjson.String {
		out = append(out, Block{Type: BlockUserInput, Role: "user", Text: input.Str, Path: at(base, "input")})
	}
	each(input, func(i int, item gjson.Result) {
		out = append(out, responsesItem(item, at(base, inputKey, i), "request")...)
	})
	return out
}

func openAIResponsesResponse(root gjson.Result, base string) []Block {
	var out []Block
	resp := root
	if r := root.Get("response"); r.IsObject() && !root.Get("output").Exists() {
		resp = r
		base = at(base, "response")
	}
	each(resp.Get("output"), func(i int, item gjson.Result) {
		out = append(out, responsesItem(item, at(base, "output", i), "response")...)
	})
	if errObj := resp.Get("error"); errObj.IsObject() {
		out = append(out, openAIError(errObj, at(base, "error")))
	}
	if reason := resp.Get("incomplete_details.reason"); reason.Exists() {
		out = append(out, Block{Type: BlockError, Name: "incomplete", Text: reason.String(), Path: at(base, "incomplete_details")})
	}
	return out
}

func responsesToolDefinitions(tool gjson.Result, path, source string, namespace *gjson.Result) []Block {
	typ := tool.Get("type").String()
	if typ == "namespace" {
		var out []Block
		each(tool.Get("tools"), func(k int, child gjson.Result) {
			out = append(out, responsesToolDefinitions(child, at(path, "tools", k), source, &tool)...)
		})
		return out
	}
	meta := map[string]any{"source": source}
	if typ != "function" {
		meta["toolType"] = typ
	}
	if namespace != nil {
		meta["namespace"] = namespace.Get("name").String()
		meta["namespaceDescription"] = namespace.Get("description").String()
	}
	block := Block{Type: BlockToolDefinition, Name: tool.Get("name").String(), Text: tool.Get("description").String(), Meta: meta, Path: path}
	switch typ {
	case "function":
		block.Input = raw(tool.Get("parameters"))
	case "custom":
		block.Input = raw(tool.Get("format"))
	default:
		block.Input = raw(tool)
	}
	if block.Name == "" {
		block.Name = typ
	}
	return []Block{block}
}

func responsesWirePath(path string) string {
	_, rest, _ := strings.Cut(path, ".")
	return "$." + rest
}

func responsesProviderItem(item gjson.Result, typ, path, direction string) []Block {
	fields := itemProviderFields(direction, typ, item, responsesWirePath(path))
	id := item.Get("id").String()
	switch typ {
	case "additional_tools":
		var names []string
		var defs []Block
		each(item.Get("tools"), func(k int, tool gjson.Result) {
			for _, def := range responsesToolDefinitions(tool, at(path, "tools", k), "additional_tools", nil) {
				names = append(names, qualifiedToolName(def))
				defs = append(defs, def)
			}
		})
		marker := Block{Type: BlockToolAddition, Role: item.Get("role").String(), ID: id, Meta: map[string]any{"toolCount": len(names), "tools": names}, Path: path, ProviderFields: fields}
		return append([]Block{marker}, defs...)
	case "agent_message":
		var texts []string
		encryptedParts, imageParts := 0, 0
		each(item.Get("content"), func(_ int, part gjson.Result) {
			switch part.Get("type").String() {
			case "input_text":
				texts = append(texts, part.Get("text").String())
			case "input_image":
				imageParts++
			case "encrypted_content":
				encryptedParts++
			}
		})
		meta := map[string]any{
			"author":         item.Get("author").String(),
			"recipient":      item.Get("recipient").String(),
			"encryptedParts": encryptedParts,
			"imageParts":     imageParts,
		}
		if name := item.Get("agent.agent_name").String(); name != "" {
			meta["agentName"] = name
		}
		return []Block{{Type: BlockAgentMessage, Role: "agent", ID: id, Name: item.Get("author").String(), Text: strings.Join(texts, "\n"), Encrypted: encryptedParts > 0, Meta: meta, Path: path, ProviderFields: fields}}
	case "compaction":
		meta := map[string]any{"encryptedBytes": len(item.Get("encrypted_content").String())}
		if by := item.Get("created_by").String(); by != "" {
			meta["createdBy"] = by
		}
		return []Block{{Type: BlockCompaction, Role: "assistant", ID: id, Encrypted: true, Meta: meta, Path: path, ProviderFields: fields}}
	default:
		return []Block{{Type: BlockCompactionTrigger, Role: "user", Path: path, ProviderFields: fields}}
	}
}

func qualifiedToolName(def Block) string {
	if ns, ok := def.Meta["namespace"].(string); ok && ns != "" {
		return ns + "." + def.Name
	}
	return def.Name
}

func responsesItem(item gjson.Result, path, direction string) []Block {
	typ := item.Get("type").String()
	role := item.Get("role").String()
	if typ == "" && role != "" {
		typ = "message"
	}
	switch typ {
	case "additional_tools", "agent_message", "compaction", "compaction_trigger":
		return responsesProviderItem(item, typ, path, direction)
	default:
		blocks := responsesStandardItem(item, typ, role, path)

		fields := itemProviderFields(direction, typ, item, responsesWirePath(path))
		if len(fields) > 0 && len(blocks) > 0 {
			blocks[0].ProviderFields = fields
		}
		return blocks
	}
}

func responsesStandardItem(item gjson.Result, typ, role, path string) []Block {
	switch typ {
	case "message":
		content := item.Get("content")
		if content.Type == gjson.String {
			return []Block{{Type: roleText(role), Role: role, Text: content.Str, Path: at(path, "content")}}
		}
		var out []Block
		each(content, func(j int, part gjson.Result) {
			out = append(out, responsesContentPart(part, role, at(path, "content", j))...)
		})
		return out
	case "reasoning":
		var out []Block
		encrypted := item.Get("encrypted_content").String() != ""
		each(item.Get("summary"), func(j int, s gjson.Result) {
			out = append(out, Block{Type: BlockThinking, Role: "assistant", ID: item.Get("id").String(), Text: s.Get("text").String(), Encrypted: encrypted, Meta: map[string]any{"summary": true}, Path: at(path, "summary", j)})
		})
		each(item.Get("content"), func(j int, s gjson.Result) {
			out = append(out, Block{Type: BlockThinking, Role: "assistant", ID: item.Get("id").String(), Text: s.Get("text").String(), Encrypted: encrypted, Path: at(path, "content", j)})
		})
		if len(out) == 0 {
			out = append(out, Block{Type: BlockThinking, Role: "assistant", ID: item.Get("id").String(), Redacted: true, Encrypted: encrypted, Path: path})
		}
		return out
	case "function_call", "custom_tool_call":
		input := argumentsJSON(item.Get("arguments"))
		if typ == "custom_tool_call" {
			input = raw(item.Get("input"))
		}
		block := Block{Type: BlockToolCall, Role: "assistant", ID: item.Get("call_id").String(), Name: item.Get("name").String(), Input: input, Path: path}

		if ns := item.Get("namespace").String(); ns != "" {
			block.Meta = map[string]any{"namespace": ns}
		}
		return []Block{block}
	case "function_call_output", "custom_tool_call_output":
		output := item.Get("output")
		return []Block{{Type: BlockToolResult, Role: "tool", ID: item.Get("call_id").String(), Text: textOf(output), Output: raw(output), Path: path}}
	case "web_search_call":
		action := item.Get("action")
		block := Block{Type: BlockWebSearchCall, Role: "assistant", ID: item.Get("id").String(), Query: action.Get("query").String(), Input: raw(action), Meta: map[string]any{"status": item.Get("status").String(), "action": action.Get("type").String()}, Path: path}
		if block.Query == "" {
			block.Query = action.Get("url").String()
		}
		out := []Block{block}
		if sources := action.Get("sources"); sources.IsArray() && len(sources.Array()) > 0 {
			var list []Source
			each(sources, func(_ int, s gjson.Result) {
				list = append(list, Source{URL: s.Get("url").String(), Title: s.Get("title").String()})
			})
			out = append(out, Block{Type: BlockWebSearchResult, Role: "assistant", ID: item.Get("id").String(), Sources: list, Path: at(path, "action", "sources")})
		}
		return out
	case "image_generation_call":
		return []Block{{Type: BlockImage, Role: "assistant", ID: item.Get("id").String(), Text: item.Get("revised_prompt").String(), Meta: map[string]any{"status": item.Get("status").String(), "base64Bytes": len(item.Get("result").String())}, Path: path}}
	case "file_search_call", "code_interpreter_call", "computer_call", "local_shell_call", "mcp_call", "shell_call", "apply_patch_call":
		return []Block{{Type: BlockToolCall, Role: "assistant", ID: item.Get("id").String(), Name: typ, Input: raw(item), Meta: map[string]any{"status": item.Get("status").String()}, Path: path}}
	case "computer_call_output", "local_shell_call_output", "mcp_call_output", "shell_call_output", "apply_patch_call_output":
		return []Block{{Type: BlockToolResult, Role: "tool", ID: item.Get("call_id").String(), Name: typ, Output: raw(item.Get("output")), Path: path}}
	default:
		return []Block{{Type: BlockUnknown, Role: role, Output: raw(item), Meta: map[string]any{"itemType": typ}, Path: path}}
	}
}

func responsesContentPart(part gjson.Result, role, path string) []Block {
	switch typ := part.Get("type").String(); typ {
	case "input_text", "output_text", "text", "summary_text":
		blocks := []Block{{Type: roleText(role), Role: role, Text: part.Get("text").String(), Path: path}}
		if annotations := part.Get("annotations"); annotations.IsArray() && len(annotations.Array()) > 0 {
			var sources []Source
			each(annotations, func(_ int, a gjson.Result) {
				sources = append(sources, Source{URL: a.Get("url").String(), Title: a.Get("title").String(), Text: a.Get("filename").String()})
			})
			blocks = append(blocks, Block{Type: BlockCitation, Role: role, Sources: sources, Path: at(path, "annotations")})
		}
		return blocks
	case "refusal":
		return []Block{{Type: BlockRefusal, Role: role, Text: part.Get("refusal").String(), Path: path}}
	case "input_image":
		url := part.Get("image_url").String()
		mime, _, _ := dataURLMedia(url)
		meta := mediaMeta(url, 0)
		if id := part.Get("file_id").String(); id != "" {
			meta["fileId"] = id
		}
		return []Block{{Type: BlockImage, Role: role, MediaType: mime, Meta: meta, Path: path}}
	case "input_file":
		return []Block{{Type: BlockFile, Role: role, Name: part.Get("filename").String(), ID: part.Get("file_id").String(), Meta: mediaMeta(part.Get("file_data").String(), 0), Path: path}}
	case "input_audio":
		return []Block{{Type: BlockAudio, Role: role, MediaType: "audio/" + part.Get("input_audio.format").String(), Meta: mediaMeta("", len(part.Get("input_audio.data").String())), Path: path}}
	default:
		return []Block{{Type: BlockUnknown, Role: role, Output: raw(part), Meta: map[string]any{"partType": typ}, Path: path}}
	}
}
