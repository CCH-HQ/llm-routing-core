// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages

import (
	"regexp"
	"strconv"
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
	versionedModern                        bool
}

var (
	legacyPattern     = regexp.MustCompile(`(?i)claude-(?:instant(?:-|$)|v?2(?:$|[-.:])|3(?:$|[-.]))`)
	claudeVerPattern  = regexp.MustCompile(`(?i)claude-([a-z]+)-(preview|\d+)(?:[-.](\d{1,2}))?(?:$|[^0-9])`)
	claudeOldVerOrder = regexp.MustCompile(`(?i)claude-(\d+)(?:[-.](\d{1,2}))?-([a-z]+)(?:$|[^a-z])`)
)

var SamplingWireFields = []string{"temperature", "top_k", "top_p"}

func RejectsSamplingParameters(model string) bool {
	caps := modelCapabilities(model)
	return (caps.isKnownModel || caps.versionedModern) && caps.rejectsSamplingParameters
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

type parsedClaudeModel struct {
	family  string
	major   int
	minor   int
	preview bool
}

func parseClaudeCapabilitiesModel(model string) (parsedClaudeModel, bool) {
	if m := claudeVerPattern.FindStringSubmatch(model); m != nil {
		family := strings.ToLower(m[1])
		if strings.EqualFold(m[2], "preview") {
			return parsedClaudeModel{family: family, preview: true}, true
		}
		major, err := strconv.Atoi(m[2])
		if err != nil {
			return parsedClaudeModel{}, false
		}
		minor := 0
		if m[3] != "" {
			minor, err = strconv.Atoi(m[3])
			if err != nil {
				return parsedClaudeModel{}, false
			}
		}
		return parsedClaudeModel{family: family, major: major, minor: minor}, true
	}
	if m := claudeOldVerOrder.FindStringSubmatch(model); m != nil {
		major, err := strconv.Atoi(m[1])
		if err != nil {
			return parsedClaudeModel{}, false
		}
		minor := 0
		if m[2] != "" {
			minor, err = strconv.Atoi(m[2])
			if err != nil {
				return parsedClaudeModel{}, false
			}
		}
		return parsedClaudeModel{family: strings.ToLower(m[3]), major: major, minor: minor}, true
	}
	return parsedClaudeModel{}, false
}

func parseMiniMaxMajorMinor(lower string) (int, int, bool) {
	rest, ok := strings.CutPrefix(lower, "minimax-m")
	if !ok || len(rest) == 0 || rest[0] < '0' || rest[0] > '9' {
		return 0, 0, false
	}
	i := 0
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		i++
	}
	major, err := strconv.Atoi(rest[:i])
	if err != nil {
		return 0, 0, false
	}
	minor := 0
	if i < len(rest) && (rest[i] == '.' || rest[i] == '-') {
		j := i + 1
		k := j
		for k < len(rest) && rest[k] >= '0' && rest[k] <= '9' {
			k++
		}
		if k > j {
			if m, err := strconv.Atoi(rest[j:k]); err == nil {
				minor = m
			}
		}
	}
	return major, minor, true
}

func isKnownClaudeFamily(family string) bool {
	switch family {
	case "opus", "sonnet", "haiku", "fable", "mythos":
		return true
	default:
		return false
	}
}

func modelCapabilities(model string) capabilities {
	lower := strings.ToLower(strings.TrimSpace(model))
	adaptive := capabilities{
		maxOutputTokens: 128000, supportsStructuredOutput: true, rejectsSamplingParameters: true,
		supportsAdaptiveThinking: true, supportsXhighEffort: true, isKnownModel: true,
	}

	if v, ok := parseClaudeCapabilitiesModel(lower); ok {
		switch {
		case v.preview && v.family == "mythos":
			c := adaptive
			c.rejectsThinkingDisabled = true
			return c
		case v.major == 5 && v.minor == 5 && v.family == "sonnet":
			c := adaptive
			c.rejectsThinkingDisabled, c.rejectsThinkingDisabledAboveHighEffort, c.supportsBetweenToolsThinking = true, true, true
			c.rejectsBudgetThinking, c.rejectsForcedToolUse = true, true
			return c
		case (v.major == 5 && v.minor == 6 && (v.family == "opus" || v.family == "sonnet")) ||
			(v.major == 5 && v.minor == 5 && v.family == "opus"):
			c := adaptive
			c.rejectsThinkingDisabled, c.rejectsThinkingDisabledAboveHighEffort = true, true
			c.rejectsBudgetThinking, c.rejectsForcedToolUse = true, true
			return c
		case v.major == 5 && v.minor == 5 && v.family == "haiku":
			c := adaptive
			c.rejectsThinkingDisabledAboveHighEffort, c.rejectsBudgetThinking = true, true
			return c
		case v.major == 5 && v.minor == 0 && v.family == "opus":
			c := adaptive
			c.rejectsThinkingDisabledAboveHighEffort = true
			return c
		case v.major == 5 && (v.minor == 1 || v.minor == 2) && (v.family == "fable" || v.family == "mythos"):
			c := adaptive
			c.rejectsThinkingDisabled, c.rejectsBudgetThinking, c.rejectsForcedToolUse = true, true, true
			return c
		case v.major == 5 && v.minor == 0 && (v.family == "fable" || v.family == "mythos"):
			c := adaptive
			c.rejectsThinkingDisabled, c.rejectsBudgetThinking = true, true
			return c
		case (v.major == 4 && (v.minor == 7 || v.minor == 8) && v.family == "opus") ||
			(v.major == 5 && v.minor == 0 && v.family == "sonnet"):
			return adaptive
		case v.major == 4 && v.minor == 6 && (v.family == "opus" || v.family == "sonnet"):
			return capabilities{maxOutputTokens: 128000, supportsStructuredOutput: true, supportsAdaptiveThinking: true, isKnownModel: true}
		case v.major == 4 && v.minor == 5 && (v.family == "opus" || v.family == "sonnet" || v.family == "haiku"):
			return capabilities{maxOutputTokens: 64000, supportsStructuredOutput: true, isKnownModel: true}
		case v.major == 4 && v.minor == 1 && v.family == "opus":
			return capabilities{maxOutputTokens: 32000, supportsStructuredOutput: true, isKnownModel: true}
		case v.major == 4 && v.minor == 0 && v.family == "sonnet":
			return capabilities{maxOutputTokens: 64000, isKnownModel: true}
		case v.major == 4 && v.minor == 0 && v.family == "opus":
			return capabilities{maxOutputTokens: 32000, isKnownModel: true}
		case v.major == 3 && v.minor == 0 && v.family == "haiku":
			return capabilities{maxOutputTokens: 4096, isKnownModel: true}
		case v.major <= 3 && !v.preview && (v.family == "opus" || v.family == "sonnet" || v.family == "haiku" || v.family == "instant"):
			return capabilities{maxOutputTokens: 4096}
		case (v.major >= 5 || (v.major == 4 && v.minor >= 7)) && isKnownClaudeFamily(v.family):
			// Future versioned Claude releases in known Anthropic families (e.g. opus 5.7,
			// sonnet 6.0, haiku 5.6, fable 6.0): inherit modern adaptive + xhigh +
			// sampling-locked defaults without clamping max_tokens or guessing undocumented
			// thinking/tool_choice rejections. Unrecognized custom names (e.g. claude-proxy-5)
			// fall through so raw passthrough does not strip sampling parameters.
			c := adaptive
			c.rejectsThinkingDisabledAboveHighEffort, c.isKnownModel, c.versionedModern = true, false, true
			return c
		}
	}

	switch {
	case strings.Contains(lower, "claude-3-haiku"):
		return capabilities{maxOutputTokens: 4096, isKnownModel: true}
	case legacyPattern.MatchString(lower):
		return capabilities{maxOutputTokens: 4096}
	case strings.Contains(lower, "claude-"):
		c := adaptive
		c.rejectsThinkingDisabledAboveHighEffort, c.isKnownModel = true, false
		return c
	}

	if idx := strings.LastIndexByte(lower, '/'); idx >= 0 {
		lower = lower[idx+1:]
	}
	if strings.HasPrefix(lower, "minimax-m3.1-flash") {
		return capabilities{
			maxOutputTokens: 524288, supportsAdaptiveThinking: true, supportsXhighEffort: true,
			rejectsThinkingDisabled: true, rejectsBudgetThinking: true, rejectsForcedToolUse: true,
		}
	}
	if maj, _, ok := parseMiniMaxMajorMinor(lower); ok && maj >= 3 {
		return capabilities{
			maxOutputTokens: 524288, supportsAdaptiveThinking: true,
			rejectsBudgetThinking: true, rejectsForcedToolUse: true,
		}
	}
	if strings.HasPrefix(lower, "deepseek-reasoner") || strings.HasPrefix(lower, "deepseek-r1") {
		return capabilities{
			maxOutputTokens: 65536, rejectsThinkingDisabled: true, rejectsForcedToolUse: true,
		}
	}

	return capabilities{maxOutputTokens: defaultMaxTokens}
}
