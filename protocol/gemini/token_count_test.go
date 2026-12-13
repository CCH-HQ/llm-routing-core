package gemini

import (
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestEncodeRequest_TokenCountFromTexts(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model:     "gemini-2.0-flash",
		Operation: canonical.OperationCountTokens,
		TokenCount: &canonical.TokenCountRequest{
			Texts: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, Text: "be brief"},
				{Type: canonical.ContentTypeText, Text: "hello there"},
			},
			Model: "gemini-2.0-flash",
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
	for _, forbidden := range []string{"generationConfig", "tools", "systemInstruction", "model"} {
		if _, ok := obj[forbidden]; ok {
			t.Fatalf("countTokens body must not contain %q: %s", forbidden, encoded)
		}
	}

	var raw struct {
		Contents []geminiContent `json:"contents"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal contents: %v", err)
	}
	if len(raw.Contents) != 1 || raw.Contents[0].Role != "user" {
		t.Fatalf("contents = %+v, want single user content", raw.Contents)
	}
	parts := raw.Contents[0].Parts
	if len(parts) != 2 || parts[0].Text != "be brief" || parts[1].Text != "hello there" {
		t.Fatalf("parts = %+v, want two text parts", parts)
	}

	if got := a.OutboundPath(canonical.OperationCountTokens); got != "/v1beta/models" {
		t.Fatalf("OutboundPath(count_tokens) = %q, want /v1beta/models", got)
	}
}

func TestEncodeRequest_TokenCountOperationOnlyFallsBackToMessages(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model:        "gemini-2.0-flash",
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
	var body struct {
		Contents               json.RawMessage `json:"contents"`
		GenerateContentRequest *struct {
			Model             string             `json:"model"`
			SystemInstruction *geminiInstruction `json:"systemInstruction"`
			Contents          []geminiContent    `json:"contents"`
		} `json:"generateContentRequest"`
	}
	if err := json.Unmarshal(encoded, &body); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, encoded)
	}
	if body.GenerateContentRequest == nil || len(body.Contents) != 0 {
		t.Fatalf("body = %s, want generateContentRequest without top-level contents", encoded)
	}
	raw := body.GenerateContentRequest
	if raw.Model != "models/gemini-2.0-flash" {
		t.Fatalf("generateContentRequest.model = %q, want models/gemini-2.0-flash", raw.Model)
	}

	if raw.SystemInstruction == nil || len(raw.SystemInstruction.Parts) != 1 || raw.SystemInstruction.Parts[0].Text != "be brief" {
		t.Fatalf("systemInstruction = %+v, want separate 'be brief'", raw.SystemInstruction)
	}

	if len(raw.Contents) != 2 {
		t.Fatalf("contents = %+v, want 2 multi-turn contents", raw.Contents)
	}
	if raw.Contents[0].Role != "user" || raw.Contents[1].Role != "model" {
		t.Fatalf("roles = [%q,%q], want [user, model]", raw.Contents[0].Role, raw.Contents[1].Role)
	}
	if len(raw.Contents[0].Parts) != 1 || raw.Contents[0].Parts[0].Text != "hi there" {
		t.Fatalf("first content parts = %+v, want single 'hi there' (not merged with system/assistant)", raw.Contents[0].Parts)
	}
}

func TestEncodeRequest_TokenCountNoTextErrors(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model:      "gemini-2.0-flash",
		Operation:  canonical.OperationCountTokens,
		TokenCount: &canonical.TokenCountRequest{},
	}
	if _, err := a.EncodeRequest(req); err == nil {
		t.Fatal("EncodeRequest with empty TokenCount.Texts should error")
	}
}

func TestDecodeResponse_CountTokens(t *testing.T) {
	a := NewAdapter()

	t.Run("totalTokens only", func(t *testing.T) {
		resp, err := a.DecodeResponse([]byte(`{"totalTokens":31}`), nil)
		if err != nil {
			t.Fatalf("DecodeResponse: %v", err)
		}
		if resp.Usage.InputTokens != 31 || resp.Usage.TotalTokens != 31 {
			t.Fatalf("Usage = %+v, want InputTokens=TotalTokens=31", resp.Usage)
		}
		if resp.ID == "" {
			t.Fatal("count response should carry synthetic ID (gemini responses have no native id)")
		}
	})

	t.Run("with cachedContentTokenCount", func(t *testing.T) {
		resp, err := a.DecodeResponse([]byte(`{"totalTokens":31,"cachedContentTokenCount":7}`), nil)
		if err != nil {
			t.Fatalf("DecodeResponse: %v", err)
		}
		if resp.Usage.CacheReadTokens != 7 || resp.Usage.CachedInputTokens != 7 {
			t.Fatalf("Usage = %+v, want CacheReadTokens=CachedInputTokens=7", resp.Usage)
		}
	})

	t.Run("no candidates and no totalTokens still errors", func(t *testing.T) {
		if _, err := a.DecodeResponse([]byte(`{}`), nil); err == nil {
			t.Fatal("empty object should still error (no candidates, not a count response)")
		}
	})
}

func TestEncodeRequest_CountTokensGenerateContentRequestRequiredMembers(t *testing.T) {
	a := NewAdapter()
	message := canonical.Message{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "a teapot"}}}

	if _, err := a.EncodeRequest(&canonical.Request{Operation: canonical.OperationCountTokens, SystemPrompt: "be brief", Messages: []canonical.Message{message}}); err == nil {
		t.Fatal("generateContentRequest without a model should not be encoded")
	}
	if _, err := a.EncodeRequest(&canonical.Request{Model: "gemini-2.0-flash", Operation: canonical.OperationCountTokens, SystemPrompt: "be brief"}); err == nil {
		t.Fatal("generateContentRequest without contents should not be encoded")
	}

	encoded, err := a.EncodeRequest(&canonical.Request{Model: "models/gemini-2.0-flash", Operation: canonical.OperationCountTokens, SystemPrompt: "be brief", Messages: []canonical.Message{message}})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var body struct {
		GenerateContentRequest struct {
			Model string `json:"model"`
		} `json:"generateContentRequest"`
	}
	if err := json.Unmarshal(encoded, &body); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, encoded)
	}
	if body.GenerateContentRequest.Model != "models/gemini-2.0-flash" {
		t.Fatalf("generateContentRequest.model = %q, want models/gemini-2.0-flash", body.GenerateContentRequest.Model)
	}
}

func TestEncodeRequest_CountTokensToolsFollowOfficialSchema(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model:     "gemini-2.0-flash",
		Operation: canonical.OperationCountTokens,
		Messages: []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "find a lamp"}},
		}},
		Tools: []canonical.Tool{
			{Type: "web_search_20250305", Name: "web_search", Config: map[string]any{"blocked_domains": []string{"example.com"}}},
			{Type: "function", Name: "find_lamp", Parameters: map[string]any{"type": "object", "additionalProperties": false}},
			{Type: "function"},
			{Type: "function", Name: "find_book"},
		},
	}
	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	const want = `{"generateContentRequest":{"model":"models/gemini-2.0-flash","contents":[{"role":"user","parts":[{"text":"find a lamp"}]}],"tools":[{"googleSearch":{}},{"functionDeclarations":[{"name":"find_lamp","parametersJsonSchema":{"type":"object","additionalProperties":false}},{"name":"find_book"}]}]}}`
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
	var lossy []string
	for _, entry := range req.FieldAudit {
		if entry.Kind == canonical.FieldAuditKindLossy {
			lossy = append(lossy, entry.WirePath)
		}
	}
	if len(lossy) != 2 || lossy[0] != "$.tools[0]" || lossy[1] != "$.tools[2]" {
		t.Fatalf("lossy audits = %v, want [$.tools[0] $.tools[2]]", lossy)
	}
}

func TestCountTokensResponseDetails(t *testing.T) {
	a := NewAdapter()
	const upstream = `{"totalTokens":31,"cachedContentTokenCount":7,"promptTokensDetails":[{"modality":"TEXT","tokenCount":19},{"modality":"IMAGE","tokenCount":12}],"cacheTokensDetails":[{"modality":"TEXT","tokenCount":7}]}`
	resp, err := a.DecodeResponse([]byte(upstream), nil)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if resp.Usage.InputTokens != 31 || resp.Usage.CachedInputTokens != 7 {
		t.Fatalf("Usage = %+v, want InputTokens=31 CachedInputTokens=7", resp.Usage)
	}
	if got, _ := resp.ProviderScopedFields[tokenCountPromptDetailsField].(string); got != `[{"modality":"TEXT","tokenCount":19},{"modality":"IMAGE","tokenCount":12}]` {
		t.Fatalf("prompt details = %q", got)
	}
	if got, _ := resp.ProviderScopedFields[tokenCountCacheDetailsField].(string); got != `[{"modality":"TEXT","tokenCount":7}]` {
		t.Fatalf("cache details = %q", got)
	}
	encoded, err := a.EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	if string(encoded) != upstream {
		t.Fatalf("client body = %s\nwant          %s", encoded, upstream)
	}

	plain, err := a.DecodeResponse([]byte(`{"totalTokens":0}`), nil)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	encoded, err = a.EncodeResponse(plain)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	if string(encoded) != `{"totalTokens":0}` {
		t.Fatalf("client body = %s, want {\"totalTokens\":0}", encoded)
	}
}
