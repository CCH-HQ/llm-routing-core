// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/anthropic"
	"github.com/CCH-HQ/llm-routing-core/protocol/bedrockconverse"
	"github.com/CCH-HQ/llm-routing-core/protocol/openaicompat"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

func boundReasoningRequest(bound string) *canonical.Request {
	scoped := func() map[string]any {
		if bound == "" {
			return nil
		}
		return map[string]any{canonical.ReasoningBoundProtocolField: bound}
	}
	return &canonical.Request{
		Model:        "claude-opus-5-5",
		ClientFormat: canonical.FormatOpenAIResponses,
		MaxTokens:    1024,
		Messages: []canonical.Message{
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "list files"}}},
			{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeReasoning, ItemID: "rs_1", Text: "run ls", Reasoning: &canonical.ReasoningContent{Text: "run ls", Signature: "sig-1"}, ProviderScopedFields: scoped()},
				{Type: canonical.ContentTypeReasoning, ItemID: "rs_1", Reasoning: &canonical.ReasoningContent{RedactedData: "redacted-2"}, ProviderScopedFields: scoped()},
				{Type: canonical.ContentTypeToolCall, ItemID: "fc_1", ToolCall: &canonical.ToolCall{ID: "toolu_1", Name: "exec", Arguments: `{"cmd":"ls"}`}},
			}},
			{Role: canonical.RoleTool, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeToolResult, ToolResult: &canonical.ToolResult{ToolCallID: "toolu_1", Content: "a.go"}}}},
		},
		Tools: []canonical.Tool{{Type: "function", Name: "exec", Parameters: map[string]any{"type": "object", "properties": map[string]any{}}}},
	}
}

func encodeAnthropicMessages(t *testing.T, req *canonical.Request) []byte {
	t.Helper()
	bridge, err := NewAdapter(anthropic.NewAdapter()).(*Adapter).ForEndpoint("anthropic.conversation.anthropic_messages.create")
	if err != nil {
		t.Fatalf("ForEndpoint: %v", err)
	}
	body, err := bridge.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	return body
}

func TestBoundReasoningWritesAnthropicSignatures(t *testing.T) {
	body := encodeAnthropicMessages(t, boundReasoningRequest("anthropic"))
	assistant := gjson.GetBytes(body, "messages.1.content").Array()
	if len(assistant) != 3 {
		t.Fatalf("assistant content = %s", gjson.GetBytes(body, "messages.1.content").Raw)
	}
	if assistant[0].Get("type").String() != "thinking" || assistant[0].Get("thinking").String() != "run ls" || assistant[0].Get("signature").String() != "sig-1" {
		t.Fatalf("thinking block = %s", assistant[0].Raw)
	}
	if assistant[1].Get("type").String() != "redacted_thinking" || assistant[1].Get("data").String() != "redacted-2" {
		t.Fatalf("redacted block = %s", assistant[1].Raw)
	}
	if assistant[2].Get("type").String() != "tool_use" {
		t.Fatalf("tool_use block = %s", assistant[2].Raw)
	}
}

const keptReasoningItem = "{\"id\":\"rs_kept\",\"type\":\"reasoning\",\"summary\":[{\"type\":\"summary_text\",\"text\":\"compare \\u003ca\\u003e & <b>\"}], \"encrypted_content\":\"enc-kept\"}"

func keptReasoningRequest(bound string) *canonical.Request {
	store := false
	return &canonical.Request{
		Model:        "gpt-6.1-sol",
		ClientFormat: canonical.FormatOpenAI,
		Session:      canonical.CanonicalSession{Store: &store},
		Messages: []canonical.Message{
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}},
			{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeReasoning, ItemID: "rs_kept", Reasoning: &canonical.ReasoningContent{}, ProviderScopedFields: map[string]any{
					canonical.ReasoningBoundProtocolField: bound,
					canonical.ReasoningNativeItemField:    keptReasoningItem,
				}},
				{Type: canonical.ContentTypeText, Text: "Answer 1."},
			}},
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "again"}}},
		},
	}
}

func encodeAt(t *testing.T, inner protocol.Adapter, endpoint string, req *canonical.Request) []byte {
	t.Helper()
	bridge, err := NewAdapter(inner).(*Adapter).ForEndpoint(endpoint)
	if err != nil {
		t.Fatalf("ForEndpoint: %v", err)
	}
	body, err := bridge.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	return body
}

func TestKeptReasoningItemWrittenVerbatimToResponses(t *testing.T) {
	for endpoint, want := range map[string]string{
		"openai.conversation.responses.create": keptReasoningItem,
		"xai.conversation.responses.create":    string(structure.JSValue(gjson.Parse(keptReasoningItem))),
	} {
		body := encodeAt(t, openairesponses.NewAdapter(), endpoint, keptReasoningRequest("openairesponses"))
		input := gjson.GetBytes(body, "input").Array()
		if len(input) != 4 {
			t.Fatalf("%s: input = %s", endpoint, gjson.GetBytes(body, "input").Raw)
		}
		if input[1].Raw != want {
			t.Fatalf("%s: reasoning item = %s, want %s", endpoint, input[1].Raw, want)
		}
		if input[2].Get("role").String() != "assistant" || gjson.GetBytes(body, "include.0").String() != "reasoning.encrypted_content" {
			t.Fatalf("%s: body = %s", endpoint, body)
		}
	}
}

func TestKeptReasoningItemNotSentToOtherFormats(t *testing.T) {
	cases := []struct {
		inner    protocol.Adapter
		endpoint string
		path     string
	}{
		{anthropic.NewAdapter(), "anthropic.conversation.anthropic_messages.create", "messages.1.content"},
		{openaicompat.NewAdapter(), "openai.conversation.chat_completions.create", "messages.1"},
	}
	for _, tc := range cases {
		body := encodeAt(t, tc.inner, tc.endpoint, keptReasoningRequest("openairesponses"))
		if strings.Contains(string(body), "rs_kept") || strings.Contains(string(body), "enc-kept") {
			t.Fatalf("%s: body = %s, want no kept reasoning item", tc.endpoint, body)
		}
	}
}

func TestUnboundReasoningIsNotSentToAnthropic(t *testing.T) {
	for _, bound := range []string{"", "openairesponses", "gemini"} {
		body := encodeAnthropicMessages(t, boundReasoningRequest(bound))
		assistant := gjson.GetBytes(body, "messages.1.content").Array()
		if len(assistant) != 1 || assistant[0].Get("type").String() != "tool_use" {
			t.Fatalf("bound %q: assistant content = %s, want only the tool_use", bound, gjson.GetBytes(body, "messages.1.content").Raw)
		}
	}
}

func TestReasoningResponseSignatureUsesItsOriginalNamespace(t *testing.T) {
	for _, namespace := range []string{"anthropic", "google", "bedrock", structure.BedrockClaudeSignatureNamespace} {
		key := "signature"
		if namespace == "google" {
			key = "thoughtSignature"
		}
		old := oldReasoningBlock("thinking", options(namespace, map[string]any{key: "signed"}))
		metadata := reasoningMetadata(old)
		if len(metadata) != 1 || option(metadata, namespace, key).String() != "signed" {
			t.Fatalf("metadata for %s signature = %v", namespace, metadata)
		}
	}
}

func TestLegacyCanonicalAnthropicThinkingCanReplayToConverseClaude(t *testing.T) {
	const endpoint = "amazon_bedrock.conversation.converse.create"
	for _, tc := range []struct {
		name, model, bound, namespace string
		wantSignature                 bool
	}{
		{"legacy Claude bound block", "us.anthropic.claude-sonnet-4-5-20250929-v1:0", "anthropic", "", true},
		{"other Bedrock model", "amazon.nova-pro-v1:0", "anthropic", "", false},
		{"unrelated signer", "us.anthropic.claude-sonnet-4-5-20250929-v1:0", "anthropic", "mistral", false},
		{"unbound legacy block", "us.anthropic.claude-sonnet-4-5-20250929-v1:0", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := boundReasoningRequest(tc.bound)
			req.Model = tc.model
			for _, b := range req.Messages[1].Content {
				if b.Reasoning != nil {
					b.Reasoning.SignatureNamespace = tc.namespace
				}
			}
			wire := encodeAt(t, bedrockconverse.NewAdapter(), endpoint, req)
			if got := strings.Contains(string(wire), `"signature":"sig-1"`); got != tc.wantSignature {
				t.Fatalf("signature presence = %t, want %t in %s", got, tc.wantSignature, wire)
			}
			if !strings.Contains(string(wire), `"toolUse"`) || !strings.Contains(string(wire), `"toolResult"`) {
				t.Fatalf("tool history lost: %s", wire)
			}
		})
	}
}
