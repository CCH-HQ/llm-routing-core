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
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type streamBlock struct {
	kind      string
	blockType string
	citations []structure.Object

	toolCallID, toolName, input string
	providerExecuted            bool
	firstDelta                  bool
	pendingTypeComma            bool
	providerToolName            string
	providerToolInputType       string
	toolsetName, toolsetMember  string
	caller                      structure.Object
	native                      gjson.Result

	whole bool
}

// rewriteProviderToolDelta injects "type" at the beginning of streamed server_tool_use JSON objects.
func (b *streamBlock) rewriteProviderToolDelta(part string) (string, bool) {
	if b.firstDelta {
		trimmed := strings.TrimLeft(part, " \t\r\n")
		if trimmed == "" {
			return "", false
		}
		b.firstDelta = false
		if trimmed[0] != '{' {
			return part, true
		}
		rest := trimmed[1:]
		restTrimmed := strings.TrimLeft(rest, " \t\r\n")
		prefix := `{"type": "` + b.providerToolInputType + `"`
		switch {
		case restTrimmed == "":
			b.pendingTypeComma = true
			return prefix + rest, true
		case restTrimmed[0] == '}':
			return prefix + rest, true
		default:
			return prefix + "," + rest, true
		}
	}
	if b.pendingTypeComma {
		trimmed := strings.TrimLeft(part, " \t\r\n")
		if trimmed == "" {
			return part, true
		}
		b.pendingTypeComma = false
		if trimmed[0] != '}' {
			return "," + part, true
		}
	}
	return part, true
}

type eventDecoder struct {
	claudeSigner    bool
	blocks          map[int64]*streamBlock
	mcpCalls        map[string]*composite.StreamEvent
	serverToolCalls map[string]string
	docs            []citationDocument
	messageOpen     bool

	messageStopped  bool
	terminalError   bool
	activeID        gjson.Result
	invalidSequence bool

	rawUsage             structure.Object
	stopSequence         any
	stopDetails          structure.Object
	inputTransformations gjson.Result
	safeguardResults     gjson.Result
	iterations           gjson.Result
	container            any
	contextManagement    any
}

func newEventDecoder(call structure.Call) structure.StreamDecoder {
	return &eventDecoder{claudeSigner: structure.AnthropicClaudeEndpoint(call.Endpoint), blocks: map[int64]*streamBlock{}, mcpCalls: map[string]*composite.StreamEvent{}, serverToolCalls: map[string]string{}}
}

func withID(ev *composite.StreamEvent, id string) *composite.StreamEvent {
	ev.ID = structure.Ptr(id)
	return ev
}

func optString(v gjson.Result) *string {
	if !v.Exists() || v.Type == gjson.Null {
		return nil
	}
	return structure.Ptr(v.String())
}

func streamSource(c *v4.LanguageModelContent) *composite.StreamEvent {
	ev := event(v4.LanguageModelStreamPartTypeSource)
	ev.SourceType = (*v4.LanguageModelStreamPartSourceType)(c.SourceType)
	ev.ID, ev.URL, ev.Title, ev.MediaType, ev.Filename, ev.ProviderMetadata = c.ID, c.URL, c.Title, c.MediaType, c.Filename, c.ProviderMetadata
	return ev
}

func streamResult(id, name string, res any, isError bool, block gjson.Result) *composite.StreamEvent {
	ev := event(v4.LanguageModelStreamPartTypeToolResult)
	ev.ToolCallID, ev.ToolName, ev.Result = structure.Ptr(id), structure.Ptr(name), rawJSON(res)
	if isError {
		ev.IsError = structure.Ptr(true)
	}
	x := nativeResult(block)
	ev.Ext = &composite.StreamExt{ServerToolResult: x.ServerToolResult}
	return ev
}

func mergeUsage(a structure.Object, u gjson.Result) structure.Object {
	for _, f := range usagePicked(u) {
		replaced := false
		for i := range a {
			if a[i].Key == f.Key {
				a[i].Value, replaced = f.Value, true
				break
			}
		}
		if !replaced {
			a = append(a, f)
		}
	}
	return a
}

func (d *eventDecoder) DecodeFrame(f structure.Frame, out *structure.StreamDecodeOutput) error {
	if d.invalidSequence || d.terminalError || len(f.Data) == 0 || string(f.Data) == "[DONE]" {
		return nil
	}
	emit := func(evs ...*composite.StreamEvent) { out.Events = append(out.Events, evs...) }
	if !gjson.ValidBytes(f.Data) {
		ev := event(v4.LanguageModelStreamPartTypeError)
		ev.Error = rawJSON(structure.Object{{Key: "message", Value: "invalid JSON chunk"}, {Key: "text", Value: string(f.Data)}})
		emit(ev)
		return nil
	}
	v := gjson.ParseBytes(f.Data)
	typ := v.Get("type").String()
	if typ == "" {
		typ = f.Event
	}
	raw := func(ev *composite.StreamEvent) *composite.StreamEvent {
		ev.RawEventType = typ
		ev.RawData = append(json.RawMessage(nil), f.Data...)
		return ev
	}
	switch typ {
	case "content_block_start":
		d.blockStart(v.Get("index").Int(), v.Get("content_block"), emit)
	case "content_block_stop":
		idx := v.Get("index").Int()
		if b := d.blocks[idx]; b != nil {
			d.blockStop(idx, b, emit)
			delete(d.blocks, idx)
		}
	case "content_block_delta":
		idx := v.Get("index").Int()
		delta := v.Get("delta")
		if d.blocks[idx] == nil && !d.messageStopped {

			switch delta.Get("type").String() {
			case "text_delta":
				d.blockStart(idx, gjson.Parse(`{"type":"text"}`), emit)
			case "thinking_delta", "signature_delta":
				d.blockStart(idx, gjson.Parse(`{"type":"thinking"}`), emit)
			}
		}
		switch delta.Get("type").String() {
		case "text_delta":
			ev := withID(event(v4.LanguageModelStreamPartTypeTextDelta), itoa(idx))
			ev.Delta = structure.Ptr(delta.Get("text").String())
			emit(raw(ev))
		case "thinking_delta":
			ev := withID(event(v4.LanguageModelStreamPartTypeReasoningDelta), itoa(idx))
			ev.Delta = structure.Ptr(delta.Get("thinking").String())
			emit(raw(ev))
		case "signature_delta":
			if b := d.blocks[idx]; d.claudeSigner && b != nil && b.blockType == "thinking" {
				ev := withID(event(v4.LanguageModelStreamPartTypeReasoningDelta), itoa(idx))
				ev.Delta = structure.Ptr("")
				ev.ProviderMetadata = meta(structure.Object{{Key: "signature", Value: delta.Get("signature")}})
				emit(raw(ev))
			}
		case "compaction_delta":
			if c := delta.Get("content"); c.Exists() && c.Type != gjson.Null {
				ev := withID(event(v4.LanguageModelStreamPartTypeTextDelta), itoa(idx))
				ev.Delta = structure.Ptr(c.String())
				emit(raw(ev))
			}
		case "input_json_delta":
			part := delta.Get("partial_json").String()
			b := d.blocks[idx]
			if part == "" || b == nil || b.kind != "tool-call" || b.whole {
				return nil
			}
			if b.toolsetName != "" {
				b.input += part
				return nil
			}
			if b.providerToolInputType != "" {
				var ok bool
				part, ok = b.rewriteProviderToolDelta(part)
				if !ok {
					return nil
				}
			} else {
				b.firstDelta = false
			}
			ev := withID(event(v4.LanguageModelStreamPartTypeToolInputDelta), b.toolCallID)
			ev.Delta = structure.Ptr(part)
			emit(raw(ev))
			b.input += part
		case "citations_delta":
			c := delta.Get("citation")
			if b := d.blocks[idx]; b != nil && b.kind == "text" && c.Get("type").String() == "web_search_result_location" {
				b.citations = append(b.citations, citation(c))
			}
			if src := citationSource(c, d.docs); src != nil {
				ev := streamSource(src)
				ev.Ext = &composite.StreamExt{Citation: []ext.Citation{anthropicExtCitation(c)}}
				emit(ev)
			}
		}
	case "message_start":
		m := v.Get("message")
		if d.messageOpen {
			if d.activeID.Raw == m.Get("id").Raw {
				return nil
			}
			d.invalidSequence = true
			ev := event(v4.LanguageModelStreamPartTypeError)
			ev.Error = rawJSON(structure.Object{{Key: "message", Value: "Received message_start for message " + m.Get("id").Raw + " while message " + d.activeID.Raw + " is still open."}, {Key: "data", Value: v}})
			emit(raw(ev))
			return nil
		}
		d.messageOpen, d.messageStopped, d.activeID = true, false, m.Get("id")
		d.rawUsage = mergeUsage(structure.Object{}, m.Get("usage"))
		d.stopSequence = nil
		d.stopDetails = nil
		d.inputTransformations = gjson.Result{}
		d.safeguardResults = gjson.Result{}
		d.iterations = gjson.Result{}
		d.container = nil
		d.contextManagement = nil
		clear(d.blocks)
		if it := m.Get("input_transformations"); it.IsArray() {
			d.inputTransformations = it
		}
		if cm := containerMeta(m.Get("container"), true); cm != nil {
			d.container = cm
		}
		if sr := m.Get("stop_reason"); sr.Type == gjson.String {
			fr, err := structure.MarshalRaw(v4.LanguageModelFinishReason{Unified: MapStopReason(sr.Str), Raw: structure.Ptr(sr.Str)})
			if err != nil {
				return err
			}
			out.SetFinish("finishReason", fr)
		}
		md := event(v4.LanguageModelStreamPartTypeResponseMetadata)
		md.ID, md.ModelID = optString(m.Get("id")), optString(m.Get("model"))
		custom := event(v4.LanguageModelStreamPartTypeCustom)
		custom.Kind = structure.Ptr("anthropic.message_start")
		custom.ProviderMetadata = meta(structure.Object{{Key: "id", Value: nullable(m.Get("id"))}, {Key: "model", Value: nullable(m.Get("model"))}, {Key: "usage", Value: d.rawUsage}})
		emit(raw(md), custom)
		for _, p := range m.Get("content").Array() {
			if p.Get("type").String() != "tool_use" {
				continue
			}
			id, name := p.Get("id").String(), p.Get("name").String()
			input := "{}"
			if in := p.Get("input"); in.Exists() && in.Type != gjson.Null {
				input = stringify(in)
			}
			start := withID(event(v4.LanguageModelStreamPartTypeToolInputStart), id)
			start.ToolName = structure.Ptr(name)
			dl := withID(event(v4.LanguageModelStreamPartTypeToolInputDelta), id)
			dl.Delta = structure.Ptr(input)
			call := event(v4.LanguageModelStreamPartTypeToolCall)
			call.ToolCallID, call.ToolName, call.Input = structure.Ptr(id), structure.Ptr(name), structure.Ptr(input)
			if ci, ok := callerInfo(p.Get("caller")); ok {
				call.ProviderMetadata = meta(structure.Object{{Key: "caller", Value: ci}})
			}
			emit(start, dl, withID(event(v4.LanguageModelStreamPartTypeToolInputEnd), id), call)
		}
	case "message_delta":
		dl := v.Get("delta")
		sr := dl.Get("stop_reason")
		fr := v4.LanguageModelFinishReason{Unified: MapStopReason(sr.String())}
		if sr.Type == gjson.String {
			fr.Raw = structure.Ptr(sr.Str)
		}
		b, err := structure.MarshalRaw(fr)
		if err != nil {
			return err
		}
		out.SetFinish("finishReason", b)
		if its := v.Get("usage.iterations"); its.Exists() && its.Type != gjson.Null {
			d.iterations = its
		}
		if dl.Get("stop_sequence").Exists() {
			d.stopSequence = nullable(dl.Get("stop_sequence"))
		}
		if sd, ok := stopDetails(dl.Get("stop_details")); ok {
			d.stopDetails = sd
		}
		if cm := containerMeta(dl.Get("container"), true); cm != nil {
			d.container = cm
		}
		if cm := v.Get("context_management"); cm.IsObject() {
			d.contextManagement = contextManagement(cm)
		}
		if it := v.Get("input_transformations"); it.IsArray() {
			d.inputTransformations = it
		}
		if s := dl.Get("safeguard_results"); s.IsArray() {
			d.safeguardResults = s
		}
		d.rawUsage = mergeUsage(d.rawUsage, v.Get("usage"))
	case "message_stop":
		d.messageOpen, d.messageStopped, d.activeID = false, true, gjson.Result{}
		var usage any = nil
		if d.rawUsage != nil {
			usage = d.rawUsage
		}
		md := structure.Object{{Key: "usage", Value: usage}, {Key: "stopSequence", Value: d.stopSequence}}
		if d.stopDetails != nil {
			md = append(md, structure.Field{Key: "stopDetails", Value: d.stopDetails})
		}
		if d.inputTransformations.IsArray() {
			md = append(md, structure.Field{Key: "inputTransformations", Value: inputTransformations(d.inputTransformations)})
		}
		if d.safeguardResults.IsArray() {
			md = append(md, structure.Field{Key: "safeguardResults", Value: safeguardResults(d.safeguardResults)})
		}
		md = append(md, structure.Field{Key: "iterations", Value: iterations(d.iterations)}, structure.Field{Key: "container", Value: d.container}, structure.Field{Key: "contextManagement", Value: d.contextManagement})
		fin := event(v4.LanguageModelStreamPartTypeFinish)
		fin.FinishReason = &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedOther}
		fin.LanguageModelStreamPart.Usage = &v4.LanguageModelUsage{}
		fin.ProviderMetadata = meta(md)
		emit(raw(fin))
	case "error":
		d.terminalError = true
		ev := event(v4.LanguageModelStreamPartTypeError)
		ev.Error = json.RawMessage(v.Get("error").Raw)
		emit(raw(ev))
	}
	return nil
}

func (d *eventDecoder) blockStart(idx int64, cb gjson.Result, emit func(...*composite.StreamEvent)) {
	id := itoa(idx)
	t := cb.Get("type").String()
	if t == "fallback" {
		ev := event(v4.LanguageModelStreamPartTypeCustom)
		ev.Kind = structure.Ptr("anthropic.fallback")
		ev.ProviderMetadata = meta(fallbackMeta(cb))
		emit(ev)
		return
	}
	switch t {
	case "text":
		d.blocks[idx] = &streamBlock{kind: "text", blockType: t}
		emit(withID(event(v4.LanguageModelStreamPartTypeTextStart), id))

		if s := cb.Get("text").String(); s != "" {
			dl := withID(event(v4.LanguageModelStreamPartTypeTextDelta), id)
			dl.Delta = structure.Ptr(s)
			emit(dl)
		}
	case "thinking":
		d.blocks[idx] = &streamBlock{kind: "reasoning", blockType: t}
		emit(withID(event(v4.LanguageModelStreamPartTypeReasoningStart), id))
		if s := cb.Get("thinking").String(); s != "" {
			dl := withID(event(v4.LanguageModelStreamPartTypeReasoningDelta), id)
			dl.Delta = structure.Ptr(s)
			emit(dl)
		}
	case "redacted_thinking":
		d.blocks[idx] = &streamBlock{kind: "reasoning", blockType: t}
		ev := withID(event(v4.LanguageModelStreamPartTypeReasoningStart), id)
		if d.claudeSigner {
			ev.ProviderMetadata = meta(structure.Object{{Key: "redactedData", Value: cb.Get("data")}})
		}
		emit(ev)
	case "compaction":
		d.blocks[idx] = &streamBlock{kind: "text", blockType: t}
		ev := withID(event(v4.LanguageModelStreamPartTypeTextStart), id)
		ev.ProviderMetadata = meta(structure.Object{{Key: "type", Value: "compaction"}, {Key: "signature", Value: nonNull(cb.Get("signature"))}})
		emit(ev)
		if s := cb.Get("signature"); s.Exists() && s.Type != gjson.Null && cb.Get("content").String() != "" {
			dl := withID(event(v4.LanguageModelStreamPartTypeTextDelta), id)
			dl.Delta = structure.Ptr(cb.Get("content").String())
			emit(dl)
		}
	case "tool_use":
		callID, name := cb.Get("id").String(), cb.Get("name").String()
		in := cb.Get("input")
		initial := ""
		if in.IsObject() && len(in.Map()) > 0 {
			initial = stringify(in)
		}
		b := &streamBlock{kind: "tool-call", blockType: t, toolCallID: callID, toolName: name, input: initial, firstDelta: initial == "", whole: initial != ""}
		if ci, ok := callerInfo(cb.Get("caller")); ok {
			b.caller = ci
		}
		if ts := cb.Get("toolset_name"); ts.Type == gjson.String {
			b.toolName, b.toolsetName, b.toolsetMember, b.firstDelta = ts.Str, ts.Str, name, true
		}
		d.blocks[idx] = b
		start := withID(event(v4.LanguageModelStreamPartTypeToolInputStart), callID)
		start.ToolName = structure.Ptr(b.toolName)
		emit(start)
	case "server_tool_use":
		callID, name := cb.Get("id").String(), cb.Get("name").String()
		b := &streamBlock{kind: "tool-call", blockType: t, toolCallID: callID, providerExecuted: true, firstDelta: true, providerToolName: name, native: cb}
		if ci, ok := callerInfo(cb.Get("caller")); ok {
			b.caller = ci
		}
		switch name {
		case "web_fetch", "web_search", "code_execution", "text_editor_code_execution", "bash_code_execution":
			b.providerToolName = name
			switch name {
			case "text_editor_code_execution", "bash_code_execution":
				b.providerToolName, b.providerToolInputType = "code_execution", name
			case "code_execution":
				b.providerToolInputType = "programmatic-tool-call"
			}
			if in := cb.Get("input"); in.IsObject() && len(in.Map()) > 0 {
				b.input, b.firstDelta, b.whole = stringify(in), false, true
			}
		case "tool_search_tool_regex", "tool_search_tool_bm25":
			d.serverToolCalls[callID] = name
		case "advisor":
			b.input = "{}"
		default:
			return
		}
		b.toolName = b.providerToolName
		d.blocks[idx] = b
		start := withID(event(v4.LanguageModelStreamPartTypeToolInputStart), callID)
		start.ToolName, start.ProviderExecuted = structure.Ptr(b.toolName), structure.Ptr(true)
		emit(start)
	case "web_fetch_tool_result":
		c := cb.Get("content")
		switch c.Get("type").String() {
		case "web_fetch_result":
			title := c.Get("content.title").String()
			if c.Get("content.title").Type != gjson.String {
				title = c.Get("url").String()
			}
			d.docs = append(d.docs, citationDocument{title: title, mediaType: c.Get("content.source.media_type").String()})
			ev := streamResult(cb.Get("tool_use_id").String(), "web_fetch", webFetchResult(c), false, cb)
			ev.ProviderMetadata = callerMeta(cb.Get("caller"))
			emit(ev)
		case "web_fetch_tool_result_error":
			ev := streamResult(cb.Get("tool_use_id").String(), "web_fetch", structure.Object{{Key: "type", Value: "web_fetch_tool_result_error"}, {Key: "errorCode", Value: c.Get("error_code")}}, true, cb)
			ev.ProviderMetadata = callerMeta(cb.Get("caller"))
			emit(ev)
		}
	case "web_search_tool_result":
		c := cb.Get("content")
		if c.IsArray() {
			ev := streamResult(cb.Get("tool_use_id").String(), "web_search", webSearchResults(c), false, cb)
			ev.ProviderMetadata = callerMeta(cb.Get("caller"))
			emit(ev)
			for _, r := range c.Array() {
				emit(streamSource(webSearchSource(r)))
			}
			return
		}
		ev := streamResult(cb.Get("tool_use_id").String(), "web_search", structure.Object{{Key: "type", Value: "web_search_tool_result_error"}, {Key: "errorCode", Value: c.Get("error_code")}}, true, cb)
		ev.ProviderMetadata = callerMeta(cb.Get("caller"))
		emit(ev)
	case "code_execution_tool_result":
		if res, isErr := codeExecutionResult(cb.Get("content")); res != nil {
			emit(streamResult(cb.Get("tool_use_id").String(), "code_execution", res, isErr, cb))
		}
	case "bash_code_execution_tool_result", "text_editor_code_execution_tool_result":
		emit(streamResult(cb.Get("tool_use_id").String(), "code_execution", codeExecution20250825Result(cb.Get("content")), false, cb))
	case "tool_search_tool_result":
		name := d.serverToolCalls[cb.Get("tool_use_id").String()]
		if name == "" {
			name = "tool_search_tool_regex"
		}
		res, isErr := toolSearchResult(cb.Get("content"))
		emit(streamResult(cb.Get("tool_use_id").String(), name, res, isErr, cb))
	case "advisor_tool_result":
		res, isErr := advisorResult(cb.Get("content"))
		emit(streamResult(cb.Get("tool_use_id").String(), "advisor", res, isErr, cb))
	case "mcp_tool_use":
		callID := cb.Get("id").String()
		call := event(v4.LanguageModelStreamPartTypeToolCall)
		call.ToolCallID, call.ToolName, call.Input = structure.Ptr(callID), structure.Ptr(cb.Get("name").String()), structure.Ptr(stringify(jsInput(cb.Get("input"))))
		call.ProviderExecuted, call.Dynamic = structure.Ptr(true), structure.Ptr(true)
		call.ProviderMetadata = meta(structure.Object{{Key: "type", Value: "mcp-tool-use"}, {Key: "serverName", Value: cb.Get("server_name")}})
		x := nativeCall(cb, cb.Get("name").String())
		x.ServerToolCall.Kind = ext.ServerToolCallKindMcp
		call.Ext = &composite.StreamExt{ServerToolCall: x.ServerToolCall}
		d.mcpCalls[callID] = call
		emit(call)
	case "mcp_tool_result":
		call := d.mcpCalls[cb.Get("tool_use_id").String()]
		ev := streamResult(cb.Get("tool_use_id").String(), "", mcpContent(cb.Get("content")), false, cb)
		ev.IsError = structure.Ptr(cb.Get("is_error").Bool())
		ev.Dynamic = structure.Ptr(true)
		if call != nil {
			ev.ToolName, ev.ProviderMetadata = call.ToolName, call.ProviderMetadata
		}
		emit(ev)
	}
}

func (d *eventDecoder) blockStop(idx int64, b *streamBlock, emit func(...*composite.StreamEvent)) {
	id := itoa(idx)
	switch b.kind {
	case "text":
		ev := withID(event(v4.LanguageModelStreamPartTypeTextEnd), id)
		if len(b.citations) > 0 {
			ev.ProviderMetadata = meta(structure.Object{{Key: "citations", Value: b.citations}})
		}
		emit(ev)
	case "reasoning":
		emit(withID(event(v4.LanguageModelStreamPartTypeReasoningEnd), id))
	case "tool-call":
		if b.toolsetName != "" {
			input := gjson.Parse("{}")
			if b.input != "" {
				input = gjson.Parse(b.input)
			}
			if b.input == "" || gjson.Valid(b.input) {
				b.input = stringify(toolsetMemberInput(b.toolsetMember, input))
			}
			dl := withID(event(v4.LanguageModelStreamPartTypeToolInputDelta), b.toolCallID)
			dl.Delta = structure.Ptr(b.input)
			emit(dl)
		}
		emit(withID(event(v4.LanguageModelStreamPartTypeToolInputEnd), b.toolCallID))
		input := b.input
		if input == "" {
			input = "{}"
		}
		if b.providerToolInputType != "" && gjson.Valid(input) {
			if p := gjson.Parse(input); p.IsObject() && !p.Get("type").Exists() &&
				(b.providerToolInputType != "programmatic-tool-call" || p.Get("code").Exists()) {
				input = stringify(withType(b.providerToolInputType, p))
			}
		}
		call := event(v4.LanguageModelStreamPartTypeToolCall)
		call.ToolCallID, call.ToolName, call.Input = structure.Ptr(b.toolCallID), structure.Ptr(b.toolName), structure.Ptr(input)
		if b.providerExecuted {
			call.ProviderExecuted = structure.Ptr(true)
			x := nativeCall(b.native, b.toolName)
			if p := gjson.Parse(input); gjson.Valid(input) && p.IsObject() {
				x.ServerToolCall.Input = json.RawMessage(p.Raw)
			}
			call.Ext = &composite.StreamExt{ServerToolCall: x.ServerToolCall}
		}
		if b.caller != nil || b.toolsetName != "" {
			fields := structure.Object{}
			if b.toolsetName != "" {
				fields = append(fields, structure.Field{Key: "toolsetName", Value: b.toolsetName})
			}
			if b.caller != nil {
				fields = append(fields, structure.Field{Key: "caller", Value: b.caller})
			}
			call.ProviderMetadata = meta(fields)
		}
		emit(call)
	}
}

// Close releases resources associated with the receiver.
func (d *eventDecoder) Close(out *structure.StreamDecodeOutput) error {
	if !d.invalidSequence && !d.terminalError && !d.messageStopped && (d.messageOpen || len(d.blocks) > 0) {
		d.terminalError = true
		ev := event(v4.LanguageModelStreamPartTypeError)
		ev.Error = rawJSON(structure.Object{{Key: "message", Value: "upstream Anthropic stream ended before message_stop"}})
		out.Events = append(out.Events, ev)
	}
	return nil
}
