// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"net/http"
	"sync/atomic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/rawview"
)

type CodecCounts struct {
	DecodeRequest     atomic.Int64
	EncodeRequest     atomic.Int64
	DecodeResponse    atomic.Int64
	EncodeResponse    atomic.Int64
	DecodeStreamEvent atomic.Int64
	EncodeStreamEvent atomic.Int64
}

// Snapshot handles snapshot.
func (c *CodecCounts) Snapshot() map[string]int64 {
	return map[string]int64{
		"DecodeRequest":     c.DecodeRequest.Load(),
		"EncodeRequest":     c.EncodeRequest.Load(),
		"DecodeResponse":    c.DecodeResponse.Load(),
		"EncodeResponse":    c.EncodeResponse.Load(),
		"DecodeStreamEvent": c.DecodeStreamEvent.Load(),
		"EncodeStreamEvent": c.EncodeStreamEvent.Load(),
	}
}

// Total handles total.
func (c *CodecCounts) Total() int64 {
	var total int64
	for _, v := range c.Snapshot() {
		total += v
	}
	return total
}

// Reset handles reset.
func (c *CodecCounts) Reset() {
	c.DecodeRequest.Store(0)
	c.EncodeRequest.Store(0)
	c.DecodeResponse.Store(0)
	c.EncodeResponse.Store(0)
	c.DecodeStreamEvent.Store(0)
	c.EncodeStreamEvent.Store(0)
}

// CountingRegistry handles counting registry.
func CountingRegistry(adapters map[string]protocol.Adapter, counts *CodecCounts) *protocol.Registry {
	registry := protocol.NewRegistry()
	for name, adapter := range adapters {
		registry.Register(name, WrapCounting(adapter, counts))
	}
	return registry
}

// WrapCounting handles wrap counting.
func WrapCounting(inner protocol.Adapter, counts *CodecCounts) protocol.Adapter {
	base := &countingAdapter{inner: inner, counts: counts}
	_, multi := inner.(protocol.MultiStreamEventEncoder)
	_, encFactory := inner.(protocol.StreamEncoderFactory)
	_, decFactory := inner.(protocol.StreamDecoderFactory)
	switch {
	case multi && encFactory && decFactory:
		return &countingMED{base}
	case multi && encFactory:
		return &countingME{base}
	case multi && decFactory:
		return &countingMD{base}
	case encFactory && decFactory:
		return &countingED{base}
	case multi:
		return &countingM{base}
	case encFactory:
		return &countingE{base}
	case decFactory:
		return &countingD{base}
	default:
		return base
	}
}

type countingAdapter struct {
	inner  protocol.Adapter
	counts *CodecCounts
}

func (a *countingAdapter) Name() string                        { return a.inner.Name() }
func (a *countingAdapter) Capabilities() protocol.Capabilities { return a.inner.Capabilities() }
func (a *countingAdapter) OutboundPath(op canonical.Operation) string {
	return a.inner.OutboundPath(op)
}
func (a *countingAdapter) OutboundHeaders(req *canonical.Request) http.Header {
	return a.inner.OutboundHeaders(req)
}
func (a *countingAdapter) EncodeError(status int, clientError protocol.ClientError) ([]byte, error) {
	return a.inner.EncodeError(status, clientError)
}

func (a *countingAdapter) DecodeRequest(body []byte, headers http.Header) (*canonical.Request, error) {
	a.counts.DecodeRequest.Add(1)
	return a.inner.DecodeRequest(body, headers)
}

func (a *countingAdapter) EncodeRequest(req *canonical.Request) ([]byte, error) {
	a.counts.EncodeRequest.Add(1)
	return a.inner.EncodeRequest(req)
}

func (a *countingAdapter) EncodeResponse(resp *canonical.Response) ([]byte, error) {
	a.counts.EncodeResponse.Add(1)
	return a.inner.EncodeResponse(resp)
}

func (a *countingAdapter) DecodeResponse(body []byte, headers http.Header) (*canonical.Response, error) {
	a.counts.DecodeResponse.Add(1)
	return a.inner.DecodeResponse(body, headers)
}

func (a *countingAdapter) DecodeStreamEvent(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	a.counts.DecodeStreamEvent.Add(1)
	return a.inner.DecodeStreamEvent(eventType, data)
}

func (a *countingAdapter) EncodeStreamEvent(evt *canonical.StreamEvent) (string, []byte, error) {
	a.counts.EncodeStreamEvent.Add(1)
	return a.inner.EncodeStreamEvent(evt)
}

func (a *countingAdapter) encodeStreamEvents(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	a.counts.EncodeStreamEvent.Add(1)
	return a.inner.(protocol.MultiStreamEventEncoder).EncodeStreamEvents(evt)
}

func (a *countingAdapter) newStreamEncoder() protocol.StreamEncoder {
	inner := a.inner.(protocol.StreamEncoderFactory).NewStreamEncoder()
	if inner == nil {
		return nil
	}
	return &countingStreamEncoder{inner: inner, counts: a.counts}
}

func (a *countingAdapter) newStreamDecoder() protocol.StreamEventDecoder {
	inner := a.inner.(protocol.StreamDecoderFactory).NewStreamDecoder()
	if inner == nil {
		return nil
	}
	return &countingStreamDecoder{inner: inner, counts: a.counts}
}

type countingStreamEncoder struct {
	inner  protocol.StreamEncoder
	counts *CodecCounts
}

func (e *countingStreamEncoder) PrepareStreamEvents(evt *canonical.StreamEvent) (*protocol.PreparedStreamEvents, error) {
	e.counts.EncodeStreamEvent.Add(1)
	return e.inner.PrepareStreamEvents(evt)
}

// ObserveRawStreamFrame handles observe raw stream frame.
func (e *countingStreamEncoder) ObserveRawStreamFrame(eventType string, data []byte) {
	if observer, ok := e.inner.(protocol.RawStreamFrameObserver); ok {
		observer.ObserveRawStreamFrame(eventType, data)
	}
}

type countingStreamDecoder struct {
	inner  protocol.StreamEventDecoder
	counts *CodecCounts
}

func (d *countingStreamDecoder) DecodeStreamEvent(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	d.counts.DecodeStreamEvent.Add(1)
	return d.inner.DecodeStreamEvent(eventType, data)
}

type countingM struct{ *countingAdapter }

func (a *countingM) EncodeStreamEvents(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	return a.encodeStreamEvents(evt)
}

type countingE struct{ *countingAdapter }

func (a *countingE) NewStreamEncoder() protocol.StreamEncoder { return a.newStreamEncoder() }

type countingD struct{ *countingAdapter }

func (a *countingD) NewStreamDecoder() protocol.StreamEventDecoder { return a.newStreamDecoder() }

type countingME struct{ *countingAdapter }

func (a *countingME) EncodeStreamEvents(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	return a.encodeStreamEvents(evt)
}
func (a *countingME) NewStreamEncoder() protocol.StreamEncoder { return a.newStreamEncoder() }

type countingMD struct{ *countingAdapter }

func (a *countingMD) EncodeStreamEvents(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	return a.encodeStreamEvents(evt)
}
func (a *countingMD) NewStreamDecoder() protocol.StreamEventDecoder { return a.newStreamDecoder() }

type countingED struct{ *countingAdapter }

func (a *countingED) NewStreamEncoder() protocol.StreamEncoder      { return a.newStreamEncoder() }
func (a *countingED) NewStreamDecoder() protocol.StreamEventDecoder { return a.newStreamDecoder() }

type countingMED struct{ *countingAdapter }

func (a *countingMED) EncodeStreamEvents(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	return a.encodeStreamEvents(evt)
}
func (a *countingMED) NewStreamEncoder() protocol.StreamEncoder      { return a.newStreamEncoder() }
func (a *countingMED) NewStreamDecoder() protocol.StreamEventDecoder { return a.newStreamDecoder() }

// ForEndpoint handles for endpoint.
func (a *countingAdapter) ForEndpoint(key string) (protocol.Adapter, error) {
	bound, err := protocol.BindEndpoint(a.inner, key)
	if err != nil {
		return nil, err
	}
	return WrapCounting(bound, a.counts), nil
}

func (a *countingAdapter) ReadsDocOnDemand(root jsondoc.Value) bool {
	reader, ok := a.inner.(protocol.OnDemandRequestReader)
	return ok && reader.ReadsDocOnDemand(root)
}

// ReadRequestView handles read request view.
func (a *countingAdapter) ReadRequestView(body []byte, headers http.Header) *rawview.Request {
	reader, ok := a.inner.(protocol.RequestViewReader)
	if !ok {
		panic("protocoltest: wrapped adapter " + a.inner.Name() + " has no request view reader")
	}
	return reader.ReadRequestView(body, headers)
}

// ReadRequestDocView handles read request doc view.
func (a *countingAdapter) ReadRequestDocView(root jsondoc.Value, headers http.Header) *rawview.Request {
	reader, ok := a.inner.(protocol.RequestViewReader)
	if !ok {
		panic("protocoltest: wrapped adapter " + a.inner.Name() + " has no request view reader")
	}
	return reader.ReadRequestDocView(root, headers)
}

// UnknownRequestMembers handles unknown request members.
func (a *countingAdapter) UnknownRequestMembers(body []byte) []string {
	reader, ok := a.inner.(protocol.UnknownRequestMemberReader)
	if !ok {
		panic("protocoltest: wrapped adapter " + a.inner.Name() + " has no unknown request member reader")
	}
	return reader.UnknownRequestMembers(body)
}

// UnknownRequestDocMembers handles unknown request doc members.
func (a *countingAdapter) UnknownRequestDocMembers(root jsondoc.Value) []string {
	reader, ok := a.inner.(protocol.UnknownRequestMemberReader)
	if !ok {
		panic("protocoltest: wrapped adapter " + a.inner.Name() + " has no unknown request member reader")
	}
	return reader.UnknownRequestDocMembers(root)
}

// NewStreamFrameReader constructs and initializes a stream frame reader.
func (a *countingAdapter) NewStreamFrameReader() protocol.StreamFrameReader {
	factory, ok := a.inner.(protocol.StreamFrameReaderFactory)
	if !ok {
		return nil
	}
	inner := factory.NewStreamFrameReader()
	if inner == nil {
		return nil
	}
	return &countingStreamFrameReader{inner: inner, counts: a.counts}
}

type countingStreamFrameReader struct {
	inner  protocol.StreamFrameReader
	counts *CodecCounts
}

func (r *countingStreamFrameReader) ReadStreamFrame(eventType string, data []byte) (*canonical.StreamEvent, bool) {
	return r.inner.ReadStreamFrame(eventType, data)
}

func (r *countingStreamFrameReader) DecodeStreamFrame(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	r.counts.DecodeStreamEvent.Add(1)
	return r.inner.DecodeStreamFrame(eventType, data)
}

// ReadResponseFacts handles read response facts.
func (a *countingAdapter) ReadResponseFacts(body []byte, headers http.Header) (*canonical.Response, bool, error) {
	reader, ok := a.inner.(protocol.ResponseFactsReader)
	if !ok {
		return nil, false, nil
	}
	return reader.ReadResponseFacts(body, headers)
}

// ReadStreamOutput handles read stream output.
func (a *countingAdapter) ReadStreamOutput(eventType string, data []byte) []protocol.StreamOutputFragment {
	reader, ok := a.inner.(protocol.StreamOutputReader)
	if !ok {
		return nil
	}
	return reader.ReadStreamOutput(eventType, data)
}

// ReadResponseView handles read response view.
func (a *countingAdapter) ReadResponseView(body []byte) *rawview.Request {
	reader, ok := a.inner.(protocol.ResponseViewReader)
	if !ok {
		return nil
	}
	return reader.ReadResponseView(body)
}

// DecodeOperationResponse decodes operation response from wire format.
func (a *countingAdapter) DecodeOperationResponse(operationID string, body []byte, headers http.Header) (*canonical.Response, error) {
	a.counts.DecodeResponse.Add(1)
	return protocol.DecodeResponseFor(a.inner, operationID, body, headers)
}

// ReadOperationResponseFacts handles read operation response facts.
func (a *countingAdapter) ReadOperationResponseFacts(operationID string, body []byte, headers http.Header) (*canonical.Response, bool, error) {
	return protocol.ReadResponseFactsFor(a.inner, operationID, body, headers)
}

// ResponseMediaType handles response media type.
func (a *countingAdapter) ResponseMediaType(resp *canonical.Response) string {
	if typer, ok := a.inner.(protocol.ResponseMediaTyper); ok {
		return typer.ResponseMediaType(resp)
	}
	return ""
}
