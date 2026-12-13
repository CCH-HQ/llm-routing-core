// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package minimaxvideo_test

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
)

const endpoint = "minimax.video.generate"

func TestRoundTrip(t *testing.T) {
	cases := []string{
		`{"prompt":"A man picks up a book [Pedestal up], then reads [Static shot].","duration":6,"resolution":"1080P"}`,
		`{"prompt":"A mouse runs toward the camera, smiling and blinking.","first_frame_image":"https://cdn.hailuoai.com/prod/frame.jpeg","duration":6,"resolution":"1080P","prompt_optimizer":false,"fast_pretreatment":true}`,
		`{"prompt":"A little girl grow up.","first_frame_image":"https://filecdn.minimax.chat/public/first.jpeg","last_frame_image":"https://filecdn.minimax.chat/public/last.jpeg","duration":6,"resolution":"1080P","aigc_watermark":true}`,
		`{"prompt":"subject","subject_reference":[{"type":"character","image":["https://example.com/face.png"]}]}`,
	}
	for _, body := range cases {
		formattest.JSONEqual(t, body, string(formattest.RoundTrip(t, endpoint, "MiniMax-Hailuo-02", body)))
	}
}

func TestCrossFormat(t *testing.T) {
	req, _ := formattest.Decode(t, "openai.video.generate", "sora-2", `{"prompt":"x","seconds":"8","size":"720x1280"}`)
	wire, warnings := formattest.MustEncode(t, endpoint, "MiniMax-Hailuo-02", "openai_video", req)
	formattest.JSONEqual(t, `{"prompt":"x","duration":6,"resolution":"720P"}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "duration") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
	veo, _ := formattest.Decode(t, "google.video.generate", "veo", `{"instances":[{"prompt":"y"}],"parameters":{"durationSeconds":6,"resolution":"1080p","aspectRatio":"16:9"}}`)
	wire, warnings = formattest.MustEncode(t, endpoint, "MiniMax-Hailuo-02", "google_video", veo)
	formattest.JSONEqual(t, `{"prompt":"y","duration":6,"resolution":"1080P"}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "aspectRatio") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}
