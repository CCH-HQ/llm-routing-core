// Package protocol defines the inbound/outbound wire format Adapter registry, protocol detection, and streaming interfaces.
package protocol

import (
	"fmt"
	"net/http"
	"net/url"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol/rawview"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

// Adapter defines the interface for adapter.
type Adapter interface {
	Name() string

	Capabilities() Capabilities

	DecodeRequest(body []byte, headers http.Header) (*canonical.Request, error)

	EncodeRequest(req *canonical.Request) ([]byte, error)

	EncodeResponse(resp *canonical.Response) ([]byte, error)

	DecodeResponse(body []byte, headers http.Header) (*canonical.Response, error)

	DecodeStreamEvent(eventType string, data []byte) ([]*canonical.StreamEvent, error)

	EncodeStreamEvent(evt *canonical.StreamEvent) (string, []byte, error)

	OutboundPath(operation canonical.Operation) string

	OutboundHeaders(req *canonical.Request) http.Header

	EncodeError(statusCode int, clientError ClientError) ([]byte, error)
}

// RequestViewReader defines the interface for request view reader.
type RequestViewReader interface {
	ReadRequestView(body []byte, headers http.Header) *rawview.Request
	ReadRequestDocView(root jsondoc.Value, headers http.Header) *rawview.Request
}

// UnknownRequestMemberReader defines the interface for unknown request member reader.
type UnknownRequestMemberReader interface {
	UnknownRequestMembers(body []byte) []string
	UnknownRequestDocMembers(root jsondoc.Value) []string
}

// OnDemandRequestReader defines the interface for on demand request reader.
type OnDemandRequestReader interface {
	RequestViewReader
	UnknownRequestMemberReader
	ReadsDocOnDemand(root jsondoc.Value) bool
}

// ResponseFactsReader defines the interface for response facts reader.
type ResponseFactsReader interface {
	ReadResponseFacts(body []byte, headers http.Header) (resp *canonical.Response, handled bool, err error)
}

// ResponseViewReader defines the interface for response view reader.
type ResponseViewReader interface {
	ReadResponseView(body []byte) *rawview.Request
}

type StreamOutputFragment struct {
	Key string

	Type canonical.ContentType

	Name string

	Text string
}

// StreamOutputReader defines the interface for stream output reader.
type StreamOutputReader interface {
	ReadStreamOutput(eventType string, data []byte) []StreamOutputFragment
}

// OperationResponseDecoder defines the interface for operation response decoder.
type OperationResponseDecoder interface {
	DecodeOperationResponse(operationID string, body []byte, headers http.Header) (*canonical.Response, error)
}

// OperationResponseFactsReader defines the interface for operation response facts reader.
type OperationResponseFactsReader interface {
	ReadOperationResponseFacts(operationID string, body []byte, headers http.Header) (resp *canonical.Response, handled bool, err error)
}

// OperationRequestContent defines the interface for operation request content.
type OperationRequestContent interface {
	DecodeOperationRequestContent(operationID string, body []byte, req *canonical.Request) (handled bool, err error)
}

// InboundBodyNormalizer defines the interface for inbound body normalizer.
type InboundBodyNormalizer interface {
	NormalizeInboundBody(catalogEndpointID, contentType string, body []byte) (normalized []byte, normalizedContentType string, changed bool, err error)
}

// EmbeddingCallLimiter defines the interface for embedding call limiter.
type EmbeddingCallLimiter interface {
	MaxEmbeddingInputsPerCall(model string) int
	SplitEmbeddingInputsByType() bool
}

// EmbeddingBatchEndpointSelector defines the interface for embedding batch endpoint selector.
type EmbeddingBatchEndpointSelector interface {
	EmbeddingBatchEndpoint(inputs int) string
}

// ResponseMediaTyper defines the interface for response media typer.
type ResponseMediaTyper interface {
	ResponseMediaType(resp *canonical.Response) string
}

// OutboundQueryProvider defines an optional interface for adapters whose encoded
// outbound request carries URL query parameters (such as RPC-style query APIs).
type OutboundQueryProvider interface {
	OutboundQuery(req *canonical.Request) url.Values
}

// DecodeResponseFor decodes response for from wire format.
func DecodeResponseFor(adapter Adapter, operationID string, body []byte, headers http.Header) (*canonical.Response, error) {
	if decoder, ok := adapter.(OperationResponseDecoder); ok {
		resp, err := decoder.DecodeOperationResponse(operationID, body, headers)
		return resp, DecodeErrorWithoutContent(err)
	}
	resp, err := adapter.DecodeResponse(body, headers)
	return resp, DecodeErrorWithoutContent(err)
}

// ReadResponseFactsFor handles read response facts for.
func ReadResponseFactsFor(adapter Adapter, operationID string, body []byte, headers http.Header) (*canonical.Response, bool, error) {
	if reader, ok := adapter.(OperationResponseFactsReader); ok {
		resp, handled, err := reader.ReadOperationResponseFacts(operationID, body, headers)
		return resp, handled, DecodeErrorWithoutContent(err)
	}
	if reader, ok := adapter.(ResponseFactsReader); ok {
		resp, handled, err := reader.ReadResponseFacts(body, headers)
		return resp, handled, DecodeErrorWithoutContent(err)
	}
	return nil, false, nil
}

type ClientError struct {
	Message string
	Type    string
	Code    string
	Param   string
}

// CheckErrorStatus handles check error status.
func CheckErrorStatus(statusCode int) error {
	if statusCode < 400 || statusCode > 599 {
		return fmt.Errorf("protocol: error status %d is outside 400..599", statusCode)
	}
	return nil
}

type EncodedStreamEvent struct {
	EventName string
	Data      []byte
}

// MultiStreamEventEncoder defines the interface for multi stream event encoder.
type MultiStreamEventEncoder interface {
	EncodeStreamEvents(evt *canonical.StreamEvent) ([]EncodedStreamEvent, error)
}

// StreamEventDecoder defines the interface for stream event decoder.
type StreamEventDecoder interface {
	DecodeStreamEvent(eventType string, data []byte) ([]*canonical.StreamEvent, error)
}

// StreamDecoderFactory defines the interface for stream decoder factory.
type StreamDecoderFactory interface {
	NewStreamDecoder() StreamEventDecoder
}

// ProviderScopedMappingNamer defines the interface for provider scoped mapping namer.
type ProviderScopedMappingNamer interface {
	ProviderScopedMappingNames() []string
}

// ProviderScopedCarrier defines the interface for provider scoped carrier.
type ProviderScopedCarrier interface {
	CarriedProviderScopedMappingNames() []string
	WriteCarriedProviderScopedFields(req *canonical.Request, body []byte) ([]byte, error)
}

// ProviderScopedResponseCarrier defines the interface for provider scoped response carrier.
type ProviderScopedResponseCarrier interface {
	ReadResponseProviderScopedFields(body []byte) map[string]any
	WriteResponseProviderScopedFields(resp *canonical.Response, body []byte) ([]byte, error)
}

// StreamFrameReaderFactory defines the interface for stream frame reader factory.
type StreamFrameReaderFactory interface {
	NewStreamFrameReader() StreamFrameReader
}

// StreamFrameReader defines the interface for stream frame reader.
type StreamFrameReader interface {
	ReadStreamFrame(eventType string, data []byte) (evt *canonical.StreamEvent, handled bool)
	DecodeStreamFrame(eventType string, data []byte) ([]*canonical.StreamEvent, error)
}

// RawStreamFrameObserver defines the interface for raw stream frame observer.
type RawStreamFrameObserver interface {
	ObserveRawStreamFrame(eventType string, data []byte)
}

// RawStreamFrameRewriter defines the interface for raw stream frame rewriter.
type RawStreamFrameRewriter interface {
	RewriteRawStreamFrame(eventType string, data []byte) (out []byte, filled []string, err error)
}

// StreamOpener is a stream encoder session that can start a response before any upstream frame was written. OpenStream
// returns the protocol's opening events and fixes the response identity they carry: every later event of the session,
// including upstream frames passed through, keeps that identity and continues its sequence. StreamProgress repeats the
// in-progress event while the opened response has no output yet, and returns nothing once output started.
type StreamOpener interface {
	OpenStream(model string) ([]EncodedStreamEvent, error)
	StreamProgress() ([]EncodedStreamEvent, error)
}

// RawStreamFrameSuppressor reports upstream frames that an opened session already delivered in its own form (the
// opening events). The encoder does not write such a frame but still passes its event to the observers.
type RawStreamFrameSuppressor interface {
	SuppressRawStreamFrame(eventType string, data []byte) bool
}

// StreamErrorTrailer defines the interface for stream error trailer.
type StreamErrorTrailer interface {
	StreamErrorTrailer(data []byte) []byte
}

// StreamEncoder defines the interface for stream encoder.
type StreamEncoder interface {
	PrepareStreamEvents(evt *canonical.StreamEvent) (*PreparedStreamEvents, error)
}

type PreparedStreamEvents struct {
	events []EncodedStreamEvent
	commit func()
}

// NewPreparedStreamEvents constructs and initializes a prepared stream events.
func NewPreparedStreamEvents(events []EncodedStreamEvent, commit func()) *PreparedStreamEvents {
	return &PreparedStreamEvents{events: events, commit: commit}
}

// Events handles events.
func (p *PreparedStreamEvents) Events() []EncodedStreamEvent {
	if p == nil {
		return nil
	}
	return p.events
}

// Commit handles commit.
func (p *PreparedStreamEvents) Commit() {
	if p == nil || p.commit == nil {
		return
	}
	commit := p.commit
	p.commit = nil
	commit()
}

// EncodePreparedStreamEvents encodes prepared stream events into wire format.
func EncodePreparedStreamEvents(encoder StreamEncoder, evt *canonical.StreamEvent) ([]EncodedStreamEvent, error) {
	if encoder == nil {
		return nil, routingerr.New(routingerr.KindInternal, "protocol: nil stateful stream encoder")
	}
	prepared, err := encoder.PrepareStreamEvents(evt)
	if err != nil {
		return nil, err
	}
	events := prepared.Events()
	prepared.Commit()
	return events, nil
}

// StreamEncoderFactory defines the interface for stream encoder factory.
type StreamEncoderFactory interface {
	NewStreamEncoder() StreamEncoder
}

// EndpointBinder defines the interface for endpoint binder.
type EndpointBinder interface {
	ForEndpoint(key string) (Adapter, error)
}

// BindEndpoint handles bind endpoint.
func BindEndpoint(adapter Adapter, key string) (Adapter, error) {
	binder, ok := adapter.(EndpointBinder)
	if !ok {
		return adapter, nil
	}
	return binder.ForEndpoint(key)
}

// ToolResultMediaOmitter defines the interface for tool result media omitter.
type ToolResultMediaOmitter interface {
	OmitsToolResultMedia() bool
}

// EncodeStreamEvents encodes stream events into wire format.
func EncodeStreamEvents(adapter Adapter, evt *canonical.StreamEvent) ([]EncodedStreamEvent, error) {
	if adapter == nil {
		return nil, routingerr.New(routingerr.KindInternal, "protocol: nil adapter for stream event encoding")
	}

	if evt.RawFrameCoveredBySibling(adapter.Name()) {
		return nil, nil
	}
	if multi, ok := adapter.(MultiStreamEventEncoder); ok {
		return multi.EncodeStreamEvents(evt)
	}
	eventName, data, err := adapter.EncodeStreamEvent(evt)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, nil
	}
	return []EncodedStreamEvent{{EventName: eventName, Data: data}}, nil
}

type Capabilities struct {
	Buffered  bool
	Streaming bool
}

type Registry struct {
	adapters map[string]Adapter
}

// NewRegistry constructs and initializes a registry.
func NewRegistry() *Registry {
	return &Registry{adapters: make(map[string]Adapter)}
}

// Register handles register.
func (r *Registry) Register(name string, adapter Adapter) {
	r.adapters[name] = adapter
}

// Get handles get.
func (r *Registry) Get(name string) (Adapter, bool) {
	a, ok := r.adapters[name]
	if !ok || a == nil {
		return nil, false
	}
	return a, true
}

// Detect handles detect.
func (r *Registry) Detect(path string, body []byte) (string, error) {
	result, err := r.DetectRequest(DetectionInput{Method: http.MethodPost, Path: path, Headers: http.Header{"Content-Type": []string{"application/json"}}, ContentType: "application/json", Body: body})
	if err != nil {
		return "", fmt.Errorf("%w: cannot detect protocol from path %q", routingerr.New(routingerr.KindInvalidParam, "unsupported protocol"), path)
	}
	return result.AdapterName, nil
}
