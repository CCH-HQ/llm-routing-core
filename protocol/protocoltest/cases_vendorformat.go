// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

const typeSafeEvaluationResponse = `{"model":"jev-1.13.0","answers":{"team":{"type":"choice","choice":"technical","confidence":0.98,"probabilities":{"billing":0.01,"technical":0.98,"other":0.01}},"deadline":{"type":"noul","noul":0.99}},"usage":{"input_tokens":312,"output_tokens":58}}`

func typeSafeCases() []ConversionCase {
	const p = "typesafe"
	return []ConversionCase{
		{
			Name: p + "/decode_request/unsupported", Protocol: p, Direction: DirDecodeRequest,
			Field: "DecodeRequest 拒绝", SourceRef: "vendorformat/base.go(非对话请求由端点目录识别)",
			WireBody: `{"model":"jev-latest","state":"x","questions":{"q":{"type":"noul"}}}`, WantErr: true,
		},
		{
			Name: p + "/encode_request/unsupported", Protocol: p, Direction: DirEncodeRequest,
			Field: "EncodeRequest 拒绝", SourceRef: "vendorformat/base.go(同格式请求体原样透传)",
			NewRequest: func() *canonical.Request { return &canonical.Request{Model: "jev-latest"} },
			WantErr:    true,
		},
		{
			Name: p + "/decode_response/evaluation_bills_input_tokens_only", Protocol: p, Direction: DirDecodeResponse,
			Field: "usage.input_tokens / usage.output_tokens", SourceRef: "vendorformat/evaluation.go;issue #1128 Q3",
			WireBody: typeSafeEvaluationResponse,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, "evaluation.create", resp.Resource.OperationID)
				assert.Equal(t, "jev-1.13.0", resp.Model)
				assert.Equal(t, canonical.Usage{InputTokens: 312, TotalTokens: 312}, resp.Usage)
				assert.Equal(t, map[string]int64{"output_tokens": 58}, resp.UnbilledUsage)
				require.NotNil(t, resp.Evaluation)
				assert.JSONEq(t, typeSafeEvaluationResponse, string(resp.Evaluation.Body))
			},
		},
		{
			Name: p + "/decode_response/not_an_object", Protocol: p, Direction: DirDecodeResponse,
			Field: "响应体不是 JSON 对象", SourceRef: "vendorformat/evaluation.go",
			WireBody: `["answers"]`, WantErr: true,
		},
		{
			Name: p + "/decode_response/usage_not_integer", Protocol: p, Direction: DirDecodeResponse,
			Field: "usage.input_tokens 类型", SourceRef: "vendorformat/evaluation.go",
			WireBody: `{"model":"jev-1.13.0","answers":{},"usage":{"input_tokens":"many"}}`, WantErr: true,
		},
		{
			Name: p + "/encode_response/evaluation_body_verbatim", Protocol: p, Direction: DirEncodeResponse,
			Field: "评估响应体原样写回", SourceRef: "vendorformat/evaluation.go",
			NewResponse: func() *canonical.Response {
				return &canonical.Response{
					Resource:   canonical.CanonicalResource{OperationID: "evaluation.create"},
					Evaluation: &canonical.EvaluationResult{Body: []byte(typeSafeEvaluationResponse), Format: canonical.EvaluationFormatSystemOne},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, typeSafeEvaluationResponse, string(body))
			},
		},
		{
			Name: p + "/encode_response/other_operation_rejected", Protocol: p, Direction: DirEncodeResponse,
			Field: "EncodeResponse 只接受评估响应", SourceRef: "typesafe/adapter.go",
			NewResponse: func() *canonical.Response { return &canonical.Response{} },
			WantErr:     true,
		},
		{
			Name: p + "/decode_stream/unsupported", Protocol: p, Direction: DirDecodeStream,
			Field: "DecodeStreamEvent 拒绝", SourceRef: "vendorformat/base.go(没有流式响应)",
			WireBody: `{}`, WantErr: true,
		},
		{
			Name: p + "/encode_stream/unsupported", Protocol: p, Direction: DirEncodeStream,
			Field: "EncodeStreamEvent 拒绝", SourceRef: "vendorformat/base.go(没有流式响应)",
			NewStreamEvent: func() *canonical.StreamEvent { return &canonical.StreamEvent{Type: canonical.StreamEventDelta} },
			WantErr:        true,
		},
	}
}

const cloudflareClefEvaluationResponse = `{"result":{"model":"clef","answers":{"team":{"type":"choice","choice":"technical","confidence":0.98,"probabilities":{"billing":0.01,"technical":0.98,"other":0.01}},"deadline":{"type":"noul","noul":0.99}},"usage":{"input_tokens":187,"output_tokens":0}},"success":true,"errors":[],"messages":[]}`

func cloudflareCases() []ConversionCase {
	const p = "cloudflare"
	return []ConversionCase{
		{
			Name: p + "/decode_request/unsupported", Protocol: p, Direction: DirDecodeRequest,
			Field: "DecodeRequest 拒绝", SourceRef: "vendorformat/base.go(非对话请求由端点目录识别)",
			WireBody: `{"state":"x","questions":{"q":{"type":"noul"}}}`, WantErr: true,
		},
		{
			Name: p + "/encode_request/unsupported", Protocol: p, Direction: DirEncodeRequest,
			Field: "EncodeRequest 拒绝", SourceRef: "cloudflare/adapter.go(仅编码评估请求)",
			NewRequest: func() *canonical.Request { return &canonical.Request{Model: "@cf/cloudflare/clef"} },
			WantErr:    true,
		},
		{
			Name: p + "/decode_response/evaluation_bills_input_tokens_only", Protocol: p, Direction: DirDecodeResponse,
			Field: "result.usage.input_tokens / result.usage.output_tokens", SourceRef: "https://developers.cloudflare.com/workers-ai/models/clef/",
			WireBody: cloudflareClefEvaluationResponse,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, "evaluation.create", resp.Resource.OperationID)
				assert.Equal(t, "clef", resp.Model)
				assert.Equal(t, canonical.Usage{InputTokens: 187, TotalTokens: 187}, resp.Usage)
				assert.Equal(t, map[string]int64{"output_tokens": 0}, resp.UnbilledUsage)
				require.NotNil(t, resp.Evaluation)
				assert.JSONEq(t, cloudflareClefEvaluationResponse, string(resp.Evaluation.Body))
			},
		},
		{
			Name: p + "/decode_response/envelope_success_false_rejected", Protocol: p, Direction: DirDecodeResponse,
			Field: "success=false 错误信封", SourceRef: "https://developers.cloudflare.com/api/resources/ai/methods/run/",
			WireBody: `{"result":null,"success":false,"errors":[{"code":1000,"message":"invalid input"}],"messages":[]}`, WantErr: true,
		},
		{
			Name: p + "/decode_response/not_an_object", Protocol: p, Direction: DirDecodeResponse,
			Field: "响应体不是 JSON 对象", SourceRef: "decision/cloudflare.go",
			WireBody: `["answers"]`, WantErr: true,
		},
		{
			Name: p + "/encode_response/evaluation_body_verbatim", Protocol: p, Direction: DirEncodeResponse,
			Field: "评估响应体原样写回", SourceRef: "cloudflare/adapter.go",
			NewResponse: func() *canonical.Response {
				return &canonical.Response{
					Resource:   canonical.CanonicalResource{OperationID: "evaluation.create"},
					Evaluation: &canonical.EvaluationResult{Body: []byte(cloudflareClefEvaluationResponse), Format: canonical.EvaluationFormatCloudflareClef},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, cloudflareClefEvaluationResponse, string(body))
			},
		},
		{
			Name: p + "/encode_response/other_operation_rejected", Protocol: p, Direction: DirEncodeResponse,
			Field: "EncodeResponse 只接受评估响应", SourceRef: "cloudflare/adapter.go",
			NewResponse: func() *canonical.Response { return &canonical.Response{} },
			WantErr:     true,
		},
		{
			Name: p + "/decode_stream/unsupported", Protocol: p, Direction: DirDecodeStream,
			Field: "DecodeStreamEvent 拒绝", SourceRef: "vendorformat/base.go(没有流式响应)",
			WireBody: `{}`, WantErr: true,
		},
		{
			Name: p + "/encode_stream/unsupported", Protocol: p, Direction: DirEncodeStream,
			Field: "EncodeStreamEvent 拒绝", SourceRef: "vendorformat/base.go(没有流式响应)",
			NewStreamEvent: func() *canonical.StreamEvent { return &canonical.StreamEvent{Type: canonical.StreamEventDelta} },
			WantErr:        true,
		},
	}
}

func mistralCases() []ConversionCase {
	const p = "mistral"
	flaggedNil := func() *canonical.Response {
		return &canonical.Response{
			ID:       "mod-1",
			Model:    "mistral-moderation-latest",
			Resource: canonical.CanonicalResource{OperationID: "moderation.create"},
			Moderation: &canonical.ModerationResult{Results: []canonical.ModerationVerdict{{
				Categories:     map[string]bool{"violence_and_threats": true},
				CategoryScores: map[string]float64{"violence_and_threats": 0.98},
			}}},
		}
	}
	return []ConversionCase{
		{
			Name: p + "/decode_request/unsupported", Protocol: p, Direction: DirDecodeRequest,
			Field: "DecodeRequest 拒绝", SourceRef: "vendorformat/base.go(非对话请求由端点目录识别)",
			WireBody: `{"model":"mistral-moderation-latest","input":"x"}`, WantErr: true,
		},
		{
			Name: p + "/encode_request/unsupported", Protocol: p, Direction: DirEncodeRequest,
			Field: "EncodeRequest 拒绝", SourceRef: "vendorformat/base.go(同格式请求体原样透传)",
			NewRequest: func() *canonical.Request { return &canonical.Request{Model: "mistral-moderation-latest"} },
			WantErr:    true,
		},
		{
			Name: p + "/decode_response/operation_required", Protocol: p, Direction: DirDecodeResponse,
			Field: "DecodeResponse 需要 operation", SourceRef: "mistral/adapter.go(响应按出站 operation 解码)",
			WireBody: `{"id":"mod-1","model":"mistral-moderation-latest","results":[]}`, WantErr: true,
		},
		{
			Name: p + "/encode_response/moderation_without_flagged", Protocol: p, Direction: DirEncodeResponse,
			Field: "results[] 不写 flagged", SourceRef: "mistral/adapter.go;Mistral OpenAPI ModerationObject",
			NewResponse: flaggedNil,
			CheckJSON: func(t *testing.T, body []byte) {
				assert.JSONEq(t, `{"id":"mod-1","model":"mistral-moderation-latest","results":[{"categories":{"violence_and_threats":true},"category_scores":{"violence_and_threats":0.98}}]}`, string(body))
			},
		},
		{
			Name: p + "/encode_response/other_operation_rejected", Protocol: p, Direction: DirEncodeResponse,
			Field: "EncodeResponse 只接受审核响应", SourceRef: "mistral/adapter.go",
			NewResponse: func() *canonical.Response { return &canonical.Response{} },
			WantErr:     true,
		},
		{
			Name: p + "/decode_stream/unsupported", Protocol: p, Direction: DirDecodeStream,
			Field: "DecodeStreamEvent 拒绝", SourceRef: "vendorformat/base.go(没有流式响应)",
			WireBody: `{}`, WantErr: true,
		},
		{
			Name: p + "/encode_stream/unsupported", Protocol: p, Direction: DirEncodeStream,
			Field: "EncodeStreamEvent 拒绝", SourceRef: "vendorformat/base.go(没有流式响应)",
			NewStreamEvent: func() *canonical.StreamEvent { return &canonical.StreamEvent{Type: canonical.StreamEventDelta} },
			WantErr:        true,
		},
	}
}

func modelArmorCases() []ConversionCase {
	const p = "google_model_armor"
	flaggedTrue := true
	return []ConversionCase{
		{
			Name: p + "/decode_request/unsupported", Protocol: p, Direction: DirDecodeRequest,
			Field: "DecodeRequest 拒绝", SourceRef: "vendorformat/base.go(非对话请求由端点目录识别)",
			WireBody: `{"userPromptData":{"text":"hello"}}`, WantErr: true,
		},
		{
			Name: p + "/encode_request/user_prompt_data", Protocol: p, Direction: DirEncodeRequest,
			Field: "userPromptData.text", SourceRef: "https://docs.cloud.google.com/model-armor/reference/rest/v1/projects.locations.templates/sanitizeUserPrompt",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model:           "default-template",
					OperationID:     "moderation.create",
					ModerationInput: &canonical.ModerationRequest{Inputs: []string{"check prompt"}, Single: true},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.JSONEq(t, `{"userPromptData":{"text":"check prompt"}}`, string(body))
			},
		},
		{
			Name: p + "/decode_response/sanitization_result", Protocol: p, Direction: DirDecodeResponse,
			Field: "sanitizationResult", SourceRef: "https://docs.cloud.google.com/model-armor/reference/rest/v1/projects.locations.templates/sanitizeUserPrompt",
			WireBody: `{"sanitizationResult":{"filterMatchState":"MATCH_FOUND","invocationResult":"SUCCESS","filterResults":{"rai":{"raiFilterResult":{"executionState":"EXECUTION_SUCCESS","matchState":"MATCH_FOUND","raiFilterTypeResults":{"hate_speech":{"matchState":"MATCH_FOUND","confidenceLevel":"HIGH"}}}}}}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.NotNil(t, resp.Moderation)
				assert.Len(t, resp.Moderation.Results, 1)
				assert.Equal(t, &flaggedTrue, resp.Moderation.Results[0].Flagged)
				assert.True(t, resp.Moderation.Results[0].Categories["hate_speech"])
			},
		},
		{
			Name: p + "/encode_response/sanitization_result", Protocol: p, Direction: DirEncodeResponse,
			Field: "sanitizationResult", SourceRef: "modelarmor/adapter.go",
			NewResponse: func() *canonical.Response {
				return &canonical.Response{
					Resource: canonical.CanonicalResource{OperationID: "moderation.create"},
					Moderation: &canonical.ModerationResult{Results: []canonical.ModerationVerdict{{
						Flagged:        &flaggedTrue,
						Categories:     map[string]bool{"hate": true},
						CategoryScores: map[string]float64{"hate": 0.92},
					}}},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				WireEqual(t, body, "sanitizationResult.filterMatchState", "MATCH_FOUND")
				WireEqual(t, body, "sanitizationResult.filterResults.rai.raiFilterResult.raiFilterTypeResults.hate_speech.matchState", "MATCH_FOUND")
			},
		},
	}
}

func azureContentSafetyCases() []ConversionCase {
	const p = "azure_content_safety"
	flaggedResp := func() *canonical.Response {
		flagged := true
		return &canonical.Response{
			Resource: canonical.CanonicalResource{OperationID: "moderation.create"},
			Moderation: &canonical.ModerationResult{Results: []canonical.ModerationVerdict{{
				Flagged:        &flagged,
				Categories:     map[string]bool{"Violence": true, "Hate": false},
				CategoryScores: map[string]float64{"Violence": 4.0 / 6.0, "Hate": 0},
			}}},
		}
	}
	return []ConversionCase{
		{
			Name: p + "/decode_request/unsupported", Protocol: p, Direction: DirDecodeRequest,
			Field: "DecodeRequest 拒绝", SourceRef: "vendorformat/base.go(非对话请求由端点目录识别)",
			WireBody: `{"text":"x"}`, WantErr: true,
		},
		{
			Name: p + "/encode_request/unsupported", Protocol: p, Direction: DirEncodeRequest,
			Field: "EncodeRequest 拒绝非审核请求", SourceRef: "azurecontentsafety/adapter.go",
			NewRequest: func() *canonical.Request { return &canonical.Request{Model: "azure-content-safety-text"} },
			WantErr:    true,
		},
		{
			Name: p + "/decode_response/operation_required", Protocol: p, Direction: DirDecodeResponse,
			Field: "DecodeResponse 需要 operation", SourceRef: "azurecontentsafety/adapter.go(响应按出站 operation 解码)",
			WireBody: `{"blocklistsMatch":[],"categoriesAnalysis":[]}`, WantErr: true,
		},
		{
			Name: p + "/encode_response/analyze_text_result", Protocol: p, Direction: DirEncodeResponse,
			Field: "categoriesAnalysis 四类严重度写出", SourceRef: "azurecontentsafety/adapter.go;ContentSafety AnalyzeTextResult",
			NewResponse: flaggedResp,
			CheckJSON: func(t *testing.T, body []byte) {
				assert.JSONEq(t, `{"blocklistsMatch":[],"categoriesAnalysis":[{"category":"Hate","severity":0},{"category":"SelfHarm","severity":0},{"category":"Sexual","severity":0},{"category":"Violence","severity":4}]}`, string(body))
			},
		},
		{
			Name: p + "/encode_response/other_operation_rejected", Protocol: p, Direction: DirEncodeResponse,
			Field: "EncodeResponse 只接受审核响应", SourceRef: "azurecontentsafety/adapter.go",
			NewResponse: func() *canonical.Response { return &canonical.Response{} },
			WantErr:     true,
		},
		{
			Name: p + "/decode_stream/unsupported", Protocol: p, Direction: DirDecodeStream,
			Field: "DecodeStreamEvent 拒绝", SourceRef: "vendorformat/base.go(没有流式响应)",
			WireBody: `{}`, WantErr: true,
		},
		{
			Name: p + "/encode_stream/unsupported", Protocol: p, Direction: DirEncodeStream,
			Field: "EncodeStreamEvent 拒绝", SourceRef: "vendorformat/base.go(没有流式响应)",
			NewStreamEvent: func() *canonical.StreamEvent { return &canonical.StreamEvent{Type: canonical.StreamEventDelta} },
			WantErr:        true,
		},
	}
}
