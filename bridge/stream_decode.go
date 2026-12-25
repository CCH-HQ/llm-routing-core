// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

var (
	doneBytes              = []byte("[DONE]")
	imagePrefixBytes       = []byte("image_")
	messageStopBytes       = []byte("message_stop")
	responsePrefixBytes    = []byte("response.")
	finishReasonBytes      = []byte("finishReason")
	blockReasonBytes       = []byte("blockReason")
	interactionDoneBytes   = []byte("interaction.complet")
	finishReasonSnakeBytes = []byte("finish_reason")
	finishReasonCapBytes   = []byte("FinishReason")
	messageEndBytes        = []byte("message-end")
	errorWordBytes         = []byte("error")
	doneKeyBytes           = []byte(`"done"`)
)

// A missing literal cannot rule out an escaped ASCII key or event name.
// Let the JSON parser decide when the frame contains a Unicode escape.
func mayContainJSON(data []byte, markers ...[]byte) bool {
	for _, marker := range markers {
		if bytes.Contains(data, marker) {
			return true
		}
	}
	return bytes.Contains(data, []byte(`\u`))
}

type streamDecoder struct {
	name    string
	dec     *convert.StreamDecoder
	started map[string]bool
	closed  bool
	errored bool
	finish  *composite.StreamEvent

	inner    func() protocol.StreamEventDecoder
	delegate protocol.StreamEventDecoder
}

func (d *streamDecoder) conversationFrame(eventType string, data []byte) bool {
	if d.name != "openaicompat" {
		return true
	}
	if !strings.HasPrefix(eventType, "image_") && !mayContainJSON(data, imagePrefixBytes) {
		return true
	}
	t := gjson.GetBytes(data, "type").String()
	if t == "" {
		t = eventType
	}
	return !strings.HasPrefix(t, "image_generation.") && !strings.HasPrefix(t, "image_edit.")
}

func newStreamDecoder(name string, call structure.Call, codec *convert.Codec) (*streamDecoder, error) {
	dec, err := codec.NewStreamDecoder(call)
	if err != nil {
		return nil, err
	}
	return &streamDecoder{name: name, dec: dec}, nil
}

func (d *streamDecoder) terminalFrame(eventType string, data []byte) bool {
	switch d.name {
	case "anthropic":
		if eventType == "message_stop" {
			return true
		}
		return mayContainJSON(data, messageStopBytes) && gjson.GetBytes(data, "type").String() == "message_stop"
	case "openaicompat":
		return bytes.Equal(data, doneBytes)
	case "openairesponses":
		t := eventType
		if t == "" || t == "message" {
			if !mayContainJSON(data, responsePrefixBytes) {
				return false
			}
			t = gjson.GetBytes(data, "type").String()
		}
		switch t {
		case "response.completed", "response.incomplete", "response.failed", "response.done":
			return true
		}
	case "gemini":
		if !mayContainJSON(data, finishReasonBytes, blockReasonBytes) {
			return false
		}
		v := gjson.Parse(jsonview.Of(data))
		if v.IsArray() {
			v = v.Get("0")
		}
		if v.Get("candidates.0.finishReason").String() != "" {
			return true
		}
		if r := v.Get("promptFeedback.blockReason"); r.Exists() && r.Type != gjson.Null {
			if s := strings.TrimSpace(r.String()); s != "" && s != "BLOCK_REASON_UNSPECIFIED" && s != "BLOCKED_REASON_UNSPECIFIED" {
				return true
			}
		}
	case "google_interactions":
		if eventType == "interaction.completed" || eventType == "interaction.complete" {
			return true
		}
		if mayContainJSON(data, interactionDoneBytes) {
			et := gjson.GetBytes(data, "event_type").String()
			if et == "interaction.completed" || et == "interaction.complete" {
				return true
			}
		}
		if (eventType == "done" || bytes.Equal(bytes.TrimSpace(data), doneBytes)) && d.finish != nil {
			return true
		}
	case "bedrock_converse":
		return d.finish != nil || d.errored
	case "dashscope_generation":
		if !mayContainJSON(data, finishReasonSnakeBytes) {
			return false
		}
		fr := gjson.GetBytes(data, "output.choices.0.finish_reason").String()
		if fr == "" {
			fr = gjson.GetBytes(data, "output.finish_reason").String()
		}
		return fr != "" && fr != "null" && fr != "generating"
	case "hunyuan_chat":
		if !mayContainJSON(data, finishReasonCapBytes) {
			return false
		}
		fr := gjson.GetBytes(data, "Choices.0.FinishReason").String()
		if fr == "" {
			fr = gjson.GetBytes(data, "Response.Choices.0.FinishReason").String()
		}
		return fr != "" && fr != "null"
	case "mistral":
		return bytes.Equal(bytes.TrimSpace(data), doneBytes)
	case "cohere":
		if bytes.Equal(bytes.TrimSpace(data), doneBytes) || eventType == "done" {
			return true
		}
		if eventType != "message-end" && eventType != "error" && !mayContainJSON(data, messageEndBytes, errorWordBytes) {
			return false
		}
		et := gjson.GetBytes(data, "type").String()
		if et == "" {
			et = eventType
		}
		return et == "message-end" || et == "error"
	case "ollama":
		if !mayContainJSON(data, doneKeyBytes, errorWordBytes) {
			return false
		}
		return gjson.GetBytes(data, "done").Bool() || gjson.GetBytes(data, "error").Type == gjson.String
	}
	return false
}

func (d *streamDecoder) DecodeStreamEvent(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	if d.delegate == nil && !d.conversationFrame(eventType, data) {
		d.delegate = d.inner()
	}
	if d.delegate != nil {
		return d.delegate.DecodeStreamEvent(eventType, data)
	}
	if d.closed {
		return nil, nil
	}
	parts, err := d.dec.Decode(structure.Frame{Event: eventType, Data: data})
	if err != nil {
		return nil, err
	}
	for _, p := range parts {
		if p.Type == v4.LanguageModelStreamPartTypeFinish {
			if !p.Interrupted {
				d.finish = p
			}
			continue
		}
		if p.Type == v4.LanguageModelStreamPartTypeError {
			d.errored = true
		}
	}
	terminal := d.terminalFrame(eventType, data)
	var closeParts []*composite.StreamEvent
	if terminal {
		rest, err := d.dec.Close()
		if err != nil {
			return nil, err
		}
		closeParts = rest
		d.closed = true
	}
	var out []*canonical.StreamEvent
	if n := len(parts) + len(closeParts); n > 0 {
		out = make([]*canonical.StreamEvent, 0, n)
	}
	for _, p := range parts {
		if p.Type == v4.LanguageModelStreamPartTypeFinish {
			continue
		}
		out = d.appendOldEvents(out, p)
	}
	for _, p := range closeParts {
		if p.Type == v4.LanguageModelStreamPartTypeFinish {
			if !p.Interrupted {
				d.finish = p
			}
			continue
		}
		if p.Type == v4.LanguageModelStreamPartTypeError {
			d.errored = true
		}
		if d.errored && p.Type == v4.LanguageModelStreamPartTypeToolCall {
			continue
		}
		out = d.appendOldEvents(out, p)
	}
	if terminal && d.finish != nil && !d.errored {
		out = d.appendOldEvents(out, d.finish)
	}
	if !terminal && !d.errored && d.dec.FinishChanged() {
		snap, _, err := d.dec.FinishSnapshot()
		if err != nil {
			return nil, err
		}
		if d.name == "google_interactions" && d.finish == nil && snap.FinishReason != nil {
			if raw := deref(snap.FinishReason.Raw); raw != "" && raw != "in_progress" {
				d.finish = snap
			}
		}
		out = append(out, d.terminalMetadata(snap))
	}
	for _, evt := range out {
		evt.SourceProtocol = d.name
		evt.RawEventType = eventType
		if evt.Type != canonical.StreamEventDelta || !isMetadataOnly(evt) {
			evt.RawData = data
		}
	}
	if len(out) == 0 {
		out = append(out, &canonical.StreamEvent{Type: canonical.StreamEventPing, SourceProtocol: d.name, RawEventType: eventType, RawData: data})
	}
	return out, nil
}

func isMetadataOnly(evt *canonical.StreamEvent) bool {
	return len(evt.ContentDelta) == 0 && len(evt.ReasoningDelta) == 0 && len(evt.ToolCallDelta) == 0 &&
		len(evt.ProviderItems) == 0 &&
		(evt.Delta == nil || (evt.Delta.Text == "" && evt.Delta.ToolCall == nil)) && len(evt.Citations) == 0
}

func (d *streamDecoder) terminalMetadata(snap *composite.StreamEvent) *canonical.StreamEvent {
	evt := &canonical.StreamEvent{Type: canonical.StreamEventDelta}
	if u, ok := snap.Usage(); ok {
		old := OldUsage(&u.Tokens, &u.Ext)
		evt.Usage, evt.UsageSemantics, evt.CompositeUsage = &old, canonical.StreamUsageCumulativeSnapshot, &u
	}
	if snap.FinishReason != nil {
		stop := oldStopReason(*snap.FinishReason)
		evt.Delta = &canonical.StreamDelta{StopReason: stop}
		evt.FinishReason = string(stop)
	}
	return evt
}

func (d *streamDecoder) oldEvents(p *composite.StreamEvent) []*canonical.StreamEvent {
	return d.appendOldEvents(nil, p)
}

func (d *streamDecoder) appendOldEvents(out []*canonical.StreamEvent, p *composite.StreamEvent) []*canonical.StreamEvent {
	id := deref(p.ID)
	md := p.ProviderMetadata
	switch p.Type {
	case v4.LanguageModelStreamPartTypeResponseMetadata:
		return append(out, &canonical.StreamEvent{Type: canonical.StreamEventStart, ResponseID: id, ProviderResponseID: id, Model: structure.ResponseModel(p)})
	case v4.LanguageModelStreamPartTypeTextDelta:
		text := deref(p.Delta)
		if text == "" {
			return out
		}
		evt := &canonical.StreamEvent{
			Type:         canonical.StreamEventDelta,
			Delta:        &canonical.StreamDelta{Text: text},
			ContentDelta: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: text}},
		}
		if d.name == "openairesponses" {
			evt.ItemID = id
		} else if idx, err := strconv.Atoi(id); err == nil {
			evt.Index = idx
		}
		return append(out, evt)
	case v4.LanguageModelStreamPartTypeReasoningStart:
		block := oldReasoningBlock("", md)
		if block.Reasoning.RedactedData != "" {
			return append(out, &canonical.StreamEvent{
				Type:           canonical.StreamEventDelta,
				ReasoningDelta: []canonical.ContentBlock{block},
			})
		}
	case v4.LanguageModelStreamPartTypeReasoningDelta, v4.LanguageModelStreamPartTypeReasoningEnd:
		b := oldReasoningBlock(deref(p.Delta), md)
		r := b.Reasoning

		r.Text, r.Summary = deref(p.Delta), nil
		if r.Text == "" && r.Signature == "" && r.EncryptedContent == "" {
			return out
		}
		evt := &canonical.StreamEvent{
			Type:           canonical.StreamEventDelta,
			ReasoningDelta: []canonical.ContentBlock{b},
		}
		if d.name == "openairesponses" {
			evt.ItemID = b.ItemID
		}
		return append(out, evt)
	case v4.LanguageModelStreamPartTypeToolInputStart:
		if structure.ProviderExecuted(p) {
			return out
		}
		if d.started == nil {
			d.started = map[string]bool{}
		}
		d.started[id] = true

		ns := p.ToolNamespace
		if ns == "" {
			ns = openaiOrXAIOption(md, "namespace").String()
		}
		tc := canonical.ToolCallDelta{ID: id, Name: deref(p.ToolName), Namespace: ns, Signature: googleSignature(md)}
		if p.Ext == nil || !customToolCall(p.Ext.ItemIdentity) {
			return append(out, d.toolEvent(tc, md))
		}

		tc.Freeform = true
		evt := d.toolEvent(tc, md)
		if d.name == "openairesponses" && evt.ItemID == "" {
			evt.ItemID = p.Ext.ItemIdentity.ItemID
		}
		return append(out, evt)
	case v4.LanguageModelStreamPartTypeToolInputDelta:
		if !d.started[id] || deref(p.Delta) == "" {
			return out
		}
		return append(out, d.toolEvent(canonical.ToolCallDelta{ID: id, Arguments: deref(p.Delta)}, md))
	case v4.LanguageModelStreamPartTypeToolCall:
		if p.Interrupted || structure.ProviderExecuted(p) {
			return out
		}
		callID := deref(p.ToolCallID)
		if p.Ext != nil && customToolCall(p.Ext.ItemIdentity) {
			md = mergeOptions(md, "openai", map[string]any{"custom": true})
		}
		b := oldToolCallBlock(callID, deref(p.ToolName), json.RawMessage(toolInputJSON(deref(p.Input))), md)
		tc := canonical.ToolCallDelta{ID: callID, Name: b.ToolCall.Name, Arguments: b.ToolCall.Arguments, Freeform: b.ToolCall.Freeform, Namespace: b.ToolCall.Namespace, Signature: b.ToolCall.Signature}
		if tc.Freeform {

			tc.Arguments = b.ToolCall.Input
		}
		if d.started[callID] {

			tc.Complete = true
		}
		return append(out, d.toolEvent(tc, md))
	case v4.LanguageModelStreamPartTypeSource:
		evt := &canonical.StreamEvent{Type: canonical.StreamEventDelta}
		if d.name != "openairesponses" {
			if idx, err := strconv.Atoi(id); err == nil {
				evt.Index = idx
			}
		}
		if p.Ext != nil && len(p.Ext.Citation) > 0 {
			evt.Citations = oldCitations(p.Ext.Citation)
			for i := range evt.Citations {
				if evt.Citations[i].SourceProtocol == "" {
					evt.Citations[i].SourceProtocol = d.name
				}
			}
			return append(out, evt)
		}
		if p.URL == nil {
			return out
		}
		evt.Citations = []canonical.Citation{{URL: *p.URL, Title: deref(p.Title), SourceProtocol: d.name}}
		return append(out, evt)
	case v4.LanguageModelStreamPartTypeFile:
		if p.Data == nil {
			return out
		}
		fd := v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: p.Data.Data}
		if p.Data.Type == v4.LanguageModelStreamPartDataTypeURL {
			fd = v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: p.Data.URL}
		}
		evt := &canonical.StreamEvent{
			Type:         canonical.StreamEventDelta,
			ContentDelta: []canonical.ContentBlock{outputFileBlock(&fd, deref(p.MediaType), p.Filename)},
			AudioDelta:   audioDeltaOf(p, fd),
		}
		return append(out, evt)
	case v4.LanguageModelStreamPartTypeCustom:
		if block, ok := oldCompactionBlock(deref(p.Kind), md); ok {
			evt := &canonical.StreamEvent{
				Type:          canonical.StreamEventDelta,
				ItemID:        block.ItemID,
				ProviderItems: []canonical.ContentBlock{block},
			}
			return append(out, evt)
		}
	case v4.LanguageModelStreamPartTypeFinish:
		evt := &canonical.StreamEvent{Type: canonical.StreamEventDone}
		stop := canonical.StopReasonEnd
		if p.FinishReason != nil {
			stop = oldStopReason(*p.FinishReason)
		}
		evt.Delta = &canonical.StreamDelta{StopReason: stop}
		evt.FinishReason = string(stop)
		if u, ok := p.Usage(); ok {
			old := OldUsage(&u.Tokens, &u.Ext)
			evt.Usage, evt.UsageSemantics, evt.CompositeUsage = &old, canonical.StreamUsageCumulativeSnapshot, &u
		}
		return append(out, evt)
	case v4.LanguageModelStreamPartTypeError:
		v := gjson.Parse(jsonview.Of(p.Error))
		msg := v.Get("message").String()
		if msg == "" {
			msg = v.Get("error.message").String()
		}
		if msg == "" && v.Type == gjson.String {
			msg = v.Str
		}

		typ := v.Get("type").String()
		if typ == "" || typ == "error" {
			typ = v.Get("error.type").String()
		}
		code := v.Get("code").String()
		if code == "" {
			code = v.Get("error.code").String()
		}
		return append(out, &canonical.StreamEvent{Type: canonical.StreamEventError, Error: &canonical.StreamError{Type: typ, Code: code, Message: msg}})
	}
	return out
}

func (d *streamDecoder) toolEvent(tc canonical.ToolCallDelta, md map[string]json.RawMessage) *canonical.StreamEvent {
	evt := &canonical.StreamEvent{Type: canonical.StreamEventDelta, Delta: &canonical.StreamDelta{ToolCall: &tc}, ToolCallDelta: []canonical.ToolCallDelta{tc}}
	if d.name == "openairesponses" {
		evt.ItemID = openaiOrXAIOption(md, "itemId").String()
	}
	return evt
}

func audioDeltaOf(p *composite.StreamEvent, fd v4.SharedFileData) *canonical.AudioOutput {
	if p.Ext != nil && p.Ext.AudioOutput != nil {
		a := p.Ext.AudioOutput
		return &canonical.AudioOutput{ID: deref(a.ID), Data: a.Data, MediaType: deref(a.MediaType), Transcript: deref(a.Transcript), ExpiresAt: deref(a.ExpiresAt)}
	}
	if mt := deref(p.MediaType); strings.HasPrefix(mt, "audio/") && fd.Type == v4.SharedFileDataTypeData {
		return &canonical.AudioOutput{Data: fd.Data, MediaType: mt}
	}
	return nil
}

const compactionExtraFieldsKey = "provider.openai.compaction.extra"

func isCompactionTypeName(typ string) bool {
	return typ == "compaction" || typ == "compaction_summary" || typ == "context_compaction"
}

func isCompactionCustomKind(kind string) bool {
	if isCompactionTypeName(kind) {
		return true
	}
	return strings.HasSuffix(kind, ".compaction") ||
		strings.HasSuffix(kind, ".compaction_summary") ||
		strings.HasSuffix(kind, ".context_compaction")
}

func customCompactionMeta(kind string, md map[string]json.RawMessage) (gjson.Result, bool) {
	tryRaw := func(raw json.RawMessage) (gjson.Result, bool) {
		if len(raw) == 0 {
			return gjson.Result{}, false
		}
		v := gjson.ParseBytes(raw)
		if !v.IsObject() {
			return gjson.Result{}, false
		}
		return v, true
	}
	var fallback gjson.Result
	if ns, _, ok := strings.Cut(kind, "."); ok && ns != "" {
		if v, ok := tryRaw(md[ns]); ok {
			if isCompactionCustomKind(kind) || isCompactionTypeName(v.Get("type").String()) {
				return v, true
			}
			fallback = v
		}
	}
	for _, ns := range []string{"openai", xaiNamespace} {
		if v, ok := tryRaw(md[ns]); ok {
			if isCompactionCustomKind(kind) || isCompactionTypeName(v.Get("type").String()) {
				return v, true
			}
			if !fallback.Exists() {
				fallback = v
			}
		}
	}
	for _, raw := range md {
		if v, ok := tryRaw(raw); ok && isCompactionTypeName(v.Get("type").String()) {
			return v, true
		}
	}
	if isCompactionCustomKind(kind) {
		return fallback, true
	}
	return gjson.Result{}, false
}

func oldCompactionBlock(kind string, md map[string]json.RawMessage) (canonical.ContentBlock, bool) {
	meta, ok := customCompactionMeta(kind, md)
	if !ok {
		return canonical.ContentBlock{}, false
	}
	itemID := meta.Get("itemId").String()
	if itemID == "" {
		itemID = meta.Get("id").String()
	}
	enc := meta.Get("encryptedContent")
	if !enc.Exists() {
		enc = meta.Get("encrypted_content")
	}
	scoped := scopedOpenAIItemFields(nil, md)
	setScoped := func(k string, v any) {
		if scoped == nil {
			scoped = map[string]any{}
		}
		scoped[k] = v
	}
	if _, exists := scoped[itemMetadataKey]; !exists {
		if m := meta.Get("itemMetadata"); m.Exists() && m.Type != gjson.Null {
			setScoped(itemMetadataKey, m.Value())
		} else if m := meta.Get("metadata"); m.Exists() && m.Type != gjson.Null {
			setScoped(itemMetadataKey, m.Value())
		}
	}
	if _, exists := scoped[itemMetadataPassthroughKey]; !exists {
		if m := meta.Get("internalChatMessageMetadataPassthrough"); m.Exists() && m.Type != gjson.Null {
			setScoped(itemMetadataPassthroughKey, m.Value())
		} else if m := meta.Get("internal_chat_message_metadata_passthrough"); m.Exists() && m.Type != gjson.Null {
			setScoped(itemMetadataPassthroughKey, m.Value())
		}
	}
	if ph := meta.Get("phase"); ph.Exists() && ph.Type != gjson.Null {
		setScoped(phaseKey, ph.Value())
	}
	extra := meta.Get("extra")
	if extra.IsObject() {
		setScoped(compactionExtraFieldsKey, extra.Value())
	}
	summary := openairesponses.ExtractCompactionPlaintext(meta)
	if summary == "" && extra.IsObject() {
		summary = openairesponses.ExtractCompactionPlaintext(extra)
	}
	return canonical.ContentBlock{
		Type:                 canonical.ContentTypeCompaction,
		ItemID:               itemID,
		Compaction:           &canonical.CompactionContent{EncryptedContent: enc.String(), Summary: summary},
		ProviderScopedFields: scoped,
	}, true
}

func toolInputJSON(input string) []byte {
	if gjson.Valid(input) {
		return []byte(input)
	}
	return mustRaw(input)
}
