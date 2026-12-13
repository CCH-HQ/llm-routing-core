// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mistralchat_test

import (
	"testing"

	"github.com/tidwall/gjson"

	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestMistralNonStreamToolArgNormalizationAndNegativeUsageClamp(t *testing.T) {
	c, err := convert.NewDefault().Codec("mistral_chat")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{
		Model:       "mistral-large-latest",
		Endpoint:    "mistral.conversation.chat_completions.create",
		ClientCodec: "mistral_chat",
	}

	resp, _, err := c.DecodeResponse(call, &structure.Wire{
		Body: []byte(`{
			"id": "cmpl-1",
			"object": "chat.completion",
			"choices": [{
				"index": 0,
				"finish_reason": "tool_calls",
				"message": {
					"role": "assistant",
					"content": null,
					"tool_calls": [
						{"id": "callnull1", "type": "function", "function": {"name": "fn_null", "arguments": "null"}},
						{"id": "callraw01", "type": "function", "function": {"name": "fn_raw", "arguments": "unquoted raw"}}
					]
				}
			}],
			"usage": {"prompt_tokens": 10, "completion_tokens": -3, "prompt_tokens_details": {"cached_tokens": -5}}
		}`),
	})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if len(resp.Language.Content) != 2 {
		t.Fatalf("len(content)=%d, want 2", len(resp.Language.Content))
	}
	if got := structure.Deref(resp.Language.Content[0].Input); got != "{}" {
		t.Fatalf("tool[0].Input = %q, want {}", got)
	}
	if got := structure.Deref(resp.Language.Content[1].Input); got != `"unquoted raw"` {
		t.Fatalf("tool[1].Input = %q, want \"unquoted raw\"", got)
	}
	if structure.Deref(resp.Language.Usage.InputTokens.NoCache) != 10 ||
		structure.Deref(resp.Language.Usage.InputTokens.CacheRead) != 0 ||
		structure.Deref(resp.Language.Usage.OutputTokens.Total) != 0 {
		t.Fatalf("negative token fields not clamped: %+v", resp.Language.Usage)
	}

	resp.Language.Content[0].Input = structure.Ptr("null")
	resp.Language.FinishReason = v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedToolCalls}
	wire, _, err := c.EncodeResponse(call, resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	if got := gjson.GetBytes(wire.Body, "choices.0.message.tool_calls.0.function.arguments").String(); got != "{}" {
		t.Fatalf("EncodeResponse arguments = %q, want {}", got)
	}
}
