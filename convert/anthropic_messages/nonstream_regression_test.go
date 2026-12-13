// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages_test

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestAnthropicDecodeUsageClampsNegativeTextWhenThinkingExceedsOutput(t *testing.T) {
	c, err := convert.NewDefault().Codec("anthropic_messages")
	if err != nil {
		t.Fatal(err)
	}
	resp, _, err := c.DecodeResponse(structure.Call{
		Model:    "claude-sonnet-4-5",
		Endpoint: "anthropic.conversation.anthropic_messages.create",
	}, &structure.Wire{
		Body: []byte(`{
			"id": "msg_1",
			"type": "message",
			"role": "assistant",
			"model": "claude-sonnet-4-5",
			"content": [{"type": "text", "text": "ok"}],
			"stop_reason": "end_turn",
			"usage": {
				"input_tokens": 20,
				"output_tokens": 10,
				"output_tokens_details": {"thinking_tokens": 25}
			}
		}`),
	})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if got := structure.Deref(resp.Language.Usage.OutputTokens.Text); got != 0 {
		t.Fatalf("OutputTokens.Text = %d, want 0", got)
	}
	if got := structure.Deref(resp.Language.Usage.OutputTokens.Reasoning); got != 25 {
		t.Fatalf("OutputTokens.Reasoning = %d, want 25", got)
	}
}
