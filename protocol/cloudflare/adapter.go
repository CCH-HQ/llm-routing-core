// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package cloudflare provides Cloudflare Workers AI Clef protocol primitives.
package cloudflare

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/vendorformat"
)

const AdapterName = "cloudflare"

var (
	_ protocol.Adapter                      = (*Adapter)(nil)
	_ protocol.OperationResponseDecoder     = (*Adapter)(nil)
	_ protocol.OperationResponseFactsReader = (*Adapter)(nil)
	_ protocol.OperationRequestContent      = (*Adapter)(nil)
	_ protocol.EndpointBinder               = (*Adapter)(nil)
)

type Adapter struct {
	vendorformat.Base

	endpoint string
}

// ForEndpoint binds the adapter to a specific catalog endpoint key.
func (a *Adapter) ForEndpoint(key string) (protocol.Adapter, error) {
	bound := *a
	bound.endpoint = key
	return &bound, nil
}

// NewAdapter constructs and initializes a Cloudflare adapter.
func NewAdapter() *Adapter {
	return &Adapter{Base: vendorformat.Base{FormatName: AdapterName}}
}

// DecodeResponse decodes a Cloudflare Workers AI Clef response from wire format.
func (a *Adapter) DecodeResponse(body []byte, _ http.Header) (*canonical.Response, error) {
	return vendorformat.DecodeEvaluationResponse(canonical.EvaluationFormatCloudflareClef, body)
}

// DecodeOperationResponse decodes an operation response from wire format.
func (a *Adapter) DecodeOperationResponse(operationID string, body []byte, _ http.Header) (*canonical.Response, error) {
	if operationID != vendorformat.OperationEvaluationCreate {
		return nil, fmt.Errorf("cloudflare decode response: unsupported operation %q", operationID)
	}
	return vendorformat.DecodeEvaluationResponse(canonical.EvaluationFormatCloudflareClef, body)
}

// DecodeOperationRequestContent decodes evaluation request content from wire format.
func (a *Adapter) DecodeOperationRequestContent(operationID string, body []byte, req *canonical.Request) (bool, error) {
	if operationID != vendorformat.OperationEvaluationCreate {
		return false, nil
	}
	evaluation, _, err := vendorformat.DecodeEvaluationRequest(canonical.EvaluationFormatCloudflareClef, body)
	if err != nil {
		return true, err
	}
	req.Evaluation = evaluation
	return true, nil
}

// EncodeRequest encodes an evaluation request into Cloudflare Workers AI Clef wire format.
func (a *Adapter) EncodeRequest(req *canonical.Request) ([]byte, error) {
	if req == nil || req.Evaluation == nil {
		return nil, fmt.Errorf("cloudflare encode request: only evaluation requests can be encoded")
	}
	return vendorformat.EncodeEvaluationRequest(canonical.EvaluationFormatCloudflareClef, req.Model, req.Evaluation)
}

// ReadOperationResponseFacts extracts shallow response facts for passthrough logging and billing.
func (a *Adapter) ReadOperationResponseFacts(operationID string, body []byte, _ http.Header) (*canonical.Response, bool, error) {
	if operationID != vendorformat.OperationEvaluationCreate {
		return nil, false, nil
	}
	resp, err := vendorformat.ReadEvaluationFormatFacts(canonical.EvaluationFormatCloudflareClef, body)
	return resp, true, err
}

// EncodeResponse encodes a canonical evaluation response into Cloudflare's v4 REST API envelope.
func (a *Adapter) EncodeResponse(resp *canonical.Response) ([]byte, error) {
	if resp == nil || resp.Resource.OperationID != vendorformat.OperationEvaluationCreate {
		return nil, fmt.Errorf("cloudflare encode response: only %s responses can be encoded", vendorformat.OperationEvaluationCreate)
	}
	return vendorformat.EncodeEvaluationResponseAs(canonical.EvaluationFormatCloudflareClef, resp)
}

type cloudflareErrorEnvelope struct {
	Result   any                   `json:"result"`
	Success  bool                  `json:"success"`
	Errors   []cloudflareErrorItem `json:"errors"`
	Messages []any                 `json:"messages"`
}

type cloudflareErrorItem struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// EncodeError encodes an error into the standard Cloudflare REST API v4 error envelope.
func (a *Adapter) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	if err := protocol.CheckErrorStatus(statusCode); err != nil {
		return nil, err
	}
	code := 1000
	if parsed, err := strconv.Atoi(strings.TrimSpace(clientError.Code)); err == nil && parsed > 0 {
		code = parsed
	} else {
		switch statusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			code = 10000
		case http.StatusNotFound:
			code = 7003
		case http.StatusTooManyRequests:
			code = 971
		default:
			if statusCode >= http.StatusInternalServerError {
				code = 5000
			}
		}
	}
	return json.Marshal(cloudflareErrorEnvelope{
		Result:   nil,
		Success:  false,
		Errors:   []cloudflareErrorItem{{Code: code, Message: clientError.Message}},
		Messages: []any{},
	})
}
