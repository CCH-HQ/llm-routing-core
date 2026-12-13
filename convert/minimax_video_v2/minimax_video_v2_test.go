// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package minimaxvideov2_test

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
)

const endpoint = "minimax.video.generate~v2"

func TestRoundTrip(t *testing.T) {
	cases := []string{
		`{"content":[{"type":"text","text":"a fox in snow"}],"resolution":"768P","duration":6,"ratio":"16:9","aigc_watermark":false}`,
		`{"content":[{"type":"text","text":"bloom"},{"type":"image_url","image_url":{"url":"https://example.com/f.png"},"role":"first_frame"},{"type":"image_url","image_url":{"url":"https://example.com/l.png"},"role":"last_frame"}],"resolution":"768P","duration":5}`,
		`{"content":[{"type":"text","text":"dance"},{"type":"image_url","image_url":{"url":"https://example.com/p.png"},"role":"reference_image"},{"type":"video_url","video_url":{"url":"https://example.com/m.mp4"},"role":"reference_video"},{"type":"audio_url","audio_url":{"url":"https://example.com/a.mp3"},"role":"reference_audio"}],"resolution":"2K","duration":8,"ratio":"9:16"}`,
	}
	for _, body := range cases {
		formattest.JSONEqual(t, body, string(formattest.RoundTrip(t, endpoint, "MiniMax-H3", body)))
	}
}

func TestCrossFormat(t *testing.T) {
	req, _ := formattest.Decode(t, "openai.video.generate", "sora-2", `{"prompt":"x","seconds":"12","size":"720x1280"}`)
	wire, warnings := formattest.MustEncode(t, endpoint, "MiniMax-H3", "openai_video", req)
	formattest.JSONEqual(t, `{"content":[{"type":"text","text":"x"}],"resolution":"768P","duration":12,"ratio":"9:16"}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "resolution") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
	veo, _ := formattest.Decode(t, "google.video.generate", "veo", `{"instances":[{"prompt":"y"}],"parameters":{"durationSeconds":8,"resolution":"1080p"}}`)
	_, warnings = formattest.MustEncode(t, endpoint, "MiniMax-H3", "google_video", veo)
	if !formattest.HasFeature(warnings, "ext.VideoGenerationOptions.resolutionTier") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}
