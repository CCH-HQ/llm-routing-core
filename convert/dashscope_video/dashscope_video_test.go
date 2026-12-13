// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package dashscopevideo_test

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
)

const endpoint = "dashscope.video.generate"

func TestRoundTrip(t *testing.T) {
	cases := []struct{ model, body string }{
		{"wan2.2-t2v-plus", `{"input":{"prompt":"A kitten running in the moonlight","negative_prompt":"blurry"},"parameters":{"size":"1920*1080","duration":5,"prompt_extend":true,"watermark":false,"seed":12345}}`},
		{"wan2.5-i2v-preview", `{"input":{"prompt":"A cat running on the grass","img_url":"https://example.com/cat.png"},"parameters":{"resolution":"480P","duration":10,"audio":true}}`},
		{"wan2.7-r2v", `{"input":{"prompt":"character1 waves","media":[{"type":"reference_image","url":"https://example.com/a.png"},{"type":"reference_video","url":"https://example.com/b.mp4"}]},"parameters":{"resolution":"1080P","ratio":"9:16","duration":5}}`},
		{"wan2.2-kf2v-flash", `{"input":{"prompt":"a flower blooms","first_frame_url":"https://example.com/first.png","last_frame_url":"https://example.com/last.png"},"parameters":{"resolution":"720P"}}`},
		{"wan2.7-t2v", `{"input":{"prompt":"rain","media":[{"type":"driving_audio","url":"https://example.com/a.mp3"}]},"parameters":{"resolution":"720P","ratio":"16:9","duration":5}}`},
	}
	for _, tc := range cases {
		t.Run(tc.model, func(t *testing.T) {
			formattest.JSONEqual(t, tc.body, string(formattest.RoundTrip(t, endpoint, tc.model, tc.body)))
		})
	}
}

func TestCrossFormat(t *testing.T) {
	req, _ := formattest.Decode(t, "openai.video.generate", "sora-2", `{"prompt":"x","seconds":"8","size":"1280x720","input_reference":{"image_url":"https://example.com/f.png"}}`)
	wire, _ := formattest.MustEncode(t, endpoint, "wan3.0", "openai_video", req)
	formattest.JSONEqual(t, `{"input":{"prompt":"x","media":[{"type":"first_frame","url":"https://example.com/f.png"}]},"parameters":{"duration":8,"resolution":"720P","ratio":"16:9"}}`, string(wire.Body))

	veo, _ := formattest.Decode(t, "google.video.generate", "veo-3.1", `{"instances":[{"prompt":"y"}],"parameters":{"resolution":"1080p","aspectRatio":"9:16","generateAudio":true}}`)
	wire, warnings := formattest.MustEncode(t, endpoint, "wan2.2-t2v-plus", "google_video", veo)
	formattest.JSONEqual(t, `{"input":{"prompt":"y"},"parameters":{"size":"1080*1920","audio":true}}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "aspectRatio") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
	_, warnings = formattest.MustEncode(t, endpoint, "wan2.7-t2v", "google_video", veo)
	if !formattest.HasFeature(warnings, "generateAudio") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}

func TestKF2VVariantEndpoint(t *testing.T) {
	body := `{"input":{"prompt":"sunrise","first_frame_url":"https://example.com/first.png","last_frame_url":"https://example.com/last.png"},"parameters":{"resolution":"720P"}}`
	formattest.JSONEqual(t, body, string(formattest.RoundTrip(t, "dashscope.video.generate~kf2v", "custom-video-alias", body)))
}
