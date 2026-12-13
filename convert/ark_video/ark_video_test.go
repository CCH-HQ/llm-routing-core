// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package arkvideo_test

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
)

const endpoint = "ark.video.generate"

func TestRoundTrip(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"text", `{"content":[{"type":"text","text":"一只小猫在草地上奔跑"}],"ratio":"16:9","duration":5,"resolution":"1080p","watermark":false,"seed":11,"camera_fixed":false,"generate_audio":true,"service_tier":"flex"}`, ""},
		{"frames", `{"content":[{"type":"text","text":"花开"},{"type":"image_url","image_url":{"url":"https://example.com/first.png"},"role":"first_frame"},{"type":"image_url","image_url":{"url":"https://example.com/last.png"},"role":"last_frame"}],"frames":121,"resolution":"720p","return_last_frame":true}`, ""},
		{"references", `{"content":[{"type":"text","text":"[图1] 的人物在 [视频1] 的场景里跳舞"},{"type":"image_url","image_url":{"url":"https://example.com/p.png"},"role":"reference_image"},{"type":"video_url","video_url":{"url":"https://example.com/s.mp4"},"role":"reference_video"},{"type":"audio_url","audio_url":{"url":"https://example.com/m.mp3"},"role":"reference_audio"}],"ratio":"adaptive"}`, ""},
		{"i2v", `{"content":[{"type":"text","text":"风吹麦浪"},{"type":"image_url","image_url":{"url":"https://example.com/f.jpg"}}],"callback_url":"https://client.example/cb"}`,
			`{"content":[{"type":"text","text":"风吹麦浪"},{"type":"image_url","image_url":{"url":"https://example.com/f.jpg"}}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := tc.want
			if want == "" {
				want = tc.body
			}
			formattest.JSONEqual(t, want, string(formattest.RoundTrip(t, endpoint, "doubao-seedance-1-0-pro-250528", tc.body)))
		})
	}
	req, _ := formattest.Decode(t, endpoint, "seedance", `{"content":[{"type":"text","text":"x"}],"callback_url":"https://client.example/cb"}`)
	if cb := req.Video.Ext.ClientCallback; cb == nil || cb.URL != "https://client.example/cb" || *cb.WireField != "callback_url" {
		t.Fatalf("callback = %+v", req.Video.Ext)
	}
}

func TestCrossFormat(t *testing.T) {
	req, _ := formattest.Decode(t, "openai.video.generate", "sora-2", `{"prompt":"x","seconds":"8","size":"1792x1024","input_reference":{"image_url":"https://example.com/f.png"}}`)
	wire, _ := formattest.MustEncode(t, endpoint, "seedance", "openai_video", req)
	formattest.JSONEqual(t, `{"content":[{"type":"text","text":"x"},{"type":"image_url","image_url":{"url":"https://example.com/f.png"}}],"duration":8,"resolution":"1080p","ratio":"16:9"}`, string(wire.Body))

	veo, _ := formattest.Decode(t, "google.video.generate", "veo", `{"instances":[{"prompt":"y"}],"parameters":{"resolution":"720p","aspectRatio":"9:16","durationSeconds":6,"negativePrompt":"blur"}}`)
	wire, warnings := formattest.MustEncode(t, endpoint, "seedance", "google_video", veo)
	formattest.JSONEqual(t, `{"content":[{"type":"text","text":"y"}],"ratio":"9:16","duration":6,"resolution":"720p"}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "ext.VideoGenerationOptions.negativePrompt") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}
