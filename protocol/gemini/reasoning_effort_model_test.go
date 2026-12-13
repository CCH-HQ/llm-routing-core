// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package gemini

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestEncodeRequest_ThinkingResolvedToModelEfforts(t *testing.T) {
	pro31 := []string{"low", "medium", "high"}
	pro3 := []string{"low", "high"}
	flash25 := []string{"none", "minimal", "low", "medium", "high"}
	cases := []struct {
		name      string
		efforts   []string
		reasoning canonical.ReasoningConfig
		wantLevel string

		wantBudget int64
		audit      string
	}{
		{name: "3.1 pro none", efforts: pro31, reasoning: canonical.ReasoningConfig{Effort: "none"}, wantLevel: "LOW", wantBudget: -1, audit: "none>low"},
		{name: "3.1 pro minimal", efforts: pro31, reasoning: canonical.ReasoningConfig{Effort: "minimal"}, wantLevel: "LOW", wantBudget: -1, audit: "minimal>low"},
		{name: "3 pro medium", efforts: pro3, reasoning: canonical.ReasoningConfig{Effort: "medium"}, wantLevel: "HIGH", wantBudget: -1, audit: "medium>high"},
		{name: "3 pro thinking level", efforts: pro3, reasoning: canonical.ReasoningConfig{ThinkingLevel: "MEDIUM"}, wantLevel: "HIGH", wantBudget: -1, audit: "medium>high"},
		{name: "2.5 flash none", efforts: flash25, reasoning: canonical.ReasoningConfig{Effort: "none"}, wantBudget: 0},
		{name: "2.5 flash max", efforts: flash25, reasoning: canonical.ReasoningConfig{Effort: "max"}, wantLevel: "HIGH", wantBudget: -1, audit: "max>high"},
		{name: "without data none", reasoning: canonical.ReasoningConfig{Effort: "none"}, wantBudget: 0},
		{name: "without data xhigh", reasoning: canonical.ReasoningConfig{Effort: "xhigh"}, wantLevel: "HIGH", wantBudget: -1, audit: "xhigh>high"},
	}
	a := NewAdapter()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reasoning := tc.reasoning
			req := &canonical.Request{
				Model:                 "gemini-model",
				ModelReasoningEfforts: tc.efforts,
				Reasoning:             &reasoning,
				Messages: []canonical.Message{{Role: canonical.RoleUser,
					Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}}},
			}
			encoded, err := a.EncodeRequest(req)
			if err != nil {
				t.Fatalf("EncodeRequest: %v", err)
			}
			cfg := gjson.GetBytes(encoded, "generationConfig.thinkingConfig")
			if got := cfg.Get("thinkingLevel").String(); got != tc.wantLevel {
				t.Fatalf("thinkingLevel = %q, want %q; body=%s", got, tc.wantLevel, encoded)
			}
			budget := cfg.Get("thinkingBudget")
			if (tc.wantBudget < 0) == budget.Exists() || (budget.Exists() && budget.Int() != tc.wantBudget) {
				t.Fatalf("thinkingBudget = %s, want %d; body=%s", budget.Raw, tc.wantBudget, encoded)
			}
			var audits []string
			for _, entry := range req.FieldAudit {
				if entry.Kind == canonical.FieldAuditKindReasoningEffortResolved {
					audits = append(audits, entry.Reason)
				}
			}
			if (tc.audit == "" && len(audits) != 0) || (tc.audit != "" && (len(audits) != 1 || audits[0] != tc.audit)) {
				t.Fatalf("effort audits = %v, want %q", audits, tc.audit)
			}
		})
	}
}
