// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"encoding/base64"
	"testing"

	"pgregory.net/rapid"
)

func TestPropertyCanonicalBase64IsOneSpellingPerBytes(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		raw := rapid.SliceOfN(rapid.Byte(), 1, 96).Draw(rt, "bytes")
		want := base64.StdEncoding.EncodeToString(raw)
		for name, enc := range map[string]*base64.Encoding{
			"std": base64.StdEncoding, "std unpadded": base64.RawStdEncoding,
			"url": base64.URLEncoding, "url unpadded": base64.RawURLEncoding,
		} {
			spelled := enc.EncodeToString(raw)
			got, ok := CanonicalBase64(spelled)
			if !ok || got != want {
				rt.Fatalf("%s spelling %q: CanonicalBase64 = %q, %v; want %q", name, spelled, got, ok, want)
			}
			if std := StdBase64(spelled); std != want {
				rt.Fatalf("%s spelling %q: StdBase64 = %q, want %q", name, spelled, std, want)
			}
		}
	})
}

func TestCanonicalBase64LeavesOtherTextAlone(t *testing.T) {
	for _, s := range []string{
		"",
		"=",
		"==",
		"teapot lamp",
		"sig.thought:1",
		"lamp!",
		"sig-1",
		"teapot-and-lamp-bk",
		"sig-thought",
		"ab=c",
		"abc==",
		"QQ=",
		"QUJD=",
		"QQ===",
	} {
		if got, ok := CanonicalBase64(s); ok || got != s {
			t.Errorf("CanonicalBase64(%q) = %q, %v; want the text itself and false", s, got, ok)
		}
	}

	std := "+//+v/r7/P0="
	if got, ok := CanonicalBase64(std); !ok || got != std {
		t.Fatalf("CanonicalBase64(%q) = %q, %v", std, got, ok)
	}
	if allocs := testing.AllocsPerRun(20, func() { _, _ = CanonicalBase64(std) }); allocs != 0 {
		t.Fatalf("a standard spelling allocated %v times", allocs)
	}
}
