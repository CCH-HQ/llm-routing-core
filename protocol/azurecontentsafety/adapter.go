// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package azurecontentsafety provides azurecontentsafety primitives.
package azurecontentsafety

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/vendorformat"
)

const AdapterName = "azure_content_safety"

const operationModerationCreate = "moderation.create"

var (
	_ protocol.Adapter                      = (*Adapter)(nil)
	_ protocol.OperationResponseDecoder     = (*Adapter)(nil)
	_ protocol.OperationResponseFactsReader = (*Adapter)(nil)
	_ protocol.OperationRequestContent      = (*Adapter)(nil)
)

type Adapter struct {
	vendorformat.Base
}

// NewAdapter constructs and initializes a adapter.
func NewAdapter() *Adapter {
	return &Adapter{Base: vendorformat.Base{FormatName: AdapterName}}
}

func moderationOperation(operationID string) bool {
	return operationID == operationModerationCreate
}

// DecodeResponse decodes response from wire format.
func (a *Adapter) DecodeResponse(_ []byte, _ http.Header) (*canonical.Response, error) {
	return nil, fmt.Errorf("azure_content_safety decode response: the outbound operation is required")
}

// DecodeOperationResponse decodes operation response from wire format.
func (a *Adapter) DecodeOperationResponse(operationID string, body []byte, _ http.Header) (*canonical.Response, error) {
	if !moderationOperation(operationID) {
		return nil, fmt.Errorf("azure_content_safety decode response: unsupported operation %q", operationID)
	}
	return vendorformat.DecodeAzureContentSafetyModerationResponse(body)
}

// ReadOperationResponseFacts handles read operation response facts.
func (a *Adapter) ReadOperationResponseFacts(operationID string, body []byte, _ http.Header) (*canonical.Response, bool, error) {
	if !moderationOperation(operationID) {
		return nil, false, nil
	}
	resp, err := vendorformat.ReadAzureContentSafetyModerationFacts(body)
	if err != nil {
		return nil, true, err
	}
	return resp, true, nil
}

// EncodeResponse encodes response into wire format.
func (a *Adapter) EncodeResponse(resp *canonical.Response) ([]byte, error) {
	if resp == nil || !moderationOperation(resp.Resource.OperationID) {
		return nil, fmt.Errorf("azure_content_safety encode response: only moderation responses can be encoded")
	}
	return vendorformat.EncodeAzureContentSafetyModerationResponse(resp)
}

// DecodeOperationRequestContent decodes operation request content from wire format.
func (a *Adapter) DecodeOperationRequestContent(operationID string, body []byte, req *canonical.Request) (bool, error) {
	if operationID != operationModerationCreate {
		return false, nil
	}
	mod, _, err := vendorformat.DecodeModerationRequest(vendorformat.ModerationFormatAzureContentSafety, body)
	if err != nil {
		return true, err
	}
	req.ModerationInput = mod
	return true, nil
}

// EncodeRequest encodes request into wire format.
func (a *Adapter) EncodeRequest(req *canonical.Request) ([]byte, error) {
	if req == nil || req.ModerationInput == nil {
		return nil, fmt.Errorf("azure_content_safety encode request: only moderation requests can be encoded")
	}
	body, err := vendorformat.EncodeModerationRequest(vendorformat.ModerationFormatAzureContentSafety, req.Model, req.ModerationInput)
	if err != nil {
		return nil, err
	}
	vendorformat.ModerationMetadataAudit(req, vendorformat.ModerationFormatAzureContentSafety)
	return body, nil
}

type azureErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// EncodeError encodes error into wire format.
func (a *Adapter) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	if err := protocol.CheckErrorStatus(statusCode); err != nil {
		return nil, err
	}
	code := clientError.Code
	if code == "" {
		code = errorCodeForStatus(statusCode)
	}
	return json.Marshal(map[string]azureErrorDetail{
		"error": {Code: code, Message: clientError.Message},
	})
}

func errorCodeForStatus(statusCode int) string {
	switch statusCode {
	case http.StatusUnauthorized:
		return "Unauthorized"
	case http.StatusForbidden:
		return "Forbidden"
	case http.StatusNotFound:
		return "ResourceNotFound"
	case http.StatusTooManyRequests:
		return "TooManyRequests"
	}
	if statusCode < http.StatusInternalServerError {
		return "InvalidRequestBody"
	}
	return "InternalServerError"
}
