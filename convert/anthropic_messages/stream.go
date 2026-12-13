// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages

import (
	"encoding/json"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func event(t v4.LanguageModelStreamPartType) *composite.StreamEvent {
	return &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: t}}
}

type openBlock struct {
	name             string
	input            strings.Builder
	providerExecuted bool
}

type usageAccumulator struct {
	usage map[string]json.RawMessage
	raw   structure.Object
}

func newUsageAccumulator(structure.Call) structure.StreamDecoder {
	return &usageAccumulator{usage: map[string]json.RawMessage{}}
}

func (a *usageAccumulator) DecodeFrame(f structure.Frame, out *structure.StreamDecodeOutput) error {
	if !gjson.ValidBytes(f.Data) {
		return nil
	}
	v := gjson.ParseBytes(f.Data)
	var u gjson.Result
	switch v.Get("type").String() {
	case "message_start":
		u = v.Get("message.usage")
	case "message_delta":
		u = v.Get("usage")
	default:
		return nil
	}
	if !u.IsObject() {
		return nil
	}
	start := v.Get("type").String() == "message_start"
	if start {
		clear(a.usage)
		a.raw = nil
	}
	a.raw = mergeUsage(a.raw, u)
	for k, val := range u.Map() {

		if start && (k == "output_tokens" || k == "output_tokens_details" || k == "iterations") {
			continue
		}
		if val.Type == gjson.Null || (!start && catalog.KeepAnthropicStartInput(k, val, gjson.ParseBytes(a.usage[k]))) {
			continue
		}
		a.usage[k] = json.RawMessage(val.Raw)
	}
	if start {
		for _, k := range []string{"cache_creation_input_tokens", "cache_read_input_tokens"} {
			if !u.Get(k).Exists() || u.Get(k).Type == gjson.Null {
				a.usage[k] = json.RawMessage("0")
			}
		}
	}
	merged, err := structure.MarshalRaw(a.usage)
	if err != nil {
		return err
	}
	usage, x := usageOf(gjson.ParseBytes(merged))
	usage.Raw = rawJSON(a.raw)
	ur, err := structure.MarshalRaw(usage)
	if err != nil {
		return err
	}
	out.SetFinish("usage", ur)
	xr, err := structure.MarshalRaw(x)
	if err != nil {
		return err
	}
	out.SetFinish("ext.UsageExtension", xr)
	return nil
}

func (a *usageAccumulator) Close(*structure.StreamDecodeOutput) error { return nil }

type eventEncoder struct {
	call      structure.Call
	id        string
	model     string
	started   bool
	next      int
	open      string // "" / text / thinking / server_tool_use
	openIndex int
	openTool  string
	signature string
	tools     map[string]*openBlock

	gatewayCalls map[string]bool
	done         bool
}

func newEventEncoder(call structure.Call) structure.StreamEncoder {
	return &eventEncoder{call: call, model: call.Model, tools: map[string]*openBlock{}, gatewayCalls: map[string]bool{}}
}

func (e *eventEncoder) frame(out *structure.StreamEncodeOutput, typ string, v map[string]any) error {
	v["type"] = typ
	b, err := structure.MarshalRaw(v)
	if err != nil {
		return err
	}
	out.Frames = append(out.Frames, structure.Frame{Event: typ, Data: b})
	return nil
}

func (e *eventEncoder) ensureStarted(out *structure.StreamEncodeOutput) error {
	if e.started {
		return nil
	}
	e.started = true
	if e.id == "" {
		e.id = "msg_" + structure.GenerateID()
	}
	return e.frame(out, "message_start", map[string]any{"message": map[string]any{
		"id": e.id, "type": "message", "role": "assistant", "model": e.model, "content": []any{},
		"stop_reason": nil, "stop_sequence": nil, "stop_details": nil, "container": nil, "diagnostics": nil,
		"usage": map[string]any{
			"input_tokens": 0, "output_tokens": 0, "cache_creation_input_tokens": nil, "cache_read_input_tokens": nil,
			"cache_creation": nil, "inference_geo": nil, "output_tokens_details": nil, "server_tool_use": nil, "service_tier": nil,
			"speed": nil,
		},
	}})
}

func (e *eventEncoder) closeOpen(out *structure.StreamEncodeOutput) error {
	if e.open == "" {
		return nil
	}
	if e.open == "thinking" && e.signature != "" {
		if err := e.frame(out, "content_block_delta", map[string]any{"index": e.openIndex, "delta": map[string]any{"type": "signature_delta", "signature": e.signature}}); err != nil {
			return err
		}
	}
	e.open, e.signature, e.openTool = "", "", ""
	return e.frame(out, "content_block_stop", map[string]any{"index": e.openIndex})
}

func (e *eventEncoder) openBlockOf(out *structure.StreamEncodeOutput, kind string, cb map[string]any) error {
	if e.open == kind {
		return nil
	}
	if err := e.closeOpen(out); err != nil {
		return err
	}
	e.open, e.openIndex = kind, e.next
	e.next++
	return e.frame(out, "content_block_start", map[string]any{"index": e.openIndex, "content_block": cb})
}

func nativeOf(evt *composite.StreamEvent) gjson.Result {
	if evt.Ext == nil {
		return gjson.Result{}
	}
	if evt.Ext.ServerToolCall != nil {
		return gjson.ParseBytes(evt.Ext.ServerToolCall.Native)
	}
	if evt.Ext.ServerToolResult != nil {
		return gjson.ParseBytes(evt.Ext.ServerToolResult.Native)
	}
	return gjson.Result{}
}

func (e *eventEncoder) writeNative(out *structure.StreamEncodeOutput, block gjson.Result) error {
	cb, err := nativeObject(block)
	if err != nil || cb == nil {
		return err
	}
	return e.writeBlock(out, cb)
}

func (e *eventEncoder) openGatewayCall(out *structure.StreamEncodeOutput, call *ext.ServerToolCall) error {
	if err := e.ensureStarted(out); err != nil {
		return err
	}
	if err := e.closeOpen(out); err != nil {
		return err
	}
	e.gatewayCalls[call.ID] = true
	e.open, e.openIndex, e.openTool = "server_tool_use", e.next, call.ID
	e.next++
	cb := map[string]any{"type": "server_tool_use", "id": call.ID, "name": gatewayCallName(call), "input": map[string]any{}}
	return e.frame(out, "content_block_start", map[string]any{"index": e.openIndex, "content_block": cb})
}

func (e *eventEncoder) gatewayInput(out *structure.StreamEncodeOutput, id, delta string) error {
	if e.open != "server_tool_use" || e.openTool != id || delta == "" {
		return nil
	}
	return e.frame(out, "content_block_delta", map[string]any{"index": e.openIndex, "delta": map[string]any{"type": "input_json_delta", "partial_json": delta}})
}

func (e *eventEncoder) encodeCitations(out *structure.StreamEncodeOutput, evt *composite.StreamEvent) error {
	if e.open != "text" || evt.Ext == nil {
		return nil
	}
	closeAfter := false
	for _, c := range evt.Ext.Citation {
		switch {
		case structure.IsGatewayCitation(c):
			if err := e.frame(out, "content_block_delta", map[string]any{"index": e.openIndex, "delta": map[string]any{"type": "citations_delta", "citation": gatewayCitation(c)}}); err != nil {
				return err
			}
			closeAfter = true
		case structure.IsAnthropicCitation(c.Native):
			if err := e.frame(out, "content_block_delta", map[string]any{"index": e.openIndex, "delta": map[string]any{"type": "citations_delta", "citation": json.RawMessage(c.Native)}}); err != nil {
				return err
			}
		}
	}
	if closeAfter {
		return e.closeOpen(out)
	}
	return nil
}

func (e *eventEncoder) writeBlock(out *structure.StreamEncodeOutput, cb map[string]any) error {
	if err := e.ensureStarted(out); err != nil {
		return err
	}
	if err := e.closeOpen(out); err != nil {
		return err
	}
	idx := e.next
	e.next++
	if err := e.frame(out, "content_block_start", map[string]any{"index": idx, "content_block": cb}); err != nil {
		return err
	}
	return e.frame(out, "content_block_stop", map[string]any{"index": idx})
}

func (e *eventEncoder) EncodeEvent(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	if e.done {
		return nil
	}
	switch evt.Type {
	case v4.LanguageModelStreamPartTypeResponseMetadata:
		if evt.ID != nil && *evt.ID != "" && !e.started {
			e.id = *evt.ID
		}
		if m := structure.ResponseModel(evt); m != "" && !e.started {
			e.model = m
		}
	case v4.LanguageModelStreamPartTypeTextStart:
		if e.open == "text" {
			return e.closeOpen(out)
		}
	case v4.LanguageModelStreamPartTypeTextDelta:
		if structure.Deref(evt.Delta) == "" {
			return nil
		}
		if err := e.ensureStarted(out); err != nil {
			return err
		}
		if err := e.openBlockOf(out, "text", plainTextBlock("")); err != nil {
			return err
		}
		return e.frame(out, "content_block_delta", map[string]any{"index": e.openIndex, "delta": map[string]any{"type": "text_delta", "text": *evt.Delta}})
	case v4.LanguageModelStreamPartTypeFile:

		g, ok := structure.GeneratedStreamImageOf(structure.Deref(evt.MediaType), evt.Data)
		if !ok {
			return nil
		}
		text := &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, Delta: structure.Ptr(g.Markdown())}}
		return e.EncodeEvent(text, out)
	case v4.LanguageModelStreamPartTypeTextEnd:
		if e.open == "text" {
			return e.closeOpen(out)
		}
	case v4.LanguageModelStreamPartTypeReasoningStart:
		if sig := structure.AnthropicResponseThinkingOption(evt.ProviderMetadata, "signature", e.call); sig.Exists() {
			e.signature = sig.String()
		}
		if r := structure.AnthropicThinkingOption(evt.ProviderMetadata, "redactedData", e.call.Endpoint); r.Exists() {
			if err := e.ensureStarted(out); err != nil {
				return err
			}
			if err := e.closeOpen(out); err != nil {
				return err
			}
			idx := e.next
			e.next++
			if err := e.frame(out, "content_block_start", map[string]any{"index": idx, "content_block": map[string]any{"type": "redacted_thinking", "data": r.String()}}); err != nil {
				return err
			}
			return e.frame(out, "content_block_stop", map[string]any{"index": idx})
		}
	case v4.LanguageModelStreamPartTypeReasoningDelta:
		if sig := structure.AnthropicResponseThinkingOption(evt.ProviderMetadata, "signature", e.call); sig.Exists() {
			e.signature = sig.String()
		}
		if structure.Deref(evt.Delta) == "" {
			return nil
		}
		if err := e.ensureStarted(out); err != nil {
			return err
		}
		if err := e.openBlockOf(out, "thinking", map[string]any{"type": "thinking", "thinking": "", "signature": ""}); err != nil {
			return err
		}
		return e.frame(out, "content_block_delta", map[string]any{"index": e.openIndex, "delta": map[string]any{"type": "thinking_delta", "thinking": *evt.Delta}})
	case v4.LanguageModelStreamPartTypeReasoningEnd:
		if sig := structure.AnthropicResponseThinkingOption(evt.ProviderMetadata, "signature", e.call); sig.Exists() {
			e.signature = sig.String()
		}
		if e.open != "thinking" && e.signature != "" {
			if err := e.ensureStarted(out); err != nil {
				return err
			}
			if err := e.openBlockOf(out, "thinking", map[string]any{"type": "thinking", "thinking": "", "signature": ""}); err != nil {
				return err
			}
		}
		if e.open == "thinking" {
			return e.closeOpen(out)
		}
		return nil
	case v4.LanguageModelStreamPartTypeToolInputStart:
		if call := structure.StreamGatewayCall(evt.Ext); call != nil {
			return e.openGatewayCall(out, call)
		}
		e.tools[structure.Deref(evt.ID)] = &openBlock{name: structure.Deref(evt.ToolName), providerExecuted: structure.ProviderExecuted(evt)}
	case v4.LanguageModelStreamPartTypeToolInputDelta:
		if e.gatewayCalls[structure.Deref(evt.ID)] {
			return e.gatewayInput(out, structure.Deref(evt.ID), structure.Deref(evt.Delta))
		}
		if b := e.tools[structure.Deref(evt.ID)]; b != nil {
			b.input.WriteString(structure.Deref(evt.Delta))
		}
	case v4.LanguageModelStreamPartTypeToolInputEnd:
		if e.open == "server_tool_use" && e.openTool == structure.Deref(evt.ID) {
			return e.closeOpen(out)
		}
	case v4.LanguageModelStreamPartTypeToolCall:
		if evt.Interrupted {
			delete(e.tools, structure.Deref(evt.ToolCallID))
			return nil
		}
		return e.toolCall(evt, out)
	case v4.LanguageModelStreamPartTypeToolResult:
		if result := structure.StreamGatewayResult(evt.Ext); result != nil {
			return e.writeBlock(out, gatewayResultBlock(result))
		}
		if !structure.Deref(evt.ProviderExecuted) && (evt.Ext == nil || evt.Ext.ServerToolResult == nil) {
			return nil
		}
		return e.writeNative(out, nativeOf(evt))
	case v4.LanguageModelStreamPartTypeSource:
		return e.encodeCitations(out, evt)
	case v4.LanguageModelStreamPartTypeFinish:
		if evt.Interrupted {
			if err := e.closeOpen(out); err != nil {
				return err
			}
			e.done = true
			return e.frame(out, "error", map[string]any{"error": map[string]any{"type": "api_error", "message": "upstream stream ended before the response was complete"}})
		}
		if err := e.ensureStarted(out); err != nil {
			return err
		}
		if err := e.closeOpen(out); err != nil {
			return err
		}
		if err := e.frame(out, "message_delta", map[string]any{"delta": map[string]any{"stop_reason": nil, "stop_sequence": nil, "stop_details": nil, "container": nil}, "usage": map[string]any{"output_tokens": 0}}); err != nil {
			return err
		}
		out.FinishCarrier = len(out.Frames) - 1
		e.done = true
		return e.frame(out, "message_stop", map[string]any{})
	case v4.LanguageModelStreamPartTypeError:

		if err := e.closeOpen(out); err != nil {
			return err
		}
		se := structure.ReadStreamError(evt.Error)
		e.done = true
		return e.frame(out, "error", map[string]any{"error": map[string]any{"type": StreamErrorType(se.Type, se.Status), "message": se.Message}})
	}
	return nil
}

func (e *eventEncoder) toolCall(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	id := structure.Deref(evt.ToolCallID)
	input := structure.Deref(evt.Input)
	providerExecuted := structure.Deref(evt.ProviderExecuted)
	if b := e.tools[id]; b != nil {
		if strings.TrimSpace(input) == "" {
			input = b.input.String()
		}
		providerExecuted = providerExecuted || b.providerExecuted
		delete(e.tools, id)
	}
	if call := structure.StreamGatewayCall(evt.Ext); call != nil {

		if e.gatewayCalls[call.ID] {
			return nil
		}
		if err := e.openGatewayCall(out, call); err != nil {
			return err
		}
		if err := e.gatewayInput(out, call.ID, string(gatewayCallInput(call))); err != nil {
			return err
		}
		return e.closeOpen(out)
	}
	if providerExecuted {

		return e.writeNative(out, nativeOf(evt))
	}
	if strings.TrimSpace(input) == "" {
		input = "{}"
	}
	if err := e.ensureStarted(out); err != nil {
		return err
	}
	if err := e.closeOpen(out); err != nil {
		return err
	}
	idx := e.next
	e.next++
	if err := e.frame(out, "content_block_start", map[string]any{"index": idx, "content_block": map[string]any{"type": "tool_use", "id": id, "name": structure.Deref(evt.ToolName), "input": map[string]any{}}}); err != nil {
		return err
	}
	if err := e.frame(out, "content_block_delta", map[string]any{"index": idx, "delta": map[string]any{"type": "input_json_delta", "partial_json": input}}); err != nil {
		return err
	}
	return e.frame(out, "content_block_stop", map[string]any{"index": idx})
}

func (e *eventEncoder) Close(*structure.StreamEncodeOutput) error { return nil }

type usageEncoder struct{}

func newUsageEncoder(structure.Call) structure.StreamEncoder { return usageEncoder{} }

func (usageEncoder) EncodeEvent(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	if evt.Type != v4.LanguageModelStreamPartTypeFinish || out.FinishCarrier < 0 {
		return nil
	}
	u := evt.LanguageModelStreamPart.Usage
	if u == nil {
		u = &v4.LanguageModelUsage{}
	}
	var x *ext.UsageExtension
	if evt.Ext != nil {
		x = evt.Ext.UsageExtension
	}
	w := &structure.Wire{Body: out.Frames[out.FinishCarrier].Data}
	if err := w.Set("usage", wireUsage(u, x)); err != nil {
		return err
	}
	out.Frames[out.FinishCarrier].Data = w.Body
	return nil
}

func (usageEncoder) Close(*structure.StreamEncodeOutput) error { return nil }

// Register handles register.
func Register(r *structure.Registry) {
	r.OutputReader("anthropic_messages", ReadStreamOutput)
	r.Func(pkgPath+"ConvertPrompt", ConvertPrompt)
	r.Func(pkgPath+"DecodePrompt", DecodePrompt)
	r.Func(pkgPath+"PrepareTools", PrepareTools)
	r.Func(pkgPath+"DecodeTools", DecodeTools)
	r.Func(pkgPath+"PrepareToolChoice", PrepareToolChoice)
	r.Func(pkgPath+"DecodeToolChoice", DecodeToolChoice)
	r.Func(pkgPath+"ConvertResponseFormat", ConvertResponseFormat)
	r.Func(pkgPath+"DecodeResponseFormat", DecodeResponseFormat)
	r.Func(pkgPath+"ApplyReasoning", ApplyReasoning)
	r.Func(pkgPath+"DecodeReasoning", DecodeReasoning)
	r.Func(pkgPath+"ApplyMaxTokens", ApplyMaxTokens)
	r.Func(pkgPath+"DecodeMaxTokens", DecodeMaxTokens)
	r.Func(pkgPath+"ApplySampling", ApplySampling)
	r.Func(pkgPath+"DecodeSampling", DecodeSampling)
	r.Func(pkgPath+"ApplyHeaders", ApplyHeaders)
	r.Func(pkgPath+"DecodeContent", DecodeContent)
	r.Func(pkgPath+"EncodeContent", EncodeContent)
	r.Func(pkgPath+"DecodeFinishReason", DecodeFinishReason)
	r.Func(pkgPath+"DecodeUsageTotals", DecodeUsageTotals)
	r.Func(pkgPath+"DecodeProviderMetadata", DecodeProviderMetadata)
	r.Func(pkgPath+"EncodeProviderMetadata", EncodeProviderMetadata)
	r.Decoder(pkgPath+"DecodeStreamEvent", newEventDecoder)
	r.Decoder(pkgPath+"AccumulateStreamUsage", newUsageAccumulator)
	r.Encoder(pkgPath+"EncodeStreamEvent", newEventEncoder)
	r.Encoder(pkgPath+"EncodeStreamUsage", newUsageEncoder)
}
