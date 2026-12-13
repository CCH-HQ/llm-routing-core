package canonical

import (
	"testing"

	"github.com/tidwall/gjson"
)

func TestEffortConstantsAreCanonicalLowerCase(t *testing.T) {
	cases := []struct {
		name string
		got  string
	}{
		{"none", EffortNone},
		{"minimal", EffortMinimal},
		{"low", EffortLow},
		{"medium", EffortMedium},
		{"high", EffortHigh},
		{"xhigh", EffortXHigh},
		{"max", EffortMax},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.name {
				t.Fatalf("constant = %q, want %q", tc.got, tc.name)
			}
		})
	}
}

func TestNormalizeEffort(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"empty", "", ""},
		{"unknown", "ultra", ""},
		{"unknown_garbage", "xx", ""},
		{"lowercase_none", "none", EffortNone},
		{"lowercase_minimal", "minimal", EffortMinimal},
		{"lowercase_low", "low", EffortLow},
		{"lowercase_medium", "medium", EffortMedium},
		{"lowercase_high", "high", EffortHigh},
		{"lowercase_xhigh", "xhigh", EffortXHigh},
		{"lowercase_max", "max", EffortMax},
		{"uppercase_low", "LOW", EffortLow},
		{"uppercase_medium", "MEDIUM", EffortMedium},
		{"uppercase_high", "HIGH", EffortHigh},
		{"uppercase_minimal", "MINIMAL", EffortMinimal},
		{"screaming_unspecified_returns_empty", "THINKING_LEVEL_UNSPECIFIED", ""},
		{"whitespace_padded", "  high  ", EffortHigh},
		{"mixed_case", "MeDiUm", EffortMedium},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := NormalizeEffort(tc.input)
			if got != tc.want {
				t.Fatalf("NormalizeEffort(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestIsKnownEffort(t *testing.T) {
	known := []string{EffortNone, EffortMinimal, EffortLow, EffortMedium, EffortHigh, EffortXHigh, EffortMax}
	for _, value := range known {
		if !IsKnownEffort(value) {
			t.Fatalf("IsKnownEffort(%q) = false, want true", value)
		}
	}
	unknown := []string{"", "unknown", "HIGH", " low ", "ULTRA"}
	for _, value := range unknown {
		if IsKnownEffort(value) {
			t.Fatalf("IsKnownEffort(%q) = true, want false (only accept canonical lowercase)", value)
		}
	}
}

func TestReasoningContentVisibleText(t *testing.T) {
	cases := []struct {
		name string
		r    *ReasoningContent
		want string
	}{
		{"nil", nil, ""},
		{"empty", &ReasoningContent{}, ""},
		{"text_wins", &ReasoningContent{Text: "raw", Summary: []string{"s1"}}, "raw"},
		{"summary_joined", &ReasoningContent{Summary: []string{"s1", "s2"}}, "s1\ns2"},
		{"summary_skips_blank_parts", &ReasoningContent{Summary: []string{"s1", "", "  ", "s2"}}, "s1\ns2"},
		{"encrypted_only_invisible", &ReasoningContent{EncryptedContent: "BLOB"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.r.VisibleText(); got != tc.want {
				t.Fatalf("VisibleText() = %q, want %q", got, tc.want)
			}
		})
	}
}

// Persistent reasoning is the official reasoning.experimental.persistent object or an effort a client sends for it; an
// experimental object without persistent is not.
func TestIsPersistentReasoning(t *testing.T) {
	cases := []struct {
		effort, experimental string
		want                 bool
	}{
		{"", `{"persistent":{"deadline":"24h"}}`, true},
		{"", `{"persistent":{}}`, true},
		{"disabled", ``, true},
		{" Persistent ", ``, true},
		{"high", `{}`, false},
		{"", `{"other":true}`, false},
		{"", `{"persistent":"24h"}`, false},
		{"", ``, false},
	}
	for _, tc := range cases {
		if got := IsPersistentReasoning(tc.effort, gjson.Parse(tc.experimental)); got != tc.want {
			t.Errorf("IsPersistentReasoning(%q, %s) = %v", tc.effort, tc.experimental, got)
		}
	}
	for _, tc := range []struct {
		codec, namespace string
		want             bool
	}{
		{"openai_responses", "openai", true},
		{"openai_responses", "", true},
		{"openai_responses", "alibaba", false},
		{"xai_responses", "xai", false},
		{"openai_chat", "openai", false},
	} {
		if got := OpenAIResponsesEndpoint(tc.codec, tc.namespace); got != tc.want {
			t.Errorf("OpenAIResponsesEndpoint(%s, %s) = %v", tc.codec, tc.namespace, got)
		}
	}
}
