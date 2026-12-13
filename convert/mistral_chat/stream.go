// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mistralchat

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

func streamEvent(t v4.LanguageModelStreamPartType) *composite.StreamEvent {
	return &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: t}}
}

type streamToolAcc struct {
	id      string
	name    string
	args    strings.Builder
	started bool
	done    bool
}

type streamDecoder struct {
	metadataDone  bool
	textOpen      bool
	textID        string
	reasoningOpen bool
	reasoningID   string
	reasoningSig  string
	tools         map[int]*streamToolAcc
	usedToolIDs   map[string]bool
	usage         gjson.Result
	finishRaw     string
	hasError      bool
	ended         bool
	restoredTools map[string]string
}

func newStreamDecoder(call structure.Call) structure.StreamDecoder {
	return &streamDecoder{
		tools:         map[int]*streamToolAcc{},
		usedToolIDs:   map[string]bool{},
		restoredTools: restoredToolNamesFromCall(call),
	}
}

func (d *streamDecoder) DecodeFrame(f structure.Frame, out *structure.StreamDecodeOutput) error {
	trimmed := strings.TrimSpace(string(f.Data))
	if trimmed == "" || trimmed == "[DONE]" {
		if trimmed == "[DONE]" {
			d.ended = true
		}
		return nil
	}
	if !gjson.ValidBytes(f.Data) {
		d.hasError = true
		d.ended = true
		d.closeAllOpen(true, out)
		ev := streamEvent(v4.LanguageModelStreamPartTypeError)
		b, _ := json.Marshal(map[string]string{"message": trimmed})
		ev.Error = b
		out.Events = append(out.Events, ev)
		return d.recordFinish(out)
	}
	doc := gjson.ParseBytes(f.Data)
	if msg, isErr := ParseUpstreamError(doc); isErr {
		d.hasError = true
		d.ended = true
		d.closeAllOpen(true, out)
		ev := streamEvent(v4.LanguageModelStreamPartTypeError)
		b, _ := json.Marshal(map[string]string{"message": msg})
		ev.Error = b
		out.Events = append(out.Events, ev)
		return d.recordFinish(out)
	}
	if !d.metadataDone {
		id, model, created := doc.Get("id").String(), doc.Get("model").String(), doc.Get("created")
		if id != "" || model != "" || created.Int() != 0 {
			d.metadataDone = true
			ev := streamEvent(v4.LanguageModelStreamPartTypeResponseMetadata)
			if id != "" {
				ev.ID = structure.Ptr(id)
			}
			if model != "" {
				ev.ModelID = structure.Ptr(model)
			}
			if ts, ok := structure.UnixTimestamp(created); ok && created.Int() != 0 {
				ev.Timestamp = structure.Ptr(ts)
			}
			out.Events = append(out.Events, ev)
		}
	}

	choice := doc.Get("choices.0")
	if choice.Exists() {
		delta := choice.Get("delta")
		c := delta.Get("content")
		if c.Type == gjson.String && c.Str != "" {
			d.closeReasoning(out)
			d.emitText(c.Str, out)
		} else if c.IsArray() {
			for _, item := range c.Array() {
				switch item.Get("type").String() {
				case "thinking":
					d.closeText(out)
					sig := item.Get("signature").String()
					txt := extractThinkingChunkText(item)
					d.emitReasoning(txt, sig, out)
				case "text", "":
					if t := item.Get("text").String(); t != "" {
						d.closeReasoning(out)
						d.emitText(t, out)
					}
				}
			}
		}
		for idx, tc := range delta.Get("tool_calls").Array() {
			d.closeReasoning(out)
			d.closeText(out)
			slot := idx
			if tcIdx := tc.Get("index"); tcIdx.Type == gjson.Number {
				slot = int(tcIdx.Int())
			}
			acc := d.tools[slot]

			if acc != nil && acc.started && tc.Get("id").String() != "" && tc.Get("id").String() != acc.id && tc.Get("function.name").String() != "" {
				d.finishTool(acc, out)
				acc = nil
			}
			if acc == nil {
				acc = &streamToolAcc{}
				d.tools[slot] = acc
			}
			if id := tc.Get("id").String(); id != "" && acc.id == "" {
				if d.usedToolIDs[id] {
					id, _ = NormalizeToolCallID(structure.GenerateID(), nil)
				}
				d.usedToolIDs[id] = true
				acc.id = id
			}
			if name := tc.Get("function.name").String(); name != "" && acc.name == "" {
				if restored := d.restoredTools[name]; restored != "" {
					name = restored
				}
				acc.name = name
			}
			if !acc.started && acc.name != "" {
				if acc.id == "" {
					acc.id, _ = NormalizeToolCallID(structure.GenerateID(), nil)
					d.usedToolIDs[acc.id] = true
				}
				acc.started = true
				start := streamEvent(v4.LanguageModelStreamPartTypeToolInputStart)
				start.ID = structure.Ptr(acc.id)
				start.ToolName = structure.Ptr(acc.name)
				out.Events = append(out.Events, start)
			}
			argFrag := ""
			if a := tc.Get("function.arguments"); a.Type == gjson.String {
				argFrag = a.Str
			} else if a.IsObject() {
				argFrag = a.Raw
			}
			if argFrag != "" {
				acc.args.WriteString(argFrag)
				if acc.started {
					iev := streamEvent(v4.LanguageModelStreamPartTypeToolInputDelta)
					iev.ID = structure.Ptr(acc.id)
					iev.Delta = structure.Ptr(argFrag)
					out.Events = append(out.Events, iev)
				}
			}
		}
		if fr := choice.Get("finish_reason"); fr.Type == gjson.String && fr.Str != "" {
			d.finishRaw = fr.Str
			d.ended = true
		}
	}
	if u := doc.Get("usage"); u.IsObject() {
		d.usage = u
	}
	if d.usage.IsObject() || d.finishRaw != "" {
		return d.recordFinish(out)
	}
	return nil
}

func (d *streamDecoder) emitText(delta string, out *structure.StreamDecodeOutput) {
	if !d.textOpen {
		d.textOpen = true
		d.textID = "txt-0"
		st := streamEvent(v4.LanguageModelStreamPartTypeTextStart)
		st.ID = structure.Ptr(d.textID)
		out.Events = append(out.Events, st)
	}
	ev := streamEvent(v4.LanguageModelStreamPartTypeTextDelta)
	ev.ID = structure.Ptr(d.textID)
	ev.Delta = structure.Ptr(delta)
	out.Events = append(out.Events, ev)
}

func (d *streamDecoder) closeText(out *structure.StreamDecodeOutput) {
	if !d.textOpen {
		return
	}
	d.textOpen = false
	end := streamEvent(v4.LanguageModelStreamPartTypeTextEnd)
	end.ID = structure.Ptr(d.textID)
	out.Events = append(out.Events, end)
}

func (d *streamDecoder) emitReasoning(delta, sig string, out *structure.StreamDecodeOutput) {
	if !d.reasoningOpen {
		d.reasoningOpen = true
		d.reasoningID = "think-0"
		st := streamEvent(v4.LanguageModelStreamPartTypeReasoningStart)
		st.ID = structure.Ptr(d.reasoningID)
		out.Events = append(out.Events, st)
	}
	if sig != "" {
		d.reasoningSig = sig
	}
	if delta != "" || sig != "" {
		ev := streamEvent(v4.LanguageModelStreamPartTypeReasoningDelta)
		ev.ID = structure.Ptr(d.reasoningID)
		ev.Delta = structure.Ptr(delta)
		if sig != "" {
			if raw, err := structure.MarshalRaw(map[string]string{"signature": sig}); err == nil {
				ev.ProviderMetadata = map[string]json.RawMessage{namespace: raw}
			}
		}
		out.Events = append(out.Events, ev)
	}
}

func (d *streamDecoder) closeReasoning(out *structure.StreamDecodeOutput) {
	if !d.reasoningOpen {
		return
	}
	d.reasoningOpen = false
	end := streamEvent(v4.LanguageModelStreamPartTypeReasoningEnd)
	end.ID = structure.Ptr(d.reasoningID)
	if d.reasoningSig != "" {
		if raw, err := structure.MarshalRaw(map[string]string{"signature": d.reasoningSig}); err == nil {
			end.ProviderMetadata = map[string]json.RawMessage{namespace: raw}
		}
		d.reasoningSig = ""
	}
	out.Events = append(out.Events, end)
}

func (d *streamDecoder) finishTool(acc *streamToolAcc, out *structure.StreamDecodeOutput) {
	d.finishToolWithInterrupted(acc, false, out)
}

func (d *streamDecoder) finishToolWithInterrupted(acc *streamToolAcc, cutStream bool, out *structure.StreamDecodeOutput) {
	if acc == nil || !acc.started || acc.done {
		return
	}
	acc.done = true
	end := streamEvent(v4.LanguageModelStreamPartTypeToolInputEnd)
	end.ID = structure.Ptr(acc.id)
	out.Events = append(out.Events, end)

	rawInput := acc.args.String()
	trimmed := strings.TrimSpace(rawInput)
	callInterrupted := cutStream && !structure.CompleteArguments(rawInput)
	input := trimmed
	if input == "" || input == "null" {
		input = "{}"
	} else if !callInterrupted && !gjson.Valid(input) {
		if b, err := json.Marshal(rawInput); err == nil {
			input = string(b)
		}
	}
	call := streamEvent(v4.LanguageModelStreamPartTypeToolCall)
	call.ToolCallID = structure.Ptr(acc.id)
	call.ToolName = structure.Ptr(acc.name)
	call.Input = structure.Ptr(input)
	call.Interrupted = callInterrupted
	out.Events = append(out.Events, call)
}

func (d *streamDecoder) recordFinish(out *structure.StreamDecodeOutput) error {
	fr := v4.LanguageModelFinishReason{Unified: MapFinishReason(d.finishRaw)}
	if d.hasError {
		fr.Unified = v4.LanguageModelFinishReasonUnifiedError
	} else if d.finishRaw != "" {
		fr.Raw = structure.Ptr(d.finishRaw)
	}
	if raw, err := structure.MarshalRaw(fr); err == nil {
		out.SetFinish("finishReason", raw)
	}
	if d.usage.IsObject() {
		inTotal := d.usage.Get("prompt_tokens").Int()
		cached := d.usage.Get("prompt_tokens_details.cached_tokens").Int()
		outTotal := d.usage.Get("completion_tokens").Int()
		var u v4.LanguageModelUsage
		u.InputTokens.Total = structure.Ptr(inTotal)
		u.InputTokens.NoCache = structure.Ptr(max(inTotal-cached, 0))
		u.InputTokens.CacheRead = structure.Ptr(cached)
		u.OutputTokens.Total = structure.Ptr(outTotal)
		u.OutputTokens.Text = structure.Ptr(outTotal)
		u.Raw = json.RawMessage(d.usage.Raw)
		if raw, err := structure.MarshalRaw(u); err == nil {
			out.SetFinish("usage", raw)
		}
	}
	return nil
}

func (d *streamDecoder) closeAllOpen(cutStream bool, out *structure.StreamDecodeOutput) {
	d.closeReasoning(out)
	d.closeText(out)
	toolSlots := make([]int, 0, len(d.tools))
	for slot := range d.tools {
		toolSlots = append(toolSlots, slot)
	}
	slices.Sort(toolSlots)
	for _, slot := range toolSlots {
		d.finishToolWithInterrupted(d.tools[slot], cutStream, out)
	}
}

func (d *streamDecoder) Close(out *structure.StreamDecodeOutput) error {
	cutStream := !d.ended || d.hasError
	d.closeAllOpen(cutStream, out)
	fin := streamEvent(v4.LanguageModelStreamPartTypeFinish)
	fin.FinishReason = &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedOther}
	fin.LanguageModelStreamPart.Usage = &v4.LanguageModelUsage{}
	fin.Interrupted = !d.ended && !d.hasError
	out.Events = append(out.Events, fin)
	return d.recordFinish(out)
}

type streamEncoder struct {
	id                  string
	model               string
	created             int64
	sentRole            bool
	nextToolIdx         int
	toolIdxByID         map[string]int
	openTools           map[int]bool
	completedTools      int
	usedIDs             map[string]string
	emittedReasoningSig string
}

func newStreamEncoder(call structure.Call) structure.StreamEncoder {
	id := call.ResponseID
	if id == "" {
		id = "cmpl-" + structure.GenerateID()
	}
	return &streamEncoder{
		id:          id,
		model:       call.Model,
		created:     time.Now().Unix(),
		toolIdxByID: map[string]int{},
		openTools:   map[int]bool{},
		usedIDs:     map[string]string{},
	}
}

func (e *streamEncoder) emitChunk(out *structure.StreamEncodeOutput, delta map[string]any, finish *string, usage map[string]any) error {
	if !e.sentRole && delta != nil {
		delta["role"] = "assistant"
		e.sentRole = true
	}
	choice := map[string]any{
		"index": 0,
		"delta": delta,
	}
	if finish != nil {
		choice["finish_reason"] = *finish
	} else {
		choice["finish_reason"] = nil
	}
	chunk := map[string]any{
		"id":      e.id,
		"object":  "chat.completion.chunk",
		"created": e.created,
		"model":   e.model,
		"choices": []any{choice},
	}
	if usage != nil {
		chunk["usage"] = usage
	}
	b, err := json.Marshal(chunk)
	if err != nil {
		return err
	}
	out.Frames = append(out.Frames, structure.Frame{Data: b})
	return nil
}

func (e *streamEncoder) EncodeEvent(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	switch evt.Type {
	case v4.LanguageModelStreamPartTypeResponseMetadata:
		if !e.sentRole {
			if evt.ID != nil && *evt.ID != "" {
				e.id = *evt.ID
			}
			if evt.ModelID != nil && *evt.ModelID != "" {
				e.model = *evt.ModelID
			}
			if evt.Timestamp != nil {
				e.created = evt.Timestamp.Unix()
			}
		}
	case v4.LanguageModelStreamPartTypeReasoningStart:
		e.emittedReasoningSig = ""
		sig := structure.ProviderOption(evt.ProviderMetadata, "signature", namespace).String()
		if sig != "" {
			e.emittedReasoningSig = sig
			return e.emitChunk(out, map[string]any{"content": []contentChunk{{Type: "thinking", Signature: sig}}}, nil, nil)
		}
	case v4.LanguageModelStreamPartTypeReasoningDelta:
		txt := structure.Deref(evt.Delta)
		sig := structure.ProviderOption(evt.ProviderMetadata, "signature", namespace).String()
		if sig != "" && sig == e.emittedReasoningSig {
			sig = ""
		} else if sig != "" {
			e.emittedReasoningSig = sig
		}
		if txt == "" && sig == "" {
			return nil
		}
		chunk := contentChunk{Type: "thinking", Signature: sig}
		if txt != "" {
			chunk.Thinking = []thinkingText{{Type: "text", Text: txt}}
		}
		return e.emitChunk(out, map[string]any{"content": []contentChunk{chunk}}, nil, nil)
	case v4.LanguageModelStreamPartTypeReasoningEnd:
		sig := structure.ProviderOption(evt.ProviderMetadata, "signature", namespace).String()
		prev := e.emittedReasoningSig
		e.emittedReasoningSig = ""
		if sig == "" || sig == prev {
			return nil
		}
		return e.emitChunk(out, map[string]any{"content": []contentChunk{{Type: "thinking", Signature: sig}}}, nil, nil)
	case v4.LanguageModelStreamPartTypeTextDelta:
		txt := structure.Deref(evt.Delta)
		if txt == "" {
			return nil
		}
		return e.emitChunk(out, map[string]any{"content": txt}, nil, nil)
	case v4.LanguageModelStreamPartTypeToolInputStart:
		if structure.ProviderExecuted(evt) || structure.StreamGatewayCall(evt.Ext) != nil {
			return nil
		}
		origID := structure.Deref(evt.ID)
		normID, _ := NormalizeToolCallID(origID, e.usedIDs)
		idx := e.nextToolIdx
		e.nextToolIdx++
		e.toolIdxByID[origID] = idx
		e.openTools[idx] = true
		tc := map[string]any{
			"index": idx,
			"id":    normID,
			"type":  "function",
			"function": map[string]any{
				"name":      clientToolName(structure.Deref(evt.ToolName)),
				"arguments": "",
			},
		}
		return e.emitChunk(out, map[string]any{"tool_calls": []any{tc}}, nil, nil)
	case v4.LanguageModelStreamPartTypeToolInputDelta:
		origID := structure.Deref(evt.ID)
		idx, ok := e.toolIdxByID[origID]
		if !ok {
			return nil
		}
		tc := map[string]any{
			"index": idx,
			"function": map[string]any{
				"arguments": structure.Deref(evt.Delta),
			},
		}
		return e.emitChunk(out, map[string]any{"tool_calls": []any{tc}}, nil, nil)
	case v4.LanguageModelStreamPartTypeToolCall:
		origID := structure.Deref(evt.ToolCallID)
		if evt.Interrupted {
			if idx, streamed := e.toolIdxByID[origID]; streamed {
				delete(e.openTools, idx)
			}
			return nil
		}
		if structure.ProviderExecuted(evt) || structure.StreamGatewayCall(evt.Ext) != nil {
			return nil
		}
		e.completedTools++
		if idx, streamed := e.toolIdxByID[origID]; streamed {
			delete(e.openTools, idx)
			return nil
		}
		normID, _ := NormalizeToolCallID(origID, e.usedIDs)
		idx := e.nextToolIdx
		e.nextToolIdx++
		e.toolIdxByID[origID] = idx
		args := structure.Deref(evt.Input)
		if args == "" {
			args = "{}"
		}
		tc := map[string]any{
			"index": idx,
			"id":    normID,
			"type":  "function",
			"function": map[string]any{
				"name":      clientToolName(structure.Deref(evt.ToolName)),
				"arguments": args,
			},
		}
		return e.emitChunk(out, map[string]any{"tool_calls": []any{tc}}, nil, nil)
	case v4.LanguageModelStreamPartTypeError:
		se := structure.ReadStreamError(evt.Error)
		msg := se.Message
		if msg == "" {
			msg = "stream error"
		}
		errType := se.Type
		if errType == "" {
			errType = "upstream_error"
		}
		payload := map[string]any{
			"object":  "error",
			"message": msg,
			"type":    errType,
			"code":    nil,
		}
		if se.Code != "" {
			payload["code"] = se.Code
		}
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		out.Frames = append(out.Frames, structure.Frame{Event: "error", Data: b})
		return nil
	case v4.LanguageModelStreamPartTypeFinish:
		if evt.Interrupted {
			b, err := json.Marshal(map[string]any{
				"object":  "error",
				"message": "upstream stream ended before completion",
				"type":    "upstream_error",
				"code":    "interrupted_stream",
			})
			if err != nil {
				return err
			}
			out.Frames = append(out.Frames, structure.Frame{Event: "error", Data: b})
			return nil
		}
		isTruncated := evt.FinishReason != nil && (evt.FinishReason.Unified == v4.LanguageModelFinishReasonUnifiedLength || evt.FinishReason.Unified == v4.LanguageModelFinishReasonUnifiedContentFilter)
		if !isTruncated && len(e.openTools) > 0 {
			e.completedTools += len(e.openTools)
			clear(e.openTools)
		}
		fr := "stop"
		if evt.FinishReason != nil {
			fr = wireFinishReason(evt.FinishReason.Unified)
		}
		if e.completedTools > 0 && fr == "stop" {
			fr = "tool_calls"
		} else if e.completedTools == 0 && fr == "tool_calls" {
			fr = "stop"
		}
		var usage map[string]any
		if u := evt.LanguageModelStreamPart.Usage; u != nil {
			inTotal := structure.Deref(u.InputTokens.Total)
			outTotal := structure.Deref(u.OutputTokens.Total)
			cached := structure.Deref(u.InputTokens.CacheRead)
			usage = map[string]any{
				"prompt_tokens":     inTotal,
				"completion_tokens": outTotal,
				"total_tokens":      inTotal + outTotal,
			}
			if cached > 0 {
				usage["prompt_tokens_details"] = map[string]any{"cached_tokens": cached}
			}
		}
		if err := e.emitChunk(out, map[string]any{}, &fr, usage); err != nil {
			return err
		}
		out.FinishCarrier = len(out.Frames) - 1
	}
	return nil
}

func (e *streamEncoder) Close(out *structure.StreamEncodeOutput) error {
	out.Frames = append(out.Frames, structure.Frame{Data: []byte("[DONE]")})
	return nil
}

// ReadStreamOutput handles read stream output.
func ReadStreamOutput(_ string, data []byte) []structure.OutputFragment {
	if !gjson.ValidBytes(data) {
		return nil
	}
	v := gjson.Parse(jsonview.Of(data))
	delta := v.Get("choices.0.delta")
	if !delta.Exists() {
		return nil
	}
	var out []structure.OutputFragment
	c := delta.Get("content")
	if c.Type == gjson.String && c.Str != "" {
		out = append(out, structure.OutputFragment{Key: "text", Kind: structure.OutputText, Text: c.Str})
	} else if c.IsArray() {
		for _, item := range c.Array() {
			switch item.Get("type").String() {
			case "thinking":
				if txt := extractThinkingChunkText(item); txt != "" {
					out = append(out, structure.OutputFragment{Key: "thinking", Kind: structure.OutputReasoning, Text: txt})
				}
			case "text", "":
				if txt := item.Get("text").String(); txt != "" {
					out = append(out, structure.OutputFragment{Key: "text", Kind: structure.OutputText, Text: txt})
				}
			}
		}
	}
	for i, tc := range delta.Get("tool_calls").Array() {
		key := "tool/" + strconv.Itoa(i)
		if idx := tc.Get("index"); idx.Type == gjson.Number {
			key = "tool/" + idx.Raw
		}
		if name := tc.Get("function.name").String(); name != "" {
			out = append(out, structure.OutputFragment{Key: key, Kind: structure.OutputToolCall, Name: name})
		}
		if args := tc.Get("function.arguments").String(); args != "" {
			out = append(out, structure.OutputFragment{Key: key, Kind: structure.OutputToolCall, Text: args})
		}
	}
	return out
}

// Register handles register.
func Register(r *structure.Registry) {
	r.OutputReader("mistral_chat", ReadStreamOutput)
	r.Func(pkgPath+"ConvertPrompt", ConvertPrompt)
	r.Func(pkgPath+"DecodePrompt", DecodePrompt)
	r.Func(pkgPath+"PrepareTools", PrepareTools)
	r.Func(pkgPath+"DecodeTools", DecodeTools)
	r.Func(pkgPath+"PrepareToolChoice", PrepareToolChoice)
	r.Func(pkgPath+"DecodeToolChoice", DecodeToolChoice)
	r.Func(pkgPath+"ConvertResponseFormat", ConvertResponseFormat)
	r.Func(pkgPath+"DecodeResponseFormat", DecodeResponseFormat)
	r.Func(pkgPath+"ApplySettings", ApplySettings)
	r.Func(pkgPath+"DecodeSettings", DecodeSettings)
	r.Func(pkgPath+"ApplyHeaders", ApplyHeaders)
	r.Func(pkgPath+"DecodeResponseContent", DecodeResponseContent)
	r.Func(pkgPath+"EncodeResponseContent", EncodeResponseContent)
	r.Func(pkgPath+"DecodeUsage", DecodeUsage)
	r.Func(pkgPath+"EncodeUsage", EncodeUsage)
	r.Func(pkgPath+"DecodeFinishReason", DecodeFinishReason)
	r.Func(pkgPath+"EncodeFinishReason", EncodeFinishReason)
	r.Func(pkgPath+"DecodeResponseTimestamp", DecodeResponseTimestamp)
	r.Func(pkgPath+"EncodeResponseTimestamp", EncodeResponseTimestamp)
	r.Func(pkgPath+"DecodeProviderMetadata", DecodeProviderMetadata)
	r.Func(pkgPath+"EncodeProviderMetadata", EncodeProviderMetadata)
	r.Decoder(pkgPath+"DecodeStreamEvent", newStreamDecoder)
	r.Encoder(pkgPath+"EncodeStreamEvent", newStreamEncoder)
}
