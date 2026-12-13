// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"fmt"
	"maps"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/builtin"
	"github.com/CCH-HQ/llm-routing-core/protocol/rawview"
)

var engine = convert.NewDefault()

type Adapter struct {
	inner                         protocol.Adapter
	spec                          protocolSpec
	headers                       *headerCache
	codec                         *convert.Codec
	endpoint                      string
	responseModel                 string
	projectGeminiThoughtSignature bool
}

// WithResponseModel supplies the model selected by the caller for response
// formats such as Bedrock Converse that do not identify it in the body.
func WithResponseModel(adapter protocol.Adapter, model string) protocol.Adapter {
	if a, ok := adapter.(*Adapter); ok && a.spec.codec == "bedrock_converse" {
		bound := *a
		bound.responseModel = model
		return &bound
	}
	return adapter
}

// WithGeminiThoughtSignatureProjection enables the gateway's client-facing
// projection without changing the signer metadata or upstream request codec.
func WithGeminiThoughtSignatureProjection(adapter protocol.Adapter) protocol.Adapter {
	if a, ok := adapter.(*Adapter); ok && a.spec.codec == "anthropic_messages" {
		bound := *a
		bound.projectGeminiThoughtSignature = true
		return &bound
	}
	return adapter
}

// NewAdapter constructs and initializes a adapter.
func NewAdapter(inner protocol.Adapter) protocol.Adapter {
	spec, ok := protocols[inner.Name()]
	if !ok {
		return inner
	}
	return &Adapter{inner: inner, spec: spec, headers: newHeaderCache()}
}

// NewRegistry constructs and initializes a registry.
func NewRegistry() *protocol.Registry {
	registry := protocol.NewRegistry()
	for _, name := range builtin.AdapterNames() {
		inner, ok := builtin.NewAdapter(name)
		if !ok {
			panic("convertbridge: builtin adapter " + name + " is missing")
		}
		registry.Register(name, NewAdapter(inner))
	}
	return registry
}

// ForEndpoint handles for endpoint.
func (a *Adapter) ForEndpoint(key string) (protocol.Adapter, error) {
	ep, ok := catalog.EndpointByID(key)
	if !ok {
		return nil, fmt.Errorf("convertbridge: %s: catalog endpoint %q not found", a.inner.Name(), key)
	}
	if ep.EndpointType != "conversation" || ep.Codec == "" {
		return protocol.BindEndpoint(a.inner, key)
	}
	if adapter := catalog.AdapterFor(ep); adapter != a.inner.Name() {
		return nil, fmt.Errorf("convertbridge: endpoint %s is carried by adapter %q, not %q", ep.Key, adapter, a.inner.Name())
	}
	codec, err := engine.Codec(ep.Codec)
	if err != nil {
		return nil, fmt.Errorf("convertbridge: endpoint %s: %w", ep.Key, err)
	}
	inner, err := protocol.BindEndpoint(a.inner, key)
	if err != nil {
		return nil, err
	}
	return &Adapter{inner: inner, spec: a.spec, headers: a.headers, codec: codec, endpoint: ep.Key}, nil
}

func (a *Adapter) bound() (*convert.Codec, error) {
	if a.codec == nil {
		return nil, fmt.Errorf("convertbridge: %s adapter is not bound to a catalog endpoint (protocol.BindEndpoint)", a.inner.Name())
	}
	return a.codec, nil
}

func DecodesConversation(adapter protocol.Adapter) bool {
	a, ok := adapter.(*Adapter)
	return ok && a.codec != nil
}

func (a *Adapter) call(model string, streaming bool, clientCodec string) structure.Call {
	return structure.Call{Model: model, Streaming: streaming, Endpoint: a.endpoint, ClientCodec: clientCodec}
}

// Name returns the stable identifier of this component.
func (a *Adapter) Name() string { return a.inner.Name() }

// Capabilities handles capabilities.
func (a *Adapter) Capabilities() protocol.Capabilities { return a.inner.Capabilities() }

// DecodeRequest decodes request from wire format.
func (a *Adapter) DecodeRequest(body []byte, headers http.Header) (*canonical.Request, error) {
	return a.decodeRequest(body, headers, true)
}

// DecodeRequestFull decodes body without content-skeleton shortening (used by differential tests).
func (a *Adapter) DecodeRequestFull(body []byte, headers http.Header) (*canonical.Request, error) {
	return a.decodeRequest(body, headers, false)
}

// InnerName returns the name of the wrapped protocol adapter.
func (a *Adapter) InnerName() string {
	return a.inner.Name()
}

// Endpoint returns the bound catalog endpoint key.
func (a *Adapter) Endpoint() string {
	return a.endpoint
}

// Codec returns the bound conversion codec, or nil when unbound.
func (a *Adapter) Codec() *convert.Codec {
	return a.codec
}

func (a *Adapter) IsConversationResponse(body []byte) bool {
	return a.conversationResponse(body)
}

func (a *Adapter) decodeRequest(body []byte, headers http.Header, useSkeleton bool) (*canonical.Request, error) {
	codec, err := a.bound()
	if err != nil {
		return nil, err
	}

	skeleton := body
	if useSkeleton {
		skeleton = skeletonBody(a.inner.Name(), body)
	}
	req, err := a.inner.DecodeRequest(skeleton, headers)
	if shortened := len(skeleton) != len(body); shortened && (err != nil || !IsConversation(req)) {
		req, err = a.inner.DecodeRequest(body, headers)
	}
	if err != nil || !IsConversation(req) {
		return req, err
	}
	if headers != nil && a.endpoint != "" {
		if ep, ok := catalog.EndpointByID(a.endpoint); ok {
			if vars, streamMatched, matched := catalog.MatchEndpoint(ep, headers.Get("X-Gateway-Request-Path"), nil); matched {
				if req.Model == "" {
					if param := catalog.ModelPathParam(ep); param != "" {
						req.Model = vars[param]
					}
				}
				if !req.Stream && ep.Streaming.Mode == catgen.StreamingModePath && streamMatched {
					req.Stream = true
				}
			}
		}
	}
	decoded, warnings, err := codec.DecodeRequest(a.call(req.Model, req.Stream, codec.ID()), &structure.Wire{Body: body, Header: headers})
	if err != nil {
		return nil, err
	}
	if err := ApplyCompositeRequest(req, decoded); err != nil {
		return nil, err
	}
	if codec.ID() == convert.OpenAIResponsesCodec {
		// The older canonical form cannot hold these features; remember them so a re-encode refuses instead of losing them.
		req.ResponsesOnly = convert.ResponsesOnlyFeatures(decoded)
	}
	for _, w := range warnings {
		switch w.Feature {
		case structure.FeatureToolArgumentsVerbatim:
			a.audit(req, "$."+w.Details, canonical.FieldAuditKindToolArguments, canonical.FieldAuditReasonToolArgumentsVerbatim)
		case structure.FeatureDecodeTolerated:
			a.audit(req, "$."+w.Details, canonical.FieldAuditKindDecodeTolerated, w.Message)
		}
	}
	return req, nil
}

func (a *Adapter) audit(req *canonical.Request, wirePath, kind, reason string) {
	req.AddFieldAudit(canonical.FieldAuditEntry{
		Direction:     "request",
		RequestFormat: req.InboundRequestFormat,
		EndpointType:  req.InboundEndpointType,
		Operation:     req.InboundOperation,
		EndpointID:    a.endpoint,
		WireLocation:  "json_body",
		WirePath:      wirePath,
		Kind:          kind,
		Reason:        reason,
	})
}

func (a *Adapter) clientCodec(format canonical.ClientFormat, codec *convert.Codec) string {
	if format == a.spec.format {
		return codec.ID()
	}
	for _, p := range protocols {
		if p.format == format {
			return p.codec
		}
	}
	return codec.ID()
}

func (a *Adapter) engineEncodes(req *canonical.Request) bool {
	return IsConversation(req) || (a.spec.engineOnly && projectedConversation(req))
}

// EncodeRequest encodes request into wire format.
func (a *Adapter) EncodeRequest(req *canonical.Request) ([]byte, error) {
	body, _, err := a.encodeRequest(req)
	return body, err
}

// EncodeRequestMembers encodes request members into wire format.
func EncodeRequestMembers(adapter protocol.Adapter, req *canonical.Request) ([]byte, []structure.MemberSpan, error) {
	if a, ok := adapter.(*Adapter); ok {
		return a.encodeRequest(req)
	}
	body, err := adapter.EncodeRequest(req)
	return body, nil, err
}

func (a *Adapter) encodeRequest(req *canonical.Request) ([]byte, []structure.MemberSpan, error) {
	codec, err := a.bound()
	if err != nil {
		return nil, nil, err
	}
	if !a.engineEncodes(req) {
		body, err := a.inner.EncodeRequest(req)
		return body, nil, err
	}
	clientCodec := a.clientCodec(req.ClientFormat, codec)

	creq, err := oldRequestToComposite(req, codec.ID())
	if err != nil {
		return nil, nil, err
	}
	if req.Image != nil {
		a.imageOutput(req, creq.Language)
	}
	call := a.call(req.Model, req.Stream, clientCodec)
	call.ReasoningEfforts = req.ModelReasoningEfforts

	call.KeepMissingThoughtSignatures = req.GeminiThoughtSignatures == GeminiThoughtSignaturesStrict
	call.InlineAssistantItems = req.InlineResponsesHistory

	call.WriteModel = a.modelInBody()
	wire, warnings, err := codec.EncodeRequest(call, creq)
	if err != nil {
		return nil, nil, err
	}
	for _, w := range warnings {
		switch w.Feature {
		case structure.FeatureToolArgumentsWrapped:
			a.audit(req, "tool_call_id:"+w.Details, canonical.FieldAuditKindToolArguments, canonical.FieldAuditReasonToolArgumentsWrapped)
		case structure.FeatureReasoningEffortResolved:
			a.audit(req, w.Details, canonical.FieldAuditKindReasoningEffortResolved, w.Message)
		case structure.FeatureFieldAuditLossy:

			a.audit(req, w.Details, canonical.FieldAuditKindLossy, w.Message)
		case "reasoningEffort", "reasoningSummary":

			if w.Type == "unsupported" {
				a.audit(req, "reasoning", canonical.FieldAuditKindLossy, w.Details)
			}
		case structure.FeatureFieldAuditTransformed:

			a.audit(req, w.Details, canonical.FieldAuditKindTransformed, w.Message)
		case structure.FeatureThoughtSignaturePlaceholder:

			if req.GeminiThoughtSignatures == GeminiThoughtSignaturesLossWarning {
				path := "contents[].parts[].thoughtSignature"
				if a.spec.format == canonical.FormatGoogleInteractions {

					path = "input[].signature"
				}
				a.audit(req, path, canonical.FieldAuditKindThoughtSignaturePlaceholder, w.Details)
			}
		}
	}
	a.headers.put(req, wire.Header)
	body := wire.Body
	members, _ := wire.TopLevelMembers()

	if carrier, ok := a.inner.(protocol.ProviderScopedCarrier); ok {
		written, err := carrier.WriteCarriedProviderScopedFields(req, body)
		if err != nil {
			return nil, nil, err
		}
		if !sameBytes(written, body) {
			members = nil
		}
		body = written
	}
	return body, members, nil
}

func sameBytes(a, b []byte) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

func (a *Adapter) modelInBody() bool {
	if !a.spec.modelInBody {
		return false
	}
	if ep, ok := catalog.EndpointByID(a.endpoint); ok && catalog.ModelPathParam(ep) != "" {
		return false
	}
	return true
}

// CarriedProviderScopedMappingNames handles carried provider scoped mapping names.
func (a *Adapter) CarriedProviderScopedMappingNames() []string {
	if carrier, ok := a.inner.(protocol.ProviderScopedCarrier); ok {
		return carrier.CarriedProviderScopedMappingNames()
	}
	return nil
}

// WriteCarriedProviderScopedFields handles write carried provider scoped fields.
func (a *Adapter) WriteCarriedProviderScopedFields(req *canonical.Request, body []byte) ([]byte, error) {
	if carrier, ok := a.inner.(protocol.ProviderScopedCarrier); ok {
		return carrier.WriteCarriedProviderScopedFields(req, body)
	}
	return body, nil
}

func (a *Adapter) conversationResponse(body []byte) bool {
	v := gjson.Parse(jsonview.Of(body))
	if !v.IsObject() {
		return false
	}
	switch a.inner.Name() {
	case "anthropic":
		return v.Get("type").String() == "message"
	case "openaicompat":
		return v.Get("choices").IsArray()
	case "openairesponses":
		return v.Get("object").String() == "response" || v.Get("output").IsArray()
	case "gemini":
		return v.Get("candidates").Exists() || v.Get("promptFeedback").Exists()
	case "google_interactions":
		return v.Get("object").String() == "interaction" || v.Get("steps").IsArray()
	case "bedrock_converse":
		return v.Get("output.message").IsObject() || v.Get("stopReason").Exists()
	case "dashscope_generation":
		return v.Get("output").IsObject() && !v.Get("code").Exists()
	case "hunyuan_chat":
		return (v.Get("Response.Choices").IsArray() && !v.Get("Response.Error").Exists()) || v.Get("Choices").IsArray()
	case "mistral":
		return v.Get("choices").IsArray()
	case "cohere":
		return v.Get("message").IsObject()
	case "ollama":
		return v.Get("message").IsObject() || v.Get("done").Exists()
	}
	return false
}

// DecodeResponse decodes response from wire format.
func (a *Adapter) DecodeResponse(body []byte, headers http.Header) (*canonical.Response, error) {
	return a.DecodeOperationResponse("", body, headers)
}

// DecodeOperationResponse decodes operation response from wire format.
func (a *Adapter) DecodeOperationResponse(operationID string, body []byte, headers http.Header) (*canonical.Response, error) {
	codec, err := a.bound()
	if err != nil {
		return nil, err
	}
	if !a.conversationResponse(body) {
		return protocol.DecodeResponseFor(a.inner, operationID, body, headers)
	}
	resp, _, err := codec.DecodeResponse(a.call(a.responseModel, false, codec.ID()), &structure.Wire{Body: body, Header: headers})
	if err != nil {
		return nil, err
	}
	out, err := CompositeResponseToOld(resp)
	if err != nil {
		return nil, err
	}

	if carrier, ok := a.inner.(protocol.ProviderScopedResponseCarrier); ok {
		if fields := carrier.ReadResponseProviderScopedFields(body); len(fields) > 0 {
			if out.ProviderScopedFields == nil {
				out.ProviderScopedFields = make(map[string]any, len(fields))
			}
			maps.Copy(out.ProviderScopedFields, fields)
		}
	}
	return out, nil
}

func conversationOld(resp *canonical.Response) bool {
	if op := resp.Resource.OperationID; op != "" && !strings.HasPrefix(op, "conversation.") {
		return false
	}
	return len(resp.Choices) > 0 || resp.StopReason != ""
}

func carriesCompaction(resp *canonical.Response) bool {
	for _, choice := range resp.Choices {
		for _, block := range choice.Message.Content {
			if block.Type == canonical.ContentTypeCompaction {
				return true
			}
		}
	}
	return false
}

// EncodeResponse encodes response into wire format.
func (a *Adapter) EncodeResponse(resp *canonical.Response) ([]byte, error) {
	codec, err := a.bound()
	if err != nil {
		return nil, err
	}
	if !conversationOld(resp) || carriesCompaction(resp) {

		return a.inner.EncodeResponse(resp)
	}
	model := resp.FinalModel
	if model == "" {
		model = resp.Model
	}
	call := a.call(model, false, codec.ID())
	call.ProjectGeminiThoughtSignature = a.projectGeminiThoughtSignature
	wire, warnings, err := codec.EncodeResponse(call, OldResponseToComposite(resp))
	if err != nil {
		return nil, err
	}
	for _, w := range warnings {
		switch w.Feature {
		case structure.FeatureFieldAuditLossy:
			resp.AddFieldAudit(canonical.FieldAuditEntry{Direction: "response", EndpointID: a.endpoint, WireLocation: "json_body", WirePath: w.Details, Kind: canonical.FieldAuditKindLossy, Reason: w.Message})
		case structure.FeatureFieldAuditTransformed:
			resp.AddFieldAudit(canonical.FieldAuditEntry{Direction: "response", EndpointID: a.endpoint, WireLocation: "json_body", WirePath: w.Details, Kind: canonical.FieldAuditKindTransformed, Reason: w.Message})
		}
	}
	if carrier, ok := a.inner.(protocol.ProviderScopedResponseCarrier); ok {
		return carrier.WriteResponseProviderScopedFields(resp, wire.Body)
	}
	return wire.Body, nil
}

// DecodeStreamEvent decodes stream event from wire format.
func (a *Adapter) DecodeStreamEvent(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	return a.inner.DecodeStreamEvent(eventType, data)
}

// EncodeStreamEvent encodes stream event into wire format.
func (a *Adapter) EncodeStreamEvent(evt *canonical.StreamEvent) (string, []byte, error) {
	return a.inner.EncodeStreamEvent(evt)
}

// OutboundPath handles outbound path.
func (a *Adapter) OutboundPath(operation canonical.Operation) string {
	return a.inner.OutboundPath(operation)
}

// OutboundHeaders handles outbound headers.
func (a *Adapter) OutboundHeaders(req *canonical.Request) http.Header {
	inner := a.inner.OutboundHeaders(req)
	engine, ok := a.headers.get(req)
	if !ok {
		return inner
	}
	return mergeHeaders(engine, inner)
}

// EncodeError encodes error into wire format.
func (a *Adapter) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	return a.inner.EncodeError(statusCode, clientError)
}

func (a *Adapter) ReadsDocOnDemand(root jsondoc.Value) bool {
	r, ok := a.inner.(protocol.OnDemandRequestReader)
	return ok && r.ReadsDocOnDemand(root)
}

// ReadRequestView handles read request view.
func (a *Adapter) ReadRequestView(body []byte, headers http.Header) *rawview.Request {
	r, ok := a.inner.(protocol.RequestViewReader)
	if !ok {
		panic(fmt.Sprintf("convertbridge: adapter %s has no request view reader", a.inner.Name()))
	}
	return r.ReadRequestView(body, headers)
}

// ReadRequestDocView handles read request doc view.
func (a *Adapter) ReadRequestDocView(root jsondoc.Value, headers http.Header) *rawview.Request {
	r, ok := a.inner.(protocol.RequestViewReader)
	if !ok {
		panic(fmt.Sprintf("convertbridge: adapter %s has no request view reader", a.inner.Name()))
	}
	return r.ReadRequestDocView(root, headers)
}

// UnknownRequestMembers handles unknown request members.
func (a *Adapter) UnknownRequestMembers(body []byte) []string {
	r, ok := a.inner.(protocol.UnknownRequestMemberReader)
	if !ok {
		panic(fmt.Sprintf("convertbridge: adapter %s has no unknown request member reader", a.inner.Name()))
	}
	return r.UnknownRequestMembers(body)
}

// UnknownRequestDocMembers handles unknown request doc members.
func (a *Adapter) UnknownRequestDocMembers(root jsondoc.Value) []string {
	r, ok := a.inner.(protocol.UnknownRequestMemberReader)
	if !ok {
		panic(fmt.Sprintf("convertbridge: adapter %s has no unknown request member reader", a.inner.Name()))
	}
	return r.UnknownRequestDocMembers(root)
}

// ReadResponseFacts handles read response facts.
func (a *Adapter) ReadResponseFacts(body []byte, headers http.Header) (*canonical.Response, bool, error) {
	r, ok := a.inner.(protocol.ResponseFactsReader)
	if !ok {
		return nil, false, nil
	}
	return r.ReadResponseFacts(body, headers)
}

// ReadResponseView handles read response view.
func (a *Adapter) ReadResponseView(body []byte) *rawview.Request {
	r, ok := a.inner.(protocol.ResponseViewReader)
	if !ok {
		panic(fmt.Sprintf("convertbridge: adapter %s has no response view reader", a.inner.Name()))
	}
	return r.ReadResponseView(body)
}

// ReadStreamOutput handles read stream output.
func (a *Adapter) ReadStreamOutput(eventType string, data []byte) []protocol.StreamOutputFragment {
	r, ok := a.inner.(protocol.StreamOutputReader)
	if !ok {
		panic(fmt.Sprintf("convertbridge: adapter %s has no stream output reader", a.inner.Name()))
	}
	return r.ReadStreamOutput(eventType, data)
}

// ReadOperationResponseFacts handles read operation response facts.
func (a *Adapter) ReadOperationResponseFacts(operationID string, body []byte, headers http.Header) (*canonical.Response, bool, error) {
	return protocol.ReadResponseFactsFor(a.inner, operationID, body, headers)
}

// ResponseMediaType handles response media type.
func (a *Adapter) ResponseMediaType(resp *canonical.Response) string {
	t, ok := a.inner.(protocol.ResponseMediaTyper)
	if !ok {
		return ""
	}
	return t.ResponseMediaType(resp)
}

// NewStreamFrameReader constructs and initializes a stream frame reader.
func (a *Adapter) NewStreamFrameReader() protocol.StreamFrameReader {
	f, ok := a.inner.(protocol.StreamFrameReaderFactory)
	if !ok {
		return nil
	}
	return f.NewStreamFrameReader()
}

func (a *Adapter) OmitsToolResultMedia() bool {
	o, ok := a.inner.(protocol.ToolResultMediaOmitter)
	return ok && o.OmitsToolResultMedia()
}

func (a *Adapter) innerStreamDecoder() protocol.StreamEventDecoder {
	if f, ok := a.inner.(protocol.StreamDecoderFactory); ok {
		if d := f.NewStreamDecoder(); d != nil {
			return d
		}
	}
	return a.inner
}

type unboundStream struct{ err error }

func (u unboundStream) DecodeStreamEvent(string, []byte) ([]*canonical.StreamEvent, error) {
	return nil, u.err
}

func (u unboundStream) PrepareStreamEvents(*canonical.StreamEvent) (*protocol.PreparedStreamEvents, error) {
	return nil, u.err
}

// NewStreamDecoder constructs and initializes a stream decoder.
func (a *Adapter) NewStreamDecoder() protocol.StreamEventDecoder {
	codec, err := a.bound()
	if err != nil {
		return unboundStream{err: err}
	}
	d, err := newStreamDecoder(a.inner.Name(), a.call(a.responseModel, true, codec.ID()), codec)
	if err != nil {
		panic("convertbridge: " + err.Error())
	}
	d.inner = a.innerStreamDecoder
	return d
}

// NewStreamEncoder constructs and initializes a stream encoder.
func (a *Adapter) NewStreamEncoder() protocol.StreamEncoder {
	codec, err := a.bound()
	if err != nil {
		return unboundStream{err: err}
	}
	var inner protocol.StreamEncoder
	if f, ok := a.inner.(protocol.StreamEncoderFactory); ok {
		inner = f.NewStreamEncoder()
	}
	encoder := newStreamEncoder(a.inner.Name(), a.endpoint, codec, inner, a.inner)
	encoder.projectGeminiThoughtSignature = a.projectGeminiThoughtSignature
	return encoder
}

var (
	_ protocol.EndpointBinder               = (*Adapter)(nil)
	_ protocol.OnDemandRequestReader        = (*Adapter)(nil)
	_ protocol.ResponseFactsReader          = (*Adapter)(nil)
	_ protocol.OperationResponseDecoder     = (*Adapter)(nil)
	_ protocol.OperationResponseFactsReader = (*Adapter)(nil)
	_ protocol.ResponseMediaTyper           = (*Adapter)(nil)
	_ protocol.ResponseViewReader           = (*Adapter)(nil)
	_ protocol.StreamOutputReader           = (*Adapter)(nil)
	_ protocol.StreamDecoderFactory         = (*Adapter)(nil)
	_ protocol.StreamEncoderFactory         = (*Adapter)(nil)
	_ protocol.StreamFrameReaderFactory     = (*Adapter)(nil)
	_ protocol.ToolResultMediaOmitter       = (*Adapter)(nil)
)
