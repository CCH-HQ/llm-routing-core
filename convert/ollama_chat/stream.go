// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package ollamachat

import (
	"encoding/json"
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

type streamDecoder struct {
	metadataDone  bool
	reasoningOpen bool
	textOpen      bool
	hasTools      bool
	seenToolIDs   map[string]bool
	lastDoc       gjson.Result
	finishRaw     string
	hasError      bool
	ended         bool
}

func newStreamDecoder(structure.Call) structure.StreamDecoder {
	return &streamDecoder{seenToolIDs: map[string]bool{}}
}

func (d *streamDecoder) DecodeFrame(f structure.Frame, out *structure.StreamDecodeOutput) error {
	trimmed := strings.TrimSpace(string(f.Data))
	if trimmed == "" {
		return nil
	}
	if !gjson.ValidBytes(f.Data) {
		d.closeReasoning(out)
		d.closeText(out)
		d.hasError = true
		ev := streamEvent(v4.LanguageModelStreamPartTypeError)
		b, _ := json.Marshal(map[string]string{"message": "invalid JSON chunk", "text": trimmed})
		ev.Error = b
		out.Events = append(out.Events, ev)
		return d.recordFinish(out)
	}
	doc := gjson.ParseBytes(f.Data)
	if errStr := doc.Get("error"); errStr.Type == gjson.String && errStr.Str != "" {
		d.closeReasoning(out)
		d.closeText(out)
		d.hasError = true
		ev := streamEvent(v4.LanguageModelStreamPartTypeError)
		b, _ := json.Marshal(map[string]string{"message": errStr.Str})
		ev.Error = b
		out.Events = append(out.Events, ev)
		return d.recordFinish(out)
	}

	if !d.metadataDone {
		model := doc.Get("model").String()
		createdAt := doc.Get("created_at").String()
		if model != "" || createdAt != "" {
			d.metadataDone = true
			ev := streamEvent(v4.LanguageModelStreamPartTypeResponseMetadata)
			if model != "" {
				ev.ModelID = structure.Ptr(model)
			}
			if createdAt != "" {
				if t, err := time.Parse(time.RFC3339Nano, createdAt); err == nil {
					ev.Timestamp = structure.Ptr(t.UTC())
				}
			}
			out.Events = append(out.Events, ev)
		}
	}

	msg := doc.Get("message")
	if th := msg.Get("thinking").String(); th != "" {
		d.closeText(out)
		if !d.reasoningOpen {
			d.reasoningOpen = true
			st := streamEvent(v4.LanguageModelStreamPartTypeReasoningStart)
			st.ID = structure.Ptr("think-0")
			out.Events = append(out.Events, st)
		}
		dl := streamEvent(v4.LanguageModelStreamPartTypeReasoningDelta)
		dl.ID = structure.Ptr("think-0")
		dl.Delta = structure.Ptr(th)
		out.Events = append(out.Events, dl)
	}
	if txt := msg.Get("content").String(); txt != "" {
		d.closeReasoning(out)
		if !d.textOpen {
			d.textOpen = true
			st := streamEvent(v4.LanguageModelStreamPartTypeTextStart)
			st.ID = structure.Ptr("txt-0")
			out.Events = append(out.Events, st)
		}
		dl := streamEvent(v4.LanguageModelStreamPartTypeTextDelta)
		dl.ID = structure.Ptr("txt-0")
		dl.Delta = structure.Ptr(txt)
		out.Events = append(out.Events, dl)
	}

	for _, tc := range msg.Get("tool_calls").Array() {
		d.closeReasoning(out)
		d.closeText(out)
		d.hasTools = true
		id := tc.Get("id").String()
		if id == "" || d.seenToolIDs[id] {
			id = "call_" + structure.GenerateID()
		}
		d.seenToolIDs[id] = true
		name := tc.Get("function.name").String()
		args := string(normalizeArgumentsObject(json.RawMessage(tc.Get("function.arguments").Raw)))

		st := streamEvent(v4.LanguageModelStreamPartTypeToolInputStart)
		st.ID = structure.Ptr(id)
		st.ToolName = structure.Ptr(name)
		out.Events = append(out.Events, st)

		dl := streamEvent(v4.LanguageModelStreamPartTypeToolInputDelta)
		dl.ID = structure.Ptr(id)
		dl.Delta = structure.Ptr(args)
		out.Events = append(out.Events, dl)

		end := streamEvent(v4.LanguageModelStreamPartTypeToolInputEnd)
		end.ID = structure.Ptr(id)
		out.Events = append(out.Events, end)

		call := streamEvent(v4.LanguageModelStreamPartTypeToolCall)
		call.ToolCallID = structure.Ptr(id)
		call.ToolName = structure.Ptr(name)
		call.Input = structure.Ptr(args)
		out.Events = append(out.Events, call)
	}

	if doc.Get("done").Bool() {
		d.ended = true
		d.lastDoc = doc
		d.finishRaw = doc.Get("done_reason").String()
		return d.recordFinish(out)
	}
	return nil
}

func (d *streamDecoder) closeReasoning(out *structure.StreamDecodeOutput) {
	if !d.reasoningOpen {
		return
	}
	d.reasoningOpen = false
	end := streamEvent(v4.LanguageModelStreamPartTypeReasoningEnd)
	end.ID = structure.Ptr("think-0")
	out.Events = append(out.Events, end)
}

func (d *streamDecoder) closeText(out *structure.StreamDecodeOutput) {
	if !d.textOpen {
		return
	}
	d.textOpen = false
	end := streamEvent(v4.LanguageModelStreamPartTypeTextEnd)
	end.ID = structure.Ptr("txt-0")
	out.Events = append(out.Events, end)
}

func (d *streamDecoder) recordFinish(out *structure.StreamDecodeOutput) error {
	fr := v4.LanguageModelFinishReason{Unified: ParseFinishReason(d.finishRaw, d.hasTools)}
	if d.hasError {
		fr.Unified = v4.LanguageModelFinishReasonUnifiedError
	} else if d.finishRaw != "" {
		fr.Raw = structure.Ptr(d.finishRaw)
	}
	if raw, err := structure.MarshalRaw(fr); err == nil {
		out.SetFinish("finishReason", raw)
	}
	if d.lastDoc.IsObject() {
		u := ParseUsage(d.lastDoc)
		if raw, err := structure.MarshalRaw(u); err == nil {
			out.SetFinish("usage", raw)
		}
	}
	return nil
}

func (d *streamDecoder) Close(out *structure.StreamDecodeOutput) error {
	if d.hasError {
		return nil
	}
	d.closeReasoning(out)
	d.closeText(out)
	fin := streamEvent(v4.LanguageModelStreamPartTypeFinish)
	fin.FinishReason = &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedOther}
	fin.LanguageModelStreamPart.Usage = &v4.LanguageModelUsage{}
	fin.Interrupted = !d.ended
	out.Events = append(out.Events, fin)
	return d.recordFinish(out)
}

type streamEncoder struct {
	model     string
	createdAt string
	toolIdx   int
	toolOrder []string
	toolAcc   map[string]*ollamaToolBuf
}

type ollamaToolBuf struct {
	id    string
	name  string
	args  strings.Builder
	ended bool
}

func newStreamEncoder(call structure.Call) structure.StreamEncoder {
	return &streamEncoder{
		model:   call.Model,
		toolAcc: map[string]*ollamaToolBuf{},
	}
}

func (e *streamEncoder) emitLine(out *structure.StreamEncodeOutput, msg map[string]any, done bool, extra map[string]any) error {
	ts := e.createdAt
	if ts == "" {
		ts = time.Now().UTC().Format(time.RFC3339Nano)
	}
	line := map[string]any{
		"model":      e.model,
		"created_at": ts,
		"message":    msg,
		"done":       done,
	}
	for k, v := range extra {
		line[k] = v
	}
	b, err := json.Marshal(line)
	if err != nil {
		return err
	}
	out.Frames = append(out.Frames, structure.Frame{Data: b})
	return nil
}

func (e *streamEncoder) EncodeEvent(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	switch evt.Type {
	case v4.LanguageModelStreamPartTypeResponseMetadata:
		if evt.ModelID != nil && *evt.ModelID != "" {
			e.model = *evt.ModelID
		}
		if evt.Timestamp != nil && !evt.Timestamp.IsZero() {
			e.createdAt = evt.Timestamp.UTC().Format(time.RFC3339Nano)
		}
	case v4.LanguageModelStreamPartTypeReasoningDelta:
		if th := structure.Deref(evt.Delta); th != "" {
			return e.emitLine(out, map[string]any{"role": "assistant", "content": "", "thinking": th}, false, nil)
		}
	case v4.LanguageModelStreamPartTypeTextDelta:
		if txt := structure.Deref(evt.Delta); txt != "" {
			return e.emitLine(out, map[string]any{"role": "assistant", "content": txt}, false, nil)
		}
	case v4.LanguageModelStreamPartTypeToolInputStart:
		if structure.ProviderExecuted(evt) || structure.StreamGatewayCall(evt.Ext) != nil {
			return nil
		}
		id := structure.Deref(evt.ID)
		if _, exists := e.toolAcc[id]; !exists {
			e.toolOrder = append(e.toolOrder, id)
		}
		e.toolAcc[id] = &ollamaToolBuf{id: id, name: structure.Deref(evt.ToolName)}
	case v4.LanguageModelStreamPartTypeToolInputDelta:
		id := structure.Deref(evt.ID)
		if buf, ok := e.toolAcc[id]; ok {
			buf.args.WriteString(structure.Deref(evt.Delta))
		}
	case v4.LanguageModelStreamPartTypeToolInputEnd:
		if buf, ok := e.toolAcc[structure.Deref(evt.ID)]; ok {
			buf.ended = true
		}
		return nil
	case v4.LanguageModelStreamPartTypeToolCall:
		id := structure.Deref(evt.ToolCallID)
		if evt.Interrupted || structure.ProviderExecuted(evt) || structure.StreamGatewayCall(evt.Ext) != nil {
			delete(e.toolAcc, id)
			return nil
		}
		rawArgs := structure.Deref(evt.Input)
		name := structure.Deref(evt.ToolName)
		if buf, ok := e.toolAcc[id]; ok {
			delete(e.toolAcc, id)
			if name == "" {
				name = buf.name
			}
			if rawArgs == "" {
				rawArgs = buf.args.String()
			}
		}
		return e.emitToolCall(out, id, name, rawArgs)
	case v4.LanguageModelStreamPartTypeError:
		se := structure.ReadStreamError(evt.Error)
		msg := se.Message
		if msg == "" {
			msg = "stream error"
		}
		b, err := json.Marshal(map[string]any{"error": msg})
		if err != nil {
			return err
		}
		out.Frames = append(out.Frames, structure.Frame{Data: b})
		return nil
	case v4.LanguageModelStreamPartTypeFinish:
		if evt.Interrupted {
			b, err := json.Marshal(map[string]any{"error": "upstream stream ended before completion"})
			if err != nil {
				return err
			}
			out.Frames = append(out.Frames, structure.Frame{Data: b})
			return nil
		}
		finishAsToolCalls := evt.FinishReason != nil && evt.FinishReason.Unified == v4.LanguageModelFinishReasonUnifiedToolCalls
		for _, id := range e.toolOrder {
			buf, ok := e.toolAcc[id]
			if !ok {
				continue
			}
			delete(e.toolAcc, id)
			if !buf.ended || !finishAsToolCalls {
				continue
			}
			if err := e.emitToolCall(out, buf.id, buf.name, buf.args.String()); err != nil {
				return err
			}
		}
		fr := "stop"
		if evt.FinishReason != nil {
			fr = wireDoneReasonFrom(*evt.FinishReason)
		}
		extra := map[string]any{"done_reason": fr}
		if u := evt.LanguageModelStreamPart.Usage; u != nil {
			extra["prompt_eval_count"] = structure.Deref(u.InputTokens.Total)
			if cached := structure.Deref(u.InputTokens.CacheRead); cached > 0 {
				extra["prompt_eval_cached_count"] = cached
			}
			extra["eval_count"] = structure.Deref(u.OutputTokens.Total)
		}
		if err := e.emitLine(out, map[string]any{"role": "assistant", "content": ""}, true, extra); err != nil {
			return err
		}
		out.FinishCarrier = len(out.Frames) - 1
	}
	return nil
}

func (e *streamEncoder) emitToolCall(out *structure.StreamEncodeOutput, id, name, rawArgs string) error {
	if id == "" {
		id = "call_" + structure.GenerateID()
	}
	idx := e.toolIdx
	e.toolIdx++
	argsObj := normalizeArgumentsObject(json.RawMessage(rawArgs))
	tc := outToolCall{
		ID: id,
		Function: outFunction{
			Index:     idx,
			Name:      name,
			Arguments: argsObj,
		},
	}
	return e.emitLine(out, map[string]any{
		"role":       "assistant",
		"content":    "",
		"tool_calls": []outToolCall{tc},
	}, false, nil)
}

func (e *streamEncoder) Close(*structure.StreamEncodeOutput) error {

	return nil
}

// ReadStreamOutput handles read stream output.
func ReadStreamOutput(_ string, data []byte) []structure.OutputFragment {
	if !gjson.ValidBytes(data) {
		return nil
	}
	msg := gjson.Parse(jsonview.Of(data)).Get("message")
	if !msg.IsObject() {
		return nil
	}
	var out []structure.OutputFragment
	if th := msg.Get("thinking").String(); th != "" {
		out = append(out, structure.OutputFragment{Key: "thinking", Kind: structure.OutputReasoning, Text: th})
	}
	if txt := msg.Get("content").String(); txt != "" {
		out = append(out, structure.OutputFragment{Key: "text", Kind: structure.OutputText, Text: txt})
	}
	for i, tc := range msg.Get("tool_calls").Array() {
		key := "tool/" + strconv.Itoa(i)
		if name := tc.Get("function.name").String(); name != "" {
			out = append(out, structure.OutputFragment{Key: key, Kind: structure.OutputToolCall, Name: name})
		}
		if args := tc.Get("function.arguments"); args.IsObject() {
			out = append(out, structure.OutputFragment{Key: key, Kind: structure.OutputToolCall, Text: args.Raw})
		}
	}
	return out
}

// Register handles register.
func Register(r *structure.Registry) {
	r.OutputReader("ollama_chat", ReadStreamOutput)
	r.RequestFinalizer("ollama_chat", FinalizeRequest)
	r.Func(pkgPath+"ConvertMessages", ConvertMessages)
	r.Func(pkgPath+"DecodeMessages", DecodeMessages)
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
