// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"net/url"
	"strings"
	"testing"
)

// FuzzRepairPath handles fuzz repair path.
func FuzzRepairPath(f *testing.F) {
	for _, path := range []string{
		"/v1/v1/messages", "/responses", "/v1/v1beta/models/gemini-2.5-pro:generateContent",
		"//v1/messages", "/api/v1/chat/completions", "/v1/chat/completions/chat/completions",
		"/v1/message", "/V1/Messages", "/v1/threads/t/messages", "/v1/files/..%2f..%2fetc",
		"/v1/../v1/messages", "/v1/%2e%2e/messages", "/%zz/v1/messages", "", "/", "///", "/v1",
		"/v1/v2/v1beta/v4/x", "/v1/messages/", "/v1/chat/completions",
	} {
		for _, method := range []string{"POST", "GET", "DELETE"} {
			f.Add(method, path)
		}
	}
	f.Fuzz(func(t *testing.T, method, path string) {
		got, ok := RepairPath(method, path)
		if !ok {
			if got.Path != "" || got.Fixes != nil {
				t.Fatalf("RepairPath(%q, %q) = %+v without a repair", method, path, got)
			}
			return
		}
		if len(got.Fixes) == 0 {
			t.Fatalf("RepairPath(%q, %q) = %q with no fix named", method, path, got.Path)
		}

		if !InboundPathKnown(method, got.Path) {
			t.Fatalf("RepairPath(%q, %q) = %q, not an inbound catalog path", method, path, got.Path)
		}
		if !strings.HasPrefix(got.Path, "/") || strings.Contains(got.Path, "//") || strings.HasSuffix(got.Path, "/") {
			t.Fatalf("RepairPath(%q, %q) = %q, not a clean path", method, path, got.Path)
		}
		if again, ok := RepairPath(method, got.Path); ok {
			t.Fatalf("RepairPath(%q, %q) = %q, repaired again to %q", method, path, got.Path, again.Path)
		}

		if len(path) > maxRepairPathBytes {
			t.Fatalf("RepairPath repaired a %d-byte path", len(path))
		}
		segments := 0
		for seg := range strings.SplitSeq(path, "/") {
			if seg == "" {
				continue
			}
			segments++
			decoded, err := url.PathUnescape(seg)
			if err != nil || decoded == "." || decoded == ".." {
				t.Fatalf("RepairPath(%q, %q) = %q, repaired a path with segment %q", method, path, got.Path, seg)
			}
		}
		if segments > maxRepairSegments {
			t.Fatalf("RepairPath repaired a path of %d segments", segments)
		}

		clean := "/" + strings.Join(strings.FieldsFunc(path, func(r rune) bool { return r == '/' }), "/")
		if pathTemplates().any.claims(clean) && got.Path != clean {
			t.Fatalf("RepairPath(%q, %q) = %q, rewrote the catalog path %q", method, path, got.Path, clean)
		}
		if InboundPathKnown(method, path) {
			t.Fatalf("RepairPath(%q, %q) = %q, rewrote an inbound catalog path", method, path, got.Path)
		}
	})
}
