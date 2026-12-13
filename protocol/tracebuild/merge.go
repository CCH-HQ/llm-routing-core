// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/bytedance/sonic"
)

const (
	formatAnthropic       = "anthropic"
	formatOpenAIChat      = "openaicompat"
	formatOpenAIResponses = "openairesponses"
	formatGemini          = "gemini"
	formatGeminiLive      = "google_gemini_live"
	formatInteractions    = "google_interactions"
)

const maxSyntheticParts = 16

// MergeStream handles merge stream.
func MergeStream(protocol string, frames []byte) ([]byte, error) {
	return ParseStream(frames).Merge(protocol)
}

func checkMergeProtocol(protocol string) error {
	switch protocol {
	case formatAnthropic, formatOpenAIChat, formatOpenAIResponses, formatGemini, formatInteractions:
		return nil
	default:
		return fmt.Errorf("tracebuild: stream merge unsupported for protocol %q", protocol)
	}
}

func mergeParsed(protocol string, parsed []sseFrame, wire []byte) ([]byte, []Block, error) {
	if err := checkMergeProtocol(protocol); err != nil {
		return nil, nil, err
	}
	var (
		merged map[string]any
		events []Block
	)
	switch protocol {
	case formatAnthropic:
		merged, events = mergeAnthropic(parsed)
	case formatOpenAIChat:
		merged = mergeOpenAIChat(parsed)
	case formatOpenAIResponses:
		merged = mergeOpenAIResponses(parsed)
	case formatGemini:
		merged = mergeGemini(parsed, wire)
	case formatInteractions:
		merged = mergeInteractions(parsed)
	}
	body, err := json.Marshal(merged)
	if err != nil {
		return nil, nil, err
	}
	return body, events, nil
}

// frameJSON 解码流式响应的每一帧(导出 trace 的主要开销),结果与 encoding/json 的 Decoder 相同:无效 UTF-8 换成
// U+FFFD、数字保留为 json.Number。合并结果仍由 encoding/json 编码(sonic 的转义写法在个别控制字符上不同)。
var frameJSON = sonic.Config{CopyString: true, ValidateString: true, UseNumber: true}.Froze()

func decodeObject(data string) map[string]any {
	var out map[string]any
	if err := frameJSON.UnmarshalFromString(data, &out); err == nil {
		return out
	}
	// sonic 拒绝的输入(例如对象之后还有数据)按 encoding/json 的 Decoder 解码，它只读第一个值。
	dec := json.NewDecoder(strings.NewReader(data))
	dec.UseNumber()
	out = nil
	if err := dec.Decode(&out); err != nil {
		return nil
	}
	return out
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func asIndex(v any) int {
	switch n := v.(type) {
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0
		}
		return int(i)
	case float64:
		return int(n)
	default:
		return 0
	}
}

type textAccumulator[K comparable] struct {
	builders map[K]map[string]*strings.Builder
}

func newTextAccumulator[K comparable]() *textAccumulator[K] {
	return &textAccumulator[K]{builders: map[K]map[string]*strings.Builder{}}
}

func (a *textAccumulator[K]) add(key K, target map[string]any, field, s string) {
	fields := a.builders[key]
	if fields == nil {
		fields = map[string]*strings.Builder{}
		a.builders[key] = fields
	}
	b := fields[field]
	if b == nil {
		b = &strings.Builder{}
		b.WriteString(asString(target[field]))
		fields[field] = b
	}
	b.WriteString(s)
}

func (a *textAccumulator[K]) flush(key K, target map[string]any) {
	for field, b := range a.builders[key] {
		target[field] = b.String()
	}
	delete(a.builders, key)
}

func mergeAnthropic(frames []sseFrame) (map[string]any, []Block) {
	message := map[string]any{"type": "message", "role": "assistant"}
	blocks := map[int]map[string]any{}
	partial := map[int]*strings.Builder{}
	texts := newTextAccumulator[int]()
	var events []Block
	for _, frame := range frames {
		evt := decodeObject(frame.Data)
		if evt == nil {
			continue
		}
		switch typ := asString(evt["type"]); typ {
		case "message_start":
			for k, v := range asMap(evt["message"]) {
				if k != "content" {
					message[k] = v
				}
			}
		case "content_block_start":
			idx := asIndex(evt["index"])
			block := asMap(evt["content_block"])
			if block == nil {
				block = map[string]any{}
			}
			if previous := blocks[idx]; previous != nil {
				texts.flush(idx, previous)
			}
			blocks[idx] = block
		case "content_block_delta":
			idx := asIndex(evt["index"])
			block := blocks[idx]
			if block == nil {
				block = map[string]any{}
				blocks[idx] = block
			}
			delta := asMap(evt["delta"])
			switch asString(delta["type"]) {
			case "text_delta":
				texts.add(idx, block, "text", asString(delta["text"]))
			case "thinking_delta":
				texts.add(idx, block, "thinking", asString(delta["thinking"]))
			case "signature_delta":
				texts.add(idx, block, "signature", asString(delta["signature"]))
			case "input_json_delta":
				b := partial[idx]
				if b == nil {
					b = &strings.Builder{}
					partial[idx] = b
				}
				b.WriteString(asString(delta["partial_json"]))
			case "citations_delta":
				block["citations"] = append(asSlice(block["citations"]), delta["citation"])
			}
		case "message_delta":
			delta := asMap(evt["delta"])
			for k, v := range delta {
				message[k] = v
			}

			for k, v := range evt {
				if k != "type" && k != "delta" && k != "usage" {
					message[k] = v
				}
			}
			if usage := asMap(evt["usage"]); usage != nil {
				merged := asMap(message["usage"])
				if merged == nil {
					merged = map[string]any{}
				}
				for k, v := range usage {
					merged[k] = v
				}
				message["usage"] = merged
			}
		case "error":
			message["error"] = evt["error"]
		case "content_block_stop", "message_stop", "ping":

		default:
			events = append(events, anthropicUnknownEvent(frame.Index, typ, evt))
		}
	}
	for idx, block := range blocks {
		texts.flush(idx, block)
	}
	for idx, builder := range partial {
		block, ok := blocks[idx]
		if !ok {
			continue
		}
		raw := builder.String()
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var input any
		if err := json.Unmarshal([]byte(raw), &input); err == nil {
			block["input"] = input
		} else {
			block["input_raw"] = raw
		}
	}
	content := make([]any, 0, len(blocks))
	for _, idx := range sortedIntKeys(blocks) {
		content = append(content, blocks[idx])
	}
	message["content"] = content
	return message, events
}

func anthropicUnknownEvent(frameIndex int, eventType string, evt map[string]any) Block {
	data, err := json.Marshal(evt)
	if err != nil {
		panic(err)
	}
	return Block{Type: BlockUnknown, Output: data, Meta: map[string]any{"eventType": eventType}, Path: at("merged", "events", frameIndex)}
}

func mergeOpenAIChat(frames []sseFrame) map[string]any {
	out := map[string]any{"object": "chat.completion"}
	type choiceState struct {
		message map[string]any
		tools   map[int]map[string]any
		finish  any
	}
	choices := map[int]*choiceState{}
	messageTexts := newTextAccumulator[int]()
	toolArguments := newTextAccumulator[[2]int]()
	for _, frame := range frames {
		if strings.TrimSpace(frame.Data) == "[DONE]" {
			continue
		}
		chunk := decodeObject(frame.Data)
		if chunk == nil {
			continue
		}
		if errObj, ok := chunk["error"]; ok {
			out["error"] = errObj
			continue
		}
		for _, key := range []string{"id", "model", "created", "system_fingerprint", "service_tier"} {
			if v, ok := chunk[key]; ok && v != nil {
				out[key] = v
			}
		}
		if usage, ok := chunk["usage"]; ok && usage != nil {
			out["usage"] = usage
		}
		for _, raw := range asSlice(chunk["choices"]) {
			choice := asMap(raw)
			idx := asIndex(choice["index"])
			state := choices[idx]
			if state == nil {
				state = &choiceState{message: map[string]any{"role": "assistant"}, tools: map[int]map[string]any{}}
				choices[idx] = state
			}
			if fr, ok := choice["finish_reason"]; ok && fr != nil {
				state.finish = fr
			}
			delta := asMap(choice["delta"])
			for _, key := range []string{"content", "reasoning_content", "reasoning", "refusal"} {
				if s, ok := delta[key].(string); ok {
					messageTexts.add(idx, state.message, key, s)
				}
			}
			if role := asString(delta["role"]); role != "" {
				state.message["role"] = role
			}
			if annotations := asSlice(delta["annotations"]); len(annotations) > 0 {
				state.message["annotations"] = append(asSlice(state.message["annotations"]), annotations...)
			}
			for _, rawCall := range asSlice(delta["tool_calls"]) {
				call := asMap(rawCall)
				callIdx := asIndex(call["index"])
				tool := state.tools[callIdx]
				if tool == nil {
					tool = map[string]any{"type": "function", "function": map[string]any{"name": "", "arguments": ""}}
					state.tools[callIdx] = tool
				}
				if id := asString(call["id"]); id != "" {
					tool["id"] = id
				}
				fn := asMap(call["function"])
				target := asMap(tool["function"])
				if name := asString(fn["name"]); name != "" {
					target["name"] = name
				}
				toolArguments.add([2]int{idx, callIdx}, target, "arguments", asString(fn["arguments"]))
			}
		}
	}
	list := make([]any, 0, len(choices))
	for _, idx := range sortedIntKeys(choices) {
		state, ok := choices[idx]
		if !ok || state == nil {
			continue
		}
		messageTexts.flush(idx, state.message)
		for callIdx, tool := range state.tools {
			toolArguments.flush([2]int{idx, callIdx}, asMap(tool["function"]))
		}
		if len(state.tools) > 0 {
			calls := make([]any, 0, len(state.tools))
			for _, ti := range sortedIntKeys(state.tools) {
				calls = append(calls, state.tools[ti])
			}
			state.message["tool_calls"] = calls
		}
		list = append(list, map[string]any{"index": idx, "message": state.message, "finish_reason": state.finish})
	}
	out["choices"] = list
	return out
}

func mergeOpenAIResponses(frames []sseFrame) map[string]any {
	var base map[string]any
	items := map[int]map[string]any{}
	texts := map[string]*strings.Builder{}
	itemIndex := map[string]int{}
	for _, frame := range frames {
		evt := decodeObject(frame.Data)
		if evt == nil {
			continue
		}
		typ := asString(evt["type"])
		if typ == "" {
			typ = frame.Event
		}
		switch typ {
		case "response.created", "response.in_progress", "response.completed", "response.incomplete", "response.failed":
			if resp := asMap(evt["response"]); resp != nil {
				base = resp
			}
		case "response.output_item.added", "response.output_item.done":
			idx := asIndex(evt["output_index"])
			if item := asMap(evt["item"]); item != nil {
				items[idx] = item
				if id := asString(item["id"]); id != "" {
					itemIndex[id] = idx
				}
			}
		case "response.output_text.delta":
			key := asString(evt["item_id"]) + "|" + fmt.Sprint(asIndex(evt["content_index"]))
			b := texts[key]
			if b == nil {
				b = &strings.Builder{}
				texts[key] = b
			}
			b.WriteString(asString(evt["delta"]))
		case "error":
			if base == nil {
				base = map[string]any{}
			}
			base["error"] = evt
		}
	}
	if base == nil {
		base = map[string]any{"object": "response"}
	}
	if len(asSlice(base["output"])) > 0 {
		return base
	}

	for key, builder := range texts {
		itemID, contentIdx, _ := strings.Cut(key, "|")
		idx, ok := itemIndex[itemID]
		if !ok {
			continue
		}
		item, ok := items[idx]
		if !ok || item == nil {
			continue
		}
		content := asSlice(item["content"])
		ci := 0
		_, _ = fmt.Sscan(contentIdx, &ci)

		if ci < 0 || ci > len(content)+maxSyntheticParts {
			continue
		}
		for len(content) <= ci {
			content = append(content, map[string]any{"type": "output_text", "text": ""})
		}
		part := asMap(content[ci])
		if part == nil {
			continue
		}
		if asString(part["text"]) == "" {
			part["text"] = builder.String()
		}
		item["content"] = content
	}
	output := make([]any, 0, len(items))
	for _, idx := range sortedIntKeys(items) {
		output = append(output, items[idx])
	}
	base["output"] = output
	return base
}

func mergeGemini(frames []sseFrame, wire []byte) map[string]any {
	var chunks []map[string]any
	for _, frame := range frames {
		if chunk := decodeObject(frame.Data); chunk != nil {
			chunks = append(chunks, chunk)
		}
	}
	if len(chunks) == 0 {
		trimmed := bytes.TrimSpace(wire)
		if len(trimmed) > 0 && trimmed[0] == '[' {
			var arr []map[string]any
			if err := json.Unmarshal(trimmed, &arr); err == nil {
				chunks = arr
			}
		}
	}
	out := map[string]any{}
	candidates := map[int]map[string]any{}

	lastTexts := newTextAccumulator[int]()
	lastPart := func(merged map[string]any) map[string]any {
		parts := asSlice(asMap(merged["content"])["parts"])
		if len(parts) == 0 {
			return nil
		}
		return asMap(parts[len(parts)-1])
	}
	for _, chunk := range chunks {
		for key, v := range chunk {
			if key == "candidates" {
				continue
			}
			out[key] = v
		}
		for _, raw := range asSlice(chunk["candidates"]) {
			cand := asMap(raw)
			idx := asIndex(cand["index"])
			merged := candidates[idx]
			if merged == nil {
				merged = map[string]any{"index": idx, "content": map[string]any{"parts": []any{}}}
				candidates[idx] = merged
			}
			for key, v := range cand {
				if key == "content" {
					continue
				}
				merged[key] = v
			}
			content := asMap(cand["content"])
			target := asMap(merged["content"])
			if role := asString(content["role"]); role != "" {
				target["role"] = role
			}
			parts := asSlice(target["parts"])
			for _, p := range asSlice(content["parts"]) {
				part := asMap(p)
				if part == nil {
					continue
				}
				if text, ok := part["text"].(string); ok && len(parts) > 0 {
					last := asMap(parts[len(parts)-1])
					if _, ok := last["text"].(string); ok && last["thought"] == part["thought"] && last["functionCall"] == nil {
						lastTexts.add(idx, last, "text", text)
						if sig, ok := part["thoughtSignature"]; ok {
							last["thoughtSignature"] = sig
						}
						continue
					}
				}
				if len(parts) > 0 {
					lastTexts.flush(idx, asMap(parts[len(parts)-1]))
				}
				parts = append(parts, part)
			}
			target["parts"] = parts
		}
	}
	for idx, merged := range candidates {
		if last := lastPart(merged); last != nil {
			lastTexts.flush(idx, last)
		}
	}
	list := make([]any, 0, len(candidates))
	for _, idx := range sortedIntKeys(candidates) {
		list = append(list, candidates[idx])
	}
	out["candidates"] = list
	return out
}

func sortedIntKeys[V any](m map[int]V) []int {
	keys := make([]int, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	return keys
}
