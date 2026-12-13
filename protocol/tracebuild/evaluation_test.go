// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	epDecisions      = "openai.evaluation.create"
	epSystemOne      = "typesafe.evaluation.create"
	epMistralMod     = "mistral.moderation.create"
	epMistralChatMod = "mistral.moderation.create~chat"
)

func buildJSON(t *testing.T, endpoint, request, response string, status int) Trace {
	t.Helper()
	trace, err := Build(Input{CatalogEndpointID: endpoint, Request: []byte(request), RequestContentType: jsonCT, Response: []byte(response), ResponseContentType: jsonCT, StatusCode: status})
	require.NoError(t, err)
	_, err = json.Marshal(trace)
	require.NoError(t, err, "trace must encode to JSON")
	return trace
}

func TestEvaluationRequestKeepsQuestionsOutOfParameters(t *testing.T) {
	trace := buildJSON(t, epSystemOne, `{"model":"jev-latest","state":"hello","questions":{"spam":{"type":"noul"}}}`, ``, 200)
	params := blocksOfType(trace.Request, BlockParameters)
	require.Len(t, params, 1)
	assert.Equal(t, map[string]any{"model": "jev-latest"}, params[0].Meta)
	state := blocksOfType(trace.Request, BlockUserInput)
	require.Len(t, state, 1)
	assert.Equal(t, "hello", state[0].Text)
	assert.Equal(t, "request.state", state[0].Path)
	assert.Nil(t, state[0].Meta)
	assert.Equal(t, CoverageStructured, trace.Coverage)
}

func TestEvaluationDecisionsInputString(t *testing.T) {
	trace := buildJSON(t, epDecisions, `{"model":"gpt-6-luna","input":"refund please","questions":[{"type":"predicate","instructions":"Is it a refund request?"}]}`, ``, 200)
	input := blocksOfType(trace.Request, BlockUserInput)
	require.Len(t, input, 1)
	assert.Equal(t, "refund please", input[0].Text)
	assert.Equal(t, "request.input", input[0].Path)
	questions := blocksOfType(trace.Request, BlockEvaluationQuestion)
	require.Len(t, questions, 1)
	assert.Empty(t, questions[0].Name)
	assert.Nil(t, questions[0].Input)
	assert.Equal(t, map[string]any{"questionType": "predicate", "index": 0}, questions[0].Meta)
}

func TestEvaluationDecisionsAnswerNameFromRequest(t *testing.T) {
	request := `{"questions":[{"type":"predicate","name":"spam","instructions":"x"},{"type":"predicate","instructions":"y"}]}`
	response := `{"answers":[{"type":"predicate","probability":0.25},{"type":"predicate","name":null,"probability":0.5},{"type":"predicate","name":"extra","probability":1}]}`
	answers := blocksOfType(buildJSON(t, epDecisions, request, response, 200).Response, BlockEvaluationAnswer)
	require.Len(t, answers, 3)
	assert.Equal(t, "spam", answers[0].Name)
	assert.Empty(t, answers[1].Name)
	assert.Equal(t, 1, answers[1].Meta["index"])
	assert.Equal(t, "extra", answers[2].Name)
	assert.InDelta(t, 0.25, answers[0].Meta["probability"], 1e-12)
}

func TestEvaluationMalformedAnswers(t *testing.T) {
	response := `{"answers":[` +
		`{"type":"future","value":1},` +
		`7,` +
		`{"type":"predicate","probability":"high"},` +
		`{"type":"score","score":1e999,"confidence":0.5,"probabilities":[{"value":0,"probability":1e999},{"value":1,"label":"ok","probability":0.5},"x"]},` +
		`{"type":"choice","choice":{"nested":true},"probabilities":{"a":1}}]}`
	trace := buildJSON(t, epDecisions, `{}`, response, 200)
	require.Len(t, trace.Response, 5)

	assert.Equal(t, BlockUnknown, trace.Response[0].Type)
	assert.Equal(t, "future", trace.Response[0].Meta["itemType"])
	assert.JSONEq(t, `{"type":"future","value":1}`, string(trace.Response[0].Output))
	assert.Equal(t, BlockUnknown, trace.Response[1].Type)

	predicate := trace.Response[2]
	assert.Equal(t, BlockEvaluationAnswer, predicate.Type)
	assert.NotContains(t, predicate.Meta, "probability")

	score := trace.Response[3]
	assert.NotContains(t, score.Meta, "score")
	assert.InDelta(t, 0.5, score.Meta["confidence"], 1e-12)
	assert.JSONEq(t, `[{"value":1,"label":"ok","probability":0.5}]`, string(score.Output))

	choice := trace.Response[4]
	assert.NotContains(t, choice.Meta, "choice")
	assert.Empty(t, choice.Text)
	assert.Nil(t, choice.Output)
}

func TestEvaluationSystemOneLooseFields(t *testing.T) {
	request := `{"state":["a","b"],"questions":{` +
		`"q1":{"type":"noul","instructions":{"task":"find ads"},"criteria":{"true":["ad","promo"],"false":null}},` +
		`"q2":{"type":"choice","criteria":{"yes":null,"no":{"when":"never"}}},` +
		`"q3":"oops"}}`
	response := `{"answers":{"q4":{"type":"score","score":0.5,"confidence":0.9,"legend":{"0":"bad","good":{"note":1}},"probabilities":{"0":0.5,"good":0.5,"broken":"x"}},"q5":[]}}`
	trace := buildJSON(t, epSystemOne, request, response, 200)

	state := blocksOfType(trace.Request, BlockUserInput)
	require.Len(t, state, 1)
	assert.Equal(t, "[\"a\", \"b\"]", state[0].Text)
	assert.Equal(t, map[string]any{"format": "json"}, state[0].Meta)

	questions := blocksOfType(trace.Request, BlockEvaluationQuestion)
	require.Len(t, questions, 2)
	assert.Equal(t, `{"task":"find ads"}`, questions[0].Text)
	assert.JSONEq(t, `{"true":"[\"ad\",\"promo\"]"}`, string(questions[0].Input))
	assert.JSONEq(t, `{"choices":[{"value":"yes"},{"value":"no","description":"{\"when\":\"never\"}"}]}`, string(questions[1].Input))
	unknown := blocksOfType(trace.Request, BlockUnknown)
	require.Len(t, unknown, 1)
	assert.Equal(t, "q3", unknown[0].Name)
	assert.Equal(t, "request.questions.q3", unknown[0].Path)

	require.Len(t, trace.Response, 2)
	score := trace.Response[0]
	assert.Equal(t, "q4", score.Name)
	assert.JSONEq(t, `[{"value":0,"label":"bad","probability":0.5},{"value":"good","label":"{\"note\":1}","probability":0.5}]`, string(score.Output))
	assert.Equal(t, BlockUnknown, trace.Response[1].Type)
	assert.Equal(t, "q5", trace.Response[1].Name)
}

func TestEvaluationUsage(t *testing.T) {
	decisions := buildJSON(t, epDecisions, `{}`, `{"answers":[],"usage":{"input_tokens":100,"input_tokens_details":{"cached_tokens":40,"cache_write_tokens":10},"output_tokens":3,"output_tokens_details":{"reasoning_tokens":2},"total_tokens":103}}`, 200)
	assert.Equal(t, &Usage{InputTokens: 100, OutputTokens: 3, TotalTokens: 103, ReasoningTokens: 2, CacheReadTokens: 40, CacheWriteTokens: 10}, decisions.Usage)

	systemOne := buildJSON(t, epSystemOne, `{}`, `{"answers":{},"usage":{"input_tokens":96,"output_tokens":4}}`, 200)
	assert.Equal(t, &Usage{InputTokens: 96, OutputTokens: 4, TotalTokens: 100}, systemOne.Usage)

	assert.Nil(t, buildJSON(t, epSystemOne, `{}`, `{"answers":{}}`, 200).Usage)
}

func TestModerationFlagged(t *testing.T) {
	response := `{"results":[` +
		`{"flagged":false,"categories":{"violence":true}},` +
		`{"flagged":true,"categories":{"violence":false}},` +
		`{"categories":{"pii":true,"law":false}},` +
		`{"categories":{"pii":false}},` +
		`{}]}`
	for _, endpoint := range []string{"openai.moderation.create", epMistralMod, epMistralChatMod} {
		results := blocksOfType(buildJSON(t, endpoint, `{"input":"x"}`, response, 200).Response, BlockModerationResult)
		require.Len(t, results, 5, endpoint)
		var flagged []any
		for _, r := range results {
			flagged = append(flagged, r.Meta["flagged"])
		}
		assert.Equal(t, []any{false, true, true, false, false}, flagged, endpoint)
		assert.Equal(t, "pii", results[2].Text, endpoint)
	}
}

func TestModerationChatRequestShapes(t *testing.T) {
	single := buildJSON(t, epMistralChatMod, `{"model":"m","input":[{"role":"user","content":"hi"},{"role":"assistant","content":null,"tool_calls":[{"id":"c1","function":{"name":"lookup","arguments":"{\"q\":1}"}}]},{"role":"tool","tool_call_id":"c1","content":"42"}]}`, ``, 200)
	require.Len(t, single.Request, 4)
	assert.Equal(t, BlockUserInput, single.Request[1].Type)
	assert.Equal(t, "request.input[0].content", single.Request[1].Path)
	assert.Nil(t, single.Request[1].Meta)
	assert.Equal(t, BlockToolCall, single.Request[2].Type)
	assert.Equal(t, "lookup", single.Request[2].Name)
	assert.Equal(t, BlockToolResult, single.Request[3].Type)
	assert.Equal(t, "42", single.Request[3].Text)

	multi := buildJSON(t, epMistralChatMod, `{"model":"m","input":[[{"role":"system","content":"s"}],[{"role":"user","content":"u"}]]}`, ``, 200)
	require.Len(t, multi.Request, 3)
	assert.Equal(t, BlockSystem, multi.Request[1].Type)
	assert.Equal(t, "request.input[0][0].content", multi.Request[1].Path)
	assert.Equal(t, map[string]any{"conversation": 0}, multi.Request[1].Meta)
	assert.Equal(t, "request.input[1][0].content", multi.Request[2].Path)
	assert.Equal(t, map[string]any{"conversation": 1}, multi.Request[2].Meta)
}

func TestDetailErrorResponses(t *testing.T) {
	text := buildJSON(t, epMistralMod, `{"input":"x"}`, `{"detail":"Unauthorized"}`, 401)
	require.Len(t, text.Response, 1)
	assert.Equal(t, BlockError, text.Response[0].Type)
	assert.Equal(t, "Unauthorized", text.Response[0].Text)
	assert.Equal(t, map[string]any{"status": 401}, text.Response[0].Meta)

	items := buildJSON(t, epMistralChatMod, `{"input":[]}`, `{"detail":[{"loc":["body","model"],"msg":"Field required","type":"missing"},{"loc":["body","input",0],"msg":"Input should be a valid list","type":"list_type"}]}`, 422)
	require.Len(t, items.Response, 1)
	assert.Equal(t, "body.model: Field required\nbody.input.0: Input should be a valid list", items.Response[0].Text)
	assert.Equal(t, "response.detail", items.Response[0].Path)

	openai := buildJSON(t, epDecisions, `{}`, `{"error":{"message":"Invalid model","type":"invalid_request_error","code":"model_not_found"}}`, 404)
	require.Len(t, openai.Response, 1)
	assert.Equal(t, BlockError, openai.Response[0].Type)
	assert.Equal(t, "Invalid model", openai.Response[0].Text)
}

func TestErrorStatusWithoutKnownErrorShape(t *testing.T) {
	body := `{"message":"quota exceeded","error_type":"rate_limit"}`
	for _, endpoint := range []string{epSystemOne, epDecisions, epMistralMod, epMistralChatMod} {
		failed := buildJSON(t, endpoint, `{}`, body, 429)
		require.Len(t, failed.Response, 1, endpoint)
		assert.Equal(t, BlockError, failed.Response[0].Type, endpoint)
		assert.Equal(t, "quota exceeded", failed.Response[0].Text, endpoint)
		assert.JSONEq(t, body, string(failed.Response[0].Output), endpoint)
		assert.Equal(t, map[string]any{"status": 429}, failed.Response[0].Meta, endpoint)

		assert.Empty(t, buildJSON(t, endpoint, `{}`, body, 200).Response, endpoint)
	}
}
