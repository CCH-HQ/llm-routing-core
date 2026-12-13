// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package xairesponses

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/openai_responses"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var webSearchSubTools = map[string]bool{"web_search": true, "web_search_with_snippets": true, "browse_page": true}
var xSearchSubTools = map[string]bool{"x_user_search": true, "x_keyword_search": true, "x_semantic_search": true, "x_thread_fetch": true}

var hostedTypes = map[string]bool{
	"web_search_call": true, "x_search_call": true, "code_interpreter_call": true, "code_execution_call": true,
	"view_image_call": true, "view_x_video_call": true, "custom_tool_call": true, "mcp_call": true,
}

func meta(fields structure.Object) map[string]json.RawMessage {
	return map[string]json.RawMessage{namespace: json.RawMessage(stringify(fields))}
}

func rawJSON(v any) json.RawMessage { return json.RawMessage(stringify(v)) }

func hostedToolName(item gjson.Result) string {
	name, typ := item.Get("name").String(), item.Get("type").String()
	switch {
	case webSearchSubTools[name] || typ == "web_search_call":
		return "web_search"
	case xSearchSubTools[name] || typ == "x_search_call":
		return "x_search"
	case name == "code_execution" || typ == "code_interpreter_call" || typ == "code_execution_call":
		return "code_execution"
	case typ == "mcp_call":
		if name != "" {
			return name
		}
		return "mcp"
	}
	return name
}

func hostedInput(item gjson.Result) string {
	if item.Get("type").String() == "custom_tool_call" {
		return item.Get("input").String()
	}
	return item.Get("arguments").String()
}

func hostedExt(item gjson.Result, name string) *ext.ServerToolCall {
	kind := ext.ServerToolCallKindOther
	switch name {
	case "web_search":
		kind = ext.ServerToolCallKindWebSearch
	case "code_execution":
		kind = ext.ServerToolCallKindCodeExecution
	}
	if item.Get("type").String() == "mcp_call" {
		kind = ext.ServerToolCallKindMcp
	}
	return &ext.ServerToolCall{ID: item.Get("id").String(), Name: structure.Ptr(name), Kind: kind, ExecutedBy: ext.ServerToolCallExecutedByUpstream, Native: json.RawMessage(item.Raw)}
}

func mapWebSearchAction(a gjson.Result) structure.Object {
	t := a.Get("type").String()
	if !a.IsObject() || (t != "search" && t != "open_page" && t != "find_in_page") {
		return structure.Object{}
	}
	var sources []structure.Object
	for _, s := range a.Get("sources").Array() {
		if s.Get("type").String() == "url" && s.Get("url").Type == gjson.String {
			sources = append(sources, structure.Object{{Key: "type", Value: "url"}, {Key: "url", Value: s.Get("url")}})
		}
	}
	nn := func(v gjson.Result) any {
		if !v.Exists() || v.Type == gjson.Null {
			return structure.Omit
		}
		return v
	}
	present := func(v gjson.Result) any {
		if !v.Exists() {
			return structure.Omit
		}
		return v
	}
	var out structure.Object
	switch t {
	case "search":
		out = structure.Object{{Key: "action", Value: structure.Object{{Key: "type", Value: "search"}, {Key: "query", Value: nn(a.Get("query"))}, {Key: "queries", Value: nn(a.Get("queries"))}}}}
	case "open_page":
		out = structure.Object{{Key: "action", Value: structure.Object{{Key: "type", Value: "openPage"}, {Key: "url", Value: present(a.Get("url"))}}}}
	case "find_in_page":
		out = structure.Object{{Key: "action", Value: structure.Object{{Key: "type", Value: "findInPage"}, {Key: "url", Value: present(a.Get("url"))}, {Key: "pattern", Value: present(a.Get("pattern"))}}}}
	}
	if len(sources) > 0 {
		out = append(out, structure.Field{Key: "sources", Value: sources})
	}
	return out
}

func fileSearchResult(item gjson.Result) structure.Object {
	var queries any = []any{}
	if q := item.Get("queries"); q.Exists() && q.Type != gjson.Null {
		queries = q
	}
	var results any = nil
	if r := item.Get("results"); r.IsArray() {
		list := []structure.Object{}
		for _, x := range r.Array() {
			list = append(list, structure.Object{{Key: "fileId", Value: x.Get("file_id")}, {Key: "filename", Value: x.Get("filename")}, {Key: "score", Value: x.Get("score")}, {Key: "text", Value: x.Get("text")}})
		}
		results = list
	}
	return structure.Object{{Key: "queries", Value: queries}, {Key: "results", Value: results}}
}

func imageResult(item gjson.Result) (any, bool) {
	if r := item.Get("result"); r.Exists() && r.Type != gjson.Null {
		o := structure.Object{{Key: "result", Value: r}}
		if p := item.Get("prompt"); p.Exists() && p.Type != gjson.Null {
			o = append(o, structure.Field{Key: "prompt", Value: p})
		}
		return o, false
	}
	return fmt.Sprintf("Image generation failed (status: %s).", item.Get("status").String()), true
}

func urlSource(a gjson.Result) *v4.LanguageModelContent {
	title := a.Get("title").String()
	if a.Get("title").Type != gjson.String {
		title = a.Get("url").String()
	}
	return &v4.LanguageModelContent{
		Type: v4.LanguageModelContentTypeSource, SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeURL), ID: structure.Ptr(structure.GenerateID()),
		URL: structure.Ptr(a.Get("url").String()), Title: structure.Ptr(title),
	}
}

func xaiAnnotationCitation(a gjson.Result) ext.Citation {
	c := ext.Citation{
		Native: json.RawMessage(a.Raw),
		URL:    structure.Ptr(a.Get("url").String()),
	}
	if a.Get("title").Type == gjson.String {
		c.Title = structure.Ptr(a.Get("title").Str)
	}
	if s, e := a.Get("start_index"), a.Get("end_index"); s.Type == gjson.Number && e.Type == gjson.Number {
		c.Location = &ext.CitationLocation{Type: ext.CitationLocationTypeURLCitation, StartIndex: structure.Ptr(s.Int()), EndIndex: structure.Ptr(e.Int())}
	} else {
		c.Location = &ext.CitationLocation{Type: ext.CitationLocationTypeURLCitation}
	}
	return c
}

// DecodeOutput decodes output from wire format.
func DecodeOutput(x *structure.Exchange) error {
	content := []composite.Content{}
	add := func(c v4.LanguageModelContent, xe *composite.PartExt) {
		content = append(content, composite.Content{LanguageModelContent: c, Ext: xe})
	}
	for _, part := range x.Wire.Get("output").Array() {
		typ, id := part.Get("type").String(), part.Get("id").String()
		ident := &composite.PartExt{ItemIdentity: &ext.ItemIdentity{ItemID: id, ItemType: structure.Ptr(typ)}}
		switch {
		case typ == "file_search_call":
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr("file_search"), Input: structure.Ptr(""), ProviderExecuted: structure.Ptr(true)}, &composite.PartExt{ServerToolCall: hostedExt(part, "file_search")})
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr("file_search"), Result: rawJSON(fileSearchResult(part))}, ident)
		case typ == "image_generation_call":
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr("image_generation"), Input: structure.Ptr("{}"), ProviderExecuted: structure.Ptr(true)}, &composite.PartExt{ServerToolCall: hostedExt(part, "image_generation")})
			res, isErr := imageResult(part)
			r := v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr("image_generation"), Result: rawJSON(res)}
			if isErr {
				r.IsError = structure.Ptr(true)
			}
			add(r, ident)
		case hostedTypes[typ]:
			name := hostedToolName(part)
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr(name), Input: structure.Ptr(hostedInput(part)), ProviderExecuted: structure.Ptr(true)}, &composite.PartExt{ServerToolCall: hostedExt(part, name)})
			if typ == "web_search_call" {
				add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr(name), Result: rawJSON(mapWebSearchAction(part.Get("action")))}, ident)
			}
		case typ == "message":
			for _, c := range part.Get("content").Array() {
				var cits []ext.Citation
				for _, a := range c.Get("annotations").Array() {
					if a.Get("type").String() == "url_citation" && a.Get("url").Exists() {
						cits = append(cits, xaiAnnotationCitation(a))
					}
				}
				if t := c.Get("text").String(); t != "" {
					pe := ident
					if len(cits) > 0 {
						pe = &composite.PartExt{Citation: cits, ItemIdentity: ident.ItemIdentity}
					}
					add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeText, Text: structure.Ptr(t)}, pe)
				}
				for _, a := range c.Get("annotations").Array() {
					if a.Get("type").String() == "url_citation" && a.Get("url").Exists() {
						add(*urlSource(a), nil)
					}
				}
			}
		case typ == "function_call":
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(part.Get("call_id").String()), ToolName: structure.Ptr(part.Get("name").String()), Input: structure.Ptr(part.Get("arguments").String())}, ident)
		case typ == "reasoning":
			text := reasoningText(part)
			enc := part.Get("encrypted_content").String()
			if text == "" && enc == "" {
				continue
			}
			c := v4.LanguageModelContent{Type: v4.LanguageModelContentTypeReasoning, Text: structure.Ptr(text)}
			if enc != "" || id != "" {
				fields := structure.Object{}
				if enc != "" {
					fields = append(fields, structure.Field{Key: "reasoningEncryptedContent", Value: enc})
				}
				if id != "" {
					fields = append(fields, structure.Field{Key: "itemId", Value: id})
				}
				c.ProviderMetadata = meta(fields)
			}
			add(c, ident)
		}
	}
	if err := decodeIncompleteFinishReason(x); err != nil {
		return err
	}
	return x.Canonical.SetRaw("content", rawJSON(content))
}

func decodeIncompleteFinishReason(x *structure.Exchange) error {
	if x.Wire.Get("status").String() != "incomplete" {
		return nil
	}
	reason := x.Wire.Get("incomplete_details.reason").String()
	if reason == "" {
		return nil
	}
	return x.Canonical.Set("finishReason", v4.LanguageModelFinishReason{Unified: MapFinishReason(reason), Raw: structure.Ptr(reason)})
}

func providerMetadataFields(r gjson.Result) structure.Object {
	var out structure.Object
	for _, p := range [][2]string{{"usage.cost_in_usd_ticks", "costInUsdTicks"}, {"service_tier", "serviceTier"}, {"prompt_cache_key", "promptCacheKey"}, {"safety_identifier", "safetyIdentifier"}} {
		if v := r.Get(p[0]); v.Exists() && v.Type != gjson.Null {
			out = append(out, structure.Field{Key: p[1], Value: v})
		}
	}
	return out
}

// DecodeProviderMetadata decodes provider metadata from wire format.
func DecodeProviderMetadata(x *structure.Exchange) error {
	fields := providerMetadataFields(gjson.ParseBytes(x.Wire.Body))
	if len(fields) == 0 {
		return nil
	}
	return x.Canonical.SetRaw("providerMetadata."+namespace, []byte(stringify(fields)))
}

// EncodeProviderMetadata encodes provider metadata into wire format.
func EncodeProviderMetadata(x *structure.Exchange) error {
	if st := x.Canonical.Get("providerMetadata." + namespace + ".serviceTier"); st.Exists() {
		return x.Wire.Set("service_tier", st.String())
	}
	return nil
}

func event(t v4.LanguageModelStreamPartType) *composite.StreamEvent {
	return &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: t}}
}

func withID(ev *composite.StreamEvent, id string) *composite.StreamEvent {
	ev.ID = structure.Ptr(id)
	return ev
}

type ongoingCall struct {
	item *openairesponses.OutputItem
	args strings.Builder
}

// eventDecoder 对应 doStream 的 TransformStream。文本块在 flush 时统一结束;finish 的 providerMetadata 取
// response.done / completed / incomplete 里的计费与缓存键字段。
type eventDecoder struct {
	metadataDone bool
	textBlocks   []string
	textSeen     map[string]bool
	seenTools    map[string]bool
	// ongoing 是进行中的函数调用(output_index → 发出记录与累计参数)
	ongoing         map[int64]*ongoingCall
	activeReasoning map[string]bool
	reasoningOrder  []string
	finishMeta      structure.Object
	streamError     bool
	incomplete      bool
	// ended 表示上游给出了终止事件(openairesponses.TerminalEvent)。流结束时还没有它,这条流是被截断的
	// (Close 给 finish 标 Interrupted)。
	ended bool

	seenItems     map[string]bool
	seenCitations map[string]bool
	items         *openairesponses.OutputItems
}

func newEventDecoder(structure.Call) structure.StreamDecoder {
	return &eventDecoder{
		textSeen: map[string]bool{}, seenTools: map[string]bool{}, ongoing: map[int64]*ongoingCall{}, activeReasoning: map[string]bool{},
		seenItems: map[string]bool{}, seenCitations: map[string]bool{}, items: openairesponses.NewOutputItems(),
	}
}

func (d *eventDecoder) emitCitation(itemID string, a gjson.Result, emit func(...*composite.StreamEvent)) {
	if a.Get("type").String() != "url_citation" || !a.Get("url").Exists() {
		return
	}
	key := itemID + "\x00" + a.Get("url").String() + "\x00" + a.Get("start_index").Raw + "\x00" + a.Get("end_index").Raw
	if d.seenCitations[key] {
		return
	}
	d.seenCitations[key] = true
	emit(streamAnnotationSource(a))
}

func tracksContent(typ string) bool {
	return typ == "message" || typ == "reasoning" || typ == "function_call"
}

func reasoningText(item gjson.Result) string {
	parts := item.Get("summary").Array()
	if len(parts) == 0 {
		parts = item.Get("content").Array()
	}
	var text string
	for _, p := range parts {
		text += p.Get("text").String()
	}
	return text
}

func itemContent(item gjson.Result, d *openairesponses.Digest) {
	switch item.Get("type").String() {
	case "message":
		item.Get("content").ForEach(func(_, c gjson.Result) bool {
			d.Add(c.Get("text").String())
			return true
		})
	case "reasoning":
		d.Add(reasoningText(item))
	case "function_call":
		d.Add(item.Get("arguments").String())
	}
}

func (d *eventDecoder) finishOutput(output []gjson.Result, emit func(...*composite.StreamEvent)) {
	if len(output) == 0 {
		return
	}
	matched := d.items.Match(output, tracksContent, itemContent)
	for i, item := range output {
		switch it := matched[i]; {
		case it != nil:
			if it.Unfinished(item, itemContent) {
				d.item(item, true, it.Index, emit)
			}
		case tracksContent(item.Get("type").String()) || !d.seenItems[item.Get("id").String()]:
			d.item(item, false, int64(-1-i), emit)
			d.item(item, true, int64(-1-i), emit)
		}
	}
}

func (d *eventDecoder) textBlock(id string, emit func(...*composite.StreamEvent)) {
	if d.textSeen[id] {
		return
	}
	d.textSeen[id] = true
	d.textBlocks = append(d.textBlocks, id)
	emit(withID(event(v4.LanguageModelStreamPartTypeTextStart), id))
}

func (d *eventDecoder) reasoningStart(itemID string, emit func(...*composite.StreamEvent)) {
	if d.activeReasoning[itemID] {
		return
	}
	d.activeReasoning[itemID] = true
	d.reasoningOrder = append(d.reasoningOrder, itemID)
	ev := withID(event(v4.LanguageModelStreamPartTypeReasoningStart), "reasoning-"+itemID)
	ev.ProviderMetadata = meta(structure.Object{{Key: "itemId", Value: itemID}})
	emit(ev)
}

func hostedCall(id, name, input string, item gjson.Result, emit func(...*composite.StreamEvent)) {
	start := withID(event(v4.LanguageModelStreamPartTypeToolInputStart), id)
	start.ToolName = structure.Ptr(name)
	dl := withID(event(v4.LanguageModelStreamPartTypeToolInputDelta), id)
	dl.Delta = structure.Ptr(input)
	call := event(v4.LanguageModelStreamPartTypeToolCall)
	call.ToolCallID, call.ToolName, call.Input, call.ProviderExecuted = structure.Ptr(id), structure.Ptr(name), structure.Ptr(input), structure.Ptr(true)

	sc := &ext.ServerToolCall{ID: id, Name: structure.Ptr(name), Kind: ext.ServerToolCallKindOther, ExecutedBy: ext.ServerToolCallExecutedByUpstream}
	if item.Exists() {
		sc = hostedExt(item, name)
	}
	start.Ext = &composite.StreamExt{ServerToolCall: sc}
	call.Ext = &composite.StreamExt{ServerToolCall: sc}
	emit(start, dl, withID(event(v4.LanguageModelStreamPartTypeToolInputEnd), id), call)
}

func toolResult(id, name string, res any, isErr bool) *composite.StreamEvent {
	ev := event(v4.LanguageModelStreamPartTypeToolResult)
	ev.ToolCallID, ev.ToolName, ev.Result = structure.Ptr(id), structure.Ptr(name), rawJSON(res)
	if isErr {
		ev.IsError = structure.Ptr(true)
	}
	return ev
}

func (d *eventDecoder) DecodeFrame(f structure.Frame, out *structure.StreamDecodeOutput) error {
	if len(f.Data) == 0 || string(f.Data) == "[DONE]" {
		return nil
	}
	emit := func(evs ...*composite.StreamEvent) { out.Events = append(out.Events, evs...) }
	if !gjson.ValidBytes(f.Data) {
		d.streamError = true
		d.closeOpenItems(emit)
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
	if openairesponses.TerminalEvent(typ) {
		d.ended = true
	}
	itemID := v.Get("item_id").String()
	switch typ {
	case "response.created", "response.in_progress":
		if d.metadataDone {
			return nil
		}
		d.metadataDone = true
		r := v.Get("response")
		ev := event(v4.LanguageModelStreamPartTypeResponseMetadata)
		ev.ID, ev.ModelID = optString(r.Get("id")), optString(r.Get("model"))
		c := r.Get("created")
		if !c.Exists() || c.Type == gjson.Null {
			c = r.Get("created_at")
		}
		if ts, ok := structure.UnixTimestamp(c); ok {
			ev.Timestamp = &ts
		}
		emit(ev)
	case "response.reasoning_summary_part.added":
		d.reasoningStart(itemID, emit)
	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
		d.reasoningStart(itemID, emit)
		ev := withID(event(v4.LanguageModelStreamPartTypeReasoningDelta), "reasoning-"+itemID)
		ev.Delta = structure.Ptr(v.Get("delta").String())
		ev.ProviderMetadata = meta(structure.Object{{Key: "itemId", Value: itemID}})
		d.items.Ensure("reasoning", itemID, v.Get("output_index").Int()).Write(*ev.Delta)
		emit(ev)
	case "response.output_text.delta":
		id := "text-" + itemID
		d.textBlock(id, emit)
		ev := withID(event(v4.LanguageModelStreamPartTypeTextDelta), id)
		ev.Delta = structure.Ptr(v.Get("delta").String())
		d.items.Ensure("message", itemID, v.Get("output_index").Int()).Write(*ev.Delta)
		emit(ev)
	case "response.output_text.done":
		for _, a := range v.Get("annotations").Array() {
			d.emitCitation(itemID, a, emit)
		}
	case "response.output_text.annotation.added":
		d.emitCitation(itemID, v.Get("annotation"), emit)
	case "response.done", "response.completed", "response.incomplete":
		if typ == "response.incomplete" || v.Get("response.status").String() == "incomplete" {
			d.incomplete = true
		}
		d.finishMeta = providerMetadataFields(v.Get("response"))
		d.finishOutput(v.Get("response.output").Array(), emit)
	case "response.failed":
		d.incomplete = true
		if e := v.Get("response.error"); !d.streamError && e.Exists() && e.Type != gjson.Null {
			d.streamError = true
			d.closeOpenItems(emit)
			ev := event(v4.LanguageModelStreamPartTypeError)
			ev.Error = json.RawMessage(e.Raw)
			emit(ev)
		}
	case "error":
		d.streamError = true
		d.closeOpenItems(emit)
		ev := event(v4.LanguageModelStreamPartTypeError)
		ev.Error = json.RawMessage(v.Raw)
		emit(ev)
	case "response.function_call_arguments.delta":
		if oc := d.ongoing[v.Get("output_index").Int()]; oc != nil {
			dl := withID(event(v4.LanguageModelStreamPartTypeToolInputDelta), oc.item.CallID)
			dl.Delta = structure.Ptr(v.Get("delta").String())
			oc.args.WriteString(*dl.Delta)
			oc.item.Write(*dl.Delta)
			emit(dl)
		}
	case "response.image_generation_call.in_progress", "response.image_generation_call.generating", "response.image_generation_call.completed":
		if !d.seenTools[itemID] {
			d.seenTools[itemID] = true
			hostedCall(itemID, "image_generation", "{}", gjson.Result{}, emit)
		}
	case "response.output_item.added", "response.output_item.done":
		d.item(v.Get("item"), typ == "response.output_item.done", v.Get("output_index").Int(), emit)
	}
	return nil
}

func (d *eventDecoder) item(part gjson.Result, done bool, index int64, emit func(...*composite.StreamEvent)) {
	typ, id := part.Get("type").String(), part.Get("id").String()
	d.seenItems[id] = true
	switch {
	case typ == "reasoning":
		if !done {
			return
		}
		rec := d.items.Ensure("reasoning", id, index)
		blockID := "reasoning-" + id
		if !d.activeReasoning[id] {
			start := withID(event(v4.LanguageModelStreamPartTypeReasoningStart), blockID)
			fields := structure.Object{}
			if id != "" {
				fields = append(fields, structure.Field{Key: "itemId", Value: id})
			}
			start.ProviderMetadata = meta(fields)
			emit(start)
		}
		if !rec.Wrote {

			if t := reasoningText(part); t != "" {
				dl := withID(event(v4.LanguageModelStreamPartTypeReasoningDelta), blockID)
				dl.Delta = structure.Ptr(t)
				dl.ProviderMetadata = meta(structure.Object{{Key: "itemId", Value: id}})
				emit(dl)
				rec.Write(t)
			}
		}
		rec.Done = true
		fields := structure.Object{}
		if enc := part.Get("encrypted_content").String(); enc != "" {
			fields = append(fields, structure.Field{Key: "reasoningEncryptedContent", Value: enc})
		}
		if id != "" {
			fields = append(fields, structure.Field{Key: "itemId", Value: id})
		}
		end := withID(event(v4.LanguageModelStreamPartTypeReasoningEnd), blockID)
		end.ProviderMetadata = meta(fields)
		emit(end)
		delete(d.activeReasoning, id)
	case typ == "file_search_call":
		if !d.seenTools[id] {
			d.seenTools[id] = true
			hostedCall(id, "file_search", "", part, emit)
		}
		if done {
			emit(toolResult(id, "file_search", fileSearchResult(part), false))
		}
	case typ == "image_generation_call":
		if !d.seenTools[id] {
			d.seenTools[id] = true
			hostedCall(id, "image_generation", "{}", part, emit)
		}
		if done {
			res, isErr := imageResult(part)
			emit(toolResult(id, "image_generation", res, isErr))
		}
	case hostedTypes[typ]:
		name := hostedToolName(part)
		shouldEmit := !d.seenTools[id]
		if typ == "custom_tool_call" {
			shouldEmit = done
		}
		if shouldEmit && !d.seenTools[id] {
			d.seenTools[id] = true
			hostedCall(id, name, hostedInput(part), part, emit)
		}
		if done {
			var res any = structure.Object{}
			if typ == "web_search_call" {
				res = mapWebSearchAction(part.Get("action"))
			}
			emit(toolResult(id, name, res, false))
		}
	case typ == "message":

		rec := d.items.Ensure("message", id, index)
		fill := !rec.Wrote
		rec.Done = rec.Done || done
		for _, c := range part.Get("content").Array() {
			if t := c.Get("text").String(); t != "" && fill {
				blockID := "text-" + id
				d.textBlock(blockID, emit)
				dl := withID(event(v4.LanguageModelStreamPartTypeTextDelta), blockID)
				dl.Delta = structure.Ptr(t)
				emit(dl)
				rec.Write(t)
			}
			for _, a := range c.Get("annotations").Array() {
				d.emitCitation(id, a, emit)
			}
		}
	case typ == "function_call":
		callID, name := part.Get("call_id").String(), part.Get("name").String()
		if !done {
			d.ongoing[index] = &ongoingCall{item: d.items.TrackCall("function_call", part, index)}
			start := withID(event(v4.LanguageModelStreamPartTypeToolInputStart), callID)
			start.ToolName = structure.Ptr(name)
			emit(start)
			return
		}
		var rec *openairesponses.OutputItem
		var streamedArgs string
		if oc := d.ongoing[index]; oc != nil {
			rec = oc.item
			streamedArgs = oc.args.String()
		}
		if rec == nil {
			rec = d.items.TrackCall("function_call", part, index)
		}
		delete(d.ongoing, index)
		args := part.Get("arguments").String()
		if args == "" && streamedArgs != "" {
			args = streamedArgs
		}
		if !rec.Wrote {
			rec.Write(args)
		}
		rec.Done = true
		call := event(v4.LanguageModelStreamPartTypeToolCall)
		call.ToolCallID, call.ToolName, call.Input = structure.Ptr(callID), structure.Ptr(name), structure.Ptr(args)
		status := part.Get("status").String()
		call.Interrupted = openairesponses.IsIncompleteItemStatus(status) || (d.incomplete && status == "in_progress") || !structure.CompleteArguments(args)
		emit(withID(event(v4.LanguageModelStreamPartTypeToolInputEnd), callID), call)
	}
}

func streamAnnotationSource(a gjson.Result) *composite.StreamEvent {
	c := urlSource(a)
	ev := event(v4.LanguageModelStreamPartTypeSource)
	ev.SourceType = (*v4.LanguageModelStreamPartSourceType)(c.SourceType)
	ev.ID, ev.URL, ev.Title = c.ID, c.URL, c.Title
	ev.Ext = &composite.StreamExt{Citation: []ext.Citation{xaiAnnotationCitation(a)}}
	return ev
}

func optString(v gjson.Result) *string {
	if !v.Exists() || v.Type == gjson.Null {
		return nil
	}
	return structure.Ptr(v.String())
}

func (d *eventDecoder) closeOpenItems(emit func(...*composite.StreamEvent)) {
	for _, itemID := range d.reasoningOrder {
		if !d.activeReasoning[itemID] {
			continue
		}
		delete(d.activeReasoning, itemID)
		fields := structure.Object{}
		if itemID != "" {
			fields = append(fields, structure.Field{Key: "itemId", Value: itemID})
		}
		end := withID(event(v4.LanguageModelStreamPartTypeReasoningEnd), "reasoning-"+itemID)
		end.ProviderMetadata = meta(fields)
		emit(end)
	}
	d.reasoningOrder = nil
	for _, id := range d.textBlocks {
		emit(withID(event(v4.LanguageModelStreamPartTypeTextEnd), id))
	}
	d.textBlocks = nil
	if len(d.ongoing) > 0 {
		indices := make([]int64, 0, len(d.ongoing))
		for idx := range d.ongoing {
			indices = append(indices, idx)
		}
		slices.Sort(indices)
		cutStream := !d.ended || d.streamError || d.incomplete
		for _, idx := range indices {
			oc := d.ongoing[idx]
			delete(d.ongoing, idx)
			if oc == nil || oc.item == nil {
				continue
			}
			rawArgs := oc.args.String()
			args := rawArgs
			if args == "" {
				args = "{}"
			}
			end := withID(event(v4.LanguageModelStreamPartTypeToolInputEnd), oc.item.CallID)
			call := event(v4.LanguageModelStreamPartTypeToolCall)
			call.ToolCallID = structure.Ptr(oc.item.CallID)
			call.ToolName = structure.Ptr(oc.item.Name)
			call.Input = structure.Ptr(args)
			call.Interrupted = cutStream || !structure.CompleteArguments(rawArgs)
			emit(end, call)
		}
	}
}

func (d *eventDecoder) Close(out *structure.StreamDecodeOutput) error {
	d.closeOpenItems(func(evs ...*composite.StreamEvent) { out.Events = append(out.Events, evs...) })
	fin := event(v4.LanguageModelStreamPartTypeFinish)
	fin.FinishReason = &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedOther}
	zero := structure.Ptr(int64(0))
	fin.LanguageModelStreamPart.Usage = &v4.LanguageModelUsage{
		InputTokens:  v4.LanguageModelUsageInputTokens{Total: zero, NoCache: zero, CacheRead: zero, CacheWrite: zero},
		OutputTokens: v4.LanguageModelUsageOutputTokens{Total: zero, Text: zero, Reasoning: zero},
	}
	if len(d.finishMeta) > 0 {
		fin.ProviderMetadata = meta(d.finishMeta)
	}
	fin.Interrupted = !d.ended && !d.streamError
	out.Events = append(out.Events, fin)
	return nil
}
