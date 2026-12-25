// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponsescounttokens_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/tidwall/gjson"
)

func wire(body string) *structure.Wire {
	return &structure.Wire{Body: []byte(body), Header: http.Header{}, Query: url.Values{}, PathParams: map[string]string{}}
}

func codec(t *testing.T, id string) *convert.Codec {
	t.Helper()
	c, err := convert.Default().Codec(id)
	if err != nil {
		t.Fatalf("codec %s: %v", id, err)
	}
	return c
}

func TestOpenAIResponsesCountTokensRoundTripAndCrossCodec(t *testing.T) {
	oai := codec(t, "openai_responses_count_tokens")
	anth := codec(t, "anthropic_count_tokens")

	const inboundBody = `{
		"model": "gpt-4.1",
		"instructions": "You are a concise assistant.",
		"input": [
			{"role": "user", "content": [{"type": "input_text", "text": "Count these tokens."}]}
		],
		"tools": [
			{
				"type": "function",
				"name": "get_weather",
				"description": "Look up weather",
				"parameters": {"type": "object", "properties": {"city": {"type": "string"}}}
			}
		],
		"tool_choice": "auto",
		"reasoning": {"effort": "medium"}
	}`

	call := structure.Call{
		Model:       "gpt-4.1",
		Endpoint:    "openai.token_count.create",
		ClientCodec: "openai_responses_count_tokens",
	}
	req, _, err := oai.DecodeRequest(call, wire(inboundBody))
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	// Re-encode to OpenAI Responses input_tokens wire format.
	outOAI, _, err := oai.EncodeRequest(structure.Call{
		Model:       "gpt-4.1",
		Endpoint:    "openai.token_count.create",
		ClientCodec: "openai_responses_count_tokens",
		WriteModel:  true,
	}, req)
	if err != nil {
		t.Fatalf("EncodeRequest openai_responses_count_tokens: %v", err)
	}
	if got := gjson.GetBytes(outOAI.Body, "model").String(); got != "gpt-4.1" {
		t.Fatalf("model = %q, want gpt-4.1", got)
	}
	if got := gjson.GetBytes(outOAI.Body, "input.0.content").String(); got != "You are a concise assistant." {
		t.Fatalf("input.0.content = %q, want preserved instructions; body=%s", got, outOAI.Body)
	}
	if !gjson.GetBytes(outOAI.Body, "input").IsArray() || len(gjson.GetBytes(outOAI.Body, "input").Array()) == 0 {
		t.Fatalf("expected non-empty input array, got %s", outOAI.Body)
	}
	if got := gjson.GetBytes(outOAI.Body, "tools.0.name").String(); got != "get_weather" {
		t.Fatalf("tools.0.name = %q, want get_weather", got)
	}

	// Cross-encode to Anthropic count_tokens.
	outAnth, _, err := anth.EncodeRequest(structure.Call{
		Model:       "claude-sonnet-4-5",
		Endpoint:    "anthropic.token_count.create",
		ClientCodec: "openai_responses_count_tokens",
		WriteModel:  true,
	}, req)
	if err != nil {
		t.Fatalf("EncodeRequest anthropic_count_tokens: %v", err)
	}
	if got := gjson.GetBytes(outAnth.Body, "messages.0.role").String(); got != "user" {
		t.Fatalf("anthropic messages.0.role = %q, want user; body=%s", got, outAnth.Body)
	}

	// Response decode & encode preserves object="response.input_tokens" and input_tokens.
	resp, _, err := oai.DecodeResponse(call, wire(`{"object":"response.input_tokens","input_tokens":42}`))
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if resp.Language == nil || resp.Language.Ext.TokenCountResult == nil || resp.Language.Ext.TokenCountResult.TotalTokens != 42 {
		t.Fatalf("unexpected decoded TokenCountResult: %+v", resp.Language)
	}
	respWire, _, err := oai.EncodeResponse(call, resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	if got := gjson.GetBytes(respWire.Body, "object").String(); got != "response.input_tokens" {
		t.Fatalf("response object = %q, want response.input_tokens; body=%s", got, respWire.Body)
	}
	if got := gjson.GetBytes(respWire.Body, "input_tokens").Int(); got != 42 {
		t.Fatalf("response input_tokens = %d, want 42; body=%s", got, respWire.Body)
	}
}
