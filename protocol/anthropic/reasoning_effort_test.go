package anthropic

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestIsAnthropicAdaptiveModel(t *testing.T) {
	cases := []struct {
		name  string
		model string
		want  bool
	}{
		{"empty_legacy", "", false},
		{"claude_2", "claude-2.1", false},
		{"claude_3_haiku", "claude-3-haiku-20240307", false},
		{"claude_3_5_sonnet", "claude-3-5-sonnet-20240620", false},
		{"claude_3_7_sonnet", "claude-3-7-sonnet-20250219", false},
		{"claude_3_7_with_suffix", "claude-3-7-sonnet-latest", false},

		{"claude_sonnet_4_dot_zero_dated", "claude-sonnet-4-20250514", false},
		{"claude_opus_4_dot_zero_dated", "claude-opus-4-20250115", false},
		{"claude_haiku_4_dot_zero_dated", "claude-haiku-4-20250308", false},

		{"claude_opus_4_5_legacy", "claude-opus-4-5", false},
		{"claude_opus_4_6_adaptive", "claude-opus-4-6", true},
		{"claude_opus_4_6_dated", "claude-opus-4-6-20251015", true},
		{"claude_opus_4_7_adaptive", "claude-opus-4-7", true},
		{"claude_opus_4_8_future", "claude-opus-4-8", true},
		{"claude_opus_5_future", "claude-opus-5-0", true},

		{"claude_sonnet_4_5_legacy", "claude-sonnet-4-5", false},
		{"claude_sonnet_4_6_adaptive", "claude-sonnet-4-6", true},
		{"claude_sonnet_4_7_adaptive", "claude-sonnet-4-7", true},
		{"claude_sonnet_5_future", "claude-sonnet-5-0", true},

		{"claude_haiku_4_4_legacy", "claude-haiku-4-4", false},
		{"claude_haiku_4_5_legacy", "claude-haiku-4-5", false},
		{"claude_haiku_4_5_dated_legacy", "claude-haiku-4-5-20251001", false},
		{"claude_haiku_4_6_adaptive", "claude-haiku-4-6", true},
		{"claude_haiku_4_7_adaptive", "claude-haiku-4-7", true},
		{"claude_haiku_5_future", "claude-haiku-5-0", true},

		{"claude_sonnet_5_major_only", "claude-sonnet-5", true},
		{"claude_opus_5_major_only", "claude-opus-5", true},
		{"claude_opus_5_5", "claude-opus-5-5", true},
		{"claude_fable_5_1", "claude-fable-5-1", true},
		{"claude_mythos_5", "claude-mythos-5", true},
		{"claude_mythos_preview", "claude-mythos-preview", true},

		{"unknown_family_falls_legacy", "deepseek-v4", false},
		{"sonnet_4_6_with_bedrock_prefix", "anthropic.claude-sonnet-4-6", true},
		{"sonnet_4_6_with_aws_prefix", "us.anthropic.claude-sonnet-4-6", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := isAnthropicAdaptiveModel(tc.model)
			if got != tc.want {
				t.Fatalf("isAnthropicAdaptiveModel(%q) = %v, want %v", tc.model, got, tc.want)
			}
		})
	}
}

func TestEncodeRequest_AdaptiveModelEffortHigh(t *testing.T) {
	a := NewAdapter()
	encoded, err := a.EncodeRequest(&canonical.Request{
		Model:     "claude-opus-4-7",
		MaxTokens: 1024,
		Reasoning: &canonical.ReasoningConfig{
			Effort: canonical.EffortHigh,
		},
		Messages: []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}},
		}},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Thinking *struct {
			Type         string `json:"type"`
			BudgetTokens int    `json:"budget_tokens"`
		} `json:"thinking"`
		OutputConfig *struct {
			Effort string `json:"effort"`
		} `json:"output_config"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if raw.Thinking == nil || raw.Thinking.Type != "adaptive" {
		t.Fatalf("thinking = %+v, want type=adaptive for adaptive-family model", raw.Thinking)
	}
	if raw.Thinking.BudgetTokens != 0 {
		t.Fatalf("thinking.budget_tokens = %d, want 0 omitted (adaptive must not carry budget)", raw.Thinking.BudgetTokens)
	}
	if raw.OutputConfig == nil || raw.OutputConfig.Effort != "high" {
		t.Fatalf("output_config = %+v, want effort=high", raw.OutputConfig)
	}
}

func TestEncodeRequest_AdaptiveModelEffortMaxKept(t *testing.T) {
	a := NewAdapter()
	encoded, err := a.EncodeRequest(&canonical.Request{
		Model:     "claude-sonnet-4-7",
		MaxTokens: 1024,
		Reasoning: &canonical.ReasoningConfig{Effort: canonical.EffortMax},
		Messages: []canonical.Message{{Role: canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "x"}}}},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Thinking *struct {
			Type string `json:"type"`
		} `json:"thinking"`
		OutputConfig *struct {
			Effort string `json:"effort"`
		} `json:"output_config"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if raw.Thinking == nil || raw.Thinking.Type != "adaptive" {
		t.Fatalf("thinking = %+v, want adaptive", raw.Thinking)
	}
	if raw.OutputConfig == nil || raw.OutputConfig.Effort != "max" {
		t.Fatalf("output_config = %+v, want effort=max (Anthropic adaptive supports max natively)", raw.OutputConfig)
	}
}

func TestEncodeRequest_AdaptiveModelEffortMinimalDowngradedToLow(t *testing.T) {
	a := NewAdapter()
	encoded, err := a.EncodeRequest(&canonical.Request{
		Model:     "claude-opus-4-7",
		MaxTokens: 1024,
		Reasoning: &canonical.ReasoningConfig{Effort: canonical.EffortMinimal},
		Messages: []canonical.Message{{Role: canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "x"}}}},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		OutputConfig *struct {
			Effort string `json:"effort"`
		} `json:"output_config"`
	}
	_ = json.Unmarshal(encoded, &raw)
	if raw.OutputConfig == nil || raw.OutputConfig.Effort != "low" {
		t.Fatalf("output_config.effort = %+v, want low (minimal downgraded for adaptive model)", raw.OutputConfig)
	}
}

func TestEncodeRequest_AdaptiveModelEffortNoneDisablesThinking(t *testing.T) {
	a := NewAdapter()
	encoded, err := a.EncodeRequest(&canonical.Request{
		Model:     "claude-opus-4-7",
		MaxTokens: 1024,
		Reasoning: &canonical.ReasoningConfig{Effort: canonical.EffortNone},
		Messages: []canonical.Message{{Role: canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "x"}}}},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Thinking *struct {
			Type string `json:"type"`
		} `json:"thinking"`
		OutputConfig *struct {
			Effort string `json:"effort"`
		} `json:"output_config"`
	}
	_ = json.Unmarshal(encoded, &raw)
	if raw.Thinking == nil || raw.Thinking.Type != "disabled" {
		t.Fatalf("thinking = %+v, want type=disabled for effort=none", raw.Thinking)
	}
	if raw.OutputConfig != nil && raw.OutputConfig.Effort != "" {
		t.Fatalf("output_config.effort = %+v, want empty when thinking disabled", raw.OutputConfig)
	}
}

func TestEncodeRequest_AdaptiveModelExplicitDisabledEnabledFalse(t *testing.T) {
	a := NewAdapter()
	enabled := false
	encoded, err := a.EncodeRequest(&canonical.Request{
		Model:     "claude-opus-4-7",
		MaxTokens: 1024,
		Reasoning: &canonical.ReasoningConfig{
			Effort:  canonical.EffortHigh,
			Enabled: &enabled,
		},
		Messages: []canonical.Message{{Role: canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "x"}}}},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Thinking *struct {
			Type string `json:"type"`
		} `json:"thinking"`
	}
	_ = json.Unmarshal(encoded, &raw)
	if raw.Thinking == nil || raw.Thinking.Type != "disabled" {
		t.Fatalf("thinking = %+v, want disabled when enabled=false", raw.Thinking)
	}
}

func TestEncodeRequest_LegacyModelEffortConvertsToBudgetTokens(t *testing.T) {
	a := NewAdapter()
	encoded, err := a.EncodeRequest(&canonical.Request{
		Model:     "claude-3-7-sonnet-20250219",
		MaxTokens: 32768,
		Reasoning: &canonical.ReasoningConfig{Effort: canonical.EffortHigh},
		Messages: []canonical.Message{{Role: canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "x"}}}},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Thinking *struct {
			Type         string `json:"type"`
			BudgetTokens int    `json:"budget_tokens"`
		} `json:"thinking"`
		OutputConfig *struct {
			Effort string `json:"effort"`
		} `json:"output_config"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if raw.Thinking == nil || raw.Thinking.Type != "enabled" {
		t.Fatalf("thinking = %+v, want type=enabled for legacy model", raw.Thinking)
	}
	if raw.Thinking.BudgetTokens < 1024 {
		t.Fatalf("thinking.budget_tokens = %d, want >=1024 for legacy effort=high", raw.Thinking.BudgetTokens)
	}
	if raw.OutputConfig != nil && raw.OutputConfig.Effort != "" {
		t.Fatalf("output_config.effort = %+v, want empty for legacy model (effort goes to budget_tokens)", raw.OutputConfig)
	}
}

func TestEncodeRequest_LegacyModelBudgetTokensClampedToMin(t *testing.T) {
	a := NewAdapter()
	encoded, err := a.EncodeRequest(&canonical.Request{
		Model:     "claude-3-7-sonnet-20250219",
		MaxTokens: 4096,
		Reasoning: &canonical.ReasoningConfig{BudgetTokens: intPtr(512)},
		Messages: []canonical.Message{{Role: canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "x"}}}},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Thinking *struct {
			Type         string `json:"type"`
			BudgetTokens int    `json:"budget_tokens"`
		} `json:"thinking"`
	}
	_ = json.Unmarshal(encoded, &raw)
	if raw.Thinking == nil || raw.Thinking.Type != "enabled" || raw.Thinking.BudgetTokens != 1024 {
		t.Fatalf("thinking = %+v, want type=enabled and clamped budget_tokens=1024", raw.Thinking)
	}
}

func TestEncodeRequest_LegacyModelBudgetTokensExplicitKept(t *testing.T) {
	a := NewAdapter()
	encoded, err := a.EncodeRequest(&canonical.Request{
		Model:     "claude-3-7-sonnet-20250219",
		MaxTokens: 32768,
		Reasoning: &canonical.ReasoningConfig{BudgetTokens: intPtr(10000)},
		Messages: []canonical.Message{{Role: canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "x"}}}},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Thinking *struct {
			Type         string `json:"type"`
			BudgetTokens int    `json:"budget_tokens"`
		} `json:"thinking"`
	}
	_ = json.Unmarshal(encoded, &raw)
	if raw.Thinking == nil || raw.Thinking.Type != "enabled" || raw.Thinking.BudgetTokens != 10000 {
		t.Fatalf("thinking = %+v, want enabled budget=10000", raw.Thinking)
	}
}

func TestEncodeRequest_LegacyModelEffortNoneDisablesThinking(t *testing.T) {
	a := NewAdapter()
	encoded, err := a.EncodeRequest(&canonical.Request{
		Model:     "claude-3-7-sonnet-20250219",
		MaxTokens: 4096,
		Reasoning: &canonical.ReasoningConfig{Effort: canonical.EffortNone},
		Messages: []canonical.Message{{Role: canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "x"}}}},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Thinking *struct {
			Type         string `json:"type"`
			BudgetTokens int    `json:"budget_tokens"`
		} `json:"thinking"`
	}
	_ = json.Unmarshal(encoded, &raw)
	if raw.Thinking == nil || raw.Thinking.Type != "disabled" {
		t.Fatalf("thinking = %+v, want disabled for legacy effort=none", raw.Thinking)
	}
	if raw.Thinking.BudgetTokens != 0 {
		t.Fatalf("budget_tokens = %d, want 0 for disabled", raw.Thinking.BudgetTokens)
	}
}

func TestDecodeRequest_ThinkingAdaptiveRoundtrip(t *testing.T) {
	body := `{
		"model": "claude-opus-4-7",
		"max_tokens": 1024,
		"thinking": {"type": "adaptive", "display": "summarized"},
		"output_config": {"effort": "high"},
		"messages": [{"role": "user", "content": "hi"}]
	}`
	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(body), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Reasoning == nil {
		t.Fatal("Reasoning is nil")
	}
	if req.Reasoning.Mode != "adaptive" {
		t.Fatalf("Reasoning.Mode = %q, want adaptive", req.Reasoning.Mode)
	}
	if req.Reasoning.Enabled != nil {
		t.Fatalf("Reasoning.Enabled = %#v, want nil for adaptive", req.Reasoning.Enabled)
	}
	if req.Reasoning.Display != "summarized" {
		t.Fatalf("Reasoning.Display = %q, want summarized", req.Reasoning.Display)
	}
	if req.Reasoning.Effort != "high" {
		t.Fatalf("Reasoning.Effort = %q, want high (decoded from output_config.effort)", req.Reasoning.Effort)
	}
}

func TestEncodeRequest_NoReasoningEmitsNothing(t *testing.T) {
	a := NewAdapter()
	encoded, err := a.EncodeRequest(&canonical.Request{
		Model:     "claude-opus-4-7",
		MaxTokens: 1024,
		Messages: []canonical.Message{{Role: canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "x"}}}},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	if strings.Contains(string(encoded), "thinking") {
		t.Fatalf("encoded = %s, want no thinking field", encoded)
	}
	if strings.Contains(string(encoded), "output_config") {
		t.Fatalf("encoded = %s, want no output_config field", encoded)
	}
}

func TestEncodeRequest_BetweenToolsRoundTrip(t *testing.T) {
	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(`{"model":"claude-sonnet-5-5","max_tokens":1024,"thinking":{"type":"between_tools"},"output_config":{"effort":"medium"},"messages":[{"role":"user","content":"hi"}]}`), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var out struct {
		Thinking     map[string]any `json:"thinking"`
		OutputConfig map[string]any `json:"output_config"`
	}
	if err := json.Unmarshal(encoded, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out.Thinking["type"] != "between_tools" || len(out.Thinking) != 1 {
		t.Fatalf("thinking = %v, want {type: between_tools}", out.Thinking)
	}
	if out.OutputConfig["effort"] != "medium" {
		t.Fatalf("output_config = %v, want effort medium", out.OutputConfig)
	}
}
