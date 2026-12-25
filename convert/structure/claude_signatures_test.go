// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright the cchp contributors.

package structure

import "testing"

func TestBedrockClaudeModelAndUnsignedReasoningPolicy(t *testing.T) {
	tests := []struct {
		model          string
		wantClaude     bool
		wantRejectsRaw bool
	}{
		{"anthropic.claude-sonnet-4-5-20250929-v1:0", true, true},
		{"us.anthropic.claude-opus-4-1-20250805-v1:0", true, true},
		{"eu.anthropic.claude-haiku-4-5-20251001-v1:0", true, true},
		{"global.anthropic.claude-sonnet-4-5-20250929-v1:0", true, true},
		{"us-gov.anthropic.claude-sonnet-4-5-20250929-v1:0", true, true},
		{"arn:aws:bedrock:us-east-1:123456789012:inference-profile/us.anthropic.claude-sonnet-4-5-v1:0", true, true},
		{"arn:aws-us-gov:bedrock:us-gov-west-1:123456789012:inference-profile/us-gov.anthropic.claude-sonnet-4-5-v1:0", true, true},
		{"arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/my-claude-profile", true, true},
		{"arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/abc123opaque", false, true},
		{"application-inference-profile/abc123opaque", false, true},
		{"claude-sonnet-4-5", true, true},
		{"CLAUDE-OPUS-ALIAS", true, true},
		{"amazon.nova-pro-v1:0", false, false},
		{"deepseek.r1-v1:0", false, false},
		{"meta.llama3-3-70b-instruct-v1:0", false, false},
		{"", false, false},
	}

	for _, tc := range tests {
		if got := BedrockClaudeModel(tc.model); got != tc.wantClaude {
			t.Errorf("BedrockClaudeModel(%q) = %v, want %v", tc.model, got, tc.wantClaude)
		}
		if got := BedrockRejectsUnsignedReasoning(tc.model); got != tc.wantRejectsRaw {
			t.Errorf("BedrockRejectsUnsignedReasoning(%q) = %v, want %v", tc.model, got, tc.wantRejectsRaw)
		}
	}
}
