// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlevideo_test

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
)

func TestRoundTripGemini(t *testing.T) {
	body := `{"instances":[{"prompt":"A close up of two people staring at a cryptic drawing on a wall","image":{"bytesBase64Encoded":"aW1n","mimeType":"image/png"},"lastFrame":{"bytesBase64Encoded":"bGFzdA==","mimeType":"image/png"}}],"parameters":{"aspectRatio":"9:16","negativePrompt":"cartoon, drawing, low quality","personGeneration":"allow_adult","resolution":"1080p","durationSeconds":8,"sampleCount":1,"seed":42},"webhookConfig":{"uris":["https://client.example/hook"]}}`
	req, _ := formattest.Decode(t, "google.video.generate", "veo-3.1-generate-preview", body)
	v := req.Video
	o := v.Ext.VideoGenerationOptions
	if *o.NegativePrompt != "cartoon, drawing, low quality" || *o.PersonGeneration != "allow_adult" || string(*o.ResolutionTier) != "1080p" {
		t.Fatalf("options = %+v", o)
	}
	if v.Ext.ClientCallback == nil || v.Ext.ClientCallback.URL != "https://client.example/hook" || *v.Ext.ClientCallback.WireField != "webhookConfig.uris" {
		t.Fatalf("callback = %+v", v.Ext.ClientCallback)
	}
	if len(v.FrameImages) != 2 || v.Image != nil {
		t.Fatalf("frames = %+v", v.FrameImages)
	}
	wire, warnings := formattest.MustEncode(t, "google.video.generate", "veo-3.1-generate-preview", "google_video", req)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %+v", warnings)
	}
	formattest.JSONEqual(t, `{"instances":[{"prompt":"A close up of two people staring at a cryptic drawing on a wall","image":{"bytesBase64Encoded":"aW1n","mimeType":"image/png"},"lastFrame":{"bytesBase64Encoded":"bGFzdA==","mimeType":"image/png"}}],"parameters":{"aspectRatio":"9:16","negativePrompt":"cartoon, drawing, low quality","personGeneration":"allow_adult","resolution":"1080p","durationSeconds":8,"sampleCount":1,"seed":42}}`, string(wire.Body))
}

func TestRoundTripVertex(t *testing.T) {
	body := `{"instances":[{"prompt":"a cat reading a book"}],"parameters":{"aspectRatio":"16:9","sampleCount":2,"durationSeconds":"8","generateAudio":true,"storageUri":"gs://bucket/out/","compressionQuality":"optimized","enhancePrompt":true}}`
	req, _ := formattest.Decode(t, "google.video.generate~vertex", "veo-3.1-generate-001", body)
	if req.Video.GenerateAudio == nil || !*req.Video.GenerateAudio || req.Video.N != 2 {
		t.Fatalf("decoded = %+v", req.Video.VideoModelCallOptions)
	}
	wire, _ := formattest.MustEncode(t, "google.video.generate~vertex", "veo-3.1-generate-001", "google_video", req)
	formattest.JSONEqual(t, `{"instances":[{"prompt":"a cat reading a book"}],"parameters":{"aspectRatio":"16:9","sampleCount":2,"durationSeconds":8,"generateAudio":true,"storageUri":"gs://bucket/out/","compressionQuality":"optimized","enhancePrompt":true}}`, string(wire.Body))
}

func TestCrossFormatFromSora(t *testing.T) {
	req, _ := formattest.Decode(t, "openai.video.generate", "sora-2", `{"prompt":"a lighthouse","seconds":"12","size":"720x1280"}`)
	wire, warnings := formattest.MustEncode(t, "google.video.generate", "veo-3.1-fast-generate-preview", "openai_video", req)
	formattest.JSONEqual(t, `{"instances":[{"prompt":"a lighthouse"}],"parameters":{"sampleCount":1,"resolution":"720p","aspectRatio":"9:16"}}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "duration") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}
