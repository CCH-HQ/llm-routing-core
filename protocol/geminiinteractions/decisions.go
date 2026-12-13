// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package geminiinteractions

import (
	"fmt"
	"net/http"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/vendorformat"
)

type DecisionsAdapter struct {
	vendorformat.Base
	errors *Adapter
}

var (
	_ protocol.Adapter                      = (*DecisionsAdapter)(nil)
	_ protocol.OperationResponseDecoder     = (*DecisionsAdapter)(nil)
	_ protocol.OperationResponseFactsReader = (*DecisionsAdapter)(nil)
	_ protocol.OperationRequestContent      = (*DecisionsAdapter)(nil)
)

func newDecisionsAdapter() *DecisionsAdapter {
	return &DecisionsAdapter{Base: vendorformat.Base{FormatName: AdapterName}, errors: &Adapter{}}
}

// DecodeResponse decodes response from wire format.
func (a *DecisionsAdapter) DecodeResponse(body []byte, _ http.Header) (*canonical.Response, error) {
	return vendorformat.DecodeEvaluationResponse(canonical.EvaluationFormatGoogle, body)
}

// DecodeOperationResponse decodes operation response from wire format.
func (a *DecisionsAdapter) DecodeOperationResponse(operationID string, body []byte, _ http.Header) (*canonical.Response, error) {
	if operationID != vendorformat.OperationEvaluationCreate {
		return nil, fmt.Errorf("google decisions decode response: unsupported operation %q", operationID)
	}
	return vendorformat.DecodeEvaluationResponse(canonical.EvaluationFormatGoogle, body)
}

// ReadOperationResponseFacts handles read operation response facts.
func (a *DecisionsAdapter) ReadOperationResponseFacts(operationID string, body []byte, _ http.Header) (*canonical.Response, bool, error) {
	if operationID != vendorformat.OperationEvaluationCreate {
		return nil, false, nil
	}
	resp, err := vendorformat.ReadEvaluationFormatFacts(canonical.EvaluationFormatGoogle, body)
	return resp, true, err
}

// DecodeOperationRequestContent decodes operation request content from wire format.
func (a *DecisionsAdapter) DecodeOperationRequestContent(operationID string, body []byte, req *canonical.Request) (bool, error) {
	if operationID != vendorformat.OperationEvaluationCreate {
		return false, nil
	}
	evaluation, _, err := vendorformat.DecodeEvaluationRequest(canonical.EvaluationFormatGoogle, body)
	if err != nil {
		return true, err
	}
	req.Evaluation = evaluation
	return true, nil
}

// EncodeRequest encodes request into wire format.
func (a *DecisionsAdapter) EncodeRequest(req *canonical.Request) ([]byte, error) {
	if req == nil || req.Evaluation == nil {
		return nil, fmt.Errorf("google decisions encode request: only evaluation requests can be encoded")
	}
	return vendorformat.EncodeEvaluationRequest(canonical.EvaluationFormatGoogle, req.Model, req.Evaluation)
}

// EncodeResponse encodes response into wire format.
func (a *DecisionsAdapter) EncodeResponse(resp *canonical.Response) ([]byte, error) {
	if resp == nil || resp.Resource.OperationID != vendorformat.OperationEvaluationCreate {
		return nil, fmt.Errorf("google decisions encode response: only %s responses can be encoded", vendorformat.OperationEvaluationCreate)
	}
	return vendorformat.EncodeEvaluationResponseAs(canonical.EvaluationFormatGoogle, resp)
}

// EncodeError encodes error into wire format.
func (a *DecisionsAdapter) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	return a.errors.EncodeError(statusCode, clientError)
}
