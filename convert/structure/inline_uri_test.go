// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"errors"
	"strings"
	"testing"
)

func TestParseInlineURI(t *testing.T) {
	const png = "iVBORw0KGgo="
	const pdf = "JVBERi0xLjQ="
	for _, tc := range []struct {
		name, uri, declaration, family, mimeType, data string
	}{
		{"URI type", "data:image/png;base64," + png, "", "", "image/png", png},
		{"leading whitespace", " \t\u2003DATA:image/png;base64," + png, "", "", "image/png", png},
		{"concrete declaration", "data:application/octet-stream;base64,QUJDRA==", "application/pdf", "", "application/pdf", "QUJDRA=="},
		{"sniff PNG", "DATA:application/octet-stream;BASE64," + png, "", "", "image/png", png},
		{"sniff PDF", "data:;base64," + pdf, "", "", "application/pdf", pdf},
		{"alias and MIME params", "data:IMAGE/JPG;base64,QUJDRA==", "image/jpeg; quality=80", "image", "image/jpeg", "QUJDRA=="},
		{"URL-safe unpadded", "data:image/png;base64,_w", "", "image", "image/png", "/w=="},
		{"no text guess", "data:;base64,QUJDRA==", "", "", "application/octet-stream", "QUJDRA=="},
		{"remote unchanged", "https://example.invalid/path?value=data:;base64,ABC", "", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mt, data, inline, err := ParseInlineURI(tc.uri, tc.declaration, tc.family, "field")
			if err != nil || inline != (tc.mimeType != "") || mt != tc.mimeType || data != tc.data {
				t.Fatalf("media %q payload %q inline %v error %v", mt, data, inline, err)
			}
		})
	}
	for _, tc := range []struct{ uri, declaration, family string }{
		{"data:application/pdf;base64,%fake%", "", ""},
		{"data:application/pdf,JVBERi0xLjQ=", "", ""},
		{"data:image;base64," + png, "", "image"},
		{"data:image/png;base64," + png, "application/pdf", ""},
		{"data:image/png;base64,", "", ""},
		{"data:application/pdf;base64," + pdf, "", "image"},
		{"data:image/png;base64,/x==", "", "image"},
	} {
		_, _, inline, err := ParseInlineURI(tc.uri, tc.declaration, tc.family, "typed.file")
		var unsupported *UnsupportedError
		if !inline || !errors.As(err, &unsupported) || unsupported.Field != "typed.file" || strings.Contains(err.Error(), tc.uri) {
			t.Errorf("wanted redacted error for an invalid URI, got inline=%v error=%v", inline, err)
		}
	}
}

func TestInlineURIHeaderLimit(t *testing.T) {
	const left = "data:application/pdf;comment="
	const right = ";base64,"
	header := left + strings.Repeat("a", MaxInlineURIHeaderBytes-len(left)-len(right)) + right
	for _, tc := range []struct {
		name, header string
		valid        bool
	}{
		{"at limit", header, true},
		{"beyond limit", left + "a" + header[len(left):], false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uri := strings.Repeat(" ", 2048) + tc.header + "JVBERi0xLjQ="
			mt, _, inline, err := ParseInlineURI(uri, "", "", "file_url")
			if !inline || (err == nil) != tc.valid || (tc.valid && mt != "application/pdf") {
				t.Fatalf("type=%q inline=%v err=%v", mt, inline, err)
			}
		})
	}
}

func TestNativeDataURIKeepsPayload(t *testing.T) {
	for _, data := range []string{"_w", "/x==", "", "abc%3D"} {
		mt, got, ok := SplitNativeDataURI("  DATA:image/jpeg;name=test;base64," + data)
		if !ok || mt != "image/jpeg" || got != data {
			t.Fatalf("native URI parsed as %q %q %v: want image/jpeg %q", mt, got, ok, data)
		}
	}
}

func TestRecoverStoredInlineURIUsesMediaEvidence(t *testing.T) {
	const png = "iVBORw0KGgo="
	for _, uri := range []string{
		"data:image/png;base64," + png,
		"data:application/octet-stream;base64," + png,
	} {
		mt, data, ok := RecoverStoredInlineURI(uri, "application/pdf")
		if !ok || mt != "image/png" || data != png {
			t.Fatalf("stored media recovered as %q %q %v", mt, data, ok)
		}
	}
}

func TestGoogleFileURI(t *testing.T) {
	for _, tc := range []struct {
		uri        string
		files, gcs bool
	}{
		{"files/name", true, false},
		{"https://generativelanguage.googleapis.com/v1beta/files/name?alt=media", true, false},
		{"https://GenerativeLanguage.GoogleApis.Com/v1/files/name", true, false},
		{"https://edge.generativelanguage.googleapis.com/v1beta/files/name", true, false},
		{"https://proxy.example.invalid/generativelanguage.googleapis.com/v1beta/files/name?signature=a%2Fb", true, false},
		{"GS://bucket/x", false, true},
		{"https://assets.example.invalid/files/name?redirect=https://generativelanguage.googleapis.com/v1/files/name", false, false},
		{"https://assets.example.invalid/files/name#https://generativelanguage.googleapis.com/v1/files/name", false, false},
		{"https://generativelanguage.googleapis.com.assets.example.invalid/v1/files/name", false, false},
		{"https://generativelanguage.googleapis.com/v1beta/models", false, false},
	} {
		if files, gcs := GoogleFileURI(tc.uri); files != tc.files || gcs != tc.gcs {
			t.Errorf("%s: files=%v gcs=%v", tc.uri, files, gcs)
		}
	}
}
