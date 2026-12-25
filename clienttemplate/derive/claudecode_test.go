// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package derive

import (
	"strings"
	"testing"
)

func TestClaudeCodeBillingFingerprint(t *testing.T) {
	cases := []struct {
		text, version, want string
	}{
		{"say ok", "2.1.270", "4c5"},
		{"hi", "2.1.270", "ffc"},
		{"say ok", "2.1.258", "59d"},
		{"hi", "2.1.258", "1e2"},
		{"0123😀456789012345678901", "2.1.258", "4cf"},
		{"你说什么呢这是一个用于测试指纹的中文句子", "2.1.258", "3bf"},
	}
	for _, tc := range cases {
		if got := ClaudeCodeBillingFingerprint(tc.text, tc.version); got != tc.want {
			t.Errorf("ClaudeCodeBillingFingerprint(%q, %q) = %q, want %q", tc.text, tc.version, got, tc.want)
		}
	}
}

func TestFindClaudeCodeBillingFingerprint(t *testing.T) {
	s := "x-anthropic-billing-header: cc_version=2.1.258.59d; cc_entrypoint=cli; cch=00000;"
	m, ok := FindClaudeCodeBillingFingerprint(s)
	if !ok {
		t.Fatal("expected match")
	}
	if m.Version != "2.1.258" || m.Fingerprint != "59d" || s[m.Start:m.End] != "59d" {
		t.Fatalf("unexpected match: %+v", m)
	}
	if _, ok := FindClaudeCodeBillingFingerprint("plain system prompt"); ok {
		t.Fatal("unexpected match on plain prompt")
	}
}

func TestFirstUserTextAnthropic(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","isMeta":true,"content":"meta"},{"role":"user","content":[{"type":"image","source":{"data":"x"}},{"type":"text","text":"first"}]},{"role":"user","content":"second"}]}`)
	if got := FirstUserTextAnthropic(body); got != "first" {
		t.Fatalf("FirstUserTextAnthropic = %q, want %q", got, "first")
	}
	if got := FirstUserTextAnthropic([]byte(`{"messages":[{"role":"user","content":"plain"}]}`)); got != "plain" {
		t.Fatalf("FirstUserTextAnthropic = %q, want %q", got, "plain")
	}
	// content appearing before role / is_meta snake_case skipped.
	if got := FirstUserTextAnthropic([]byte(`{"messages":[{"content":"skip-me","is_meta":true,"role":"user"},{"content":[{"text":"after","type":"text"}],"role":"user"}]}`)); got != "after" {
		t.Fatalf("FirstUserTextAnthropic reordered = %q, want %q", got, "after")
	}
	if got := FirstUserTextAnthropic([]byte(`{"messages":[{"role":"user","content":null}]}`)); got != "" {
		t.Fatalf("FirstUserTextAnthropic null content = %q, want empty", got)
	}
	if got := FirstUserTextAnthropic([]byte(`not json`)); got != "" {
		t.Fatalf("FirstUserTextAnthropic = %q, want empty", got)
	}
}

func BenchmarkClaudeCodeBillingFingerprint(b *testing.B) {
	longText := strings.Repeat("hello world 你好世界 😀 ", 2000)
	b.ReportAllocs()
	for b.Loop() {
		_ = ClaudeCodeBillingFingerprint(longText, "2.1.270")
	}
}

func BenchmarkFirstUserTextAnthropic(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(`{"model":"claude-opus-4-6","system":"`)
	sb.WriteString(strings.Repeat("system instruction ", 500))
	sb.WriteString(`","messages":[{"role":"user","content":"first user message here"}`)
	for range 80 {
		sb.WriteString(`,{"role":"assistant","content":"`)
		sb.WriteString(strings.Repeat("long assistant reply ", 100))
		sb.WriteString(`"}`)
	}
	sb.WriteString(`]}`)
	body := []byte(sb.String())
	b.ReportAllocs()
	b.SetBytes(int64(len(body)))
	for b.Loop() {
		if got := FirstUserTextAnthropic(body); got != "first user message here" {
			b.Fatalf("got %q", got)
		}
	}
}
