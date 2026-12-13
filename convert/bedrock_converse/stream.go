// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bedrockconverse

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func streamEvent(t v4.LanguageModelStreamPartType) *composite.StreamEvent {
	return &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: t}}
}

type decOpenBlock struct {
	kind       string // "text" | "reasoning" | "tool" | "image" | "pending"
	id         string
	toolName   string
	serverTool bool
	args       strings.Builder
	signature  string
	sigSeen    bool
	imageFmt   string
}

var knownConverseEventWrappers = []string{
	"messageStart",
	"contentBlockStart",
	"contentBlockDelta",
	"contentBlockStop",
	"messageStop",
	"metadata",
}

var knownConverseExceptions = []string{
	"internalServerException",
	"modelStreamErrorException",
	"validationException",
	"throttlingException",
	"serviceUnavailableException",
	"modelTimeoutException",
}

// unwrapConverseFrame 归一化 ConverseStream 帧:
//   - 二进制 eventstream 交付 :event-type 头与不带外层成员名的 JSON 载荷(SM:amazon-eventstream.rst);
//   - 若测试或上游把成员名包在 JSON 外层(如 {"contentBlockDelta":{...}}),同样拆出事件名与内层对象。
func unwrapConverseFrame(f structure.Frame) (eventType string, excType string, v gjson.Result, ok bool) {
	if !gjson.ValidBytes(f.Data) {
		return "", "", gjson.Result{}, false
	}
	root := gjson.ParseBytes(f.Data)
	if !root.IsObject() {
		return "", "", gjson.Result{}, false
	}
	ev := strings.TrimSpace(f.Event)
	if after, isExc := strings.CutPrefix(ev, "exception:"); isExc {
		return "exception", after, root, true
	}
	if ev == "exception" {
		et := root.Get("__type").String()
		if et == "" {
			et = "internalServerException"
		}
		return "exception", et, root, true
	}
	if ev != "" {
		for _, exc := range knownConverseExceptions {
			if strings.EqualFold(ev, exc) {
				return "exception", exc, root, true
			}
		}
		// 若外层仍包了同名键则拆开
		if inner := root.Get(ev); inner.IsObject() && root.Get("contentBlockIndex").Type == gjson.Null && root.Get("role").Type == gjson.Null && root.Get("stopReason").Type == gjson.Null && root.Get("usage").Type == gjson.Null {
			return ev, "", inner, true
		}
		return ev, "", root, true
	}
	for _, name := range knownConverseEventWrappers {
		if inner := root.Get(name); inner.IsObject() {
			return name, "", inner, true
		}
	}
	for _, exc := range knownConverseExceptions {
		if inner := root.Get(exc); inner.IsObject() {
			return "exception", exc, inner, true
		}
	}
	return "", "", root, true
}

type eventDecoder struct {
	call          structure.Call
	open          map[int64]*decOpenBlock
	seenSources   map[string]bool
	seq           int
	hasToolUse    bool
	images        int64
	stopped       bool
	metadataSeen  bool
	stopReason    string
	amrf          gjson.Result
	usage         gjson.Result
	latencyMs     *int64
	serviceTier   string
	perfConfig    gjson.Result
	trace         gjson.Result
	finishEmitted bool
	errored       bool
	interrupted   bool
	restoredTools map[string]string
}

func newEventDecoder(call structure.Call) structure.StreamDecoder {
	return &eventDecoder{
		call:          call,
		open:          map[int64]*decOpenBlock{},
		seenSources:   map[string]bool{},
		restoredTools: restoredToolNamesFromCall(call),
	}
}

func (d *eventDecoder) nextID(prefix string, idx int64) string {
	d.seq++
	return fmt.Sprintf("%s_%d_%d", prefix, idx, d.seq)
}

func (d *eventDecoder) DecodeFrame(f structure.Frame, out *structure.StreamDecodeOutput) error {
	evType, excType, v, ok := unwrapConverseFrame(f)
	if !ok {
		return nil
	}

	switch evType {
	case "exception":
		d.errored = true
		d.closeAllBlocks(true, out)
		msg := v.Get("message").String()
		if orig := v.Get("originalMessage").String(); orig != "" && msg == "" {
			msg = orig
		}
		if msg == "" {
			msg = excType
		}
		status := exceptionHTTPStatus(excType, v)
		errObj, _ := json.Marshal(map[string]any{
			"type":    CanonicalStreamErrorCode(excType),
			"code":    status,
			"message": msg,
		})
		ev := streamEvent(v4.LanguageModelStreamPartTypeError)
		ev.Error = errObj
		out.Events = append(out.Events, ev)
		return d.recordFinish(out)

	case "messageStart":
		meta := streamEvent(v4.LanguageModelStreamPartTypeResponseMetadata)
		if d.call.ResponseID != "" {
			meta.ID = structure.Ptr(d.call.ResponseID)
		}
		if d.call.Model != "" {
			meta.ModelID = structure.Ptr(d.call.Model)
		}
		out.Events = append(out.Events, meta)

	case "contentBlockStart":
		idx := v.Get("contentBlockIndex").Int()
		d.closeBlock(idx, false, out)
		start := v.Get("start")
		switch {
		case start.Get("toolUse").IsObject():
			tu := start.Get("toolUse")
			id := tu.Get("toolUseId").String()
			if id == "" {
				id = d.nextID("tooluse", idx)
			}
			name := tu.Get("name").String()
			if restored := d.restoredTools[name]; restored != "" {
				name = restored
			}
			isServer := tu.Get("type").String() == "server_tool_use"
			d.open[idx] = &decOpenBlock{
				kind:       "tool",
				id:         id,
				toolName:   name,
				serverTool: isServer,
			}
			if !isServer {
				d.hasToolUse = true
				ev := streamEvent(v4.LanguageModelStreamPartTypeToolInputStart)
				ev.ID = structure.Ptr(id)
				ev.ToolName = structure.Ptr(name)
				out.Events = append(out.Events, ev)
			}
		case start.Get("image").IsObject():
			d.open[idx] = &decOpenBlock{
				kind:     "image",
				id:       d.nextID("img", idx),
				imageFmt: start.Get("image.format").String(),
			}
		default:
			// row 39: 无 toolUse 的 contentBlockStart 类型由首个 delta 决定(可能是 reasoning)。
			d.open[idx] = &decOpenBlock{kind: "pending"}
		}

	case "contentBlockDelta":
		idx := v.Get("contentBlockIndex").Int()
		delta := v.Get("delta")
		switch {
		case delta.Get("text").Exists():
			blk := d.open[idx]
			if blk != nil && blk.kind != "text" && blk.kind != "pending" {
				d.closeBlock(idx, false, out)
				blk = nil
			}
			if blk == nil || blk.kind == "pending" {
				id := d.nextID("txt", idx)
				d.open[idx] = &decOpenBlock{kind: "text", id: id}
				blk = d.open[idx]
				ev := streamEvent(v4.LanguageModelStreamPartTypeTextStart)
				ev.ID = structure.Ptr(id)
				out.Events = append(out.Events, ev)
			}
			if txt := delta.Get("text").String(); txt != "" {
				ev := streamEvent(v4.LanguageModelStreamPartTypeTextDelta)
				ev.ID = structure.Ptr(blk.id)
				ev.Delta = structure.Ptr(txt)
				out.Events = append(out.Events, ev)
			}

		case delta.Get("reasoningContent").IsObject():
			rc := delta.Get("reasoningContent")
			if red := rc.Get("redactedContent"); red.Exists() && red.String() != "" {
				d.closeBlock(idx, false, out)
				id := d.nextID("rsn", idx)
				md := map[string]json.RawMessage{}
				mergeProviderOption(md, structure.BedrockThinkingNamespace(d.call.Model), "redactedData", red.String())
				startEv := streamEvent(v4.LanguageModelStreamPartTypeReasoningStart)
				startEv.ID = structure.Ptr(id)
				startEv.ProviderMetadata = md
				endEv := streamEvent(v4.LanguageModelStreamPartTypeReasoningEnd)
				endEv.ID = structure.Ptr(id)
				endEv.ProviderMetadata = md
				out.Events = append(out.Events, startEv, endEv)
				return nil
			}
			blk := d.open[idx]
			// row 40 / S6: signature 之后同一 contentBlockIndex 再来 reasoning text 表示新一段思考块。
			if blk != nil && (blk.kind != "reasoning" && blk.kind != "pending" || (blk.kind == "reasoning" && blk.sigSeen && rc.Get("text").Exists())) {
				d.closeBlock(idx, false, out)
				blk = nil
			}
			if blk == nil || blk.kind == "pending" {
				id := d.nextID("rsn", idx)
				d.open[idx] = &decOpenBlock{kind: "reasoning", id: id}
				blk = d.open[idx]
				ev := streamEvent(v4.LanguageModelStreamPartTypeReasoningStart)
				ev.ID = structure.Ptr(id)
				out.Events = append(out.Events, ev)
			}
			if txt := rc.Get("text").String(); txt != "" {
				ev := streamEvent(v4.LanguageModelStreamPartTypeReasoningDelta)
				ev.ID = structure.Ptr(blk.id)
				ev.Delta = structure.Ptr(txt)
				out.Events = append(out.Events, ev)
			}
			if sig := rc.Get("signature").String(); sig != "" {
				blk.signature = sig
				blk.sigSeen = true
			}

		case delta.Get("toolUse").IsObject():
			blk := d.open[idx]
			if blk == nil || blk.kind != "tool" {
				d.closeBlock(idx, false, out)
				id := d.nextID("tooluse", idx)
				blk = &decOpenBlock{kind: "tool", id: id, toolName: "tool"}
				d.open[idx] = blk
				d.hasToolUse = true
				ev := streamEvent(v4.LanguageModelStreamPartTypeToolInputStart)
				ev.ID = structure.Ptr(id)
				ev.ToolName = structure.Ptr(blk.toolName)
				out.Events = append(out.Events, ev)
			}
			frag := delta.Get("toolUse.input").String()
			blk.args.WriteString(frag)
			if !blk.serverTool && frag != "" {
				ev := streamEvent(v4.LanguageModelStreamPartTypeToolInputDelta)
				ev.ID = structure.Ptr(blk.id)
				ev.Delta = structure.Ptr(frag)
				out.Events = append(out.Events, ev)
			}

		case delta.Get("citation").IsObject():
			if src, ok := citationToSourceContent(delta.Get("citation"), d.seenSources); ok {
				ev := streamEvent(v4.LanguageModelStreamPartTypeSource)
				ev.SourceType = (*v4.LanguageModelStreamPartSourceType)(src.SourceType)
				ev.ID = src.ID
				ev.URL = src.URL
				ev.Title = src.Title
				ev.MediaType = src.MediaType
				out.Events = append(out.Events, ev)
			}

		case delta.Get("image").IsObject():
			img := delta.Get("image")
			imgFmt := "png"
			if blk := d.open[idx]; blk != nil && blk.imageFmt != "" {
				imgFmt = blk.imageFmt
			}
			mt := mediaTypeFromImageFormat(imgFmt)
			if b64 := img.Get("source.bytes").String(); b64 != "" {
				d.images++
				ev := streamEvent(v4.LanguageModelStreamPartTypeFile)
				ev.MediaType = structure.Ptr(mt)
				ev.Data = &v4.LanguageModelStreamPartData{
					Type: v4.LanguageModelStreamPartDataTypeData,
					Data: b64,
				}
				out.Events = append(out.Events, ev)
			} else if uri := img.Get("source.s3Location.uri").String(); uri != "" {
				d.images++
				ev := streamEvent(v4.LanguageModelStreamPartTypeFile)
				ev.MediaType = structure.Ptr(mt)
				ev.Data = &v4.LanguageModelStreamPartData{
					Type: v4.LanguageModelStreamPartDataTypeURL,
					URL:  structure.Ptr(uri),
				}
				out.Events = append(out.Events, ev)
			}
		}

	case "contentBlockStop":
		idx := v.Get("contentBlockIndex").Int()
		d.closeBlock(idx, false, out)

	case "messageStop":
		// S8 & S9: 先关闭未显式 contentBlockStop 的块,暂存 stopReason,等随后到达的 metadata 合并 usage 后再发 finish;
		// 若 metadata 已先于 messageStop 到达,则在此合并并发出 finish。
		d.closeAllBlocks(false, out)
		d.stopped = true
		d.stopReason = v.Get("stopReason").String()
		if amrf := v.Get("additionalModelResponseFields"); amrf.Exists() && amrf.Type != gjson.Null {
			d.amrf = amrf
		}
		if err := d.recordFinish(out); err != nil {
			return err
		}
		if d.metadataSeen {
			d.emitFinish(out)
		}
		return nil

	case "metadata":
		d.metadataSeen = true
		if u := v.Get("usage"); u.IsObject() {
			d.usage = u
		}
		if lat := v.Get("metrics.latencyMs"); lat.Exists() && lat.Type != gjson.Null {
			n := lat.Int()
			d.latencyMs = &n
		}
		if st := v.Get("serviceTier.type").String(); st != "" {
			d.serviceTier = st
		}
		if pc := v.Get("performanceConfig"); pc.IsObject() {
			d.perfConfig = pc
		}
		if tr := v.Get("trace"); tr.IsObject() {
			d.trace = tr
		}
		if err := d.recordFinish(out); err != nil {
			return err
		}
		if d.stopped {
			d.closeAllBlocks(false, out)
			d.emitFinish(out)
		}
	}
	return nil
}

func (d *eventDecoder) emitFinish(out *structure.StreamDecodeOutput) {
	if d.errored || d.finishEmitted {
		return
	}
	d.finishEmitted = true
	fin := streamEvent(v4.LanguageModelStreamPartTypeFinish)
	fin.FinishReason = &v4.LanguageModelFinishReason{
		Unified: MapFinishReason(d.stopReason, d.hasToolUse),
	}
	if d.stopReason != "" {
		fin.FinishReason.Raw = structure.Ptr(d.stopReason)
	}
	fin.LanguageModelStreamPart.Usage = &v4.LanguageModelUsage{}
	out.Events = append(out.Events, fin)
}

func (d *eventDecoder) closeAllBlocks(interrupted bool, out *structure.StreamDecodeOutput) {
	indices := make([]int64, 0, len(d.open))
	for idx := range d.open {
		indices = append(indices, idx)
	}
	slices.Sort(indices)
	for _, idx := range indices {
		d.closeBlock(idx, interrupted, out)
	}
}

func (d *eventDecoder) closeBlock(idx int64, interrupted bool, out *structure.StreamDecodeOutput) {
	blk, exists := d.open[idx]
	if !exists || blk == nil {
		return
	}
	delete(d.open, idx)

	switch blk.kind {
	case "text":
		ev := streamEvent(v4.LanguageModelStreamPartTypeTextEnd)
		ev.ID = structure.Ptr(blk.id)
		out.Events = append(out.Events, ev)

	case "reasoning":
		ev := streamEvent(v4.LanguageModelStreamPartTypeReasoningEnd)
		ev.ID = structure.Ptr(blk.id)
		if blk.signature != "" {
			md := map[string]json.RawMessage{}
			mergeProviderOption(md, structure.BedrockThinkingNamespace(d.call.Model), "signature", blk.signature)
			ev.ProviderMetadata = md
		}
		out.Events = append(out.Events, ev)

	case "tool":
		if blk.serverTool {
			return
		}
		endEv := streamEvent(v4.LanguageModelStreamPartTypeToolInputEnd)
		endEv.ID = structure.Ptr(blk.id)
		out.Events = append(out.Events, endEv)
		if interrupted {
			tc := streamEvent(v4.LanguageModelStreamPartTypeToolCall)
			tc.ToolCallID = structure.Ptr(blk.id)
			tc.ToolName = structure.Ptr(blk.toolName)
			tc.Input = structure.Ptr("{}")
			tc.Interrupted = true
			out.Events = append(out.Events, tc)
			return
		}

		rawArgs := strings.TrimSpace(blk.args.String())
		if rawArgs == "" {
			rawArgs = "{}"
		} else if !gjson.Valid(rawArgs) || !gjson.Parse(rawArgs).IsObject() {
			wrapped, _ := json.Marshal(map[string]any{"input": rawArgs})
			rawArgs = string(wrapped)
		}
		tc := streamEvent(v4.LanguageModelStreamPartTypeToolCall)
		tc.ToolCallID = structure.Ptr(blk.id)
		tc.ToolName = structure.Ptr(blk.toolName)
		tc.Input = structure.Ptr(rawArgs)
		out.Events = append(out.Events, tc)
	}
}

func (d *eventDecoder) recordFinish(out *structure.StreamDecodeOutput) error {
	if d.errored {
		rawFR, err := structure.MarshalRaw(v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedError})
		if err != nil {
			return err
		}
		out.SetFinish("finishReason", rawFR)
	} else if d.stopped || d.stopReason != "" {
		fr := v4.LanguageModelFinishReason{
			Unified: MapFinishReason(d.stopReason, d.hasToolUse),
		}
		if d.stopReason != "" {
			fr.Raw = structure.Ptr(d.stopReason)
		}
		rawFR, err := structure.MarshalRaw(fr)
		if err != nil {
			return err
		}
		out.SetFinish("finishReason", rawFR)
	}
	var ux ext.UsageExtension
	if d.usage.IsObject() {
		var u v4.LanguageModelUsage
		u, ux = UsageOf(d.usage)
		rawU, err := structure.MarshalRaw(u)
		if err != nil {
			return err
		}
		out.SetFinish("usage", rawU)
	}
	if d.images > 0 {
		ux.ImageOutputCount = structure.Ptr(d.images)
	}
	rawUX, err := structure.MarshalRaw(ux)
	if err != nil {
		return err
	}
	if string(rawUX) != "{}" {
		out.SetFinish("ext.UsageExtension", rawUX)
	}
	md := map[string]any{}
	if d.latencyMs != nil {
		md["latencyMs"] = *d.latencyMs
	}
	if d.serviceTier != "" {
		md["serviceTier"] = d.serviceTier
	}
	if d.perfConfig.IsObject() {
		md["performanceConfig"] = json.RawMessage(d.perfConfig.Raw)
	}
	if d.trace.IsObject() {
		md["trace"] = json.RawMessage(d.trace.Raw)
	}
	if d.amrf.Exists() && d.amrf.Type != gjson.Null {
		md["additionalModelResponseFields"] = json.RawMessage(d.amrf.Raw)
	}
	if len(md) > 0 {
		rawMD, err := structure.MarshalRaw(md)
		if err != nil {
			return err
		}
		out.SetFinish("providerMetadata."+namespace, rawMD)
	}
	return nil
}

func (d *eventDecoder) Close(out *structure.StreamDecodeOutput) error {
	if d.errored || d.finishEmitted {
		return nil
	}
	d.interrupted = !d.stopped
	d.closeAllBlocks(d.interrupted, out)
	if err := d.recordFinish(out); err != nil {
		return err
	}
	d.finishEmitted = true
	fin := streamEvent(v4.LanguageModelStreamPartTypeFinish)
	fin.FinishReason = &v4.LanguageModelFinishReason{
		Unified: MapFinishReason(d.stopReason, d.hasToolUse),
	}
	if d.stopReason != "" {
		fin.FinishReason.Raw = structure.Ptr(d.stopReason)
	}
	fin.LanguageModelStreamPart.Usage = &v4.LanguageModelUsage{}
	fin.Interrupted = d.interrupted
	out.Events = append(out.Events, fin)
	return nil
}

func exceptionHTTPStatus(excType string, v gjson.Result) int {
	if orig := v.Get("originalStatusCode"); orig.Exists() && orig.Int() >= 400 && orig.Int() <= 599 {
		return int(orig.Int())
	}
	switch strings.ToLower(excType) {
	case "validationexception":
		return http.StatusBadRequest
	case "throttlingexception":
		return http.StatusTooManyRequests
	case "serviceunavailableexception", "modelnotreadyexception":
		return http.StatusServiceUnavailable
	case "modelstreamerrorexception":
		return http.StatusFailedDependency
	case "modeltimeoutexception":
		return http.StatusRequestTimeout
	case "accessdeniedexception":
		return http.StatusForbidden
	default:
		return http.StatusInternalServerError
	}
}

type encToolBlock struct {
	index    int
	id       string
	name     string
	started  bool
	hasDelta bool
}

type eventEncoder struct {
	call        structure.Call
	started     bool
	nextIdx     int
	openKind    string // "" | "text" | "reasoning"
	openIdx     int
	textPending bool
	signature   string
	tools       map[string]*encToolBlock
	hasToolUse  bool
}

func newEventEncoder(call structure.Call) structure.StreamEncoder {
	return &eventEncoder{
		call:    call,
		openIdx: -1,
		tools:   map[string]*encToolBlock{},
	}
}

func (e *eventEncoder) emit(out *structure.StreamEncodeOutput, eventName string, payload map[string]any) error {
	b, err := structure.MarshalRaw(payload)
	if err != nil {
		return err
	}
	out.Frames = append(out.Frames, structure.Frame{Event: eventName, Data: b})
	return nil
}

func (e *eventEncoder) ensureMessageStart(out *structure.StreamEncodeOutput) error {
	if e.started {
		return nil
	}
	e.started = true
	return e.emit(out, "messageStart", map[string]any{"role": "assistant"})
}

func (e *eventEncoder) closeOpenContent(out *structure.StreamEncodeOutput) error {
	if e.openKind == "" {
		return nil
	}
	if e.openKind == "reasoning" && e.signature != "" {
		if err := e.emit(out, "contentBlockDelta", map[string]any{
			"contentBlockIndex": e.openIdx,
			"delta":             map[string]any{"reasoningContent": map[string]any{"signature": e.signature}},
		}); err != nil {
			return err
		}
	}
	idx := e.openIdx
	e.openKind = ""
	e.openIdx = -1
	e.signature = ""
	return e.emit(out, "contentBlockStop", map[string]any{"contentBlockIndex": idx})
}

func (e *eventEncoder) EncodeEvent(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	switch evt.Type {
	case v4.LanguageModelStreamPartTypeResponseMetadata:
		return e.ensureMessageStart(out)

	case v4.LanguageModelStreamPartTypeTextStart:
		// S3: 文本块没有 contentBlockStart,记录待开文本块以便紧随其后的 Source 或首个非空 text-delta 共用同一个下标。
		e.textPending = true
		return nil

	case v4.LanguageModelStreamPartTypeTextDelta:
		txt := structure.Deref(evt.Delta)
		if txt == "" {
			return nil
		}
		if err := e.ensureMessageStart(out); err != nil {
			return err
		}
		if e.openKind != "text" {
			if err := e.closeOpenContent(out); err != nil {
				return err
			}
			e.openKind = "text"
			e.openIdx = e.nextIdx
			e.nextIdx++
		}
		e.textPending = false
		return e.emit(out, "contentBlockDelta", map[string]any{
			"contentBlockIndex": e.openIdx,
			"delta":             map[string]any{"text": txt},
		})

	case v4.LanguageModelStreamPartTypeTextEnd:
		e.textPending = false
		if e.openKind == "text" {
			return e.closeOpenContent(out)
		}

	case v4.LanguageModelStreamPartTypeReasoningStart:
		redacted := structure.BedrockThinkingOption(evt.ProviderMetadata, "redactedData", e.call.Model)
		if sig := structure.BedrockThinkingOption(evt.ProviderMetadata, "signature", e.call.Model); sig.Exists() && sig.String() != "" {
			e.signature = sig.String()
		}
		if redacted.Exists() && redacted.String() != "" {
			if err := e.ensureMessageStart(out); err != nil {
				return err
			}
			if err := e.closeOpenContent(out); err != nil {
				return err
			}
			idx := e.nextIdx
			e.nextIdx++
			if err := e.emit(out, "contentBlockDelta", map[string]any{
				"contentBlockIndex": idx,
				"delta":             map[string]any{"reasoningContent": map[string]any{"redactedContent": redacted.String()}},
			}); err != nil {
				return err
			}
			return e.emit(out, "contentBlockStop", map[string]any{"contentBlockIndex": idx})
		}

	case v4.LanguageModelStreamPartTypeReasoningDelta:
		if sig := structure.BedrockThinkingOption(evt.ProviderMetadata, "signature", e.call.Model); sig.Exists() && sig.String() != "" {
			e.signature = sig.String()
		}
		txt := structure.Deref(evt.Delta)
		if txt == "" {
			return nil
		}
		if err := e.ensureMessageStart(out); err != nil {
			return err
		}
		if e.openKind != "reasoning" {
			if err := e.closeOpenContent(out); err != nil {
				return err
			}
			e.openKind = "reasoning"
			e.openIdx = e.nextIdx
			e.nextIdx++
		}
		return e.emit(out, "contentBlockDelta", map[string]any{
			"contentBlockIndex": e.openIdx,
			"delta":             map[string]any{"reasoningContent": map[string]any{"text": txt}},
		})

	case v4.LanguageModelStreamPartTypeReasoningEnd:
		if sig := structure.BedrockThinkingOption(evt.ProviderMetadata, "signature", e.call.Model); sig.Exists() && sig.String() != "" {
			e.signature = sig.String()
		}
		if e.openKind == "reasoning" {
			return e.closeOpenContent(out)
		}
		if e.signature != "" {
			if err := e.ensureMessageStart(out); err != nil {
				return err
			}
			if err := e.closeOpenContent(out); err != nil {
				return err
			}
			idx := e.nextIdx
			e.nextIdx++
			sig := e.signature
			e.signature = ""
			if err := e.emit(out, "contentBlockDelta", map[string]any{
				"contentBlockIndex": idx,
				"delta":             map[string]any{"reasoningContent": map[string]any{"signature": sig}},
			}); err != nil {
				return err
			}
			return e.emit(out, "contentBlockStop", map[string]any{"contentBlockIndex": idx})
		}

	case v4.LanguageModelStreamPartTypeToolInputStart:
		if structure.ProviderExecuted(evt) {
			return nil
		}
		if err := e.ensureMessageStart(out); err != nil {
			return err
		}
		if err := e.closeOpenContent(out); err != nil {
			return err
		}
		rawID := structure.Deref(evt.ID)
		id := sanitizeToolID(rawID)
		name := sanitizeToolName(structure.Deref(evt.ToolName))
		idx := e.nextIdx
		e.nextIdx++
		e.tools[rawID] = &encToolBlock{index: idx, id: id, name: name, started: true}
		return e.emit(out, "contentBlockStart", map[string]any{
			"contentBlockIndex": idx,
			"start": map[string]any{
				"toolUse": map[string]any{
					"toolUseId": id,
					"name":      name,
				},
			},
		})

	case v4.LanguageModelStreamPartTypeToolInputDelta:
		tb := e.tools[structure.Deref(evt.ID)]
		frag := structure.Deref(evt.Delta)
		if tb == nil || frag == "" {
			return nil
		}
		tb.hasDelta = true
		return e.emit(out, "contentBlockDelta", map[string]any{
			"contentBlockIndex": tb.index,
			"delta": map[string]any{
				"toolUse": map[string]any{"input": frag},
			},
		})

	case v4.LanguageModelStreamPartTypeToolInputEnd:
		return nil

	case v4.LanguageModelStreamPartTypeToolCall:
		rawID := structure.Deref(evt.ToolCallID)
		if evt.Interrupted {
			delete(e.tools, rawID)
			return nil
		}
		if structure.ProviderExecuted(evt) {
			return nil
		}
		e.hasToolUse = true
		tb := e.tools[rawID]
		delete(e.tools, rawID)
		if tb == nil {
			if err := e.ensureMessageStart(out); err != nil {
				return err
			}
			if err := e.closeOpenContent(out); err != nil {
				return err
			}
			id := sanitizeToolID(rawID)
			name := sanitizeToolName(structure.Deref(evt.ToolName))
			idx := e.nextIdx
			e.nextIdx++
			tb = &encToolBlock{index: idx, id: id, name: name, started: true}
			if err := e.emit(out, "contentBlockStart", map[string]any{
				"contentBlockIndex": idx,
				"start": map[string]any{
					"toolUse": map[string]any{
						"toolUseId": id,
						"name":      name,
					},
				},
			}); err != nil {
				return err
			}
		}
		if !tb.hasDelta {
			inp := strings.TrimSpace(structure.Deref(evt.Input))
			if inp == "" {
				inp = "{}"
			}
			if err := e.emit(out, "contentBlockDelta", map[string]any{
				"contentBlockIndex": tb.index,
				"delta": map[string]any{
					"toolUse": map[string]any{"input": inp},
				},
			}); err != nil {
				return err
			}
		}
		return e.emit(out, "contentBlockStop", map[string]any{"contentBlockIndex": tb.index})

	case v4.LanguageModelStreamPartTypeFile:
		g, ok := structure.GeneratedStreamImageOf(structure.Deref(evt.MediaType), evt.Data)
		if !ok {
			return nil
		}
		if g.Base64 != "" && imageFormat(g.MediaType) != "" {
			if err := e.ensureMessageStart(out); err != nil {
				return err
			}
			if err := e.closeOpenContent(out); err != nil {
				return err
			}
			idx := e.nextIdx
			e.nextIdx++
			if err := e.emit(out, "contentBlockStart", map[string]any{
				"contentBlockIndex": idx,
				"start":             map[string]any{"image": map[string]any{"format": imageFormat(g.MediaType)}},
			}); err != nil {
				return err
			}
			if err := e.emit(out, "contentBlockDelta", map[string]any{
				"contentBlockIndex": idx,
				"delta":             map[string]any{"image": map[string]any{"source": map[string]any{"bytes": g.Base64}}},
			}); err != nil {
				return err
			}
			return e.emit(out, "contentBlockStop", map[string]any{"contentBlockIndex": idx})
		}
		if g.URL != "" {
			txtEv := &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{
				Type:  v4.LanguageModelStreamPartTypeTextDelta,
				Delta: structure.Ptr(g.Markdown()),
			}}
			return e.EncodeEvent(txtEv, out)
		}

	case v4.LanguageModelStreamPartTypeSource:
		url := structure.Deref(evt.URL)
		title := structure.Deref(evt.Title)
		if url == "" && title == "" {
			return nil
		}
		if err := e.ensureMessageStart(out); err != nil {
			return err
		}
		idx := e.openIdx
		closeAfter := false
		if e.openKind != "text" {
			if err := e.closeOpenContent(out); err != nil {
				return err
			}
			if e.textPending {
				e.openKind = "text"
				e.openIdx = e.nextIdx
				e.nextIdx++
				e.textPending = false
				idx = e.openIdx
			} else {
				idx = e.nextIdx
				e.nextIdx++
				closeAfter = true
			}
		}
		cit := map[string]any{}
		if title != "" {
			cit["title"] = title
		}
		if url != "" {
			cit["source"] = url
			cit["location"] = map[string]any{"web": map[string]any{"url": url}}
		}
		if err := e.emit(out, "contentBlockDelta", map[string]any{
			"contentBlockIndex": idx,
			"delta":             map[string]any{"citation": cit},
		}); err != nil {
			return err
		}
		if closeAfter {
			return e.emit(out, "contentBlockStop", map[string]any{"contentBlockIndex": idx})
		}

	case v4.LanguageModelStreamPartTypeError:
		// 关闭打开的文本/推理块;未完成的工具块不能发 contentBlockStop(避免客户端将半截 JSON 当作完整参数)。
		if err := e.closeOpenContent(out); err != nil {
			return err
		}
		se := structure.ReadStreamError(evt.Error)
		excType := streamExceptionFromError(se)
		msg := se.Message
		if msg == "" {
			msg = "stream error"
		}
		return e.emit(out, "exception:"+excType, map[string]any{"message": msg})

	case v4.LanguageModelStreamPartTypeFinish:
		if evt.Interrupted {
			if err := e.closeOpenContent(out); err != nil {
				return err
			}
			return e.emit(out, "exception:modelStreamErrorException", map[string]any{"message": "upstream stream ended before completion"})
		}
		if err := e.ensureMessageStart(out); err != nil {
			return err
		}
		if err := e.closeOpenContent(out); err != nil {
			return err
		}
		isTruncated := evt.FinishReason != nil && (evt.FinishReason.Unified == v4.LanguageModelFinishReasonUnifiedLength || evt.FinishReason.Unified == v4.LanguageModelFinishReasonUnifiedContentFilter)
		if !isTruncated && len(e.tools) > 0 {
			e.hasToolUse = true
			openIdxs := make([]int, 0, len(e.tools))
			for _, tb := range e.tools {
				openIdxs = append(openIdxs, tb.index)
			}
			slices.Sort(openIdxs)
			clear(e.tools)
			for _, idx := range openIdxs {
				if err := e.emit(out, "contentBlockStop", map[string]any{"contentBlockIndex": idx}); err != nil {
					return err
				}
			}
		}
		stopPayload := map[string]any{
			"stopReason": WireStopReason(evt.FinishReason, e.hasToolUse),
		}
		md := structure.ProviderOption(evt.ProviderMetadata, "additionalModelResponseFields", namespace, "bedrock")
		if md.Exists() && md.Type != gjson.Null {
			stopPayload["additionalModelResponseFields"] = json.RawMessage(md.Raw)
		}
		if err := e.emit(out, "messageStop", stopPayload); err != nil {
			return err
		}

		var uRaw, uxRaw gjson.Result
		if evt.LanguageModelStreamPart.Usage != nil {
			if b, err := json.Marshal(evt.LanguageModelStreamPart.Usage); err == nil {
				uRaw = gjson.ParseBytes(b)
			}
		}
		if evt.Ext != nil && evt.Ext.UsageExtension != nil {
			if b, err := json.Marshal(evt.Ext.UsageExtension); err == nil {
				uxRaw = gjson.ParseBytes(b)
			}
		}
		latency := int64(0)
		if l := structure.ProviderOption(evt.ProviderMetadata, "latencyMs", namespace, "bedrock"); l.Exists() && l.Type != gjson.Null {
			latency = l.Int()
		}
		metaPayload := map[string]any{
			"usage":   WireUsage(uRaw, uxRaw),
			"metrics": map[string]any{"latencyMs": latency},
		}
		if st := normalizeServiceTier(structure.ProviderOption(evt.ProviderMetadata, "serviceTier", namespace, "bedrock").String()); st != "" {
			metaPayload["serviceTier"] = map[string]any{"type": st}
		}
		if pc := structure.ProviderOption(evt.ProviderMetadata, "performanceConfig", namespace, "bedrock"); pc.IsObject() {
			metaPayload["performanceConfig"] = json.RawMessage(pc.Raw)
		}
		if tr := structure.ProviderOption(evt.ProviderMetadata, "trace", namespace, "bedrock"); tr.IsObject() {
			metaPayload["trace"] = json.RawMessage(tr.Raw)
		}
		if err := e.emit(out, "metadata", metaPayload); err != nil {
			return err
		}
		out.FinishCarrier = len(out.Frames) - 1
	}
	return nil
}

func (e *eventEncoder) Close(*structure.StreamEncodeOutput) error { return nil }

func streamExceptionFromError(se structure.StreamError) string {
	switch se.Status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity, http.StatusRequestEntityTooLarge:
		return "validationException"
	case http.StatusTooManyRequests:
		return "throttlingException"
	case http.StatusServiceUnavailable, 529:
		return "serviceUnavailableException"
	case http.StatusFailedDependency:
		return "modelStreamErrorException"
	default:
		return StreamExceptionType(se.Code, se.Type)
	}
}

// ReadStreamOutput 从上游 ConverseStream 帧只读提取文本、推理与工具调用片段(用于上游未报用量时的输出估算与安全观测)。
func ReadStreamOutput(event string, data []byte) []structure.OutputFragment {
	evType, _, v, ok := unwrapConverseFrame(structure.Frame{Event: event, Data: data})
	if !ok {
		return nil
	}
	switch evType {
	case "contentBlockStart":
		idx := strconv.FormatInt(v.Get("contentBlockIndex").Int(), 10)
		if tu := v.Get("start.toolUse"); tu.IsObject() && tu.Get("type").String() != "server_tool_use" {
			return []structure.OutputFragment{{
				Key:  "b" + idx,
				Kind: structure.OutputToolCall,
				Name: tu.Get("name").String(),
			}}
		}
	case "contentBlockDelta":
		idx := "b" + strconv.FormatInt(v.Get("contentBlockIndex").Int(), 10)
		delta := v.Get("delta")
		switch {
		case delta.Get("text").String() != "":
			return []structure.OutputFragment{{
				Key:  idx,
				Kind: structure.OutputText,
				Text: delta.Get("text").String(),
			}}
		case delta.Get("reasoningContent.text").String() != "":
			return []structure.OutputFragment{{
				Key:  idx,
				Kind: structure.OutputReasoning,
				Text: delta.Get("reasoningContent.text").String(),
			}}
		case delta.Get("toolUse.input").String() != "":
			return []structure.OutputFragment{{
				Key:  idx,
				Kind: structure.OutputToolCall,
				Text: delta.Get("toolUse.input").String(),
			}}
		}
	}
	return nil
}

// Register 登记 bedrock_converse 的全部请求、响应、流式结构函数与输出读取函数。
func Register(r *structure.Registry) {
	r.OutputReader(codecID, ReadStreamOutput)
	r.Func(pkgPath+"ConvertPrompt", ConvertPrompt)
	r.Func(pkgPath+"DecodePrompt", DecodePrompt)
	r.Func(pkgPath+"PrepareTools", PrepareTools)
	r.Func(pkgPath+"DecodeTools", DecodeTools)
	r.Func(pkgPath+"PrepareToolChoice", PrepareToolChoice)
	r.Func(pkgPath+"DecodeToolChoice", DecodeToolChoice)
	r.Func(pkgPath+"ApplyInferenceConfig", ApplyInferenceConfig)
	r.Func(pkgPath+"DecodeInferenceConfig", DecodeInferenceConfig)
	r.Func(pkgPath+"ConvertResponseFormat", ConvertResponseFormat)
	r.Func(pkgPath+"DecodeResponseFormat", DecodeResponseFormat)
	r.Func(pkgPath+"ApplyOptions", ApplyOptions)
	r.Func(pkgPath+"DecodeOptions", DecodeOptions)
	r.Func(pkgPath+"DecodeContent", DecodeContent)
	r.Func(pkgPath+"EncodeContent", EncodeContent)
	r.Func(pkgPath+"DecodeFinishReason", DecodeFinishReason)
	r.Func(pkgPath+"EncodeFinishReason", EncodeFinishReason)
	r.Func(pkgPath+"DecodeResponseUsage", DecodeResponseUsage)
	r.Func(pkgPath+"EncodeResponseUsage", EncodeResponseUsage)
	r.Func(pkgPath+"DecodeResponseMetadata", DecodeResponseMetadata)
	r.Func(pkgPath+"EncodeResponseMetadata", EncodeResponseMetadata)
	r.Func(pkgPath+"DecodeProviderMetadata", DecodeProviderMetadata)
	r.Func(pkgPath+"EncodeProviderMetadata", EncodeProviderMetadata)
	r.Decoder(pkgPath+"DecodeStreamEvent", newEventDecoder)
	r.Encoder(pkgPath+"EncodeStreamEvent", newEventEncoder)
}
