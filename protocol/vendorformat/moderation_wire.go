// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package vendorformat

import (
	"fmt"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/convert/moderation"
)

const (
	ModerationFormatOpenAI             = moderation.FormatOpenAI
	ModerationFormatMistral            = moderation.FormatMistral
	ModerationFormatMistralChat        = moderation.FormatMistralChat
	ModerationFormatAzureContentSafety = moderation.FormatAzureContentSafety
)

const OperationModerationCreate = moderation.OperationModerationCreate

// DecodeModerationRequest decodes moderation request from wire format.
func DecodeModerationRequest(format string, body []byte) (*canonical.ModerationRequest, string, error) {
	req, err := moderation.DecodeRequest(format, body)
	if err != nil {
		return nil, "", err
	}
	return &canonical.ModerationRequest{
		Inputs:        req.Inputs,
		Single:        req.Single,
		ImageInputs:   req.ImageInputs,
		Multimodal:    req.Multimodal,
		Conversations: req.Conversations,
		Contextual:    req.Contextual,
		Metadata:      req.Metadata,
		Queries:       req.Queries,
	}, moderation.RequestModel(body), nil
}

// EncodeModerationRequest encodes moderation request into wire format.
func EncodeModerationRequest(format, model string, req *canonical.ModerationRequest) ([]byte, error) {
	if req == nil {
		return nil, fmt.Errorf("moderation encode request: request has no moderation input")
	}
	return moderation.EncodeRequest(format, model, &moderation.Request{
		Inputs:        req.Inputs,
		Single:        req.Single,
		ImageInputs:   req.ImageInputs,
		Multimodal:    req.Multimodal,
		Conversations: req.Conversations,
		Contextual:    req.Contextual,
		Metadata:      req.Metadata,
		Queries:       req.Queries,
	})
}

// ModerationMetadataAudit handles moderation metadata audit.
func ModerationMetadataAudit(req *canonical.Request, format string) {
	if req == nil || req.ModerationInput == nil || len(req.ModerationInput.Metadata) == 0 || format == ModerationFormatMistral {
		return
	}
	req.FieldAudit = append(req.FieldAudit, canonical.FieldAuditEntry{
		Direction:    "request",
		EndpointType: "moderation",
		Operation:    OperationModerationCreate,
		WireLocation: "body",
		WirePath:     "$.metadata",
		WireName:     "metadata",
		Kind:         canonical.FieldAuditKindLossy,
		Reason:       "the " + format + " moderation request has no metadata member",
	})
}

type ModerationResultWire = moderation.DecodedResult

// ModerationVerdictOf handles moderation verdict of.
func ModerationVerdictOf(result ModerationResultWire) canonical.ModerationVerdict {
	return canonical.ModerationVerdict(result.Verdict())
}

// EncodeMistralModerationResponse encodes mistral moderation response into wire format.
func EncodeMistralModerationResponse(resp *canonical.Response) ([]byte, error) {
	if resp == nil || resp.Moderation == nil {
		return nil, fmt.Errorf("mistral encode moderation response: response has no moderation result")
	}
	out := &moderation.Response{
		ID:      resp.ID,
		Model:   resp.Model,
		Results: make([]moderation.Verdict, 0, len(resp.Moderation.Results)),
		Usage:   moderation.Usage{InputTokens: resp.Usage.InputTokens},
	}
	for _, verdict := range resp.Moderation.Results {
		out.Results = append(out.Results, moderation.Verdict(verdict))
	}
	return moderation.EncodeResponse(moderation.FormatMistral, out)
}

// DecodeAzureContentSafetyModerationResponse decodes azure content safety moderation response from wire format.
func DecodeAzureContentSafetyModerationResponse(body []byte) (*canonical.Response, error) {
	decoded, err := moderation.DecodeResponseForFormat(moderation.FormatAzureContentSafety, body)
	if err != nil {
		return nil, err
	}
	results := make([]canonical.ModerationVerdict, 0, len(decoded.Results))
	for _, v := range decoded.Results {
		results = append(results, canonical.ModerationVerdict(v))
	}
	resp := &canonical.Response{
		Moderation: &canonical.ModerationResult{Results: results},
	}
	resp.Resource.OperationID = OperationModerationCreate
	return resp, nil
}

// ReadAzureContentSafetyModerationFacts handles read azure content safety moderation facts.
func ReadAzureContentSafetyModerationFacts(body []byte) (*canonical.Response, error) {
	if _, err := moderation.ReadFacts(body); err != nil {
		return nil, err
	}
	resp := &canonical.Response{Shallow: true}
	resp.Resource.OperationID = OperationModerationCreate
	return resp, nil
}

// EncodeAzureContentSafetyModerationResponse encodes azure content safety moderation response into wire format.
func EncodeAzureContentSafetyModerationResponse(resp *canonical.Response) ([]byte, error) {
	if resp == nil || resp.Moderation == nil {
		return nil, fmt.Errorf("azure_content_safety encode moderation response: response has no moderation result")
	}
	out := &moderation.Response{
		ID:      resp.ID,
		Model:   resp.Model,
		Results: make([]moderation.Verdict, 0, len(resp.Moderation.Results)),
	}
	for _, verdict := range resp.Moderation.Results {
		out.Results = append(out.Results, moderation.Verdict(verdict))
	}
	return moderation.EncodeResponse(moderation.FormatAzureContentSafety, out)
}

func ModerationFlagged(verdict canonical.ModerationVerdict) bool {
	return moderation.Flagged(moderation.Verdict(verdict))
}

// OpenAIModerationVerdict handles open ai moderation verdict.
func OpenAIModerationVerdict(verdict canonical.ModerationVerdict) (map[string]bool, map[string]float64, map[string][]string) {
	return moderation.OpenAIVerdict(moderation.Verdict(verdict))
}
