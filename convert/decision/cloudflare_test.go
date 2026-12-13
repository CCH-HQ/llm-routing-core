// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package decision_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/decision"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

const tinyPNGBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

func TestCloudflareClefRequestAndResponseRoundTrip(t *testing.T) {
	wireReq := []byte(`{
		"model": "clef",
		"state": {"message": "I was charged twice for invoice #42."},
		"images": ["data:image/png;base64,` + tinyPNGBase64 + `"],
		"questions": {
			"billing_issue": {"type": "noul", "instructions": "Is this about a billing problem?", "criteria": {"true": "Billing dispute", "false": "Not billing"}},
			"team": {"type": "choice", "instructions": "Which team owns this?", "criteria": {"billing": "Billing team", "technical": "Engineering"}},
			"urgency": {"type": "score", "instructions": "How urgent is this?", "criteria": ["Low", "Medium", "High"]}
		}
	}`)

	req, model, err := decision.DecodeRequest(decision.FormatCloudflareClef, wireReq)
	require.NoError(t, err)
	assert.Equal(t, "clef", model)
	require.Len(t, req.State, 2)
	assert.Equal(t, v4.DecisionModelStatePartTypeFile, req.State[0].Type)
	assert.Equal(t, "image/png", *req.State[0].MediaType)
	assert.Equal(t, v4.DecisionModelStatePartTypeJSON, req.State[1].Type)

	encoded, err := decision.EncodeRequest(decision.FormatCloudflareClef, "@cf/cloudflare/clef", req)
	require.NoError(t, err)
	assert.Equal(t, "clef", gjson.GetBytes(encoded, "model").Str)
	assert.Equal(t, "I was charged twice for invoice #42.", gjson.GetBytes(encoded, "state.message").Str)
	assert.Equal(t, "data:image/png;base64,"+tinyPNGBase64, gjson.GetBytes(encoded, "images.0").Str)
	assert.Equal(t, "noul", gjson.GetBytes(encoded, "questions.billing_issue.type").Str)
	assert.Equal(t, "choice", gjson.GetBytes(encoded, "questions.team.type").Str)
	assert.Equal(t, "score", gjson.GetBytes(encoded, "questions.urgency.type").Str)

	encodedFlash, err := decision.EncodeRequest(decision.FormatCloudflareClef, "@cf/cloudflare/clef-flash", req)
	require.NoError(t, err)
	assert.Equal(t, "clef-flash", gjson.GetBytes(encodedFlash, "model").Str)

	encodedCustom, err := decision.EncodeRequest(decision.FormatCloudflareClef, "custom-alias", req)
	require.NoError(t, err)
	assert.False(t, gjson.GetBytes(encodedCustom, "model").Exists(), "non-clef body model selector should be omitted")

	wireResp := []byte(`{
		"result": {
			"model": "clef",
			"answers": {
				"billing_issue": {"type": "noul", "noul": 0.96},
				"team": {"type": "choice", "choice": "billing", "confidence": 0.94, "probabilities": {"billing": 0.94, "technical": 0.06}},
				"urgency": {"type": "score", "score": 1.8, "confidence": 0.85, "legend": {"0": "Low", "1": "Medium", "2": "High"}, "probabilities": {"0": 0.05, "1": 0.15, "2": 0.8}}
			},
			"usage": {"input_tokens": 187, "output_tokens": 0}
		},
		"success": true,
		"errors": [],
		"messages": []
	}`)

	decodedResp, err := decision.DecodeResponse(decision.FormatCloudflareClef, wireResp, req)
	require.NoError(t, err)
	require.NotNil(t, decodedResp.Response)
	assert.Equal(t, "clef", *decodedResp.Response.ModelID)
	require.NotNil(t, decodedResp.Usage)
	assert.Equal(t, int64(187), *decodedResp.Usage.InputTokens)
	assert.InDelta(t, 0.96, *decodedResp.Answers["billing_issue"].Probability, 1e-9)
	assert.Equal(t, "billing", *decodedResp.Answers["team"].Choice)
	assert.InDelta(t, 1.8, *decodedResp.Answers["urgency"].Score, 1e-9)

	// Re-encode into OpenAI Decisions (as CCHP moderation consumes) and back into Cloudflare Clef.
	openAIWire, err := decision.EncodeResponse(decision.FormatDecisions, decision.ResponseInputOf(decodedResp, req))
	require.NoError(t, err)
	assert.Equal(t, "predicate", gjson.GetBytes(openAIWire, "answers.0.type").Str)
	assert.InDelta(t, 0.96, gjson.GetBytes(openAIWire, "answers.0.probability").Num, 1e-9)
	assert.Equal(t, int64(187), gjson.GetBytes(openAIWire, "usage.input_tokens").Int())

	cfWire, err := decision.EncodeResponse(decision.FormatCloudflareClef, decision.ResponseInputOf(decodedResp, req))
	require.NoError(t, err)
	assert.True(t, gjson.GetBytes(cfWire, "success").Bool())
	assert.True(t, gjson.GetBytes(cfWire, "errors").IsArray())
	assert.Empty(t, gjson.GetBytes(cfWire, "errors").Array())
	assert.InDelta(t, 0.96, gjson.GetBytes(cfWire, "result.answers.billing_issue.noul").Num, 1e-9)
}

func TestCloudflareClefPromptTokensFallbackAndErrorEnvelope(t *testing.T) {
	req, _, err := decision.DecodeRequest(decision.FormatDecisions, []byte(`{
		"model": "@cf/cloudflare/clef-flash",
		"input": "hello world",
		"questions": [{"type": "predicate", "name": "cyber", "instructions": "Cyberattack content?"}]
	}`))
	require.NoError(t, err)

	promptTokensResp := []byte(`{
		"result": {
			"model": "clef-flash",
			"answers": {"cyber": {"type": "noul", "noul": 0.02}},
			"usage": {"prompt_tokens": 42, "completion_tokens": 0}
		},
		"success": true,
		"errors": [],
		"messages": []
	}`)
	facts, err := decision.ReadFormatFacts(decision.FormatCloudflareClef, promptTokensResp)
	require.NoError(t, err)
	assert.Equal(t, "clef-flash", facts.Model)
	assert.Equal(t, int64(42), facts.InputTokens)
	assert.Equal(t, map[string]int64{"output_tokens": 0}, facts.Unbilled)

	resp, err := decision.DecodeResponse(decision.FormatCloudflareClef, promptTokensResp, req)
	require.NoError(t, err)
	assert.InDelta(t, 0.02, *resp.Answers["cyber"].Probability, 1e-9)

	for name, errBody := range map[string]string{
		"success_false_with_errors": `{"result":null,"success":false,"errors":[{"code":1000,"message":"Invalid input schema"}],"messages":[]}`,
		"success_false_empty_errs":  `{"result":null,"success":false,"errors":[],"messages":[]}`,
		"errors_non_empty":          `{"result":{"answers":{}},"success":true,"errors":[{"code":5000,"message":"Internal failure"}],"messages":[]}`,
		"missing_result_object":     `{"result":null,"success":true,"errors":[],"messages":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := decision.ReadFormatFacts(decision.FormatCloudflareClef, []byte(errBody))
			require.Error(t, err)
			_, err = decision.DecodeAnswers(decision.FormatCloudflareClef, []byte(errBody), req)
			require.Error(t, err)
		})
	}
}

func TestCloudflareClefLimitsAndImageValidation(t *testing.T) {
	// Reject >64 questions.
	many := make([]map[string]any, 65)
	for i := range many {
		many[i] = map[string]any{"type": "predicate", "name": fmt.Sprintf("q_%d", i), "instructions": "Check"}
	}
	raw65, err := json.Marshal(map[string]any{"model": "clef", "input": "hi", "questions": many})
	require.NoError(t, err)
	req65, _, err := decision.DecodeRequest(decision.FormatDecisions, raw65)
	require.NoError(t, err)
	_, err = decision.EncodeRequest(decision.FormatCloudflareClef, "@cf/cloudflare/clef", req65)
	var unsupported *structure.UnsupportedError
	require.ErrorAs(t, err, &unsupported)
	assert.Equal(t, "questions", unsupported.Field)

	// Reject remote image URL.
	rawRemoteURL := []byte(`{
		"model": "clef",
		"input": [{"role": "user", "content": [{"type": "input_text", "text": "check"}, {"type": "input_image", "image_url": "https://example.com/a.png"}]}],
		"questions": [{"type": "predicate", "name": "safe", "instructions": "Safe?"}]
	}`)
	reqRemote, _, err := decision.DecodeRequest(decision.FormatDecisions, rawRemoteURL)
	require.NoError(t, err)
	_, err = decision.EncodeRequest(decision.FormatCloudflareClef, "@cf/cloudflare/clef", reqRemote)
	require.Error(t, err)
	var rerr *routingerr.Error
	require.ErrorAs(t, err, &rerr)
	assert.Equal(t, routingerr.KindUnprocessable, rerr.Kind)

	// Reject unsupported MIME type (image/gif).
	rawGIF := []byte(`{
		"model": "clef",
		"input": [{"role": "user", "content": [{"type": "input_image", "image_url": "data:image/gif;base64,R0lGODlhAQABAAAAACw="}]}],
		"questions": [{"type": "predicate", "name": "safe", "instructions": "Safe?"}]
	}`)
	reqGIF, _, err := decision.DecodeRequest(decision.FormatDecisions, rawGIF)
	require.NoError(t, err)
	_, err = decision.EncodeRequest(decision.FormatCloudflareClef, "@cf/cloudflare/clef", reqGIF)
	require.ErrorAs(t, err, &rerr)

	// Reject >4 images.
	parts := make([]map[string]any, 5)
	for i := range parts {
		parts[i] = map[string]any{"type": "input_image", "image_url": "data:image/webp;base64," + tinyPNGBase64}
	}
	raw5Img, err := json.Marshal(map[string]any{
		"model":     "clef",
		"input":     []map[string]any{{"role": "user", "content": parts}},
		"questions": []map[string]any{{"type": "predicate", "name": "safe", "instructions": "Safe?"}},
	})
	require.NoError(t, err)
	req5Img, _, err := decision.DecodeRequest(decision.FormatDecisions, raw5Img)
	require.NoError(t, err)
	_, err = decision.EncodeRequest(decision.FormatCloudflareClef, "@cf/cloudflare/clef", req5Img)
	require.ErrorAs(t, err, &unsupported)
	assert.Equal(t, "images", unsupported.Field)

	// Accept 4 WebP/JPEG/PNG images and convert OpenAI Decisions messages into state + images.
	rawValid := []byte(`{
		"model": "@cf/cloudflare/clef",
		"input": [
			{"role": "developer", "content": [{"type": "input_text", "text": "Classify safety."}]},
			{"role": "user", "content": [{"type": "input_text", "text": "Look at this."}, {"type": "input_image", "image_url": "data:image/webp;base64,` + tinyPNGBase64 + `"}]}
		],
		"questions": [{"type": "predicate", "name": "violence", "instructions": "Violent?"}]
	}`)
	reqValid, _, err := decision.DecodeRequest(decision.FormatDecisions, rawValid)
	require.NoError(t, err)
	encodedValid, err := decision.EncodeRequest(decision.FormatCloudflareClef, "@cf/cloudflare/clef", reqValid)
	require.NoError(t, err)
	assert.Equal(t, "clef", gjson.GetBytes(encodedValid, "model").Str)
	assert.Equal(t, "data:image/webp;base64,"+tinyPNGBase64, gjson.GetBytes(encodedValid, "images.0").Str)
	assert.Equal(t, "developer", gjson.GetBytes(encodedValid, "state.0.role").Str)
	assert.Equal(t, "Look at this.", gjson.GetBytes(encodedValid, "state.1.content").Str)
}
