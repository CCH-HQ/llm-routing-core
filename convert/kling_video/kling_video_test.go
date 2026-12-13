// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package klingvideo_test

import (
	"errors"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	text  = "kling.video.generate"
	image = "kling.video.generate~image2video"
)

func TestRoundTrip(t *testing.T) {
	t2v := `{"prompt":"A cat walks on the beach","negative_prompt":"blurry","cfg_scale":0.5,"mode":"pro","aspect_ratio":"9:16","duration":"10","sound":"on","camera_control":{"type":"simple","config":{"zoom":5}},"watermark_info":{"enabled":false}}`
	formattest.JSONEqual(t, t2v, string(formattest.RoundTrip(t, text, "kling-v2-6", t2v)))

	i2v := `{"prompt":"the flower blooms","image":"https://example.com/first.png","image_tail":"https://example.com/last.png","mode":"std","duration":"5","static_mask":"https://example.com/mask.png"}`
	formattest.JSONEqual(t, i2v, string(formattest.RoundTrip(t, image, "kling-v2-1", i2v)))

	req, _ := formattest.Decode(t, image, "kling-v2-1", `{"image":"aGVsbG8=","callback_url":"https://client.example/cb"}`)
	if req.Video.Image == nil || req.Video.Image.Data != "aGVsbG8=" || req.Video.Ext.ClientCallback.URL != "https://client.example/cb" {
		t.Fatalf("decoded = %+v %+v", req.Video.Image, req.Video.Ext)
	}
}

func TestEndpointShape(t *testing.T) {
	withImage, _ := formattest.Decode(t, "openai.video.generate", "sora-2", `{"prompt":"x","input_reference":{"image_url":"https://example.com/f.png"}}`)
	_, _, err := formattest.Encode(t, text, "kling-v2-6", "openai_video", withImage)
	var unsupported *structure.UnsupportedError
	if !errors.As(err, &unsupported) || unsupported.Field != "image" {
		t.Fatalf("err = %v", err)
	}
	textOnly, _ := formattest.Decode(t, "openai.video.generate", "sora-2", `{"prompt":"x"}`)
	if _, _, err := formattest.Encode(t, image, "kling-v2-6", "openai_video", textOnly); !errors.As(err, &unsupported) {
		t.Fatalf("err = %v", err)
	}
}

func TestCrossFormat(t *testing.T) {
	req, _ := formattest.Decode(t, "openai.video.generate", "sora-2", `{"prompt":"x","seconds":"8","size":"1024x1792"}`)
	wire, warnings := formattest.MustEncode(t, text, "kling-v2-6", "openai_video", req)
	formattest.JSONEqual(t, `{"prompt":"x","mode":"pro","aspect_ratio":"9:16"}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "duration") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
	veo, _ := formattest.Decode(t, "google.video.generate", "veo", `{"instances":[{"prompt":"y"}],"parameters":{"durationSeconds":"4","resolution":"720p","seed":3}}`)
	wire, warnings = formattest.MustEncode(t, text, "kling-v2-6", "google_video", veo)
	formattest.JSONEqual(t, `{"prompt":"y","mode":"std"}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "duration") || !formattest.HasFeature(warnings, "seed") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}
