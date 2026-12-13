package anthropic

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestEncodeRequest_EmptyMessageContent_NeverNull(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Operation: canonical.OperationGenerate,
		Model:     "claude-opus-4-7",
		MaxTokens: 64,
		Messages: []canonical.Message{
			{Role: canonical.RoleUser, Content: nil},
		},
	}

	body, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil {
		t.Fatalf("encoded body not JSON: %v\nbody: %s", err, string(body))
	}
	var messages []map[string]json.RawMessage
	if err := json.Unmarshal(obj["messages"], &messages); err != nil {
		t.Fatalf("messages not array: %v\nbody: %s", err, string(body))
	}
	if len(messages) != 1 {
		t.Fatalf("messages len = %d, want 1; body=%s", len(messages), string(body))
	}
	contentRaw := messages[0]["content"]
	if string(contentRaw) == "null" {
		t.Fatalf("content is JSON null (Bedrock rejects); body=%s", string(body))
	}
	if !strings.HasPrefix(strings.TrimSpace(string(contentRaw)), "[") {
		t.Fatalf("content not a JSON array; got %q; body=%s", string(contentRaw), string(body))
	}
}

func TestEncodeRequest_EmptyContent_AllImagesFilteredByModel(t *testing.T) {
	a := NewAdapter()

	req := &canonical.Request{
		Operation: canonical.OperationGenerate,
		Model:     "claude-3-haiku-20240307",
		MaxTokens: 64,
		Messages: []canonical.Message{
			{
				Role: canonical.RoleUser,
				Content: []canonical.ContentBlock{{
					Type:  canonical.ContentTypeImage,
					Image: &canonical.ImageContent{URL: "https://x/img.png"},
				}},
			},
		},
	}

	body, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if !strings.Contains(string(obj["messages"]), `"content":[`) {
		t.Fatalf("expected content to be a JSON array; got body=%s", string(body))
	}
}

func TestEncodeRequest_EmptyThinkingBlock_NeverMissingField(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Operation: canonical.OperationGenerate,
		Model:     "claude-opus-4-7",
		MaxTokens: 64,
		Messages: []canonical.Message{
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}},
			{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{
				{
					Type: canonical.ContentTypeReasoning,

					Reasoning: &canonical.ReasoningContent{Signature: "sig-only"},
				},
				{Type: canonical.ContentTypeText, Text: "hello"},
			}},
		},
	}

	body, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var obj map[string]json.RawMessage
	_ = json.Unmarshal(body, &obj)
	var messages []map[string]json.RawMessage
	_ = json.Unmarshal(obj["messages"], &messages)
	if len(messages) != 2 {
		t.Fatalf("messages = %d, want 2; body=%s", len(messages), body)
	}

	assert.JSONEq(t, `[{"type":"thinking","thinking":"","signature":"sig-only"},{"type":"text","text":"hello"}]`, string(messages[1]["content"]),
		"want the signed thinking block kept with an empty thinking field")
	if len(req.FieldAudit) != 0 {
		t.Fatalf("FieldAudit = %+v, want none", req.FieldAudit)
	}
}

func TestEncodeRequest_EmptyAssistantTurn_NeverNull(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Operation: canonical.OperationGenerate,
		Model:     "claude-opus-4-7",
		MaxTokens: 64,
		Messages: []canonical.Message{
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}},
			{Role: canonical.RoleAssistant, Content: nil},
		},
	}

	body, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var obj map[string]json.RawMessage
	_ = json.Unmarshal(body, &obj)
	var messages []map[string]json.RawMessage
	_ = json.Unmarshal(obj["messages"], &messages)
	for i, msg := range messages {
		if string(msg["content"]) == "null" {
			t.Fatalf("messages[%d].content is null; body=%s", i, string(body))
		}
	}
}
