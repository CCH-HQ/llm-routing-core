// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"github.com/tidwall/gjson"
)

func geminiRequest(root gjson.Result, base string) []Block {
	var out []Block
	for _, prefix := range []string{"", "config."} {
		sys := root.Get(prefix + "systemInstruction")
		if !sys.Exists() {
			sys = root.Get(prefix + "system_instruction")
		}
		sysPath := at(base, prefix+"systemInstruction")
		if sys.Type == gjson.String {
			out = append(out, Block{Type: BlockSystem, Role: "system", Text: sys.Str, Path: sysPath})
		}
		each(sys.Get("parts"), func(i int, part gjson.Result) {
			out = append(out, Block{Type: BlockSystem, Role: "system", Text: part.Get("text").String(), Path: at(sysPath, "parts", i)})
		})
		each(root.Get(prefix+"tools"), func(i int, tool gjson.Result) {
			out = append(out, geminiTool(tool, at(base, prefix+"tools", i))...)
		})
	}
	contents := root.Get("contents")
	if contents.Type == gjson.String {
		out = append(out, Block{Type: BlockUserInput, Role: "user", Text: contents.Str, Path: at(base, "contents")})
	}
	each(contents, func(i int, content gjson.Result) {
		role := content.Get("role").String()
		if role == "" {
			role = "user"
		}
		each(content.Get("parts"), func(j int, part gjson.Result) {
			out = append(out, geminiPart(part, role, at(base, "contents", i, "parts", j))...)
		})
	})
	return out
}

func geminiTool(tool gjson.Result, path string) []Block {
	var out []Block
	decls := tool.Get("functionDeclarations")
	if !decls.Exists() {
		decls = tool.Get("function_declarations")
	}
	each(decls, func(k int, fn gjson.Result) {
		schema := fn.Get("parameters")
		if !schema.Exists() {
			schema = fn.Get("parametersJsonSchema")
		}
		out = append(out, Block{Type: BlockToolDefinition, Name: fn.Get("name").String(), Text: fn.Get("description").String(), Input: raw(schema), Path: at(path, "functionDeclarations", k)})
	})
	tool.ForEach(func(key, value gjson.Result) bool {
		name := key.String()
		if name == "functionDeclarations" || name == "function_declarations" {
			return true
		}
		out = append(out, Block{Type: BlockToolDefinition, Name: name, Input: raw(value), Meta: map[string]any{"toolType": name}, Path: at(path, name)})
		return true
	})
	return out
}

func geminiResponse(root gjson.Result, base string) []Block {
	var out []Block
	if errObj := root.Get("error"); errObj.IsObject() {
		return append(out, Block{Type: BlockError, Name: errObj.Get("status").String(), Text: errObj.Get("message").String(), Output: raw(errObj), Meta: map[string]any{"code": errObj.Get("code").Value()}, Path: at(base, "error")})
	}
	if blocked := root.Get("promptFeedback.blockReason"); blocked.Exists() {
		out = append(out, Block{Type: BlockRefusal, Role: "model", Text: blocked.String(), Output: raw(root.Get("promptFeedback")), Path: at(base, "promptFeedback")})
	}
	multi := len(root.Get("candidates").Array()) > 1
	each(root.Get("candidates"), func(i int, cand gjson.Result) {
		var blocks []Block
		role := cand.Get("content.role").String()
		if role == "" {
			role = "model"
		}
		each(cand.Get("content.parts"), func(j int, part gjson.Result) {
			blocks = append(blocks, geminiPart(part, role, at(base, "candidates", i, "content", "parts", j))...)
		})
		blocks = append(blocks, geminiGrounding(cand.Get("groundingMetadata"), at(base, "candidates", i, "groundingMetadata"))...)
		if citations := cand.Get("citationMetadata.citations"); citations.IsArray() {
			var sources []Source
			each(citations, func(_ int, c gjson.Result) {
				sources = append(sources, Source{URL: c.Get("uri").String(), Title: c.Get("title").String()})
			})
			if len(sources) > 0 {
				blocks = append(blocks, Block{Type: BlockCitation, Role: role, Sources: sources, Path: at(base, "candidates", i, "citationMetadata")})
			}
		}
		switch reason := cand.Get("finishReason").String(); reason {
		case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "IMAGE_SAFETY":
			blocks = append(blocks, Block{Type: BlockRefusal, Role: role, Text: reason, Output: raw(cand.Get("safetyRatings")), Path: at(base, "candidates", i, "finishReason")})
		}
		if multi {
			for k := range blocks {
				if blocks[k].Meta == nil {
					blocks[k].Meta = map[string]any{}
				}
				blocks[k].Meta["candidate"] = i
			}
		}
		out = append(out, blocks...)
	})
	return out
}

func geminiGrounding(meta gjson.Result, path string) []Block {
	if !meta.Exists() {
		return nil
	}
	var out []Block
	each(meta.Get("webSearchQueries"), func(k int, q gjson.Result) {
		out = append(out, Block{Type: BlockWebSearchCall, Role: "model", Query: q.String(), Path: at(path, "webSearchQueries", k)})
	})
	var sources []Source
	each(meta.Get("groundingChunks"), func(_ int, chunk gjson.Result) {
		web := chunk.Get("web")
		if !web.Exists() {
			web = chunk.Get("retrievedContext")
		}
		sources = append(sources, Source{URL: web.Get("uri").String(), Title: web.Get("title").String()})
	})
	if len(sources) > 0 {
		out = append(out, Block{Type: BlockWebSearchResult, Role: "model", Sources: sources, Output: raw(meta.Get("groundingSupports")), Path: at(path, "groundingChunks")})
	}
	return out
}

func geminiPart(part gjson.Result, role, path string) []Block {
	switch {
	case part.Get("text").Exists():
		if part.Get("thought").Bool() {
			return []Block{{Type: BlockThinking, Role: role, Text: part.Get("text").String(), Encrypted: part.Get("thoughtSignature").String() != "", Path: path}}
		}
		return []Block{{Type: roleText(role), Role: role, Text: part.Get("text").String(), Encrypted: part.Get("thoughtSignature").String() != "", Path: path}}
	case part.Get("functionCall").Exists():
		fc := part.Get("functionCall")
		return []Block{{Type: BlockToolCall, Role: role, ID: fc.Get("id").String(), Name: fc.Get("name").String(), Input: raw(fc.Get("args")), Encrypted: part.Get("thoughtSignature").String() != "", Path: path}}
	case part.Get("functionResponse").Exists():
		fr := part.Get("functionResponse")
		return []Block{{Type: BlockToolResult, Role: role, ID: fr.Get("id").String(), Name: fr.Get("name").String(), Output: raw(fr.Get("response")), Path: path}}
	case part.Get("inlineData").Exists():
		data := part.Get("inlineData")
		mime := data.Get("mimeType").String()
		return []Block{{Type: mediaBlockType(mime), Role: role, MediaType: mime, Meta: mediaMeta("", len(data.Get("data").String())), Path: path}}
	case part.Get("fileData").Exists():
		data := part.Get("fileData")
		mime := data.Get("mimeType").String()
		return []Block{{Type: mediaBlockType(mime), Role: role, MediaType: mime, Meta: mediaMeta(data.Get("fileUri").String(), 0), Path: path}}
	case part.Get("executableCode").Exists():
		code := part.Get("executableCode")
		return []Block{{Type: BlockToolCall, Role: role, Name: "code_execution", Text: code.Get("code").String(), Input: raw(code), Path: path}}
	case part.Get("codeExecutionResult").Exists():
		res := part.Get("codeExecutionResult")
		return []Block{{Type: BlockToolResult, Role: role, Name: "code_execution", Text: res.Get("output").String(), Output: raw(res), Path: path}}
	default:
		return []Block{{Type: BlockUnknown, Role: role, Output: raw(part), Path: path}}
	}
}
