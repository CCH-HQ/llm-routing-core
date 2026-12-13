// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var lifecycleSpecs = []convPBTSpec{
	{"anthropic_messages", "anthropic.conversation.anthropic_messages.create", "claude-sonnet-4-5"},
	{"openai_chat", "openai.conversation.chat_completions.create", "gpt-4o"},
	{"openai_responses", "openai.conversation.responses.create", "gpt-4o"},
	{"xai_responses", "xai.conversation.responses.create", "grok-4"},
	{"google_generate_content", "google.conversation.gemini_generate_content.create", "gemini-2.5-pro"},
	{"google_interactions", "google.conversation.interactions.create", "gemini-2.5-flash"},
}

func forEachLifecyclePair(t *testing.T, keep func(src, dst convPBTSpec) bool, prop func(rt *rapid.T, src, dst convPBTSpec)) {
	for _, src := range lifecycleSpecs {
		for _, dst := range lifecycleSpecs {
			if keep != nil && !keep(src, dst) {
				continue
			}
			t.Run(src.codec+"_to_"+dst.codec, func(t *testing.T) {
				rapid.Check(t, func(rt *rapid.T) { prop(rt, src, dst) })
			})
		}
	}
}

func lifecycleTargets(codecs ...string) func(src, dst convPBTSpec) bool {
	return func(_, dst convPBTSpec) bool { return slices.Contains(codecs, dst.codec) }
}

type lifecycleCall struct {
	id, name, args string
	fragments      []string
}

type lifecycleModel struct {
	thoughts, texts []string
	calls           []lifecycleCall
	input, output   int64
	finish          v4.LanguageModelFinishReasonUnified
}

func (m lifecycleModel) text() string { return strings.Join(m.texts, "") }

func (m lifecycleModel) thought() string { return strings.Join(m.thoughts, "") }

var lifecycleTextPhrases = []string{"warm porcelain teapot", "brass desk lamp", "a bound atlas of rivers", "the lamp said \"good evening\"\n", "茶壶与台灯 ☕"}

var lifecycleArgPhrases = []string{"oolong teapot", "reading lamp", "atlas of rivers", "the \"blue\" lamp"}

var lifecycleToolNames = []string{"lookup_weather", "catalog_books", "measure_angle", "brew_teapot"}

func lifecycleChunk(rt *rapid.T, label string) string {
	return fmt.Sprintf("%s %d. ", rapid.SampledFrom(lifecycleTextPhrases).Draw(rt, label+"_phrase"), rapid.IntRange(1, 500).Draw(rt, label+"_n"))
}

func drawLifecycleModel(rt *rapid.T, minCalls int, think bool) lifecycleModel {
	m := lifecycleModel{
		input:  int64(rapid.IntRange(10, 200).Draw(rt, "input_tokens")),
		output: int64(rapid.IntRange(5, 120).Draw(rt, "output_tokens")),
	}
	thoughts := rapid.IntRange(0, 3).Draw(rt, "thought_chunks")
	if think && thoughts == 0 {
		thoughts = 1
	}
	for i := range thoughts {
		m.thoughts = append(m.thoughts, lifecycleChunk(rt, fmt.Sprintf("thought_%d", i)))
	}
	calls := rapid.IntRange(minCalls, 3).Draw(rt, "calls_with_arguments")
	whole := rapid.Bool().Draw(rt, "whole_arguments_in_one_delta")
	for i := range calls {
		raw, err := json.Marshal(map[string]any{
			"topic":   rapid.SampledFrom(lifecycleArgPhrases).Draw(rt, fmt.Sprintf("call_%d_topic", i)),
			"count":   rapid.IntRange(1, 500).Draw(rt, fmt.Sprintf("call_%d_count", i)),
			"celsius": 18.5,
			"tags":    []string{"tea", "lamp"},
			"options": map[string]any{"unit": "metric", "strict": true, "note": nil},
		})
		if err != nil {
			rt.Fatalf("marshal tool arguments: %v", err)
		}
		c := lifecycleCall{id: fmt.Sprintf("call_lamp_%d", i+1), name: lifecycleToolNames[i], args: string(raw)}
		if whole {
			c.fragments = []string{c.args}
		} else {
			cuts := rapid.SliceOfNDistinct(rapid.IntRange(1, len(c.args)-1), 1, 3, rapid.ID[int]).Draw(rt, fmt.Sprintf("call_%d_cuts", i))
			slices.Sort(cuts)
			start := 0
			for _, cut := range cuts {
				c.fragments = append(c.fragments, c.args[start:cut])
				start = cut
			}
			c.fragments = append(c.fragments, c.args[start:])
		}
		m.calls = append(m.calls, c)
	}
	if rapid.Bool().Draw(rt, "call_without_arguments") {
		m.calls = append(m.calls, lifecycleCall{id: "call_lamp_empty", name: lifecycleToolNames[3], args: "{}"})
	}
	texts := rapid.IntRange(1, 4).Draw(rt, "text_chunks")
	if len(m.calls) > 0 && rapid.Bool().Draw(rt, "tool_calls_only") {
		texts = 0
	}
	for i := range texts {
		m.texts = append(m.texts, lifecycleChunk(rt, fmt.Sprintf("text_%d", i)))
	}
	m.finish = v4.LanguageModelFinishReasonUnifiedToolCalls
	if len(m.calls) == 0 {
		m.finish = rapid.SampledFrom([]v4.LanguageModelFinishReasonUnified{
			v4.LanguageModelFinishReasonUnifiedStop, v4.LanguageModelFinishReasonUnifiedLength,
		}).Draw(rt, "finish_reason")
	}
	return m
}

func lifecyclePart(typ v4.LanguageModelStreamPartType, id string) *composite.StreamEvent {
	ev := &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: typ}}
	if id != "" {
		ev.ID = structure.Ptr(id)
	}
	return ev
}

func lifecycleMetadata(src convPBTSpec) *composite.StreamEvent {
	ev := lifecyclePart(v4.LanguageModelStreamPartTypeResponseMetadata, "resp_teapot_1")
	ev.ModelID = structure.Ptr(src.model)
	return ev
}

func lifecycleText(chunks []string, closed bool) []*composite.StreamEvent {
	if len(chunks) == 0 {
		return nil
	}
	out := []*composite.StreamEvent{lifecyclePart(v4.LanguageModelStreamPartTypeTextStart, "text_0")}
	for _, chunk := range chunks {
		delta := lifecyclePart(v4.LanguageModelStreamPartTypeTextDelta, "text_0")
		delta.Delta = structure.Ptr(chunk)
		out = append(out, delta)
	}
	if closed {
		out = append(out, lifecyclePart(v4.LanguageModelStreamPartTypeTextEnd, "text_0"))
	}
	return out
}

func (m lifecycleModel) events(src convPBTSpec) []*composite.StreamEvent {
	out := []*composite.StreamEvent{lifecycleMetadata(src)}
	if len(m.thoughts) > 0 {
		md := convPBTReasoningMeta()
		start := lifecyclePart(v4.LanguageModelStreamPartTypeReasoningStart, "reasoning_0")
		start.ProviderMetadata = md
		out = append(out, start)
		for _, chunk := range append(slices.Clone(m.thoughts), "") {
			delta := lifecyclePart(v4.LanguageModelStreamPartTypeReasoningDelta, "reasoning_0")
			delta.Delta, delta.ProviderMetadata = structure.Ptr(chunk), md
			out = append(out, delta)
		}
		end := lifecyclePart(v4.LanguageModelStreamPartTypeReasoningEnd, "reasoning_0")
		end.ProviderMetadata = md
		out = append(out, end)
	}
	out = append(out, lifecycleText(m.texts, true)...)
	for _, c := range m.calls {
		start := lifecyclePart(v4.LanguageModelStreamPartTypeToolInputStart, c.id)
		start.ToolName = structure.Ptr(c.name)
		out = append(out, start)
		for _, fragment := range c.fragments {
			delta := lifecyclePart(v4.LanguageModelStreamPartTypeToolInputDelta, c.id)
			delta.Delta = structure.Ptr(fragment)
			out = append(out, delta)
		}
		call := lifecyclePart(v4.LanguageModelStreamPartTypeToolCall, "")
		call.ToolCallID, call.ToolName, call.Input = structure.Ptr(c.id), structure.Ptr(c.name), structure.Ptr(c.args)
		out = append(out, lifecyclePart(v4.LanguageModelStreamPartTypeToolInputEnd, c.id), call)
	}
	finish := lifecyclePart(v4.LanguageModelStreamPartTypeFinish, "")
	finish.FinishReason = &v4.LanguageModelFinishReason{Unified: m.finish}
	finish.LanguageModelStreamPart.Usage = &v4.LanguageModelUsage{
		InputTokens:  v4.LanguageModelUsageInputTokens{Total: structure.Ptr(m.input), NoCache: structure.Ptr(m.input)},
		OutputTokens: v4.LanguageModelUsageOutputTokens{Total: structure.Ptr(m.output), Text: structure.Ptr(m.output)},
	}
	return append(out, finish)
}

func lifecycleCodec(rt *rapid.T, spec convPBTSpec) *convert.Codec {
	codec, err := engine.Codec(spec.codec)
	if err != nil {
		rt.Fatalf("codec %s: %v", spec.codec, err)
	}
	return codec
}

const lifecycleChatRequest = `{"model":"gpt-4o","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"describe the porcelain teapot"}]}`

func lifecycleEncode(rt *rapid.T, spec convPBTSpec, events []*composite.StreamEvent, closeStream bool) (body, tail []structure.Frame) {
	call := structure.Call{Model: spec.model, Endpoint: spec.endpoint, Streaming: true}
	if spec.codec == "openai_chat" {
		call.Request = convPBTNewWire([]byte(lifecycleChatRequest))
	}
	enc, err := lifecycleCodec(rt, spec).NewStreamEncoder(call)
	if err != nil {
		rt.Fatalf("%s NewStreamEncoder: %v", spec.codec, err)
	}
	finished := false
	for _, ev := range events {
		frames, err := enc.Encode(ev)
		if err != nil {
			rt.Fatalf("%s Encode(%s): %v", spec.codec, ev.Type, err)
		}
		finished = finished || ev.Type == v4.LanguageModelStreamPartTypeFinish
		if finished {
			tail = append(tail, frames...)
		} else {
			body = append(body, frames...)
		}
	}
	if closeStream {
		frames, err := enc.Close()
		if err != nil {
			rt.Fatalf("%s Close encoder: %v", spec.codec, err)
		}
		tail = append(tail, frames...)
	}
	return body, tail
}

func lifecycleDecode(rt *rapid.T, src, dst convPBTSpec, frames []structure.Frame) []*composite.StreamEvent {
	dec, err := lifecycleCodec(rt, src).NewStreamDecoder(structure.Call{Model: src.model, Endpoint: src.endpoint, Streaming: true, ClientCodec: dst.codec})
	if err != nil {
		rt.Fatalf("%s NewStreamDecoder: %v", src.codec, err)
	}
	var events []*composite.StreamEvent
	for _, f := range frames {
		decoded, err := dec.Decode(f)
		if err != nil {
			rt.Fatalf("%s Decode(%s %s): %v", src.codec, f.Event, f.Data, err)
		}
		events = append(events, decoded...)
	}
	flushed, err := dec.Close()
	if err != nil {
		rt.Fatalf("%s Close decoder: %v", src.codec, err)
	}
	return append(events, flushed...)
}

func lifecycleConvert(rt *rapid.T, src, dst convPBTSpec, frames []structure.Frame) ([]*composite.StreamEvent, lifecycleOutput) {
	events := lifecycleDecode(rt, src, dst, frames)
	body, tail := lifecycleEncode(rt, dst, events, true)
	return events, readLifecycle(dst.codec, slices.Concat(body, tail))
}

func lifecycleSourceStream(rt *rapid.T, src convPBTSpec, m lifecycleModel) (body, tail []structure.Frame) {
	body, tail = lifecycleEncode(rt, src, m.events(src), true)
	if src.codec != "anthropic_messages" {
		return body, tail
	}
	fragmented := make([]structure.Frame, 0, len(body))
	next := 0
	for _, f := range body {
		if gjson.GetBytes(f.Data, "delta.type").String() != "input_json_delta" || next >= len(m.calls) {
			fragmented = append(fragmented, f)
			continue
		}
		call := m.calls[next]
		next++
		if len(call.fragments) < 2 || gjson.GetBytes(f.Data, "delta.partial_json").String() != call.args {
			fragmented = append(fragmented, f)
			continue
		}
		for _, fragment := range call.fragments {
			data, err := sjson.SetBytes(f.Data, "delta.partial_json", fragment)
			if err != nil {
				rt.Fatalf("split input_json_delta: %v", err)
			}
			fragmented = append(fragmented, structure.Frame{Event: f.Event, Data: data})
		}
	}
	return fragmented, tail
}

func lifecycleSplitChatUsage(rt *rapid.T, frames []structure.Frame) []structure.Frame {
	out := make([]structure.Frame, 0, len(frames)+1)
	for _, f := range frames {
		v := gjson.ParseBytes(f.Data)
		if !v.Get("usage").IsObject() || len(v.Get("choices").Array()) == 0 {
			out = append(out, f)
			continue
		}
		head, err := sjson.DeleteBytes(f.Data, "usage")
		if err != nil {
			rt.Fatalf("drop usage from the finish chunk: %v", err)
		}
		trailing, err := sjson.SetRawBytes(f.Data, "choices", []byte("[]"))
		if err != nil {
			rt.Fatalf("empty the choices of the usage chunk: %v", err)
		}
		out = append(out, structure.Frame{Event: f.Event, Data: head}, structure.Frame{Event: f.Event, Data: trailing})
	}
	return out
}

func lifecycleErrorStream(rt *rapid.T, src convPBTSpec) (frames []structure.Frame, text, message string) {
	kept := rapid.IntRange(0, 3).Draw(rt, "text_chunks_before_error")
	chunks := make([]string, 0, kept)
	for i := range kept {
		chunks = append(chunks, lifecycleChunk(rt, fmt.Sprintf("text_%d", i)))
	}
	message = fmt.Sprintf("teapot kiln is cooling down %d", rapid.IntRange(1, 500).Draw(rt, "error_n"))
	raw, err := json.Marshal(map[string]string{"message": message})
	if err != nil {
		rt.Fatalf("marshal error part: %v", err)
	}
	failure := lifecyclePart(v4.LanguageModelStreamPartTypeError, "")
	failure.Error = raw
	events := append([]*composite.StreamEvent{lifecycleMetadata(src)}, lifecycleText(chunks, false)...)
	frames, _ = lifecycleEncode(rt, src, append(events, failure), false)
	return frames, strings.Join(chunks, ""), message
}

type lifecycleOutputCall struct {
	id, name, args string
	closed         bool
}

type lifecycleOutputError struct {
	event, message, kind, code string
}

type lifecycleOutput struct {
	frames     []structure.Frame
	violations []string
	malformed  []string
	open       []string
	text       string
	reasoning  string
	signature  string
	calls      []lifecycleOutputCall
	errors     []lifecycleOutputError

	finish   string
	finishes int
	terminal bool
	done     bool

	usage                bool
	input, output, total int64
	usageFrames          int
	usageFrame           int
	usageWithChoices     bool
}

func (o *lifecycleOutput) violate(format string, args ...any) {
	o.violations = append(o.violations, fmt.Sprintf(format, args...))
}

func (o *lifecycleOutput) closeCall(n, frame int) {
	c := &o.calls[n]
	c.closed = true
	if c.args == "" {
		c.args = "{}"
	}
	if !gjson.Valid(c.args) || !gjson.Parse(c.args).IsObject() {
		o.malformed = append(o.malformed, fmt.Sprintf("frame %d: tool call %s is closed with arguments that are not a JSON object: %q", frame, c.id, c.args))
	}
}

func (o *lifecycleOutput) dump() string {
	var b strings.Builder
	for i, f := range o.frames {
		fmt.Fprintf(&b, "\n  [%d] %s %s", i, f.Event, f.Data)
	}
	return b.String()
}

func lifecycleJSONEqual(a, b string) bool {
	var x, y any
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}

func readLifecycle(codec string, frames []structure.Frame) lifecycleOutput {
	switch codec {
	case "anthropic_messages":
		return readAnthropicLifecycle(frames)
	case "openai_chat":
		return readChatLifecycle(frames)
	case "openai_responses", "xai_responses":
		return readResponsesLifecycle(frames)
	case "google_generate_content":
		return readGeminiLifecycle(frames)
	}
	return readInteractionsLifecycle(frames)
}

func readAnthropicLifecycle(frames []structure.Frame) lifecycleOutput {
	out := lifecycleOutput{frames: frames}
	const (
		beforeStart = iota
		inBlocks
		afterDelta
		stopped
	)
	stage := beforeStart
	open, next, call := -1, 0, -1
	kind := ""
	signed := false
	for i, f := range frames {
		v := gjson.ParseBytes(f.Data)
		typ := v.Get("type").String()
		// [A-DOC] "Each event uses an SSE event name (for example, event: message_stop), and includes the matching
		// event type in its data."
		if f.Event != typ {
			out.violate("frame %d: SSE event %q differs from the data type %q", i, f.Event, typ)
		}

		if typ == "error" {
			out.errors = append(out.errors, lifecycleOutputError{event: f.Event, message: v.Get("error.message").String(), kind: v.Get("error.type").String()})
			continue
		}
		if stage == stopped {
			out.violate("frame %d: %s after message_stop", i, typ)
		}
		if stage == beforeStart && typ != "message_start" {
			out.violate("frame %d: %s before message_start", i, typ)
			stage = inBlocks
		}
		index := int(v.Get("index").Int())
		switch typ {
		case "message_start":
			if stage != beforeStart {
				out.violate("frame %d: a second message_start", i)
			}
			stage = inBlocks
		case "content_block_start":
			if stage != inBlocks {
				out.violate("frame %d: content_block_start after message_delta", i)
			}
			if open >= 0 {
				out.violate("frame %d: content_block_start %d while block %d is still open", i, index, open)
			}

			if index != next {
				out.violate("frame %d: content_block_start index %d, want %d", i, index, next)
			}
			next = index + 1
			open, kind, signed, call = index, v.Get("content_block.type").String(), false, -1
			if kind == "tool_use" {
				out.calls = append(out.calls, lifecycleOutputCall{id: v.Get("content_block.id").String(), name: v.Get("content_block.name").String()})
				call = len(out.calls) - 1
			}
		case "content_block_delta":
			if open < 0 || index != open {
				out.violate("frame %d: content_block_delta for block %d, open block is %d", i, index, open)
				continue
			}

			if signed {
				out.violate("frame %d: a delta follows the signature_delta of block %d", i, index)
			}
			delta := v.Get("delta")

			want := ""
			switch delta.Get("type").String() {
			case "text_delta":
				want = "text"
				out.text += delta.Get("text").String()
			case "thinking_delta":
				want = "thinking"
				out.reasoning += delta.Get("thinking").String()
			case "signature_delta":
				want, signed = "thinking", true
				out.signature = delta.Get("signature").String()
			case "input_json_delta":
				want = "tool_use"
				if call >= 0 {
					out.calls[call].args += delta.Get("partial_json").String()
				}
			default:
				out.violate("frame %d: unexpected delta type %q", i, delta.Get("type").String())
			}
			if want != "" && want != kind {
				out.violate("frame %d: %s in a %s block", i, delta.Get("type").String(), kind)
			}
		case "content_block_stop":
			if open < 0 || index != open {
				out.violate("frame %d: content_block_stop for block %d, open block is %d", i, index, open)
				continue
			}

			if call >= 0 {
				out.closeCall(call, i)
			}
			open = -1
		case "message_delta":
			if open >= 0 {
				out.violate("frame %d: message_delta while block %d is still open", i, open)
			}
			stage = afterDelta
			out.finishes++
			out.finish = v.Get("delta.stop_reason").String()
			if u := v.Get("usage"); u.IsObject() {
				out.usage = true
				out.input, out.output = u.Get("input_tokens").Int(), u.Get("output_tokens").Int()
			}
		case "message_stop":
			if stage != afterDelta {
				out.violate("frame %d: message_stop without a preceding message_delta", i)
			}
			stage = stopped
		case "ping":
		default:
			out.violate("frame %d: unexpected event %q", i, typ)
		}
	}
	if open >= 0 {
		out.open = append(out.open, fmt.Sprintf("content block %d (%s)", open, kind))
	}
	out.terminal = stage == stopped
	return out
}

func readChatLifecycle(frames []structure.Frame) lifecycleOutput {
	out := lifecycleOutput{frames: frames, usageFrame: -1}
	byIndex := map[int64]int{}
	identity := ""
	for i, f := range frames {

		if string(f.Data) == "[DONE]" {
			if i != len(frames)-1 {
				out.violate("frame %d: [DONE] is not the last frame", i)
			}
			out.done = true
			continue
		}
		v := gjson.ParseBytes(f.Data)

		if e := v.Get("error"); e.Exists() {
			out.errors = append(out.errors, lifecycleOutputError{event: f.Event, message: e.Get("message").String(), kind: e.Get("type").String(), code: e.Get("code").String()})
			continue
		}

		if object := v.Get("object").String(); object != "chat.completion.chunk" {
			out.violate("frame %d: object = %q", i, object)
		}
		chunk := v.Get("id").String() + " " + v.Get("created").Raw + " " + v.Get("model").String()
		if identity == "" {
			identity = chunk
		} else if chunk != identity {
			out.violate("frame %d: id, created and model %q differ from the first chunk %q", i, chunk, identity)
		}
		choices := v.Get("choices")
		if !choices.IsArray() {
			out.violate("frame %d: choices is not an array", i)
			continue
		}
		if u := v.Get("usage"); u.IsObject() {
			out.usage = true
			out.usageFrames++
			out.usageFrame = i
			out.usageWithChoices = out.usageWithChoices || len(choices.Array()) > 0
			out.input, out.output, out.total = u.Get("prompt_tokens").Int(), u.Get("completion_tokens").Int(), u.Get("total_tokens").Int()
		}
		choice := choices.Get("0")
		if !choice.Exists() {
			continue
		}
		delta := choice.Get("delta")
		content, calls := delta.Get("content").String(), delta.Get("tool_calls").Array()

		if out.finishes > 0 && (content != "" || len(calls) > 0) {
			out.violate("frame %d: content after the finish_reason chunk", i)
		}
		out.text += content
		out.reasoning += delta.Get("reasoning_content").String()
		for _, tc := range calls {

			index := tc.Get("index")
			if index.Type != gjson.Number {
				out.violate("frame %d: tool call chunk without an index", i)
				continue
			}
			id, name := tc.Get("id").String(), tc.Get("function.name").String()
			n, known := byIndex[index.Int()]
			switch {
			case !known:

				if index.Int() != int64(len(out.calls)) {
					out.violate("frame %d: tool_calls index %d, want %d", i, index.Int(), len(out.calls))
				}
				if id == "" || name == "" {
					out.violate("frame %d: the first chunk of tool call %d has id %q and name %q", i, index.Int(), id, name)
				}
				out.calls = append(out.calls, lifecycleOutputCall{id: id, name: name, closed: true})
				n = len(out.calls) - 1
				byIndex[index.Int()] = n
			case id != "" || name != "":

				out.violate("frame %d: tool call %d repeats id %q or name %q after its first chunk", i, index.Int(), id, name)
			}
			out.calls[n].args += tc.Get("function.arguments").String()
		}
		if reason := choice.Get("finish_reason"); reason.Type == gjson.String {
			out.finishes++
			out.finish = reason.Str
		}
	}
	out.terminal = out.finishes > 0
	return out
}

func lifecycleResponsesItemType(event string) string {
	switch event {
	case "response.output_text.delta", "response.output_text.done":
		return "message"
	case "response.reasoning_summary_text.delta":
		return "reasoning"
	}
	return "function_call"
}

func readResponsesLifecycle(frames []structure.Frame) lifecycleOutput {
	out := lifecycleOutput{frames: frames}
	type item struct {
		id, kind, raw, text string
		call                int
		done                bool
	}
	var items []*item
	lookup := func(i int, typ string, v gjson.Result) *item {
		index := v.Get("output_index")
		if index.Type != gjson.Number || index.Int() < 0 || index.Int() >= int64(len(items)) {
			out.violate("frame %d: %s refers to output_index %s, which was never added", i, typ, index.Raw)
			return nil
		}
		return items[index.Int()]
	}
	last := int64(-1)
	for i, f := range frames {
		v := gjson.ParseBytes(f.Data)
		typ := v.Get("type").String()

		if seq := v.Get("sequence_number"); seq.Type != gjson.Number {
			out.violate("frame %d: %s has no sequence_number", i, typ)
		} else {
			if seq.Int() <= last {
				out.violate("frame %d: sequence_number %d does not follow %d", i, seq.Int(), last)
			}
			last = seq.Int()
		}
		if out.terminal {
			out.violate("frame %d: %s after the terminal response event", i, typ)
		}
		// [O-API] ResponseCreatedEvent "An event that is emitted when a response is created."
		if i == 0 && typ != "response.created" {
			out.violate("frame 0: %s before response.created", typ)
		}
		switch typ {
		case "response.output_item.added":

			it := &item{id: v.Get("item.id").String(), kind: v.Get("item.type").String(), call: -1}
			if index := v.Get("output_index"); index.Type != gjson.Number || index.Int() != int64(len(items)) {
				out.violate("frame %d: output_item.added output_index %s, want %d", i, index.Raw, len(items))
			}
			if it.id == "" {
				out.violate("frame %d: output_item.added without an item id", i)
			}
			if it.kind == "function_call" {
				out.calls = append(out.calls, lifecycleOutputCall{id: v.Get("item.call_id").String(), name: v.Get("item.name").String()})
				it.call = len(out.calls) - 1
			}
			items = append(items, it)
		case "response.output_item.done":

			it := lookup(i, typ, v)
			if it == nil {
				continue
			}
			if it.done {
				out.violate("frame %d: a second output_item.done for item %s", i, it.id)
			}
			if id := v.Get("item.id").String(); id != it.id {
				out.violate("frame %d: output_item.done item id %q, added as %q", i, id, it.id)
			}
			it.done, it.raw = true, v.Get("item").Raw
			// [O-API] /components/schemas/ReasoningItem/properties/encrypted_content "When streaming, use the completed
			// reasoning item and its encrypted_content from the response.output_item.done event in subsequent requests."
			if it.kind == "reasoning" {
				out.signature = v.Get("item.encrypted_content").String()
			}
			if it.call >= 0 {
				// [O-API] FunctionToolCall.arguments "A JSON string of the arguments to pass to the function."
				if arguments := v.Get("item.arguments").String(); arguments != out.calls[it.call].args {
					out.violate("frame %d: function_call item arguments %q differ from the accumulated deltas %q", i, arguments, out.calls[it.call].args)
				}

				if v.Get("item.status").String() != "incomplete" {
					out.closeCall(it.call, i)
				}
			}
		case "response.output_text.delta", "response.output_text.done", "response.reasoning_summary_text.delta",
			"response.function_call_arguments.delta", "response.function_call_arguments.done":

			it := lookup(i, typ, v)
			if it == nil {
				continue
			}
			if it.done {
				out.violate("frame %d: %s for item %s, which is already done", i, typ, it.id)
			}
			if id := v.Get("item_id").String(); id != it.id {
				out.violate("frame %d: %s item_id %q, output_index belongs to %q", i, typ, id, it.id)
			}
			if it.kind != lifecycleResponsesItemType(typ) {
				out.violate("frame %d: %s for a %s item", i, typ, it.kind)
			}
			delta := v.Get("delta").String()
			switch typ {
			case "response.output_text.delta":
				it.text += delta
				out.text += delta
			case "response.reasoning_summary_text.delta":
				out.reasoning += delta
			case "response.function_call_arguments.delta":

				if it.call >= 0 {
					out.calls[it.call].args += delta
				}
			case "response.output_text.done":
				// [O-API] ResponseTextDoneEvent "Emitted when text content is finalized."
				if text := v.Get("text").String(); text != it.text {
					out.violate("frame %d: output_text.done text %q differs from the accumulated deltas %q", i, text, it.text)
				}
			case "response.function_call_arguments.done":
				// [O-API] ResponseFunctionCallArgumentsDoneEvent "Emitted when function-call arguments are finalized."
				if it.call >= 0 && v.Get("arguments").String() != out.calls[it.call].args {
					out.violate("frame %d: function_call_arguments.done %q differs from the accumulated deltas %q", i, v.Get("arguments").String(), out.calls[it.call].args)
				}
			}
		case "response.completed", "response.incomplete", "response.failed":

			out.terminal = true
			out.finishes++
			r := v.Get("response")
			out.finish = typ + "/" + r.Get("status").String() + "/" + r.Get("incomplete_details.reason").String()
			output := r.Get("output").Array()
			if len(output) != len(items) {
				out.violate("frame %d: %s carries %d output items, the stream added %d", i, typ, len(output), len(items))
			}
			for n, o := range output {
				if n >= len(items) {
					break
				}
				if id := o.Get("id").String(); id != items[n].id {
					out.violate("frame %d: %s output[%d] id %q, added as %q", i, typ, n, id, items[n].id)
				}
				if items[n].done && !lifecycleJSONEqual(o.Raw, items[n].raw) {
					out.violate("frame %d: %s output[%d] differs from its output_item.done item", i, typ, n)
				}
			}
			if u := r.Get("usage"); u.IsObject() {
				out.usage = true
				out.input, out.output, out.total = u.Get("input_tokens").Int(), u.Get("output_tokens").Int(), u.Get("total_tokens").Int()
			}
			if typ == "response.failed" {
				out.errors = append(out.errors, lifecycleOutputError{event: typ, message: r.Get("error.message").String(), kind: r.Get("status").String(), code: r.Get("error.code").String()})
			}
		}
	}
	for n, it := range items {
		if !it.done {
			out.open = append(out.open, fmt.Sprintf("output item %d (%s %s)", n, it.kind, it.id))
		}
	}
	return out
}

var lifecycleGeminiPartData = []string{
	"text", "inlineData", "fileData", "functionCall", "functionResponse", "executableCode", "codeExecutionResult", "toolCall", "toolResponse",
}

func readGeminiLifecycle(frames []structure.Frame) lifecycleOutput {
	out := lifecycleOutput{frames: frames}
	finishAt, lastCandidate := -1, -1
	for i, f := range frames {
		v := gjson.ParseBytes(f.Data)
		if !v.IsObject() {
			out.violate("frame %d is not a JSON object: %s", i, f.Data)
			continue
		}

		if e := v.Get("error"); e.Exists() {
			out.errors = append(out.errors, lifecycleOutputError{event: f.Event, message: e.Get("message").String(), kind: e.Get("status").String(), code: e.Get("code").String()})
			continue
		}
		candidates := v.Get("candidates")
		if candidates.Exists() && !candidates.IsArray() {
			out.violate("frame %d: candidates is not an array", i)
			continue
		}
		for _, candidate := range candidates.Array() {
			lastCandidate = i

			if role := candidate.Get("content.role"); role.Exists() && role.String() != "model" {
				out.violate("frame %d: candidate content role = %q", i, role.String())
			}
			for n, part := range candidate.Get("content.parts").Array() {
				// [G-API] /schemas/Part "A Part can only contain one of the accepted types in Part.data."
				data := 0
				for _, key := range lifecycleGeminiPartData {
					if part.Get(key).Exists() {
						data++
					}
				}
				if data != 1 {
					out.violate("frame %d: part %d carries %d data fields: %s", i, n, data, part.Raw)
				}
				switch {
				case part.Get("functionCall").Exists():
					fc := part.Get("functionCall")
					c := lifecycleOutputCall{id: fc.Get("id").String(), name: fc.Get("name").String(), args: "{}", closed: true}
					// [G-API] /schemas/FunctionCall:name "Required. The name of the function to call";args "The function
					// parameters and values in JSON object format."
					if c.name == "" {
						out.violate("frame %d: functionCall without a name", i)
					}
					if args := fc.Get("args"); args.Exists() {
						if !args.IsObject() {
							out.violate("frame %d: functionCall args is not a JSON object: %s", i, args.Raw)
						}
						c.args = args.Raw
					}
					out.calls = append(out.calls, c)
				case part.Get("thought").Bool():
					out.reasoning += part.Get("text").String()
					if signature := part.Get("thoughtSignature").String(); signature != "" {
						out.signature = signature
					}
				default:
					out.text += part.Get("text").String()
				}
			}
			if reason := candidate.Get("finishReason"); reason.Exists() {
				out.finishes++
				out.finish = reason.String()
				finishAt = i
			}
		}
		if u := v.Get("usageMetadata"); u.IsObject() {
			out.usage = true
			out.input = u.Get("promptTokenCount").Int()
			out.output = u.Get("candidatesTokenCount").Int() + u.Get("thoughtsTokenCount").Int()
			out.total = u.Get("totalTokenCount").Int()
		}
	}

	if out.finishes > 1 {
		out.violate("finishReason appears on %d candidate frames", out.finishes)
	}
	if finishAt >= 0 && finishAt != lastCandidate {
		out.violate("finishReason is on frame %d, but frame %d still carries a candidate", finishAt, lastCandidate)
	}
	out.terminal = out.finishes > 0
	return out
}

func readInteractionsLifecycle(frames []structure.Frame) lifecycleOutput {
	out := lifecycleOutput{frames: frames}
	type step struct {
		kind            string
		call            int
		stopped, signed bool
	}
	steps := map[int64]*step{}
	var order []int64
	created := false
	for i, f := range frames {
		if f.Event == "done" {
			if string(f.Data) != "[DONE]" {
				out.violate("frame %d: done event data = %s", i, f.Data)
			}
			if i != len(frames)-1 {
				out.violate("frame %d: done is not the last frame", i)
			}
			out.done = true
			continue
		}
		v := gjson.ParseBytes(f.Data)
		typ := v.Get("event_type").String()
		// [I-DOC] "Each server-sent event includes a named event_type and associated JSON data."
		if f.Event != typ {
			out.violate("frame %d: SSE event %q differs from event_type %q", i, f.Event, typ)
		}

		if typ == "error" {
			out.errors = append(out.errors, lifecycleOutputError{event: f.Event, message: v.Get("error.message").String(), code: v.Get("error.code").String()})
			continue
		}
		if out.terminal {
			out.violate("frame %d: %s after interaction.completed", i, typ)
		}
		if i == 0 && typ != "interaction.created" {
			out.violate("frame 0: %s before interaction.created", typ)
		}
		index := v.Get("index").Int()
		switch typ {
		case "interaction.created":
			if created {
				out.violate("frame %d: a second interaction.created", i)
			}
			created = true
		case "interaction.status_update":
		case "step.start":
			if steps[index] != nil {
				out.violate("frame %d: step.start reuses index %d", i, index)
				continue
			}
			s := &step{kind: v.Get("step.type").String(), call: -1}
			steps[index] = s
			order = append(order, index)
			if s.kind == "function_call" {
				// [I-DOC] step.start "For function calls, the step includes the function name, id and empty arguments {}."
				c := lifecycleOutputCall{id: v.Get("step.id").String(), name: v.Get("step.name").String()}
				if c.id == "" || c.name == "" {
					out.violate("frame %d: function_call step.start has id %q and name %q", i, c.id, c.name)
				}
				if arguments := v.Get("step.arguments"); !arguments.IsObject() || len(arguments.Map()) != 0 {
					out.violate("frame %d: function_call step.start arguments = %s, want {}", i, arguments.Raw)
				}
				out.calls = append(out.calls, c)
				s.call = len(out.calls) - 1
			}
		case "step.delta":
			s := steps[index]
			if s == nil || s.stopped {
				out.violate("frame %d: step.delta for step %d, which is not open", i, index)
				continue
			}

			if s.signed {
				out.violate("frame %d: a delta follows the thought_signature of step %d", i, index)
			}
			delta := v.Get("delta")

			want := ""
			switch delta.Get("type").String() {
			case "text":
				want = "model_output"
				out.text += delta.Get("text").String()
			case "thought_summary":
				want = "thought"
				out.reasoning += delta.Get("content.text").String()
			case "thought_signature":
				want, s.signed = "thought", true
				out.signature = delta.Get("signature").String()
			case "arguments_delta":
				want = "function_call"
				if s.call >= 0 {
					out.calls[s.call].args += delta.Get("arguments").String()
				}
			default:
				out.violate("frame %d: unexpected delta type %q", i, delta.Get("type").String())
			}
			if want != "" && want != s.kind {
				out.violate("frame %d: %s delta in a %s step", i, delta.Get("type").String(), s.kind)
			}
		case "step.stop":
			s := steps[index]
			if s == nil || s.stopped {
				out.violate("frame %d: step.stop for step %d, which is not open", i, index)
				continue
			}
			s.stopped = true
			// [I-DOC] step.delta "arguments_delta: (Partial) JSON string for function call arguments. Must be
			// accumulated across deltas";step.stop "Marks the end of a step."
			if s.call >= 0 {
				out.closeCall(s.call, i)
			}
		case "interaction.completed":
			out.terminal = true
			out.finishes++
			interaction := v.Get("interaction")
			out.finish = interaction.Get("status").String()
			if u := interaction.Get("usage"); u.IsObject() {
				out.usage = true
				out.input = u.Get("total_input_tokens").Int()
				out.output = u.Get("total_output_tokens").Int() + u.Get("total_thought_tokens").Int()
				out.total = u.Get("total_tokens").Int()
			}
		default:
			out.violate("frame %d: unexpected event %q", i, typ)
		}
	}
	for _, index := range order {
		if s := steps[index]; !s.stopped {
			out.open = append(out.open, fmt.Sprintf("step %d (%s)", index, s.kind))
		}
	}
	return out
}

func lifecycleFail(rt *rapid.T, src, dst convPBTSpec, out lifecycleOutput, problems []string) {
	if len(problems) > 0 {
		rt.Fatalf("%s -> %s\n- %s\ntarget frames:%s", src.codec, dst.codec, strings.Join(problems, "\n- "), out.dump())
	}
}

func lifecycleWireFinish(codec string, unified v4.LanguageModelFinishReasonUnified) string {
	var stop, length, toolCalls string
	switch codec {
	case "anthropic_messages":
		stop, length, toolCalls = "end_turn", "max_tokens", "tool_use"
	case "openai_chat":
		stop, length, toolCalls = "stop", "length", "tool_calls"
	case "openai_responses", "xai_responses":
		stop, length, toolCalls = "response.completed/completed/", "response.incomplete/incomplete/max_output_tokens", "response.completed/completed/"
	case "google_generate_content":
		stop, length, toolCalls = "STOP", "MAX_TOKENS", "STOP"
	default:
		stop, length, toolCalls = "completed", "incomplete", "requires_action"
	}
	switch unified {
	case v4.LanguageModelFinishReasonUnifiedLength:
		return length
	case v4.LanguageModelFinishReasonUnifiedToolCalls:
		return toolCalls
	}
	return stop
}

func lifecycleSignature(codec string) string {
	md := convPBTReasoningMeta()
	switch codec {
	case "anthropic_messages":
		return gjson.GetBytes(md["anthropic"], "signature").String()
	case "openai_responses":
		return gjson.GetBytes(md["openai"], "reasoningEncryptedContent").String()
	case "xai_responses":
		return gjson.GetBytes(md["xai"], "reasoningEncryptedContent").String()
	case "google_generate_content":
		return gjson.GetBytes(md["google"], "thoughtSignature").String()
	case "google_interactions":
		return gjson.GetBytes(md["google"], "signature").String()
	}
	return ""
}

func TestPropertyStreamLifecycleCompleteStream(t *testing.T) {
	forEachLifecyclePair(t, nil, func(rt *rapid.T, src, dst convPBTSpec) {
		m := drawLifecycleModel(rt, 0, false)
		trailingUsage := rapid.Bool().Draw(rt, "usage_on_a_trailing_frame")
		body, tail := lifecycleSourceStream(rt, src, m)
		if trailingUsage && src.codec == "openai_chat" {
			tail = lifecycleSplitChatUsage(rt, tail)
		}
		_, out := lifecycleConvert(rt, src, dst, slices.Concat(body, tail))

		problems := slices.Concat(out.violations, out.malformed)
		add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
		if len(out.open) > 0 {
			add("left open at the end of the stream: %s", strings.Join(out.open, ", "))
		}
		if len(out.errors) > 0 {
			add("the stream carries %d error frames", len(out.errors))
		}
		if !out.terminal {
			add("the stream has no terminal event")
		}

		if dst.codec != "anthropic_messages" && out.finishes != 1 {
			add("finish signals = %d, want 1", out.finishes)
		}
		if (dst.codec == "openai_chat" || dst.codec == "google_interactions") && !out.done {
			add("the stream does not end with [DONE]")
		}

		if out.text != m.text() {
			add("text = %q, want %q", out.text, m.text())
		}
		if dst.codec != "openai_chat" && out.reasoning != m.thought() {
			add("reasoning text = %q, want %q", out.reasoning, m.thought())
		}
		if len(out.calls) != len(m.calls) {
			add("tool calls = %d, want %d", len(out.calls), len(m.calls))
		}
		for i, want := range m.calls {
			if i >= len(out.calls) {
				break
			}
			got := out.calls[i]
			if got.id != want.id || got.name != want.name {
				add("tool call %d = %s %s, want %s %s", i, got.id, got.name, want.id, want.name)
			}
			if !got.closed {
				add("tool call %d (%s) is never closed", i, got.id)
			}
			if !lifecycleJSONEqual(got.args, want.args) {
				add("tool call %d (%s) arguments = %s, want %s", i, got.id, got.args, want.args)
			}
		}

		if dst.codec != "google_interactions" || m.finish != v4.LanguageModelFinishReasonUnifiedToolCalls {
			if want := lifecycleWireFinish(dst.codec, m.finish); out.finish != want {
				add("finish reason = %q, want %q for %s", out.finish, want, m.finish)
			}
		}

		switch {
		case !out.usage:
			add("the stream carries no usage")
		case out.input != m.input || out.output != m.output:
			add("usage input/output = %d/%d, want %d/%d", out.input, out.output, m.input, m.output)
		case dst.codec != "anthropic_messages" && out.total != m.input+m.output:
			add("usage total = %d, want %d", out.total, m.input+m.output)
		}
		lifecycleFail(rt, src, dst, out, problems)
	})
}

func TestPropertyStreamLifecycleInteractionsRequiresAction(t *testing.T) {
	forEachLifecyclePair(t, lifecycleTargets("google_interactions"), func(rt *rapid.T, src, dst convPBTSpec) {
		m := drawLifecycleModel(rt, 1, false)
		body, tail := lifecycleSourceStream(rt, src, m)
		_, out := lifecycleConvert(rt, src, dst, slices.Concat(body, tail))
		var problems []string
		if len(out.calls) == 0 || out.finish != "requires_action" {
			problems = append(problems, fmt.Sprintf("%d function_call steps, interaction status = %q, want requires_action", len(out.calls), out.finish))
		}
		lifecycleFail(rt, src, dst, out, problems)
	})
}

func TestPropertyStreamLifecycleChatUsageChunk(t *testing.T) {
	forEachLifecyclePair(t, lifecycleTargets("openai_chat"), func(rt *rapid.T, src, dst convPBTSpec) {
		m := drawLifecycleModel(rt, 0, false)
		body, tail := lifecycleSourceStream(rt, src, m)
		_, out := lifecycleConvert(rt, src, dst, slices.Concat(body, tail))
		var problems []string
		if out.usageFrames != 1 {
			problems = append(problems, fmt.Sprintf("%d chunks carry usage, want 1", out.usageFrames))
		}
		if out.usageWithChoices {
			problems = append(problems, "the chunk that carries usage has a non-empty choices array")
		}
		if out.usageFrames > 0 && (!out.done || out.usageFrame != len(out.frames)-2) {
			problems = append(problems, fmt.Sprintf("the usage chunk is frame %d of %d, want the chunk right before [DONE]", out.usageFrame, len(out.frames)))
		}
		lifecycleFail(rt, src, dst, out, problems)
	})
}

func TestPropertyStreamLifecycleSameFormatKeepsReasoningSignature(t *testing.T) {
	sameFormat := func(src, dst convPBTSpec) bool { return src.codec == dst.codec && lifecycleSignature(dst.codec) != "" }
	forEachLifecyclePair(t, sameFormat, func(rt *rapid.T, src, dst convPBTSpec) {
		m := drawLifecycleModel(rt, 0, true)
		body, tail := lifecycleSourceStream(rt, src, m)
		_, out := lifecycleConvert(rt, src, dst, slices.Concat(body, tail))
		var problems []string
		if want := lifecycleSignature(dst.codec); out.signature != want {
			problems = append(problems, fmt.Sprintf("reasoning signature = %q, want %q", out.signature, want))
		}
		lifecycleFail(rt, src, dst, out, problems)
	})
}

func TestPropertyStreamLifecycleCutUpstream(t *testing.T) {
	forEachLifecyclePair(t, nil, func(rt *rapid.T, src, dst convPBTSpec) {
		m := drawLifecycleModel(rt, 0, false)
		body, _ := lifecycleSourceStream(rt, src, m)
		cut := rapid.IntRange(1, len(body)).Draw(rt, "frames_before_the_cut")
		events, out := lifecycleConvert(rt, src, dst, body[:cut])

		problems := slices.Clone(out.violations)
		add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
		open := out.open
		if dst.codec == "google_interactions" {
			open = slices.DeleteFunc(slices.Clone(open), func(s string) bool { return strings.HasSuffix(s, "(function_call)") })
		}
		if len(open) > 0 {
			add("left open after the encoder is closed: %s", strings.Join(open, ", "))
		}
		if (dst.codec == "openai_chat" || dst.codec == "google_interactions") && !out.done {
			add("the stream does not end with [DONE]")
		}
		if len(out.errors) != 1 {
			add("error frames = %d, want 1 for a stream cut before its terminal frame", len(out.errors))
		}
		for _, e := range out.errors {
			if e.message == "" {
				add("the error frame has no message")
			}
		}
		switch dst.codec {
		case "openai_responses", "xai_responses":
			if !out.terminal || out.finishes != 1 || !strings.HasPrefix(out.finish, "response.failed/failed/") {
				add("terminal events = %d (%s), want a single response.failed", out.finishes, out.finish)
			}
		default:
			if out.terminal || out.finishes != 0 {
				add("the cut stream ends with the normal terminal sequence (finish %q)", out.finish)
			}
		}
		if dst.codec == "openai_chat" && out.usageFrames != 0 {
			add("the cut stream carries %d usage chunks", out.usageFrames)
		}
		var received strings.Builder
		for _, ev := range events {
			if ev.Type == v4.LanguageModelStreamPartTypeTextDelta {
				received.WriteString(structure.Deref(ev.Delta))
			}
		}
		if out.text != received.String() {
			add("text = %q, the upstream delivered %q before the cut", out.text, received.String())
		}
		if !strings.HasPrefix(m.text(), out.text) {
			add("text %q is not a prefix of the model text %q", out.text, m.text())
		}
		lifecycleFail(rt, src, dst, out, problems)
	})
}

func TestPropertyStreamLifecycleCutUpstreamToolCalls(t *testing.T) {
	marked := func(_, dst convPBTSpec) bool { return dst.codec != "openai_chat" }
	forEachLifecyclePair(t, marked, func(rt *rapid.T, src, dst convPBTSpec) {
		m := drawLifecycleModel(rt, 1, false)
		body, _ := lifecycleSourceStream(rt, src, m)
		cut := rapid.IntRange(1, len(body)).Draw(rt, "frames_before_the_cut")
		_, out := lifecycleConvert(rt, src, dst, body[:cut])

		problems := slices.Clone(out.malformed)
		for _, got := range out.calls {
			if !got.closed {
				continue
			}
			n := slices.IndexFunc(m.calls, func(c lifecycleCall) bool { return c.id == got.id })
			switch {
			case n < 0:
				problems = append(problems, fmt.Sprintf("tool call %s is not a call of the model", got.id))
			case !lifecycleJSONEqual(got.args, m.calls[n].args):
				problems = append(problems, fmt.Sprintf("tool call %s is closed with arguments %s, the model's arguments are %s", got.id, got.args, m.calls[n].args))
			}
		}
		lifecycleFail(rt, src, dst, out, problems)
	})
}

func TestPropertyStreamLifecycleUpstreamError(t *testing.T) {
	forEachLifecyclePair(t, nil, func(rt *rapid.T, src, dst convPBTSpec) {
		frames, text, message := lifecycleErrorStream(rt, src)
		_, out := lifecycleConvert(rt, src, dst, frames)

		var problems []string
		add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
		if len(out.errors) != 1 {
			add("error frames = %d, want 1", len(out.errors))
		}
		for _, e := range out.errors {
			if e.message != message {
				add("error message = %q, want %q", e.message, message)
			}
			switch dst.codec {
			case "anthropic_messages":
				if e.event != "error" || e.kind == "" {
					add("error frame has SSE event %q and error.type %q", e.event, e.kind)
				}
			case "openai_responses", "xai_responses":
				if e.event != "response.failed" || e.kind != "failed" || e.code == "" {
					add("error frame is %s with response.status %q and error.code %q", e.event, e.kind, e.code)
				}
				if !out.terminal || out.finishes != 1 {
					add("response.failed is not the single terminal event")
				}
			case "google_interactions":
				if e.event != "error" {
					add("error frame has SSE event %q", e.event)
				}
			}
		}
		if (dst.codec == "openai_chat" || dst.codec == "google_interactions") && !out.done {
			add("the stream does not end with [DONE]")
		}
		if out.text != text {
			add("text = %q, the upstream delivered %q before the error", out.text, text)
		}
		lifecycleFail(rt, src, dst, out, problems)
	})
}

var lifecycleAnthropicErrorTypes = []string{
	"api_error", "authentication_error", "billing_error", "invalid_request_error", "not_found_error", "overloaded_error",
	"permission_error", "rate_limit_error", "timeout_error",
}

var lifecycleResponsesErrorCodes = []string{
	"server_error", "rate_limit_exceeded", "invalid_prompt", "data_residency_mismatch", "bio_policy", "misalignment_policy_violation",
	"vector_store_timeout", "invalid_image", "invalid_image_format", "invalid_base64_image", "invalid_image_url", "image_too_large",
	"image_too_small", "image_parse_error", "image_content_policy_violation", "invalid_image_mode", "image_file_too_large",
	"unsupported_image_media_type", "empty_image_file", "failed_to_download_image", "image_file_not_found",
}

func TestPropertyStreamLifecycleUpstreamErrorVocabulary(t *testing.T) {
	forEachLifecyclePair(t, lifecycleTargets("anthropic_messages", "openai_responses"), func(rt *rapid.T, src, dst convPBTSpec) {
		frames, _, _ := lifecycleErrorStream(rt, src)
		_, out := lifecycleConvert(rt, src, dst, frames)
		var problems []string
		for _, e := range out.errors {
			switch {
			case dst.codec == "anthropic_messages" && !slices.Contains(lifecycleAnthropicErrorTypes, e.kind):
				problems = append(problems, fmt.Sprintf("error.type = %q is not an Anthropic error type", e.kind))
			case dst.codec == "openai_responses" && !slices.Contains(lifecycleResponsesErrorCodes, e.code):
				problems = append(problems, fmt.Sprintf("response.error.code = %q is not a ResponseErrorCode", e.code))
			}
		}
		if len(out.errors) == 0 {
			problems = append(problems, "the stream carries no error frame")
		}
		lifecycleFail(rt, src, dst, out, problems)
	})
}

var lifecycleOpaquePayloads = []string{"b3BhcXVlLXRlYXBvdA==", "b3BhcXVlLWxhbXA=", "b3BhcXVlLWJvb2s="}

func lifecycleOpaqueMeta(payload string) map[string]json.RawMessage {
	quoted, _ := json.Marshal(payload)
	q := string(quoted)
	return map[string]json.RawMessage{
		"anthropic": json.RawMessage(`{"redactedData":` + q + `}`),
		"openai":    json.RawMessage(`{"itemId":"rs_lamp_1","reasoningEncryptedContent":` + q + `}`),
		"xai":       json.RawMessage(`{"itemId":"rs_lamp_1","reasoningEncryptedContent":` + q + `}`),
		"google":    json.RawMessage(`{"thoughtSignature":` + q + `,"signature":` + q + `}`),
	}
}

func lifecycleFramesContain(frames []structure.Frame, s string) bool {
	for _, f := range frames {
		if strings.Contains(string(f.Data), s) {
			return true
		}
	}
	return false
}

func TestPropertyStreamLifecycleOpaqueReasoning(t *testing.T) {
	for _, spec := range lifecycleSpecs {
		t.Run(spec.codec+"/"+spec.endpoint, func(t *testing.T) {
			rapid.Check(t, func(rt *rapid.T) {
				payload := rapid.SampledFrom(lifecycleOpaquePayloads).Draw(rt, "payload")
				text := lifecycleChunk(rt, "text")
				md := lifecycleOpaqueMeta(payload)
				start := lifecyclePart(v4.LanguageModelStreamPartTypeReasoningStart, "reasoning_0")
				end := lifecyclePart(v4.LanguageModelStreamPartTypeReasoningEnd, "reasoning_0")
				start.ProviderMetadata, end.ProviderMetadata = md, md
				usage := v4.LanguageModelUsage{
					InputTokens:  v4.LanguageModelUsageInputTokens{Total: structure.Ptr(int64(7)), NoCache: structure.Ptr(int64(7))},
					OutputTokens: v4.LanguageModelUsageOutputTokens{Total: structure.Ptr(int64(5)), Text: structure.Ptr(int64(5))},
				}
				finish := lifecyclePart(v4.LanguageModelStreamPartTypeFinish, "")
				finish.FinishReason = &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop}
				finish.LanguageModelStreamPart.Usage = &usage
				events := []*composite.StreamEvent{lifecycleMetadata(spec), start, end}
				events = append(events, lifecycleText([]string{text}, true)...)
				events = append(events, finish)

				body, tail := lifecycleEncode(rt, spec, events, true)
				frames := append(body, tail...)
				_, out := lifecycleConvert(rt, spec, spec, frames)

				resp := &composite.Response{Kind: composite.KindLanguage, Language: &composite.LanguageResponse{
					LanguageModelGenerateResult: v4.LanguageModelGenerateResult{FinishReason: v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop}, Usage: usage, Warnings: []v4.SharedWarning{}},
					Content: []composite.Content{
						{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeReasoning, Text: structure.Ptr(""), ProviderMetadata: md}},
						{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeText, Text: structure.Ptr(text)}},
					},
				}}
				wire, _, err := lifecycleCodec(rt, spec).EncodeResponse(structure.Call{Model: spec.model, Endpoint: spec.endpoint, ClientCodec: spec.codec}, resp)
				if err != nil {
					rt.Fatalf("%s EncodeResponse: %v", spec.codec, err)
				}

				inStream, inBody := lifecycleFramesContain(frames, payload), strings.Contains(string(wire.Body), payload)
				problems := slices.Clone(out.violations)
				if inStream != inBody {
					problems = append(problems, fmt.Sprintf("opaque reasoning in the stream = %v, in the non-streaming answer = %v (%s)", inStream, inBody, wire.Body))
				}
				if spec.codec != "google_generate_content" && inStream && !lifecycleFramesContain(out.frames, payload) {
					problems = append(problems, "opaque reasoning is lost after decoding the stream and encoding it again")
				}
				switch spec.codec {
				case "openai_responses", "xai_responses":
					if !inStream {
						problems = append(problems, "the stream has no reasoning item carrying encrypted_content")
					}
					for i, f := range frames {
						if strings.HasPrefix(f.Event, "response.reasoning_summary") {
							problems = append(problems, fmt.Sprintf("frame %d: %s for a reasoning item without a summary part", i, f.Event))
						}
						if item := gjson.GetBytes(f.Data, "item"); f.Event == "response.output_item.done" && item.Get("type").String() == "reasoning" && len(item.Get("summary").Array()) != 0 {
							problems = append(problems, fmt.Sprintf("frame %d: reasoning item summary = %s, want an empty array", i, item.Get("summary").Raw))
						}
					}
				case "anthropic_messages", "google_generate_content":
					if !inStream {
						problems = append(problems, "the stream does not carry the opaque reasoning")
					}
				}
				if len(problems) > 0 {
					out.frames = frames
				}
				lifecycleFail(rt, spec, spec, out, problems)
			})
		})
	}
}
