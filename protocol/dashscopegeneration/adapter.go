// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package dashscopegeneration provides dashscopegeneration primitives.
package dashscopegeneration

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	dashscopegen "github.com/CCH-HQ/llm-routing-core/convert/dashscope_generation"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/protocol/rawview"
)

const AdapterName = "dashscope_generation"

const createOperation = "conversation.chat_completions.create"

type Adapter struct{}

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
	return &Adapter{}, nil
}

// Name returns the stable identifier of this component.
func (a *Adapter) Name() string { return AdapterName }

// Capabilities handles capabilities.
func (a *Adapter) Capabilities() protocol.Capabilities {
	return protocol.Capabilities{Buffered: true, Streaming: true}
}

// DecodeRequest decodes request from wire format.
func (a *Adapter) DecodeRequest(body []byte, headers http.Header) (*canonical.Request, error) {
	if !jsonfacts.Readable(body) {
		return nil, fmt.Errorf("decode dashscope generation request: the body is not a JSON object")
	}
	doc := gjson.Parse(jsonfacts.BodyView(body))
	if !doc.IsObject() {
		return nil, fmt.Errorf("decode dashscope generation request: the body is not a JSON object")
	}
	req := &canonical.Request{
		Operation:            canonical.OperationGenerate,
		OperationID:          createOperation,
		InboundSDKType:       "dashscope",
		InboundRequestFormat: "DashScope Native Generation",
		InboundEndpointType:  "conversation",
		InboundOperation:     createOperation,
		Transport:            "http",
		ClientFormat:         canonical.FormatDashScopeGeneration,
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	jsonfacts.ApplyDuplicateKeyFacts(req, body)
	req.Model = strings.Clone(doc.Get("model").String())
	if headers != nil && strings.Contains(strings.ToLower(headers.Get("X-DashScope-SSE")), "enable") {
		req.Stream = true
	}
	return req, nil
}

// EncodeRequest encodes request into wire format.
func (a *Adapter) EncodeRequest(_ *canonical.Request) ([]byte, error) {
	return nil, fmt.Errorf("%s encode request: requests are encoded by the conversion engine", AdapterName)
}

// DecodeResponse decodes response from wire format.
func (a *Adapter) DecodeResponse(body []byte, headers http.Header) (*canonical.Response, error) {
	resp, _, err := a.ReadResponseFacts(body, headers)
	return resp, err
}

// ReadResponseFacts handles read response facts.
func (a *Adapter) ReadResponseFacts(body []byte, headers http.Header) (*canonical.Response, bool, error) {
	resp := &canonical.Response{Shallow: true, RawHeaders: headers.Clone()}
	if !jsonfacts.Readable(body) {
		return nil, true, fmt.Errorf("decode dashscope generation response: the body is not a JSON object")
	}
	doc := gjson.Parse(jsonfacts.BodyView(body))
	if !doc.IsObject() {
		return nil, true, fmt.Errorf("decode dashscope generation response: the body is not a JSON object")
	}
	resp.ID = strings.Clone(doc.Get("request_id").String())
	resp.ProviderResponseID = resp.ID
	rawFinish := doc.Get("output.choices.0.finish_reason").String()
	if rawFinish == "" {
		rawFinish = doc.Get("output.finish_reason").String()
	}
	hasTools := len(doc.Get("output.choices.0.message.tool_calls").Array()) > 0
	resp.StopReason = mapStopReason(rawFinish, hasTools)
	return resp, true, nil
}

func mapStopReason(raw string, hasTools bool) canonical.StopReason {
	switch dashscopegen.MapFinishReason(raw, hasTools) {
	case "stop":
		return canonical.StopReasonEnd
	case "tool-calls":
		return canonical.StopReasonToolUse
	case "length":
		return canonical.StopReasonMaxTokens
	}
	return ""
}

// EncodeResponse encodes response into wire format.
func (a *Adapter) EncodeResponse(_ *canonical.Response) ([]byte, error) {
	return nil, fmt.Errorf("%s encode response: responses are encoded by the conversion engine", AdapterName)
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

func (frameReader) ReadStreamFrame(eventType string, data []byte) (*canonical.StreamEvent, bool) {
	return readFrame(eventType, data), true
}

func (frameReader) DecodeStreamFrame(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	return []*canonical.StreamEvent{readFrame(eventType, data)}, nil
}

func readFrame(eventType string, data []byte) *canonical.StreamEvent {
	evt := &canonical.StreamEvent{Type: canonical.StreamEventDelta, RawEventType: eventType, RawData: data, SourceProtocol: AdapterName}
	trimmed := bytes.TrimSpace(data)
	if string(trimmed) == "[DONE]" {
		evt.Type = canonical.StreamEventDone
		return evt
	}
	if !jsonfacts.Readable(data) {
		evt.Type = canonical.StreamEventPing
		return evt
	}
	v := gjson.Parse(jsonfacts.BodyView(data))
	if code := v.Get("code").String(); code != "" {
		evt.Type = canonical.StreamEventError
		evt.Error = &canonical.StreamError{Type: strings.Clone(code), Code: strings.Clone(code), Message: strings.Clone(v.Get("message").String())}
		return evt
	}
	evt.ResponseID = strings.Clone(v.Get("request_id").String())
	evt.ProviderResponseID = evt.ResponseID
	rawFinish := v.Get("output.choices.0.finish_reason").String()
	if rawFinish == "" {
		rawFinish = v.Get("output.finish_reason").String()
	}
	if rawFinish != "" && rawFinish != "null" && rawFinish != "generating" {
		stop := mapStopReason(rawFinish, len(v.Get("output.choices.0.message.tool_calls").Array()) > 0)
		evt.Delta = &canonical.StreamDelta{StopReason: stop}
		evt.FinishReason = string(stop)
	}
	return evt
}

// OutboundPath handles outbound path.
func (a *Adapter) OutboundPath(_ canonical.Operation) string { return "" }

// OutboundHeaders handles outbound headers.
func (a *Adapter) OutboundHeaders(_ *canonical.Request) http.Header { return http.Header{} }

// EncodeError encodes error into wire format.
func (a *Adapter) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	if err := protocol.CheckErrorStatus(statusCode); err != nil {
		return nil, err
	}
	return dashscopegen.EncodeError(statusCode, clientError.Code, clientError.Message)
}

// ReadResponseView handles read response view.
func (a *Adapter) ReadResponseView(body []byte) *rawview.Request {
	view := &rawview.Request{}
	if !jsonfacts.Readable(body) {
		return view
	}
	msg := rawview.Message{Role: canonical.RoleAssistant}
	doc := gjson.Parse(jsonfacts.BodyView(body))
	if rc := doc.Get("output.choices.0.message.reasoning_content").String(); rc != "" {
		t := jsondoc.Plain(strings.Clone(rc))
		msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeReasoning, Text: t, Reasoning: &rawview.Reasoning{Text: t}})
	}
	if txt := doc.Get("output.choices.0.message.content").String(); txt != "" {
		msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(txt))})
	} else if txt := doc.Get("output.text").String(); txt != "" {
		msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(txt))})
	}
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
	fragments := dashscopegen.ReadStreamOutput(eventType, data)
	out := make([]protocol.StreamOutputFragment, 0, len(fragments))
	for _, f := range fragments {
		out = append(out, protocol.StreamOutputFragment{Key: f.Key, Type: outputKinds[f.Kind], Name: strings.Clone(f.Name), Text: strings.Clone(f.Text)})
	}
	return out
}
