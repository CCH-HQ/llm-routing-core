package anthropic

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestEncodeRequest_SystemRolePromotedToTopLevel(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "claude-haiku-4-5-20251001",
		Messages: []canonical.Message{
			{
				Role: canonical.RoleSystemInstruction,
				Content: []canonical.ContentBlock{
					{Type: canonical.ContentTypeText, Text: "be concise"},
				},
			},
			{
				Role: canonical.RoleSystem,
				Content: []canonical.ContentBlock{
					{Type: canonical.ContentTypeText, Text: "tone: friendly"},
				},
			},
			{
				Role: canonical.RoleUser,
				Content: []canonical.ContentBlock{
					{Type: canonical.ContentTypeText, Text: "hello"},
				},
			},
		},
	}
	body, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("unmarshal: %v\nbody=%s", err, body)
	}
	rawMessages, ok := raw["messages"].([]any)
	if !ok {
		t.Fatalf("messages missing or not array, body=%s", body)
	}
	if len(rawMessages) != 1 {
		t.Fatalf("messages length=%d want 1 (system roles must promote to top-level system), body=%s", len(rawMessages), body)
	}
	first, _ := rawMessages[0].(map[string]any)
	if got, _ := first["role"].(string); got != "user" {
		t.Fatalf("first message role=%q want \"user\", body=%s", got, body)
	}
	for _, m := range rawMessages {
		entry, _ := m.(map[string]any)
		if role, _ := entry["role"].(string); role == "system" || role == "system_instruction" {
			t.Fatalf("messages still contains system role entry: %+v\nbody=%s", entry, body)
		}
	}
	system := raw["system"]
	if system == nil {
		t.Fatalf("system field missing, body=%s", body)
	}
	dumped, _ := json.Marshal(system)
	if !strings.Contains(string(dumped), "be concise") || !strings.Contains(string(dumped), "tone: friendly") {
		t.Fatalf("system field missing system message text, got=%s\nbody=%s", dumped, body)
	}
}

func TestEncodeRequest_DeveloperRolePromotedToTopLevel(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "claude-haiku-4-5-20251001",
		Messages: []canonical.Message{
			{Role: canonical.RoleDeveloper, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "dev hint"}}},
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hello"}}},
		},
	}
	body, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("unmarshal: %v\nbody=%s", err, body)
	}
	for _, m := range raw["messages"].([]any) {
		entry := m.(map[string]any)
		if role, _ := entry["role"].(string); role == "developer" {
			t.Fatalf("developer message must not leak into messages array: %+v\nbody=%s", entry, body)
		}
	}
	dumped, _ := json.Marshal(raw["system"])
	if !strings.Contains(string(dumped), "dev hint") {
		t.Fatalf("developer text not promoted to system field, body=%s", body)
	}
}

func TestEncodeRequest_CrossSDKRolesNormalizedToWire(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "claude-haiku-4-5-20251001",
		Messages: []canonical.Message{
			{Role: canonical.RoleModel, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "prior reply"}}},
			{Role: canonical.RoleTool, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "tool out"}}},
			{Role: canonical.RoleFunction, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "fn out"}}},
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "next"}}},
		},
	}
	body, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("unmarshal: %v\nbody=%s", err, body)
	}
	allowed := map[string]bool{"user": true, "assistant": true}
	rawMessages, _ := raw["messages"].([]any)
	if len(rawMessages) == 0 {
		t.Fatalf("messages array missing, body=%s", body)
	}
	for _, m := range rawMessages {
		entry, _ := m.(map[string]any)
		role, _ := entry["role"].(string)
		if !allowed[role] {
			t.Fatalf("Anthropic wire 不允许 role=%q,身上 message=%+v\nbody=%s", role, entry, body)
		}
	}
}

func TestEncodeRequest_UnknownRoleDowngradesToUser(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "claude-haiku-4-5-20251001",
		Messages: []canonical.Message{
			{Role: canonical.Role("aliens"), Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "x"}}},
		},
	}
	body, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("unmarshal: %v\nbody=%s", err, body)
	}
	first := raw["messages"].([]any)[0].(map[string]any)
	if role, _ := first["role"].(string); role != "user" {
		t.Fatalf("unknown role should downgrade to user, got %q\nbody=%s", role, body)
	}
}

func TestIsAnthropicAdaptiveModelPrefixesAndFutureFamilies(t *testing.T) {
	cases := map[string]bool{
		"claude-opus-5-6":                 true,
		"anthropic/claude-opus-5-6":       true,
		"anthropic/claude-sonnet-5-6":     true,
		"anthropic/claude-opus-6-0":       true,
		"us.anthropic.claude-opus-5-6-v1": true,
		"claude-aurora-6-0":               true,
		"claude-fable-6-0":                true,
		"claude-sonnet-4-6":               true,
		"claude-sonnet-4-5":               false,
		"claude-instant":                  false,
		"claude-instant-1.2":              false,
		"gpt-5":                           false,
	}
	for model, want := range cases {
		if got := isAnthropicAdaptiveModel(model); got != want {
			t.Errorf("isAnthropicAdaptiveModel(%q) = %v, want %v", model, got, want)
		}
	}
}
