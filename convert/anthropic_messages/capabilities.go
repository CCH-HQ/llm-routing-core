// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages

import (
	"regexp"
	"strings"
)

type capabilities struct {
	maxOutputTokens          int64
	supportsStructuredOutput bool

	rejectsSamplingParameters bool

	rejectsBudgetThinking bool

	rejectsForcedToolUse                   bool
	supportsAdaptiveThinking               bool
	supportsXhighEffort                    bool
	rejectsThinkingDisabled                bool
	rejectsThinkingDisabledAboveHighEffort bool
	supportsBetweenToolsThinking           bool
	isKnownModel                           bool
}

var (
	sonnet4Pattern = regexp.MustCompile(`claude-sonnet-4(?:-|@)`)
	opus4Pattern   = regexp.MustCompile(`claude-opus-4(?:-|@)`)

	legacyPattern = regexp.MustCompile(`claude-(?:instant(?:-|$)|v?2(?:$|[-.:])|3(?:$|[-.]))`)
)

var SamplingWireFields = []string{"temperature", "top_k", "top_p"}

var mythosSamplingLockedPattern = regexp.MustCompile(`claude-mythos-(?:preview|5(?:-[12])?)(?:$|@|:|-\d{8}|-v\d)`)

func RejectsSamplingParameters(model string) bool {
	caps := modelCapabilities(model)
	return (caps.isKnownModel && caps.rejectsSamplingParameters) || mythosSamplingLockedPattern.MatchString(model)
}

// ModelMaxOutputTokens returns the documented Anthropic max_tokens cap for known Claude models,
// matching ApplyMaxTokens's caps.isKnownModel gate.
func ModelMaxOutputTokens(model string) (int64, bool) {
	caps := modelCapabilities(model)
	if !caps.isKnownModel || caps.maxOutputTokens <= 0 {
		return 0, false
	}
	return caps.maxOutputTokens, true
}

func modelCapabilities(model string) capabilities {
	has := func(s string) bool { return strings.Contains(model, s) }

	adaptive := capabilities{
		maxOutputTokens: 128000, supportsStructuredOutput: true, rejectsSamplingParameters: true,
		supportsAdaptiveThinking: true, supportsXhighEffort: true, isKnownModel: true,
	}
	switch {
	case has("claude-sonnet-5-5"):
		c := adaptive
		c.rejectsThinkingDisabled, c.rejectsThinkingDisabledAboveHighEffort, c.supportsBetweenToolsThinking = true, true, true
		c.rejectsBudgetThinking, c.rejectsForcedToolUse = true, true
		return c
	case has("claude-opus-5-5"):
		c := adaptive
		c.rejectsThinkingDisabled, c.rejectsThinkingDisabledAboveHighEffort = true, true
		c.rejectsBudgetThinking, c.rejectsForcedToolUse = true, true
		return c
	case has("claude-haiku-5-5"):

		c := adaptive
		c.rejectsThinkingDisabledAboveHighEffort, c.rejectsBudgetThinking = true, true
		return c
	case has("claude-opus-5"):
		c := adaptive
		c.rejectsThinkingDisabledAboveHighEffort = true
		return c
	case has("claude-fable-5-2"), has("claude-fable-5-1"):
		c := adaptive
		c.rejectsThinkingDisabled, c.rejectsBudgetThinking, c.rejectsForcedToolUse = true, true, true
		return c
	case has("claude-fable-5"):
		c := adaptive
		c.rejectsThinkingDisabled, c.rejectsBudgetThinking = true, true
		return c
	case has("claude-mythos-5-2"), has("claude-mythos-5-1"):
		c := adaptive
		c.rejectsThinkingDisabled, c.rejectsBudgetThinking, c.rejectsForcedToolUse = true, true, true
		return c
	case has("claude-mythos-5"):
		c := adaptive
		c.rejectsThinkingDisabled, c.rejectsBudgetThinking = true, true
		return c
	case has("claude-mythos-preview"):
		c := adaptive
		c.rejectsThinkingDisabled = true
		return c
	case has("claude-opus-4-8"), has("claude-opus-4-7"), has("claude-sonnet-5"):
		return adaptive
	case has("claude-sonnet-4-6"), has("claude-opus-4-6"):
		return capabilities{maxOutputTokens: 128000, supportsStructuredOutput: true, supportsAdaptiveThinking: true, isKnownModel: true}
	case has("claude-sonnet-4-5"), has("claude-opus-4-5"), has("claude-haiku-4-5"):
		return capabilities{maxOutputTokens: 64000, supportsStructuredOutput: true, isKnownModel: true}
	case has("claude-opus-4-1"):
		return capabilities{maxOutputTokens: 32000, supportsStructuredOutput: true, isKnownModel: true}
	case sonnet4Pattern.MatchString(model):
		return capabilities{maxOutputTokens: 64000, isKnownModel: true}
	case opus4Pattern.MatchString(model):
		return capabilities{maxOutputTokens: 32000, isKnownModel: true}
	case has("claude-3-haiku"):
		return capabilities{maxOutputTokens: 4096, isKnownModel: true}
	case legacyPattern.MatchString(model):
		return capabilities{maxOutputTokens: 4096}
	case has("claude-"):

		c := adaptive
		c.rejectsThinkingDisabledAboveHighEffort, c.isKnownModel = true, false
		return c
	}
	lower := strings.ToLower(strings.TrimSpace(model))
	if idx := strings.LastIndexByte(lower, '/'); idx >= 0 {
		lower = lower[idx+1:]
	}
	switch {
	case strings.HasPrefix(lower, "minimax-m3.1-flash"):
		return capabilities{
			maxOutputTokens: 524288, supportsAdaptiveThinking: true, supportsXhighEffort: true,
			rejectsThinkingDisabled: true, rejectsBudgetThinking: true, rejectsForcedToolUse: true,
		}
	case strings.HasPrefix(lower, "minimax-m3"):
		return capabilities{
			maxOutputTokens: 524288, supportsAdaptiveThinking: true,
			rejectsBudgetThinking: true, rejectsForcedToolUse: true,
		}
	case strings.HasPrefix(lower, "deepseek-reasoner"), strings.HasPrefix(lower, "deepseek-r1"):
		return capabilities{
			maxOutputTokens: 65536, rejectsThinkingDisabled: true, rejectsForcedToolUse: true,
		}
	}

	return capabilities{maxOutputTokens: defaultMaxTokens}
}
