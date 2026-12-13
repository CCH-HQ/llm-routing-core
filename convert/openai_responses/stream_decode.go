// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const parallelToolName = "parallel"

type applyPatchState struct{ hasDiff, endEmitted bool }

type ongoingCall struct {
	kind                 string
	itemID               gjson.Result
	identity             *ext.ItemIdentity
	toolName, toolCallID string
	containerID          gjson.Result
	codeInterpreter      bool
	inputStarted         bool
	inputEnded           bool
	applyPatch           *applyPatchState
	suppress             bool
	buffered             []string
	args                 strings.Builder
	async                gjson.Result

	item *OutputItem
}

type Digest struct {
	size int

	sum uint64
}

const (
	fnvOffset64 = 14695981039346656037
	fnvPrime64  = 1099511628211
)

// Add handles add.
func (d *Digest) Add(s string) {
	h := d.sum ^ fnvOffset64
	for i := range len(s) {
		h ^= uint64(s[i])
		h *= fnvPrime64
	}
	d.sum = h ^ fnvOffset64
	d.size += len(s)
}

func (d *Digest) Empty() bool { return d.size == 0 }

type OutputItem struct {
	Type, ID, CallID, Name string

	Index int64

	Wrote bool

	Done    bool
	content Digest

	claimed bool
}

// Write handles write.
func (it *OutputItem) Write(s string) {
	if it == nil {
		return
	}
	it.Wrote = true
	it.content.Add(s)
}

func (it *OutputItem) Unfinished(item gjson.Result, content func(gjson.Result, *Digest)) bool {
	if it.Done || it.Wrote || it.Type != item.Get("type").String() {
		return false
	}
	if callID := item.Get("call_id").String(); callID != "" || it.CallID != "" {
		return callID == it.CallID
	}
	var d Digest
	content(item, &d)
	return !d.Empty()
}

type OutputItems struct {
	list    []*OutputItem
	byID    map[string]*OutputItem
	byCall  map[string]*OutputItem
	byIndex map[int64]*OutputItem
}

// NewOutputItems constructs and initializes a output items.
func NewOutputItems() *OutputItems {
	return &OutputItems{byID: map[string]*OutputItem{}, byCall: map[string]*OutputItem{}, byIndex: map[int64]*OutputItem{}}
}

// Track handles track.
func (t *OutputItems) Track(typ, id string, index int64) *OutputItem {
	it := t.byID[id]
	if it == nil || it.Type != typ {
		it = &OutputItem{Type: typ, ID: id, Index: index}
		t.list = append(t.list, it)
		if id != "" {
			t.byID[id] = it
		}
	}
	t.byIndex[index] = it
	return it
}

// Find handles find.
func (t *OutputItems) Find(typ, id string, index int64) *OutputItem {
	it := t.byIndex[index]
	if id != "" {
		it = t.byID[id]
	}
	if it == nil || it.Type != typ {
		return nil
	}
	return it
}

// Ensure handles ensure.
func (t *OutputItems) Ensure(typ, id string, index int64) *OutputItem {
	if it := t.Find(typ, id, index); it != nil {
		return it
	}
	return t.Track(typ, id, index)
}

// TrackCall handles track call.
func (t *OutputItems) TrackCall(typ string, item gjson.Result, index int64) *OutputItem {
	it := t.Track(typ, item.Get("id").String(), index)
	it.CallID, it.Name = item.Get("call_id").String(), item.Get("name").String()
	if it.CallID != "" {
		t.byCall[it.CallID] = it
	}
	return it
}

// Match handles match.
func (t *OutputItems) Match(output []gjson.Result, tracks func(typ string) bool, content func(gjson.Result, *Digest)) []*OutputItem {
	for _, it := range t.list {
		it.claimed = false
	}
	matched := make([]*OutputItem, len(output))
	for i, item := range output {
		if !tracks(item.Get("type").String()) {
			continue
		}
		it := t.byID[item.Get("id").String()]
		if it == nil {
			it = t.byCall[item.Get("call_id").String()]
		}
		if it != nil {
			it.claimed, matched[i] = true, it
		}
	}
	for _, byContent := range [2]bool{true, false} {
		for i, item := range output {
			typ := item.Get("type").String()
			if matched[i] != nil || !tracks(typ) {
				continue
			}
			var d Digest
			if byContent {
				if content(item, &d); d.Empty() {
					continue
				}
			}
			name := item.Get("name").String()
			for _, it := range t.list {
				if it.claimed || it.Type != typ || it.Name != name {
					continue
				}
				if byContent && it.content != d || !byContent && it.Index != int64(i) {
					continue
				}
				it.claimed, matched[i] = true, it
				break
			}
		}
	}
	return matched
}

func isCompactionItemType(typ string) bool {
	return typ == "compaction" || typ == "compaction_summary" || typ == "context_compaction"
}

func compactionFields(item gjson.Result) structure.Object {
	fields := structure.Object{
		{Key: "type", Value: "compaction"},
		{Key: "itemId", Value: item.Get("id")},
		{Key: "encryptedContent", Value: present(item.Get("encrypted_content"))},
	}
	if md := item.Get("metadata"); md.Exists() && md.Type != gjson.Null {
		fields = append(fields, structure.Field{Key: "itemMetadata", Value: md})
	}
	if md := item.Get("internal_chat_message_metadata_passthrough"); md.Exists() && md.Type != gjson.Null {
		fields = append(fields, structure.Field{Key: "internalChatMessageMetadataPassthrough", Value: md})
	}
	if ph := item.Get("phase"); ph.Exists() && ph.Type != gjson.Null {
		fields = append(fields, structure.Field{Key: "phase", Value: ph})
	}
	var extras structure.Object
	item.ForEach(func(k, v gjson.Result) bool {
		switch k.String() {
		case "id", "type", "encrypted_content", "metadata", "internal_chat_message_metadata_passthrough", "phase":
			return true
		}
		extras = append(extras, structure.Field{Key: k.String(), Value: v})
		return true
	})
	if len(extras) > 0 {
		fields = append(fields, structure.Field{Key: "extra", Value: extras})
	}
	return fields
}

func tracksContent(typ string) bool {
	switch typ {
	case "message", "reasoning", "function_call", "custom_tool_call", "compaction", "compaction_summary", "context_compaction":
		return true
	}
	return false
}

func itemContent(item gjson.Result, d *Digest) {
	switch item.Get("type").String() {
	case "message":
		item.Get("content").ForEach(func(_, c gjson.Result) bool {
			d.Add(c.Get("text").String())
			d.Add(c.Get("refusal").String())
			return true
		})
	case "reasoning":
		for _, t := range reasoningTexts(item) {
			d.Add(t)
		}
	case "function_call":
		d.Add(item.Get("arguments").String())
	case "custom_tool_call":
		d.Add(item.Get("input").String())
	case "compaction", "compaction_summary", "context_compaction":
		d.Add(item.Get("encrypted_content").String())
	}
}

type reasoningState struct {
	index     int64
	encrypted gjson.Result
	parts     map[int64]string
}

func (r *reasoningState) indices() []int64 {
	out := make([]int64, 0, len(r.parts))
	for i := range r.parts {
		out = append(out, i)
	}
	sort.Slice(out, func(a, b int) bool { return out[a] < out[b] })
	return out
}

type eventDecoder struct {
	d                Dialect
	ongoing          map[int64]*ongoingCall
	annotations      []structure.Object
	activePhase      gjson.Result
	activeReasoning  map[string]*reasoningState
	reasoningOrder   []string
	activeOutputIDs  map[int64]string
	hostedToolSearch []string
	approvalAlias    map[string]string
	responseID       gjson.Result
	serviceTier      gjson.Result
	reasoningContext gjson.Result
	streamError      bool
	incomplete       bool

	ended bool

	metadataDone bool
	seenItems    map[string]bool

	items *OutputItems
}

func (d Dialect) newEventDecoder(structure.Call) structure.StreamDecoder {
	return &eventDecoder{
		d: d, ongoing: map[int64]*ongoingCall{}, activeReasoning: map[string]*reasoningState{}, activeOutputIDs: map[int64]string{},
		approvalAlias: map[string]string{}, seenItems: map[string]bool{}, items: NewOutputItems(),
	}
}

func part(t v4.LanguageModelStreamPartType) *composite.StreamEvent { return event(t) }

func (s *eventDecoder) md(fields structure.Object) map[string]json.RawMessage {
	m, err := s.d.meta(fields)
	if err != nil {
		panic("openairesponses: " + err.Error())
	}
	return m
}

func (s *eventDecoder) resolveID(itemID string, outputIndex gjson.Result) string {
	if !outputIndex.Exists() || outputIndex.Type == gjson.Null {
		return itemID
	}
	if id, ok := s.activeOutputIDs[outputIndex.Int()]; ok {
		return id
	}
	return itemID
}

func toolInputStart(id, name string, providerExecuted bool) *composite.StreamEvent {
	ev := withID(part(v4.LanguageModelStreamPartTypeToolInputStart), id)
	ev.ToolName = structure.Ptr(name)
	if providerExecuted {
		ev.ProviderExecuted = structure.Ptr(true)
	}
	return ev
}

func toolInputDelta(id, delta string) *composite.StreamEvent {
	ev := withID(part(v4.LanguageModelStreamPartTypeToolInputDelta), id)
	ev.Delta = structure.Ptr(delta)
	return ev
}

func toolInputEnd(id string) *composite.StreamEvent {
	return withID(part(v4.LanguageModelStreamPartTypeToolInputEnd), id)
}

func toolCall(id, name string, input string) *composite.StreamEvent {
	ev := part(v4.LanguageModelStreamPartTypeToolCall)
	ev.ToolCallID, ev.ToolName, ev.Input = structure.Ptr(id), structure.Ptr(name), structure.Ptr(input)
	return ev
}

func hosted(ev *composite.StreamEvent, item gjson.Result, name string) *composite.StreamEvent {
	ev.ProviderExecuted = structure.Ptr(true)
	x := hostedCall(item, name)
	ev.Ext = &composite.StreamExt{ItemIdentity: x.ItemIdentity, ServerToolCall: x.ServerToolCall}
	return ev
}

func toolResult(id, name string, res structure.Object) *composite.StreamEvent {
	ev := part(v4.LanguageModelStreamPartTypeToolResult)
	ev.ToolCallID, ev.ToolName = structure.Ptr(id), structure.Ptr(name)
	raw, err := result(res)
	if err != nil {
		panic("openairesponses: " + err.Error())
	}
	ev.Result = raw
	return ev
}

func mustStringify(v any) string {
	s, err := structure.JSONStringify(v)
	if err != nil {
		panic("openairesponses: " + err.Error())
	}
	return s
}

func escapeJSONDelta(s string) string {
	q := mustStringify(s)
	return q[1 : len(q)-1]
}

func (s *eventDecoder) DecodeFrame(f structure.Frame, out *structure.StreamDecodeOutput) error {
	if len(f.Data) == 0 || string(f.Data) == "[DONE]" {
		return nil
	}
	emit := func(evs ...*composite.StreamEvent) {
		out.Events = append(out.Events, evs...)
	}
	if !gjson.ValidBytes(f.Data) {
		s.streamError = true
		s.closeOpenItems(emit)
		ev := part(v4.LanguageModelStreamPartTypeError)
		ev.Error = mustJSONError("invalid JSON chunk", string(f.Data))
		emit(ev)
		return nil
	}
	v := gjson.ParseBytes(f.Data)
	typ := v.Get("type").String()
	if typ == "" {
		typ = f.Event
	}
	if TerminalEvent(typ) {
		s.ended = true
	}
	raw := func(ev *composite.StreamEvent) *composite.StreamEvent {
		ev.RawEventType = typ
		ev.RawData = append(json.RawMessage(nil), f.Data...)
		return ev
	}
	switch typ {
	case "response.output_item.added":
		s.itemAdded(v.Get("item"), v.Get("output_index").Int(), emit)
	case "response.output_item.done":
		s.itemDone(v.Get("item"), v.Get("output_index").Int(), emit)
	case "response.function_call_arguments.delta":
		if tc := s.ongoing[v.Get("output_index").Int()]; tc != nil {
			dlt := v.Get("delta").String()
			tc.args.WriteString(dlt)
			tc.item.Write(dlt)
			if tc.suppress {
				tc.buffered = append(tc.buffered, dlt)
			} else {
				emit(raw(toolInputDelta(tc.toolCallID, dlt)))
			}
		}
	case "response.custom_tool_call_input.delta":
		if tc := s.ongoing[v.Get("output_index").Int()]; tc != nil {
			dlt := v.Get("delta").String()
			tc.args.WriteString(dlt)
			tc.item.Write(dlt)
			emit(raw(toolInputDelta(tc.toolCallID, dlt)))
		}
	case "response.apply_patch_call_operation_diff.delta":
		if tc := s.ongoing[v.Get("output_index").Int()]; tc != nil && tc.applyPatch != nil {
			emit(raw(toolInputDelta(tc.toolCallID, escapeJSONDelta(v.Get("delta").String()))))
			tc.applyPatch.hasDiff = true
		}
	case "response.apply_patch_call_operation_diff.done":
		if tc := s.ongoing[v.Get("output_index").Int()]; tc != nil && tc.applyPatch != nil && !tc.applyPatch.endEmitted {
			if !tc.applyPatch.hasDiff {
				emit(toolInputDelta(tc.toolCallID, escapeJSONDelta(v.Get("diff").String())))
				tc.applyPatch.hasDiff = true
			}
			emit(toolInputDelta(tc.toolCallID, `"}}`), toolInputEnd(tc.toolCallID))
			tc.applyPatch.endEmitted = true
		}
	case "response.image_generation_call.partial_image":
		ev := toolResult(v.Get("item_id").String(), "image_generation", structure.Object{{Key: "result", Value: v.Get("partial_image_b64")}})
		ev.Preliminary = structure.Ptr(true)
		emit(raw(ev))
	case "response.code_interpreter_call_code.delta":
		if tc := s.ongoing[v.Get("output_index").Int()]; tc != nil {
			emit(raw(toolInputDelta(tc.toolCallID, escapeJSONDelta(v.Get("delta").String()))))
		}
	case "response.code_interpreter_call_code.done":
		if tc := s.ongoing[v.Get("output_index").Int()]; tc != nil {
			tc.inputEnded = true
			call := toolCall(tc.toolCallID, "code_interpreter", mustStringify(structure.Object{{Key: "code", Value: v.Get("code")}, {Key: "containerId", Value: tc.containerID}}))
			call.ProviderExecuted = structure.Ptr(true)
			emit(toolInputDelta(tc.toolCallID, `"}`), toolInputEnd(tc.toolCallID), call)
		}
	case "response.created", "response.in_progress":

		if typ == "response.in_progress" && (s.metadataDone || !v.Get("response.id").Exists()) {
			return nil
		}
		s.metadataDone = true
		r := v.Get("response")
		s.responseID = r.Get("id")
		ev := part(v4.LanguageModelStreamPartTypeResponseMetadata)
		ev.ID, ev.ModelID = optString(r.Get("id")), optString(r.Get("model"))
		if ts, ok := structure.UnixTimestamp(r.Get("created_at")); ok {
			ev.Timestamp = &ts
		}
		emit(raw(ev))
	case "response.output_text.delta":
		s.implicitItem("message", v, emit)
		id := s.resolveID(v.Get("item_id").String(), v.Get("output_index"))
		ev := withID(part(v4.LanguageModelStreamPartTypeTextDelta), id)
		ev.Delta = structure.Ptr(v.Get("delta").String())
		s.items.Find("message", id, v.Get("output_index").Int()).Write(*ev.Delta)
		emit(raw(ev))
	case "response.reasoning_summary_part.added":
		id := s.resolveID(v.Get("item_id").String(), v.Get("output_index"))
		idx := v.Get("summary_index").Int()
		r := s.activeReasoning[id]
		if idx > 0 && r != nil {
			r.parts[idx] = "active"
			for _, i := range r.indices() {
				if r.parts[i] == "can-conclude" {
					end := withID(part(v4.LanguageModelStreamPartTypeReasoningEnd), id+":"+strconv.FormatInt(i, 10))
					end.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: id}})
					emit(end)
					r.parts[i] = "concluded"
				}
			}
			start := withID(part(v4.LanguageModelStreamPartTypeReasoningStart), id+":"+strconv.FormatInt(idx, 10))
			start.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: id}, {Key: "reasoningEncryptedContent", Value: nullable(r.encrypted)}})
			emit(start)
		}
	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta", "response.reasoning_raw_text.delta":
		s.implicitItem("reasoning", v, emit)
		id := s.resolveID(v.Get("item_id").String(), v.Get("output_index"))
		ev := withID(part(v4.LanguageModelStreamPartTypeReasoningDelta), id+":"+strconv.FormatInt(v.Get("summary_index").Int(), 10))
		ev.Delta = structure.Ptr(v.Get("delta").String())
		ev.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: id}})
		s.items.Find("reasoning", id, v.Get("output_index").Int()).Write(*ev.Delta)
		emit(raw(ev))
	case "response.reasoning_summary_part.done":
		id := s.resolveID(v.Get("item_id").String(), v.Get("output_index"))
		if r := s.activeReasoning[id]; r != nil {

			r.parts[v.Get("summary_index").Int()] = "can-conclude"
		}
	case "response.completed", "response.incomplete", "response.done":
		if typ == "response.incomplete" {
			s.incomplete = true
		}
		r := v.Get("response")
		if r.Get("status").String() == "incomplete" {
			s.incomplete = true
		}
		if st := r.Get("service_tier"); st.Type == gjson.String {
			s.serviceTier = st
		}
		if rc := r.Get("reasoning.context"); rc.Exists() && rc.Type != gjson.Null {
			s.reasoningContext = rc
		}
		s.finishOutput(r.Get("output").Array(), emit)
	case "response.failed":
		s.incomplete = true
		r := v.Get("response")
		if rc := r.Get("reasoning.context"); rc.Exists() && rc.Type != gjson.Null {
			s.reasoningContext = rc
		}
		if e := r.Get("error"); !s.streamError && e.Exists() && e.Type != gjson.Null {
			s.streamError = true
			s.closeOpenItems(emit)
			ev := part(v4.LanguageModelStreamPartTypeError)
			ev.Error = json.RawMessage(e.Raw)
			emit(raw(ev))
		}
	case "response.output_text.annotation.added":
		a := v.Get("annotation")
		o, hasAnn := annotation(a)
		if hasAnn {
			s.annotations = append(s.annotations, o)
		}
		src, err := s.d.annotationSource(a)
		if err != nil {
			return err
		}
		if src != nil {
			ev := part(v4.LanguageModelStreamPartTypeSource)
			ev.SourceType = (*v4.LanguageModelStreamPartSourceType)(src.SourceType)
			ev.ID, ev.URL, ev.Title, ev.MediaType, ev.Filename, ev.ProviderMetadata = src.ID, src.URL, src.Title, src.MediaType, src.Filename, src.ProviderMetadata
			if hasAnn {
				if am, err := s.d.meta(structure.Object{{Key: "annotations", Value: []structure.Object{o}}}); err == nil {
					if cits := structure.MetadataCitations(am); len(cits) > 0 {
						ev.Ext = &composite.StreamExt{Citation: cits}
					}
				}
			}
			emit(ev)
		}
	case "error":
		s.streamError = true
		s.closeOpenItems(emit)
		ev := part(v4.LanguageModelStreamPartTypeError)
		e := v.Get("error")
		if !e.IsObject() {
			e = v
		}
		ev.Error = json.RawMessage(e.Raw)
		emit(raw(ev))
	}
	return nil
}

func mustJSONError(message, text string) json.RawMessage {
	raw, err := structure.MarshalRaw(map[string]string{"message": message, "text": text})
	if err != nil {
		panic("openairesponses: " + err.Error())
	}
	return raw
}

func (s *eventDecoder) implicitItem(typ string, v gjson.Result, emit func(...*composite.StreamEvent)) {
	itemID, idx := v.Get("item_id").String(), v.Get("output_index")
	if s.seenItems[itemID] {
		return
	}
	if idx.Exists() && idx.Type != gjson.Null {
		if _, ok := s.activeOutputIDs[idx.Int()]; ok {
			return
		}
	}
	item := gjson.Parse(mustStringify(structure.Object{{Key: "type", Value: typ}, {Key: "id", Value: itemID}}))
	s.itemAdded(item, idx.Int(), emit)
}

func (s *eventDecoder) callItem(tc *ongoingCall, typ string, item gjson.Result, index int64) *OutputItem {
	if tc != nil && tc.item != nil {
		return tc.item
	}
	return s.items.TrackCall(typ, item, index)
}

func (s *eventDecoder) finishOutput(output []gjson.Result, emit func(...*composite.StreamEvent)) {
	if len(output) == 0 {
		return
	}
	matched := s.items.Match(output, tracksContent, itemContent)
	for i, item := range output {
		switch it := matched[i]; {
		case it != nil:
			if it.Unfinished(item, itemContent) {
				s.itemDone(item, it.Index, emit)
			}
		case tracksContent(item.Get("type").String()) || !s.seenItems[item.Get("id").String()]:
			s.itemAdded(item, int64(-1-i), emit)
			s.itemDone(item, int64(-1-i), emit)
		}
	}
}

func (s *eventDecoder) itemAdded(item gjson.Result, index int64, emit func(...*composite.StreamEvent)) {
	id := item.Get("id")
	idStr := id.String()
	s.seenItems[idStr] = true
	switch item.Get("type").String() {
	case "function_call":
		name, callID := item.Get("name").String(), item.Get("call_id").String()
		suppress := name == parallelToolName
		s.ongoing[index] = &ongoingCall{kind: "function_call", itemID: id, toolName: name, toolCallID: callID, suppress: suppress, async: item.Get("async"), item: s.callItem(nil, "function_call", item, index)}
		if !suppress {
			start := toolInputStart(callID, name, false)
			if ns := item.Get("namespace"); ns.Exists() && ns.Type != gjson.Null && ns.String() != "" {
				start.ToolNamespace = ns.String()
			}
			emit(start)
		}
	case "custom_tool_call":
		name, callID := item.Get("name").String(), item.Get("call_id").String()
		ident := identity(item)
		s.ongoing[index] = &ongoingCall{kind: "custom_tool_call", itemID: id, identity: ident, toolName: name, toolCallID: callID, async: item.Get("async"), item: s.callItem(nil, "custom_tool_call", item, index)}

		start := toolInputStart(callID, name, false)
		if ns := item.Get("namespace"); ns.Exists() && ns.Type != gjson.Null && ns.String() != "" {
			start.ToolNamespace = ns.String()
		}
		start.Ext = &composite.StreamExt{ItemIdentity: ident}
		emit(start)
	case "web_search_call":
		s.ongoing[index] = &ongoingCall{kind: "web_search_call", toolName: "web_search", toolCallID: idStr}
		emit(toolInputStart(idStr, "web_search", true), toolInputEnd(idStr), hosted(toolCall(idStr, "web_search", "{}"), item, "web_search"))
	case "computer_call":
		callID := item.Get("call_id").String()
		if callID == "" {
			callID = idStr
		}
		s.ongoing[index] = &ongoingCall{kind: "computer_call", itemID: id, toolName: "computer", toolCallID: callID}
		emit(toolInputStart(callID, "computer", false))
	case "code_interpreter_call":
		s.ongoing[index] = &ongoingCall{kind: "code_interpreter_call", toolName: "code_interpreter", toolCallID: idStr, codeInterpreter: true, containerID: item.Get("container_id")}
		emit(toolInputStart(idStr, "code_interpreter", true), toolInputDelta(idStr, `{"containerId":"`+item.Get("container_id").String()+`","code":"`))
	case "file_search_call":
		emit(hosted(toolCall(idStr, "file_search", "{}"), item, "file_search"))
	case "image_generation_call":
		emit(hosted(toolCall(idStr, "image_generation", "{}"), item, "image_generation"))
	case "tool_search_call":
		isServer := item.Get("execution").String() == "server"
		s.ongoing[index] = &ongoingCall{kind: "tool_search_call", toolName: "tool_search", toolCallID: idStr, inputStarted: isServer}
		if isServer {
			emit(toolInputStart(idStr, "tool_search", true))
		}
	case "apply_patch_call":
		callID, op := item.Get("call_id").String(), item.Get("operation")
		del := op.Get("type").String() == "delete_file"
		s.ongoing[index] = &ongoingCall{kind: "apply_patch_call", itemID: id, toolName: "apply_patch", toolCallID: callID, applyPatch: &applyPatchState{hasDiff: del, endEmitted: del}}
		emit(toolInputStart(callID, "apply_patch", false))
		if del {
			emit(toolInputDelta(callID, mustStringify(structure.Object{{Key: "callId", Value: callID}, {Key: "operation", Value: applyPatchOperation(op)}})), toolInputEnd(callID))
		} else {
			emit(toolInputDelta(callID, `{"callId":"`+escapeJSONDelta(callID)+`","operation":{"type":"`+escapeJSONDelta(op.Get("type").String())+`","path":"`+escapeJSONDelta(op.Get("path").String())+`","diff":"`))
		}
	case "shell_call":
		s.ongoing[index] = &ongoingCall{kind: "shell_call", toolName: "shell", toolCallID: item.Get("call_id").String()}
	case "message":
		s.activeOutputIDs[index] = idStr
		s.items.Track("message", idStr, index)
		s.annotations = nil
		s.activePhase = item.Get("phase")
		fields := structure.Object{{Key: "itemId", Value: id}}
		if ph := item.Get("phase"); ph.Exists() && ph.Type != gjson.Null {
			fields = append(fields, structure.Field{Key: "phase", Value: ph})
		}
		ev := withID(part(v4.LanguageModelStreamPartTypeTextStart), idStr)
		ev.ProviderMetadata = s.md(fields)
		emit(ev)
	case "reasoning":
		s.activeOutputIDs[index] = idStr
		s.items.Track("reasoning", idStr, index)
		if s.activeReasoning[idStr] == nil {
			s.reasoningOrder = append(s.reasoningOrder, idStr)
		}
		s.activeReasoning[idStr] = &reasoningState{index: index, encrypted: item.Get("encrypted_content"), parts: map[int64]string{0: "active"}}
		ev := withID(part(v4.LanguageModelStreamPartTypeReasoningStart), idStr+":0")
		ev.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: id}, {Key: "reasoningEncryptedContent", Value: nullable(item.Get("encrypted_content"))}})
		emit(ev)
	case "compaction", "compaction_summary", "context_compaction":
		s.items.Track(item.Get("type").String(), idStr, index)
	}
}

func (s *eventDecoder) itemDone(item gjson.Result, index int64, emit func(...*composite.StreamEvent)) {
	id := item.Get("id")
	idStr := id.String()
	s.seenItems[idStr] = true
	tc := s.ongoing[index]
	switch item.Get("type").String() {
	case "message":
		itemID := s.resolveID(idStr, gjson.Parse(strconv.FormatInt(index, 10)))
		phase := item.Get("phase")
		if !phase.Exists() || phase.Type == gjson.Null {
			phase = s.activePhase
		}
		s.activePhase = gjson.Result{}
		rec := s.items.Ensure("message", itemID, index)
		if !rec.Wrote {

			for _, c := range item.Get("content").Array() {
				if t := c.Get("text").String() + c.Get("refusal").String(); t != "" {
					ev := withID(part(v4.LanguageModelStreamPartTypeTextDelta), itemID)
					ev.Delta = structure.Ptr(t)
					emit(ev)
					rec.Write(t)
				}
			}
		}
		rec.Done = true
		fields := structure.Object{{Key: "itemId", Value: itemID}}
		if phase.Exists() && phase.Type != gjson.Null {
			fields = append(fields, structure.Field{Key: "phase", Value: phase})
		}
		if len(s.annotations) > 0 {
			fields = append(fields, structure.Field{Key: "annotations", Value: s.annotations})
		}
		ev := withID(part(v4.LanguageModelStreamPartTypeTextEnd), itemID)
		ev.ProviderMetadata = s.md(fields)
		emit(ev)
		delete(s.activeOutputIDs, index)
	case "function_call":
		delete(s.ongoing, index)
		callID, name, args := item.Get("call_id").String(), item.Get("name").String(), item.Get("arguments").String()
		if args == "" && tc != nil && tc.args.Len() > 0 {
			args = tc.args.String()
		}
		rec := s.callItem(tc, "function_call", item, index)
		suppress := name == parallelToolName
		if tc != nil {
			suppress = tc.suppress
		}
		if suppress {
			emit(toolInputStart(callID, name, false))
			if tc != nil && len(tc.buffered) > 0 {
				for _, dlt := range tc.buffered {
					emit(toolInputDelta(callID, dlt))
				}
			} else if args != "" {
				emit(toolInputDelta(callID, args))
				rec.Write(args)
			}
		} else if args != "" && !rec.Wrote {

			emit(toolInputDelta(callID, args))
			rec.Write(args)
		}
		rec.Done = true
		end := toolInputEnd(callID)
		if ns := item.Get("namespace"); ns.Exists() && ns.Type != gjson.Null {
			end.ProviderMetadata = s.md(structure.Object{{Key: "namespace", Value: ns}})
		}
		fields := structure.Object{{Key: "itemId", Value: id}}
		if a := item.Get("async"); a.Exists() && a.Type != gjson.Null {
			fields = append(fields, structure.Field{Key: "async", Value: a})
		} else if tc != nil && tc.async.Exists() && tc.async.Type != gjson.Null {
			fields = append(fields, structure.Field{Key: "async", Value: tc.async})
		}
		if ns := item.Get("namespace"); ns.Exists() && ns.Type != gjson.Null {
			fields = append(fields, structure.Field{Key: "namespace", Value: ns})
		}
		if c := item.Get("caller"); c.Exists() && c.Type != gjson.Null {
			fields = append(fields, structure.Field{Key: "caller", Value: caller(c)})
		}
		call := toolCall(callID, name, args)
		call.Interrupted = s.itemInterrupted(item.Get("status").String()) || !structure.CompleteArguments(args)
		call.ProviderMetadata = s.md(fields)
		emit(end, call)
	case "program":
		call := toolCall(item.Get("call_id").String(), "programmatic_tool_calling", mustStringify(structure.Object{{Key: "code", Value: item.Get("code")}, {Key: "fingerprint", Value: item.Get("fingerprint")}}))
		call.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: id}})
		emit(hosted(call, item, "programmatic_tool_calling"))
	case "program_output":
		res := toolResult(item.Get("call_id").String(), "programmatic_tool_calling", structure.Object{{Key: "result", Value: item.Get("result")}, {Key: "status", Value: item.Get("status")}})
		res.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: id}})
		emit(res)
	case "custom_tool_call":
		delete(s.ongoing, index)
		callID := item.Get("call_id").String()
		rec := s.callItem(tc, "custom_tool_call", item, index)
		rawInput := item.Get("input")
		if (!rawInput.Exists() || rawInput.Type == gjson.Null) && tc != nil && tc.args.Len() > 0 {
			rawInput = gjson.Parse(mustStringify(tc.args.String()))
		}
		if !rec.Wrote {
			rec.Write(rawInput.String())
		}
		rec.Done = true
		fields := structure.Object{{Key: "itemId", Value: id}}
		if a := item.Get("async"); a.Exists() && a.Type != gjson.Null {
			fields = append(fields, structure.Field{Key: "async", Value: a})
		} else if tc != nil && tc.async.Exists() && tc.async.Type != gjson.Null {
			fields = append(fields, structure.Field{Key: "async", Value: tc.async})
		}
		end := toolInputEnd(callID)
		if ns := item.Get("namespace"); ns.Exists() && ns.Type != gjson.Null {
			fields = append(fields, structure.Field{Key: "namespace", Value: ns})
			end.ProviderMetadata = s.md(structure.Object{{Key: "namespace", Value: ns}})
		}
		call := toolCall(callID, item.Get("name").String(), mustStringify(rawInput))
		call.Interrupted = s.itemInterrupted(item.Get("status").String())
		call.ProviderMetadata = s.md(fields)
		call.Ext = &composite.StreamExt{ItemIdentity: identity(item)}
		emit(end, call)
	case "web_search_call":
		delete(s.ongoing, index)
		emit(toolResult(idStr, "web_search", mapWebSearchOutput(item.Get("action"))))
	case "computer_call":
		delete(s.ongoing, index)
		if cid := item.Get("call_id"); !cid.Exists() || cid.Type == gjson.Null {
			emit(toolInputEnd(idStr), hosted(toolCall(idStr, "computer_use", ""), item, "computer_use"),
				toolResult(idStr, "computer_use", structure.Object{{Key: "type", Value: "computer_use_tool_result"}, {Key: "status", Value: item.Get("status")}}))
			return
		}
		callID := item.Get("call_id").String()
		input := mustStringify(computerCallInput(item))
		call := toolCall(callID, "computer", input)
		call.Interrupted = s.itemInterrupted(item.Get("status").String())
		call.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: id}})
		emit(toolInputDelta(callID, input), toolInputEnd(callID), call)
	case "file_search_call":
		delete(s.ongoing, index)
		emit(toolResult(idStr, "file_search", fileSearchResult(item)))
	case "code_interpreter_call":
		delete(s.ongoing, index)
		emit(toolResult(idStr, "code_interpreter", structure.Object{{Key: "outputs", Value: codeInterpreterOutputs(item.Get("outputs"))}}))
	case "image_generation_call":
		emit(toolResult(idStr, "image_generation", structure.Object{{Key: "result", Value: item.Get("result")}}))
	case "tool_search_call":
		isHosted := item.Get("execution").String() == "server"
		if tc != nil {
			callID := tc.toolCallID
			if !isHosted {
				callID = item.Get("call_id").String()
				if callID == "" {
					callID = idStr
				}
			}
			if isHosted {
				s.hostedToolSearch = append(s.hostedToolSearch, callID)
			} else {
				emit(toolInputStart(callID, tc.toolName, false))
			}
			var callIDField any = callID
			if isHosted {
				callIDField = nil
			}
			call := toolCall(callID, tc.toolName, mustStringify(structure.Object{{Key: "arguments", Value: present(item.Get("arguments"))}, {Key: "call_id", Value: callIDField}}))
			call.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: id}})
			if isHosted {
				call = hosted(call, item, "tool_search")
			}
			emit(toolInputEnd(callID), call)
		}
		delete(s.ongoing, index)
	case "tool_search_output":
		callID := item.Get("call_id").String()
		if callID == "" && len(s.hostedToolSearch) > 0 {
			callID, s.hostedToolSearch = s.hostedToolSearch[0], s.hostedToolSearch[1:]
		}
		if callID == "" {
			callID = idStr
		}
		res := toolResult(callID, "tool_search", structure.Object{{Key: "tools", Value: item.Get("tools")}})
		res.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: id}})
		emit(res)
	case "mcp_call":
		delete(s.ongoing, index)
		callID := idStr
		if a := item.Get("approval_request_id").String(); a != "" {
			if alias, ok := s.approvalAlias[a]; ok {
				callID = alias
			}
		}
		name := "mcp." + item.Get("name").String()
		call := toolCall(callID, name, item.Get("arguments").String())
		call.Dynamic = structure.Ptr(true)
		res := toolResult(callID, name, mcpResult(item))
		res.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: id}})
		emit(hosted(call, item, name), res)
	case "mcp_list_tools":
		delete(s.ongoing, index)
	case "apply_patch_call":
		op := item.Get("operation")
		if tc != nil && tc.applyPatch != nil && !tc.applyPatch.endEmitted && op.Get("type").String() != "delete_file" {
			if !tc.applyPatch.hasDiff {
				emit(toolInputDelta(tc.toolCallID, escapeJSONDelta(op.Get("diff").String())))
			}
			emit(toolInputDelta(tc.toolCallID, `"}}`), toolInputEnd(tc.toolCallID))
			tc.applyPatch.endEmitted = true
		}
		if tc != nil && item.Get("status").String() == "completed" {
			call := toolCall(tc.toolCallID, "apply_patch", mustStringify(structure.Object{{Key: "callId", Value: item.Get("call_id")}, {Key: "operation", Value: applyPatchOperation(op)}}))
			call.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: id}})
			emit(call)
		}
		delete(s.ongoing, index)
	case "mcp_approval_request":
		delete(s.ongoing, index)
		callID := structure.GenerateID()
		approvalID := item.Get("approval_request_id").String()
		if approvalID == "" {
			approvalID = idStr
		}
		s.approvalAlias[approvalID] = callID
		name := "mcp." + item.Get("name").String()
		call := toolCall(callID, name, item.Get("arguments").String())
		call.Dynamic = structure.Ptr(true)
		req := part(v4.LanguageModelStreamPartTypeToolApprovalRequest)
		req.ApprovalID, req.ToolCallID = structure.Ptr(approvalID), structure.Ptr(callID)
		emit(hosted(call, item, name), req)
	case "local_shell_call":
		delete(s.ongoing, index)
		call := toolCall(item.Get("call_id").String(), "local_shell", mustStringify(structure.Object{{Key: "action", Value: localShellAction(item.Get("action"), true)}}))
		call.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: id}})
		emit(call)
	case "shell_call":
		delete(s.ongoing, index)
		call := toolCall(item.Get("call_id").String(), "shell", mustStringify(structure.Object{{Key: "action", Value: structure.Object{{Key: "commands", Value: item.Get("action.commands")}}}}))
		call.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: id}})
		emit(call)
	case "shell_call_output":
		emit(toolResult(item.Get("call_id").String(), "shell", shellOutput(item)))
	case "reasoning":
		itemID := s.resolveID(idStr, gjson.Parse(strconv.FormatInt(index, 10)))
		rec := s.items.Ensure("reasoning", itemID, index)
		rec.Done = true
		if r := s.activeReasoning[itemID]; r != nil {
			if !rec.Wrote {

				for i, t := range reasoningTexts(item) {
					pid := itemID + ":" + strconv.Itoa(i)
					if _, ok := r.parts[int64(i)]; !ok {
						r.parts[int64(i)] = "active"
						start := withID(part(v4.LanguageModelStreamPartTypeReasoningStart), pid)
						start.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: itemID}, {Key: "reasoningEncryptedContent", Value: nullable(r.encrypted)}})
						emit(start)
					}
					if t != "" {
						ev := withID(part(v4.LanguageModelStreamPartTypeReasoningDelta), pid)
						ev.Delta = structure.Ptr(t)
						ev.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: itemID}})
						emit(ev)
						rec.Write(t)
					}
				}
			}
			for _, i := range r.indices() {
				if st := r.parts[i]; st == "active" || st == "can-conclude" {
					end := withID(part(v4.LanguageModelStreamPartTypeReasoningEnd), itemID+":"+strconv.FormatInt(i, 10))
					end.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: itemID}, {Key: "reasoningEncryptedContent", Value: nullable(item.Get("encrypted_content"))}})
					emit(end)
				}
			}
			delete(s.activeReasoning, itemID)
		}
		delete(s.activeOutputIDs, index)
	case "compaction", "compaction_summary", "context_compaction":
		rec := s.items.Ensure(item.Get("type").String(), idStr, index)
		if ec := item.Get("encrypted_content").String(); ec != "" {
			rec.Write(ec)
		}
		rec.Done = true
		ev := part(v4.LanguageModelStreamPartTypeCustom)
		ev.Kind = structure.Ptr(s.d.Namespace + ".compaction")
		ev.ProviderMetadata = s.md(compactionFields(item))
		emit(ev)
	}
}

func (s *eventDecoder) closeOpenItems(emit func(...*composite.StreamEvent)) {
	for _, itemID := range s.reasoningOrder {
		r := s.activeReasoning[itemID]
		if r == nil {
			continue
		}
		delete(s.activeReasoning, itemID)
		delete(s.activeOutputIDs, r.index)
		for _, i := range r.indices() {
			if st := r.parts[i]; st == "active" || st == "can-conclude" {
				end := withID(part(v4.LanguageModelStreamPartTypeReasoningEnd), itemID+":"+strconv.FormatInt(i, 10))
				end.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: itemID}, {Key: "reasoningEncryptedContent", Value: nullable(r.encrypted)}})
				emit(end)
			}
		}
	}
	s.reasoningOrder = nil

	if len(s.activeOutputIDs) > 0 {
		outIdx := make([]int64, 0, len(s.activeOutputIDs))
		for idx := range s.activeOutputIDs {
			outIdx = append(outIdx, idx)
		}
		sort.Slice(outIdx, func(a, b int) bool { return outIdx[a] < outIdx[b] })
		for _, idx := range outIdx {
			itemID := s.activeOutputIDs[idx]
			delete(s.activeOutputIDs, idx)
			fields := structure.Object{{Key: "itemId", Value: itemID}}
			if s.activePhase.Exists() && s.activePhase.Type != gjson.Null {
				fields = append(fields, structure.Field{Key: "phase", Value: s.activePhase})
			}
			if len(s.annotations) > 0 {
				fields = append(fields, structure.Field{Key: "annotations", Value: s.annotations})
			}
			s.activePhase = gjson.Result{}
			s.annotations = nil
			ev := withID(part(v4.LanguageModelStreamPartTypeTextEnd), itemID)
			ev.ProviderMetadata = s.md(fields)
			emit(ev)
		}
	}

	if len(s.ongoing) > 0 {
		idx := make([]int64, 0, len(s.ongoing))
		for i := range s.ongoing {
			idx = append(idx, i)
		}
		sort.Slice(idx, func(a, b int) bool { return idx[a] < idx[b] })
		cutStream := !s.ended || s.streamError || s.incomplete
		for _, i := range idx {
			tc := s.ongoing[i]
			delete(s.ongoing, i)
			if tc == nil {
				continue
			}
			switch tc.kind {
			case "function_call":
				if tc.suppress {
					if s.streamError {
						continue
					}
					emit(toolInputStart(tc.toolCallID, tc.toolName, false))
					for _, d := range tc.buffered {
						emit(toolInputDelta(tc.toolCallID, d))
					}
				}
				rawArgs := tc.args.String()
				args := rawArgs
				if args == "" {
					args = "{}"
				}
				call := toolCall(tc.toolCallID, tc.toolName, args)
				call.Interrupted = cutStream || !structure.CompleteArguments(rawArgs)
				if tc.itemID.Exists() {
					call.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: tc.itemID}})
				}
				emit(toolInputEnd(tc.toolCallID), call)
			case "custom_tool_call":
				call := toolCall(tc.toolCallID, tc.toolName, mustStringify(tc.args.String()))
				call.Interrupted = true
				if tc.itemID.Exists() {
					call.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: tc.itemID}})
				}
				if tc.identity != nil {
					call.Ext = &composite.StreamExt{ItemIdentity: tc.identity}
				}
				emit(toolInputEnd(tc.toolCallID), call)
			case "computer_call":
				call := toolCall(tc.toolCallID, "computer", "{}")
				call.Interrupted = true
				if tc.itemID.Exists() {
					call.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: tc.itemID}})
				}
				emit(toolInputEnd(tc.toolCallID), call)
			case "apply_patch_call":
				if tc.applyPatch != nil && !tc.applyPatch.endEmitted {
					emit(toolInputEnd(tc.toolCallID))
					tc.applyPatch.endEmitted = true
				}
				call := toolCall(tc.toolCallID, "apply_patch", "{}")
				call.Interrupted = true
				if tc.itemID.Exists() {
					call.ProviderMetadata = s.md(structure.Object{{Key: "itemId", Value: tc.itemID}})
				}
				emit(call)
			case "code_interpreter_call":
				if !tc.inputEnded {
					emit(toolInputEnd(tc.toolCallID))
				}
			case "tool_search_call":
				if tc.inputStarted {
					emit(toolInputEnd(tc.toolCallID))
				}
			}
		}
	}
}

func (s *eventDecoder) Close(out *structure.StreamDecodeOutput) error {
	s.closeOpenItems(func(evs ...*composite.StreamEvent) { out.Events = append(out.Events, evs...) })
	fields := structure.Object{{Key: "responseId", Value: nullable(s.responseID)}}
	if s.serviceTier.Exists() {
		fields = append(fields, structure.Field{Key: "serviceTier", Value: s.serviceTier})
	}
	if s.reasoningContext.Exists() {
		fields = append(fields, structure.Field{Key: "reasoningContext", Value: s.reasoningContext})
	}
	fin := part(v4.LanguageModelStreamPartTypeFinish)
	fin.FinishReason = &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedOther}
	fin.LanguageModelStreamPart.Usage = &v4.LanguageModelUsage{}
	fin.ProviderMetadata = s.md(fields)
	fin.Interrupted = !s.ended && !s.streamError
	out.Events = append(out.Events, fin)
	return nil
}

func (s *eventDecoder) itemInterrupted(status string) bool {
	return IsIncompleteItemStatus(status) || (s.incomplete && status == "in_progress")
}

// IsIncompleteItemStatus reports whether a Responses item status indicates an unfinished or failed item.
// "in_progress" is not unconditionally incomplete because OpenAI Responses programmatic tool calls
// legitimately carry status="in_progress" with complete arguments in output_item.done and response.completed.
func IsIncompleteItemStatus(status string) bool {
	return status == "incomplete" || status == "failed"
}

func TerminalEvent(typ string) bool {
	switch typ {
	case "response.completed", "response.incomplete", "response.failed", "response.done", "error":
		return true
	}
	return false
}

type finishReasonDecoder struct {
	hasFunction           bool
	hasInProgressFunction bool
	streamError           bool
}

func (d Dialect) newFinishReasonDecoder(structure.Call) structure.StreamDecoder {
	return &finishReasonDecoder{}
}

func isClientCall(item gjson.Result, respIncomplete bool) bool {
	status := item.Get("status").String()
	if IsIncompleteItemStatus(status) || (respIncomplete && status == "in_progress") {
		return false
	}
	switch item.Get("type").String() {
	case "function_call":
		return structure.CompleteArguments(item.Get("arguments").String())
	case "custom_tool_call":
		return true
	case "computer_call":
		cid := item.Get("call_id")
		return cid.Exists() && cid.Type != gjson.Null
	case "apply_patch_call":
		return status == "completed"
	}
	return false
}

func (f *finishReasonDecoder) DecodeFrame(fr structure.Frame, out *structure.StreamDecodeOutput) error {
	if len(fr.Data) == 0 || string(fr.Data) == "[DONE]" {
		return nil
	}
	set := func(unified v4.LanguageModelFinishReasonUnified, raw *string) error {
		b, err := structure.MarshalRaw(v4.LanguageModelFinishReason{Unified: unified, Raw: raw})
		if err != nil {
			return err
		}
		out.SetFinish("finishReason", b)
		return nil
	}
	if !gjson.ValidBytes(fr.Data) {
		f.streamError = true
		return set(v4.LanguageModelFinishReasonUnifiedError, nil)
	}
	v := gjson.ParseBytes(fr.Data)
	switch typ := v.Get("type").String(); typ {
	case "response.output_item.done":
		item := v.Get("item")
		if isClientCall(item, true) {
			f.hasFunction = true
		} else if isClientCall(item, false) {
			f.hasInProgressFunction = true
		}
	case "response.completed", "response.incomplete", "response.done":
		r := v.Get("response")
		respIncomplete := typ == "response.incomplete" || r.Get("status").String() == "incomplete"
		for _, it := range r.Get("output").Array() {
			if isClientCall(it, true) {
				f.hasFunction = true
			} else if !respIncomplete && isClientCall(it, false) {
				f.hasInProgressFunction = true
			}
		}
		if f.streamError {
			return nil
		}
		hasFunc := f.hasFunction || (!respIncomplete && f.hasInProgressFunction)
		return set(MapFinishReason(r.Get("incomplete_details.reason").String(), hasFunc), optString(r.Get("incomplete_details.reason")))
	case "response.failed":
		r := v.Get("response")
		reason := r.Get("incomplete_details.reason").String()
		if e := r.Get("error"); e.Exists() && e.Type != gjson.Null {
			f.streamError = true
		}
		if reason != "" {
			return set(MapFinishReason(reason, f.hasFunction), structure.Ptr(reason))
		}
		return set(v4.LanguageModelFinishReasonUnifiedError, structure.Ptr("error"))
	case "error":
		f.streamError = true
		return set(v4.LanguageModelFinishReasonUnifiedError, structure.Ptr("error"))
	}
	return nil
}

func (f *finishReasonDecoder) Close(*structure.StreamDecodeOutput) error { return nil }
