// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"strings"

	"github.com/tidwall/gjson"

	googleinteractions "github.com/CCH-HQ/llm-routing-core/convert/google_interactions"
)

func interactionsUsage(t *Trace, root gjson.Result) {
	usage, _ := googleinteractions.UsageOf(root.Get("usage"))
	value := func(p *int64) int64 {
		if p == nil {
			return 0
		}
		return *p
	}
	in, out := value(usage.InputTokens.Total), value(usage.OutputTokens.Total)
	if in == 0 && out == 0 {
		return
	}
	total := root.Get("usage.total_tokens").Int()
	if total == 0 {
		total = in + out
	}
	t.Usage = &Usage{
		InputTokens:     in,
		OutputTokens:    out,
		TotalTokens:     total,
		ReasoningTokens: value(usage.OutputTokens.Reasoning),
		CacheReadTokens: value(usage.InputTokens.CacheRead),
	}
}

var (
	interactionsBuiltinCalls = map[string]bool{
		"google_search_call": true, "code_execution_call": true, "url_context_call": true,
		"file_search_call": true, "google_maps_call": true, "mcp_server_tool_call": true,
	}
	interactionsBuiltinResults = map[string]bool{
		"google_search_result": true, "code_execution_result": true, "url_context_result": true,
		"file_search_result": true, "google_maps_result": true, "mcp_server_tool_result": true,
	}
)

func interactionsRequest(root gjson.Result, base string) []Block {
	var out []Block
	if sys := root.Get("system_instruction"); sys.Type == gjson.String {
		out = append(out, Block{Type: BlockSystem, Role: "system", Text: sys.Str, Path: at(base, "system_instruction")})
	}
	each(root.Get("tools"), func(i int, tool gjson.Result) {
		path := at(base, "tools", i)
		typ := tool.Get("type").String()
		if typ == "function" {
			out = append(out, Block{Type: BlockToolDefinition, Name: tool.Get("name").String(), Text: tool.Get("description").String(), Input: raw(tool.Get("parameters")), Path: path})
			return
		}
		out = append(out, Block{Type: BlockToolDefinition, Name: typ, Input: raw(tool), Meta: map[string]any{"toolType": typ}, Path: path})
	})
	input := root.Get("input")
	if input.Type == gjson.String {
		return append(out, Block{Type: BlockUserInput, Role: "user", Text: input.Str, Path: at(base, "input")})
	}
	each(input, func(i int, item gjson.Result) {
		path := at(base, "input", i)
		if interactionsContentBlock(item.Get("type").String()) {
			out = append(out, interactionsContent(item, "user", path)...)
			return
		}
		out = append(out, interactionsStep(item, path)...)
	})
	return out
}

func interactionsContentBlock(typ string) bool {
	switch typ {
	case "text", "image", "audio", "video", "document", "function_result":
		return true
	}
	return false
}

func interactionsResponse(root gjson.Result, base string) []Block {
	var out []Block
	if errObj := root.Get("error"); errObj.IsObject() {
		out = append(out, Block{Type: BlockError, Name: errObj.Get("code").String(), Text: errObj.Get("message").String(), Output: raw(errObj), Meta: map[string]any{"status": errObj.Get("status").Value()}, Path: at(base, "error")})
	}
	each(root.Get("steps"), func(i int, step gjson.Result) {
		out = append(out, interactionsStep(step, at(base, "steps", i))...)
	})
	return out
}

func interactionsStep(step gjson.Result, path string) []Block {
	typ := step.Get("type").String()
	switch {
	case typ == "user_input":
		var out []Block
		each(step.Get("content"), func(j int, b gjson.Result) {
			out = append(out, interactionsContent(b, "user", at(path, "content", j))...)
		})
		return out
	case typ == "model_output":
		var out []Block
		each(step.Get("content"), func(j int, b gjson.Result) {
			out = append(out, interactionsContent(b, "model", at(path, "content", j))...)
		})
		return out
	case typ == "thought":
		var texts []string
		each(step.Get("summary"), func(_ int, s gjson.Result) {
			texts = append(texts, s.Get("text").String())
		})
		return []Block{{Type: BlockThinking, Role: "model", Text: strings.Join(texts, "\n"), Encrypted: step.Get("signature").String() != "", Path: path}}
	case typ == "processing_call" || typ == "processing_result":
		return []Block{{Type: BlockThinking, Role: "model", ID: step.Get("id").String() + step.Get("call_id").String(), Redacted: true, Encrypted: step.Get("signature").String() != "", Meta: map[string]any{"stepType": typ}, Path: path}}
	case typ == "function_call":
		return []Block{{Type: BlockToolCall, Role: "model", ID: step.Get("id").String(), Name: step.Get("name").String(), Input: raw(step.Get("arguments")), Encrypted: step.Get("signature").String() != "", Path: path}}
	case interactionsBuiltinCalls[typ]:
		if typ == "google_search_call" {
			var out []Block
			each(step.Get("arguments.queries"), func(k int, q gjson.Result) {
				out = append(out, Block{Type: BlockWebSearchCall, Role: "model", ID: step.Get("id").String(), Query: q.String(), Path: at(path, "arguments", "queries", k)})
			})
			if out != nil {
				return out
			}
		}
		return []Block{{Type: BlockToolCall, Role: "model", ID: step.Get("id").String(), Name: strings.TrimSuffix(typ, "_call"), Input: raw(step.Get("arguments")), Meta: map[string]any{"providerExecuted": true}, Path: path}}
	case interactionsBuiltinResults[typ]:
		if typ == "google_search_result" {
			var sources []Source
			each(step.Get("result"), func(_ int, r gjson.Result) {
				sources = append(sources, Source{URL: r.Get("url").String(), Title: r.Get("title").String()})
			})
			return []Block{{Type: BlockWebSearchResult, Role: "model", ID: step.Get("call_id").String(), Sources: sources, Output: raw(step.Get("result")), Path: path}}
		}
		return []Block{{Type: BlockToolResult, Role: "model", ID: step.Get("call_id").String(), Name: strings.TrimSuffix(typ, "_result"), Output: raw(step.Get("result")), Meta: map[string]any{"providerExecuted": true}, Path: path}}
	}
	return []Block{{Type: BlockUnknown, Role: "model", Output: raw(step), Path: path}}
}

func interactionsContent(b gjson.Result, role, path string) []Block {
	switch b.Get("type").String() {
	case "text":
		out := []Block{{Type: roleText(role), Role: role, Text: b.Get("text").String(), Path: path}}
		var sources []Source
		each(b.Get("annotations"), func(_ int, a gjson.Result) {
			if url := a.Get("url").String(); url != "" {
				sources = append(sources, Source{URL: url, Title: a.Get("title").String()})
			}
		})
		if len(sources) > 0 {
			out = append(out, Block{Type: BlockCitation, Role: role, Sources: sources, Path: at(path, "annotations")})
		}
		return out
	case "image", "audio", "video", "document":
		mime := b.Get("mime_type").String()
		typ := mediaBlockType(mime)
		if mime == "" {
			typ = map[string]BlockType{"image": BlockImage, "audio": BlockAudio, "video": BlockVideo, "document": BlockFile}[b.Get("type").String()]
		}
		return []Block{{Type: typ, Role: role, MediaType: mime, Meta: mediaMeta(b.Get("uri").String(), len(b.Get("data").String())), Path: path}}
	case "function_result":
		result := b.Get("result")
		block := Block{Type: BlockToolResult, Role: "user", ID: b.Get("call_id").String(), Name: b.Get("name").String(), Output: raw(result), Path: path}
		if result.Type == gjson.String {
			block.Text = result.Str
		}
		return []Block{block}
	}
	return []Block{{Type: BlockUnknown, Role: role, Output: raw(b), Path: path}}
}

func mergeInteractions(frames []sseFrame) map[string]any {
	base := map[string]any{"object": "interaction"}
	steps := map[int]map[string]any{}
	texts := newTextAccumulator[int]()
	for _, frame := range frames {
		evt := decodeObject(frame.Data)
		if evt == nil {
			continue
		}
		typ := asString(evt["event_type"])
		if typ == "" {
			typ = frame.Event
		}
		switch typ {
		case "interaction.created", "interaction.completed":
			for k, v := range asMap(evt["interaction"]) {
				base[k] = v
			}
		case "interaction.status_update":
			if s := asString(evt["status"]); s != "" {
				base["status"] = s
			}
			if usage := asMap(evt["usage"]); usage != nil {
				base["usage"] = usage
			}
		case "step.stop":
			if usage := asMap(evt["usage"]); usage != nil {
				base["usage"] = usage
			}
		case "step.start":
			idx := asIndex(evt["index"])
			step := asMap(evt["step"])
			if step == nil {
				step = map[string]any{}
			}
			steps[idx] = step
		case "step.delta":
			idx := asIndex(evt["index"])
			step := steps[idx]
			if step == nil {
				step = map[string]any{"type": "model_output"}
				steps[idx] = step
			}
			mergeInteractionsDelta(step, idx, asMap(evt["delta"]), texts)
		case "error":
			base["error"] = asMap(evt["error"])
		}
	}
	for idx, step := range steps {
		finishInteractionsStep(step, idx, texts)
	}
	output := make([]any, 0, len(steps))
	for _, idx := range sortedIntKeys(steps) {
		output = append(output, steps[idx])
	}
	if len(output) > 0 {
		base["steps"] = output
	}
	return base
}

func finishInteractionsStep(step map[string]any, idx int, texts *textAccumulator[int]) {
	texts.flush(idx, step)
	text, hasText := step["text"].(string)
	annotations, hasAnnotations := step["annotations"]
	delete(step, "text")
	delete(step, "annotations")
	if hasText || hasAnnotations {
		content := asSlice(step["content"])
		var first map[string]any
		if len(content) > 0 && asString(asMap(content[0])["type"]) == "text" {
			first = asMap(content[0])
		} else {
			first = map[string]any{"type": "text", "text": ""}
			content = append([]any{first}, content...)
		}
		first["text"] = asString(first["text"]) + text
		if hasAnnotations {
			first["annotations"] = append(asSlice(first["annotations"]), asSlice(annotations)...)
		}
		step["content"] = content
	}
	if summary, ok := step["summary_text"].(string); ok {
		delete(step, "summary_text")
		step["summary"] = append(asSlice(step["summary"]), map[string]any{"type": "text", "text": summary})
	}
	if args, ok := step["arguments_text"].(string); ok {
		delete(step, "arguments_text")
		if parsed := decodeObject(args); parsed != nil {
			step["arguments"] = parsed
		} else {
			step["arguments"] = args
		}
	}
}

func mergeInteractionsDelta(step map[string]any, idx int, delta map[string]any, texts *textAccumulator[int]) {
	switch typ := asString(delta["type"]); typ {
	case "text":
		texts.add(idx, step, "text", asString(delta["text"]))
	case "thought_summary":
		texts.add(idx, step, "summary_text", asString(asMap(delta["content"])["text"]))
	case "thought_signature":
		step["signature"] = delta["signature"]
	case "arguments_delta":
		texts.add(idx, step, "arguments_text", asString(delta["arguments"]))
		for _, k := range []string{"id", "signature"} {
			if v, ok := delta[k]; ok {
				step[k] = v
			}
		}
	case "image", "audio", "video":
		content := asSlice(step["content"])
		if n := len(content); n > 0 && asString(asMap(content[n-1])["type"]) == typ {
			for k, v := range delta {
				asMap(content[n-1])[k] = v
			}
		} else {
			content = append(content, delta)
		}
		step["content"] = content
	case "text_annotation_delta", "text_annotation":
		step["annotations"] = append(asSlice(step["annotations"]), asSlice(delta["annotations"])...)
	default:
		for k, v := range delta {
			if k != "type" {
				step[k] = v
			}
		}
	}
}
