// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"encoding/json"
	"mime"
	"slices"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

var (
	noopStreamCommit = func() {}
	itemKeyPrefix    = []byte(`"item`)
	responseKeyBytes = []byte(`"response"`)
)

type streamEncoder struct {
	name     string
	endpoint string
	codec    *convert.Codec

	inner        protocol.StreamEncoder
	innerAdapter protocol.Adapter
	delegated    bool
	wrote        bool

	conversation bool

	enc                           *convert.StreamEncoder
	responseID                    string
	previousID                    string
	model                         string
	finished                      bool
	open                          string // "" / text / reasoning
	partID                        string
	textIndex                     int
	seq                           int
	reasoningMeta                 map[string]json.RawMessage
	projectGeminiThoughtSignature bool

	tools     map[string]*openTool
	toolOrder []string
	lastTool  string
	doneTools map[string]bool

	serverCalls map[string]bool

	namespaceTargets map[string]canonical.ToolIdentity

	includeUsage bool

	freeformTools *canonical.FreeformToolSet

	restoredToolNames map[string]string
}

type openTool struct {
	name      string
	args      []byte
	argsSent  bool
	freeform  bool
	namespace string
	itemID    string

	signature string

	lowered bool
}

func newStreamEncoder(name, endpoint string, codec *convert.Codec, inner protocol.StreamEncoder, innerAdapter protocol.Adapter) *streamEncoder {
	return &streamEncoder{name: name, endpoint: endpoint, codec: codec, inner: inner, innerAdapter: innerAdapter, conversation: true}
}

// SetResponseID handles set response ID.
func (s *streamEncoder) SetResponseID(id string) {
	s.responseID = id
	if setter, ok := s.inner.(interface{ SetResponseID(string) }); ok {
		setter.SetResponseID(id)
	}
}

// SetManagedIdentity handles set managed identity.
func (s *streamEncoder) SetManagedIdentity() {
	if setter, ok := s.inner.(interface{ SetManagedIdentity() }); ok {
		setter.SetManagedIdentity()
	}
}

// SetPreviousResponseID handles set previous response ID.
func (s *streamEncoder) SetPreviousResponseID(id string) {
	s.previousID = id
	if setter, ok := s.inner.(interface{ SetPreviousResponseID(string) }); ok {
		setter.SetPreviousResponseID(id)
	}
}

// SetClientRequest handles set client request.
func (s *streamEncoder) SetClientRequest(req *canonical.Request) {
	if setter, ok := s.inner.(interface{ SetClientRequest(*canonical.Request) }); ok {
		setter.SetClientRequest(req)
	}
	if req == nil {
		return
	}
	if s.model == "" {
		s.model = req.Model
	}
	s.restoredToolNames = declaredSanitizedToolNames(req)
	switch s.name {
	case canonical.ProtocolOpenAIResponses:
		s.namespaceTargets, s.freeformTools = declaredToolIdentities(req)
	case "openaicompat":
		options, _ := req.ProviderScopedFields["provider.openai.stream_options"].(map[string]any)
		s.includeUsage, _ = options["include_usage"].(bool)
	}

	s.conversation = IsConversation(req) || (req.Image != nil && req.InboundEndpointType == catgen.EndpointTypeIDConversation)
	if !s.conversation && !s.wrote {
		s.delegated = true
	}
}

// ObserveRawStreamFrame handles observe raw stream frame.
func (s *streamEncoder) ObserveRawStreamFrame(eventType string, data []byte) {
	s.delegated = true
	if o, ok := s.inner.(protocol.RawStreamFrameObserver); ok {
		o.ObserveRawStreamFrame(eventType, data)
	}
}

// RewriteRawStreamFrame handles rewrite raw stream frame.
func (s *streamEncoder) RewriteRawStreamFrame(eventType string, data []byte) ([]byte, []string, error) {
	if r, ok := s.inner.(protocol.RawStreamFrameRewriter); ok {
		return r.RewriteRawStreamFrame(eventType, data)
	}
	return data, nil, nil
}

// OpenStream opens the response on the wrapped protocol encoder, which then encodes the rest of the stream: the
// opening events fix the identity and sequence that every later event continues.
func (s *streamEncoder) OpenStream(model string) ([]protocol.EncodedStreamEvent, error) {
	opener, ok := s.inner.(protocol.StreamOpener)
	if !ok || s.wrote {
		return nil, nil
	}
	if s.model == "" {
		s.model = model
	}
	events, err := opener.OpenStream(model)
	if err == nil && len(events) > 0 {
		s.delegated = true
	}
	return events, err
}

// StreamProgress repeats the in-progress event of a response opened on the wrapped encoder.
func (s *streamEncoder) StreamProgress() ([]protocol.EncodedStreamEvent, error) {
	opener, ok := s.inner.(protocol.StreamOpener)
	if !ok || !s.delegated {
		return nil, nil
	}
	return opener.StreamProgress()
}

// SuppressRawStreamFrame handles suppress raw stream frame.
func (s *streamEncoder) SuppressRawStreamFrame(eventType string, data []byte) bool {
	suppressor, ok := s.inner.(protocol.RawStreamFrameSuppressor)
	return ok && suppressor.SuppressRawStreamFrame(eventType, data)
}

var (
	_ protocol.StreamOpener             = (*streamEncoder)(nil)
	_ protocol.RawStreamFrameSuppressor = (*streamEncoder)(nil)
)

func (s *streamEncoder) imageStreamEvent(evt *canonical.StreamEvent) bool {
	if s.name != "openaicompat" {
		return false
	}
	t := evt.RawEventType
	if v := gjson.GetBytes(evt.RawData, "type"); v.Type == gjson.String {
		t = v.Str
	}
	return strings.HasPrefix(t, "image_generation.") || strings.HasPrefix(t, "image_edit.")
}

func (s *streamEncoder) prepareInner(evt *canonical.StreamEvent) (*protocol.PreparedStreamEvents, error) {
	if s.inner != nil {
		return s.inner.PrepareStreamEvents(evt)
	}
	encoded, err := protocol.EncodeStreamEvents(s.innerAdapter, evt)
	if err != nil {
		return nil, err
	}
	return protocol.NewPreparedStreamEvents(encoded, func() {}), nil
}

var includeUsageRequest = []byte(`{"stream_options":{"include_usage":true}}`)

func (s *streamEncoder) encoder() (*convert.StreamEncoder, error) {
	if s.enc != nil {
		return s.enc, nil
	}
	call := structure.Call{Model: s.model, Streaming: true, Endpoint: s.endpoint, ClientCodec: s.codec.ID(), ResponseID: s.responseID,
		ProjectGeminiThoughtSignature: s.projectGeminiThoughtSignature}
	if s.includeUsage {
		call.Request = &structure.Wire{Body: includeUsageRequest}
	}
	enc, err := s.codec.NewStreamEncoder(call)
	if err != nil {
		return nil, err
	}
	s.enc = enc
	return enc, nil
}

func (s *streamEncoder) codecID() string {
	if s.codec == nil {
		return ""
	}
	return s.codec.ID()
}

func part(t v4.LanguageModelStreamPartType) *composite.StreamEvent {
	return &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: t}}
}

func (s *streamEncoder) nextID() string {
	s.seq++
	return strconv.Itoa(s.seq)
}

func (s *streamEncoder) closeOpen() []*composite.StreamEvent {
	var out []*composite.StreamEvent
	switch s.open {
	case "text":
		p := part(v4.LanguageModelStreamPartTypeTextEnd)
		p.ID = ptr(s.partID)
		out = append(out, p)
	case "reasoning":
		p := part(v4.LanguageModelStreamPartTypeReasoningEnd)
		p.ID, p.ProviderMetadata = ptr(s.partID), s.reasoningMeta
		out = append(out, p)
	}
	s.open, s.partID, s.textIndex, s.reasoningMeta = "", "", 0, nil
	return out
}

func (s *streamEncoder) closeTool(id string) []*composite.StreamEvent {
	return s.closeToolWithTruncation(id, false)
}

func (s *streamEncoder) closeToolWithTruncation(id string, truncated bool) []*composite.StreamEvent {
	t := s.tools[id]
	if t == nil {
		return nil
	}
	delete(s.tools, id)
	s.toolOrder = slices.DeleteFunc(s.toolOrder, func(x string) bool { return x == id })
	if s.doneTools == nil {
		s.doneTools = map[string]bool{}
	}
	s.doneTools[id] = true
	if s.lastTool == id {
		s.lastTool = ""
	}
	end := part(v4.LanguageModelStreamPartTypeToolInputEnd)
	end.ID = ptr(id)
	call := part(v4.LanguageModelStreamPartTypeToolCall)
	args := string(t.args)
	interrupted := truncated && !t.freeform && !t.lowered && !structure.CompleteArguments(args)
	if t.lowered {

		args = canonical.FreeformToolInput(args)
	}
	switch {
	case t.freeform:

		args = string(mustRaw(args))
	case !interrupted && !gjson.Valid(args):
		args = "{}"
	}
	call.ToolCallID, call.ToolName, call.Input = ptr(id), ptr(t.name), ptr(args)
	call.Interrupted = interrupted
	call.ProviderMetadata = t.metadata(s.codecID())
	return []*composite.StreamEvent{end, call}
}

func (s *streamEncoder) closeTools() []*composite.StreamEvent {
	return s.closeToolsWithTruncation(false)
}

func (s *streamEncoder) closeToolsWithTruncation(truncated bool) []*composite.StreamEvent {
	var out []*composite.StreamEvent
	for _, id := range slices.Clone(s.toolOrder) {
		out = append(out, s.closeToolWithTruncation(id, truncated)...)
	}
	return out
}

func (t *openTool) metadata(codecID string) map[string]json.RawMessage {
	kv := map[string]any{}
	if t.freeform {
		kv["custom"] = true
	}
	if t.namespace != "" {
		kv["namespace"] = t.namespace
	}
	if t.itemID != "" {
		kv["itemId"] = t.itemID
	}
	md := options("openai", kv)
	if codecID == xaiResponsesCodec {
		md = mergeOptions(md, xaiNamespace, kv)
	}
	if t.signature != "" {
		md = mergeOptions(md, "google", map[string]any{"thoughtSignature": t.signature})
	}
	return md
}

func (s *streamEncoder) openPart(kind string, start v4.LanguageModelStreamPartType) []*composite.StreamEvent {
	if s.open == kind {
		return nil
	}
	out := append(s.closeOpen(), s.closeTools()...)
	s.open, s.partID = kind, s.nextID()
	p := part(start)
	p.ID = ptr(s.partID)
	return append(out, p)
}

func (s *streamEncoder) openTextPart(evt *canonical.StreamEvent) []*composite.StreamEvent {
	if s.open == "text" {
		if evt.Index != s.textIndex {
			s.partID, s.textIndex = s.nextID(), evt.Index
			p := part(v4.LanguageModelStreamPartTypeTextStart)
			p.ID = ptr(s.partID)
			return []*composite.StreamEvent{p}
		}
		return nil
	}
	out := s.openPart("text", v4.LanguageModelStreamPartTypeTextStart)
	s.textIndex = evt.Index
	return out
}

func streamCitationLossy(codecID string, c ext.Citation) (wirePath, reason string, ok bool) {
	hasURL := structure.Deref(c.URL) != ""
	switch codecID {
	case "anthropic_messages":
		if structure.IsGatewayCitation(c) || structure.IsAnthropicCitation(c.Native) {
			return "", "", false
		}
		return "content[].citations", "anthropic citations require native document_index or encrypted_index", true
	case "openai_responses":
		if hasURL || structure.IsResponsesAnnotation(c.Native, false) {
			return "", "", false
		}
		return "output[].content[].annotations", "responses annotations cannot carry foreign non-URL citation", true
	case xaiResponsesCodec:
		if hasURL || structure.IsResponsesAnnotation(c.Native, true) {
			return "", "", false
		}
		return "output[].content[].annotations", "xai responses annotations only support url_citation", true
	case "openai_chat":
		if hasURL {
			return "", "", false
		}
		return "choices[].delta.annotations", "chat completions annotations require a URL (url_citation)", true
	case "google_generate_content":
		if hasURL {
			return "", "", false
		}
		return "candidates[].groundingMetadata", "gemini groundingMetadata requires a source URI", true
	case "google_interactions":
		if hasURL {
			return "", "", false
		}
		return "steps[].content[].annotations", "google interactions url_citation requires a URL", true
	}
	return "", "", false
}

func (s *streamEncoder) contentParts(evt *canonical.StreamEvent) []*composite.StreamEvent {
	var out []*composite.StreamEvent
	for _, b := range evt.ReasoningDelta {
		r := b.Reasoning
		if r == nil {
			r = &canonical.ReasoningContent{Text: b.Text}
		}
		if r.RedactedData != "" {
			out = append(out, s.closeOpen()...)
			out = append(out, s.closeTools()...)
			id := s.nextID()
			start := part(v4.LanguageModelStreamPartTypeReasoningStart)
			start.ID, start.ProviderMetadata = ptr(id), reasoningMetadata(canonical.ContentBlock{Reasoning: r, ItemID: b.ItemID})
			end := part(v4.LanguageModelStreamPartTypeReasoningEnd)
			end.ID = ptr(id)
			out = append(out, start, end)
			continue
		}
		text := b.Text
		if text == "" {
			text = r.VisibleText()
		}
		out = append(out, s.openPart("reasoning", v4.LanguageModelStreamPartTypeReasoningStart)...)
		md := reasoningMetadata(canonical.ContentBlock{Reasoning: r, ItemID: b.ItemID})
		if s.codecID() == xaiResponsesCodec {
			xai := map[string]any{}
			if r.EncryptedContent != "" {
				xai["reasoningEncryptedContent"] = r.EncryptedContent
			}
			if b.ItemID != "" {
				xai["itemId"] = b.ItemID
			}
			md = mergeOptions(md, xaiNamespace, xai)
		}
		for k, v := range md {
			if s.reasoningMeta == nil {
				s.reasoningMeta = map[string]json.RawMessage{}
			}
			s.reasoningMeta[k] = v
		}
		if text != "" {
			p := part(v4.LanguageModelStreamPartTypeReasoningDelta)
			p.ID, p.Delta, p.ProviderMetadata = ptr(s.partID), ptr(text), md
			out = append(out, p)
		}
	}
	text := ""
	if evt.Delta != nil && evt.Delta.Text != "" {
		text = evt.Delta.Text
	} else {
		for _, b := range evt.ContentDelta {
			if b.Type == canonical.ContentTypeText {
				text += b.Text
			}
		}
	}
	if text != "" {
		out = append(out, s.openTextPart(evt)...)
		p := part(v4.LanguageModelStreamPartTypeTextDelta)
		p.ID, p.Delta = ptr(s.partID), ptr(text)
		out = append(out, p)
	}

	for _, blocks := range [][]canonical.ContentBlock{evt.MediaDelta, evt.ContentDelta} {
		for _, b := range blocks {
			if c, ok := outputFileContent(b); ok {
				p := part(v4.LanguageModelStreamPartTypeFile)
				p.MediaType = c.MediaType
				if c.Data.Type == v4.LanguageModelContentDataTypeURL {
					p.Data = &v4.LanguageModelStreamPartData{Type: v4.LanguageModelStreamPartDataTypeURL, URL: c.Data.URL}
				} else {
					p.Data = &v4.LanguageModelStreamPartData{Type: v4.LanguageModelStreamPartDataTypeData, Data: c.Data.Data}
				}
				out = append(out, p)
				continue
			}
			if b.Type != canonical.ContentTypeImage || b.Image == nil {
				continue
			}
			mt, data, isURL := imageFileData(b.Image)
			p := part(v4.LanguageModelStreamPartTypeFile)
			p.MediaType = ptr(mt)
			if isURL {
				p.Data = &v4.LanguageModelStreamPartData{Type: v4.LanguageModelStreamPartDataTypeURL, URL: ptr(data)}
			} else {
				p.Data = &v4.LanguageModelStreamPartData{Type: v4.LanguageModelStreamPartDataTypeData, Data: data}
			}
			out = append(out, p)
		}
	}
	for _, c := range evt.Citations {
		var ec ext.Citation
		switch {
		case c.SourceProtocol == canonical.CitationSourceGateway:

			ec = gatewayCitation(c)
		case richCitation(c):
			ec = extCitation(c)
		default:
			ec = ext.Citation{URL: optional(c.URL), Title: optional(c.Title)}
		}
		if wirePath, reason, lossy := streamCitationLossy(s.codecID(), ec); lossy {
			evt.FieldAudit = append(evt.FieldAudit, canonical.FieldAuditEntry{
				Direction: "response", EndpointID: s.endpoint, WireLocation: "json_body",
				WirePath: wirePath, Kind: canonical.FieldAuditKindLossy, Reason: reason,
			})
		}
		p := part(v4.LanguageModelStreamPartTypeSource)
		if c.URL != "" {
			p.SourceType, p.ID, p.URL = ptr(v4.LanguageModelStreamPartSourceTypeURL), ptr(c.URL), ptr(c.URL)
		} else {
			p.SourceType, p.ID, p.MediaType, p.Title = ptr(v4.LanguageModelStreamPartSourceTypeDocument), ptr(s.nextID()), ptr("text/plain"), ptr(c.Title)
		}
		if c.Title != "" {
			p.Title = ptr(c.Title)
		}
		p.Ext = &composite.StreamExt{Citation: []ext.Citation{ec}}
		out = append(out, p)
	}
	hasSlice := len(evt.ToolCallDelta) > 0
	tools := evt.ToolCallDelta
	if !hasSlice && evt.Delta != nil && evt.Delta.ToolCall != nil {
		tools = []canonical.ToolCallDelta{*evt.Delta.ToolCall}
	}
	sliceCloned := false
	for idx, tc := range tools {
		slot := -1
		if hasSlice {
			slot = idx
		}
		out = append(out, s.toolParts(tc, slot, &sliceCloned, evt.ItemID, evt)...)
	}
	out = append(out, s.audioParts(evt.AudioDelta)...)
	out = append(out, s.compactionParts(evt)...)
	return append(out, s.serverToolParts(evt)...)
}

func (s *streamEncoder) compactionParts(evt *canonical.StreamEvent) []*composite.StreamEvent {
	var out []*composite.StreamEvent
	for _, b := range evt.ProviderItems {
		if b.Type != canonical.ContentTypeCompaction || b.Compaction == nil {
			continue
		}
		out = append(out, s.closeOpen()...)
		out = append(out, s.closeTools()...)
		ns := "openai"
		if s.codecID() == xaiResponsesCodec {
			ns = xaiNamespace
		}
		kv := map[string]any{
			"type":             "compaction",
			"encryptedContent": b.Compaction.EncryptedContent,
		}
		itemID := b.ItemID
		if itemID == "" {
			itemID = evt.ItemID
		}
		if itemID != "" {
			kv["itemId"] = itemID
		}
		if md, ok := b.ProviderScopedFields[itemMetadataKey]; ok {
			kv["itemMetadata"] = md
		}
		if md, ok := b.ProviderScopedFields[itemMetadataPassthroughKey]; ok {
			kv["internalChatMessageMetadataPassthrough"] = md
		}
		if ph, ok := b.ProviderScopedFields[phaseKey]; ok {
			kv["phase"] = ph
		}
		if extra, ok := b.ProviderScopedFields[compactionExtraFieldsKey]; ok {
			kv["extra"] = extra
		}
		p := part(v4.LanguageModelStreamPartTypeCustom)
		p.Kind = ptr(ns + ".compaction")
		p.ProviderMetadata = options(ns, kv)
		if ns != "openai" {
			p.ProviderMetadata = mergeOptions(p.ProviderMetadata, "openai", kv)
		}
		out = append(out, p)
	}
	return out
}

func (s *streamEncoder) audioParts(a *canonical.AudioOutput) []*composite.StreamEvent {
	if a == nil || (a.Data == "" && a.Transcript == "") {
		return nil
	}
	out := append(s.closeOpen(), s.closeTools()...)
	openAI := s.name == "openaicompat" || s.name == "openairesponses"
	mediaType := a.MediaType
	if s.name == "gemini" && isPCM16MediaType(mediaType) {

		mediaType = geminiPCMMediaType
	}
	if a.Data != "" || openAI {
		p := part(v4.LanguageModelStreamPartTypeFile)
		p.MediaType = ptr(mediaType)
		p.Data = &v4.LanguageModelStreamPartData{Type: v4.LanguageModelStreamPartDataTypeData, Data: a.Data}
		x := &ext.AudioOutput{Data: a.Data}
		if a.ID != "" {
			x.ID = ptr(a.ID)
		}
		if mediaType != "" {
			x.MediaType = ptr(mediaType)
		}
		if openAI && a.Transcript != "" {
			x.Transcript = ptr(a.Transcript)
		}
		p.Ext = &composite.StreamExt{AudioOutput: x}
		out = append(out, p)
	}
	if !openAI && a.Transcript != "" {
		out = append(out, s.openPart("text", v4.LanguageModelStreamPartTypeTextStart)...)
		p := part(v4.LanguageModelStreamPartTypeTextDelta)
		p.ID, p.Delta = ptr(s.partID), ptr(a.Transcript)
		out = append(out, p)
	}
	return out
}

const geminiPCMMediaType = "audio/L16;codec=pcm;rate=24000"

func isPCM16MediaType(mediaType string) bool {
	mt, params, err := mime.ParseMediaType(mediaType)
	if err != nil {
		return false
	}
	if !strings.EqualFold(mt, "audio/pcm") && !strings.EqualFold(mt, "audio/L16") {
		return false
	}
	rate := params["rate"]
	return rate == "" || rate == "24000"
}

func (s *streamEncoder) serverToolParts(evt *canonical.StreamEvent) []*composite.StreamEvent {
	var out []*composite.StreamEvent
	started := evt.HasSubEvent(canonical.SubEventServerToolStarted)
	for _, b := range evt.ContentDelta {
		switch {
		case b.Type == canonical.ContentTypeServerToolCall && b.ServerToolCall != nil && b.ServerToolCall.ExecutedBy == canonical.ServerToolExecutedByGateway:
			c := b.ServerToolCall
			x := compositeServerCall(c, false)
			name := serverToolName(c.Name, c.Kind)
			input := string(c.Input)
			if input == "" {
				input = "{}"
			}
			if !s.serverCalls[c.ID] {
				if s.serverCalls == nil {
					s.serverCalls = map[string]bool{}
				}
				s.serverCalls[c.ID] = true
				out = append(out, s.closeOpen()...)
				out = append(out, s.closeTools()...)
				start := part(v4.LanguageModelStreamPartTypeToolInputStart)
				start.ID, start.ToolName, start.ProviderExecuted, start.ProviderMetadata = ptr(c.ID), ptr(name), ptr(true), gatewayCallMetadata(c)
				start.Ext = &composite.StreamExt{ServerToolCall: x}
				delta := part(v4.LanguageModelStreamPartTypeToolInputDelta)
				delta.ID, delta.Delta = ptr(c.ID), ptr(input)
				end := part(v4.LanguageModelStreamPartTypeToolInputEnd)
				end.ID = ptr(c.ID)
				out = append(out, start, delta, end)
			}
			if started {
				continue
			}
			call := part(v4.LanguageModelStreamPartTypeToolCall)
			call.ToolCallID, call.ToolName, call.Input, call.ProviderExecuted, call.ProviderMetadata = ptr(c.ID), ptr(name), ptr(input), ptr(true), gatewayCallMetadata(c)
			call.Ext = &composite.StreamExt{ServerToolCall: x}
			out = append(out, call)
		case b.Type == canonical.ContentTypeServerToolResult && b.ServerToolResult != nil && b.ServerToolResult.ExecutedBy == canonical.ServerToolExecutedByGateway:
			x := compositeServerResult(b.ServerToolResult, false)
			result := part(v4.LanguageModelStreamPartTypeToolResult)
			result.ToolCallID, result.ToolName, result.Result, result.ProviderExecuted = ptr(x.CallID), ptr(string(x.Kind)), resultValue(x), ptr(true)
			result.Ext = &composite.StreamExt{ServerToolResult: x}
			out = append(out, result)
		}
	}
	return out
}

func (s *streamEncoder) toolParts(tc canonical.ToolCallDelta, slot int, sliceCloned *bool, itemID string, evt *canonical.StreamEvent) []*composite.StreamEvent {
	var out []*composite.StreamEvent
	origID := tc.ID
	syncEvent := func(updated canonical.ToolCallDelta) {
		if evt == nil {
			return
		}
		if slot >= 0 && slot < len(evt.ToolCallDelta) {
			if !*sliceCloned {
				evt.ToolCallDelta = slices.Clone(evt.ToolCallDelta)
				*sliceCloned = true
			}
			evt.ToolCallDelta[slot] = updated
			if evt.Delta != nil && evt.Delta.ToolCall != nil {
				curID := evt.Delta.ToolCall.ID
				if (origID != "" && curID == origID) || (updated.ID != "" && curID == updated.ID) || (slot == 0 && curID == "") {
					cp := updated
					delta := *evt.Delta
					delta.ToolCall = &cp
					evt.Delta = &delta
				}
			}
			return
		}
		cp := updated
		var delta canonical.StreamDelta
		if evt.Delta != nil {
			delta = *evt.Delta
		}
		delta.ToolCall = &cp
		evt.Delta = &delta
	}
	restoredIdentity := false
	if orig, ok := s.restoredToolNames[tc.Name]; ok {
		tc.Name = orig
		restoredIdentity = true
	}
	if tc.Namespace == "" && tc.Name != "" {
		if target, ok := s.namespaceTargets[tc.Name]; ok {
			tc.Name = target.Name
			tc.Namespace = target.Namespace
			restoredIdentity = true
		}
	}
	if restoredIdentity {
		syncEvent(tc)
	}
	id := tc.ID
	if id == "" {
		id = s.lastTool
	}
	if id != "" && s.doneTools[id] {
		return nil
	}
	t := s.tools[id]
	if t == nil {
		out = append(out, s.closeOpen()...)
		if id == "" {
			id = "call_" + structure.GenerateID()
		}
		t = &openTool{name: tc.Name, freeform: tc.Freeform, namespace: tc.Namespace, itemID: itemID, signature: tc.Signature}
		s.markLoweredFreeform(t)
		if s.tools == nil {
			s.tools = map[string]*openTool{}
		}
		s.tools[id] = t
		s.toolOrder = append(s.toolOrder, id)
		start := part(v4.LanguageModelStreamPartTypeToolInputStart)
		start.ID, start.ToolName, start.ProviderMetadata = ptr(id), ptr(tc.Name), t.metadata(s.codecID())
		out = append(out, start)
	}
	s.lastTool = id
	if tc.Name != "" && t.name == "" {
		t.name = tc.Name
	}
	t.freeform = t.freeform || tc.Freeform
	if tc.Signature != "" {
		t.signature = tc.Signature
	}
	if t.lowered {
		t.bufferLoweredArguments(tc)
	} else if tc.Arguments != "" && (!tc.Complete || !t.argsSent) {
		if tc.Complete {
			t.args = []byte(tc.Arguments)
		} else {
			t.args = append(t.args, tc.Arguments...)
		}
		t.argsSent = true
		p := part(v4.LanguageModelStreamPartTypeToolInputDelta)
		p.ID, p.Delta = ptr(id), ptr(tc.Arguments)
		out = append(out, p)
	}
	if tc.Complete {
		if t != nil && t.lowered {
			completed := canonical.ToolCallDelta{
				ID: id, Name: t.name, Namespace: t.namespace,
				Freeform: true, Arguments: canonical.FreeformToolInput(string(t.args)), Complete: true, Signature: t.signature,
			}
			syncEvent(completed)
		}
		out = append(out, s.closeTool(id)...)
	}
	return out
}

func (s *streamEncoder) finishPart(evt *canonical.StreamEvent) []*composite.StreamEvent {
	stop := canonical.StopReason(evt.FinishReason)
	if evt.Delta != nil && evt.Delta.StopReason != "" {
		stop = evt.Delta.StopReason
	}
	truncated := stop != canonical.StopReasonToolUse
	out := append(s.closeOpen(), s.closeToolsWithTruncation(truncated)...)
	fin := part(v4.LanguageModelStreamPartTypeFinish)
	fin.FinishReason = ptr(compositeFinishReason(stop))
	var usage canonical.Usage
	if evt.Usage != nil {
		usage = *evt.Usage
	}
	tokens, x := CompositeUsage(usage)
	fin.SetUsage(composite.Usage{Tokens: tokens, Ext: x})
	s.finished = true
	return append(out, fin)
}

func (s *streamEncoder) parts(evt *canonical.StreamEvent) []*composite.StreamEvent {
	if s.finished {
		return nil
	}
	switch evt.Type {
	case canonical.StreamEventStart:
		var out []*composite.StreamEvent
		if evt.ResponseID != "" || evt.Model != "" {
			p := part(v4.LanguageModelStreamPartTypeResponseMetadata)
			if evt.ResponseID != "" {
				p.ID = ptr(evt.ResponseID)
			}
			if evt.Model != "" {
				p.ModelID = ptr(evt.Model)
			}
			out = append(out, p)
		}
		return append(out, s.contentParts(evt)...)
	case canonical.StreamEventDelta:
		if s.open == "text" && evt.Index == s.textIndex &&
			evt.Delta != nil && evt.Delta.Text != "" && evt.Delta.ToolCall == nil && evt.Delta.StopReason == "" &&
			len(evt.ReasoningDelta) == 0 && len(evt.MediaDelta) == 0 && len(evt.Citations) == 0 &&
			len(evt.ToolCallDelta) == 0 && evt.AudioDelta == nil && len(evt.ProviderItems) == 0 &&
			(len(evt.ContentDelta) == 0 || (len(evt.ContentDelta) == 1 && evt.ContentDelta[0].Type == canonical.ContentTypeText)) {
			p := part(v4.LanguageModelStreamPartTypeTextDelta)
			p.ID, p.Delta = ptr(s.partID), ptr(evt.Delta.Text)
			return []*composite.StreamEvent{p}
		}
		out := s.contentParts(evt)
		if evt.Delta != nil && evt.Delta.StopReason != "" && isMetadataOnly(evt) {

			out = append(out, s.finishPart(evt)...)
		}
		return out
	case canonical.StreamEventDone:
		return append(s.contentParts(evt), s.finishPart(evt)...)
	case canonical.StreamEventError:

		p := part(v4.LanguageModelStreamPartTypeError)
		e := map[string]any{"message": ""}
		if evt.Error != nil {
			e["message"] = evt.Error.Message
			if evt.Error.Type != "" {
				e["type"] = evt.Error.Type
			}
			if evt.Error.Code != "" {
				e["code"] = evt.Error.Code
			}
		}
		p.Error = mustRaw(e)
		s.finished = true
		return []*composite.StreamEvent{p}
	}
	return nil
}

// PrepareStreamEvents handles prepare stream events.
func (s *streamEncoder) PrepareStreamEvents(evt *canonical.StreamEvent) (*protocol.PreparedStreamEvents, error) {
	if evt == nil {
		return protocol.NewPreparedStreamEvents(nil, noopStreamCommit), nil
	}
	if !s.delegated && !s.wrote && !s.conversation && s.imageStreamEvent(evt) {
		s.delegated = true
	}
	if !s.delegated && !s.wrote && evt.HasSubEvent(canonical.SubEventGatewayCompaction) {

		s.delegated = true
	}
	if s.delegated {
		return s.prepareInner(evt)
	}
	if s.model == "" && evt.Model != "" {
		s.model = evt.Model
	}

	if evt.Type == canonical.StreamEventDone {
		var lowered []canonical.ToolCallDelta
		for _, id := range s.toolOrder {
			t := s.tools[id]
			if t != nil && t.lowered {
				lowered = append(lowered, canonical.ToolCallDelta{
					ID: id, Name: t.name, Namespace: t.namespace,
					Freeform: true, Arguments: canonical.FreeformToolInput(string(t.args)), Complete: true, Signature: t.signature,
				})
			}
		}
		if len(lowered) > 0 {
			evt.ToolCallDelta = append(slices.Clone(evt.ToolCallDelta), lowered...)
			if evt.Delta != nil {
				delta := *evt.Delta
				cp := evt.ToolCallDelta[len(evt.ToolCallDelta)-1]
				delta.ToolCall = &cp
				evt.Delta = &delta
			}
		}
	}
	wasFinished := s.finished
	parts := s.parts(evt)
	if len(parts) == 0 {
		return protocol.NewPreparedStreamEvents(nil, noopStreamCommit), nil
	}
	enc, err := s.encoder()
	if err != nil {
		return nil, err
	}
	var frames []structure.Frame
	if len(parts) == 1 && !(s.finished && !wasFinished) {
		frames, err = enc.Encode(parts[0])
		if err != nil {
			return nil, err
		}
	} else {
		for _, p := range parts {
			f, err := enc.Encode(p)
			if err != nil {
				return nil, err
			}
			frames = append(frames, f...)
		}
		if s.finished && !wasFinished {
			f, err := enc.Close()
			if err != nil {
				return nil, err
			}
			frames = append(frames, f...)
		}
	}
	s.wrote = s.wrote || len(frames) > 0
	encoded := make([]protocol.EncodedStreamEvent, 0, len(frames))
	hasItem := false
	for _, f := range frames {
		data := f.Data
		if s.previousID != "" && s.name == "openairesponses" && mayContainJSON(data, responseKeyBytes) && gjson.GetBytes(data, "response").IsObject() {
			if data, err = sjson.SetBytes(data, "response.previous_response_id", s.previousID); err != nil {
				return nil, err
			}
		}
		if !hasItem && mayContainJSON(data, itemKeyPrefix) {
			hasItem = true
		}
		encoded = append(encoded, protocol.EncodedStreamEvent{EventName: f.Event, Data: data})
	}
	if !hasItem {
		return protocol.NewPreparedStreamEvents(encoded, noopStreamCommit), nil
	}
	return protocol.NewPreparedStreamEvents(encoded, func() { stampIdentity(evt, encoded) }), nil
}

func stampIdentity(evt *canonical.StreamEvent, encoded []protocol.EncodedStreamEvent) {
	itemID, callID := "", ""
	for _, e := range encoded {
		if !mayContainJSON(e.Data, itemKeyPrefix) {
			continue
		}
		v := gjson.Parse(jsonview.Of(e.Data))
		if id := v.Get("item_id").String(); id != "" {
			itemID = id
		}
		if item := v.Get("item"); item.IsObject() {
			if id := item.Get("id").String(); id != "" {
				itemID = id
			}
			if c := item.Get("call_id").String(); c != "" {
				callID = c
			}
		}
	}
	if itemID != "" {
		evt.ItemID = itemID
		for i := range evt.ProviderItems {
			if evt.ProviderItems[i].Type == canonical.ContentTypeCompaction && evt.ProviderItems[i].ItemID == "" {
				evt.ProviderItems[i].ItemID = itemID
			}
		}
	}
	if callID == "" {
		return
	}
	if evt.Delta != nil && evt.Delta.ToolCall != nil && evt.Delta.ToolCall.ID == "" {
		evt.Delta.ToolCall.ID = callID
	}
	for i := range evt.ToolCallDelta {
		if evt.ToolCallDelta[i].ID == "" {
			evt.ToolCallDelta[i].ID = callID
		}
	}
}
