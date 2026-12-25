// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/protocol/anthropic"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

const responsesCreateEndpoint = "openai.conversation.responses.create"

// A Responses request that the gateway decodes and encodes again (expanded history, a recomposed turn) keeps the
// client's instructions in the top-level field, and the developer messages the client put in its input stay where
// they were.
func TestResponsesReencodeKeepsTopLevelInstructions(t *testing.T) {
	adapter := bindTo(t, openairesponses.NewAdapter(), responsesCreateEndpoint)
	body := []byte(`{"model":"gpt-5.4","instructions":"You are Codex.","input":[` +
		`{"type":"message","role":"developer","content":[{"type":"input_text","text":"Workspace rules."}]},` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}],"store":false,"stream":true}`)
	req, err := adapter.DecodeRequest(body, nil)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	for _, inline := range []bool{false, true} {
		req.InlineResponsesHistory = inline
		out, err := adapter.EncodeRequest(req)
		if err != nil {
			t.Fatalf("EncodeRequest(inline=%v): %v", inline, err)
		}
		if got := gjson.GetBytes(out, "instructions"); got.Type != gjson.String || got.Str != "You are Codex." {
			t.Fatalf("inline=%v instructions = %s, want the client's top-level instructions: %s", inline, got.Raw, out)
		}
		input := gjson.GetBytes(out, "input").Array()
		if len(input) != 2 {
			t.Fatalf("inline=%v input has %d items, want the client's two: %s", inline, len(input), out)
		}
		if role, text := input[0].Get("role").String(), input[0].Get("content").String(); role != "developer" || text != "Workspace rules." {
			t.Fatalf("inline=%v input[0] = %s, want the client's developer message", inline, input[0].Raw)
		}
		if role := input[1].Get("role").String(); role != "user" {
			t.Fatalf("inline=%v input[1] role = %q, want user", inline, role)
		}
	}
}

// A system prompt that arrived in another format has no instructions field to go back to: it is still written as
// the leading developer message.
func TestResponsesEncodeWritesForeignSystemPromptAsMessage(t *testing.T) {
	req, err := anthropic.NewAdapter().DecodeRequest([]byte(`{"model":"gpt-5.4","max_tokens":64,"system":"be brief","messages":[{"role":"user","content":"hello"}]}`), nil)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	out, err := bindTo(t, openairesponses.NewAdapter(), responsesCreateEndpoint).EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	if gjson.GetBytes(out, "instructions").Exists() {
		t.Fatalf("an Anthropic system prompt must not become top-level instructions: %s", out)
	}
	first := gjson.GetBytes(out, "input.0")
	if first.Get("role").String() != "developer" || first.Get("content").String() != "be brief" {
		t.Fatalf("input[0] = %s, want the system prompt as a developer message: %s", first.Raw, out)
	}
}
