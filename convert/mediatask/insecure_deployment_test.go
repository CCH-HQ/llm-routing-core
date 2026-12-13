// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func TestGeminiVideoDownloadAcceptsHTTPWhenPlainHTTPAllowed(t *testing.T) {
	plain := "http://192.0.2.38:8080/files/v.mp4"
	b := Bound{UpstreamTaskID: "task", UpstreamModel: "model"}
	SetPlainHTTPAllowed(nil)
	t.Cleanup(func() { SetPlainHTTPAllowed(nil) })

	for _, key := range []string{"google.video.generate~interactions", "google.video.generate"} {
		c := lookup(t, key)
		if _, err := c.ResolveContent(b, 0, ext.MediaAsset{UpstreamURL: &plain}); err == nil {
			t.Fatalf("%s switch off: plain http address must be rejected", key)
		}
	}

	SetPlainHTTPAllowed(func() bool { return true })
	for _, key := range []string{"google.video.generate~interactions", "google.video.generate"} {
		c := lookup(t, key)
		call, err := c.ResolveContent(b, 0, ext.MediaAsset{UpstreamURL: &plain})
		if err != nil || call.URL != plain || call.Authorize {
			t.Fatalf("%s switch on: call=%+v err=%v", key, call, err)
		}
	}
}
