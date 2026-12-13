package openairesponses

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestEncodeResponseUsageDetailsAlwaysPresent(t *testing.T) {
	a := NewAdapter()
	encoded, err := a.EncodeResponse(&canonical.Response{
		Model:      "gpt-mock-1",
		StopReason: canonical.StopReasonStop,
		Choices: []canonical.Choice{{Message: canonical.Message{
			Role:    canonical.RoleAssistant,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "ok"}},
		}}},
		Usage: canonical.Usage{InputTokens: 11, OutputTokens: 8, TotalTokens: 19},
	})
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	body := string(encoded)
	for _, path := range []string{
		"usage.input_tokens_details.cached_tokens",
		"usage.output_tokens_details.reasoning_tokens",
	} {
		v := gjson.Get(body, path)
		if !v.Exists() {
			t.Errorf("usage 缺 %s(零值也必须显式输出): %s", path, gjson.Get(body, "usage").Raw)
		} else if v.Int() != 0 {
			t.Errorf("%s = %d, want 0", path, v.Int())
		}
	}
}

func TestEncodeResponseUsageDetailsNonZeroRoundtrip(t *testing.T) {
	a := NewAdapter()
	encoded, err := a.EncodeResponse(&canonical.Response{
		Model:      "gpt-mock-1",
		StopReason: canonical.StopReasonStop,
		Choices: []canonical.Choice{{Message: canonical.Message{
			Role:    canonical.RoleAssistant,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "ok"}},
		}}},
		Usage: canonical.Usage{
			InputTokens: 100, OutputTokens: 20, TotalTokens: 120,
			CacheReadTokens: 64, ReasoningTokens: 7,
		},
	})
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	body := string(encoded)
	if got := gjson.Get(body, "usage.input_tokens_details.cached_tokens").Int(); got != 64 {
		t.Errorf("cached_tokens = %d, want 64", got)
	}
	if got := gjson.Get(body, "usage.output_tokens_details.reasoning_tokens").Int(); got != 7 {
		t.Errorf("reasoning_tokens = %d, want 7", got)
	}
}
