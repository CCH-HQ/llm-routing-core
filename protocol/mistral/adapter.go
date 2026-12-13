// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package mistral provides mistral primitives.
package mistral

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	mistralchat "github.com/CCH-HQ/llm-routing-core/convert/mistral_chat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/audiovendor"
	"github.com/CCH-HQ/llm-routing-core/protocol/embedrerank"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/protocol/openaicompat"
	"github.com/CCH-HQ/llm-routing-core/protocol/rawview"
	"github.com/CCH-HQ/llm-routing-core/protocol/vendorformat"
)

const AdapterName = "mistral"

const (
	operationModerationCreate = "moderation.create"
	operationVoiceList        = "audio.voice.list"
	voiceListEndpointKey      = "mistral.audio.voice.list"
	operationChatCreate       = "conversation.chat_completions.create"
	chatModerationEndpointKey = "mistral.moderation.create~chat"
	chatEndpointKey           = "mistral.conversation.chat_completions.create"
)

var (
	_ protocol.Adapter                      = (*Adapter)(nil)
	_ protocol.OperationResponseDecoder     = (*Adapter)(nil)
	_ protocol.OperationResponseFactsReader = (*Adapter)(nil)
	_ protocol.OperationRequestContent      = (*Adapter)(nil)
	_ protocol.EndpointBinder               = (*Adapter)(nil)
	_ protocol.ResponseViewReader           = (*Adapter)(nil)
	_ protocol.ResponseFactsReader          = (*Adapter)(nil)
	_ protocol.StreamFrameReaderFactory     = (*Adapter)(nil)
	_ protocol.StreamOutputReader           = (*Adapter)(nil)
)

type Adapter struct {
	vendorformat.Base
	moderation    *openaicompat.Adapter
	requestFormat string
	endpoint      string
}

// NewAdapter constructs and initializes a adapter.
func NewAdapter() *Adapter {
	return &Adapter{
		Base:          vendorformat.Base{FormatName: AdapterName},
		moderation:    openaicompat.NewAdapter(),
		requestFormat: vendorformat.ModerationFormatMistral,
	}
}
func (a *Adapter) Capabilities() protocol.Capabilities {
	if a.endpoint == chatEndpointKey {
		return protocol.Capabilities{Buffered: true, Streaming: true}
	}
	return a.Base.Capabilities()
}

func moderationOperation(operationID string) bool {
	return operationID == operationModerationCreate
}

// DecodeRequest decodes request from wire format.
func (a *Adapter) DecodeRequest(body []byte, headers http.Header) (*canonical.Request, error) {
	if a.endpoint == voiceListEndpointKey {
		return &canonical.Request{OperationID: operationVoiceList, InboundOperation: operationVoiceList, InboundSDKType: AdapterName, InboundRequestFormat: AdapterName, InboundEndpointType: "audio", Transport: "http"}, nil
	}
	if a.endpoint != chatEndpointKey {
		return a.Base.DecodeRequest(body, headers)
	}
	if !jsonfacts.Readable(body) {
		return nil, fmt.Errorf("mistral: invalid JSON request body")
	}
	doc := gjson.Parse(jsonfacts.BodyView(body))
	if !doc.IsObject() {
		return nil, fmt.Errorf("mistral: request body must be a JSON object")
	}
	req := &canonical.Request{
		Operation:            canonical.OperationGenerate,
		OperationID:          operationChatCreate,
		InboundSDKType:       AdapterName,
		InboundRequestFormat: AdapterName,
		InboundEndpointType:  "conversation",
		InboundOperation:     operationChatCreate,
		Transport:            "http",
		ClientFormat:         canonical.FormatMistral,
		Model:                strings.Clone(doc.Get("model").String()),
		Stream:               doc.Get("stream").Bool(),
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	jsonfacts.ApplyDuplicateKeyFacts(req, body)
	return req, nil
}

// DecodeResponse decodes response from wire format.
func (a *Adapter) DecodeResponse(body []byte, headers http.Header) (*canonical.Response, error) {
	if a.endpoint == voiceListEndpointKey {
		resp, err := voiceListFacts(body, headers)
		if err != nil {
			return nil, err
		}
		resp.Shallow = false
		resp.ProviderScopedFields = map[string]any{"provider.mistral.voices": json.RawMessage(append([]byte(nil), body...))}
		return resp, nil
	}
	if a.endpoint == chatEndpointKey {
		resp, _, err := a.ReadResponseFacts(body, headers)
		return resp, err
	}
	if msg, isErr := mistralchat.ParseUpstreamError(gjson.Parse(jsonview.Of(body))); isErr {
		return nil, fmt.Errorf("mistral error: %s", msg)
	}
	return nil, fmt.Errorf("mistral decode response: the outbound operation is required")
}

// DecodeOperationResponse decodes operation response from wire format.
func (a *Adapter) DecodeOperationResponse(operationID string, body []byte, headers http.Header) (*canonical.Response, error) {
	if moderationOperation(operationID) {
		resp, err := a.moderation.DecodeOperationResponse(operationModerationCreate, body, headers)
		if err != nil {
			return nil, err
		}
		resp.Resource.OperationID = operationID
		return resp, nil
	}
	return a.DecodeResponse(body, headers)
}

// ReadResponseFacts handles read response facts.
func (a *Adapter) ReadResponseFacts(body []byte, headers http.Header) (*canonical.Response, bool, error) {
	if a.endpoint == voiceListEndpointKey {
		resp, err := voiceListFacts(body, headers)
		return resp, true, err
	}
	if !jsonfacts.Readable(body) {
		return nil, true, fmt.Errorf("mistral: response is not a JSON object")
	}
	doc := gjson.Parse(jsonview.Of(body))
	if msg, isErr := mistralchat.ParseUpstreamError(doc); isErr {
		return nil, true, fmt.Errorf("mistral error: %s", msg)
	}
	if !doc.Get("choices").IsArray() {
		return nil, true, fmt.Errorf("mistral: response does not contain choices")
	}
	u := doc.Get("usage")
	inTok := u.Get("prompt_tokens").Int()
	cached := u.Get("prompt_tokens_details.cached_tokens").Int()
	outTok := u.Get("completion_tokens").Int()
	id := strings.Clone(doc.Get("id").String())
	return &canonical.Response{
		Shallow:            true,
		RawHeaders:         headers.Clone(),
		ID:                 id,
		ProviderResponseID: id,
		Model:              strings.Clone(doc.Get("model").String()),
		StopReason:         canonicalChatStopReason(doc.Get("choices.0.finish_reason").String()),
		Usage: canonical.Usage{
			InputTokens:     max(inTok-cached, 0),
			CacheReadTokens: cached,
			OutputTokens:    outTok,
			TotalTokens:     inTok + outTok,
		},
	}, true, nil
}

// ReadOperationResponseFacts handles read operation response facts.
func (a *Adapter) ReadOperationResponseFacts(operationID string, body []byte, headers http.Header) (*canonical.Response, bool, error) {
	if a.endpoint == voiceListEndpointKey && operationID == operationVoiceList {
		return a.ReadResponseFacts(body, headers)
	}
	if moderationOperation(operationID) {
		resp, handled, err := a.moderation.ReadOperationResponseFacts(operationModerationCreate, body, headers)
		if err != nil || !handled {
			return nil, handled, err
		}
		if resp == nil {
			return nil, true, fmt.Errorf("mistral read response facts: the moderation reader returned no response")
		}
		resp.Resource.OperationID = operationID
		return resp, true, nil
	}
	if operationID == operationChatCreate || a.endpoint == chatEndpointKey {
		return a.ReadResponseFacts(body, headers)
	}
	return nil, false, nil
}

// ReadResponseView handles read response view.
func (a *Adapter) ReadResponseView(body []byte) *rawview.Request {
	view := &rawview.Request{}
	if !jsonfacts.Readable(body) {
		return view
	}
	msg := rawview.Message{Role: canonical.RoleAssistant}
	m := gjson.Parse(jsonfacts.BodyView(body)).Get("choices.0.message")
	c := m.Get("content")
	if c.Type == gjson.String && c.Str != "" {
		msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(c.Str))})
	} else if c.IsArray() {
		c.ForEach(func(_, item gjson.Result) bool {
			switch item.Get("type").String() {
			case "thinking":
				var sb strings.Builder
				item.Get("thinking").ForEach(func(_, sub gjson.Result) bool {
					sb.WriteString(sub.Get("text").String())
					return true
				})
				if sb.Len() > 0 {
					t := jsondoc.Plain(sb.String())
					msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeReasoning, Text: t, Reasoning: &rawview.Reasoning{Text: t}})
				}
			case "text", "":
				if s := item.Get("text").String(); s != "" {
					msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(s))})
				}
			}
			return true
		})
	}
	m.Get("tool_calls").ForEach(func(_, tc gjson.Result) bool {
		msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeToolCall, ToolCall: &rawview.ToolCall{
			Name:      strings.Clone(tc.Get("function.name").String()),
			Arguments: jsondoc.Plain(strings.Clone(tc.Get("function.arguments").String())),
		}})
		return true
	})
	view.Messages = append(view.Messages, msg)
	return view
}

func canonicalChatStopReason(raw string) canonical.StopReason {
	switch raw {
	case "stop":
		return canonical.StopReasonEnd
	case "length", "model_length":
		return canonical.StopReasonMaxTokens
	case "tool_calls":
		return canonical.StopReasonToolUse
	case "error":
		return canonical.StopReason("error")
	default:
		return canonical.StopReason(raw)
	}
}

// EncodeResponse encodes response into wire format.
func (a *Adapter) EncodeResponse(resp *canonical.Response) ([]byte, error) {
	if a.endpoint == voiceListEndpointKey && resp != nil && resp.Resource.OperationID == operationVoiceList {
		if body, ok := resp.ProviderScopedFields["provider.mistral.voices"].(json.RawMessage); ok {
			return body, nil
		}
		return nil, fmt.Errorf("mistral voice list is missing its page of voices")
	}
	if resp == nil || !moderationOperation(resp.Resource.OperationID) {
		return nil, fmt.Errorf("mistral encode response: only moderation responses can be encoded directly")
	}
	return vendorformat.EncodeMistralModerationResponse(resp)
}

// DecodeOperationRequestContent decodes operation request content from wire format.
func (a *Adapter) DecodeOperationRequestContent(operationID string, body []byte, req *canonical.Request) (bool, error) {
	if operationID != operationModerationCreate {
		return false, nil
	}
	moderation, _, err := vendorformat.DecodeModerationRequest(a.requestFormat, body)
	if err != nil {
		return true, err
	}
	req.ModerationInput = moderation
	return true, nil
}

// EncodeRequest encodes request into wire format.
func (a *Adapter) EncodeRequest(req *canonical.Request) ([]byte, error) {
	if a.endpoint == voiceListEndpointKey && req != nil && req.OperationID == operationVoiceList {
		return nil, nil
	}
	if req == nil || req.ModerationInput == nil {
		return nil, fmt.Errorf("mistral encode request: only moderation requests can be encoded directly")
	}
	body, err := vendorformat.EncodeModerationRequest(a.requestFormat, req.Model, req.ModerationInput)
	if err != nil {
		return nil, err
	}
	vendorformat.ModerationMetadataAudit(req, a.requestFormat)
	return body, nil
}

func voiceListFacts(body []byte, headers http.Header) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) || !gjson.GetBytes(body, "items").IsArray() {
		return nil, fmt.Errorf("mistral voice list response requires an items array")
	}
	return &canonical.Response{Shallow: true, RawHeaders: headers.Clone(), Resource: canonical.CanonicalResource{OperationID: operationVoiceList}}, nil
}

// ForEndpoint handles for endpoint.
func (a *Adapter) ForEndpoint(key string) (protocol.Adapter, error) {
	if key == chatModerationEndpointKey {
		bound := *a
		bound.endpoint = key
		bound.requestFormat = vendorformat.ModerationFormatMistralChat
		return &bound, nil
	}
	if key == chatEndpointKey {
		bound := *a
		bound.endpoint = key
		return &bound, nil
	}
	if bound, ok, err := audiovendor.Bind(key, a); ok || err != nil {
		return bound, err
	}
	if embedrerank.Handles(key) {
		return embedrerank.Bind(a, key)
	}
	ep, ok := catalog.EndpointByID(key)
	if !ok || ep.Format != AdapterName {
		return nil, fmt.Errorf("mistral: unsupported endpoint %q", key)
	}
	bound := *a
	bound.endpoint = ep.Key
	return &bound, nil
}

// DecodeStreamEvent decodes stream event from wire format.
func (a *Adapter) DecodeStreamEvent(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	if a.endpoint != chatEndpointKey {
		return a.Base.DecodeStreamEvent(eventType, data)
	}
	return []*canonical.StreamEvent{readMistralFrame(eventType, data)}, nil
}

// EncodeStreamEvent encodes stream event into wire format.
func (a *Adapter) EncodeStreamEvent(evt *canonical.StreamEvent) (string, []byte, error) {
	if evt.RawDataPassthroughAllowed(AdapterName) {
		return evt.RawEventType, evt.RawData, nil
	}
	switch evt.Type {
	case canonical.StreamEventDone, canonical.StreamEventPing, canonical.StreamEventStart:
		return "", nil, nil
	}
	return "", nil, fmt.Errorf("mistral encode stream: only mistral frames can be written directly")
}

// NewStreamFrameReader constructs and initializes a stream frame reader.
func (a *Adapter) NewStreamFrameReader() protocol.StreamFrameReader { return frameReader{} }

type frameReader struct{}

func (frameReader) ReadStreamFrame(eventType string, data []byte) (*canonical.StreamEvent, bool) {
	return readMistralFrame(eventType, data), true
}

func (frameReader) DecodeStreamFrame(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	return []*canonical.StreamEvent{readMistralFrame(eventType, data)}, nil
}

func readMistralFrame(eventType string, data []byte) *canonical.StreamEvent {
	evt := &canonical.StreamEvent{Type: canonical.StreamEventDelta, RawEventType: eventType, RawData: data, SourceProtocol: AdapterName}
	if strings.TrimSpace(string(data)) == "[DONE]" {
		evt.Type = canonical.StreamEventDone
		return evt
	}
	if !jsonfacts.Readable(data) {
		evt.Type = canonical.StreamEventPing
		return evt
	}
	v := gjson.Parse(jsonfacts.BodyView(data))
	if msg, isErr := mistralchat.ParseUpstreamError(v); isErr {
		evt.Type = canonical.StreamEventError
		evt.Error = &canonical.StreamError{Message: strings.Clone(msg)}
		return evt
	}
	evt.ResponseID = strings.Clone(v.Get("id").String())
	evt.ProviderResponseID = evt.ResponseID
	evt.Model = strings.Clone(v.Get("model").String())
	if fr := v.Get("choices.0.finish_reason").String(); fr != "" {
		stop := canonicalChatStopReason(fr)
		evt.Delta = &canonical.StreamDelta{StopReason: stop}
		evt.FinishReason = string(stop)
	}
	return evt
}

var outputKinds = map[structure.OutputKind]canonical.ContentType{
	structure.OutputText:      canonical.ContentTypeText,
	structure.OutputReasoning: canonical.ContentTypeReasoning,
	structure.OutputToolCall:  canonical.ContentTypeToolCall,
}

// ReadStreamOutput handles read stream output.
func (a *Adapter) ReadStreamOutput(eventType string, data []byte) []protocol.StreamOutputFragment {
	frags := mistralchat.ReadStreamOutput(eventType, data)
	out := make([]protocol.StreamOutputFragment, 0, len(frags))
	for _, f := range frags {
		out = append(out, protocol.StreamOutputFragment{Key: f.Key, Type: outputKinds[f.Kind], Name: strings.Clone(f.Name), Text: strings.Clone(f.Text)})
	}
	return out
}

type mistralError struct {
	Object  string  `json:"object"`
	Message string  `json:"message"`
	Type    string  `json:"type"`
	Param   *string `json:"param"`
	Code    *string `json:"code"`
}

// EncodeError encodes error into wire format.
func (a *Adapter) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	if err := protocol.CheckErrorStatus(statusCode); err != nil {
		return nil, err
	}
	if body, ok := vendorformat.StructuredDetail(clientError.Message); ok {
		return body, nil
	}
	out := mistralError{Object: "error", Message: clientError.Message, Type: clientError.Type}
	if out.Type == "" {
		out.Type = errorTypeForStatus(statusCode)
	}
	if clientError.Code != "" {
		code := clientError.Code
		out.Code = &code
	}
	return json.Marshal(out)
}

func errorTypeForStatus(statusCode int) string {
	switch statusCode {
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusNotFound:
		return "not_found_error"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	}
	if statusCode < http.StatusInternalServerError {
		return "invalid_request_error"
	}
	return "server_error"
}
