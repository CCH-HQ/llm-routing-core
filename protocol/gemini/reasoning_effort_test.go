package gemini

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestEncodeRequest_ThinkingLevel_EffortMappedToScreamingSnakeCase(t *testing.T) {
	cases := []struct {
		name        string
		effort      string
		wantLevel   string
		wantPresent bool
	}{
		{"minimal", canonical.EffortMinimal, "MINIMAL", true},
		{"low", canonical.EffortLow, "LOW", true},
		{"medium", canonical.EffortMedium, "MEDIUM", true},
		{"high", canonical.EffortHigh, "HIGH", true},
		{"xhigh_downgraded", canonical.EffortXHigh, "HIGH", true},
		{"max_downgraded", canonical.EffortMax, "HIGH", true},
	}
	a := NewAdapter()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := a.EncodeRequest(&canonical.Request{
				Model:     "gemini-2.5-pro",
				Reasoning: &canonical.ReasoningConfig{Effort: tc.effort},
				Messages: []canonical.Message{{
					Role:    canonical.RoleUser,
					Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}},
				}},
			})
			if err != nil {
				t.Fatalf("EncodeRequest: %v", err)
			}
			var raw struct {
				GenerationConfig struct {
					ThinkingConfig *struct {
						ThinkingLevel string `json:"thinkingLevel"`
					} `json:"thinkingConfig"`
				} `json:"generationConfig"`
			}
			if err := json.Unmarshal(encoded, &raw); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if !tc.wantPresent {
				if raw.GenerationConfig.ThinkingConfig != nil {
					t.Fatalf("thinkingConfig = %+v, want nil", raw.GenerationConfig.ThinkingConfig)
				}
				return
			}
			if raw.GenerationConfig.ThinkingConfig == nil {
				t.Fatalf("thinkingConfig is nil, want present with thinkingLevel=%q", tc.wantLevel)
			}
			if raw.GenerationConfig.ThinkingConfig.ThinkingLevel != tc.wantLevel {
				t.Fatalf("thinkingLevel = %q, want %q (SCREAMING_SNAKE_CASE)", raw.GenerationConfig.ThinkingConfig.ThinkingLevel, tc.wantLevel)
			}
		})
	}
}

func TestEncodeRequest_ThinkingLevel_EffortNoneDisables(t *testing.T) {
	a := NewAdapter()
	encoded, err := a.EncodeRequest(&canonical.Request{
		Model:     "gemini-2.5-pro",
		Reasoning: &canonical.ReasoningConfig{Effort: canonical.EffortNone},
		Messages: []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}},
		}},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		GenerationConfig struct {
			ThinkingConfig *struct {
				ThinkingBudget *int   `json:"thinkingBudget"`
				ThinkingLevel  string `json:"thinkingLevel"`
			} `json:"thinkingConfig"`
		} `json:"generationConfig"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	cfg := raw.GenerationConfig.ThinkingConfig
	if cfg == nil {
		t.Fatalf("thinkingConfig is nil, want thinkingBudget=0 for explicit disable")
	}
	if cfg.ThinkingBudget == nil || *cfg.ThinkingBudget != 0 {
		t.Fatalf("thinkingBudget = %+v, want 0 for effort=none", cfg.ThinkingBudget)
	}
	if cfg.ThinkingLevel != "" {
		t.Fatalf("thinkingLevel = %q, want empty for effort=none", cfg.ThinkingLevel)
	}
}

func TestEncodeRequest_ThinkingLevel_LowerCaseInputUpperCased(t *testing.T) {
	a := NewAdapter()
	encoded, err := a.EncodeRequest(&canonical.Request{
		Model:     "gemini-2.5-pro",
		Reasoning: &canonical.ReasoningConfig{ThinkingLevel: "high"},
		Messages: []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}},
		}},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		GenerationConfig struct {
			ThinkingConfig *struct {
				ThinkingLevel string `json:"thinkingLevel"`
			} `json:"thinkingConfig"`
		} `json:"generationConfig"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if raw.GenerationConfig.ThinkingConfig == nil || raw.GenerationConfig.ThinkingConfig.ThinkingLevel != "HIGH" {
		t.Fatalf("thinkingLevel = %+v, want HIGH", raw.GenerationConfig.ThinkingConfig)
	}
}

func TestDecodeRequest_ThinkingLevel_NormalizesToCanonicalEffort(t *testing.T) {
	cases := []struct {
		name            string
		thinkingLevel   string
		wantThinkLevel  string
		wantCanonEffort string
	}{
		{"MINIMAL", "MINIMAL", "MINIMAL", canonical.EffortMinimal},
		{"LOW", "LOW", "LOW", canonical.EffortLow},
		{"MEDIUM", "MEDIUM", "MEDIUM", canonical.EffortMedium},
		{"HIGH", "HIGH", "HIGH", canonical.EffortHigh},
	}
	a := NewAdapter()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"thinkingConfig":{"thinkingLevel":"` + tc.thinkingLevel + `"}}}`)
			req, err := a.DecodeRequest(body, http.Header{})
			if err != nil {
				t.Fatalf("DecodeRequest: %v", err)
			}
			if req.Reasoning == nil {
				t.Fatal("Reasoning is nil")
			}
			if req.Reasoning.ThinkingLevel != tc.wantThinkLevel {
				t.Fatalf("Reasoning.ThinkingLevel = %q, want %q (preserve wire form)", req.Reasoning.ThinkingLevel, tc.wantThinkLevel)
			}
			if req.Reasoning.Effort != tc.wantCanonEffort {
				t.Fatalf("Reasoning.Effort = %q, want %q (canonical lower-case)", req.Reasoning.Effort, tc.wantCanonEffort)
			}
		})
	}
}

func TestEncodeRequest_ThinkingLevel_NoReasoningEmitsNothing(t *testing.T) {
	a := NewAdapter()
	encoded, err := a.EncodeRequest(&canonical.Request{
		Model: "gemini-2.5-pro",
		Messages: []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}},
		}},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	if strings.Contains(string(encoded), "thinkingConfig") {
		t.Fatalf("encoded = %s, want no thinkingConfig", encoded)
	}
}
