// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropic

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestEncodeRequest_OutputEffortResolvedToModelEfforts(t *testing.T) {
	opus46 := []string{"low", "medium", "high", "max"}
	opus45 := []string{"low", "medium", "high"}
	cases := []struct {
		name         string
		model        string
		efforts      []string
		effort       string
		mode         string
		wantThinking string
		wantEffort   string
		audit        string
	}{
		{name: "opus 4.6 xhigh", model: "claude-opus-4-6", efforts: opus46, effort: "xhigh", mode: "adaptive", wantThinking: "adaptive", wantEffort: "max", audit: "xhigh>max"},
		{name: "opus 4.6 minimal", model: "claude-opus-4-6", efforts: opus46, effort: "minimal", mode: "adaptive", wantThinking: "adaptive", wantEffort: "low", audit: "minimal>low"},
		{name: "opus 4.5 max", model: "claude-opus-4-5", efforts: opus45, effort: "max", mode: "adaptive", wantThinking: "adaptive", wantEffort: "high", audit: "max>high"},
		{name: "opus 4.7 xhigh kept", model: "claude-opus-4-7", efforts: []string{"low", "medium", "high", "xhigh", "max"}, effort: "xhigh", wantThinking: "adaptive", wantEffort: "xhigh"},
		{name: "none disables thinking", model: "claude-opus-4-6", efforts: opus46, effort: "none", wantThinking: "disabled"},
		{name: "without data", model: "claude-opus-4-6", effort: "xhigh", mode: "adaptive", wantThinking: "adaptive", wantEffort: "xhigh"},
		{name: "without data minimal", model: "claude-opus-4-7", effort: "minimal", wantThinking: "adaptive", wantEffort: "low", audit: "minimal>low"},
	}
	a := NewAdapter()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := &canonical.Request{
				Model:                 tc.model,
				ModelReasoningEfforts: tc.efforts,
				MaxTokens:             1024,
				Reasoning:             &canonical.ReasoningConfig{Effort: tc.effort, Mode: tc.mode},
				Messages: []canonical.Message{{Role: canonical.RoleUser,
					Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "x"}}}},
			}
			encoded, err := a.EncodeRequest(req)
			if err != nil {
				t.Fatalf("EncodeRequest: %v", err)
			}
			if got := gjson.GetBytes(encoded, "thinking.type").String(); got != tc.wantThinking {
				t.Fatalf("thinking.type = %q, want %q; body=%s", got, tc.wantThinking, encoded)
			}
			if got := gjson.GetBytes(encoded, "output_config.effort").String(); got != tc.wantEffort {
				t.Fatalf("output_config.effort = %q, want %q; body=%s", got, tc.wantEffort, encoded)
			}
			var audits []string
			for _, entry := range req.FieldAudit {
				if entry.Kind == canonical.FieldAuditKindReasoningEffortResolved && entry.WirePath == "output_config.effort" {
					audits = append(audits, entry.Reason)
				}
			}
			if (tc.audit == "" && len(audits) != 0) || (tc.audit != "" && (len(audits) != 1 || audits[0] != tc.audit)) {
				t.Fatalf("effort audits = %v, want %q", audits, tc.audit)
			}
		})
	}
}
