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
	"github.com/CCH-HQ/llm-routing-core/protocol/gemini"
	"github.com/CCH-HQ/llm-routing-core/protocol/geminiinteractions"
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

func TestStrippedPlaintextReasoningEncodesSafelyAcrossAllOutboundProtocols(t *testing.T) {
	// Case 1: assistant turn with ONLY stripped unsigned reasoning (no text, no tool call),
	// followed by a normal user/assistant turn. Ensures Anthropic & Bedrock Claude do NOT emit
	// empty assistant messages or unsigned thinking blocks, while other codecs preserve plaintext.
	strippedReq := func(model string) *canonical.Request {
		store := false
		return &canonical.Request{
			Model:                  model,
			ClientFormat:           canonical.FormatOpenAIResponses,
			MaxTokens:              1024,
			InlineResponsesHistory: true,
			Session:                canonical.CanonicalSession{Store: &store},
			Messages: []canonical.Message{
				{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "turn1"}}},
				{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{{
					Type:      canonical.ContentTypeReasoning,
					ItemID:    "rs_stripped_only",
					Text:      "reasoning only step",
					Reasoning: &canonical.ReasoningContent{Summary: []string{"reasoning only step"}},
				}}},
				{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "turn2"}}},
				{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{
					{
						Type:      canonical.ContentTypeReasoning,
						ItemID:    "rs_stripped_2",
						Text:      "check auth.go",
						Reasoning: &canonical.ReasoningContent{Summary: []string{"check auth.go"}},
					},
					{Type: canonical.ContentTypeText, Text: "checked auth.go"},
				}},
				{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "turn3"}}},
			},
		}
	}

	t.Run("anthropic_messages omits unsigned thinking and empty reasoning-only assistant turn", func(t *testing.T) {
		wire := encodeAt(t, anthropic.NewAdapter(), "anthropic.conversation.anthropic_messages.create", strippedReq("claude-sonnet-4-5"))
		if strings.Contains(string(wire), `"thinking"`) {
			t.Fatalf("anthropic must not emit unsigned thinking block: %s", wire)
		}
		msgs := gjson.GetBytes(wire, "messages").Array()
		for i, m := range msgs {
			if m.Get("content").IsArray() && len(m.Get("content").Array()) == 0 {
				t.Fatalf("anthropic message[%d] has empty content array: %s", i, wire)
			}
		}
		if !strings.Contains(string(wire), "checked auth.go") {
			t.Fatalf("anthropic dropped assistant text: %s", wire)
		}
	})

	t.Run("bedrock_converse Claude variants and inference profiles omit unsigned reasoning while Nova preserves same-codec plaintext", func(t *testing.T) {
		rejectModels := []string{
			"us.anthropic.claude-sonnet-4-5-20250929-v1:0",
			"us-gov.anthropic.claude-sonnet-4-5-20250929-v1:0",
			"arn:aws-us-gov:bedrock:us-gov-west-1:123456789012:inference-profile/us-gov.anthropic.claude-sonnet-4-5-v1:0",
			"arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/abc123opaque",
			"claude-sonnet-4-5",
		}
		for _, model := range rejectModels {
			claudeReq := strippedReq(model)
			claudeReq.ClientFormat = canonical.FormatBedrockConverse
			claudeWire := encodeAt(t, bedrockconverse.NewAdapter(), "amazon_bedrock.conversation.converse.create", claudeReq)
			if strings.Contains(string(claudeWire), `"reasoningContent"`) {
				t.Fatalf("bedrock model %q must not emit unsigned reasoningContent: %s", model, claudeWire)
			}
			for i, m := range gjson.GetBytes(claudeWire, "messages").Array() {
				if len(m.Get("content").Array()) == 0 {
					t.Fatalf("bedrock model %q message[%d] has empty content: %s", model, i, claudeWire)
				}
			}
		}
		novaReq := strippedReq("amazon.nova-pro-v1:0")
		novaReq.ClientFormat = canonical.FormatBedrockConverse
		novaWire := encodeAt(t, bedrockconverse.NewAdapter(), "amazon_bedrock.conversation.converse.create", novaReq)
		if !strings.Contains(string(novaWire), "check auth.go") {
			t.Fatalf("bedrock Nova should preserve same-codec plaintext reasoning: %s", novaWire)
		}
	})

	t.Run("openai_responses emits inline plaintext reasoning without encrypted_content", func(t *testing.T) {
		wire := encodeAt(t, openairesponses.NewAdapter(), "openai.conversation.responses.create", strippedReq("gpt-5.4"))
		inputRaw := gjson.GetBytes(wire, "input").Raw
		if strings.Contains(inputRaw, "encrypted_content") || strings.Contains(inputRaw, "item_reference") {
			t.Fatalf("openai responses input must not emit encrypted_content or item_reference: %s", inputRaw)
		}
		input := gjson.GetBytes(wire, "input").Array()
		found := 0
		for _, item := range input {
			if item.Get("type").String() == "reasoning" {
				found++
				if item.Get("id").String() == "" || !item.Get("summary").IsArray() || len(item.Get("summary").Array()) == 0 {
					t.Fatalf("invalid stripped reasoning item: %s", item.Raw)
				}
			}
		}
		if found != 2 {
			t.Fatalf("found %d reasoning items, want 2 in %s", found, wire)
		}
	})

	t.Run("openai_chat preserves plaintext reasoning", func(t *testing.T) {
		wire := encodeAt(t, openaicompat.NewAdapter(), "openai.conversation.chat_completions.create", strippedReq("gpt-4o"))
		if !strings.Contains(string(wire), "check auth.go") || !strings.Contains(string(wire), "checked auth.go") {
			t.Fatalf("openai chat lost reasoning or text: %s", wire)
		}
		// DeepSeek reasoner omits pre-last-user reasoning per DeepSeek spec without failing.
		dsWire := encodeAt(t, openaicompat.NewAdapter(), "openai.conversation.chat_completions.create", strippedReq("deepseek-reasoner"))
		if !strings.Contains(string(dsWire), "checked auth.go") {
			t.Fatalf("deepseek chat lost assistant text: %s", dsWire)
		}
	})

	t.Run("google_generate_content preserves plaintext thought without thoughtSignature", func(t *testing.T) {
		wire := encodeAt(t, gemini.NewAdapter(), "google.conversation.gemini_generate_content.create", strippedReq("gemini-2.5-pro"))
		if strings.Contains(string(wire), "thoughtSignature") {
			t.Fatalf("gemini must not emit thoughtSignature: %s", wire)
		}
		if !strings.Contains(string(wire), "check auth.go") || !strings.Contains(string(wire), `"thought":true`) {
			t.Fatalf("gemini lost plaintext thought: %s", wire)
		}
	})

	t.Run("google_interactions preserves plaintext thought without signature", func(t *testing.T) {
		wire := encodeAt(t, geminiinteractions.NewAdapter(), "google.conversation.interactions.create", strippedReq("gemini-2.5-pro"))
		if !strings.Contains(string(wire), "check auth.go") || !strings.Contains(string(wire), "checked auth.go") {
			t.Fatalf("google interactions lost plaintext thought or text: %s", wire)
		}
	})
}

func TestCompactionPlaintextSummaryExtractedOnDecode(t *testing.T) {
	// Verify request decoding (oldProviderItem) populates CompactionContent.Summary.
	bridgeAdapter, err := NewAdapter(openairesponses.NewAdapter()).(*Adapter).ForEndpoint("openai.conversation.responses.create")
	if err != nil {
		t.Fatalf("ForEndpoint: %v", err)
	}
	reqBody := []byte(`{"model":"gpt-5.4","input":[{"type":"compaction_summary","id":"cmp_1","encrypted_content":"enc-1","summary":[{"type":"summary_text","text":"summary from request"},{"type":"summary_text","text":"summary from request"}],"content":[{"type":"encrypted_content","text":"should skip"},{"type":"output_text","text":"second paragraph"}]}]}`)
	decoded, err := bridgeAdapter.DecodeRequest(reqBody, nil)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(decoded.Messages) == 0 || len(decoded.Messages[0].Content) == 0 {
		t.Fatalf("decoded messages = %+v", decoded.Messages)
	}
	blk := decoded.Messages[0].Content[0]
	wantSummary := "summary from request\n\nsecond paragraph"
	if blk.Type != canonical.ContentTypeCompaction || blk.Compaction == nil || blk.Compaction.Summary != wantSummary {
		t.Fatalf("decoded compaction block = %+v, want Summary %q", blk, wantSummary)
	}

	// Verify stateful stream decoding (oldCompactionBlock) also populates CompactionContent.Summary.
	dec := bridgeAdapter.(protocol.StreamDecoderFactory).NewStreamDecoder()
	if _, err := dec.DecodeStreamEvent("response.created", []byte(`{"type":"response.created","response":{"id":"resp_cmp","object":"response","status":"in_progress","model":"gpt-5.4","output":[]}}`)); err != nil {
		t.Fatalf("DecodeStreamEvent(created): %v", err)
	}
	streamEvt := []byte(`{"type":"response.output_item.done","output_index":0,"item":{"id":"cmp_2","type":"compaction","encrypted_content":"enc-2","summary":[{"type":"summary_text","text":"summary from stream"}]}}`)
	events, err := dec.DecodeStreamEvent("response.output_item.done", streamEvt)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	foundSummary := ""
	for _, ev := range events {
		for _, item := range ev.ProviderItems {
			if item.Compaction != nil && item.Compaction.Summary != "" {
				foundSummary = item.Compaction.Summary
			}
		}
	}
	if foundSummary != "summary from stream" {
		t.Fatalf("stream compaction Summary = %q, want %q (events=%+v)", foundSummary, "summary from stream", events)
	}
}
