// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package cohere provides cohere primitives.
package cohere

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	coherechat "github.com/CCH-HQ/llm-routing-core/convert/cohere_chat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/embedrerank"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/protocol/rawview"
	"github.com/CCH-HQ/llm-routing-core/protocol/vendorformat"
)

const AdapterName = "cohere"

const createOperation = "conversation.cohere_chat.create"

var (
	_ protocol.Adapter                  = (*Adapter)(nil)
	_ protocol.EndpointBinder           = (*Adapter)(nil)
	_ protocol.ResponseViewReader       = (*Adapter)(nil)
	_ protocol.ResponseFactsReader      = (*Adapter)(nil)
	_ protocol.StreamFrameReaderFactory = (*Adapter)(nil)
	_ protocol.StreamOutputReader       = (*Adapter)(nil)
)

type Adapter struct {
	vendorformat.Base
	endpoint string
}

// NewAdapter constructs and initializes a adapter.
func NewAdapter() *Adapter {
	return &Adapter{Base: vendorformat.Base{FormatName: AdapterName}}
}

// Capabilities handles capabilities.
func (a *Adapter) Capabilities() protocol.Capabilities {
	return protocol.Capabilities{Buffered: true, Streaming: true}
}

// ForEndpoint handles for endpoint.
func (a *Adapter) ForEndpoint(key string) (protocol.Adapter, error) {
	if embedrerank.Handles(key) {
		return embedrerank.Bind(a, key)
	}
	ep, ok := catalog.EndpointByID(key)
	if !ok {
		return nil, fmt.Errorf("cohere: endpoint %q not found", key)
	}
	if ep.Format != AdapterName {
		return nil, fmt.Errorf("cohere: endpoint %q has format %s, not %s", key, ep.Format, AdapterName)
	}
	cp := *a
	cp.endpoint = ep.Key
	return &cp, nil
}

// DecodeRequest decodes request from wire format.
func (a *Adapter) DecodeRequest(body []byte, _ http.Header) (*canonical.Request, error) {
	if !jsonfacts.Readable(body) {
		return nil, fmt.Errorf("cohere: invalid JSON request body")
	}
	doc := gjson.Parse(jsonfacts.BodyView(body))
	if !doc.IsObject() {
		return nil, fmt.Errorf("cohere: request body must be a JSON object")
	}
	req := &canonical.Request{
		Operation:            canonical.OperationGenerate,
		OperationID:          createOperation,
		InboundSDKType:       AdapterName,
		InboundRequestFormat: AdapterName,
		InboundEndpointType:  "conversation",
		InboundOperation:     createOperation,
		Transport:            "http",
		ClientFormat:         canonical.FormatCohere,
		Model:                strings.Clone(doc.Get("model").String()),
		Stream:               doc.Get("stream").Bool(),
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	jsonfacts.ApplyDuplicateKeyFacts(req, body)
	return req, nil
}

// EncodeRequest encodes request into wire format.
func (a *Adapter) EncodeRequest(*canonical.Request) ([]byte, error) {
	return nil, fmt.Errorf("cohere: request encoding is handled by pkg/convert/cohere_chat via convertbridge")
}

// DecodeResponse decodes response from wire format.
func (a *Adapter) DecodeResponse(body []byte, headers http.Header) (*canonical.Response, error) {
	resp, _, err := a.ReadResponseFacts(body, headers)
	return resp, err
}

// EncodeResponse encodes response into wire format.
func (a *Adapter) EncodeResponse(*canonical.Response) ([]byte, error) {
	return nil, fmt.Errorf("cohere: response encoding is handled by pkg/convert/cohere_chat via convertbridge")
}

// ReadResponseFacts handles read response facts.
func (a *Adapter) ReadResponseFacts(body []byte, headers http.Header) (*canonical.Response, bool, error) {
	if !jsonfacts.Readable(body) {
		return nil, true, fmt.Errorf("cohere: response is not a JSON object")
	}
	doc := gjson.Parse(jsonview.Of(body))
	if !doc.Get("message").IsObject() {
		if msg := doc.Get("message"); msg.Type == gjson.String && msg.Str != "" {
			return nil, true, fmt.Errorf("cohere error: %s", msg.Str)
		}
		return nil, true, fmt.Errorf("cohere: response missing message object")
	}
	u := coherechat.ParseUsage(doc.Get("usage"))
	inTok := structure.Deref(u.InputTokens.Total)
	cached := structure.Deref(u.InputTokens.CacheRead)
	outTok := structure.Deref(u.OutputTokens.Total)
	id := strings.Clone(doc.Get("id").String())
	return &canonical.Response{
		Shallow:            true,
		RawHeaders:         headers.Clone(),
		ID:                 id,
		ProviderResponseID: id,
		StopReason:         canonicalStopReason(doc.Get("finish_reason").String()),
		Usage: canonical.Usage{
			InputTokens:     max(inTok-cached, 0),
			CacheReadTokens: cached,
			OutputTokens:    outTok,
			TotalTokens:     inTok + outTok,
		},
	}, true, nil
}

// ReadResponseView handles read response view.
func (a *Adapter) ReadResponseView(body []byte) *rawview.Request {
	view := &rawview.Request{}
	if !jsonfacts.Readable(body) {
		return view
	}
	msg := rawview.Message{Role: canonical.RoleAssistant}
	m := gjson.Parse(jsonfacts.BodyView(body)).Get("message")
	m.Get("content").ForEach(func(_, b gjson.Result) bool {
		switch b.Get("type").String() {
		case "thinking":
			t := jsondoc.Plain(strings.Clone(b.Get("thinking").String()))
			msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeReasoning, Text: t, Reasoning: &rawview.Reasoning{Text: t}})
		case "text", "":
			msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(b.Get("text").String()))})
		}
		return true
	})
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

func canonicalStopReason(raw string) canonical.StopReason {
	switch raw {
	case "COMPLETE", "STOP_SEQUENCE":
		return canonical.StopReasonEnd
	case "MAX_TOKENS":
		return canonical.StopReasonMaxTokens
	case "TOOL_CALL":
		return canonical.StopReasonToolUse
	case "ERROR":
		return canonical.StopReason("error")
	default:
		return canonical.StopReason(raw)
	}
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
	return "", nil, fmt.Errorf("cohere encode stream: only cohere frames can be written directly")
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
	if strings.TrimSpace(string(data)) == "[DONE]" || eventType == "done" {
		evt.Type = canonical.StreamEventDone
		return evt
	}
	if !jsonfacts.Readable(data) {
		evt.Type = canonical.StreamEventPing
		return evt
	}
	v := gjson.Parse(jsonfacts.BodyView(data))
	kind := v.Get("type").String()
	if kind == "" {
		kind = eventType
	}
	switch kind {
	case "message-start":
		evt.ResponseID = strings.Clone(v.Get("id").String())
		evt.ProviderResponseID = evt.ResponseID
	case "message-end":
		delta := v.Get("delta")
		if errStr := delta.Get("error"); errStr.Type == gjson.String && errStr.Str != "" {
			evt.Type = canonical.StreamEventError
			evt.Error = &canonical.StreamError{Message: strings.Clone(errStr.Str)}
			return evt
		}
		stop := canonicalStopReason(delta.Get("finish_reason").String())
		evt.Delta = &canonical.StreamDelta{StopReason: stop}
		evt.FinishReason = string(stop)
	case "error":
		evt.Type = canonical.StreamEventError
		evt.Error = &canonical.StreamError{Message: strings.Clone(v.Get("message").String())}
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
	fragments := coherechat.ReadStreamOutput(eventType, data)
	out := make([]protocol.StreamOutputFragment, 0, len(fragments))
	for _, f := range fragments {
		out = append(out, protocol.StreamOutputFragment{Key: f.Key, Type: outputKinds[f.Kind], Name: strings.Clone(f.Name), Text: strings.Clone(f.Text)})
	}
	return out
}

// EncodeError encodes error into wire format.
func (a *Adapter) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	if err := protocol.CheckErrorStatus(statusCode); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]string{"message": clientError.Message})
}
