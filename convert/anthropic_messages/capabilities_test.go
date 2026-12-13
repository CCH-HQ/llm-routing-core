// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages

import "testing"

func TestRejectsSamplingParameters(t *testing.T) {
	for model, want := range map[string]bool{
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
		{"claude-sonnet-5-5", 128000, true},
		{"claude-sonnet-4-5", 64000, true},
		{"claude-opus-4-1", 32000, true},
		{"claude-3-haiku-20240307", 4096, true},
		{"deepseek-reasoner", 0, false},
		{"glm-4.7", 0, false},
		{"claude-unknown-future", 0, false},
	}
	for _, tc := range cases {
		got, ok := ModelMaxOutputTokens(tc.model)
		if got != tc.want || ok != tc.wantOK {
			t.Errorf("ModelMaxOutputTokens(%q) = (%d, %v), want (%d, %v)", tc.model, got, ok, tc.want, tc.wantOK)
		}
	}
}
