// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package derive

import "testing"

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
	if got := FirstUserTextAnthropic([]byte(`not json`)); got != "" {
		t.Fatalf("FirstUserTextAnthropic = %q, want empty", got)
	}
}
