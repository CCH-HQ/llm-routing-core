// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/anthropic"
	"github.com/CCH-HQ/llm-routing-core/protocol/gemini"
	"github.com/CCH-HQ/llm-routing-core/protocol/openaicompat"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

func TestEncodeRequestResolvesEffortToModel(t *testing.T) {
	gpt5 := []string{"minimal", "low", "medium", "high"}
	oSeries := []string{"low", "medium", "high"}
	cases := []struct {
		name     string
		inner    protocol.Adapter
		endpoint string
		model    string
		efforts  []string

		reasoning canonical.ReasoningConfig

		path string
		want any

		audit string
	}{
		{name: "chat gpt-5 none", inner: openaicompat.NewAdapter(), endpoint: "openai.conversation.chat_completions.create",
			model: "gpt-5", efforts: gpt5, reasoning: canonical.ReasoningConfig{Effort: "none"}, path: "reasoning_effort", want: "minimal", audit: "none>minimal"},
		{name: "chat o3 none", inner: openaicompat.NewAdapter(), endpoint: "openai.conversation.chat_completions.create",
			model: "o3", efforts: oSeries, reasoning: canonical.ReasoningConfig{Effort: "none"}, path: "reasoning_effort", want: "low", audit: "none>low"},
		{name: "chat o3 max", inner: openaicompat.NewAdapter(), endpoint: "openai.conversation.chat_completions.create",
			model: "o3", efforts: oSeries, reasoning: canonical.ReasoningConfig{Effort: "max"}, path: "reasoning_effort", want: "high", audit: "max>high"},
		{name: "chat gpt-5.1 minimal", inner: openaicompat.NewAdapter(), endpoint: "openai.conversation.chat_completions.create",
			model: "gpt-5.1", efforts: []string{"none", "low", "medium", "high"}, reasoning: canonical.ReasoningConfig{Effort: "minimal"},
			path: "reasoning_effort", want: "none", audit: "minimal>none"},
		{name: "chat supported effort kept", inner: openaicompat.NewAdapter(), endpoint: "openai.conversation.chat_completions.create",
			model: "gpt-5", efforts: gpt5, reasoning: canonical.ReasoningConfig{Effort: "medium"}, path: "reasoning_effort", want: "medium"},
		{name: "chat without data", inner: openaicompat.NewAdapter(), endpoint: "openai.conversation.chat_completions.create",
			model: "gpt-5", reasoning: canonical.ReasoningConfig{Effort: "none"}, path: "reasoning_effort", want: "none"},
		{name: "responses o4-mini none", inner: openairesponses.NewAdapter(), endpoint: "openai.conversation.responses.create",
			model: "o4-mini", efforts: oSeries, reasoning: canonical.ReasoningConfig{Effort: "none"}, path: "reasoning.effort", want: "low", audit: "none>low"},
		{name: "responses gpt-5 none", inner: openairesponses.NewAdapter(), endpoint: "openai.conversation.responses.create",
			model: "gpt-5", efforts: gpt5, reasoning: canonical.ReasoningConfig{Effort: "none"}, path: "reasoning.effort", want: "minimal", audit: "none>minimal"},
		{name: "responses gpt-6-astra none", inner: openairesponses.NewAdapter(), endpoint: "openai.conversation.responses.create",
			model: "gpt-6-astra", efforts: []string{"low", "medium", "high", "xhigh", "max"}, reasoning: canonical.ReasoningConfig{Effort: "none"},
			path: "reasoning.effort", want: "low", audit: "none>low"},
		{name: "responses without data", inner: openairesponses.NewAdapter(), endpoint: "openai.conversation.responses.create",
			model: "o4-mini", reasoning: canonical.ReasoningConfig{Effort: "none"}, path: "reasoning.effort", want: "none"},
		{name: "xai grok-4.7 none", inner: openairesponses.NewAdapter(), endpoint: "xai.conversation.responses.create",
			model: "grok-4.7", efforts: []string{"low", "medium", "high", "xhigh"}, reasoning: canonical.ReasoningConfig{Effort: "none"},
			path: "reasoning.effort", want: "low", audit: "none>low"},
		{name: "xai grok-4.3 none", inner: openairesponses.NewAdapter(), endpoint: "xai.conversation.responses.create",
			model: "grok-4.3", efforts: []string{"none", "low", "medium", "high", "xhigh"}, reasoning: canonical.ReasoningConfig{Effort: "none"},
			path: "reasoning.effort", want: "none"},
		{name: "xai without data", inner: openairesponses.NewAdapter(), endpoint: "xai.conversation.responses.create",
			model: "grok-4.7", reasoning: canonical.ReasoningConfig{Effort: "none"}, path: "reasoning.effort", want: "none"},
		{name: "anthropic opus 4.5 max", inner: anthropic.NewAdapter(), endpoint: "anthropic.conversation.anthropic_messages.create",
			model: "claude-opus-4-5", efforts: []string{"low", "medium", "high"}, reasoning: canonical.ReasoningConfig{Effort: "max"},
			path: "output_config.effort", want: "high", audit: "max>high"},
		{name: "anthropic opus 4.6 xhigh", inner: anthropic.NewAdapter(), endpoint: "anthropic.conversation.anthropic_messages.create",
			model: "claude-opus-4-6", efforts: []string{"low", "medium", "high", "max"}, reasoning: canonical.ReasoningConfig{Mode: "adaptive", Effort: "xhigh"},
			path: "output_config.effort", want: "max", audit: "xhigh>max"},
		{name: "anthropic without data", inner: anthropic.NewAdapter(), endpoint: "anthropic.conversation.anthropic_messages.create",
			model: "claude-opus-4-5", reasoning: canonical.ReasoningConfig{Effort: "max"}, path: "output_config.effort", want: "max"},
		{name: "gemini 3.1 pro none", inner: gemini.NewAdapter(), endpoint: "google.conversation.gemini_generate_content.create",
			model: "gemini-3.1-pro-preview", efforts: oSeries, reasoning: canonical.ReasoningConfig{Effort: "none"},
			path: "generationConfig.thinkingConfig.thinkingLevel", want: "LOW", audit: "none>low"},
		{name: "gemini 3.1 pro thinking off", inner: gemini.NewAdapter(), endpoint: "google.conversation.gemini_generate_content.create",
			model: "gemini-3.1-pro-preview", efforts: oSeries, reasoning: canonical.ReasoningConfig{Mode: "disabled", Enabled: new(false)},
			path: "generationConfig.thinkingConfig.thinkingLevel", want: "LOW", audit: "none>low"},
		{name: "gemini 3 pro medium", inner: gemini.NewAdapter(), endpoint: "google.conversation.gemini_generate_content.create",
			model: "gemini-3-pro-preview", efforts: []string{"low", "high"}, reasoning: canonical.ReasoningConfig{Effort: "medium"},
			path: "generationConfig.thinkingConfig.thinkingLevel", want: "HIGH", audit: "medium>high"},
		{name: "gemini 3 pro xhigh without data", inner: gemini.NewAdapter(), endpoint: "google.conversation.gemini_generate_content.create",
			model: "gemini-3-pro-preview", reasoning: canonical.ReasoningConfig{Effort: "xhigh"},
			path: "generationConfig.thinkingConfig.thinkingLevel", want: "HIGH"},
		{name: "gemini 3 pro xhigh without data on v1", inner: gemini.NewAdapter(), endpoint: "google.conversation.gemini_generate_content.create~v1",
			model: "gemini-3-pro-preview", reasoning: canonical.ReasoningConfig{Effort: "xhigh"},
			path: "generationConfig.thinkingConfig.thinkingLevel", want: "HIGH"},
		{name: "gemini 3 pro thinking level xhigh resolved to model", inner: gemini.NewAdapter(), endpoint: "google.conversation.gemini_generate_content.create",
			model: "gemini-3-pro-preview", efforts: []string{"low", "high"}, reasoning: canonical.ReasoningConfig{ThinkingLevel: "xhigh"},
			path: "generationConfig.thinkingConfig.thinkingLevel", want: "HIGH", audit: "xhigh>high"},
		{name: "gemini 3 pro thinking level xhigh named by the client", inner: gemini.NewAdapter(), endpoint: "google.conversation.gemini_generate_content.create",
			model: "gemini-3-pro-preview", reasoning: canonical.ReasoningConfig{ThinkingLevel: "XHIGH"},
			path: "generationConfig.thinkingConfig.thinkingLevel", want: "XHIGH"},
		{name: "gemini xhigh declared by the model", inner: gemini.NewAdapter(), endpoint: "google.conversation.gemini_generate_content.create",
			model: "gemini-3.5-pro-preview", efforts: []string{"low", "medium", "high", "xhigh"}, reasoning: canonical.ReasoningConfig{Effort: "xhigh"},
			path: "generationConfig.thinkingConfig.thinkingLevel", want: "XHIGH"},
		{name: "gemini 2.5 pro none", inner: gemini.NewAdapter(), endpoint: "google.conversation.gemini_generate_content.create",
			model: "gemini-2.5-pro", efforts: gpt5, reasoning: canonical.ReasoningConfig{Effort: "none"},
			path: "generationConfig.thinkingConfig.thinkingBudget", want: float64(1311), audit: "none>minimal"},
		{name: "gemini 2.5 flash none", inner: gemini.NewAdapter(), endpoint: "google.conversation.gemini_generate_content.create",
			model: "gemini-2.5-flash", efforts: []string{"none", "minimal", "low", "medium", "high"}, reasoning: canonical.ReasoningConfig{Effort: "none"},
			path: "generationConfig.thinkingConfig.thinkingBudget", want: float64(0)},
		{name: "gemini without data", inner: gemini.NewAdapter(), endpoint: "google.conversation.gemini_generate_content.create",
			model: "gemini-3.1-pro-preview", reasoning: canonical.ReasoningConfig{Effort: "none"},
			path: "generationConfig.thinkingConfig.thinkingLevel", want: "MINIMAL"},
		{name: "chat gpt-5.1 thinking disabled maps to none", inner: openaicompat.NewAdapter(), endpoint: "openai.conversation.chat_completions.create",
			model: "gpt-5.1", efforts: []string{"none", "low", "medium", "high"}, reasoning: canonical.ReasoningConfig{Mode: "disabled", Enabled: new(false)},
			path: "reasoning_effort", want: "none"},
		{name: "chat gpt-5.2 enabled false alone maps to none", inner: openaicompat.NewAdapter(), endpoint: "openai.conversation.chat_completions.create",
			model: "gpt-5.2", efforts: []string{"none", "low", "medium", "high", "xhigh"}, reasoning: canonical.ReasoningConfig{Enabled: new(false)},
			path: "reasoning_effort", want: "none"},
		{name: "chat gpt-5 thinking disabled resolves to minimal", inner: openaicompat.NewAdapter(), endpoint: "openai.conversation.chat_completions.create",
			model: "gpt-5", efforts: gpt5, reasoning: canonical.ReasoningConfig{Mode: "disabled", Enabled: new(false)},
			path: "reasoning_effort", want: "minimal", audit: "none>minimal"},
		{name: "chat o3 thinking disabled resolves to low", inner: openaicompat.NewAdapter(), endpoint: "openai.conversation.chat_completions.create",
			model: "o3", efforts: oSeries, reasoning: canonical.ReasoningConfig{Mode: "disabled", Enabled: new(false)},
			path: "reasoning_effort", want: "low", audit: "none>low"},
		{name: "chat non-reasoning model without efforts omits reasoning_effort", inner: openaicompat.NewAdapter(), endpoint: "openai.conversation.chat_completions.create",
			model: "gpt-4o-mini", reasoning: canonical.ReasoningConfig{Mode: "disabled", Enabled: new(false)},
			path: "reasoning_effort", want: nil},
		{name: "responses gpt-5.1 thinking disabled maps to none", inner: openairesponses.NewAdapter(), endpoint: "openai.conversation.responses.create",
			model: "gpt-5.1", efforts: []string{"none", "low", "medium", "high"}, reasoning: canonical.ReasoningConfig{Mode: "disabled", Enabled: new(false)},
			path: "reasoning.effort", want: "none"},
		{name: "responses gpt-5 thinking disabled resolves to minimal", inner: openairesponses.NewAdapter(), endpoint: "openai.conversation.responses.create",
			model: "gpt-5", efforts: gpt5, reasoning: canonical.ReasoningConfig{Mode: "disabled", Enabled: new(false)},
			path: "reasoning.effort", want: "minimal", audit: "none>minimal"},
		{name: "responses o4-mini thinking disabled resolves to low", inner: openairesponses.NewAdapter(), endpoint: "openai.conversation.responses.create",
			model: "o4-mini", efforts: oSeries, reasoning: canonical.ReasoningConfig{Mode: "disabled", Enabled: new(false)},
			path: "reasoning.effort", want: "low", audit: "none>low"},
		{name: "responses non-reasoning model without efforts omits reasoning", inner: openairesponses.NewAdapter(), endpoint: "openai.conversation.responses.create",
			model: "gpt-4o", reasoning: canonical.ReasoningConfig{Mode: "disabled", Enabled: new(false)},
			path: "reasoning", want: nil},
		{name: "xai grok-4.3 thinking disabled maps to none", inner: openairesponses.NewAdapter(), endpoint: "xai.conversation.responses.create",
			model: "grok-4.3", efforts: []string{"none", "low", "medium", "high", "xhigh"}, reasoning: canonical.ReasoningConfig{Mode: "disabled", Enabled: new(false)},
			path: "reasoning.effort", want: "none"},
		{name: "xai grok-4.7 thinking disabled resolves to low", inner: openairesponses.NewAdapter(), endpoint: "xai.conversation.responses.create",
			model: "grok-4.7", efforts: []string{"low", "medium", "high", "xhigh"}, reasoning: canonical.ReasoningConfig{Mode: "disabled", Enabled: new(false)},
			path: "reasoning.effort", want: "low", audit: "none>low"},
		{name: "xai grok-4.20-non-reasoning thinking disabled omits reasoning", inner: openairesponses.NewAdapter(), endpoint: "xai.conversation.responses.create",
			model: "grok-4.20-non-reasoning", efforts: []string{"none", "low"}, reasoning: canonical.ReasoningConfig{Mode: "disabled", Enabled: new(false)},
			path: "reasoning", want: nil},
		{name: "xai model without efforts omits reasoning", inner: openairesponses.NewAdapter(), endpoint: "xai.conversation.responses.create",
			model: "grok-4.3", reasoning: canonical.ReasoningConfig{Mode: "disabled", Enabled: new(false)},
			path: "reasoning", want: nil},
		{name: "dashscope qwen-plus thinking disabled preserves enable_thinking false", inner: openaicompat.NewAdapter(), endpoint: "dashscope.conversation.chat_completions.create",
			model: "qwen-plus", efforts: []string{"none", "low", "medium", "high"}, reasoning: canonical.ReasoningConfig{Mode: "disabled", Enabled: new(false)},
			path: "enable_thinking", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reasoning := tc.reasoning
			req := &canonical.Request{
				Model:                 tc.model,
				ModelReasoningEfforts: tc.efforts,
				MaxTokens:             1024,
				Messages:              []canonical.Message{{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}}},
				Reasoning:             &reasoning,
			}
			body, err := bindTo(t, tc.inner, tc.endpoint).EncodeRequest(req)
			if err != nil {
				t.Fatalf("EncodeRequest: %v", err)
			}
			if got := gjson.GetBytes(body, tc.path).Value(); got != tc.want {
				t.Fatalf("%s = %#v, want %#v; body=%s", tc.path, got, tc.want, body)
			}
			var audits []string
			for _, entry := range req.FieldAudit {
				if entry.Kind == canonical.FieldAuditKindReasoningEffortResolved {
					audits = append(audits, entry.Reason)
				}
			}
			switch {
			case tc.audit == "" && len(audits) != 0:
				t.Fatalf("effort audits = %v, want none", audits)
			case tc.audit != "" && (len(audits) == 0 || audits[0] != tc.audit):
				t.Fatalf("effort audits = %v, want %q", audits, tc.audit)
			}
		})
	}
}
