// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent

import (
	"encoding/json"
	"github.com/tidwall/gjson"
	"strconv"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func event(t v4.LanguageModelStreamPartType) *composite.StreamEvent {
	return &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: t}}
}

func withID(ev *composite.StreamEvent, id string) *composite.StreamEvent {
	ev.ID = structure.Ptr(id)
	return ev
}

func promptBlocked(v gjson.Result) (string, bool) {
	r := v.Get("promptFeedback.blockReason")
	if !r.Exists() || r.Type == gjson.Null {
		return "", false
	}
	switch r.Str {
	case "BLOCK_REASON_UNSPECIFIED", "BLOCKED_REASON_UNSPECIFIED":
		return "", false
	}
	return r.Str, true
}

type activeCall struct {
	id   string
	name string
	acc  *jsonAccumulator
	meta map[string]json.RawMessage
}

type chunkDecoder struct {
	metadataDone   bool
	blocked        bool
	textID         string
	reasoningID    string
	blocks         int
	sourceURLs     map[string]bool
	parts          partDecoder
	active         []*activeCall
	promptFeedback json.RawMessage
	grounding      json.RawMessage
	attributions   json.RawMessage
	urlContext     json.RawMessage
	safetyRatings  json.RawMessage
	finishMessage  json.RawMessage
	usageMetadata  json.RawMessage
	createTime     json.RawMessage

	ended bool
}

func newChunkDecoder(structure.Call) structure.StreamDecoder {
	return &chunkDecoder{sourceURLs: map[string]bool{}}
}

func rawOr(v gjson.Result, prev json.RawMessage) json.RawMessage {
	if v.Exists() && v.Type != gjson.Null {
		return json.RawMessage(v.Raw)
	}
	return prev
}

func (d *chunkDecoder) nextID() string {
	id := strconv.Itoa(d.blocks)
	d.blocks++
	return id
}

func (d *chunkDecoder) endText(out *structure.StreamDecodeOutput) {
	if d.textID != "" {
		out.Events = append(out.Events, withID(event(v4.LanguageModelStreamPartTypeTextEnd), d.textID))
		d.textID = ""
	}
}

func (d *chunkDecoder) endReasoning(out *structure.StreamDecodeOutput) {
	if d.reasoningID != "" {
		out.Events = append(out.Events, withID(event(v4.LanguageModelStreamPartTypeReasoningEnd), d.reasoningID))
		d.reasoningID = ""
	}
}

func (d *chunkDecoder) DecodeFrame(f structure.Frame, out *structure.StreamDecodeOutput) error {
	if len(f.Data) == 0 || !gjson.ValidBytes(f.Data) {
		return nil
	}
	v := gjson.ParseBytes(f.Data)
	raw := func(ev *composite.StreamEvent) *composite.StreamEvent {
		ev.RawData = append(json.RawMessage(nil), f.Data...)
		return ev
	}
	if e := v.Get("error"); e.Exists() {
		d.ended = true
		ev := event(v4.LanguageModelStreamPartTypeError)
		ev.Error = json.RawMessage(e.Raw)
		out.Events = append(out.Events, raw(ev))
		return nil
	}
	if fr := v.Get("candidates.0.finishReason"); fr.Type == gjson.String && fr.Str != "" {
		d.ended = true
	}
	if !d.metadataDone && v.Get("responseId").Exists() {
		d.metadataDone = true
		ev := event(v4.LanguageModelStreamPartTypeResponseMetadata)
		ev.ID = structure.Ptr(v.Get("responseId").String())

		if mv := optString(v.Get("modelVersion")); mv != nil {
			ev.Ext = &composite.StreamExt{ResponseFacts: &ext.ResponseFacts{FinalModel: mv}}
		}
		out.Events = append(out.Events, raw(ev))
	}
	d.usageMetadata = rawOr(v.Get("usageMetadata"), d.usageMetadata)
	d.createTime = rawOr(v.Get("createTime"), d.createTime)
	if pf := v.Get("promptFeedback"); pf.Exists() && pf.Type != gjson.Null && !d.blocked {
		d.promptFeedback = json.RawMessage(pf.Raw)
		if _, ok := promptBlocked(v); ok {
			d.blocked = true
		}
	}
	cand := v.Get("candidates.0")
	hasCand := cand.Exists() && cand.Type != gjson.Null
	if hasCand {
		d.grounding = rawOr(cand.Get("groundingMetadata"), d.grounding)
		d.attributions = rawOr(cand.Get("groundingAttributions"), d.attributions)
		d.urlContext = rawOr(cand.Get("urlContextMetadata"), d.urlContext)
		d.safetyRatings = rawOr(cand.Get("safetyRatings"), d.safetyRatings)
		d.finishMessage = rawOr(cand.Get("finishMessage"), d.finishMessage)
	}
	if err := d.recordProviderMetadata(out); err != nil {
		return err
	}
	if d.blocked || !hasCand {
		return nil
	}
	gm := cand.Get("groundingMetadata")
	byURL := map[string][]ext.Citation{}
	for _, cits := range groundingSupportCitations(gm) {
		for _, c := range cits {
			if u := structure.Deref(c.URL); u != "" {
				byURL[u] = append(byURL[u], c)
			}
		}
	}
	for _, s := range sources(gm) {
		if d.sourceURLs[*s.URL] {
			continue
		}
		d.sourceURLs[*s.URL] = true
		ev := event(v4.LanguageModelStreamPartTypeSource)
		ev.SourceType = structure.Ptr(v4.LanguageModelStreamPartSourceTypeURL)
		ev.ID, ev.URL, ev.Title = s.ID, s.URL, s.Title
		if cits := byURL[*s.URL]; len(cits) > 0 {
			ev.Ext = &composite.StreamExt{Citation: cits}
		}
		out.Events = append(out.Events, ev)
	}
	parts := cand.Get("content.parts").Array()
	for _, p := range parts {
		if err := d.decodePart(p, out, raw); err != nil {
			return err
		}
	}
	for _, p := range parts {
		if err := d.decodeFunctionCall(p, out); err != nil {
			return err
		}
	}
	return nil
}

func sigMetadata(p gjson.Result) (map[string]json.RawMessage, error) {
	if s := p.Get("thoughtSignature").String(); s != "" {
		return metadata(map[string]any{"thoughtSignature": s})
	}
	return nil, nil
}

func (d *chunkDecoder) decodePart(p gjson.Result, out *structure.StreamDecodeOutput, raw func(*composite.StreamEvent) *composite.StreamEvent) error {
	md, err := sigMetadata(p)
	if err != nil {
		return err
	}
	switch {
	case p.Get("functionCall").Exists():
		return nil
	case p.Get("text").Exists():
		text := p.Get("text").String()
		switch {
		case p.Get("thought").Bool():
			if text == "" && md == nil {
				return nil
			}
			d.endText(out)
			if d.reasoningID == "" {
				d.reasoningID = d.nextID()
				st := withID(event(v4.LanguageModelStreamPartTypeReasoningStart), d.reasoningID)
				if text != "" {
					st.ProviderMetadata = md
				}
				out.Events = append(out.Events, st)
			}
			ev := withID(event(v4.LanguageModelStreamPartTypeReasoningDelta), d.reasoningID)
			ev.Delta, ev.ProviderMetadata = structure.Ptr(text), md
			out.Events = append(out.Events, raw(ev))
		default:
			if text == "" && md == nil {
				return nil
			}
			d.endReasoning(out)
			if d.textID == "" {
				d.textID = d.nextID()
				st := withID(event(v4.LanguageModelStreamPartTypeTextStart), d.textID)
				if text != "" {
					st.ProviderMetadata = md
				}
				out.Events = append(out.Events, st)
			}
			ev := withID(event(v4.LanguageModelStreamPartTypeTextDelta), d.textID)
			ev.Delta, ev.ProviderMetadata = structure.Ptr(text), md
			out.Events = append(out.Events, raw(ev))
		}
		return nil
	}
	c, _, err := d.parts.decode(p)
	if err != nil || c == nil {
		return err
	}
	if c.Type == v4.LanguageModelContentTypeToolResult && c.ToolCallID != nil && *c.ToolCallID == "" {
		return nil
	}
	ev := event(v4.LanguageModelStreamPartType(c.Type))
	if c.Data != nil {
		d.endText(out)
		d.endReasoning(out)
		ev.MediaType, ev.Filename = c.MediaType, c.Filename
		ev.Data = &v4.LanguageModelStreamPartData{Type: v4.LanguageModelStreamPartDataType(c.Data.Type), Data: c.Data.Data, URL: c.Data.URL}
	}
	ev.ToolCallID, ev.ToolName, ev.Input, ev.Result = c.ToolCallID, c.ToolName, c.Input, c.Result
	ev.ProviderExecuted, ev.Dynamic, ev.ProviderMetadata = c.ProviderExecuted, c.Dynamic, c.ProviderMetadata
	out.Events = append(out.Events, ev)
	return nil
}

func (d *chunkDecoder) decodeFunctionCall(p gjson.Result, out *structure.StreamDecodeOutput) error {
	fc := p.Get("functionCall")
	if !fc.Exists() {
		return nil
	}
	md, err := sigMetadata(p)
	if err != nil {
		return err
	}
	name, args, partial, cont := fc.Get("name"), fc.Get("args"), fc.Get("partialArgs"), fc.Get("willContinue")
	has := func(r gjson.Result) bool { return r.Exists() && r.Type != gjson.Null }
	streaming := has(partial) || (has(name) && cont.Bool())
	terminal := !has(name) && !has(args) && !has(partial) && !has(cont)
	complete := has(name) && has(args) && !has(partial)
	noArgs := has(name) && !has(args) && !has(partial) && !cont.Bool()
	switch {
	case streaming:
		var call *activeCall
		if has(name) {
			id := fc.Get("id").String()
			if id == "" {
				id = structure.GenerateID()
			}
			call = &activeCall{id: id, name: name.String(), acc: newJSONAccumulator(), meta: md}
			d.active = append(d.active, call)
			st := withID(event(v4.LanguageModelStreamPartTypeToolInputStart), id)
			st.ToolName, st.ProviderMetadata = structure.Ptr(call.name), md
			out.Events = append(out.Events, st)
			if !has(partial) {
				return nil
			}
		} else {
			if len(d.active) == 0 {
				return nil
			}
			call = d.active[len(d.active)-1]
		}
		pa := partial.Array()
		delta, err := call.acc.process(pa)
		if err != nil {
			return err
		}
		if delta != "" {
			ev := withID(event(v4.LanguageModelStreamPartTypeToolInputDelta), call.id)
			ev.Delta, ev.ProviderMetadata = structure.Ptr(delta), md
			out.Events = append(out.Events, ev)
		}
		done := !cont.Bool()
		for _, a := range pa {
			if a.Get("willContinue").Bool() {
				done = false
			}
		}
		if done {
			return d.finishActive(out)
		}
	case terminal && len(d.active) > 0:
		return d.finishActive(out)
	case complete, noArgs:
		id := fc.Get("id").String()
		if id == "" {
			id = structure.GenerateID()
		}
		input := "{}"
		if complete {
			input = args.Raw
			if args.Type == gjson.String {
				input = args.Str
			}
		}
		st := withID(event(v4.LanguageModelStreamPartTypeToolInputStart), id)
		st.ToolName, st.ProviderMetadata = structure.Ptr(name.String()), md
		out.Events = append(out.Events, st)
		if complete {
			dv := withID(event(v4.LanguageModelStreamPartTypeToolInputDelta), id)
			dv.Delta, dv.ProviderMetadata = structure.Ptr(input), md
			out.Events = append(out.Events, dv)
		}
		end := withID(event(v4.LanguageModelStreamPartTypeToolInputEnd), id)
		end.ProviderMetadata = md
		call := event(v4.LanguageModelStreamPartTypeToolCall)
		call.ToolCallID, call.ToolName, call.Input, call.ProviderMetadata = structure.Ptr(id), structure.Ptr(name.String()), structure.Ptr(input), md
		out.Events = append(out.Events, end, call)
	}
	return nil
}

func (d *chunkDecoder) finishActive(out *structure.StreamDecodeOutput) error {
	if len(d.active) == 0 {
		return nil
	}
	a := d.active[len(d.active)-1]
	d.active = d.active[:len(d.active)-1]
	final, closing, err := a.acc.finalize()
	if err != nil {
		return err
	}
	if closing != "" {
		ev := withID(event(v4.LanguageModelStreamPartTypeToolInputDelta), a.id)
		ev.Delta, ev.ProviderMetadata = structure.Ptr(closing), a.meta
		out.Events = append(out.Events, ev)
	}
	end := withID(event(v4.LanguageModelStreamPartTypeToolInputEnd), a.id)
	end.ProviderMetadata = a.meta
	call := event(v4.LanguageModelStreamPartTypeToolCall)
	call.ToolCallID, call.ToolName, call.Input, call.ProviderMetadata = structure.Ptr(a.id), structure.Ptr(a.name), structure.Ptr(final), a.meta
	out.Events = append(out.Events, end, call)
	return nil
}

func (d *chunkDecoder) recordProviderMetadata(out *structure.StreamDecodeOutput) error {
	null := json.RawMessage("null")
	or := func(r json.RawMessage) json.RawMessage {
		if r == nil {
			return null
		}
		return r
	}
	serviceTier := null
	var trafficType, createTime json.RawMessage
	if d.usageMetadata != nil {
		if st := gjson.GetBytes(d.usageMetadata, "serviceTier"); st.Exists() && st.Type != gjson.Null {
			serviceTier = json.RawMessage(st.Raw)
		}
		if tt := gjson.GetBytes(d.usageMetadata, "trafficType"); tt.Exists() && tt.Type != gjson.Null {
			trafficType = json.RawMessage(tt.Raw)
			if string(serviceTier) == "null" {
				if mapped := trafficTypeToServiceTier(tt.String()); mapped != "" {
					serviceTier, _ = json.Marshal(mapped)
				}
			}
		}
	}
	if len(d.createTime) > 0 {
		createTime = d.createTime
	}
	fields := map[string]json.RawMessage{
		"promptFeedback": or(d.promptFeedback), "groundingMetadata": or(d.grounding), "urlContextMetadata": or(d.urlContext),
		"safetyRatings": or(d.safetyRatings), "usageMetadata": or(d.usageMetadata), "finishMessage": or(d.finishMessage), "serviceTier": serviceTier,
	}
	if len(trafficType) > 0 {
		fields["trafficType"] = trafficType
	}
	if len(createTime) > 0 {
		fields["createTime"] = createTime
	}
	if len(d.attributions) > 0 {
		fields["groundingAttributions"] = d.attributions
	}
	raw, err := structure.MarshalRaw(fields)
	if err != nil {
		return err
	}
	out.SetFinish("providerMetadata."+namespace, raw)
	return nil
}

func (d *chunkDecoder) Close(out *structure.StreamDecodeOutput) error {
	d.endText(out)
	d.endReasoning(out)
	interrupted := !d.ended && !d.blocked
	for _, a := range d.active {
		final, _, err := a.acc.finalize()
		if err != nil || strings.TrimSpace(final) == "" {
			final = "{}"
		}
		end := withID(event(v4.LanguageModelStreamPartTypeToolInputEnd), a.id)
		end.ProviderMetadata = a.meta
		call := event(v4.LanguageModelStreamPartTypeToolCall)
		call.ToolCallID, call.ToolName, call.Input, call.ProviderMetadata = structure.Ptr(a.id), structure.Ptr(a.name), structure.Ptr(final), a.meta
		call.Interrupted = interrupted
		out.Events = append(out.Events, end, call)
	}
	d.active = nil
	fin := event(v4.LanguageModelStreamPartTypeFinish)
	fin.FinishReason = &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedOther}
	fin.LanguageModelStreamPart.Usage = &v4.LanguageModelUsage{}
	fin.Interrupted = interrupted
	out.Events = append(out.Events, fin)
	return nil
}

// MapFinishReason handles map finish reason.
func MapFinishReason(s string, hasToolCalls bool) v4.LanguageModelFinishReasonUnified {
	switch s {
	case "STOP":
		if hasToolCalls {
			return v4.LanguageModelFinishReasonUnifiedToolCalls
		}
		return v4.LanguageModelFinishReasonUnifiedStop
	case "MAX_TOKENS":
		return v4.LanguageModelFinishReasonUnifiedLength
	case "IMAGE_SAFETY", "RECITATION", "SAFETY", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII",
		"MODEL_ARMOR", "IMAGE_PROHIBITED_CONTENT", "IMAGE_RECITATION":
		return v4.LanguageModelFinishReasonUnifiedContentFilter
	case "MALFORMED_FUNCTION_CALL":
		return v4.LanguageModelFinishReasonUnifiedError
	}
	return v4.LanguageModelFinishReasonUnifiedOther
}

type finishReasonDecoder struct {
	hasToolCalls bool
	blocked      bool
}

func newFinishReasonDecoder(structure.Call) structure.StreamDecoder { return &finishReasonDecoder{} }

func (d *finishReasonDecoder) DecodeFrame(f structure.Frame, out *structure.StreamDecodeOutput) error {
	if !gjson.ValidBytes(f.Data) {
		return nil
	}
	v := gjson.ParseBytes(f.Data)
	if d.blocked {
		return nil
	}
	if reason, ok := promptBlocked(v); ok {
		d.blocked = true
		raw, err := structure.MarshalRaw(v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedContentFilter, Raw: structure.Ptr(reason)})
		if err != nil {
			return err
		}
		out.SetFinish("finishReason", raw)
		return nil
	}
	cand := v.Get("candidates.0")
	for _, p := range cand.Get("content.parts").Array() {
		if p.Get("functionCall.name").Exists() {
			d.hasToolCalls = true
		}
	}
	fr := cand.Get("finishReason")
	if fr.Type != gjson.String {
		return nil
	}
	raw, err := structure.MarshalRaw(v4.LanguageModelFinishReason{Unified: MapFinishReason(fr.Str, d.hasToolCalls), Raw: structure.Ptr(fr.Str)})
	if err != nil {
		return err
	}
	out.SetFinish("finishReason", raw)
	return nil
}

func (d *finishReasonDecoder) Close(*structure.StreamDecodeOutput) error { return nil }

func finishCarrier(out *structure.StreamEncodeOutput) int {
	if out.FinishCarrier >= 0 {
		return out.FinishCarrier
	}
	out.Frames = append(out.Frames, structure.Frame{Data: []byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":""}]},"index":0}]}`)})
	out.FinishCarrier = len(out.Frames) - 1
	return out.FinishCarrier
}

type chunkEncoder struct {
	call       structure.Call
	responseID string
	model      string

	text      string
	partStart int
	partText  strings.Builder
	grounding grounding

	pendingSignature string
	signed           bool
}

func newChunkEncoder(call structure.Call) structure.StreamEncoder {
	return &chunkEncoder{call: call, model: call.Model}
}

func (e *chunkEncoder) emit(out *structure.StreamEncodeOutput, p any) error {
	chunk := map[string]any{
		"candidates": []map[string]any{{"content": map[string]any{"role": "model", "parts": []any{p}}, "index": 0}},
	}
	e.stamp(chunk)
	b, err := structure.MarshalRaw(chunk)
	if err != nil {
		return err
	}
	out.Frames = append(out.Frames, structure.Frame{Data: b})
	return nil
}

func (e *chunkEncoder) stamp(chunk map[string]any) {
	if e.model != "" {
		chunk["modelVersion"] = e.model
	}
	if e.responseID != "" {
		chunk["responseId"] = e.responseID
	}
}

func signature(md map[string]json.RawMessage) string {
	g := gjson.ParseBytes(md[namespace])
	if s := g.Get("thoughtSignature").String(); s != "" {
		return s
	}
	return g.Get("signature").String()
}

func (e *chunkEncoder) EncodeEvent(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	switch evt.Type {
	case v4.LanguageModelStreamPartTypeResponseMetadata:
		if evt.ID != nil {
			e.responseID = *evt.ID
		}
		if m := structure.ResponseModel(evt); m != "" {
			e.model = m
		}
	case v4.LanguageModelStreamPartTypeTextStart:
		e.partStart = len(e.text)
		e.partText.Reset()
	case v4.LanguageModelStreamPartTypeTextDelta, v4.LanguageModelStreamPartTypeReasoningDelta:
		text := structure.Deref(evt.Delta)
		sig := signature(evt.ProviderMetadata)
		if text == "" && sig == "" {
			return nil
		}
		p := map[string]any{"text": text}
		if evt.Type == v4.LanguageModelStreamPartTypeReasoningDelta {
			p["thought"] = true
		} else {
			e.text += text
			e.partText.WriteString(text)
		}
		if sig != "" {
			p["thoughtSignature"] = sig
			if evt.Type == v4.LanguageModelStreamPartTypeReasoningDelta {
				e.signed = true
			}
		}
		return e.emit(out, p)
	case v4.LanguageModelStreamPartTypeReasoningStart:
		e.pendingSignature, e.signed = signature(evt.ProviderMetadata), false
	case v4.LanguageModelStreamPartTypeReasoningEnd:

		sig := signature(evt.ProviderMetadata)
		if sig == "" {
			sig = e.pendingSignature
		}
		e.pendingSignature = ""
		if sig == "" || e.signed {
			return nil
		}
		return e.emit(out, map[string]any{"text": "", "thought": true, "thoughtSignature": sig})
	case v4.LanguageModelStreamPartTypeToolInputStart:
		if call := structure.StreamGatewayCall(evt.Ext); call != nil {
			e.grounding.addCall(call)
		}
	case v4.LanguageModelStreamPartTypeSource:

		if evt.Ext != nil && len(evt.Ext.Citation) > 0 {
			partStr := e.partText.String()
			for _, c := range structure.URLCitations(evt.Ext.Citation) {
				sb, eb := structure.StreamCitationByteSpan(c, e.text, partStr, e.partStart, len(e.text))
				e.grounding.addSupport(c, e.text, sb, eb)
			}
			return nil
		}
		if evt.URL != nil && *evt.URL != "" {
			e.grounding.addSource(*evt.URL, structure.Deref(evt.Title))
		}
	case v4.LanguageModelStreamPartTypeFile, v4.LanguageModelStreamPartTypeReasoningFile:
		if evt.Data == nil {
			return nil
		}
		p, err := encodePart(v4.LanguageModelContent{
			Type: v4.LanguageModelContentType(evt.Type), MediaType: evt.MediaType, Filename: evt.Filename, ProviderMetadata: evt.ProviderMetadata,
			Data: &v4.LanguageModelContentData{Type: v4.LanguageModelContentDataType(evt.Data.Type), Data: evt.Data.Data, URL: evt.Data.URL},
		}, e.call.Endpoint)
		if err != nil {
			return err
		}
		return e.emit(out, p)
	case v4.LanguageModelStreamPartTypeToolCall:
		if evt.Interrupted {
			return nil
		}
		if call := structure.StreamGatewayCall(evt.Ext); call != nil {
			e.grounding.addCall(call)
			return nil
		}
		c := v4.LanguageModelContent{
			Type: v4.LanguageModelContentTypeToolCall, ToolCallID: evt.ToolCallID, ToolName: evt.ToolName, Input: evt.Input,
			ProviderExecuted: evt.ProviderExecuted, ProviderMetadata: evt.ProviderMetadata,
		}
		p, err := encodePart(c, e.call.Endpoint)
		if err != nil || p == nil {
			return err
		}
		return e.emit(out, p)
	case v4.LanguageModelStreamPartTypeToolResult:
		if result := structure.StreamGatewayResult(evt.Ext); result != nil {
			e.grounding.addResult(result)
			return nil
		}
		c := v4.LanguageModelContent{
			Type: v4.LanguageModelContentTypeToolResult, ToolCallID: evt.ToolCallID, ToolName: evt.ToolName, Result: evt.Result,
			ProviderExecuted: evt.ProviderExecuted, ProviderMetadata: evt.ProviderMetadata,
		}
		p, err := encodePart(c, e.call.Endpoint)
		if err != nil || p == nil {
			return err
		}
		return e.emit(out, p)
	case v4.LanguageModelStreamPartTypeFinish:
		idx := finishCarrier(out)
		w := &structure.Wire{Body: out.Frames[idx].Data}
		if e.model != "" {
			if err := w.Set("modelVersion", e.model); err != nil {
				return err
			}
		}
		if e.responseID != "" {
			if err := w.Set("responseId", e.responseID); err != nil {
				return err
			}
		}
		if raw, ok := evt.ProviderMetadata[namespace]; ok {
			if err := writeProviderMetadata(w, gjson.ParseBytes(raw), e.call.Endpoint); err != nil {
				return err
			}
		}
		if md := e.grounding.metadata(); md != nil {
			if err := w.Set("candidates.0.groundingMetadata", md); err != nil {
				return err
			}
		}
		if u := evt.LanguageModelStreamPart.Usage; u != nil {
			raw, err := structure.MarshalRaw(u)
			if err != nil {
				return err
			}
			if err := writeTotalTokens(w, gjson.ParseBytes(raw)); err != nil {
				return err
			}
		}
		out.Frames[idx].Data = w.Body
	case v4.LanguageModelStreamPartTypeError:

		se := structure.ReadStreamError(evt.Error)
		status := se.RPCStatus
		if status == "" {
			status = RPCStatus(se.Status)
		}
		b, err := structure.MarshalRaw(map[string]any{"error": map[string]any{"code": se.Status, "message": se.Message, "status": status}})
		if err != nil {
			return err
		}
		out.Frames = append(out.Frames, structure.Frame{Data: b})
	}
	return nil
}

func (e *chunkEncoder) Close(*structure.StreamEncodeOutput) error { return nil }

var finishReasons = map[string]bool{
	"STOP": true, "MAX_TOKENS": true, "SAFETY": true, "RECITATION": true, "LANGUAGE": true, "OTHER": true, "BLOCKLIST": true,
	"PROHIBITED_CONTENT": true, "SPII": true, "MALFORMED_FUNCTION_CALL": true, "IMAGE_SAFETY": true, "UNEXPECTED_TOOL_CALL": true,
	"MODEL_ARMOR": true, "IMAGE_PROHIBITED_CONTENT": true, "IMAGE_RECITATION": true, "NO_IMAGE": true, "IMAGE_OTHER": true,
}

// WireFinishReason handles wire finish reason.
func WireFinishReason(fr *v4.LanguageModelFinishReason) string {
	if fr == nil {
		return "STOP"
	}
	if fr.Raw != nil && finishReasons[*fr.Raw] {
		return *fr.Raw
	}
	switch fr.Unified {
	case v4.LanguageModelFinishReasonUnifiedLength:
		return "MAX_TOKENS"
	case v4.LanguageModelFinishReasonUnifiedContentFilter:
		return "SAFETY"
	case v4.LanguageModelFinishReasonUnifiedError:
		return "MALFORMED_FUNCTION_CALL"
	case v4.LanguageModelFinishReasonUnifiedOther:
		return "OTHER"
	}
	return "STOP"
}

// WireFinishReasonForEndpoint handles wire finish reason for endpoint.
func WireFinishReasonForEndpoint(fr *v4.LanguageModelFinishReason, endpoint string) string {
	reason := WireFinishReason(fr)
	if reason == "MODEL_ARMOR" && !IsVertexEndpoint(endpoint) {
		return "SAFETY"
	}
	return reason
}

type finishReasonEncoder struct {
	endpoint string
}

func newFinishReasonEncoder(call structure.Call) structure.StreamEncoder {
	return finishReasonEncoder{endpoint: call.Endpoint}
}

func (e finishReasonEncoder) EncodeEvent(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	if evt.Type != v4.LanguageModelStreamPartTypeFinish {
		return nil
	}
	idx := finishCarrier(out)
	w := &structure.Wire{Body: out.Frames[idx].Data}
	if err := w.Set("candidates.0.finishReason", WireFinishReasonForEndpoint(evt.FinishReason, e.endpoint)); err != nil {
		return err
	}
	out.Frames[idx].Data = w.Body
	return nil
}

func (finishReasonEncoder) Close(*structure.StreamEncodeOutput) error { return nil }

// Register handles register.
func Register(r *structure.Registry) {
	r.OutputReader("google_generate_content", ReadStreamOutput)
	r.RequestKeys("google_generate_content", CamelRequestKeys)
	r.Func(pkgPath+"ConvertContents", ConvertContents)
	r.Func(pkgPath+"DecodeContents", DecodeContents)
	r.Func(pkgPath+"PrepareTools", PrepareTools)
	r.Func(pkgPath+"DecodeTools", DecodeTools)
	r.Func(pkgPath+"PrepareToolChoice", PrepareToolChoice)
	r.Func(pkgPath+"DecodeToolChoice", DecodeToolChoice)
	r.Func(pkgPath+"ConvertResponseFormat", ConvertResponseFormat)
	r.Func(pkgPath+"DecodeResponseFormat", DecodeResponseFormat)
	r.Func(pkgPath+"ApplyThinkingConfig", ApplyThinkingConfig)
	r.Func(pkgPath+"DecodeThinkingConfig", DecodeThinkingConfig)
	r.Func(pkgPath+"ApplyAudioOutput", ApplyAudioOutput)
	r.Func(pkgPath+"DecodeAudioOutput", DecodeAudioOutput)
	r.Func(pkgPath+"ApplyHeaders", ApplyHeaders)
	r.Func(pkgPath+"DecodeCandidates", DecodeCandidates)
	r.Func(pkgPath+"EncodeCandidates", EncodeCandidates)
	r.Func(pkgPath+"DecodeProviderMetadata", DecodeProviderMetadata)
	r.Func(pkgPath+"EncodeProviderMetadata", EncodeProviderMetadata)
	r.Decoder(pkgPath+"DecodeStreamChunk", newChunkDecoder)
	r.Decoder(pkgPath+"DecodeStreamFinishReason", newFinishReasonDecoder)
	r.Encoder(pkgPath+"EncodeStreamChunk", newChunkEncoder)
	r.Encoder(pkgPath+"EncodeStreamFinishReason", newFinishReasonEncoder)
}
