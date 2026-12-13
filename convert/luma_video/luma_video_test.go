// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package lumavideo_test

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
)

const endpoint = "luma.video.generate"

func TestRoundTrip(t *testing.T) {
	body := `{"prompt":"A serene lake surrounded by mountains at sunset","aspect_ratio":"16:9","resolution":"1080p","duration":"5s","loop":true,"keyframes":{"frame0":{"type":"image","url":"https://example.com/image.jpg"},"frame1":{"type":"generation","id":"123e4567-e89b-12d3-a456-426614174000"}},"callback_url":"https://example.com/callback"}`
	req, _ := formattest.Decode(t, endpoint, "ray-2", body)
	if req.Video.Image == nil || string(*req.Video.Duration) != "5" || req.Video.Ext.ClientCallback == nil {
		t.Fatalf("decoded = %+v", req.Video)
	}
	wire, _ := formattest.MustEncode(t, endpoint, "ray-2", "luma_video", req)
	formattest.JSONEqual(t, `{"prompt":"A serene lake surrounded by mountains at sunset","aspect_ratio":"16:9","resolution":"1080p","duration":"5s","loop":true,"keyframes":{"frame0":{"type":"image","url":"https://example.com/image.jpg"},"frame1":{"type":"generation","id":"123e4567-e89b-12d3-a456-426614174000"}}}`, string(wire.Body))
}

func TestCrossFormat(t *testing.T) {
	req, _ := formattest.Decode(t, "openai.video.generate", "sora-2", `{"prompt":"x","seconds":"8","size":"1280x720","input_reference":{"image_url":"data:image/png;base64,aW1n"}}`)
	wire, warnings := formattest.MustEncode(t, endpoint, "ray-2", "openai_video", req)
	formattest.JSONEqual(t, `{"prompt":"x","aspect_ratio":"16:9","resolution":"720p"}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "duration") || !formattest.HasFeature(warnings, "image") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
	ark, _ := formattest.Decode(t, "ark.video.generate", "seedance", `{"content":[{"type":"text","text":"y"}],"duration":5,"resolution":"480p"}`)
	wire, warnings = formattest.MustEncode(t, endpoint, "ray-2", "ark_video", ark)
	formattest.JSONEqual(t, `{"prompt":"y","duration":"5s"}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "ext.VideoGenerationOptions.resolutionTier") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}
