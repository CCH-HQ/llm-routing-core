// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import "testing"

func TestSVGAndGIFMediaTypeExtensionMapping(t *testing.T) {
	t.Parallel()
	if got := MediaTypeToExtension("image/svg+xml"); got != "svg" {
		t.Fatalf("MediaTypeToExtension(image/svg+xml) = %q, want svg", got)
	}
	if got := MediaTypeToExtension("image/svg+xml; charset=utf-8"); got != "svg" {
		t.Fatalf("MediaTypeToExtension(image/svg+xml; charset=utf-8) = %q, want svg", got)
	}
	if got := MediaTypeToExtension("image/gif"); got != "gif" {
		t.Fatalf("MediaTypeToExtension(image/gif) = %q, want gif", got)
	}
	if got := ExtensionToMediaType(".svg"); got != "image/svg+xml" {
		t.Fatalf("ExtensionToMediaType(.svg) = %q, want image/svg+xml", got)
	}
	if got := ExtensionToMediaType(".gif"); got != "image/gif" {
		t.Fatalf("ExtensionToMediaType(.gif) = %q, want image/gif", got)
	}
}
