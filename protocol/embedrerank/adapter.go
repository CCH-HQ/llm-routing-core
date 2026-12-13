// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

// Bind handles bind.
func Bind(base protocol.Adapter, key string) (protocol.Adapter, error) {
	if !Handles(key) {
		return base, nil
	}
	ep, err := ForEndpoint(key)
	if err != nil {
		return nil, err
	}
	return &BoundAdapter{Adapter: base, endpoint: ep}, nil
}

type BoundAdapter struct {
	protocol.Adapter
	endpoint *Endpoint
}

var (
	_ protocol.Adapter                        = (*BoundAdapter)(nil)
	_ protocol.OperationResponseDecoder       = (*BoundAdapter)(nil)
	_ protocol.OperationResponseFactsReader   = (*BoundAdapter)(nil)
	_ protocol.OperationRequestContent        = (*BoundAdapter)(nil)
	_ protocol.EmbeddingCallLimiter           = (*BoundAdapter)(nil)
	_ protocol.EmbeddingBatchEndpointSelector = (*BoundAdapter)(nil)
)

// Endpoint handles endpoint.
func (b *BoundAdapter) Endpoint() *Endpoint { return b.endpoint }

func (b *BoundAdapter) handles(operationID string) bool {
	return operationID == b.endpoint.ep.Operation
}

// DecodeRequest decodes request from wire format.
func (b *BoundAdapter) DecodeRequest(body []byte, headers http.Header) (*canonical.Request, error) {
	ep := b.endpoint.ep
	req := &canonical.Request{
		Operation:            canonical.OperationGenerate,
		OperationID:          ep.Operation,
		InboundSDKType:       ep.Provider,
		InboundRequestFormat: ep.Format,
		InboundEndpointType:  ep.EndpointType,
		InboundOperation:     ep.Operation,
		Transport:            "http",
		Model:                gjson.GetBytes(body, "model").Str,
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	if req.Model == "" && headers != nil {
		path := headers.Get("X-Gateway-Request-Path")
		if param := catalog.ModelPathParam(ep); param != "" {
			if vars, _, matched := catalog.MatchEndpoint(ep, path, nil); matched {
				req.Model = vars[param]
			}
		}
		if req.Model == "" {
			req.Model = modelFromPath(path)
		}
	}
	if err := b.endpoint.DecodeRequest(body, req); err != nil {
		return nil, err
	}
	return req, nil
}

func modelFromPath(path string) string {
	_, rest, ok := strings.Cut(path, "/models/")
	if !ok {
		return ""
	}
	model, _, _ := strings.Cut(rest, ":")
	return model
}

// DecodeOperationRequestContent decodes operation request content from wire format.
func (b *BoundAdapter) DecodeOperationRequestContent(operationID string, body []byte, req *canonical.Request) (bool, error) {
	if !b.handles(operationID) {
		if decoder, ok := b.Adapter.(protocol.OperationRequestContent); ok {
			return decoder.DecodeOperationRequestContent(operationID, body, req)
		}
		return false, nil
	}
	return true, b.endpoint.DecodeRequest(body, req)
}

// EncodeRequest encodes request into wire format.
func (b *BoundAdapter) EncodeRequest(req *canonical.Request) ([]byte, error) {
	if b.carries(req) {
		return b.endpoint.EncodeRequest(req)
	}
	return b.Adapter.EncodeRequest(req)
}

func (b *BoundAdapter) carries(req *canonical.Request) bool {
	if req == nil {
		return false
	}
	switch b.endpoint.c.operation {
	case OperationEmbeddingCreate:
		return req.Embedding != nil
	case OperationRerankCreate:
		return req.Rerank != nil
	}
	return false
}

// DecodeResponse decodes response from wire format.
func (b *BoundAdapter) DecodeResponse(body []byte, _ http.Header) (*canonical.Response, error) {
	return b.endpoint.DecodeResponse(body)
}

// DecodeOperationResponse decodes operation response from wire format.
func (b *BoundAdapter) DecodeOperationResponse(operationID string, body []byte, headers http.Header) (*canonical.Response, error) {
	if b.handles(operationID) {
		return b.endpoint.DecodeResponse(body)
	}
	return protocol.DecodeResponseFor(b.Adapter, operationID, body, headers)
}

// ReadOperationResponseFacts handles read operation response facts.
func (b *BoundAdapter) ReadOperationResponseFacts(operationID string, body []byte, headers http.Header) (*canonical.Response, bool, error) {
	if b.handles(operationID) {
		resp, err := b.endpoint.ReadFacts(body)
		return resp, true, err
	}
	return protocol.ReadResponseFactsFor(b.Adapter, operationID, body, headers)
}

// EncodeResponse encodes response into wire format.
func (b *BoundAdapter) EncodeResponse(resp *canonical.Response) ([]byte, error) {
	if resp != nil && (resp.Embedding != nil || resp.Rerank != nil) {
		return b.endpoint.EncodeResponse(resp)
	}
	return b.Adapter.EncodeResponse(resp)
}

// MaxEmbeddingInputsPerCall handles max embedding inputs per call.
func (b *BoundAdapter) MaxEmbeddingInputsPerCall(model string) int {
	return b.endpoint.MaxInputsPerCall(model)
}

func (b *BoundAdapter) SplitEmbeddingInputsByType() bool {
	return b.endpoint.SplitsByInputType()
}

// EmbeddingBatchEndpoint handles embedding batch endpoint.
func (b *BoundAdapter) EmbeddingBatchEndpoint(inputs int) string {
	return b.endpoint.BatchEndpoint(inputs)
}
