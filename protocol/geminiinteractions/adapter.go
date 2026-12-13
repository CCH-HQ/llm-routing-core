// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package geminiinteractions provides geminiinteractions primitives.
package geminiinteractions

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	googleinteractions "github.com/CCH-HQ/llm-routing-core/convert/google_interactions"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/protocol/rawview"
	"github.com/CCH-HQ/llm-routing-core/protocol/taskformat"
)

const AdapterName = "google_interactions"

const (
	createOperation = "conversation.interactions.create"

	interactionsResource = "interactions/"

	doneSentinel = "[DONE]"

	systemCarrier = "system_instruction"
)

type Adapter struct {
	resource string
}

var (
	_ protocol.Adapter                  = (*Adapter)(nil)
	_ protocol.EndpointBinder           = (*Adapter)(nil)
	_ protocol.ResponseFactsReader      = (*Adapter)(nil)
	_ protocol.ResponseViewReader       = (*Adapter)(nil)
	_ protocol.StreamOutputReader       = (*Adapter)(nil)
	_ protocol.StreamFrameReaderFactory = (*Adapter)(nil)
)

// NewAdapter constructs and initializes a adapter.
func NewAdapter() *Adapter { return &Adapter{} }

// ForEndpoint handles for endpoint.
func (a *Adapter) ForEndpoint(key string) (protocol.Adapter, error) {
	ep, ok := catalog.EndpointByID(key)
	if !ok {
		return nil, fmt.Errorf("%s: catalog endpoint %q not found", AdapterName, key)
	}
	if ep.Format != AdapterName {
		return nil, fmt.Errorf("%s: endpoint %q has format %s", AdapterName, key, ep.Format)
	}
	if ep.EndpointType == "evaluation" {
		return newDecisionsAdapter(), nil
	}
	if taskformat.TaskEndpointType(ep.EndpointType) {
		return taskformat.Compose(&Adapter{}).(*taskformat.Composed).ForEndpoint(key)
	}
	if catalog.StoredConversationOperation(ep) {
		return &Adapter{resource: ep.Operation}, nil
	}
	return &Adapter{}, nil
}

// Name returns the stable identifier of this component.
func (a *Adapter) Name() string { return AdapterName }

// Capabilities handles capabilities.
func (a *Adapter) Capabilities() protocol.Capabilities {
	return protocol.Capabilities{Buffered: true, Streaming: true}
}

func interactionID(path string) (id string, ok bool) {
	version, rest, found := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if !found || !catalog.IsAPIVersionSegment(version) {
		return "", false
	}
	if rest, found = strings.CutPrefix(rest, interactionsResource); !found {
		return "", false
	}
	id = strings.TrimSuffix(rest, "/cancel")
	return id, id != "" && !strings.Contains(id, "/")
}

// DecodeRequest decodes request from wire format.
func (a *Adapter) DecodeRequest(body []byte, headers http.Header) (*canonical.Request, error) {
	req := &canonical.Request{
		Operation:            canonical.OperationGenerate,
		OperationID:          createOperation,
		InboundSDKType:       "google",
		InboundRequestFormat: "Google Interactions",
		InboundEndpointType:  "conversation",
		InboundOperation:     createOperation,
		Transport:            "http",
		ClientFormat:         canonical.FormatGoogleInteractions,
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	if id, ok := interactionID(headers.Get("X-Gateway-Request-Path")); ok {
		if a.resource == "" {
			return nil, fmt.Errorf("decode google interactions request: the adapter is not bound to the endpoint of interaction %s (protocol.BindEndpoint)", id)
		}
		req.Operation, req.OperationID, req.InboundOperation = canonical.OperationResource, a.resource, a.resource
		req.Session.PreviousResponseID = id
		return req, nil
	}
	if !jsonfacts.Readable(body) {
		return nil, fmt.Errorf("decode google interactions request: the body is not a JSON object")
	}
	doc := gjson.Parse(jsonfacts.BodyView(body))
	if !doc.IsObject() {
		return nil, fmt.Errorf("decode google interactions request: the body is not a JSON object")
	}
	jsonfacts.ApplyDuplicateKeyFacts(req, body)
	jsonfacts.AddUnknownFields(req, jsonfacts.UnknownSpecsFromRoot(doc, knownRequestMember))
	req.Model = strings.Clone(doc.Get("model").String())
	req.Stream = doc.Get("stream").Bool()
	req.ServiceTier = strings.Clone(doc.Get("service_tier").String())
	if prev := doc.Get("previous_interaction_id"); prev.Type == gjson.String {
		req.Session.PreviousResponseID = strings.Clone(strings.TrimSpace(prev.Str))
	}
	if store := doc.Get("store"); store.IsBool() {
		v := store.Bool()
		req.Session.Store = &v
	}
	if system := doc.Get("system_instruction"); system.Type == gjson.String && system.Str != "" {
		req.SystemPrompt = strings.Clone(system.Str)
		req.SystemInstruction = canonical.SystemInstruction{
			Blocks:         []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: req.SystemPrompt}},
			NativeCarrier:  systemCarrier,
			SourceLocation: "$." + systemCarrier,
		}
	}
	return req, nil
}

// EncodeRequest encodes request into wire format.
func (a *Adapter) EncodeRequest(_ *canonical.Request) ([]byte, error) {
	return nil, fmt.Errorf("%s encode request: requests are encoded by the conversion engine or passed through", AdapterName)
}

// DecodeResponse decodes response from wire format.
func (a *Adapter) DecodeResponse(body []byte, headers http.Header) (*canonical.Response, error) {
	resp, _, err := a.ReadResponseFacts(body, headers)
	return resp, err
}

// ReadResponseFacts handles read response facts.
func (a *Adapter) ReadResponseFacts(body []byte, headers http.Header) (*canonical.Response, bool, error) {
	resp := &canonical.Response{Shallow: true, RawHeaders: headers.Clone()}
	if len(strings.TrimSpace(string(body))) == 0 {
		return resp, true, nil
	}
	if !jsonfacts.Readable(body) {
		return nil, true, fmt.Errorf("decode google interactions response: the body is not a JSON object")
	}
	doc := gjson.Parse(jsonfacts.BodyView(body))
	if !doc.IsObject() {
		return nil, true, fmt.Errorf("decode google interactions response: the body is not a JSON object")
	}
	resp.ID = strings.Clone(doc.Get("id").String())
	resp.ProviderResponseID = resp.ID
	resp.Model = strings.Clone(doc.Get("model").String())
	resp.StopReason = stopReason(doc.Get("status").String(), hasFunctionCall(doc.Get("steps")))
	return resp, true, nil
}

func hasFunctionCall(steps gjson.Result) bool {
	found := false
	steps.ForEach(func(_, s gjson.Result) bool {
		found = s.Get("type").String() == "function_call"
		return !found
	})
	return found
}

func stopReason(status string, functionCall bool) canonical.StopReason {
	switch googleinteractions.MapFinishReason(status, functionCall) {
	case "stop":
		return canonical.StopReasonEnd
	case "tool-calls":
		return canonical.StopReasonToolUse
	case "length":
		return canonical.StopReasonMaxTokens
	case "error":
		return canonical.StopReason("error")
	}
	return ""
}

// EncodeResponse encodes response into wire format.
func (a *Adapter) EncodeResponse(_ *canonical.Response) ([]byte, error) {
	return nil, fmt.Errorf("%s encode response: responses are encoded by the conversion engine or passed through", AdapterName)
}

// DecodeStreamEvent decodes stream event from wire format.
func (a *Adapter) DecodeStreamEvent(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	return []*canonical.StreamEvent{readFrame(eventType, data)}, nil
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
	return "", nil, fmt.Errorf("%s encode stream: only %s frames can be written", AdapterName, AdapterName)
}

// NewStreamFrameReader constructs and initializes a stream frame reader.
func (a *Adapter) NewStreamFrameReader() protocol.StreamFrameReader { return frameReader{} }

type frameReader struct{}

// ReadStreamFrame handles read stream frame.
func (frameReader) ReadStreamFrame(eventType string, data []byte) (*canonical.StreamEvent, bool) {
	return readFrame(eventType, data), true
}

// DecodeStreamFrame decodes stream frame from wire format.
func (frameReader) DecodeStreamFrame(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	return []*canonical.StreamEvent{readFrame(eventType, data)}, nil
}

func readFrame(eventType string, data []byte) *canonical.StreamEvent {
	evt := &canonical.StreamEvent{Type: canonical.StreamEventDelta, RawEventType: eventType, RawData: data, SourceProtocol: AdapterName}
	if string(bytes.TrimSpace(data)) == doneSentinel {
		evt.Type = canonical.StreamEventDone
		return evt
	}
	if !jsonfacts.Readable(data) {
		evt.Type = canonical.StreamEventPing
		return evt
	}
	v := gjson.Parse(jsonfacts.BodyView(data))
	kind := v.Get("event_type").String()
	if kind == "" {
		kind = eventType
	}
	switch kind {
	case "interaction.created", "interaction.completed", "interaction.complete":
		interaction := v.Get("interaction")
		evt.ResponseID = strings.Clone(interaction.Get("id").String())
		evt.ProviderResponseID = evt.ResponseID
		evt.Model = strings.Clone(interaction.Get("model").String())
		if kind == "interaction.completed" || kind == "interaction.complete" {
			stop := stopReason(interaction.Get("status").String(), hasFunctionCall(interaction.Get("steps")))
			evt.Delta = &canonical.StreamDelta{StopReason: stop}
			evt.FinishReason = string(stop)
		}
	case "interaction.status_update":
		evt.ResponseID = strings.Clone(v.Get("interaction_id").String())
		evt.ProviderResponseID = evt.ResponseID
	case "error":
		evt.Type = canonical.StreamEventError
		code := strings.Clone(v.Get("error.code").String())
		evt.Error = &canonical.StreamError{Type: code, Code: code, Message: strings.Clone(v.Get("error.message").String())}
	}
	return evt
}

// OutboundPath handles outbound path.
func (a *Adapter) OutboundPath(_ canonical.Operation) string { return "" }

// OutboundHeaders handles outbound headers.
func (a *Adapter) OutboundHeaders(_ *canonical.Request) http.Header { return http.Header{} }

// EncodeError encodes error into wire format.
// See https://ai.google.dev/gemini-api/docs/api-errors
func (a *Adapter) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	if err := protocol.CheckErrorStatus(statusCode); err != nil {
		return nil, err
	}
	return googleinteractions.EncodeError(statusCode, clientError.Message)
}

// ReadResponseView handles read response view.
func (a *Adapter) ReadResponseView(body []byte) *rawview.Request {
	view := &rawview.Request{}
	if !jsonfacts.Readable(body) {
		return view
	}
	msg := rawview.Message{Role: canonical.RoleAssistant}
	gjson.Parse(jsonfacts.BodyView(body)).Get("steps").ForEach(func(_, s gjson.Result) bool {
		switch s.Get("type").String() {
		case "model_output":
			s.Get("content").ForEach(func(_, b gjson.Result) bool {
				if b.Get("type").String() == "text" {
					msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(b.Get("text").String()))})
				}
				return true
			})
		case "thought":
			s.Get("summary").ForEach(func(_, b gjson.Result) bool {
				text := jsondoc.Plain(strings.Clone(b.Get("text").String()))
				msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeReasoning, Text: text, Reasoning: &rawview.Reasoning{Text: text}})
				return true
			})
		case "function_call":
			msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeToolCall, ToolCall: &rawview.ToolCall{
				Name:      strings.Clone(s.Get("name").String()),
				Arguments: jsondoc.Plain(strings.Clone(s.Get("arguments").Raw)),
			}})
		}
		return true
	})
	view.Messages = append(view.Messages, msg)
	return view
}

var outputKinds = map[structure.OutputKind]canonical.ContentType{
	structure.OutputText:      canonical.ContentTypeText,
	structure.OutputReasoning: canonical.ContentTypeReasoning,
	structure.OutputToolCall:  canonical.ContentTypeToolCall,
}

// ReadStreamOutput handles read stream output.
func (a *Adapter) ReadStreamOutput(eventType string, data []byte) []protocol.StreamOutputFragment {
	fragments := googleinteractions.ReadStreamOutput(eventType, data)
	out := make([]protocol.StreamOutputFragment, 0, len(fragments))
	for _, f := range fragments {
		out = append(out, protocol.StreamOutputFragment{Key: f.Key, Type: outputKinds[f.Kind], Name: strings.Clone(f.Name), Text: strings.Clone(f.Text)})
	}
	return out
}
