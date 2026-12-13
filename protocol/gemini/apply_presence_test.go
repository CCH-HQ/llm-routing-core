package gemini

import (
	"net/http"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestEncodeRequestPresenceInjection(t *testing.T) {
	t.Parallel()
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/gemini-2.0-flash:generateContent")

	cases := []struct {
		name      string
		mapping   string
		kind      canonical.PresenceKind
		wirePath  string
		wantValue string
	}{
		{
			name:      "empty_contents",
			mapping:   "conversation.messages",
			kind:      canonical.PresenceKindEmptyArray,
			wirePath:  "contents",
			wantValue: "[]",
		},
		{
			name:      "empty_tools",
			mapping:   "tool.definitions",
			kind:      canonical.PresenceKindEmptyArray,
			wirePath:  "tools",
			wantValue: "[]",
		},
		{
			name:      "empty_cached_content",
			mapping:   "cache.resource_id",
			kind:      canonical.PresenceKindEmptyString,
			wirePath:  "cachedContent",
			wantValue: `""`,
		},
		{
			name:      "empty_system_instruction",
			mapping:   "conversation.system_instruction",
			kind:      canonical.PresenceKindEmptyString,
			wirePath:  "systemInstruction",
			wantValue: `{"parts":[{"text":""}]}`,
		},
		{
			name:      "empty_service_tier",
			mapping:   "request.service_tier",
			kind:      canonical.PresenceKindEmptyString,
			wirePath:  "serviceTier",
			wantValue: `""`,
		},
		{
			name:      "zero_max_output_tokens",
			mapping:   "generation.max_output_tokens",
			kind:      canonical.PresenceKindZero,
			wirePath:  "generationConfig.maxOutputTokens",
			wantValue: "0",
		},
		{
			name:      "empty_stop_sequences",
			mapping:   "generation.stop_sequences",
			kind:      canonical.PresenceKindEmptyArray,
			wirePath:  "generationConfig.stopSequences",
			wantValue: "[]",
		},
		{
			name:      "empty_response_mime_type",
			mapping:   "response.mime_type",
			kind:      canonical.PresenceKindEmptyString,
			wirePath:  "generationConfig.responseMimeType",
			wantValue: `""`,
		},
		{
			name:      "empty_response_schema",
			mapping:   "response.schema",
			kind:      canonical.PresenceKindEmptyObject,
			wirePath:  "generationConfig.responseSchema",
			wantValue: "{}",
		},
		{
			name:      "zero_thinking_budget",
			mapping:   "reasoning.budget_tokens",
			kind:      canonical.PresenceKindZero,
			wirePath:  "generationConfig.thinkingConfig.thinkingBudget",
			wantValue: "0",
		},
		{
			name:      "empty_thinking_level",
			mapping:   "reasoning.thinking_level",
			kind:      canonical.PresenceKindEmptyString,
			wirePath:  "generationConfig.thinkingConfig.thinkingLevel",
			wantValue: `""`,
		},
		{
			name:      "false_include_thoughts",
			mapping:   "reasoning.include_thoughts",
			kind:      canonical.PresenceKindFalse,
			wirePath:  "generationConfig.thinkingConfig.includeThoughts",
			wantValue: "false",
		},
	}

	adapter := NewAdapter()
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := &canonical.Request{
				Model: "gemini-2.0-flash",
				Messages: []canonical.Message{{
					Role:    canonical.RoleUser,
					Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}},
				}},
			}
			req.MarkPresent(tc.mapping, "$."+tc.wirePath, tc.kind)

			encoded, err := adapter.EncodeRequest(req)
			if err != nil {
				t.Fatalf("EncodeRequest: %v", err)
			}
			got := gjson.GetBytes(encoded, tc.wirePath)
			if !got.Exists() {
				t.Fatalf("wire path %q missing in encoded body:\n%s", tc.wirePath, encoded)
			}
			if got.Raw != tc.wantValue {
				t.Fatalf("wire path %q = %s, want %s\nfull body:\n%s",
					tc.wirePath, got.Raw, tc.wantValue, encoded)
			}
		})
	}
}

func TestEncodeRequestNoPresenceIsStable(t *testing.T) {
	t.Parallel()
	adapter := NewAdapter()
	req := &canonical.Request{
		Model: "gemini-2.0-flash",
		Messages: []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}},
		}},
	}
	encoded, err := adapter.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	for _, path := range []string{
		"cachedContent",
		"serviceTier",
		"tools",
		"systemInstruction",
		"generationConfig.maxOutputTokens",
		"generationConfig.stopSequences",
		"generationConfig.responseMimeType",
		"generationConfig.responseSchema",
		"generationConfig.thinkingConfig",
	} {
		if got := gjson.GetBytes(encoded, path); got.Exists() {
			t.Errorf("wire path %q unexpectedly present (= %s) in stable encoding:\n%s",
				path, got.Raw, encoded)
		}
	}
}
