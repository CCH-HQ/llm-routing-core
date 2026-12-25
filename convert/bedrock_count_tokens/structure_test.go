// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bedrockcounttokens_test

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

func TestBedrockCountTokensEncodeDecodeAndCrossCodec(t *testing.T) {
	br := codec(t, "bedrock_count_tokens")
	anth := codec(t, "anthropic_count_tokens")

	const anthBody = `{
		"model": "claude-sonnet-4-5",
		"system": [{"type": "text", "text": "Be terse."}],
		"messages": [{"role": "user", "content": [{"type": "text", "text": "Hello Bedrock count-tokens"}]}],
		"tools": [
			{
				"name": "lookup",
				"description": "Find item",
				"input_schema": {"type": "object", "properties": {"id": {"type": "string"}}}
			}
		],
		"tool_choice": {"type": "auto"}
	}`

	req, _, err := anth.DecodeRequest(structure.Call{
		Model:       "claude-sonnet-4-5",
		Endpoint:    "anthropic.token_count.create",
		ClientCodec: "anthropic_count_tokens",
	}, wire(anthBody))
	if err != nil {
		t.Fatalf("DecodeRequest anthropic: %v", err)
	}

	brCall := structure.Call{
		Model:       "anthropic.claude-3-5-sonnet-20241022-v2:0",
		Endpoint:    "amazon_bedrock.token_count.create",
		ClientCodec: "anthropic_count_tokens",
		WriteModel:  true,
	}
	brWire, _, err := br.EncodeRequest(brCall, req)
	if err != nil {
		t.Fatalf("EncodeRequest bedrock_count_tokens: %v", err)
	}
	if gjson.GetBytes(brWire.Body, "model").Exists() {
		t.Fatalf("bedrock count-tokens body must not contain top-level model: %s", brWire.Body)
	}
	if got := gjson.GetBytes(brWire.Body, "input.converse.messages.0.role").String(); got != "user" {
		t.Fatalf("input.converse.messages.0.role = %q, want user; body=%s", got, brWire.Body)
	}
	if got := gjson.GetBytes(brWire.Body, "input.converse.system.0.text").String(); got != "Be terse." {
		t.Fatalf("input.converse.system.0.text = %q, want Be terse.; body=%s", got, brWire.Body)
	}
	if got := gjson.GetBytes(brWire.Body, "input.converse.toolConfig.tools.0.toolSpec.name").String(); got != "lookup" {
		t.Fatalf("input.converse.toolConfig.tools.0.toolSpec.name = %q, want lookup; body=%s", got, brWire.Body)
	}

	// Decode back from Bedrock count-tokens wire shape.
	reReq, _, err := br.DecodeRequest(structure.Call{
		Model:       brCall.Model,
		Endpoint:    brCall.Endpoint,
		ClientCodec: "bedrock_count_tokens",
	}, brWire)
	if err != nil {
		t.Fatalf("DecodeRequest bedrock_count_tokens: %v", err)
	}
	if err := reReq.Validate(); err != nil {
		t.Fatalf("Validate reReq: %v", err)
	}

	// Response decode & encode maps inputTokens <-> TokenCountResult.TotalTokens.
	resp, _, err := br.DecodeResponse(brCall, wire(`{"inputTokens":137}`))
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if resp.Language == nil || resp.Language.Ext.TokenCountResult == nil || resp.Language.Ext.TokenCountResult.TotalTokens != 137 {
		t.Fatalf("unexpected decoded TokenCountResult: %+v", resp.Language)
	}
	outResp, _, err := br.EncodeResponse(brCall, resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	if got := gjson.GetBytes(outResp.Body, "inputTokens").Int(); got != 137 {
		t.Fatalf("inputTokens = %d, want 137; body=%s", got, outResp.Body)
	}
}
