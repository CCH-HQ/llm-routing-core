// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package hunyuanchat provides hunyuanchat primitives.
package hunyuanchat

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	hunyuancodec "github.com/CCH-HQ/llm-routing-core/convert/hunyuan_chat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/protocol/rawview"
)

const AdapterName = "hunyuan_chat"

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
func (a *Adapter) DecodeRequest(body []byte, _ http.Header) (*canonical.Request, error) {
	if !jsonfacts.Readable(body) {
		return nil, fmt.Errorf("decode hunyuan tc3 request: the body is not a JSON object")
	}
	doc := gjson.Parse(jsonfacts.BodyView(body))
	if !doc.IsObject() {
		return nil, fmt.Errorf("decode hunyuan tc3 request: the body is not a JSON object")
	}
	req := &canonical.Request{
		Operation:            canonical.OperationGenerate,
		OperationID:          createOperation,
		InboundSDKType:       "hunyuan",
		InboundRequestFormat: "Tencent Hunyuan TC3 ChatCompletions",
		InboundEndpointType:  "conversation",
		InboundOperation:     createOperation,
		Transport:            "http",
		ClientFormat:         canonical.FormatHunyuanChat,
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	jsonfacts.ApplyDuplicateKeyFacts(req, body)
	req.Model = strings.Clone(doc.Get("Model").String())
	req.Stream = doc.Get("Stream").Bool()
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
		return nil, true, fmt.Errorf("decode hunyuan tc3 response: the body is not a JSON object")
	}
	doc := gjson.Parse(jsonfacts.BodyView(body))
	if !doc.IsObject() {
		return nil, true, fmt.Errorf("decode hunyuan tc3 response: the body is not a JSON object")
	}
	r := doc.Get("Response")
	if !r.IsObject() {
		r = doc
	}
	id := r.Get("Id").String()
	if id == "" {
		id = r.Get("RequestId").String()
	}
	resp.ID = strings.Clone(id)
	resp.ProviderResponseID = resp.ID
	rawFinish := r.Get("Choices.0.FinishReason").String()
	hasTools := len(r.Get("Choices.0.Message.ToolCalls").Array()) > 0
	resp.StopReason = mapStopReason(rawFinish, hasTools)
	return resp, true, nil
}

func mapStopReason(raw string, hasTools bool) canonical.StopReason {
	switch hunyuancodec.MapFinishReason(raw, hasTools) {
	case "stop":
		return canonical.StopReasonEnd
	case "tool-calls":
		return canonical.StopReasonToolUse
	case "content-filter":
		return canonical.StopReason("content_filter")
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
	if r := v.Get("Response"); r.IsObject() {
		v = r
	}
	if e := v.Get("Error"); e.IsObject() {
		evt.Type = canonical.StreamEventError
		evt.Error = &canonical.StreamError{Type: strings.Clone(e.Get("Code").String()), Code: strings.Clone(e.Get("Code").String()), Message: strings.Clone(e.Get("Message").String())}
		return evt
	}
	if em := v.Get("ErrorMsg"); em.IsObject() && em.Get("Code").Int() != 0 {
		evt.Type = canonical.StreamEventError
		evt.Error = &canonical.StreamError{Type: "stream_error", Code: strings.Clone(em.Get("Code").Raw), Message: strings.Clone(em.Get("Msg").String())}
		return evt
	}
	evt.ResponseID = strings.Clone(v.Get("Id").String())
	evt.ProviderResponseID = evt.ResponseID
	if rawFinish := v.Get("Choices.0.FinishReason").String(); rawFinish != "" {
		stop := mapStopReason(rawFinish, len(v.Get("Choices.0.Delta.ToolCalls").Array()) > 0)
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
	return hunyuancodec.EncodeError(statusCode, clientError.Code, clientError.Message)
}

// ReadResponseView handles read response view.
func (a *Adapter) ReadResponseView(body []byte) *rawview.Request {
	view := &rawview.Request{}
	if !jsonfacts.Readable(body) {
		return view
	}
	msg := rawview.Message{Role: canonical.RoleAssistant}
	doc := gjson.Parse(jsonfacts.BodyView(body))
	if r := doc.Get("Response"); r.IsObject() {
		doc = r
	}
	if rc := doc.Get("Choices.0.Message.ReasoningContent").String(); rc != "" {
		t := jsondoc.Plain(strings.Clone(rc))
		msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeReasoning, Text: t, Reasoning: &rawview.Reasoning{Text: t}})
	}
	if txt := doc.Get("Choices.0.Message.Content").String(); txt != "" {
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
	fragments := hunyuancodec.ReadStreamOutput(eventType, data)
	out := make([]protocol.StreamOutputFragment, 0, len(fragments))
	for _, f := range fragments {
		out = append(out, protocol.StreamOutputFragment{Key: f.Key, Type: outputKinds[f.Kind], Name: strings.Clone(f.Name), Text: strings.Clone(f.Text)})
	}
	return out
}
