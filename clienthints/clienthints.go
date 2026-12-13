// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package clienthints extracts optional client telemetry and correlation headers
// (such as x-claude-code-*, anthropic-beta, workspace attribution, and W3C
// traceparent) from incoming HTTP requests.
//
// Hint headers are strictly non-authoritative correlation metadata; malformed or
// oversized entries are dropped without failing the request, and authentication
// headers are never inspected or copied.
package clienthints

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxToolDurations      = 32
	maxToolDurationsBytes = 4096
	maxBetaTokens         = 32
	maxValueBytes         = 128
)

// ToolDuration records the client-reported execution duration (in milliseconds)
// of a single prior tool invocation.
type ToolDuration struct {
	Tool string `json:"tool"`
	Ms   int64  `json:"ms"`
}

type Hints struct {
	SessionID            string
	PromptID             string
	AgentID              string
	ParentAgentID        string
	RequestClass         string
	AgentType            string
	Compaction           string
	ContextCompacted     string
	ToolDurations        []ToolDuration
	ToolDurationsDropped int
	AnthropicBeta        []string
	AnthropicVersion     string
	WorkspaceID          string
	UserProfileID        string
	TraceParentTraceID   string
}

// Parse extracts recognized client hint headers from h.
func Parse(h http.Header) Hints {
	if h == nil {
		return Hints{}
	}
	out := Hints{
		SessionID:          sanitizeHeaderValue(h.Get("X-Claude-Code-Session-Id")),
		PromptID:           sanitizeHeaderValue(h.Get("X-Claude-Code-Prompt-Id")),
		AgentID:            sanitizeHeaderValue(h.Get("X-Claude-Code-Agent-Id")),
		ParentAgentID:      sanitizeHeaderValue(h.Get("X-Claude-Code-Parent-Agent-Id")),
		RequestClass:       sanitizeHeaderValue(h.Get("X-Claude-Code-Request-Class")),
		AgentType:          sanitizeHeaderValue(h.Get("X-Claude-Code-Agent-Type")),
		Compaction:         sanitizeHeaderValue(h.Get("X-Claude-Code-Compaction")),
		ContextCompacted:   sanitizeHeaderValue(h.Get("X-Claude-Code-Context-Compacted")),
		AnthropicVersion:   sanitizeHeaderValue(h.Get("Anthropic-Version")),
		WorkspaceID:        sanitizeHeaderValue(h.Get("Anthropic-Workspace-Id")),
		UserProfileID:      sanitizeHeaderValue(h.Get("Anthropic-User-Profile-Id")),
		TraceParentTraceID: TraceParentTraceID(h),
	}
	if raw := h.Get("X-Claude-Code-Prev-Tool-Durations"); raw != "" {
		out.ToolDurations, out.ToolDurationsDropped = ParseToolDurations(raw)
	}
	for _, line := range h.Values("Anthropic-Beta") {
		for part := range strings.SplitSeq(line, ",") {
			if len(out.AnthropicBeta) >= maxBetaTokens {
				break
			}
			if beta := sanitizeHeaderValue(part); beta != "" {
				out.AnthropicBeta = append(out.AnthropicBeta, beta)
			}
		}
	}
	return out
}

// TraceParentTraceID parses the W3C Trace Context traceparent header and returns
// its 32-character lowercase hex trace-id, or "" when absent or invalid.
func TraceParentTraceID(h http.Header) string {
	raw := strings.TrimSpace(h.Get("Traceparent"))
	if raw == "" {
		return ""
	}
	parts := strings.Split(raw, "-")
	if len(parts) < 4 {
		return ""
	}
	version, traceID, parentID, flags := parts[0], parts[1], parts[2], parts[3]
	if len(version) != 2 || !isLowerHex(version) || version == "ff" {
		return ""
	}
	if version == "00" && len(parts) != 4 {
		return ""
	}
	if len(traceID) != 32 || !isLowerHex(traceID) || isAllZero(traceID) {
		return ""
	}
	if len(parentID) != 16 || !isLowerHex(parentID) || isAllZero(parentID) {
		return ""
	}
	if len(flags) != 2 || !isLowerHex(flags) {
		return ""
	}
	return traceID
}

// ParseToolDurations parses `<percent-encoded-tool>=<ms>` semicolon-separated
// entries, keeping up to 32 valid entries within the first 4 KiB and returning
// the count of skipped or truncated entries.
func ParseToolDurations(raw string) ([]ToolDuration, int) {
	dropped := 0
	if len(raw) > maxToolDurationsBytes {
		cut := strings.LastIndexByte(raw[:maxToolDurationsBytes], ';')
		if cut < 0 {
			return nil, countNonEmptySegments(raw, ';')
		}
		dropped += countNonEmptySegments(raw[cut+1:], ';')
		raw = raw[:cut]
	}
	var out []ToolDuration
	for entry := range strings.SplitSeq(raw, ";") {
		if entry == "" {
			continue
		}
		if len(out) == maxToolDurations {
			dropped++
			continue
		}
		name, msText, ok := strings.Cut(entry, "=")
		if !ok {
			dropped++
			continue
		}
		tool, err := url.PathUnescape(name)
		if err != nil || tool == "" || len(tool) > maxValueBytes || !isPrintableUTF8(tool) {
			dropped++
			continue
		}
		ms, err := strconv.ParseInt(msText, 10, 64)
		if err != nil || ms < 0 {
			dropped++
			continue
		}
		out = append(out, ToolDuration{Tool: tool, Ms: ms})
	}
	return out, dropped
}

func countNonEmptySegments(s string, sep byte) int {
	n := 0
	for part := range strings.SplitSeq(s, string(sep)) {
		if part != "" {
			n++
		}
	}
	return n
}

func sanitizeHeaderValue(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" || len(v) > maxValueBytes || !isPrintableASCII(v) {
		return ""
	}
	return v
}

func isPrintableUTF8(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

func isPrintableASCII(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII || !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func isAllZero(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '0' {
			return false
		}
	}
	return true
}
