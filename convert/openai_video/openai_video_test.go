// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaivideo_test

import (
	"encoding/base64"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const endpoint = "openai.video.generate"

func TestRoundTripJSON(t *testing.T) {
	body := `{"prompt":"A calico cat playing a piano on stage","seconds":"8","size":"1024x1792","input_reference":{"image_url":"https://example.com/first.png"}}`
	formattest.JSONEqual(t, body, string(formattest.RoundTrip(t, endpoint, "sora-2", body)))

	byID := `{"prompt":"x","input_reference":{"file_id":"file-abc"}}`
	formattest.JSONEqual(t, byID, string(formattest.RoundTrip(t, endpoint, "sora-2", byID)))

	withChars := `{"prompt":"x","characters":[{"id":"char_1"},{"id":"char_2"}]}`
	formattest.JSONEqual(t, withChars, string(formattest.RoundTrip(t, endpoint, "sora-2", withChars)))
}

func TestDecodeMultipart(t *testing.T) {
	form := &structure.Form{}
	form.Add("model", "sora-2")
	form.Add("prompt", "A calico cat playing a piano on stage")
	form.Add("seconds", "4")
	form.Add("size", "1280x720")
	form.AddFile("input_reference", structure.FormFile{Filename: "frame.png", MediaType: "image/png", Data: []byte("png-bytes")})
	req, warnings := formattest.DecodeWire(t, endpoint, "sora-2", &structure.Wire{Form: form})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %+v", warnings)
	}
	v := req.Video
	if *v.Prompt != "A calico cat playing a piano on stage" || string(*v.Duration) != "4" || *v.Resolution != "1280x720" {
		t.Fatalf("decoded = %+v", v.VideoModelCallOptions)
	}
	if v.Image == nil || v.Image.Data != base64.StdEncoding.EncodeToString([]byte("png-bytes")) || *v.Image.MediaType != "image/png" {
		t.Fatalf("image = %+v", v.Image)
	}
	wire, _ := formattest.MustEncode(t, endpoint, "sora-2", "openai_video", req)
	formattest.JSONEqual(t, `{"prompt":"A calico cat playing a piano on stage","seconds":"4","size":"1280x720","input_reference":{"image_url":"data:image/png;base64,cG5nLWJ5dGVz"}}`, string(wire.Body))

	byURL := &structure.Form{}
	byURL.Add("prompt", "x")
	byURL.Add("input_reference[image_url]", "https://example.com/a.jpg")
	req, _ = formattest.DecodeWire(t, endpoint, "sora-2", &structure.Wire{Form: byURL})
	if req.Video.Image == nil || *req.Video.Image.URL != "https://example.com/a.jpg" {
		t.Fatalf("image = %+v", req.Video.Image)
	}
}

func TestUnsupportedDurationAndSize(t *testing.T) {
	req, _ := formattest.Decode(t, "xai.video.generate", "grok-imagine-video", `{"prompt":"x","duration":5,"resolution":"480p","aspect_ratio":"16:9"}`)
	wire, warnings := formattest.MustEncode(t, endpoint, "sora-2", "xai_video", req)
	formattest.JSONEqual(t, `{"prompt":"x"}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "duration") || !formattest.HasFeature(warnings, "resolution") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}
