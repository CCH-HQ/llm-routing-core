// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package vendorformat

import (
	"fmt"
	"net/http"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/convert/decision"
)

const OperationEvaluationCreate = decision.OperationEvaluationCreate

// ReadEvaluationFacts handles read evaluation facts.
func ReadEvaluationFacts(body []byte) (*canonical.Response, error) {
	return ReadEvaluationFormatFacts(canonical.EvaluationFormatDecisions, body)
}

// ReadEvaluationFormatFacts handles read evaluation format facts.
func ReadEvaluationFormatFacts(format string, body []byte) (*canonical.Response, error) {
	resp, err := evaluationFacts(format, body)
	if err != nil {
		return nil, err
	}
	resp.Shallow = true
	return resp, nil
}

// DecodeEvaluationResponse decodes evaluation response from wire format.
func DecodeEvaluationResponse(format string, body []byte) (*canonical.Response, error) {
	resp, err := evaluationFacts(format, body)
	if err != nil {
		return nil, err
	}
	resp.Evaluation = &canonical.EvaluationResult{Body: append([]byte(nil), body...), Format: format, Model: resp.Model}
	switch format {
	case canonical.EvaluationFormatGoogle:
	case canonical.EvaluationFormatCloudflareClef:
		resp.MarkExtracted("response.model.name", "$.result.model")
	default:
		resp.MarkExtracted("response.model.name", "$.model")
	}
	return resp, nil
}

func evaluationFacts(format string, body []byte) (*canonical.Response, error) {
	facts, err := decision.ReadFormatFacts(format, body)
	if err != nil {
		return nil, err
	}
	resp := &canonical.Response{
		ID:                 facts.ID,
		Model:              facts.Model,
		FinalModel:         facts.Model,
		ProviderResponseID: facts.ID,
		Resource:           canonical.CanonicalResource{OperationID: OperationEvaluationCreate},
		UnbilledUsage:      facts.Unbilled,
	}
	if facts.InputTokens != 0 || facts.Unbilled != nil {
		resp.Usage = canonical.Usage{InputTokens: facts.InputTokens, TotalTokens: facts.InputTokens}
	}
	return resp, nil
}

// DecodeEvaluationRequest decodes evaluation request from wire format.
func DecodeEvaluationRequest(format string, body []byte) (*canonical.EvaluationRequest, string, error) {
	return decision.DecodeRequest(format, body)
}

// EncodeEvaluationRequest encodes evaluation request into wire format.
func EncodeEvaluationRequest(format, model string, req *canonical.EvaluationRequest) ([]byte, error) {
	return decision.EncodeRequest(format, model, req)
}

// CheckSystemOneEndpoint handles check system one endpoint.
func CheckSystemOneEndpoint(endpoint string, req *canonical.EvaluationRequest) error {
	return decision.CheckSystemOneEndpoint(endpoint, req)
}

const DashScopeSystemOneEndpoint = decision.DashScopeSystemOneEndpoint

// DecodeEvaluationAnswers decodes evaluation answers from wire format.
func DecodeEvaluationAnswers(format string, body []byte, req *canonical.EvaluationRequest) (*composite.DecisionResponse, error) {
	return decision.DecodeAnswers(format, body, req)
}

// NewDecisionResponse constructs and initializes a decision response.
func NewDecisionResponse() *composite.DecisionResponse { return decision.NewDecisionResponse() }

// SetConfidence handles set confidence.
func SetConfidence(result *composite.DecisionResponse, name string, confidence float64) {
	decision.SetConfidence(result, name, confidence)
}

// SystemOneHeaders handles system one headers.
func SystemOneHeaders(req *canonical.EvaluationRequest) http.Header {
	return decision.SystemOneHeaders(req)
}

// NormalizeSystemOneMultipart handles normalize system one multipart.
func NormalizeSystemOneMultipart(contentType string, body []byte) ([]byte, error) {
	return decision.NormalizeSystemOneMultipart(contentType, body)
}

const (
	HeaderTypeSafeImages      = decision.HeaderTypeSafeImages
	HeaderTypeSafeLongContext = decision.HeaderTypeSafeLongContext
)

// EncodeEvaluationResponseAs encodes evaluation response as into wire format.
func EncodeEvaluationResponseAs(target string, resp *canonical.Response) ([]byte, error) {
	result := resp.Evaluation
	if result == nil {
		return nil, fmt.Errorf("encode evaluation response: response has no evaluation result")
	}
	model := result.Model
	if model == "" {
		model = resp.Model
	}
	return decision.EncodeResponse(target, decision.ResponseInput{
		Body:    result.Body,
		Format:  result.Format,
		Model:   model,
		Request: result.Request,
		Result:  result.Result,
		Usage:   decision.Usage{InputTokens: resp.Usage.InputTokens, OutputTokens: resp.Usage.OutputTokens, Unbilled: resp.UnbilledUsage},
	})
}
