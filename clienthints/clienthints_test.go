// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clienthints

import (
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestParseToolDurations(t *testing.T) {
	got, dropped := ParseToolDurations("Bash=742;Read=9;mcp__srv%3Bweird%3Dname=15;%E5%B7%A5%E5%85%B7=3")
	want := []ToolDuration{{"Bash", 742}, {"Read", 9}, {"mcp__srv;weird=name", 15}, {"工具", 3}}
	if !reflect.DeepEqual(got, want) || dropped != 0 {
		t.Fatalf("got %v dropped %d, want %v", got, dropped, want)
	}
}

func TestParseToolDurationsSkipsInvalidEntries(t *testing.T) {
	got, dropped := ParseToolDurations("Bash=742;broken;Read=-1;Edit=1.5;=4;%zz=2;Grep=0")
	want := []ToolDuration{{"Bash", 742}, {"Grep", 0}}
	if !reflect.DeepEqual(got, want) || dropped != 5 {
		t.Fatalf("got %v dropped %d, want %v dropped 5", got, dropped, want)
	}
}

func TestParseToolDurationsCaps(t *testing.T) {
	var entries []string
	for i := range 40 {
		entries = append(entries, "T"+strconv.Itoa(i)+"=1")
	}
	got, dropped := ParseToolDurations(strings.Join(entries, ";"))
	if len(got) != 32 || got[0].Tool != "T0" || got[31].Tool != "T31" || dropped != 8 {
		t.Fatalf("got %d entries (first %v) dropped %d", len(got), got[0], dropped)
	}

	long := strings.Repeat("Bash=1;", 700) + "Read=2"
	got, dropped = ParseToolDurations(long)
	if len(got) != 32 || dropped != 701-32 {
		t.Fatalf("long header: got %d entries dropped %d", len(got), dropped)
	}
}

func TestParseHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("X-Claude-Code-Session-Id", "s-1")
	h.Set("X-Claude-Code-Prompt-Id", "p-1")
	h.Set("X-Claude-Code-Agent-Id", "a-1")
	h.Set("X-Claude-Code-Parent-Agent-Id", "a-0")
	h.Set("X-Claude-Code-Request-Class", "subagent")
	h.Set("X-Claude-Code-Agent-Type", "Explore")
	h.Set("X-Claude-Code-Compaction", "manual")
	h.Set("X-Claude-Code-Context-Compacted", "auto")
	h.Set("X-Claude-Code-Prev-Tool-Durations", "Bash=742")
	h.Set("Anthropic-Version", "2023-06-01")
	h.Add("Anthropic-Beta", "oauth-2025-04-20, interleaved-thinking-2025-05-14")
	h.Add("Anthropic-Beta", "future-capability-2026-12-01")
	got := Parse(h)
	want := Hints{
		SessionID: "s-1", PromptID: "p-1", AgentID: "a-1", ParentAgentID: "a-0",
		RequestClass: "subagent", AgentType: "Explore", Compaction: "manual", ContextCompacted: "auto",
		ToolDurations:    []ToolDuration{{"Bash", 742}},
		AnthropicBeta:    []string{"oauth-2025-04-20", "interleaved-thinking-2025-05-14", "future-capability-2026-12-01"},
		AnthropicVersion: "2023-06-01",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestParseAttributionAndTraceParent(t *testing.T) {
	h := http.Header{}
	h.Set("Anthropic-Workspace-Id", "wrkspc_011CZkZaBF1tNoB5wlCeusgy")
	h.Set("Anthropic-User-Profile-Id", "uprof_01")
	h.Set("Traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	got := Parse(h)
	if got.WorkspaceID != "wrkspc_011CZkZaBF1tNoB5wlCeusgy" || got.UserProfileID != "uprof_01" ||
		got.TraceParentTraceID != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("got %+v", got)
	}
	for _, invalid := range []string{
		"00-00000000000000000000000000000000-00f067aa0ba902b7-01",
		"00-4bf92f3577b34da6a3ce929d0e0e4736-01",
		"not a traceparent",
	} {
		h.Set("Traceparent", invalid)
		if id := TraceParentTraceID(h); id != "" {
			t.Errorf("traceparent %q: trace id = %q, want empty", invalid, id)
		}
	}
	if TraceParentTraceID(http.Header{}) != "" {
		t.Fatal("missing traceparent must yield empty")
	}
}

func TestParseRejectsNonPrintableAndOversizedValues(t *testing.T) {
	h := http.Header{}
	h.Set("X-Claude-Code-Request-Class", "main\x01")
	h.Set("X-Claude-Code-Agent-Type", strings.Repeat("x", 200))
	h.Set("X-Claude-Code-Prompt-Id", "non-ascii-提示")
	got := Parse(h)
	if got.RequestClass != "" || got.AgentType != "" || got.PromptID != "" {
		t.Fatalf("got %+v", got)
	}
	if Parse(nil).SessionID != "" {
		t.Fatal("nil header")
	}

	// Percent-encoded control/NUL bytes and oversized tool names in ToolDurations are dropped.
	durs, dropped := ParseToolDurations("bad%00nul=5;ansi%1B=3;" + strings.Repeat("a", 150) + "=2;ok=9")
	if !reflect.DeepEqual(durs, []ToolDuration{{"ok", 9}}) || dropped != 3 {
		t.Fatalf("got %v dropped %d, want [ok=9] dropped 3", durs, dropped)
	}

	// Anthropic-Beta enforces per-token maxValueBytes and maxBetaTokens cap.
	var betas []string
	for i := range 40 {
		betas = append(betas, "beta-"+strconv.Itoa(i))
	}
	betas = append([]string{strings.Repeat("b", 200)}, betas...)
	hb := http.Header{}
	hb.Set("Anthropic-Beta", strings.Join(betas, ","))
	parsed := Parse(hb)
	if len(parsed.AnthropicBeta) != 32 || parsed.AnthropicBeta[0] != "beta-0" {
		t.Fatalf("unexpected AnthropicBeta cap: len=%d first=%q", len(parsed.AnthropicBeta), parsed.AnthropicBeta[0])
	}
}
