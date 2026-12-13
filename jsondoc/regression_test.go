// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package jsondoc

import (
	"slices"
	"strings"
	"testing"
)

func TestNewTrustedEmptyAndTruncatedQuoteSafety(t *testing.T) {
	for _, raw := range [][]byte{nil, {}, []byte("   \n\t ")} {
		d := NewTrusted(raw)
		if d.Root().Kind() != Missing {
			t.Fatalf("NewTrusted(%q).Root().Kind() = %v, want Missing", raw, d.Root().Kind())
		}
	}
	// Single-byte quote must not panic on slice bounds [1:0].
	dQuote := NewTrusted([]byte(`"`))
	if dQuote.Root().Kind() != String {
		t.Fatalf("NewTrusted(\"`\").Root().Kind() = %v, want String", dQuote.Root().Kind())
	}
}

func TestLiteralTextAndHeadMalformedInputSafety(t *testing.T) {
	malformed := []string{
		``,
		`"`,
		`"unclosed`,
		`"trailing\`,
		`"bad\qescape"`,
		`"short\u12"`,
		`"nonhex\u12zz"`,
		`"inner"quote"`,
		`"inner"quote\n"`,
	}
	for _, lit := range malformed {
		txt := LiteralText(lit)
		if !txt.IsEmpty() {
			t.Fatalf("LiteralText(%q) = %q, want empty Text", lit, txt.String())
		}
		_ = txt.String()
		_ = txt.Len()
		_ = txt.Head(4)
	}

	valid := []struct {
		lit  string
		want string
	}{
		{`"plain"`, "plain"},
		{`"hello\nworld"`, "hello\nworld"},
		{`"\uD83D\uDE00"`, "😀"},
		{`"\uD800"`, "\uFFFD"},
		{`"\uD800\u0041"`, "\uFFFDA"},
	}
	for _, tc := range valid {
		txt := LiteralText(tc.lit)
		if got := txt.String(); got != tc.want {
			t.Fatalf("LiteralText(%q).String() = %q, want %q", tc.lit, got, tc.want)
		}
	}

	for _, n := range []int{0, -1, -100} {
		if got := Plain("abcdef").Head(n); got != "" {
			t.Fatalf("Plain.Head(%d) = %q, want empty", n, got)
		}
		if got := LiteralText(`"abc\ndef"`).Head(n); got != "" {
			t.Fatalf("Escaped.Head(%d) = %q, want empty", n, got)
		}
	}
}

func TestSpliceFullReplacementUpdatesRootObjectDuplicateAndEscapedSpan(t *testing.T) {
	oldDoc := []byte(`{"dup":1,"dup":2}`)
	oldIdx := Scan(oldDoc)
	if !oldIdx.Valid() || !oldIdx.RootObject() || !oldIdx.Duplicate() {
		t.Fatalf("unexpected initial index flags: valid=%v rootObj=%v dup=%v", oldIdx.Valid(), oldIdx.RootObject(), oldIdx.Duplicate())
	}

	longEscaped := `"` + strings.Repeat(`a\"b`, 90) + `"`
	nextDoc := []byte(`[` + longEscaped + `]`)
	want := Scan(nextDoc)
	got := oldIdx.Splice([]Piece{{Data: nextDoc, At: 0}})

	if got.RootObject() != want.RootObject() {
		t.Fatalf("RootObject() = %v, want %v", got.RootObject(), want.RootObject())
	}
	if got.Duplicate() != want.Duplicate() {
		t.Fatalf("Duplicate() = %v, want %v", got.Duplicate(), want.Duplicate())
	}
	if !slices.Equal(got.starts, want.starts) || !slices.Equal(got.ends, want.ends) {
		t.Fatalf("spans mismatch:\n got %v %v\nwant %v %v", got.starts, got.ends, want.starts, want.ends)
	}
}
