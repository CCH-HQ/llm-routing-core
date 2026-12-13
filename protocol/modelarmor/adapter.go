// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package modelarmor provides modelarmor primitives.
package modelarmor

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	googlegeneratecontent "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	"github.com/CCH-HQ/llm-routing-core/convert/moderation"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/vendorformat"
)

const AdapterName = "google_model_armor"

type Adapter struct {
	vendorformat.Base
}

var (
	_ protocol.Adapter                      = (*Adapter)(nil)
	_ protocol.OperationRequestContent      = (*Adapter)(nil)
	_ protocol.OperationResponseDecoder     = (*Adapter)(nil)
	_ protocol.OperationResponseFactsReader = (*Adapter)(nil)
)

// NewAdapter constructs and initializes a adapter.
func NewAdapter() *Adapter {
	return &Adapter{Base: vendorformat.Base{FormatName: AdapterName}}
}

// Capabilities handles capabilities.
func (a *Adapter) Capabilities() protocol.Capabilities {
	return protocol.Capabilities{Buffered: true}
}

// DecodeOperationRequestContent decodes operation request content from wire format.
func (a *Adapter) DecodeOperationRequestContent(operationID string, body []byte, req *canonical.Request) (bool, error) {
	if operationID != vendorformat.OperationModerationCreate {
		return false, nil
	}
	mod, _, err := vendorformat.DecodeModerationRequest(moderation.FormatModelArmor, body)
	if err != nil {
		return true, err
	}
	req.Operation = canonical.OperationGenerate
	if req.OperationID == "" {
		req.OperationID = operationID
	}
	req.ModerationInput = mod
	return true, nil
}

// EncodeRequest encodes request into wire format.
func (a *Adapter) EncodeRequest(req *canonical.Request) ([]byte, error) {
	if req == nil || req.ModerationInput == nil {
		return nil, fmt.Errorf("model armor encode request: request has no moderation input")
	}
	body, err := vendorformat.EncodeModerationRequest(moderation.FormatModelArmor, req.Model, req.ModerationInput)
	if err == nil {
		vendorformat.ModerationMetadataAudit(req, moderation.FormatModelArmor)
	}
	return body, err
}

// DecodeResponse decodes response from wire format.
func (a *Adapter) DecodeResponse(body []byte, headers http.Header) (*canonical.Response, error) {
	return a.DecodeOperationResponse(vendorformat.OperationModerationCreate, body, headers)
}

// DecodeOperationResponse decodes operation response from wire format.
func (a *Adapter) DecodeOperationResponse(operationID string, body []byte, headers http.Header) (*canonical.Response, error) {
	if operationID != vendorformat.OperationModerationCreate {
		return &canonical.Response{Shallow: true, Resource: canonical.CanonicalResource{OperationID: operationID}, RawHeaders: headers.Clone()}, nil
	}
	parsed, err := moderation.DecodeResponse(body)
	if err != nil {
		return nil, err
	}
	verdicts := make([]canonical.ModerationVerdict, 0, len(parsed.Results))
	for _, r := range parsed.Results {
		verdicts = append(verdicts, canonical.ModerationVerdict(r))
	}
	return &canonical.Response{
		Resource:   canonical.CanonicalResource{OperationID: operationID},
		Moderation: &canonical.ModerationResult{Results: verdicts},
		RawHeaders: headers.Clone(),
	}, nil
}

// ReadOperationResponseFacts handles read operation response facts.
func (a *Adapter) ReadOperationResponseFacts(operationID string, body []byte, headers http.Header) (*canonical.Response, bool, error) {
	if operationID != vendorformat.OperationModerationCreate {
		return nil, false, nil
	}
	if _, err := moderation.ReadFacts(body); err != nil {
		return nil, true, err
	}
	return &canonical.Response{Shallow: true, Resource: canonical.CanonicalResource{OperationID: operationID}, RawHeaders: headers.Clone()}, true, nil
}

// EncodeResponse encodes response into wire format.
func (a *Adapter) EncodeResponse(resp *canonical.Response) ([]byte, error) {
	if resp == nil || resp.Moderation == nil {
		return nil, fmt.Errorf("model armor encode response: response has no moderation result")
	}
	out := &moderation.Response{ID: resp.ID, Model: resp.Model, Results: make([]moderation.Verdict, 0, len(resp.Moderation.Results))}
	for _, v := range resp.Moderation.Results {
		out.Results = append(out.Results, moderation.Verdict(v))
	}
	return moderation.EncodeResponse(moderation.FormatModelArmor, out)
}

// EncodeError encodes error into wire format.
func (a *Adapter) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	if err := protocol.CheckErrorStatus(statusCode); err != nil {
		return nil, err
	}
	type detail struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	}
	return json.Marshal(struct {
		Error detail `json:"error"`
	}{Error: detail{Code: statusCode, Message: clientError.Message, Status: googlegeneratecontent.RPCStatus(statusCode)}})
}
