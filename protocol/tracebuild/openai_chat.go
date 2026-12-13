// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"encoding/json"

	"github.com/tidwall/gjson"
)

func openAIChatRequest(root gjson.Result, base string) []Block {
	var out []Block
	each(root.Get("tools"), func(i int, tool gjson.Result) {
		fn := tool.Get("function")
		block := Block{Type: BlockToolDefinition, Name: fn.Get("name").String(), Text: fn.Get("description").String(), Input: raw(fn.Get("parameters")), Path: at(base, "tools", i)}
		if typ := tool.Get("type").String(); typ != "function" {
			block.Name = typ
			block.Meta = map[string]any{"toolType": typ}
			block.Input = raw(tool)
		}
		out = append(out, block)
	})
	if opts := root.Get("web_search_options"); opts.Exists() {
		out = append(out, Block{Type: BlockToolDefinition, Name: "web_search", Input: raw(opts), Meta: map[string]any{"toolType": "web_search_options"}, Path: at(base, "web_search_options")})
	}
	each(root.Get("messages"), func(i int, msg gjson.Result) {
		out = append(out, openAIChatMessage(msg, at(base, "messages", i))...)
	})
	return out
}

func openAIChatResponse(root gjson.Result, base string) []Block {
	var out []Block
	if errObj := root.Get("error"); present(errObj) {
		out = append(out, openAIError(errObj, at(base, "error")))
	}
	each(root.Get("choices"), func(i int, choice gjson.Result) {
		blocks := openAIChatMessage(choice.Get("message"), at(base, "choices", i, "message"))
		if len(root.Get("choices").Array()) > 1 {
			for k := range blocks {
				if blocks[k].Meta == nil {
					blocks[k].Meta = map[string]any{}
				}
				blocks[k].Meta["choice"] = i
			}
		}
		out = append(out, blocks...)
	})
	return out
}

func openAIChatMessage(msg gjson.Result, path string) []Block {
	var out []Block
	role := msg.Get("role").String()
	if role == "" {
		role = "assistant"
	}
	if role == "tool" {
		return []Block{{Type: BlockToolResult, Role: role, ID: msg.Get("tool_call_id").String(), Text: textOf(msg.Get("content")), Output: raw(msg.Get("content")), Path: path}}
	}
	for _, key := range []string{"reasoning_content", "reasoning"} {
		if r := msg.Get(key); r.Type == gjson.String && r.Str != "" {
			out = append(out, Block{Type: BlockThinking, Role: role, Text: r.Str, Path: at(path, key)})
		}
	}
	content := msg.Get("content")
	if content.Type == gjson.String {
		if content.Str != "" {
			out = append(out, Block{Type: roleText(role), Role: role, Text: content.Str, Path: at(path, "content")})
		}
	}
	each(content, func(j int, part gjson.Result) {
		p := at(path, "content", j)
		switch part.Get("type").String() {
		case "text":
			out = append(out, Block{Type: roleText(role), Role: role, Text: part.Get("text").String(), Path: p})
		case "image_url":

			url := part.Get("image_url.url").String()
			if direct := part.Get("image_url"); direct.Type == gjson.String {
				url = direct.Str
			}
			mime, _, _ := dataURLMedia(url)
			out = append(out, Block{Type: BlockImage, Role: role, MediaType: mime, Meta: mediaMeta(url, 0), Path: p})
		case "input_audio":
			out = append(out, Block{Type: BlockAudio, Role: role, MediaType: "audio/" + part.Get("input_audio.format").String(), Meta: mediaMeta("", len(part.Get("input_audio.data").String())), Path: p})
		case "file":
			out = append(out, Block{Type: BlockFile, Role: role, Name: part.Get("file.filename").String(), ID: part.Get("file.file_id").String(), Meta: mediaMeta(part.Get("file.file_data").String(), 0), Path: p})
		case "refusal":
			out = append(out, Block{Type: BlockRefusal, Role: role, Text: part.Get("refusal").String(), Path: p})
		default:
			out = append(out, Block{Type: BlockUnknown, Role: role, Output: raw(part), Meta: map[string]any{"partType": part.Get("type").String()}, Path: p})
		}
	})
	if refusal := msg.Get("refusal"); refusal.Type == gjson.String && refusal.Str != "" {
		out = append(out, Block{Type: BlockRefusal, Role: role, Text: refusal.Str, Path: at(path, "refusal")})
	}
	if audio := msg.Get("audio"); audio.IsObject() {
		out = append(out, Block{Type: BlockAudio, Role: role, ID: audio.Get("id").String(), Text: audio.Get("transcript").String(), Meta: mediaMeta("", len(audio.Get("data").String())), Path: at(path, "audio")})
	}
	each(msg.Get("tool_calls"), func(k int, call gjson.Result) {
		fn := call.Get("function")
		out = append(out, Block{Type: BlockToolCall, Role: role, ID: call.Get("id").String(), Name: fn.Get("name").String(), Input: argumentsJSON(fn.Get("arguments")), Path: at(path, "tool_calls", k)})
	})
	if fc := msg.Get("function_call"); fc.IsObject() {
		out = append(out, Block{Type: BlockToolCall, Role: role, Name: fc.Get("name").String(), Input: argumentsJSON(fc.Get("arguments")), Path: at(path, "function_call")})
	}
	if annotations := msg.Get("annotations"); annotations.IsArray() && len(annotations.Array()) > 0 {
		var sources []Source
		each(annotations, func(_ int, a gjson.Result) {
			sources = append(sources, Source{URL: a.Get("url_citation.url").String(), Title: a.Get("url_citation.title").String()})
		})
		out = append(out, Block{Type: BlockCitation, Role: role, Sources: sources, Path: at(path, "annotations")})
	}
	return out
}

func argumentsJSON(args gjson.Result) json.RawMessage {
	if args.Type == gjson.String {
		if gjson.Valid(args.Str) {
			return json.RawMessage(args.Str)
		}
		return json.RawMessage(args.Raw)
	}
	return raw(args)
}

func openAIError(errObj gjson.Result, path string) Block {
	if errObj.Type == gjson.String {
		return Block{Type: BlockError, Text: errObj.Str, Path: path}
	}
	return Block{Type: BlockError, Name: errObj.Get("type").String(), Text: errObj.Get("message").String(), Output: raw(errObj), Meta: map[string]any{"code": errObj.Get("code").Value()}, Path: path}
}
