// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package typesafe provides typesafe primitives.
package typesafe

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/vendorformat"
)

const AdapterName = "typesafe"

var (
	_ protocol.Adapter                      = (*Adapter)(nil)
	_ protocol.OperationResponseDecoder     = (*Adapter)(nil)
	_ protocol.OperationResponseFactsReader = (*Adapter)(nil)
	_ protocol.OperationRequestContent      = (*Adapter)(nil)
	_ protocol.InboundBodyNormalizer        = (*Adapter)(nil)
	_ protocol.EndpointBinder               = (*Adapter)(nil)
)

const systemOneEndpointKey = "typesafe.evaluation.create"

type Adapter struct {
	vendorformat.Base

	endpoint string
}

// ForEndpoint handles for endpoint.
func (a *Adapter) ForEndpoint(key string) (protocol.Adapter, error) {
	bound := *a
	bound.endpoint = key
	return &bound, nil
}

// NewAdapter constructs and initializes a adapter.
func NewAdapter() *Adapter {
	return &Adapter{Base: vendorformat.Base{FormatName: AdapterName}}
}

// DecodeResponse decodes response from wire format.
func (a *Adapter) DecodeResponse(body []byte, _ http.Header) (*canonical.Response, error) {
	return vendorformat.DecodeEvaluationResponse(canonical.EvaluationFormatSystemOne, body)
}

// DecodeOperationResponse decodes operation response from wire format.
func (a *Adapter) DecodeOperationResponse(operationID string, body []byte, _ http.Header) (*canonical.Response, error) {
	if operationID != vendorformat.OperationEvaluationCreate {
		return nil, fmt.Errorf("typesafe decode response: unsupported operation %q", operationID)
	}
	return vendorformat.DecodeEvaluationResponse(canonical.EvaluationFormatSystemOne, body)
}

// DecodeOperationRequestContent decodes operation request content from wire format.
func (a *Adapter) DecodeOperationRequestContent(operationID string, body []byte, req *canonical.Request) (bool, error) {
	if operationID != vendorformat.OperationEvaluationCreate {
		return false, nil
	}
	evaluation, _, err := vendorformat.DecodeEvaluationRequest(canonical.EvaluationFormatSystemOne, body)
	if err != nil {
		return true, err
	}
	req.Evaluation = evaluation
	return true, nil
}

// EncodeRequest encodes request into wire format.
func (a *Adapter) EncodeRequest(req *canonical.Request) ([]byte, error) {
	if req == nil || req.Evaluation == nil {
		return nil, fmt.Errorf("typesafe encode request: only evaluation requests can be encoded")
	}
	if err := vendorformat.CheckSystemOneEndpoint(a.endpoint, req.Evaluation); err != nil {
		return nil, err
	}
	return vendorformat.EncodeEvaluationRequest(canonical.EvaluationFormatSystemOne, req.Model, req.Evaluation)
}

// OutboundHeaders handles outbound headers.
func (a *Adapter) OutboundHeaders(req *canonical.Request) http.Header {
	if req == nil || req.Evaluation == nil || a.endpoint == vendorformat.DashScopeSystemOneEndpoint {
		return http.Header{}
	}
	return vendorformat.SystemOneHeaders(req.Evaluation)
}

// NormalizeInboundBody handles normalize inbound body.
func (a *Adapter) NormalizeInboundBody(catalogEndpointID, contentType string, body []byte) ([]byte, string, bool, error) {
	if catalogEndpointID != systemOneEndpointKey || !strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "multipart/") {
		return body, contentType, false, nil
	}
	normalized, err := vendorformat.NormalizeSystemOneMultipart(contentType, body)
	if err != nil {
		return nil, "", false, err
	}
	return normalized, "application/json", true, nil
}

// ReadOperationResponseFacts handles read operation response facts.
func (a *Adapter) ReadOperationResponseFacts(operationID string, body []byte, _ http.Header) (*canonical.Response, bool, error) {
	if operationID != vendorformat.OperationEvaluationCreate {
		return nil, false, nil
	}
	resp, err := vendorformat.ReadEvaluationFacts(body)
	return resp, true, err
}

// EncodeResponse encodes response into wire format.
func (a *Adapter) EncodeResponse(resp *canonical.Response) ([]byte, error) {
	if resp == nil || resp.Resource.OperationID != vendorformat.OperationEvaluationCreate {
		return nil, fmt.Errorf("typesafe encode response: only %s responses can be encoded", vendorformat.OperationEvaluationCreate)
	}
	return vendorformat.EncodeEvaluationResponseAs(canonical.EvaluationFormatSystemOne, resp)
}

type typeSafeError struct {
	Detail    json.RawMessage `json:"detail"`
	ErrorType string          `json:"error_type,omitempty"`
}

// EncodeError encodes error into wire format.
func (a *Adapter) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	if err := protocol.CheckErrorStatus(statusCode); err != nil {
		return nil, err
	}
	if body, ok := vendorformat.StructuredDetail(clientError.Message); ok {
		return body, nil
	}
	detail, err := json.Marshal(clientError.Message)
	if err != nil {
		return nil, err
	}
	return json.Marshal(typeSafeError{Detail: detail, ErrorType: clientError.Type})
}
