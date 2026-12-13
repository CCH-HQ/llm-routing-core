// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package imagegen provides imagegen primitives.
package imagegen

import (
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/vendorformat"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

type codec interface {
	decodeRequest(ep *catgen.Endpoint, body []byte, headers http.Header, req *canonical.Request) error

	encodeRequest(ep *catgen.Endpoint, req *canonical.Request) ([]byte, http.Header, error)

	decodeResponse(ep *catgen.Endpoint, body []byte, headers http.Header) (*canonical.Response, error)

	encodeResponse(ep *catgen.Endpoint, resp *canonical.Response) ([]byte, string, error)

	encodeError(statusCode int, clientError protocol.ClientError) ([]byte, error)
}

type streamCodec interface {
	decodeStreamEvent(ep *catgen.Endpoint, eventType string, data []byte) ([]*canonical.StreamEvent, error)
	newStreamEncoder(ep *catgen.Endpoint) protocol.StreamEncoder
}

type queryCodec interface {
	encodeRequestQuery(ep *catgen.Endpoint, req *canonical.Request) ([]byte, http.Header, url.Values, error)
}

var codecs = map[string]codec{
	FormatArk:         arkCodec{},
	FormatDashScope:   dashScopeCodec{},
	FormatFal:         falCodec{},
	FormatKling:       klingCodec{},
	FormatMiniMax:     miniMaxCodec{},
	FormatReplicate:   replicateCodec{},
	FormatRunway:      runwayCodec{},
	FormatStability:   stabilityCodec{},
	FormatSiliconFlow: siliconFlowCodec{},
	FormatAliyunYike:  aliyunYikeCodec{},
}

const (
	FormatArk         = "ark"
	FormatDashScope   = "dashscope"
	FormatFal         = "fal"
	FormatKling       = "kling"
	FormatMiniMax     = "minimax"
	FormatReplicate   = "replicate"
	FormatRunway      = "runway"
	FormatStability   = "stability"
	FormatSiliconFlow = "siliconflow"
	FormatAliyunYike  = "aliyun_yike"
)

// FormatNames handles format names.
func FormatNames() []string {
	names := make([]string, 0, len(codecs))
	for name := range codecs {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func Handles(key string) bool {
	ep, ok := catalog.EndpointByID(key)
	if !ok || ep.EndpointType != "image" {
		return false
	}
	_, ok = codecs[ep.Format]
	return ok
}

type FormatAdapter struct {
	vendorformat.Base
	codec codec
}

var _ protocol.EndpointBinder = (*FormatAdapter)(nil)

// NewFormatAdapter constructs and initializes a format adapter.
func NewFormatAdapter(format string) *FormatAdapter {
	c, ok := codecs[format]
	if !ok {
		return nil
	}
	return &FormatAdapter{Base: vendorformat.Base{FormatName: format}, codec: c}
}

// ForEndpoint handles for endpoint.
func (a *FormatAdapter) ForEndpoint(key string) (protocol.Adapter, error) {
	ep, ok := catalog.EndpointByID(key)
	if !ok {
		return nil, fmt.Errorf("imagegen: endpoint %q is not in the catalog", key)
	}
	if ep.EndpointType != "image" || ep.Format != a.FormatName {
		return nil, fmt.Errorf("imagegen: endpoint %q (%s, %s) is not an image endpoint of format %s", ep.Key, ep.EndpointType, ep.Format, a.FormatName)
	}
	return &BoundAdapter{format: a, endpoint: ep}, nil
}

// DecodeResponse decodes response from wire format.
func (a *FormatAdapter) DecodeResponse(_ []byte, _ http.Header) (*canonical.Response, error) {
	return nil, fmt.Errorf("%s decode response: the adapter is not bound to a catalog endpoint", a.FormatName)
}

// EncodeResponse encodes response into wire format.
func (a *FormatAdapter) EncodeResponse(_ *canonical.Response) ([]byte, error) {
	return nil, fmt.Errorf("%s encode response: the adapter is not bound to a catalog endpoint", a.FormatName)
}

// EncodeError encodes error into wire format.
func (a *FormatAdapter) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	if err := protocol.CheckErrorStatus(statusCode); err != nil {
		return nil, err
	}
	return a.codec.encodeError(statusCode, clientError)
}

type BoundAdapter struct {
	format   *FormatAdapter
	endpoint *catgen.Endpoint

	lastEncoded      http.Header
	lastEncodedQuery url.Values
}

var (
	_ protocol.Adapter                  = (*BoundAdapter)(nil)
	_ protocol.OperationResponseDecoder = (*BoundAdapter)(nil)
	_ protocol.ResponseMediaTyper       = (*BoundAdapter)(nil)
	_ protocol.StreamEncoderFactory     = (*BoundAdapter)(nil)
	_ protocol.OutboundQueryProvider    = (*BoundAdapter)(nil)
)

// Endpoint handles endpoint.
func (b *BoundAdapter) Endpoint() *catgen.Endpoint { return b.endpoint }

// Name returns the stable identifier of this component.
func (b *BoundAdapter) Name() string { return b.format.FormatName }

// Capabilities handles capabilities.
func (b *BoundAdapter) Capabilities() protocol.Capabilities {
	_, streams := b.format.codec.(streamCodec)
	return protocol.Capabilities{Buffered: true, Streaming: streams && b.endpoint.Streaming.Mode != catgen.StreamingModeNone}
}

// DecodeRequest decodes request from wire format.
func (b *BoundAdapter) DecodeRequest(body []byte, headers http.Header) (*canonical.Request, error) {
	ep := b.endpoint
	req := &canonical.Request{
		Operation:            canonical.OperationGenerate,
		OperationID:          ep.Operation,
		InboundSDKType:       ep.Provider,
		InboundRequestFormat: ep.Format,
		InboundEndpointType:  ep.EndpointType,
		InboundOperation:     ep.Operation,
		Transport:            "http",
		ClientFormat:         canonical.ClientFormat(ep.Format),
		Image:                &canonical.ImageRequest{Verb: verbOf(ep.Operation)},
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	req.Resource.OperationID = ep.Operation
	if !strings.HasPrefix(strings.ToLower(headers.Get("Content-Type")), "multipart/") {
		if err := structure.CheckUTF8("request body", body); err != nil {
			return nil, err
		}
	}
	if err := b.format.codec.decodeRequest(ep, body, headers, req); err != nil {
		return nil, err
	}
	if req.Model == "" {
		req.Model = pathModel(ep, headers)
	}
	if req.Model == "" {
		req.Model = endpointModel(ep)
	}
	if err := projectPromptMessage(req); err != nil {
		return nil, routingerr.Wrap(routingerr.KindInvalidParam, b.Name()+" image request", err)
	}
	return req, nil
}

func pathModel(ep *catgen.Endpoint, headers http.Header) string {
	param := ""
	for _, f := range ep.RequestFeatures {
		if f.Feature == catgen.RequestFeatureFeatureModel && f.Source == catgen.RequestFeatureSourcePathParam {
			param = f.Param
		}
	}
	path := headers.Get("X-Gateway-Request-Path")
	if param == "" || path == "" {
		return ""
	}
	vars, _, ok := catalog.MatchEndpoint(ep, path, nil)
	if !ok {
		return ""
	}
	return vars[param]
}

var stabilityPathModels = map[string]string{
	"core":         "stable-image-core",
	"ultra":        "stable-image-ultra",
	"inpaint":      "stable-image-inpaint",
	"fast":         "stable-fast-upscale",
	"conservative": "stable-conservative-upscale",
	"creative":     "stable-creative-upscale",
}

func endpointModel(ep *catgen.Endpoint) string {
	if ep.Format != FormatStability {
		return ""
	}
	path := strings.TrimRight(ep.Path, "/")
	return stabilityPathModels[path[strings.LastIndex(path, "/")+1:]]
}

// EncodeRequest encodes request into wire format.
func (b *BoundAdapter) EncodeRequest(req *canonical.Request) ([]byte, error) {
	if req == nil {
		return nil, routingerr.New(routingerr.KindInternal, b.Name()+" encode request: nil request")
	}
	if req.Image == nil {
		return nil, routingerr.New(routingerr.KindUnprocessable, fmt.Sprintf("%s endpoint %s accepts image requests only", b.Name(), b.endpoint.Key))
	}
	if qc, ok := b.format.codec.(queryCodec); ok {
		body, header, query, err := qc.encodeRequestQuery(b.endpoint, req)
		if err != nil {
			return nil, err
		}
		b.lastEncoded = header
		b.lastEncodedQuery = query
		return body, nil
	}
	body, header, err := b.format.codec.encodeRequest(b.endpoint, req)
	if err != nil {
		return nil, err
	}
	b.lastEncoded = header
	b.lastEncodedQuery = nil
	return body, nil
}

// DecodeResponse decodes response from wire format.
func (b *BoundAdapter) DecodeResponse(body []byte, headers http.Header) (*canonical.Response, error) {
	if mediaType, _, _ := mime.ParseMediaType(headers.Get("Content-Type")); !strings.HasPrefix(mediaType, "image/") {
		if err := structure.CheckUTF8("response body", body); err != nil {
			return nil, err
		}
	}
	resp, err := b.format.codec.decodeResponse(b.endpoint, body, headers)
	if err != nil {
		return nil, err
	}
	if resp.Resource.OperationID == "" {
		resp.Resource.OperationID = b.endpoint.Operation
	}
	return resp, nil
}

// DecodeOperationResponse decodes operation response from wire format.
func (b *BoundAdapter) DecodeOperationResponse(_ string, body []byte, headers http.Header) (*canonical.Response, error) {
	return b.DecodeResponse(body, headers)
}

// EncodeResponse encodes response into wire format.
func (b *BoundAdapter) EncodeResponse(resp *canonical.Response) ([]byte, error) {
	if resp == nil {
		return nil, routingerr.New(routingerr.KindInternal, b.Name()+" encode response: nil response")
	}
	body, _, err := b.format.codec.encodeResponse(b.endpoint, resp)
	return body, err
}

// ResponseMediaType handles response media type.
func (b *BoundAdapter) ResponseMediaType(resp *canonical.Response) string {
	if resp == nil || b.format.FormatName != FormatStability || resp.ResponseFormat != stabilityResponseFormatBinary {
		return ""
	}
	images := responseImages(resp)
	if len(images) == 0 || images[0].Data == "" {
		return ""
	}
	return firstNonEmpty(images[0].MediaType, "image/png")
}

// DecodeStreamEvent decodes stream event from wire format.
func (b *BoundAdapter) DecodeStreamEvent(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	sc, ok := b.format.codec.(streamCodec)
	if !ok {
		return nil, routingerr.New(routingerr.KindNotImplemented, b.Name()+" format has no streaming responses")
	}
	return sc.decodeStreamEvent(b.endpoint, eventType, data)
}

// EncodeStreamEvent encodes stream event into wire format.
func (b *BoundAdapter) EncodeStreamEvent(evt *canonical.StreamEvent) (string, []byte, error) {
	sc, ok := b.format.codec.(streamCodec)
	if !ok {
		return "", nil, routingerr.New(routingerr.KindNotImplemented, b.Name()+" format has no streaming responses")
	}
	events, err := protocol.EncodePreparedStreamEvents(sc.newStreamEncoder(b.endpoint), evt)
	if err != nil {
		return "", nil, err
	}
	if len(events) == 0 {
		return "", nil, nil
	}
	return events[0].EventName, events[0].Data, nil
}

// NewStreamEncoder constructs and initializes a stream encoder.
func (b *BoundAdapter) NewStreamEncoder() protocol.StreamEncoder {
	sc, ok := b.format.codec.(streamCodec)
	if !ok {
		return nil
	}
	return sc.newStreamEncoder(b.endpoint)
}

// OutboundPath handles outbound path.
func (b *BoundAdapter) OutboundPath(_ canonical.Operation) string { return "" }

// OutboundHeaders handles outbound headers.
func (b *BoundAdapter) OutboundHeaders(_ *canonical.Request) http.Header {
	out := http.Header{}
	for k, v := range b.lastEncoded {
		out[k] = append([]string(nil), v...)
	}
	return out
}

// OutboundQuery returns the query parameters produced by the last EncodeRequest call.
func (b *BoundAdapter) OutboundQuery(_ *canonical.Request) url.Values {
	if len(b.lastEncodedQuery) == 0 {
		return nil
	}
	out := make(url.Values, len(b.lastEncodedQuery))
	for k, v := range b.lastEncodedQuery {
		out[k] = append([]string(nil), v...)
	}
	return out
}

// EncodeError encodes error into wire format.
func (b *BoundAdapter) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	return b.format.EncodeError(statusCode, clientError)
}

func verbOf(operation string) string {
	switch operation {
	case "image.edit":
		return "edit"
	case "image.variation":
		return "variation"
	case "image.upscale":
		return "upscale"
	}
	return "generate"
}
