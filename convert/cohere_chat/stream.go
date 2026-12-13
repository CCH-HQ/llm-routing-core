// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package coherechat

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

func streamEvent(t v4.LanguageModelStreamPartType) *composite.StreamEvent {
	return &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: t}}
}

type openContentBlock struct {
	kind string // "text" | "thinking"
	id   string
	open bool
}

type openToolBlock struct {
	id      string
	name    string
	args    strings.Builder
	started bool
	done    bool
}

type streamDecoder struct {
	msgID        string
	contents     map[int]*openContentBlock
	tools        map[int]*openToolBlock
	planOpen     bool
	planID       string
	toolPlanBuf  strings.Builder
	seenSources  map[string]bool
	seenToolIDs  map[string]bool
	usage        gjson.Result
	finishRaw    string
	hasError     bool
	ended        bool
	metadataDone bool
}

func newStreamDecoder(structure.Call) structure.StreamDecoder {
	return &streamDecoder{
		contents:    map[int]*openContentBlock{},
		tools:       map[int]*openToolBlock{},
		seenSources: map[string]bool{},
		seenToolIDs: map[string]bool{},
	}
}

func (d *streamDecoder) DecodeFrame(f structure.Frame, out *structure.StreamDecodeOutput) error {
	trimmed := strings.TrimSpace(string(f.Data))
	if trimmed == "" || trimmed == "[DONE]" || f.Event == "done" {
		if trimmed == "[DONE]" || f.Event == "done" {
			d.ended = true
		}
		return nil
	}
	if !gjson.ValidBytes(f.Data) {
		d.closeAllOpen(true, out)
		d.hasError = true
		d.ended = true
		ev := streamEvent(v4.LanguageModelStreamPartTypeError)
		b, _ := json.Marshal(map[string]string{"message": "invalid JSON chunk", "text": trimmed})
		ev.Error = b
		out.Events = append(out.Events, ev)
		return d.recordFinish(out)
	}
	doc := gjson.ParseBytes(f.Data)

	evType := doc.Get("type").String()
	if evType == "" {
		evType = f.Event
	}

	switch evType {
	case "message-start":
		d.msgID = doc.Get("id").String()
		if d.msgID == "" {
			d.msgID = doc.Get("delta.message.id").String()
		}
		if !d.metadataDone && d.msgID != "" {
			d.metadataDone = true
			ev := streamEvent(v4.LanguageModelStreamPartTypeResponseMetadata)
			ev.ID = structure.Ptr(d.msgID)
			out.Events = append(out.Events, ev)
		}

	case "content-start":
		idx := int(doc.Get("index").Int())
		kind := doc.Get("delta.message.content.type").String()
		if kind == "" {
			kind = "text"
		}
		id := "blk-" + strconv.Itoa(idx)
		cb := &openContentBlock{kind: kind, id: id, open: true}
		d.contents[idx] = cb
		if kind == "thinking" {
			st := streamEvent(v4.LanguageModelStreamPartTypeReasoningStart)
			st.ID = structure.Ptr(id)
			out.Events = append(out.Events, st)
			if th := doc.Get("delta.message.content.thinking").String(); th != "" {
				dl := streamEvent(v4.LanguageModelStreamPartTypeReasoningDelta)
				dl.ID = structure.Ptr(id)
				dl.Delta = structure.Ptr(th)
				out.Events = append(out.Events, dl)
			}
		} else {
			st := streamEvent(v4.LanguageModelStreamPartTypeTextStart)
			st.ID = structure.Ptr(id)
			out.Events = append(out.Events, st)
			if txt := doc.Get("delta.message.content.text").String(); txt != "" {
				dl := streamEvent(v4.LanguageModelStreamPartTypeTextDelta)
				dl.ID = structure.Ptr(id)
				dl.Delta = structure.Ptr(txt)
				out.Events = append(out.Events, dl)
			}
		}

	case "content-delta":
		idx := int(doc.Get("index").Int())
		cb := d.contents[idx]
		content := doc.Get("delta.message.content")
		if cb == nil {
			kind := "text"
			if content.Get("thinking").Exists() {
				kind = "thinking"
			}
			cb = &openContentBlock{kind: kind, id: "blk-" + strconv.Itoa(idx), open: true}
			d.contents[idx] = cb
			if kind == "thinking" {
				st := streamEvent(v4.LanguageModelStreamPartTypeReasoningStart)
				st.ID = structure.Ptr(cb.id)
				out.Events = append(out.Events, st)
			} else {
				st := streamEvent(v4.LanguageModelStreamPartTypeTextStart)
				st.ID = structure.Ptr(cb.id)
				out.Events = append(out.Events, st)
			}
		}
		if cb.kind == "thinking" {
			if th := content.Get("thinking").String(); th != "" {
				dl := streamEvent(v4.LanguageModelStreamPartTypeReasoningDelta)
				dl.ID = structure.Ptr(cb.id)
				dl.Delta = structure.Ptr(th)
				out.Events = append(out.Events, dl)
			}
		} else {
			if txt := content.Get("text").String(); txt != "" {
				dl := streamEvent(v4.LanguageModelStreamPartTypeTextDelta)
				dl.ID = structure.Ptr(cb.id)
				dl.Delta = structure.Ptr(txt)
				out.Events = append(out.Events, dl)
			}
		}

	case "content-end":
		idx := int(doc.Get("index").Int())
		d.closeContent(idx, out)

	case "tool-plan-delta":
		tp := doc.Get("delta.message.tool_plan").String()
		if tp != "" {
			d.toolPlanBuf.WriteString(tp)
			if !d.planOpen {
				d.planOpen = true
				d.planID = "tool-plan"
				st := streamEvent(v4.LanguageModelStreamPartTypeReasoningStart)
				st.ID = structure.Ptr(d.planID)
				out.Events = append(out.Events, st)
			}
			dl := streamEvent(v4.LanguageModelStreamPartTypeReasoningDelta)
			dl.ID = structure.Ptr(d.planID)
			dl.Delta = structure.Ptr(tp)
			out.Events = append(out.Events, dl)
		}

	case "tool-call-start":
		d.closePlan(out)
		idx := int(doc.Get("index").Int())

		tc := doc.Get("delta.message.tool_calls")
		if tc.IsArray() {
			tc = tc.Get("0")
		}
		id := tc.Get("id").String()
		if id == "" || d.seenToolIDs[id] {
			id = "call_" + structure.GenerateID()
		}
		d.seenToolIDs[id] = true
		name := tc.Get("function.name").String()
		tb := &openToolBlock{id: id, name: name, started: true}
		d.tools[idx] = tb
		st := streamEvent(v4.LanguageModelStreamPartTypeToolInputStart)
		st.ID = structure.Ptr(id)
		st.ToolName = structure.Ptr(name)
		out.Events = append(out.Events, st)
		if initArgs := tc.Get("function.arguments").String(); initArgs != "" && initArgs != "{}" && initArgs != "null" {
			tb.args.WriteString(initArgs)
			dl := streamEvent(v4.LanguageModelStreamPartTypeToolInputDelta)
			dl.ID = structure.Ptr(id)
			dl.Delta = structure.Ptr(initArgs)
			out.Events = append(out.Events, dl)
		}

	case "tool-call-delta":
		idx := int(doc.Get("index").Int())
		tb := d.tools[idx]
		tc := doc.Get("delta.message.tool_calls")
		if tc.IsArray() {
			tc = tc.Get("0")
		}
		frag := tc.Get("function.arguments").String()
		if tb != nil && frag != "" {
			tb.args.WriteString(frag)
			dl := streamEvent(v4.LanguageModelStreamPartTypeToolInputDelta)
			dl.ID = structure.Ptr(tb.id)
			dl.Delta = structure.Ptr(frag)
			out.Events = append(out.Events, dl)
		}

	case "tool-call-end":
		idx := int(doc.Get("index").Int())
		d.closeTool(idx, out)

	case "citation-start":
		cit := doc.Get("delta.message.citations")
		if cit.IsArray() {
			cit = cit.Get("0")
		}
		if cit.IsObject() {
			ec, srcs := decodeCohereCitation(cit)
			for _, src := range srcs {
				key := structure.Deref(src.ID) + "|" + structure.Deref(src.URL) + "|" + structure.Deref(src.Title)
				if d.seenSources[key] {
					continue
				}
				d.seenSources[key] = true
				ev := streamEvent(v4.LanguageModelStreamPartTypeSource)
				ev.SourceType = (*v4.LanguageModelStreamPartSourceType)(src.SourceType)
				ev.ID, ev.URL, ev.Title, ev.MediaType = src.ID, src.URL, src.Title, src.MediaType
				ev.Ext = &composite.StreamExt{Citation: []ext.Citation{ec}}
				out.Events = append(out.Events, ev)
			}
		}

	case "citation-end", "debug":

	case "message-end":
		d.ended = true
		delta := doc.Get("delta")
		if errStr := delta.Get("error"); errStr.Exists() && errStr.Type != gjson.Null && errStr.String() != "" {
			d.closeAllOpen(true, out)
			d.hasError = true
			ev := streamEvent(v4.LanguageModelStreamPartTypeError)
			b, _ := json.Marshal(map[string]string{"message": errStr.String()})
			ev.Error = b
			out.Events = append(out.Events, ev)
		}
		if fr := delta.Get("finish_reason").String(); fr != "" {
			d.finishRaw = fr
		}
		if u := delta.Get("usage"); u.IsObject() {
			d.usage = u
		}
		return d.recordFinish(out)

	case "error":
		d.closeAllOpen(true, out)
		d.hasError = true
		d.ended = true
		msg := doc.Get("message").String()
		if msg == "" {
			msg = doc.Raw
		}
		ev := streamEvent(v4.LanguageModelStreamPartTypeError)
		b, _ := json.Marshal(map[string]string{"message": msg})
		ev.Error = b
		out.Events = append(out.Events, ev)
		return d.recordFinish(out)
	}
	return nil
}

func (d *streamDecoder) closeContent(idx int, out *structure.StreamDecodeOutput) {
	cb := d.contents[idx]
	if cb == nil || !cb.open {
		return
	}
	cb.open = false
	if cb.kind == "thinking" {
		end := streamEvent(v4.LanguageModelStreamPartTypeReasoningEnd)
		end.ID = structure.Ptr(cb.id)
		out.Events = append(out.Events, end)
	} else {
		end := streamEvent(v4.LanguageModelStreamPartTypeTextEnd)
		end.ID = structure.Ptr(cb.id)
		out.Events = append(out.Events, end)
	}
}

func (d *streamDecoder) closePlan(out *structure.StreamDecodeOutput) {
	if !d.planOpen {
		return
	}
	d.planOpen = false
	end := streamEvent(v4.LanguageModelStreamPartTypeReasoningEnd)
	end.ID = structure.Ptr(d.planID)
	out.Events = append(out.Events, end)
}

func (d *streamDecoder) closeTool(idx int, out *structure.StreamDecodeOutput) {
	d.closeToolWithInterrupted(idx, false, out)
}

func (d *streamDecoder) closeToolWithInterrupted(idx int, cutStream bool, out *structure.StreamDecodeOutput) {
	tb := d.tools[idx]
	if tb == nil || !tb.started || tb.done {
		return
	}
	tb.done = true
	end := streamEvent(v4.LanguageModelStreamPartTypeToolInputEnd)
	end.ID = structure.Ptr(tb.id)
	out.Events = append(out.Events, end)

	origArgs := strings.TrimSpace(tb.args.String())
	rawArgs := origArgs
	if rawArgs == "" || rawArgs == "null" {
		rawArgs = "{}"
	} else if !cutStream && !gjson.Valid(rawArgs) {
		if b, err := json.Marshal(tb.args.String()); err == nil {
			rawArgs = string(b)
		}
	}
	call := streamEvent(v4.LanguageModelStreamPartTypeToolCall)
	call.ToolCallID = structure.Ptr(tb.id)
	call.ToolName = structure.Ptr(tb.name)
	call.Input = structure.Ptr(rawArgs)

	call.Interrupted = cutStream
	if !call.Interrupted && idx == 0 && d.toolPlanBuf.Len() > 0 {
		if raw, err := structure.MarshalRaw(map[string]string{"toolPlan": d.toolPlanBuf.String()}); err == nil {
			call.ProviderMetadata = map[string]json.RawMessage{namespace: raw}
		}
	}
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
		u := ParseUsage(d.usage)
		if raw, err := structure.MarshalRaw(u); err == nil {
			out.SetFinish("usage", raw)
		}
		md := map[string]any{}
		if bu := d.usage.Get("billed_units"); bu.IsObject() {
			md["billedUnits"] = json.RawMessage(bu.Raw)
		}
		if d.toolPlanBuf.Len() > 0 {
			md["toolPlan"] = d.toolPlanBuf.String()
		}
		if len(md) > 0 {
			if raw, err := structure.MarshalRaw(md); err == nil {
				out.SetFinish("providerMetadata."+namespace, raw)
			}
		}
	}
	return nil
}

func (d *streamDecoder) closeAllOpen(cutStream bool, out *structure.StreamDecodeOutput) {
	contentIdxs := make([]int, 0, len(d.contents))
	for idx := range d.contents {
		contentIdxs = append(contentIdxs, idx)
	}
	slices.Sort(contentIdxs)
	for _, idx := range contentIdxs {
		d.closeContent(idx, out)
	}
	d.closePlan(out)
	toolIdxs := make([]int, 0, len(d.tools))
	for idx := range d.tools {
		toolIdxs = append(toolIdxs, idx)
	}
	slices.Sort(toolIdxs)
	for _, idx := range toolIdxs {
		d.closeToolWithInterrupted(idx, cutStream, out)
	}
}

func (d *streamDecoder) Close(out *structure.StreamDecodeOutput) error {
	d.closeAllOpen(!d.ended || d.hasError, out)
	fin := streamEvent(v4.LanguageModelStreamPartTypeFinish)
	fin.FinishReason = &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedOther}
	fin.LanguageModelStreamPart.Usage = &v4.LanguageModelUsage{}
	fin.Interrupted = !d.ended && !d.hasError
	out.Events = append(out.Events, fin)
	return d.recordFinish(out)
}

type streamEncoder struct {
	id             string
	started        bool
	nextContent    int
	activeContent  int
	activeKind     string
	nextTool       int
	completedTools int
	nextCitation   int
	toolIdxByID    map[string]int
	openTools      map[int]bool
}

func newStreamEncoder(call structure.Call) structure.StreamEncoder {
	id := call.ResponseID
	if id == "" {
		id = structure.GenerateID()
	}
	return &streamEncoder{
		id:            id,
		activeContent: -1,
		toolIdxByID:   map[string]int{},
		openTools:     map[int]bool{},
	}
}

func (e *streamEncoder) emit(out *structure.StreamEncodeOutput, evType string, payload map[string]any) error {
	payload["type"] = evType
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	out.Frames = append(out.Frames, structure.Frame{Event: evType, Data: b})
	return nil
}

func (e *streamEncoder) ensureStarted(out *structure.StreamEncodeOutput) error {
	if e.started {
		return nil
	}
	e.started = true
	return e.emit(out, "message-start", map[string]any{
		"id": e.id,
		"delta": map[string]any{
			"message": map[string]any{
				"role":       "assistant",
				"content":    []any{},
				"tool_plan":  "",
				"tool_calls": []any{},
				"citations":  []any{},
			},
		},
	})
}

func (e *streamEncoder) closeActiveContent(out *structure.StreamEncodeOutput) error {
	if e.activeContent < 0 {
		return nil
	}
	idx := e.activeContent
	e.activeContent = -1
	e.activeKind = ""
	return e.emit(out, "content-end", map[string]any{"index": idx})
}

func (e *streamEncoder) openContent(out *structure.StreamEncodeOutput, kind string) error {
	if e.activeContent >= 0 && e.activeKind == kind {
		return nil
	}
	if err := e.closeActiveContent(out); err != nil {
		return err
	}
	idx := e.nextContent
	e.nextContent++
	e.activeContent = idx
	e.activeKind = kind
	block := map[string]any{"type": kind}
	if kind == "thinking" {
		block["thinking"] = ""
	} else {
		block["text"] = ""
	}
	return e.emit(out, "content-start", map[string]any{
		"index": idx,
		"delta": map[string]any{"message": map[string]any{"content": block}},
	})
}

func (e *streamEncoder) EncodeEvent(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	switch evt.Type {
	case v4.LanguageModelStreamPartTypeResponseMetadata:
		if !e.started && evt.ID != nil && *evt.ID != "" {
			e.id = *evt.ID
		}
		return e.ensureStarted(out)

	case v4.LanguageModelStreamPartTypeReasoningDelta:
		txt := structure.Deref(evt.Delta)
		if txt == "" {
			return nil
		}
		if err := e.ensureStarted(out); err != nil {
			return err
		}
		if err := e.openContent(out, "thinking"); err != nil {
			return err
		}
		return e.emit(out, "content-delta", map[string]any{
			"index": e.activeContent,
			"delta": map[string]any{"message": map[string]any{"content": map[string]any{"thinking": txt}}},
		})

	case v4.LanguageModelStreamPartTypeFile:
		g, ok := structure.GeneratedStreamImageOf(structure.Deref(evt.MediaType), evt.Data)
		if !ok {
			return nil
		}
		uri := g.Markdown()
		if uri == "" {
			return nil
		}
		if err := e.ensureStarted(out); err != nil {
			return err
		}
		if err := e.openContent(out, "text"); err != nil {
			return err
		}
		return e.emit(out, "content-delta", map[string]any{
			"index": e.activeContent,
			"delta": map[string]any{"message": map[string]any{"content": map[string]any{"text": uri}}},
		})

	case v4.LanguageModelStreamPartTypeTextDelta:
		txt := structure.Deref(evt.Delta)
		if txt == "" {
			return nil
		}
		if err := e.ensureStarted(out); err != nil {
			return err
		}
		if err := e.openContent(out, "text"); err != nil {
			return err
		}
		return e.emit(out, "content-delta", map[string]any{
			"index": e.activeContent,
			"delta": map[string]any{"message": map[string]any{"content": map[string]any{"text": txt}}},
		})

	case v4.LanguageModelStreamPartTypeTextEnd, v4.LanguageModelStreamPartTypeReasoningEnd:
		return e.closeActiveContent(out)

	case v4.LanguageModelStreamPartTypeToolInputStart:
		if structure.ProviderExecuted(evt) || structure.StreamGatewayCall(evt.Ext) != nil {
			return nil
		}
		if err := e.ensureStarted(out); err != nil {
			return err
		}
		if err := e.closeActiveContent(out); err != nil {
			return err
		}
		id := structure.Deref(evt.ID)
		if id == "" {
			id = "call_" + structure.GenerateID()
		}
		idx := e.nextTool
		e.nextTool++
		e.toolIdxByID[id] = idx
		e.openTools[idx] = true
		return e.emit(out, "tool-call-start", map[string]any{
			"index": idx,
			"delta": map[string]any{
				"message": map[string]any{
					"tool_calls": map[string]any{
						"id":   id,
						"type": "function",
						"function": map[string]any{
							"name":      structure.Deref(evt.ToolName),
							"arguments": "",
						},
					},
				},
			},
		})

	case v4.LanguageModelStreamPartTypeToolInputDelta:
		id := structure.Deref(evt.ID)
		idx, ok := e.toolIdxByID[id]
		if !ok {
			return nil
		}
		return e.emit(out, "tool-call-delta", map[string]any{
			"index": idx,
			"delta": map[string]any{
				"message": map[string]any{
					"tool_calls": map[string]any{
						"function": map[string]any{"arguments": structure.Deref(evt.Delta)},
					},
				},
			},
		})

	case v4.LanguageModelStreamPartTypeToolInputEnd:
		return nil

	case v4.LanguageModelStreamPartTypeToolCall:
		id := structure.Deref(evt.ToolCallID)
		if evt.Interrupted {
			if idx, streamed := e.toolIdxByID[id]; streamed {
				delete(e.openTools, idx)
			}
			return nil
		}
		if structure.ProviderExecuted(evt) || structure.StreamGatewayCall(evt.Ext) != nil {
			return nil
		}
		e.completedTools++
		if idx, streamed := e.toolIdxByID[id]; streamed {
			if e.openTools[idx] {
				delete(e.openTools, idx)
				return e.emit(out, "tool-call-end", map[string]any{"index": idx})
			}
			return nil
		}
		if err := e.ensureStarted(out); err != nil {
			return err
		}
		if err := e.closeActiveContent(out); err != nil {
			return err
		}
		if id == "" {
			id = "call_" + structure.GenerateID()
		}
		idx := e.nextTool
		e.nextTool++
		e.toolIdxByID[id] = idx
		args := structure.Deref(evt.Input)
		if args == "" || args == "null" {
			args = "{}"
		}
		if err := e.emit(out, "tool-call-start", map[string]any{
			"index": idx,
			"delta": map[string]any{
				"message": map[string]any{
					"tool_calls": map[string]any{
						"id":   id,
						"type": "function",
						"function": map[string]any{
							"name":      structure.Deref(evt.ToolName),
							"arguments": "",
						},
					},
				},
			},
		}); err != nil {
			return err
		}
		if err := e.emit(out, "tool-call-delta", map[string]any{
			"index": idx,
			"delta": map[string]any{
				"message": map[string]any{
					"tool_calls": map[string]any{
						"function": map[string]any{"arguments": args},
					},
				},
			},
		}); err != nil {
			return err
		}
		return e.emit(out, "tool-call-end", map[string]any{"index": idx})

	case v4.LanguageModelStreamPartTypeSource:
		if err := e.ensureStarted(out); err != nil {
			return err
		}
		cit := ext.Citation{URL: evt.URL, Title: evt.Title}
		if evt.Ext != nil && len(evt.Ext.Citation) > 0 {
			cit = evt.Ext.Citation[0]
		}
		cIdx := e.nextCitation
		e.nextCitation++
		if err := e.emit(out, "citation-start", map[string]any{
			"index": cIdx,
			"delta": map[string]any{"message": map[string]any{"citations": encodeCohereCitation(cit)}},
		}); err != nil {
			return err
		}
		return e.emit(out, "citation-end", map[string]any{"index": cIdx})

	case v4.LanguageModelStreamPartTypeError:
		if err := e.closeActiveContent(out); err != nil {
			return err
		}
		se := structure.ReadStreamError(evt.Error)
		msg := se.Message
		if msg == "" {
			msg = "stream error"
		}
		return e.emit(out, "error", map[string]any{"message": msg})

	case v4.LanguageModelStreamPartTypeFinish:
		if evt.Interrupted {
			if err := e.closeActiveContent(out); err != nil {
				return err
			}
			return e.emit(out, "error", map[string]any{"message": "upstream stream ended before completion"})
		}
		if err := e.ensureStarted(out); err != nil {
			return err
		}
		if err := e.closeActiveContent(out); err != nil {
			return err
		}
		openToolIdxs := make([]int, 0, len(e.openTools))
		for idx := range e.openTools {
			openToolIdxs = append(openToolIdxs, idx)
		}
		slices.Sort(openToolIdxs)
		isTruncated := evt.FinishReason != nil && (evt.FinishReason.Unified == v4.LanguageModelFinishReasonUnifiedLength || evt.FinishReason.Unified == v4.LanguageModelFinishReasonUnifiedContentFilter)
		for _, idx := range openToolIdxs {
			delete(e.openTools, idx)
			if isTruncated {
				continue
			}
			e.completedTools++
			if err := e.emit(out, "tool-call-end", map[string]any{"index": idx}); err != nil {
				return err
			}
		}
		fr := "COMPLETE"
		if evt.FinishReason != nil {
			fr = wireFinishReason(evt.FinishReason.Unified)
		}
		if e.completedTools > 0 && fr == "COMPLETE" {
			fr = "TOOL_CALL"
		} else if e.completedTools == 0 && fr == "TOOL_CALL" {
			fr = "COMPLETE"
		}
		delta := map[string]any{
			"finish_reason": fr,
			"usage":         buildWireUsage(evt.LanguageModelStreamPart.Usage),
		}
		if err := e.emit(out, "message-end", map[string]any{"delta": delta}); err != nil {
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
func ReadStreamOutput(event string, data []byte) []structure.OutputFragment {
	if !gjson.ValidBytes(data) {
		return nil
	}
	v := gjson.Parse(jsonview.Of(data))
	evType := v.Get("type").String()
	if evType == "" {
		evType = event
	}
	key := "blk/" + v.Get("index").Raw
	switch evType {
	case "content-start", "content-delta":
		c := v.Get("delta.message.content")
		if txt := c.Get("text").String(); txt != "" {
			return []structure.OutputFragment{{Key: key, Kind: structure.OutputText, Text: txt}}
		}
		if th := c.Get("thinking").String(); th != "" {
			return []structure.OutputFragment{{Key: key, Kind: structure.OutputReasoning, Text: th}}
		}
	case "tool-plan-delta":
		if tp := v.Get("delta.message.tool_plan").String(); tp != "" {
			return []structure.OutputFragment{{Key: "tool_plan", Kind: structure.OutputReasoning, Text: tp}}
		}
	case "tool-call-start":
		tc := v.Get("delta.message.tool_calls")
		if tc.IsArray() {
			tc = tc.Get("0")
		}
		if name := tc.Get("function.name").String(); name != "" {
			return []structure.OutputFragment{{Key: "tool/" + v.Get("index").Raw, Kind: structure.OutputToolCall, Name: name}}
		}
	case "tool-call-delta":
		tc := v.Get("delta.message.tool_calls")
		if tc.IsArray() {
			tc = tc.Get("0")
		}
		if args := tc.Get("function.arguments").String(); args != "" {
			return []structure.OutputFragment{{Key: "tool/" + v.Get("index").Raw, Kind: structure.OutputToolCall, Text: args}}
		}
	}
	return nil
}

// Register handles register.
func Register(r *structure.Registry) {
	r.OutputReader("cohere_chat", ReadStreamOutput)
	r.RequestFinalizer("cohere_chat", FinalizeRequest)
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
	r.Func(pkgPath+"DecodeProviderMetadata", DecodeProviderMetadata)
	r.Func(pkgPath+"EncodeProviderMetadata", EncodeProviderMetadata)
	r.Decoder(pkgPath+"DecodeStreamEvent", newStreamDecoder)
	r.Encoder(pkgPath+"EncodeStreamEvent", newStreamEncoder)
}
