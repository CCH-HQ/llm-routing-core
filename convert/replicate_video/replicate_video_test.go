// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package replicatevideo_test

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
)

const endpoint = "replicate.video.generate"

func TestRoundTrip(t *testing.T) {
	body := `{"version":"wavespeedai/wan-2.1-i2v-480p","input":{"prompt":"a cat","image":"https://example.com/cat.png","aspect_ratio":"16:9","duration":5,"fps":16,"seed":3,"fast_mode":"Balanced","sample_steps":30},"webhook":"https://client.example/hook","webhook_events_filter":["completed"]}`
	req, _ := formattest.Decode(t, endpoint, "wavespeedai/wan-2.1-i2v-480p", body)
	if cb := req.Video.Ext.ClientCallback; cb == nil || cb.URL != "https://client.example/hook" || *cb.WireField != "webhook" {
		t.Fatalf("callback = %+v", req.Video.Ext)
	}
	wire, _ := formattest.MustEncode(t, endpoint, "wavespeedai/wan-2.1-i2v-480p", "replicate_video", req)
	formattest.JSONEqual(t, `{"input":{"prompt":"a cat","image":"https://example.com/cat.png","aspect_ratio":"16:9","duration":5,"fps":16,"seed":3,"fast_mode":"Balanced","sample_steps":30}}`, string(wire.Body))
}

func TestCrossFormat(t *testing.T) {
	req, _ := formattest.Decode(t, "google.video.generate", "veo", `{"instances":[{"prompt":"y","image":{"gcsUri":"gs://b/f.png","mimeType":"image/png"},"lastFrame":{"gcsUri":"gs://b/l.png","mimeType":"image/png"}}],"parameters":{"durationSeconds":6,"resolution":"720p","aspectRatio":"9:16"}}`)
	wire, warnings := formattest.MustEncode(t, endpoint, "m", "google_video", req)
	formattest.JSONEqual(t, `{"input":{"prompt":"y","image":"gs://b/f.png","aspect_ratio":"9:16","size":"720x1280","duration":6}}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "frameImages.last_frame") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}
