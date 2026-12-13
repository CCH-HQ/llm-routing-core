// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"encoding/json"
	"github.com/tidwall/gjson"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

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

type encItem struct {
	index int
	item  map[string]any
	text  strings.Builder

	custom bool
}

const (
	customToolCallType     = "custom_tool_call"
	customToolCallIDPrefix = "ctc"
)

func (d Dialect) freeformCall(ident *ext.ItemIdentity, md map[string]json.RawMessage) bool {
	if ident != nil && structure.Deref(ident.ItemType) == customToolCallType {
		return true
	}
	return structure.ProviderOption(md, "custom", d.Namespace, "openai").Bool()
}

type eventEncoder struct {
	d         Dialect
	call      structure.Call
	seq       int64
	id        string
	model     string
	createdAt int64
	started   bool
	items     []*encItem
	message   *encItem
	reasoning *encItem
	tools     map[string]*encItem

	searches map[string]*encItem

	audio          *encItem
	audioData      strings.Builder
	done           bool
	partStart      int
	partText       strings.Builder
	pendingSources []*composite.StreamEvent

	unfinished bool
}

func (d Dialect) newEventEncoder(call structure.Call) structure.StreamEncoder {
	e := &eventEncoder{d: d, call: call, model: call.Model, createdAt: time.Now().Unix(), tools: map[string]*encItem{}, searches: map[string]*encItem{}}
	if call.ResponseID != "" {
		e.id = call.ResponseID
	}
	return e
}

func (e *eventEncoder) emit(out *structure.StreamEncodeOutput, typ string, body map[string]any) error {
	body["type"] = typ
	body["sequence_number"] = e.seq
	e.seq++
	b, err := structure.MarshalRaw(body)
	if err != nil {
		return err
	}
	out.Frames = append(out.Frames, structure.Frame{Event: typ, Data: b})
	return nil
}

func (e *eventEncoder) response(status string) map[string]any {
	output := make([]map[string]any, 0, len(e.items))
	for _, it := range e.items {
		output = append(output, it.item)
	}
	return withClientResponseDefaults(map[string]any{"id": e.id, "object": "response", "created_at": e.createdAt, "model": e.model, "status": status, "output": output})
}

func (e *eventEncoder) ensureStarted(out *structure.StreamEncodeOutput) error {
	if e.started {
		return nil
	}
	e.started = true
	if e.id == "" {
		e.id = newItemID("resp")
	}
	if err := e.emit(out, "response.created", map[string]any{"response": e.response("in_progress")}); err != nil {
		return err
	}
	return e.emit(out, "response.in_progress", map[string]any{"response": e.response("in_progress")})
}

func (e *eventEncoder) addItem(out *structure.StreamEncodeOutput, item map[string]any) (*encItem, error) {
	it := &encItem{index: len(e.items), item: item}
	e.items = append(e.items, it)
	return it, e.emit(out, "response.output_item.added", map[string]any{"output_index": it.index, "item": item})
}

func (e *eventEncoder) closeMessage(out *structure.StreamEncodeOutput) error {
	m := e.message
	if m == nil {
		return nil
	}
	e.message = nil
	text := m.text.String()
	part := outputTextPart(text, m.item["annotations"])
	delete(m.item, "annotations")
	base := map[string]any{"item_id": m.item["id"], "output_index": m.index, "content_index": 0}

	if err := e.emit(out, "response.output_text.done", merge(base, map[string]any{"text": text, "logprobs": []any{}})); err != nil {
		return err
	}
	if err := e.emit(out, "response.content_part.done", merge(base, map[string]any{"part": part})); err != nil {
		return err
	}
	m.item["status"] = e.itemStatus()
	m.item["content"] = []map[string]any{part}
	return e.emit(out, "response.output_item.done", map[string]any{"output_index": m.index, "item": m.item})
}

func (e *eventEncoder) closeReasoning(out *structure.StreamEncodeOutput) error {
	r := e.reasoning
	if r == nil {
		return nil
	}
	e.reasoning = nil
	text := r.text.String()
	base := map[string]any{"item_id": r.item["id"], "output_index": r.index, "summary_index": 0}
	if err := e.emit(out, "response.reasoning_summary_text.done", merge(base, map[string]any{"text": text})); err != nil {
		return err
	}
	if err := e.emit(out, "response.reasoning_summary_part.done", merge(base, map[string]any{"part": map[string]any{"type": "summary_text", "text": text}})); err != nil {
		return err
	}
	r.item["summary"] = []map[string]any{{"type": "summary_text", "text": text}}
	if e.unfinished {
		r.item["status"] = "incomplete"
	}
	return e.emit(out, "response.output_item.done", map[string]any{"output_index": r.index, "item": r.item})
}

func (e *eventEncoder) itemStatus() string {
	if e.unfinished {
		return "incomplete"
	}
	return "completed"
}

func (e *eventEncoder) closeUnfinished(out *structure.StreamEncodeOutput) error {
	e.unfinished = true
	if err := e.closeReasoning(out); err != nil {
		return err
	}
	if err := e.closeMessage(out); err != nil {
		return err
	}
	if err := e.closeAudio(out); err != nil {
		return err
	}
	return e.closeOpenCalls(out)
}

func (e *eventEncoder) closeOpenCalls(out *structure.StreamEncodeOutput) error {
	if len(e.tools) == 0 && len(e.searches) == 0 {
		return nil
	}
	open := make([]*encItem, 0, len(e.tools)+len(e.searches))
	for id, it := range e.tools {
		if it.custom {
			it.item["input"] = it.text.String()
		} else {
			it.item["arguments"] = it.text.String()
		}
		it.item["status"] = "incomplete"
		open = append(open, it)
		delete(e.tools, id)
	}
	for id, it := range e.searches {
		it.item["status"] = "failed"
		open = append(open, it)
		delete(e.searches, id)
	}
	slices.SortFunc(open, func(a, b *encItem) int { return a.index - b.index })
	for _, it := range open {
		if err := e.emit(out, "response.output_item.done", map[string]any{"output_index": it.index, "item": it.item}); err != nil {
			return err
		}
	}
	return nil
}

func (e *eventEncoder) writeAudio(out *structure.StreamEncodeOutput, a *ext.AudioOutput) error {
	if err := e.ensureStarted(out); err != nil {
		return err
	}
	if err := e.closeReasoning(out); err != nil {
		return err
	}
	if err := e.closeMessage(out); err != nil {
		return err
	}
	if e.audio == nil {
		id := newItemID("msg")
		if a.ID != nil && *a.ID != "" {
			id = *a.ID
		}
		it, err := e.addItem(out, map[string]any{"id": id, "type": "message", "status": "in_progress", "role": "assistant", "content": []any{}})
		if err != nil {
			return err
		}
		e.audio = it
		e.audioData.Reset()
		if err := e.emit(out, "response.content_part.added", map[string]any{"item_id": id, "output_index": it.index, "content_index": 0, "part": map[string]any{"type": "output_audio", "data": "", "transcript": ""}}); err != nil {
			return err
		}
	}
	base := map[string]any{"item_id": e.audio.item["id"], "output_index": e.audio.index, "content_index": 0}
	if a.Data != "" {
		e.audioData.WriteString(a.Data)
		if err := e.emit(out, "response.audio.delta", merge(base, map[string]any{"delta": a.Data})); err != nil {
			return err
		}
	}
	if t := structure.Deref(a.Transcript); t != "" {
		e.audio.text.WriteString(t)
		return e.emit(out, "response.audio.transcript.delta", merge(base, map[string]any{"delta": t}))
	}
	return nil
}

func (e *eventEncoder) closeAudio(out *structure.StreamEncodeOutput) error {
	a := e.audio
	if a == nil {
		return nil
	}
	e.audio = nil
	transcript := a.text.String()
	part := map[string]any{"type": "output_audio", "data": e.audioData.String(), "transcript": transcript}
	base := map[string]any{"item_id": a.item["id"], "output_index": a.index, "content_index": 0}
	if err := e.emit(out, "response.audio.done", merge(base, map[string]any{})); err != nil {
		return err
	}
	if err := e.emit(out, "response.audio.transcript.done", merge(base, map[string]any{"transcript": transcript})); err != nil {
		return err
	}
	if err := e.emit(out, "response.content_part.done", merge(base, map[string]any{"part": part})); err != nil {
		return err
	}
	a.item["status"] = e.itemStatus()
	a.item["content"] = []map[string]any{part}
	return e.emit(out, "response.output_item.done", map[string]any{"output_index": a.index, "item": a.item})
}

func merge(a, b map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

func (e *eventEncoder) metaID(md map[string]json.RawMessage, prefix string) string {
	if id := gjson.GetBytes(md[e.d.Namespace], "itemId").String(); id != "" {
		return id
	}
	return newItemID(prefix)
}

func (e *eventEncoder) EncodeEvent(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	if e.done {
		return nil
	}
	switch evt.Type {
	case v4.LanguageModelStreamPartTypeResponseMetadata:
		if !e.started {
			if evt.ID != nil && *evt.ID != "" && e.call.ResponseID == "" {
				e.id = *evt.ID
			}
			if m := structure.ResponseModel(evt); m != "" {
				e.model = m
			}
			if evt.Timestamp != nil {
				e.createdAt = evt.Timestamp.Unix()
			}
		}
	case v4.LanguageModelStreamPartTypeTextStart:
		if e.message != nil {
			nextID := structure.ProviderOption(evt.ProviderMetadata, "itemId", e.d.Namespace, "openai").String()
			if nextID != "" && nextID != e.message.item["id"] {
				if err := e.closeMessage(out); err != nil {
					return err
				}
				e.partStart = 0
				e.partText.Reset()
				return nil
			}
			e.partStart = utf8.RuneCountInString(e.message.text.String())
			e.partText.Reset()
			return nil
		}
		e.partStart = 0
		e.partText.Reset()
	case v4.LanguageModelStreamPartTypeTextDelta:
		if structure.Deref(evt.Delta) == "" {
			return nil
		}
		if err := e.ensureStarted(out); err != nil {
			return err
		}
		if err := e.closeReasoning(out); err != nil {
			return err
		}
		if err := e.closeAudio(out); err != nil {
			return err
		}
		if e.message == nil {
			it, err := e.addItem(out, map[string]any{"id": e.metaID(evt.ProviderMetadata, "msg"), "type": "message", "status": "in_progress", "role": "assistant", "content": []any{}})
			if err != nil {
				return err
			}
			e.message = it
			e.partStart = 0
			e.partText.Reset()
			if err := e.emit(out, "response.content_part.added", map[string]any{"item_id": it.item["id"], "output_index": it.index, "content_index": 0, "part": outputTextPart("", nil)}); err != nil {
				return err
			}
			pending := e.pendingSources
			e.pendingSources = nil
			for _, ps := range pending {
				if err := e.EncodeEvent(ps, out); err != nil {
					return err
				}
			}
		}
		e.message.text.WriteString(*evt.Delta)
		e.partText.WriteString(*evt.Delta)
		return e.emit(out, "response.output_text.delta", map[string]any{"item_id": e.message.item["id"], "output_index": e.message.index, "content_index": 0, "delta": *evt.Delta, "logprobs": []any{}})
	case v4.LanguageModelStreamPartTypeTextEnd:
		e.partStart = 0
		e.partText.Reset()
		return e.closeMessage(out)
	case v4.LanguageModelStreamPartTypeReasoningDelta:
		if structure.Deref(evt.Delta) == "" {
			return nil
		}
		if err := e.ensureStarted(out); err != nil {
			return err
		}
		if err := e.closeMessage(out); err != nil {
			return err
		}
		if err := e.closeAudio(out); err != nil {
			return err
		}
		if e.reasoning == nil {
			it, err := e.addItem(out, map[string]any{"id": e.metaID(evt.ProviderMetadata, "rs"), "type": "reasoning", "summary": []any{}})
			if err != nil {
				return err
			}
			e.reasoning = it
			if err := e.emit(out, "response.reasoning_summary_part.added", map[string]any{"item_id": it.item["id"], "output_index": it.index, "summary_index": 0, "part": map[string]any{"type": "summary_text", "text": ""}}); err != nil {
				return err
			}
		}
		e.reasoning.text.WriteString(*evt.Delta)
		return e.emit(out, "response.reasoning_summary_text.delta", map[string]any{"item_id": e.reasoning.item["id"], "output_index": e.reasoning.index, "summary_index": 0, "delta": *evt.Delta})
	case v4.LanguageModelStreamPartTypeReasoningEnd:
		ec := gjson.GetBytes(evt.ProviderMetadata[e.d.Namespace], "reasoningEncryptedContent")
		if e.reasoning == nil {

			if ec.Type != gjson.String || ec.Str == "" {
				return nil
			}
			if err := e.ensureStarted(out); err != nil {
				return err
			}
			if err := e.closeMessage(out); err != nil {
				return err
			}
			if err := e.closeAudio(out); err != nil {
				return err
			}
			it, err := e.addItem(out, map[string]any{"id": e.metaID(evt.ProviderMetadata, "rs"), "type": "reasoning", "summary": []any{}, "encrypted_content": ec.Str})
			if err != nil {
				return err
			}
			return e.emit(out, "response.output_item.done", map[string]any{"output_index": it.index, "item": it.item})
		}
		if ec.Type == gjson.String {
			e.reasoning.item["encrypted_content"] = ec.Str
		}
		return e.closeReasoning(out)
	case v4.LanguageModelStreamPartTypeToolInputStart:
		if call := structure.StreamGatewayCall(evt.Ext); call != nil {
			_, err := e.startSearch(out, call, evt.ProviderMetadata)
			return err
		}
		if structure.ProviderExecuted(evt) {
			return nil
		}
		_, err := e.openTool(out, structure.Deref(evt.ID), structure.Deref(evt.ToolName), evt)
		return err
	case v4.LanguageModelStreamPartTypeToolInputDelta:
		it := e.tools[structure.Deref(evt.ID)]
		if it == nil || structure.Deref(evt.Delta) == "" {
			return nil
		}
		it.text.WriteString(*evt.Delta)
		typ := "response.function_call_arguments.delta"
		if it.custom {
			typ = "response.custom_tool_call_input.delta"
		}
		return e.emit(out, typ, map[string]any{"item_id": it.item["id"], "output_index": it.index, "delta": *evt.Delta})
	case v4.LanguageModelStreamPartTypeToolCall:
		if evt.Interrupted {
			return nil
		}
		if call := structure.StreamGatewayCall(evt.Ext); call != nil {
			return e.finishSearch(out, call, evt.ProviderMetadata)
		}
		if structure.ProviderExecuted(evt) {
			return nil
		}
		callID := structure.Deref(evt.ToolCallID)
		it, ok := e.tools[callID]
		if !ok || it == nil {
			opened, err := e.openTool(out, callID, structure.Deref(evt.ToolName), evt)
			if err != nil {
				return err
			}
			it = opened
		}
		delete(e.tools, callID)
		if it.custom {
			return e.finishCustomTool(out, it, structure.Deref(evt.Input))
		}
		args := structure.Deref(evt.Input)
		if strings.TrimSpace(args) == "" {
			args = it.text.String()
		}
		if strings.TrimSpace(args) == "" {
			args = "{}"
		}
		if it.text.Len() == 0 {
			if err := e.emit(out, "response.function_call_arguments.delta", map[string]any{"item_id": it.item["id"], "output_index": it.index, "delta": args}); err != nil {
				return err
			}
		}
		if err := e.emit(out, "response.function_call_arguments.done", map[string]any{"item_id": it.item["id"], "output_index": it.index, "arguments": args}); err != nil {
			return err
		}
		it.item["arguments"], it.item["status"] = args, "completed"
		return e.emit(out, "response.output_item.done", map[string]any{"output_index": it.index, "item": it.item})
	case v4.LanguageModelStreamPartTypeFile:

		if evt.Ext != nil && evt.Ext.AudioOutput != nil {
			return e.writeAudio(out, evt.Ext.AudioOutput)
		}
		return e.encodeImage(evt, out)
	case v4.LanguageModelStreamPartTypeCustom:
		return e.encodeCustom(evt, out)
	case v4.LanguageModelStreamPartTypeSource:
		if e.message == nil {
			if (evt.URL != nil && *evt.URL != "") || (evt.Ext != nil && len(evt.Ext.Citation) > 0) {
				e.pendingSources = append(e.pendingSources, evt)
			}
			return nil
		}
		xai := e.d.Namespace == "xai"
		written := utf8.RuneCountInString(e.message.text.String())
		partStr := e.partText.String()
		if evt.Ext != nil && len(evt.Ext.Citation) > 0 {
			for _, c := range evt.Ext.Citation {
				if c.Anchor == nil && structure.Deref(c.URL) == "" && e.partStart == 0 && structure.IsResponsesAnnotation(c.Native, xai) {
					var ann map[string]any
					if err := json.Unmarshal(c.Native, &ann); err != nil {
						return err
					}
					if err := e.annotate(out, ann); err != nil {
						return err
					}
					continue
				}
				if structure.Deref(c.URL) == "" {
					continue
				}
				start, end := structure.StreamCitationSpan(c, partStr, e.partStart, written)
				if err := e.annotate(out, urlCitation(c, start, end)); err != nil {
					return err
				}
			}
			return nil
		}
		if evt.URL == nil || *evt.URL == "" {
			return nil
		}
		return e.annotate(out, urlCitation(ext.Citation{URL: evt.URL, Title: evt.Title}, written, written))
	case v4.LanguageModelStreamPartTypeFinish:
		if err := e.ensureStarted(out); err != nil {
			return err
		}
		if evt.FinishReason != nil && responseStatus(string(evt.FinishReason.Unified)) == "incomplete" {
			e.unfinished = true
		}
		if err := e.closeReasoning(out); err != nil {
			return err
		}
		if err := e.closeMessage(out); err != nil {
			return err
		}
		if err := e.closeAudio(out); err != nil {
			return err
		}

		if err := e.closeOpenCalls(out); err != nil {
			return err
		}
		e.done = true
		resp := e.response("completed")
		resp["usage"] = ClientUsage(evt.LanguageModelStreamPart.Usage)
		if err := e.emit(out, "response.completed", map[string]any{"response": resp}); err != nil {
			return err
		}
		out.FinishCarrier = len(out.Frames) - 1
	case v4.LanguageModelStreamPartTypeError:

		if err := e.ensureStarted(out); err != nil {
			return err
		}
		if err := e.closeUnfinished(out); err != nil {
			return err
		}
		se := structure.ReadStreamError(evt.Error)
		e.done = true
		resp := e.response("failed")
		resp["error"] = map[string]any{"code": errorCode(se), "message": se.Message}
		resp["usage"] = ClientUsage(nil)
		return e.emit(out, "response.failed", map[string]any{"response": resp})
	}
	return nil
}

var errorCodes = map[string]bool{
	"server_error": true, "rate_limit_exceeded": true, "invalid_prompt": true, "data_residency_mismatch": true,
	"bio_policy": true, "misalignment_policy_violation": true, "vector_store_timeout": true, "invalid_image": true,
	"invalid_image_format": true, "invalid_base64_image": true, "invalid_image_url": true, "image_too_large": true,
	"image_too_small": true, "image_parse_error": true, "image_content_policy_violation": true,
	"invalid_image_mode": true, "image_file_too_large": true, "unsupported_image_media_type": true,
	"empty_image_file": true, "failed_to_download_image": true, "image_file_not_found": true,
}

var codexErrorCodes = map[string]bool{
	"context_length_exceeded": true, "server_is_overloaded": true, "slow_down": true, "cyber_policy": true,
}

func errorCode(se structure.StreamError) string {
	if codexErrorCodes[se.Code] {
		return se.Code
	}
	for _, name := range [...]string{se.Code, se.Type} {
		if errorCodes[name] {
			return name
		}
	}
	if se.Status == http.StatusTooManyRequests {
		return "rate_limit_exceeded"
	}
	return "server_error"
}

func isCompactionCustomKind(kind string) bool {
	if isCompactionItemType(kind) {
		return true
	}
	return strings.HasSuffix(kind, ".compaction") ||
		strings.HasSuffix(kind, ".compaction_summary") ||
		strings.HasSuffix(kind, ".context_compaction")
}

func customCompactionMeta(namespace, kind string, md map[string]json.RawMessage) (gjson.Result, bool) {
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
	for _, ns := range []string{namespace, "openai"} {
		if ns == "" {
			continue
		}
		if v, ok := tryRaw(md[ns]); ok {
			if isCompactionCustomKind(kind) || isCompactionItemType(v.Get("type").String()) {
				return v, true
			}
			if !fallback.Exists() {
				fallback = v
			}
		}
	}
	if ns, _, ok := strings.Cut(kind, "."); ok && ns != "" {
		if v, ok := tryRaw(md[ns]); ok {
			if isCompactionCustomKind(kind) || isCompactionItemType(v.Get("type").String()) {
				return v, true
			}
		}
	}
	for _, raw := range md {
		if v, ok := tryRaw(raw); ok && isCompactionItemType(v.Get("type").String()) {
			return v, true
		}
	}
	if isCompactionCustomKind(kind) {
		return fallback, true
	}
	return gjson.Result{}, false
}

func compactionWireItem(md gjson.Result) (string, map[string]any) {
	id := md.Get("itemId").String()
	if id == "" {
		id = md.Get("id").String()
	}
	if id == "" {
		id = newItemID("cmp")
	}
	enc := md.Get("encryptedContent")
	if !enc.Exists() {
		enc = md.Get("encrypted_content")
	}
	item := map[string]any{
		"id":                id,
		"type":              "compaction",
		"encrypted_content": enc.String(),
	}
	if extra := md.Get("extra"); extra.IsObject() {
		extra.ForEach(func(k, v gjson.Result) bool {
			key := k.String()
			if key == "id" || key == "type" || key == "encrypted_content" {
				return true
			}
			item[key] = json.RawMessage(v.Raw)
			return true
		})
	}
	if m := md.Get("itemMetadata"); m.Exists() && m.Type != gjson.Null {
		item["metadata"] = json.RawMessage(m.Raw)
	} else if m := md.Get("metadata"); m.Exists() && m.Type != gjson.Null {
		item["metadata"] = json.RawMessage(m.Raw)
	}
	if m := md.Get("internalChatMessageMetadataPassthrough"); m.Exists() && m.Type != gjson.Null {
		item["internal_chat_message_metadata_passthrough"] = json.RawMessage(m.Raw)
	} else if m := md.Get("internal_chat_message_metadata_passthrough"); m.Exists() && m.Type != gjson.Null {
		item["internal_chat_message_metadata_passthrough"] = json.RawMessage(m.Raw)
	}
	if ph := md.Get("phase"); ph.Exists() && ph.Type != gjson.Null {
		item["phase"] = json.RawMessage(ph.Raw)
	}
	return id, item
}

func (e *eventEncoder) encodeCustom(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	md, ok := customCompactionMeta(e.d.Namespace, structure.Deref(evt.Kind), evt.ProviderMetadata)
	if !ok {
		return nil
	}
	if err := e.ensureStarted(out); err != nil {
		return err
	}
	if err := e.closeReasoning(out); err != nil {
		return err
	}
	if err := e.closeMessage(out); err != nil {
		return err
	}
	if err := e.closeAudio(out); err != nil {
		return err
	}
	id, doneItem := compactionWireItem(md)
	it, err := e.addItem(out, map[string]any{"id": id, "type": "compaction", "encrypted_content": ""})
	if err != nil {
		return err
	}
	it.item = doneItem
	return e.emit(out, "response.output_item.done", map[string]any{"output_index": it.index, "item": it.item})
}

func (e *eventEncoder) encodeImage(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	g, ok := structure.GeneratedStreamImageOf(structure.Deref(evt.MediaType), evt.Data)
	if !ok {
		return nil
	}
	if g.Base64 == "" {
		text := &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, Delta: structure.Ptr(g.Markdown())}}
		return e.EncodeEvent(text, out)
	}
	if err := e.ensureStarted(out); err != nil {
		return err
	}
	if err := e.closeReasoning(out); err != nil {
		return err
	}
	if err := e.closeMessage(out); err != nil {
		return err
	}
	if err := e.closeAudio(out); err != nil {
		return err
	}

	it, err := e.addItem(out, map[string]any{"type": "image_generation_call", "id": e.metaID(evt.ProviderMetadata, "ig"), "status": "in_progress", "result": nil})
	if err != nil {
		return err
	}
	base := map[string]any{"item_id": it.item["id"], "output_index": it.index}
	for _, typ := range []string{"response.image_generation_call.in_progress", "response.image_generation_call.generating", "response.image_generation_call.completed"} {
		if err := e.emit(out, typ, merge(base, nil)); err != nil {
			return err
		}
	}
	it.item = imageGenerationCallItem(it.item["id"].(string), g, "completed")
	return e.emit(out, "response.output_item.done", map[string]any{"output_index": it.index, "item": it.item})
}

func (e *eventEncoder) finishCustomTool(out *structure.StreamEncodeOutput, it *encItem, raw string) error {
	input := raw
	if v := gjson.Parse(raw); v.Type == gjson.String && gjson.Valid(raw) {
		input = v.Str
	}
	if raw == "" {
		input = it.text.String()
	}
	if it.text.Len() == 0 && input != "" {
		if err := e.emit(out, "response.custom_tool_call_input.delta", map[string]any{"item_id": it.item["id"], "output_index": it.index, "delta": input}); err != nil {
			return err
		}
	}
	if err := e.emit(out, "response.custom_tool_call_input.done", map[string]any{"item_id": it.item["id"], "output_index": it.index, "input": input}); err != nil {
		return err
	}
	it.item["input"], it.item["status"] = input, "completed"
	return e.emit(out, "response.output_item.done", map[string]any{"output_index": it.index, "item": it.item})
}

func (e *eventEncoder) openTool(out *structure.StreamEncodeOutput, callID, name string, evt *composite.StreamEvent) (*encItem, error) {
	if err := e.ensureStarted(out); err != nil {
		return nil, err
	}
	if err := e.closeReasoning(out); err != nil {
		return nil, err
	}
	if err := e.closeMessage(out); err != nil {
		return nil, err
	}
	if err := e.closeAudio(out); err != nil {
		return nil, err
	}
	md := evt.ProviderMetadata
	var ident *ext.ItemIdentity
	if evt.Ext != nil {
		ident = evt.Ext.ItemIdentity
	}
	custom := e.d.freeformCall(ident, md)
	var item map[string]any
	if custom {
		id := ""
		if ident != nil {
			id = ident.ItemID
		}
		if id == "" {
			id = e.metaID(md, customToolCallIDPrefix)
		}
		item = map[string]any{"id": id, "type": customToolCallType, "status": "in_progress", "call_id": callID, "name": name, "input": ""}
	} else {
		item = map[string]any{"id": e.metaID(md, "fc"), "type": "function_call", "status": "in_progress", "call_id": callID, "name": name, "arguments": ""}
	}

	ns := evt.ToolNamespace
	if ns == "" {
		ns = gjson.GetBytes(md[e.d.Namespace], "namespace").String()
	}
	if ns != "" {
		item["namespace"] = ns
	}
	it, err := e.addItem(out, item)
	if err != nil {
		return nil, err
	}
	it.custom = custom
	e.tools[callID] = it
	return it, nil
}

func (e *eventEncoder) annotate(out *structure.StreamEncodeOutput, ann map[string]any) error {
	m := e.message
	list, _ := m.item["annotations"].([]any)
	idx := len(list)
	m.item["annotations"] = append(list, ann)
	return e.emit(out, "response.output_text.annotation.added", map[string]any{"item_id": m.item["id"], "output_index": m.index, "content_index": 0, "annotation_index": idx, "annotation": ann})
}

func (e *eventEncoder) startSearch(out *structure.StreamEncodeOutput, call *ext.ServerToolCall, md map[string]json.RawMessage) (*encItem, error) {
	if err := e.ensureStarted(out); err != nil {
		return nil, err
	}
	if err := e.closeReasoning(out); err != nil {
		return nil, err
	}
	if err := e.closeMessage(out); err != nil {
		return nil, err
	}
	if err := e.closeAudio(out); err != nil {
		return nil, err
	}
	it, err := e.addItem(out, map[string]any{"id": e.d.gatewayCallItemID(md), "type": "web_search_call", "status": "in_progress"})
	if err != nil {
		return nil, err
	}
	e.searches[call.ID] = it
	for _, name := range []string{"response.web_search_call.in_progress", "response.web_search_call.searching"} {
		if err := e.emit(out, name, map[string]any{"item_id": it.item["id"], "output_index": it.index}); err != nil {
			return nil, err
		}
	}
	return it, nil
}

func (e *eventEncoder) finishSearch(out *structure.StreamEncodeOutput, call *ext.ServerToolCall, md map[string]json.RawMessage) error {
	it := e.searches[call.ID]
	if it == nil {
		started, err := e.startSearch(out, call, md)
		if err != nil {
			return err
		}
		it = started
	}
	delete(e.searches, call.ID)
	if err := e.emit(out, "response.web_search_call.completed", map[string]any{"item_id": it.item["id"], "output_index": it.index}); err != nil {
		return err
	}
	it.item["status"], it.item["action"] = "completed", webSearchAction(call)
	if err := e.emit(out, "response.output_item.done", map[string]any{"output_index": it.index, "item": it.item}); err != nil {
		return err
	}
	carrier := e.d.gatewayCarrier(call, md)
	if carrier == nil {
		return nil
	}
	c, err := e.addItem(out, carrier)
	if err != nil {
		return err
	}
	return e.emit(out, "response.output_item.done", map[string]any{"output_index": c.index, "item": c.item})
}

func (e *eventEncoder) Close(*structure.StreamEncodeOutput) error { return nil }

type finishReasonEncoder struct{}

func newFinishReasonEncoder(structure.Call) structure.StreamEncoder { return finishReasonEncoder{} }

func (finishReasonEncoder) EncodeEvent(*composite.StreamEvent, *structure.StreamEncodeOutput) error {
	return nil
}

func (finishReasonEncoder) WriteFinish(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	if evt.FinishReason == nil {
		return nil
	}
	status := responseStatus(string(evt.FinishReason.Unified))
	if status == "completed" {
		return nil
	}
	f := &out.Frames[out.FinishCarrier]
	w := &structure.Wire{Body: f.Data}
	reason := "max_output_tokens"
	if evt.FinishReason.Unified == v4.LanguageModelFinishReasonUnifiedContentFilter {
		reason = "content_filter"
	}
	for path, v := range map[string]any{"type": "response.incomplete", "response.status": status, "response.incomplete_details": map[string]string{"reason": reason}} {
		if err := w.Set(path, v); err != nil {
			return err
		}
	}
	f.Event, f.Data = "response.incomplete", w.Body
	return nil
}

func (finishReasonEncoder) Close(*structure.StreamEncodeOutput) error { return nil }

// RegisterShared handles register shared.
func (d Dialect) RegisterShared(r *structure.Registry, prefix string) {
	r.Func(prefix+"DecodeInput", d.DecodeInput)
	r.Func(prefix+"PrepareTools", d.PrepareTools)
	r.Func(prefix+"DecodeTools", d.DecodeTools)
	r.Func(prefix+"PrepareToolChoice", d.PrepareToolChoice)
	r.Func(prefix+"DecodeToolChoice", d.DecodeToolChoice)
	r.Func(prefix+"ApplyHeaders", d.ApplyHeaders)
	r.Func(prefix+"EncodeOutput", d.EncodeOutput)
	r.Func(prefix+"DecodeResponseTimestamp", DecodeResponseTimestamp)
	r.Encoder(prefix+"EncodeStreamEvent", d.newEventEncoder)
}

// NewFinishReasonEncoder constructs and initializes a finish reason encoder.
func NewFinishReasonEncoder(call structure.Call) structure.StreamEncoder {
	return newFinishReasonEncoder(call)
}

// Register handles register.
func Register(r *structure.Registry) {
	r.OutputReader("openai_responses", ReadStreamOutput)
	OpenAI.RegisterShared(r, pkgPath)
	r.Func(pkgPath+"ConvertInput", OpenAI.ConvertInput)
	r.Func(pkgPath+"DecodeOutput", OpenAI.DecodeOutput)
	r.Decoder(pkgPath+"DecodeStreamEvent", OpenAI.newEventDecoder)
	r.Func(pkgPath+"ApplyReasoning", OpenAI.ApplyReasoning)
	r.Func(pkgPath+"DecodeReasoning", OpenAI.DecodeReasoning)
	r.Decoder(pkgPath+"DecodeStreamFinishReason", OpenAI.newFinishReasonDecoder)
	r.Encoder(pkgPath+"EncodeStreamFinishReason", newFinishReasonEncoder)
	r.Func(pkgPath+"ConvertResponseFormat", OpenAI.ConvertResponseFormat)
	r.Func(pkgPath+"DecodeResponseFormat", OpenAI.DecodeResponseFormat)
	r.Func(pkgPath+"DecodeProviderMetadata", OpenAI.DecodeProviderMetadata)
	r.Func(pkgPath+"EncodeProviderMetadata", OpenAI.EncodeProviderMetadata)
	r.RequestFinalizer("openai_responses", applyEndpointLimits)
}
