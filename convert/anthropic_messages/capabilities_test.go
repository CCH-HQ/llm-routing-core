// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages

import "testing"

func TestRejectsSamplingParameters(t *testing.T) {
	for model, want := range map[string]bool{
		"claude-opus-5-6":            true,
		"claude-sonnet-5-6":          true,
		"claude-sonnet-5-5":          true,
		"claude-sonnet-5-5-20261001": true,
		"anthropic/claude-opus-5-5":  true,
		"claude-opus-4-7":            true,
		"claude-fable-5-1":           true,
		"claude-sonnet-4-6":          false,
		"claude-sonnet-4-5":          false,
		"claude-3-haiku-20240307":    false,
		"claude-x":                   false,
		"glm-5":                      false,
	} {
		if got := RejectsSamplingParameters(model); got != want {
			t.Errorf("RejectsSamplingParameters(%q) = %v, want %v", model, got, want)
		}
	}
}

func TestModelMaxOutputTokens(t *testing.T) {
	cases := []struct {
		model  string
		want   int64
		wantOK bool
	}{
		{"claude-opus-5-6", 128000, true},
		{"claude-sonnet-5-6", 128000, true},
		{"claude-sonnet-5-5", 128000, true},
		{"claude-sonnet-4-5", 64000, true},
		{"claude-opus-4-1", 32000, true},
		{"claude-3-haiku-20240307", 4096, true},
		{"deepseek-reasoner", 0, false},
		{"glm-4.7", 0, false},
		{"claude-unknown-future", 0, false},
		{"claude-opus-6-0", 0, false},
	}
	for _, tc := range cases {
		got, ok := ModelMaxOutputTokens(tc.model)
		if got != tc.want || ok != tc.wantOK {
			t.Errorf("ModelMaxOutputTokens(%q) = (%d, %v), want (%d, %v)", tc.model, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestFutureVersionedClaudeModelsCapabilities(t *testing.T) {
	for _, model := range []string{"claude-opus-5-6", "claude-sonnet-5-6"} {
		caps := modelCapabilities(model)
		if !caps.isKnownModel || !caps.supportsAdaptiveThinking || !caps.rejectsThinkingDisabled || !caps.rejectsBudgetThinking || !caps.rejectsForcedToolUse || !caps.rejectsSamplingParameters || caps.supportsBetweenToolsThinking || caps.maxOutputTokens != 128000 {
			t.Fatalf("%s capabilities mismatch: %+v", model, caps)
		}
	}
	for _, model := range []string{"claude-opus-6-0", "claude-sonnet-7-0", "claude-haiku-5-6", "claude-fable-6-0"} {
		caps := modelCapabilities(model)
		if caps.isKnownModel {
			t.Fatalf("%s must have isKnownModel=false so max_tokens is not clamped", model)
		}
		if !caps.versionedModern || !caps.supportsAdaptiveThinking || !caps.supportsXhighEffort || !caps.supportsStructuredOutput || !caps.rejectsSamplingParameters {
			t.Fatalf("%s future versioned Claude capabilities mismatch: %+v", model, caps)
		}
		if !RejectsSamplingParameters(model) {
			t.Fatalf("RejectsSamplingParameters(%s) = false, want true", model)
		}
	}
	for _, model := range []string{"claude-mock-1", "claude-proxy-5", "claude-custom-6"} {
		if RejectsSamplingParameters(model) {
			t.Fatalf("unrecognized/custom model %s must not be treated as sampling-locked", model)
		}
	}
}
