// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googleinteractions

import (
	"encoding/json"
	"github.com/tidwall/gjson"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// stream.go 是 SSE 事件流的结构转换。上游流的事件:interaction.created、interaction.status_update、step.start /
// step.delta / step.stop(按 index 区分并行的步骤)、interaction.completed(最终 usage 与状态)、error,最后是
// event: done 加 data: [DONE]。

func event(t v4.LanguageModelStreamPartType) *composite.StreamEvent {
	return &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: t}}
}

func withID(ev *composite.StreamEvent, id string) *composite.StreamEvent {
	ev.ID = structure.Ptr(id)
	return ev
}

// 打开的步骤的类型(OpenBlockState 的 kind)。
const (
	openText          = "text"
	openReasoning     = "reasoning"
	openImage         = "image"
	openFunctionCall  = "function_call"
	openBuiltinCall   = "builtin_tool_call"
	openBuiltinResult = "builtin_tool_result"
	openCustom        = "custom"
	openPending       = "pending_model_output"
	openUnknown       = "unknown"
)

// openBlock 是一个按 index 打开的步骤。
type openBlock struct {
	kind string
	id   string
	// signature 是推理与函数调用的签名;data / mimeType / uri 是 step.start 里预先给出的图像。
	signature, data, mimeType, uri string
	// toolCallID / toolName / args 是函数调用与内置工具调用;args 累积 arguments_delta。
	toolCallID, toolName string
	args                 []byte
	argsObject           json.RawMessage
	// stepType 与 result 是内置工具的步骤类型与结果;raw 是 step.start 的步骤原文(写进 builtinStep)。
	stepType    string
	result      json.RawMessage
	resultParts []json.RawMessage
	resultStep  map[string]json.RawMessage
	isError     *bool
	raw         json.RawMessage
	// custom 是 processing_* 的 providerMetadata.google。
	custom map[string]any
}

// eventDecoder 对应 buildGoogleInteractionsStreamTransform(build-google-interactions-stream-transform.ts)。来源按地址去重;
// usage、状态、输出的图像张数与 providerMetadata.google 逐事件累积,流结束时写到 finish 片段。
type eventDecoder struct {
	interactionID     string
	usage             gjson.Result
	serviceTier       string
	status            string
	continuationToken string
	hasFunction       bool
	images            int64
	open              map[int64]*openBlock
	sources           map[string]bool
	// ended 表示上游给出了 interaction.completed。interrupted 在 Close 时算出:流结束时既没有 interaction.completed,
	// 状态也还是 in_progress(或没有状态),这条流是被截断的,补发的 finish 与参数没有收全的 tool-call 标 Interrupted。
	ended       bool
	errored     bool
	interrupted bool
}

func newEventDecoder(structure.Call) structure.StreamDecoder {
	return &eventDecoder{open: map[int64]*openBlock{}, sources: map[string]bool{}}
}

func (d *eventDecoder) blockID(index int64) string {
	id := d.interactionID
	if id == "" {
		id = "interaction"
	}
	return id + ":" + strconv.FormatInt(index, 10)
}

// md 是输出片段的 providerMetadata.google。
func (d *eventDecoder) md(signature string, extra map[string]any) (map[string]json.RawMessage, error) {
	return partMetadata(signature, d.interactionID, extra)
}

func (d *eventDecoder) emitSource(out *structure.StreamDecodeOutput, c v4.LanguageModelContent, cits ...ext.Citation) {
	key := sourceKey(c)
	if d.sources[key] {
		return
	}
	d.sources[key] = true
	ev := event(v4.LanguageModelStreamPartTypeSource)
	ev.SourceType = (*v4.LanguageModelStreamPartSourceType)(c.SourceType)
	ev.ID, ev.URL, ev.Title, ev.MediaType, ev.Filename = c.ID, c.URL, c.Title, c.MediaType, c.Filename
	if len(cits) > 0 {
		ev.Ext = &composite.StreamExt{Citation: cits}
	}
	out.Events = append(out.Events, ev)
}

func (d *eventDecoder) emitAnnotations(out *structure.StreamDecodeOutput, annotations gjson.Result) {
	for _, a := range annotations.Array() {
		c, ok := annotationSource(a)
		if !ok {
			continue
		}
		if ec, hasCit := interactionsAnnotationCitation(a); hasCit {
			d.emitSource(out, c, ec)
		} else {
			d.emitSource(out, c)
		}
	}
}

func (d *eventDecoder) emitFile(out *structure.StreamDecodeOutput, mt, data, uri string, options map[string]any) error {
	md, err := d.md("", options)
	if err != nil {
		return err
	}
	ev := event(v4.LanguageModelStreamPartTypeFile)
	ev.MediaType, ev.ProviderMetadata = structure.Ptr(mt), md
	switch {
	case data != "":
		ev.Data = &v4.LanguageModelStreamPartData{Type: v4.LanguageModelStreamPartDataTypeData, Data: data}
	case uri != "":
		ev.Data = &v4.LanguageModelStreamPartData{Type: v4.LanguageModelStreamPartDataTypeURL, URL: structure.Ptr(uri)}
	default:
		return nil
	}
	if isBillableRasterImageMIME(mt) {
		d.images++
	}
	out.Events = append(out.Events, ev)
	return nil
}

func (d *eventDecoder) DecodeFrame(f structure.Frame, out *structure.StreamDecodeOutput) error {
	if len(f.Data) == 0 || !gjson.ValidBytes(f.Data) {
		return nil
	}
	v := gjson.ParseBytes(f.Data)
	eventType := v.Get("event_type").String()
	if eventType == "" {
		eventType = f.Event
	}
	raw := func(ev *composite.StreamEvent) *composite.StreamEvent {
		ev.RawData = append(json.RawMessage(nil), f.Data...)
		return ev
	}
	switch eventType {
	case "interaction.created":
		in := v.Get("interaction")
		d.interactionID = interactionIDOf(in)
		if s := in.Get("status").String(); s != "" {
			d.status = s
		}
		ev := event(v4.LanguageModelStreamPartTypeResponseMetadata)
		if d.interactionID != "" {
			ev.ID = structure.Ptr(d.interactionID)
		}
		if m := in.Get("model").String(); m != "" {
			ev.ModelID = structure.Ptr(m)
			ev.Ext = &composite.StreamExt{ResponseFacts: &ext.ResponseFacts{FinalModel: structure.Ptr(m)}}
		}
		if t, err := time.Parse(time.RFC3339Nano, in.Get("created").String()); err == nil {
			ts := t.UTC()
			ev.Timestamp = &ts
		}
		out.Events = append(out.Events, raw(ev))
	case "step.start":
		return d.stepStart(v, out, raw)
	case "step.delta":
		return d.stepDelta(v, out, raw)
	case "step.stop":
		if u := v.Get("usage"); u.IsObject() {
			d.usage = u
		}
		return d.stepStop(v.Get("index").Int(), out)
	case "interaction.status_update", "interaction.in_progress", "interaction.requires_action":
		switch {
		case v.Get("status").String() != "":
			d.status = v.Get("status").String()
		case eventType == "interaction.requires_action":
			d.status = "requires_action"
		default:
			d.status = "in_progress"
		}
		if token := v.Get("continuation_token"); token.Type == gjson.String {
			d.continuationToken = token.Str
			md, err := d.md("", map[string]any{"continuationToken": token.Str, "status": d.status})
			if err != nil {
				return err
			}
			ev := event(v4.LanguageModelStreamPartTypeCustom)
			ev.Kind, ev.ProviderMetadata = structure.Ptr("google.continuation"), md
			out.Events = append(out.Events, ev)
		}
		if u := v.Get("usage"); u.IsObject() {
			d.usage = u
		}
	case "interaction.completed", "interaction.complete":
		d.ended = true
		in := v.Get("interaction")
		if id := interactionIDOf(in); id != "" {
			d.interactionID = id
		}
		if s := in.Get("status").String(); s != "" {
			d.status = s
		}
		if u := in.Get("usage"); u.IsObject() {
			d.usage = u
		}
		if t := in.Get("service_tier").String(); t != "" {
			d.serviceTier = t
		}
	case "error":
		d.errored = true
		d.interrupted = true
		d.status = "failed"
		if err := d.closeOpenSteps(out); err != nil {
			return err
		}
		ev := event(v4.LanguageModelStreamPartTypeError)
		e := v.Get("error")
		if !e.Exists() {
			e = v
		}
		ev.Error = json.RawMessage(e.Raw)
		out.Events = append(out.Events, raw(ev))
	}
	return d.recordFinish(out, false)
}

func (d *eventDecoder) stepStart(v gjson.Result, out *structure.StreamDecodeOutput, raw func(*composite.StreamEvent) *composite.StreamEvent) error {
	index := v.Get("index").Int()
	s := v.Get("step")
	id := d.blockID(index)
	t := s.Get("type").String()
	switch {
	case t == stepModelOutput:
		initial := s.Get("content.0")
		switch initial.Get("type").String() {
		case "text":
			d.open[index] = &openBlock{kind: openText, id: id}
			out.Events = append(out.Events, withID(event(v4.LanguageModelStreamPartTypeTextStart), id))
			d.emitAnnotations(out, initial.Get("annotations"))
			if text := initial.Get("text").String(); text != "" {
				ev := withID(event(v4.LanguageModelStreamPartTypeTextDelta), id)
				ev.Delta = structure.Ptr(text)
				out.Events = append(out.Events, raw(ev))
			}
		case "image":
			d.open[index] = &openBlock{kind: openImage, id: id, data: initial.Get("data").String(), mimeType: initial.Get("mime_type").String(), uri: initial.Get("uri").String(), custom: mediaOptions(initial)}
		case "video", "audio", "document":
			d.open[index] = &openBlock{kind: openPending, id: id}
			mt := firstNonEmpty(initial.Get("mime_type").String(), defaultMIME[initial.Get("type").String()])
			return d.emitFile(out, mt, initial.Get("data").String(), initial.Get("uri").String(), mediaOptions(initial))
		default:
			d.open[index] = &openBlock{kind: openPending, id: id}
		}
	case t == stepThought:
		b := &openBlock{kind: openReasoning, id: id, signature: s.Get("signature").String()}
		d.open[index] = b
		out.Events = append(out.Events, withID(event(v4.LanguageModelStreamPartTypeReasoningStart), id))
		for _, item := range s.Get("summary").Array() {
			if item.Get("type").String() == "text" && item.Get("text").Type == gjson.String {
				ev := withID(event(v4.LanguageModelStreamPartTypeReasoningDelta), id)
				ev.Delta = structure.Ptr(item.Get("text").Str)
				out.Events = append(out.Events, raw(ev))
			}
		}
	case t == stepProcessingCall || t == stepProcessingResult:
		custom := map[string]any{}
		if sig := s.Get("signature").String(); sig != "" {
			custom["signature"] = sig
		}
		if d.interactionID != "" {
			custom["interactionId"] = d.interactionID
		}
		if t == stepProcessingCall {
			custom["processingId"] = firstNonEmpty(s.Get("id").String(), id)
		} else {
			custom["processingCallId"] = firstNonEmpty(s.Get("call_id").String(), id)
		}
		d.open[index] = &openBlock{kind: openCustom, id: id, stepType: t, custom: custom}
	case t == stepFunctionCall:
		d.hasFunction = true
		b := &openBlock{kind: openFunctionCall, id: id, toolCallID: firstNonEmpty(s.Get("id").String(), id), toolName: firstNonEmpty(s.Get("name").String(), "unknown"), signature: s.Get("signature").String()}
		d.open[index] = b
		ev := withID(event(v4.LanguageModelStreamPartTypeToolInputStart), b.toolCallID)
		ev.ToolName = structure.Ptr(b.toolName)
		out.Events = append(out.Events, ev)
		if a := s.Get("arguments"); a.Exists() && a.Type != gjson.Null {
			initial := string(structure.JSValue(a))
			if initial != "" && initial != "{}" {
				b.args = append(b.args, initial...)
				dl := withID(event(v4.LanguageModelStreamPartTypeToolInputDelta), b.toolCallID)
				dl.Delta = structure.Ptr(initial)
				out.Events = append(out.Events, raw(dl))
			}
		}
	case builtinCallSteps[t]:
		args := json.RawMessage(s.Get("arguments").Raw)
		if len(args) == 0 {
			args = json.RawMessage("{}")
		}
		d.open[index] = &openBlock{kind: openBuiltinCall, id: id, stepType: t, toolCallID: firstNonEmpty(s.Get("id").String(), id), toolName: builtinToolName(t, s), argsObject: args, raw: json.RawMessage(s.Raw)}
	case builtinResultSteps[t] || t == blockFunctionResult:
		result := json.RawMessage(s.Get("result").Raw)
		if len(result) == 0 {
			result = json.RawMessage("null")
		}
		b := &openBlock{kind: openBuiltinResult, id: id, stepType: t, toolCallID: firstNonEmpty(s.Get("call_id").String(), id), toolName: builtinToolName(t, s), result: result}
		if err := json.Unmarshal([]byte(s.Raw), &b.resultStep); err != nil {
			return err
		}
		if e := s.Get("is_error"); e.Exists() {
			b.isError = structure.Ptr(e.Bool())
		}
		d.open[index] = b
	default:
		d.open[index] = &openBlock{kind: openUnknown, id: id}
	}
	return nil
}

func (d *eventDecoder) stepDelta(v gjson.Result, out *structure.StreamDecodeOutput, raw func(*composite.StreamEvent) *composite.StreamEvent) error {
	b := d.open[v.Get("index").Int()]
	if b == nil {
		return nil
	}
	delta := v.Get("delta")
	dt := delta.Get("type").String()
	if b.kind == openPending && (dt == "text" || dt == "text_annotation" || dt == "text_annotation_delta") {
		b.kind = openText
		out.Events = append(out.Events, withID(event(v4.LanguageModelStreamPartTypeTextStart), b.id))
	}
	if (dt == "image" || dt == "video" || dt == "audio" || dt == "document") && (b.kind == openPending || b.kind == openText) {
		mt := firstNonEmpty(delta.Get("mime_type").String(), defaultMIME[dt])
		return d.emitFile(out, mt, delta.Get("data").String(), delta.Get("uri").String(), mediaOptions(delta))
	}
	switch {
	case b.kind == openCustom && (dt == stepProcessingCall || dt == stepProcessingResult):
		if sig := delta.Get("signature").String(); sig != "" {
			b.custom["signature"] = sig
		}
		if id := delta.Get("id").String(); dt == stepProcessingCall && id != "" {
			b.custom["processingId"] = id
		}
		if id := delta.Get("call_id").String(); dt == stepProcessingResult && id != "" {
			b.custom["processingCallId"] = id
		}
	case b.kind == openText && dt == "text":
		if text := delta.Get("text").String(); text != "" {
			ev := withID(event(v4.LanguageModelStreamPartTypeTextDelta), b.id)
			ev.Delta = structure.Ptr(text)
			out.Events = append(out.Events, raw(ev))
		}
	case b.kind == openText && (dt == "text_annotation" || dt == "text_annotation_delta"):
		d.emitAnnotations(out, delta.Get("annotations"))
	case b.kind == openImage && dt == "image":
		if r := delta.Get("resolution"); r.Type == gjson.String {
			b.custom["mediaResolution"] = mediaOptions(delta)["mediaResolution"]
		}
		if s := delta.Get("data").String(); s != "" {
			b.data = s
		}
		if s := delta.Get("mime_type").String(); s != "" {
			b.mimeType = s
		}
		if s := delta.Get("uri").String(); s != "" {
			b.uri = s
		}
	case b.kind == openReasoning && dt == "thought_summary":
		item := delta.Get("content")
		if item.Get("type").String() == "text" && item.Get("text").Type == gjson.String {
			ev := withID(event(v4.LanguageModelStreamPartTypeReasoningDelta), b.id)
			ev.Delta = structure.Ptr(item.Get("text").Str)
			out.Events = append(out.Events, raw(ev))
		}
	case b.kind == openReasoning && dt == "thought_signature":
		if sig := delta.Get("signature"); sig.Exists() {
			b.signature = sig.String()
		}
	case b.kind == openFunctionCall && dt == "arguments_delta":
		if slice := delta.Get("arguments"); slice.Type == gjson.String && slice.Str != "" {
			b.args = append(b.args, slice.Str...)
			ev := withID(event(v4.LanguageModelStreamPartTypeToolInputDelta), b.toolCallID)
			ev.Delta = structure.Ptr(slice.Str)
			out.Events = append(out.Events, raw(ev))
		}
		if sig := delta.Get("signature"); sig.Exists() {
			b.signature = sig.String()
		}
		d.hasFunction = true
	case b.kind == openBuiltinCall && dt == b.stepType:
		if id := delta.Get("id").String(); id != "" {
			b.toolCallID = id
		}
		if a := delta.Get("arguments"); a.IsObject() {
			b.argsObject = json.RawMessage(a.Raw)
		}
		if n := delta.Get("name").String(); n != "" && b.stepType == "mcp_server_tool_call" {
			b.toolName = n
		}
	case b.kind == openBuiltinResult && dt == b.stepType:
		for _, key := range []string{"call_id", "name", "server_name", "is_error", "signature"} {
			if value := delta.Get(key); value.Exists() {
				b.resultStep[key] = json.RawMessage(value.Raw)
			}
		}
		if id := delta.Get("call_id").String(); id != "" {
			b.toolCallID = id
		}
		if r := delta.Get("result"); r.Exists() {
			if r.IsArray() && (dt == blockFunctionResult || dt == "mcp_server_tool_result") {
				if b.resultParts == nil {
					b.resultParts = []json.RawMessage{}
					if prior := gjson.ParseBytes(b.result); prior.IsArray() {
						for _, part := range prior.Array() {
							b.resultParts = append(b.resultParts, json.RawMessage(part.Raw))
						}
					}
				}
				for _, part := range r.Array() {
					b.resultParts = append(b.resultParts, json.RawMessage(part.Raw))
				}
			} else {
				b.resultParts = nil
				b.result = json.RawMessage(r.Raw)
			}
		}
		if e := delta.Get("is_error"); e.Exists() {
			b.isError = structure.Ptr(e.Bool())
		}
		if n := delta.Get("name").String(); n != "" && (dt == "mcp_server_tool_result" || dt == blockFunctionResult) {
			b.toolName = n
		}
	}
	return nil
}

func (d *eventDecoder) stepStop(index int64, out *structure.StreamDecodeOutput) error {
	b := d.open[index]
	if b == nil {
		return nil
	}
	delete(d.open, index)
	return d.closeBlock(b, out)
}

func (d *eventDecoder) closeBlock(b *openBlock, out *structure.StreamDecodeOutput) error {
	switch b.kind {
	case openText:
		md, err := d.md("", nil)
		if err != nil {
			return err
		}
		ev := withID(event(v4.LanguageModelStreamPartTypeTextEnd), b.id)
		ev.ProviderMetadata = md
		out.Events = append(out.Events, ev)
	case openReasoning:
		md, err := d.md(b.signature, nil)
		if err != nil {
			return err
		}
		ev := withID(event(v4.LanguageModelStreamPartTypeReasoningEnd), b.id)
		ev.ProviderMetadata = md
		out.Events = append(out.Events, ev)
	case openImage:
		return d.emitFile(out, firstNonEmpty(b.mimeType, defaultMIME["image"]), b.data, b.uri, b.custom)
	case openFunctionCall:
		args := string(b.args)
		if args == "" {
			args = "{}"
		}
		out.Events = append(out.Events, withID(event(v4.LanguageModelStreamPartTypeToolInputEnd), b.toolCallID))
		md, err := d.md(b.signature, nil)
		if err != nil {
			return err
		}
		ev := event(v4.LanguageModelStreamPartTypeToolCall)
		ev.ToolCallID, ev.ToolName, ev.Input, ev.ProviderMetadata = structure.Ptr(b.toolCallID), structure.Ptr(b.toolName), structure.Ptr(args), md
		ev.Interrupted = d.interrupted
		out.Events = append(out.Events, ev)
	case openCustom:
		md, err := metadata(b.custom)
		if err != nil {
			return err
		}
		ev := event(v4.LanguageModelStreamPartTypeCustom)
		ev.Kind, ev.ProviderMetadata = structure.Ptr("google."+b.stepType), md
		out.Events = append(out.Events, ev)
	case openBuiltinCall:
		md, err := metadata(map[string]any{"builtinStep": b.raw})
		if err != nil {
			return err
		}
		ev := event(v4.LanguageModelStreamPartTypeToolCall)
		ev.ToolCallID, ev.ToolName, ev.Input = structure.Ptr(b.toolCallID), structure.Ptr(b.toolName), structure.Ptr(string(structure.JSValue(gjson.ParseBytes(b.argsObject))))
		ev.ProviderExecuted, ev.ProviderMetadata = structure.Ptr(true), md
		out.Events = append(out.Events, ev)
	case openBuiltinResult:
		if b.resultParts != nil {
			result, err := structure.MarshalRaw(b.resultParts)
			if err != nil {
				return err
			}
			b.result = result
		}
		b.resultStep["result"] = b.result
		md, err := metadata(map[string]any{"builtinStep": b.resultStep})
		if err != nil {
			return err
		}
		ev := event(v4.LanguageModelStreamPartTypeToolResult)
		ev.ToolCallID, ev.ToolName, ev.Result, ev.IsError, ev.ProviderMetadata = structure.Ptr(b.toolCallID), structure.Ptr(b.toolName), b.result, b.isError, md
		out.Events = append(out.Events, ev)
		for _, c := range builtinResultSources(b.stepType, gjson.ParseBytes(b.result)) {
			d.emitSource(out, c)
		}
	}
	return nil
}

// recordFinish 写 finish 片段的累积值:usage、网关计量、结束原因与 providerMetadata.google。
func (d *eventDecoder) recordFinish(out *structure.StreamDecodeOutput, closing bool) error {
	if closing || (d.status != "" && d.status != "in_progress") {
		fr := v4.LanguageModelFinishReason{Unified: MapFinishReason(d.status, d.hasFunction)}
		if d.status != "" {
			fr.Raw = structure.Ptr(d.status)
		}
		raw, err := structure.MarshalRaw(fr)
		if err != nil {
			return err
		}
		out.SetFinish("finishReason", raw)
	}
	md := map[string]any{}
	if d.interactionID != "" {
		md["interactionId"] = d.interactionID
	}
	if d.serviceTier != "" {
		md["serviceTier"] = d.serviceTier
	}
	if d.continuationToken != "" {
		md["continuationToken"] = d.continuationToken
	}
	var ux ext.UsageExtension
	if d.usage.Exists() {
		if by := outputTokensByModality(d.usage); by != nil {
			md["outputTokensByModality"] = by
		}
		var usage v4.LanguageModelUsage
		usage, ux = UsageOf(d.usage)
		raw, err := structure.MarshalRaw(usage)
		if err != nil {
			return err
		}
		out.SetFinish("usage", raw)
	}
	if d.images > 0 {
		ux.ImageOutputCount = structure.Ptr(d.images)
	}
	if hasUsageExtension(ux) {
		raw, err := structure.MarshalRaw(ux)
		if err != nil {
			return err
		}
		out.SetFinish("ext.UsageExtension", raw)
	}
	raw, err := structure.MarshalRaw(md)
	if err != nil {
		return err
	}
	out.SetFinish("providerMetadata."+namespace, raw)
	return nil
}

func (d *eventDecoder) closeOpenSteps(out *structure.StreamDecodeOutput) error {
	indices := make([]int64, 0, len(d.open))
	for index := range d.open {
		indices = append(indices, index)
	}
	slices.Sort(indices)
	for _, index := range indices {
		if err := d.stepStop(index, out); err != nil {
			return err
		}
	}
	return nil
}

// Close 对应 TransformStream 的 flush:收尾仍打开的步骤,发出 finish 片段(值由 recordFinish 累积)。
func (d *eventDecoder) Close(out *structure.StreamDecodeOutput) error {
	d.interrupted = !d.ended
	if err := d.closeOpenSteps(out); err != nil {
		return err
	}
	fin := event(v4.LanguageModelStreamPartTypeFinish)
	fin.FinishReason = &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedOther}
	fin.LanguageModelStreamPart.Usage = &v4.LanguageModelUsage{}
	fin.Interrupted = !d.ended && !d.errored && (d.status == "" || d.status == "in_progress")
	out.Events = append(out.Events, fin)
	return d.recordFinish(out, true)
}

// eventEncoder 是 eventDecoder 的客户端方向:响应元数据写成 interaction.created 与 interaction.status_update;文本、推理、
// 函数调用与文件各写成一个步骤(step.start / step.delta / step.stop,index 依次递增);来源写成当前文本步骤的
// text_annotation;网关执行的网络搜索写成 google_search_call / google_search_result 步骤;finish 写成
// interaction.completed(状态与 usage);流结束写 event: done 与 data: [DONE]。
type eventEncoder struct {
	call             structure.Call
	id               string
	model            string
	created          time.Time
	started          bool
	lastContinuation string
	next             int64
	// text / reasoning 是打开的文本与推理步骤的 index(-1 表示没有);tools 是打开的函数调用步骤。
	text, reasoning int64
	stepText        strings.Builder
	partStart       int
	partText        strings.Builder
	pendingSources  []*composite.StreamEvent
	tools           map[string]int64
}

func newEventEncoder(call structure.Call) structure.StreamEncoder {
	return &eventEncoder{call: call, model: call.Model, id: call.ResponseID, text: -1, reasoning: -1, tools: map[string]int64{}}
}

// openFunctionCall 打开一个函数调用步骤。Interactions 的函数调用步骤没有签名
// (https://ai.google.dev/gemini-api/docs/thinking#signatures):签名不为空时先写一个只带签名的 thought 步骤。Gemini 的
// 签名与函数调用在同一个 part 里到达,调用开始时(tool-input-start)已经知道。
func (e *eventEncoder) openFunctionCall(out *structure.StreamEncodeOutput, id, name, sig string) (int64, error) {
	if err := e.closeOpenContent(out); err != nil {
		return 0, err
	}
	if sig != "" {
		index, err := e.stepStart(out, map[string]any{"type": stepThought})
		if err != nil {
			return 0, err
		}
		if err := e.stepDelta(out, index, map[string]any{"type": "thought_signature", "signature": sig}); err != nil {
			return 0, err
		}
		if err := e.stepStop(out, index); err != nil {
			return 0, err
		}
	}
	return e.stepStart(out, map[string]any{"type": stepFunctionCall, "id": id, "name": name, "arguments": map[string]any{}})
}

func (e *eventEncoder) frame(out *structure.StreamEncodeOutput, eventType string, payload map[string]any) error {
	payload["event_type"] = eventType
	b, err := structure.MarshalRaw(payload)
	if err != nil {
		return err
	}
	out.Frames = append(out.Frames, structure.Frame{Event: eventType, Data: b})
	return nil
}

func (e *eventEncoder) interaction(status string) map[string]any {
	in := map[string]any{"id": e.id, "status": status, "object": "interaction"}
	if e.model != "" {
		in["model"] = e.model
	}
	if !e.created.IsZero() {
		in["created"] = e.created.UTC().Format(time.RFC3339)
		in["updated"] = in["created"]
	}
	return in
}

// start 写 interaction.created 与 interaction.status_update(只写一次)。
func (e *eventEncoder) start(out *structure.StreamEncodeOutput) error {
	if e.started {
		return nil
	}
	e.started = true
	if e.id == "" {
		e.id = "v1_" + structure.GenerateID()
	}
	if e.created.IsZero() {
		e.created = time.Now()
	}
	if err := e.frame(out, "interaction.created", map[string]any{"interaction": e.interaction("in_progress")}); err != nil {
		return err
	}
	return e.frame(out, "interaction.status_update", map[string]any{"interaction_id": e.id, "status": "in_progress"})
}

func (e *eventEncoder) stepStart(out *structure.StreamEncodeOutput, s any) (int64, error) {
	index := e.next
	e.next++
	return index, e.frame(out, "step.start", map[string]any{"index": index, "step": s})
}

func (e *eventEncoder) stepDelta(out *structure.StreamEncodeOutput, index int64, delta map[string]any) error {
	return e.frame(out, "step.delta", map[string]any{"index": index, "delta": delta})
}

func (e *eventEncoder) stepStop(out *structure.StreamEncodeOutput, index int64) error {
	return e.frame(out, "step.stop", map[string]any{"index": index})
}

// whole 写一个完整的步骤(start 带全部内容,随即 stop)。
func (e *eventEncoder) whole(out *structure.StreamEncodeOutput, s any) error {
	index, err := e.stepStart(out, s)
	if err != nil {
		return err
	}
	return e.stepStop(out, index)
}

func (e *eventEncoder) closeReasoning(out *structure.StreamEncodeOutput) error {
	if e.reasoning < 0 {
		return nil
	}
	index := e.reasoning
	e.reasoning = -1
	return e.stepStop(out, index)
}

func (e *eventEncoder) closeOpenContent(out *structure.StreamEncodeOutput) error {
	if err := e.closeText(out); err != nil {
		return err
	}
	return e.closeReasoning(out)
}

func (e *eventEncoder) closeText(out *structure.StreamEncodeOutput) error {
	if e.text < 0 {
		return nil
	}
	index := e.text
	e.text = -1
	e.stepText.Reset()
	e.partStart = 0
	e.partText.Reset()
	return e.stepStop(out, index)
}

func (e *eventEncoder) EncodeEvent(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	if evt.Type == v4.LanguageModelStreamPartTypeResponseMetadata {
		if evt.ID != nil && e.call.ResponseID == "" {
			e.id = *evt.ID
		}
		if m := structure.ResponseModel(evt); m != "" {
			e.model = m
		}
		if evt.Timestamp != nil {
			e.created = *evt.Timestamp
		}
		return e.start(out)
	}
	if evt.Type == v4.LanguageModelStreamPartTypeStreamStart || evt.Type == v4.LanguageModelStreamPartTypeRaw {
		return nil
	}
	if err := e.start(out); err != nil {
		return err
	}
	switch evt.Type {
	case v4.LanguageModelStreamPartTypeCustom:
		if structure.Deref(evt.Kind) == "google.continuation" && strings.HasSuffix(e.call.Endpoint, "~v1") {
			md := gjson.ParseBytes(evt.ProviderMetadata[namespace])
			e.lastContinuation = md.Get("continuationToken").String()
			return e.frame(out, "interaction.status_update", map[string]any{"interaction_id": e.id, "status": md.Get("status").String(), "continuation_token": e.lastContinuation})
		}
	case v4.LanguageModelStreamPartTypeTextStart:
		if e.text >= 0 {
			e.partStart = e.stepText.Len()
			e.partText.Reset()
			return nil
		}
		if err := e.closeReasoning(out); err != nil {
			return err
		}
		index, err := e.stepStart(out, map[string]any{"type": stepModelOutput})
		e.text = index
		e.stepText.Reset()
		e.partStart = 0
		e.partText.Reset()
		return err
	case v4.LanguageModelStreamPartTypeTextDelta:
		text := structure.Deref(evt.Delta)
		if text == "" {
			return nil
		}
		if e.text < 0 {
			if err := e.closeReasoning(out); err != nil {
				return err
			}
			index, err := e.stepStart(out, map[string]any{"type": stepModelOutput})
			if err != nil {
				return err
			}
			e.text = index
			e.stepText.Reset()
			e.partStart = 0
			e.partText.Reset()
			pending := e.pendingSources
			e.pendingSources = nil
			for _, ps := range pending {
				if err := e.EncodeEvent(ps, out); err != nil {
					return err
				}
			}
		}
		e.stepText.WriteString(text)
		e.partText.WriteString(text)
		return e.stepDelta(out, e.text, map[string]any{"type": "text", "text": text})
	case v4.LanguageModelStreamPartTypeTextEnd:
		return e.closeText(out)
	case v4.LanguageModelStreamPartTypeSource:
		if e.text < 0 {
			if (evt.URL != nil && *evt.URL != "") || (evt.Ext != nil && len(evt.Ext.Citation) > 0) {
				e.pendingSources = append(e.pendingSources, evt)
			}
			return nil
		}
		fullStr := e.stepText.String()
		partStr := e.partText.String()
		written := len(fullStr)
		var anns []map[string]any
		if evt.Ext != nil && len(evt.Ext.Citation) > 0 {
			for _, c := range structure.URLCitations(evt.Ext.Citation) {
				sb, eb := structure.StreamCitationByteSpan(c, fullStr, partStr, e.partStart, written)
				anns = append(anns, urlCitation(structure.Deref(c.URL), structure.Deref(c.Title), sb, eb))
			}
		} else if evt.URL != nil && *evt.URL != "" {
			anns = append(anns, urlCitation(*evt.URL, structure.Deref(evt.Title), written, written))
		}
		if len(anns) == 0 {
			return nil
		}
		return e.stepDelta(out, e.text, map[string]any{"type": "text_annotation_delta", "annotations": anns})
	case v4.LanguageModelStreamPartTypeReasoningStart:
		if err := e.closeOpenContent(out); err != nil {
			return err
		}
		index, err := e.stepStart(out, map[string]any{"type": stepThought})
		e.reasoning = index
		return err
	case v4.LanguageModelStreamPartTypeReasoningDelta:
		text := structure.Deref(evt.Delta)
		if e.reasoning < 0 {
			if err := e.closeText(out); err != nil {
				return err
			}
			index, err := e.stepStart(out, map[string]any{"type": stepThought})
			if err != nil {
				return err
			}
			e.reasoning = index
		}
		if text == "" {
			return nil
		}
		return e.stepDelta(out, e.reasoning, map[string]any{"type": "thought_summary", "content": newText(text)})
	case v4.LanguageModelStreamPartTypeReasoningEnd:
		if e.reasoning < 0 {
			return nil
		}
		index := e.reasoning
		e.reasoning = -1
		if sig := partSignature(evt.ProviderMetadata); sig != "" {
			if err := e.stepDelta(out, index, map[string]any{"type": "thought_signature", "signature": sig}); err != nil {
				return err
			}
		}
		return e.stepStop(out, index)
	case v4.LanguageModelStreamPartTypeToolInputStart:
		if call := structure.StreamGatewayCall(evt.Ext); call != nil || structure.ProviderExecuted(evt) {
			return nil
		}
		id := structure.Deref(evt.ID)
		index, err := e.openFunctionCall(out, id, structure.Deref(evt.ToolName), partSignature(evt.ProviderMetadata))
		e.tools[id] = index
		return err
	case v4.LanguageModelStreamPartTypeToolInputDelta:
		index, ok := e.tools[structure.Deref(evt.ID)]
		if !ok || structure.Deref(evt.Delta) == "" {
			return nil
		}
		return e.stepDelta(out, index, map[string]any{"type": "arguments_delta", "arguments": *evt.Delta})
	case v4.LanguageModelStreamPartTypeToolCall:
		if evt.Interrupted {
			delete(e.tools, structure.Deref(evt.ToolCallID))
			return nil
		}
		if call := structure.StreamGatewayCall(evt.Ext); call != nil {
			if err := e.closeOpenContent(out); err != nil {
				return err
			}
			return e.whole(out, searchCallStep(call))
		}
		md := gjson.GetBytes(evt.ProviderMetadata[namespace], "builtinStep")
		if structure.ProviderExecuted(evt) {
			if !md.IsObject() {
				return nil
			}
			if err := e.closeOpenContent(out); err != nil {
				return err
			}
			return e.whole(out, json.RawMessage(md.Raw))
		}
		id := structure.Deref(evt.ToolCallID)
		index, streamed := e.tools[id]
		if !streamed {
			var err error
			if index, err = e.openFunctionCall(out, id, structure.Deref(evt.ToolName), partSignature(evt.ProviderMetadata)); err != nil {
				return err
			}
			if input := structure.Deref(evt.Input); input != "" && input != "{}" {
				if err := e.stepDelta(out, index, map[string]any{"type": "arguments_delta", "arguments": input}); err != nil {
					return err
				}
			}
		}
		delete(e.tools, id)
		return e.stepStop(out, index)
	case v4.LanguageModelStreamPartTypeToolResult:
		if result := structure.StreamGatewayResult(evt.Ext); result != nil {
			if err := e.closeOpenContent(out); err != nil {
				return err
			}
			return e.whole(out, searchResultStep(result))
		}
		if md := gjson.GetBytes(evt.ProviderMetadata[namespace], "builtinStep"); md.IsObject() {
			if err := e.closeOpenContent(out); err != nil {
				return err
			}
			return e.whole(out, json.RawMessage(md.Raw))
		}
	case v4.LanguageModelStreamPartTypeFile, v4.LanguageModelStreamPartTypeReasoningFile:
		if evt.Data == nil {
			return nil
		}
		if err := e.closeOpenContent(out); err != nil {
			return err
		}
		mt := structure.Deref(evt.MediaType)
		kind := structure.TopLevelMediaType(mt)
		switch kind {
		case "image", "video", "audio":
		default:
			kind = "document"
		}
		delta := map[string]any{"type": kind, "mime_type": mt}
		if evt.Data.Type == v4.LanguageModelStreamPartDataTypeURL {
			delta["uri"] = structure.Deref(evt.Data.URL)
		} else {
			delta["data"] = evt.Data.Data
		}
		md := gjson.ParseBytes(evt.ProviderMetadata[namespace])
		resolution := interactionsResolution(md.Get("mediaResolution"))
		processing := json.RawMessage(md.Get("processing").Raw)
		if len(processing) == 0 {
			processing = processingFromGenerateContent(kind, md)
		}
		if resolution != "" || len(processing) != 0 {
			if resolution != "" {
				delta["resolution"] = resolution
			}
			if len(processing) != 0 {
				delta["processing"] = processing
			}
			return e.whole(out, step{Type: stepModelOutput, Content: []any{delta}})
		}
		index, err := e.stepStart(out, map[string]any{"type": stepModelOutput})
		if err != nil {
			return err
		}
		if err := e.stepDelta(out, index, delta); err != nil {
			return err
		}
		return e.stepStop(out, index)
	case v4.LanguageModelStreamPartTypeError:
		// 流到 error 事件为止(https://ai.google.dev/gemini-api/docs/streaming 的 error;官方 OpenAPI
		// #/components/schemas/ErrorEvent):打开的文本与推理步骤先结束,已经写出的内容是应答的前缀。参数没有收全的
		// 函数调用步骤不写 step.stop:step.stop 表示步骤完成(#/components/schemas/StepStop 没有表示未完成的字段),
		// 客户端会把它当成可以执行的调用。
		if err := e.closeOpenContent(out); err != nil {
			return err
		}
		clear(e.tools)
		se := structure.ReadStreamError(evt.Error)
		return e.frame(out, "error", map[string]any{"error": map[string]any{"code": streamErrorCode(se), "message": se.Message}})
	case v4.LanguageModelStreamPartTypeFinish:
		if err := e.closeOpenContent(out); err != nil {
			return err
		}
		if evt.Interrupted {
			clear(e.tools)
			return e.frame(out, "error", map[string]any{"error": map[string]any{"code": "internal", "message": "upstream stream ended before the response was complete"}})
		}
		finishAsToolCalls := evt.FinishReason != nil && evt.FinishReason.Unified == v4.LanguageModelFinishReasonUnifiedToolCalls
		toolIndices := make([]int64, 0, len(e.tools))
		for _, index := range e.tools {
			toolIndices = append(toolIndices, index)
		}
		slices.Sort(toolIndices)
		clear(e.tools)
		if finishAsToolCalls {
			for _, index := range toolIndices {
				if err := e.stepStop(out, index); err != nil {
					return err
				}
			}
		}
		in := e.interaction(statusForEndpoint(e.call.Endpoint, evt.FinishReason))
		if token := gjson.GetBytes(evt.ProviderMetadata[namespace], "continuationToken"); strings.HasSuffix(e.call.Endpoint, "~v1") && token.Type == gjson.String && token.Str != e.lastContinuation {
			if err := e.frame(out, "interaction.status_update", map[string]any{"interaction_id": e.id, "status": in["status"], "continuation_token": token.Str}); err != nil {
				return err
			}
		}
		var ux *ext.UsageExtension
		if evt.Ext != nil {
			ux = evt.Ext.UsageExtension
		}
		if u := evt.LanguageModelStreamPart.Usage; u != nil || ux != nil {
			in["usage"] = usageForEndpoint(e.call.Endpoint, u, ux)
		}
		if tier := gjson.GetBytes(evt.ProviderMetadata[namespace], "serviceTier"); tier.Type == gjson.String {
			in["service_tier"] = tier.Str
		}
		if err := e.frame(out, "interaction.completed", map[string]any{"interaction": in}); err != nil {
			return err
		}
		out.FinishCarrier = len(out.Frames) - 1
	}
	return nil
}

// Close 写流的收尾帧。
func (e *eventEncoder) Close(out *structure.StreamEncodeOutput) error {
	out.Frames = append(out.Frames, structure.Frame{Event: "done", Data: []byte("[DONE]")})
	return nil
}

// Register 登记本格式的全部结构函数与流式输出读取函数。
func Register(r *structure.Registry) {
	r.OutputReader("google_interactions", ReadStreamOutput)
	r.Func(pkgPath+"ConvertInput", ConvertInput)
	r.Func(pkgPath+"DecodeInput", DecodeInput)
	r.Func(pkgPath+"PrepareTools", PrepareTools)
	r.Func(pkgPath+"DecodeTools", DecodeTools)
	r.Func(pkgPath+"PrepareToolChoice", PrepareToolChoice)
	r.Func(pkgPath+"DecodeToolChoice", DecodeToolChoice)
	r.Func(pkgPath+"ConvertResponseFormat", ConvertResponseFormat)
	r.Func(pkgPath+"DecodeResponseFormat", DecodeResponseFormat)
	r.Func(pkgPath+"ApplyThinking", ApplyThinking)
	r.Func(pkgPath+"DecodeThinking", DecodeThinking)
	r.Func(pkgPath+"ApplySessionOptions", ApplySessionOptions)
	r.Func(pkgPath+"DecodeSessionOptions", DecodeSessionOptions)
	r.Func(pkgPath+"WarnUnsupportedSettings", WarnUnsupportedSettings)
	r.Func(pkgPath+"ApplyHeaders", ApplyHeaders)
	r.Func(pkgPath+"DecodeSteps", DecodeSteps)
	r.Func(pkgPath+"EncodeSteps", EncodeSteps)
	r.Func(pkgPath+"DecodeUsage", DecodeUsage)
	r.Func(pkgPath+"EncodeUsage", EncodeUsage)
	r.Func(pkgPath+"DecodeFinishReason", DecodeFinishReason)
	r.Func(pkgPath+"EncodeFinishReason", EncodeFinishReason)
	r.Func(pkgPath+"DecodeResponseTimestamp", DecodeResponseTimestamp)
	r.Func(pkgPath+"EncodeResponseTimestamp", EncodeResponseTimestamp)
	r.Func(pkgPath+"DecodeProviderMetadata", DecodeProviderMetadata)
	r.Func(pkgPath+"EncodeProviderMetadata", EncodeProviderMetadata)
	r.Decoder(pkgPath+"DecodeStreamEvent", newEventDecoder)
	r.Encoder(pkgPath+"EncodeStreamEvent", newEventEncoder)
}
