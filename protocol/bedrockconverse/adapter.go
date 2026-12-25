// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package bedrockconverse provides bedrockconverse primitives.
package bedrockconverse

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	cvconverse "github.com/CCH-HQ/llm-routing-core/convert/bedrock_converse"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/protocol/rawview"
)

const AdapterName = "bedrock_converse"

const (
	createOperation = "conversation.converse.create"
	systemCarrier   = "system"
)

var knownConverseMembers = map[string]struct{}{
	"messages":                          {},
	"system":                            {},
	"inferenceConfig":                   {},
	"toolConfig":                        {},
	"guardrailConfig":                   {},
	"additionalModelRequestFields":      {},
	"promptVariables":                   {},
	"additionalModelResponseFieldPaths": {},
	"requestMetadata":                   {},
	"performanceConfig":                 {},
	"serviceTier":                       {},
	"outputConfig":                      {},
}

func knownRequestMember(name string) bool {
	_, ok := knownConverseMembers[name]
	return ok
}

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

func extractModelAndStreamFromPath(reqPath string) (model string, stream bool) {
	p := strings.TrimSpace(reqPath)
	if idx := strings.IndexByte(p, '?'); idx >= 0 {
		p = p[:idx]
	}
	if rest, ok := strings.CutPrefix(p, "/model/"); ok {
		switch {
		case strings.HasSuffix(rest, "/converse-stream"):
			rawModel := strings.TrimSuffix(rest, "/converse-stream")
			if unesc, err := url.PathUnescape(rawModel); err == nil {
				return unesc, true
			}
			return rawModel, true
		case strings.HasSuffix(rest, "/converse"):
			rawModel := strings.TrimSuffix(rest, "/converse")
			if unesc, err := url.PathUnescape(rawModel); err == nil {
				return unesc, false
			}
			return rawModel, false
		}
	}
	return "", false
}

// DecodeRequest decodes request from wire format.
func (a *Adapter) DecodeRequest(body []byte, headers http.Header) (*canonical.Request, error) {
	model, stream := extractModelAndStreamFromPath(headers.Get("X-Gateway-Request-Path"))
	req := &canonical.Request{
		Operation:            canonical.OperationGenerate,
		OperationID:          createOperation,
		InboundSDKType:       "aws",
		InboundRequestFormat: "Bedrock Converse",
		InboundEndpointType:  "conversation",
		InboundOperation:     createOperation,
		Transport:            "http",
		ClientFormat:         canonical.FormatBedrockConverse,
		Model:                model,
		Stream:               stream,
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	if !jsonfacts.Readable(body) {
		return nil, fmt.Errorf("decode bedrock converse request: the body is not a JSON object")
	}
	doc := gjson.Parse(jsonfacts.BodyView(body))
	if !doc.IsObject() {
		return nil, fmt.Errorf("decode bedrock converse request: the body is not a JSON object")
	}
	jsonfacts.ApplyDuplicateKeyFacts(req, body)
	jsonfacts.AddUnknownFields(req, jsonfacts.UnknownSpecsFromRoot(doc, knownRequestMember))
	if st := doc.Get("serviceTier.type"); st.Type == gjson.String {
		req.ServiceTier = strings.Clone(st.Str)
	}
	if sys := doc.Get("system"); sys.IsArray() {
		var blocks []canonical.ContentBlock
		var texts []string
		sys.ForEach(func(_, b gjson.Result) bool {
			if t := b.Get("text"); t.Type == gjson.String && t.Str != "" {
				txt := strings.Clone(t.Str)
				texts = append(texts, txt)
				blocks = append(blocks, canonical.ContentBlock{Type: canonical.ContentTypeText, Text: txt})
			}
			return true
		})
		if len(blocks) > 0 {
			req.SystemPrompt = strings.Join(texts, "\n")
			req.SystemInstruction = canonical.SystemInstruction{
				Blocks:         blocks,
				NativeCarrier:  systemCarrier,
				SourceLocation: "$." + systemCarrier,
			}
		}
	}
	return req, nil
}

// EncodeRequest encodes request into wire format.
func (a *Adapter) EncodeRequest(req *canonical.Request) ([]byte, error) {
	if req != nil && (req.TokenCount != nil || req.Operation == canonical.OperationCountTokens || req.OperationID == operationTokenCountCreate) {
		return encodeBedrockCountTokensRequest(req)
	}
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
	if headers != nil {
		resp.ID = strings.TrimSpace(headers.Get("X-Amzn-Requestid"))
		resp.ProviderResponseID = resp.ID
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return resp, true, nil
	}
	if !jsonfacts.Readable(body) {
		return nil, true, fmt.Errorf("decode bedrock converse response: the body is not a JSON object")
	}
	doc := gjson.Parse(jsonfacts.BodyView(body))
	if !doc.IsObject() {
		return nil, true, fmt.Errorf("decode bedrock converse response: the body is not a JSON object")
	}
	if m := doc.Get("trace.promptRouter.invokedModelId"); m.Type == gjson.String && m.Str != "" {
		resp.Model = strings.Clone(m.Str)
	}
	resp.StopReason = mapStopReason(doc.Get("stopReason").String(), cvconverse.HasClientToolUse(doc.Get("output.message.content")))
	return resp, true, nil
}

func mapStopReason(stop string, hasToolUse bool) canonical.StopReason {
	switch cvconverse.MapFinishReason(stop, hasToolUse) {
	case "stop":
		return canonical.StopReasonEnd
	case "tool-calls":
		return canonical.StopReasonToolUse
	case "length":
		return canonical.StopReasonMaxTokens
	case "content-filter":
		return canonical.StopReason("content_filter")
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
	r := &converseFrameReader{}
	return []*canonical.StreamEvent{r.read(eventType, data)}, nil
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
func (a *Adapter) NewStreamFrameReader() protocol.StreamFrameReader {
	return &converseFrameReader{}
}

type converseFrameReader struct {
	stopReason string
	hasToolUse bool
}

func (r *converseFrameReader) ReadStreamFrame(eventType string, data []byte) (*canonical.StreamEvent, bool) {
	return r.read(eventType, data), true
}

func (r *converseFrameReader) DecodeStreamFrame(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	return []*canonical.StreamEvent{r.read(eventType, data)}, nil
}

func (r *converseFrameReader) read(eventType string, data []byte) *canonical.StreamEvent {
	evt := &canonical.StreamEvent{
		Type:           canonical.StreamEventDelta,
		RawEventType:   eventType,
		RawData:        data,
		SourceProtocol: AdapterName,
	}
	if excType, ok := strings.CutPrefix(eventType, "exception:"); ok {
		evt.Type = canonical.StreamEventError
		code := cvconverse.CanonicalStreamErrorCode(excType)
		msg := excType
		if jsonfacts.Readable(data) {
			if m := gjson.Parse(jsonfacts.BodyView(data)).Get("message").String(); m != "" {
				msg = strings.Clone(m)
			}
		}
		evt.Error = &canonical.StreamError{Type: excType, Code: code, Message: msg}
		return evt
	}
	if !jsonfacts.Readable(data) {
		evt.Type = canonical.StreamEventPing
		return evt
	}
	v := gjson.Parse(jsonfacts.BodyView(data))
	switch eventType {
	case "contentBlockStart":
		if tu := v.Get("start.toolUse"); tu.IsObject() && tu.Get("type").String() != "server_tool_use" {
			r.hasToolUse = true
		}
	case "messageStop":
		r.stopReason = strings.Clone(v.Get("stopReason").String())
		stop := mapStopReason(r.stopReason, r.hasToolUse)
		evt.Delta = &canonical.StreamDelta{StopReason: stop}
		evt.FinishReason = string(stop)
	case "metadata":

		evt.Type = canonical.StreamEventDone
		stop := mapStopReason(r.stopReason, r.hasToolUse)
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
	return cvconverse.EncodeError(statusCode, clientError.Message)
}

// ReadResponseView handles read response view.
func (a *Adapter) ReadResponseView(body []byte) *rawview.Request {
	view := &rawview.Request{}
	if !jsonfacts.Readable(body) {
		return view
	}
	msg := rawview.Message{Role: canonical.RoleAssistant}
	gjson.Parse(jsonfacts.BodyView(body)).Get("output.message.content").ForEach(func(_, b gjson.Result) bool {
		switch {
		case b.Get("text").Exists():
			msg.Blocks = append(msg.Blocks, rawview.Block{
				Type: canonical.ContentTypeText,
				Text: jsondoc.Plain(strings.Clone(b.Get("text").String())),
			})
		case b.Get("reasoningContent.reasoningText.text").Exists():
			text := jsondoc.Plain(strings.Clone(b.Get("reasoningContent.reasoningText.text").String()))
			msg.Blocks = append(msg.Blocks, rawview.Block{
				Type:      canonical.ContentTypeReasoning,
				Text:      text,
				Reasoning: &rawview.Reasoning{Text: text},
			})
		case b.Get("toolUse").IsObject():
			tu := b.Get("toolUse")
			msg.Blocks = append(msg.Blocks, rawview.Block{
				Type: canonical.ContentTypeToolCall,
				ToolCall: &rawview.ToolCall{
					Name:      strings.Clone(tu.Get("name").String()),
					Arguments: jsondoc.Plain(strings.Clone(tu.Get("input").Raw)),
				},
			})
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
	fragments := cvconverse.ReadStreamOutput(eventType, data)
	out := make([]protocol.StreamOutputFragment, 0, len(fragments))
	for _, f := range fragments {
		out = append(out, protocol.StreamOutputFragment{
			Key:  f.Key,
			Type: outputKinds[f.Kind],
			Name: strings.Clone(f.Name),
			Text: strings.Clone(f.Text),
		})
	}
	return out
}
