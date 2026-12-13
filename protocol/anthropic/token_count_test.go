package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestEncodeRequest_TokenCountFromTexts(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model:     "claude-sonnet-4-20250514",
		Operation: canonical.OperationCountTokens,
		TokenCount: &canonical.TokenCountRequest{
			Texts: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, Text: "You are terse."},
				{Type: canonical.ContentTypeText, Text: "Hello, Claude!"},
			},
			Model: "",
		},
	}
	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	var obj map[string]any
	if err := json.Unmarshal(encoded, &obj); err != nil {
		t.Fatalf("unmarshal encoded: %v body=%s", err, encoded)
	}
	if _, ok := obj["max_tokens"]; ok {
		t.Fatalf("count_tokens body must not contain max_tokens: %s", encoded)
	}
	if _, ok := obj["stream"]; ok {
		t.Fatalf("count_tokens body must not contain stream: %s", encoded)
	}

	var raw anthropicRequest
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal into anthropicRequest: %v", err)
	}
	if raw.Model != "claude-sonnet-4-20250514" {
		t.Fatalf("model = %q, want claude-sonnet-4-20250514", raw.Model)
	}
	if len(raw.Messages) != 1 || raw.Messages[0].Role != "user" {
		t.Fatalf("messages = %+v, want single user message", raw.Messages)
	}
	var blocks []anthropicContentBlock
	if err := json.Unmarshal(raw.Messages[0].Content, &blocks); err != nil {
		t.Fatalf("unmarshal content: %v", err)
	}
	if len(blocks) != 1 || blocks[0].Type != "text" {
		t.Fatalf("blocks = %+v, want single text block", blocks)
	}
	if want := "You are terse.\n\nHello, Claude!"; blocks[0].Text != want {
		t.Fatalf("text = %q, want %q", blocks[0].Text, want)
	}

	if got := a.OutboundPath(canonical.OperationCountTokens); got != "/v1/messages/count_tokens" {
		t.Fatalf("OutboundPath(count_tokens) = %q, want /v1/messages/count_tokens", got)
	}
}

func TestEncodeRequest_TokenCountModelOverride(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model:     "claude-sonnet-4-20250514",
		Operation: canonical.OperationCountTokens,
		TokenCount: &canonical.TokenCountRequest{
			Texts: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "count me"}},
			Model: "claude-haiku-4-5",
		},
	}
	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw anthropicRequest
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if raw.Model != "claude-haiku-4-5" {
		t.Fatalf("model = %q, want TokenCount.Model override claude-haiku-4-5", raw.Model)
	}
}

func TestEncodeRequest_TokenCountOperationOnlyFallsBackToMessages(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model:        "claude-sonnet-4-20250514",
		Operation:    canonical.OperationCountTokens,
		SystemPrompt: "be brief",
		Messages: []canonical.Message{
			{
				Role:    canonical.RoleUser,
				Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi there"}},
			},
			{
				Role:    canonical.RoleAssistant,
				Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hello!"}},
			},
		},
	}
	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	var obj map[string]any
	if err := json.Unmarshal(encoded, &obj); err != nil {
		t.Fatalf("unmarshal obj: %v body=%s", err, encoded)
	}
	if _, ok := obj["max_tokens"]; ok {
		t.Fatalf("count_tokens fallback body must not contain max_tokens: %s", encoded)
	}
	if _, ok := obj["stream"]; ok {
		t.Fatalf("count_tokens fallback body must not contain stream: %s", encoded)
	}

	var raw anthropicRequest
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	var systemStr string
	if err := json.Unmarshal(raw.System, &systemStr); err != nil {
		t.Fatalf("unmarshal system: %v body=%s", err, encoded)
	}
	if systemStr != "be brief" {
		t.Fatalf("system = %q, want %q (separate system field, not flattened)", systemStr, "be brief")
	}

	if len(raw.Messages) != 2 {
		t.Fatalf("messages = %+v, want 2 multi-turn messages", raw.Messages)
	}
	if raw.Messages[0].Role != "user" || raw.Messages[1].Role != "assistant" {
		t.Fatalf("roles = [%q,%q], want [user, assistant]", raw.Messages[0].Role, raw.Messages[1].Role)
	}
	var userBlocks []anthropicContentBlock
	if err := json.Unmarshal(raw.Messages[0].Content, &userBlocks); err != nil {
		t.Fatalf("unmarshal user content: %v", err)
	}
	if len(userBlocks) != 1 || userBlocks[0].Text != "hi there" {
		t.Fatalf("user blocks = %+v, want single 'hi there' text (not merged with system/assistant)", userBlocks)
	}
}

func TestEncodeRequest_TokenCountNoTextErrors(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model:      "claude-sonnet-4-20250514",
		Operation:  canonical.OperationCountTokens,
		TokenCount: &canonical.TokenCountRequest{},
	}
	if _, err := a.EncodeRequest(req); err == nil {
		t.Fatal("EncodeRequest with empty TokenCount.Texts should error")
	}
}

func TestDecodeResponse_CountTokens(t *testing.T) {
	a := NewAdapter()
	resp, err := a.DecodeResponse([]byte(`{"input_tokens":2095}`), nil)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if resp.Usage.InputTokens != 2095 {
		t.Fatalf("InputTokens = %d, want 2095", resp.Usage.InputTokens)
	}
	if resp.Usage.TotalTokens != 2095 {
		t.Fatalf("TotalTokens = %d, want 2095", resp.Usage.TotalTokens)
	}
	if resp.Usage.OutputTokens != 0 {
		t.Fatalf("OutputTokens = %d, want 0 (count endpoint has no output)", resp.Usage.OutputTokens)
	}
}

func TestEncodeRequest_CountTokensFollowsOfficialSchema(t *testing.T) {
	a := NewAdapter()
	budget := 2048
	req := &canonical.Request{
		Model:     "claude-sonnet-4-5",
		Operation: canonical.OperationCountTokens,
		Messages: []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "find a lamp"}},
		}},
		Tools: []canonical.Tool{
			{Name: "find_lamp"},
			{Name: "find_book", Parameters: map[string]any{"properties": map[string]any{"title": map[string]any{"type": "string"}}}},
		},
		ToolChoice: &canonical.ToolChoice{Type: "required"},
		Reasoning:  &canonical.ReasoningConfig{BudgetTokens: &budget},
	}
	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	const want = `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"text","text":"find a lamp"}]}],"tools":[{"name":"find_lamp","input_schema":{"type":"object"}},{"name":"find_book","input_schema":{"type":"object","properties":{"title":{"type":"string"}}}}],"tool_choice":{"type":"any"},"thinking":{"type":"enabled","budget_tokens":2048}}`
	var got, expected any
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, encoded)
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatalf("unmarshal want: %v", err)
	}
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(expected)
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("body = %s\nwant   %s", gotJSON, wantJSON)
	}
}

func TestEncodeRequest_CountTokensRequiresMessages(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{Model: "claude-sonnet-4-5", Operation: canonical.OperationCountTokens, SystemPrompt: "be brief"}
	if _, err := a.EncodeRequest(req); err == nil {
		t.Fatal("count_tokens without messages should not be encoded")
	}
}

func TestEncodeRequest_CountTokensThinkingBudgetFloor(t *testing.T) {
	a := NewAdapter()
	encode := func(budget int) (map[string]any, *canonical.Request) {
		req := &canonical.Request{
			Model:     "claude-sonnet-4-5",
			Operation: canonical.OperationCountTokens,
			Messages: []canonical.Message{{
				Role:    canonical.RoleUser,
				Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "plan a shelf"}},
			}},
			Reasoning: &canonical.ReasoningConfig{BudgetTokens: &budget},
		}
		encoded, err := a.EncodeRequest(req)
		if err != nil {
			t.Fatalf("EncodeRequest: %v", err)
		}
		var body map[string]any
		if err := json.Unmarshal(encoded, &body); err != nil {
			t.Fatalf("unmarshal: %v body=%s", err, encoded)
		}
		return body, req
	}

	body, _ := encode(0)
	thinking, _ := body["thinking"].(map[string]any)
	if len(thinking) != 1 || thinking["type"] != "disabled" {
		t.Fatalf("thinking = %v, want {type: disabled}", body["thinking"])
	}

	body, req := encode(-1)
	if _, ok := body["thinking"]; ok {
		t.Fatalf("thinking = %v, want no thinking for a dynamic budget", body["thinking"])
	}
	lossy := 0
	for _, entry := range req.FieldAudit {
		if entry.Kind == canonical.FieldAuditKindLossy && entry.WirePath == "$.thinking" {
			lossy++
		}
	}
	if lossy != 1 {
		t.Fatalf("lossy $.thinking audits = %d, want 1", lossy)
	}

	body, _ = encode(512)
	thinking, _ = body["thinking"].(map[string]any)
	if thinking["type"] != "enabled" || thinking["budget_tokens"] != float64(1024) {
		t.Fatalf("thinking = %v, want enabled with budget_tokens 1024", body["thinking"])
	}
}

func TestEncodeResponse_CountTokensDropsUncarriedCounts(t *testing.T) {
	a := NewAdapter()
	resp := &canonical.Response{
		Resource: canonical.CanonicalResource{OperationID: operationTokenCountCreate},
		Usage:    canonical.Usage{InputTokens: 42, TotalTokens: 42, CachedInputTokens: 8},
		ProviderScopedFields: map[string]any{
			tokenCountTotalField:         int64(42),
			tokenCountCachedField:        int64(8),
			tokenCountPromptDetailsField: `[{"modality":"TEXT","tokenCount":42}]`,
		},
	}
	encoded, err := a.EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	if string(encoded) != `{"input_tokens":42}` {
		t.Fatalf("client body = %s, want {\"input_tokens\":42}", encoded)
	}
	if len(resp.FieldAudit) != 2 {
		t.Fatalf("field audits = %+v, want cached tokens and prompt details", resp.FieldAudit)
	}
	for i, name := range []string{tokenCountCachedField, tokenCountPromptDetailsField} {
		entry := resp.FieldAudit[i]
		if entry.Direction != "response" || entry.Kind != canonical.FieldAuditKindLossy || entry.MappingName != name {
			t.Fatalf("field audit %d = %+v, want lossy response audit for %s", i, entry, name)
		}
	}

	plain := &canonical.Response{
		Resource: canonical.CanonicalResource{OperationID: operationTokenCountCreate},
		Usage:    canonical.Usage{InputTokens: 5, TotalTokens: 5},
	}
	if _, err := a.EncodeResponse(plain); err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	if len(plain.FieldAudit) != 0 {
		t.Fatalf("field audits = %+v, want none", plain.FieldAudit)
	}
}
