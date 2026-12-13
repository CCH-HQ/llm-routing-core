// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package xaivideo_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestRoundTrip(t *testing.T) {
	body := `{"prompt":"A cat playing with a ball","duration":6,"aspect_ratio":"16:9","resolution":"720p","generate_audio":true,"image":{"url":"https://example.com/cat.png"}}`
	req, _ := formattest.Decode(t, "xai.video.generate", "grok-imagine-video", body)
	if o := req.Video.Ext.VideoGenerationOptions; o == nil || string(*o.ResolutionTier) != "720p" {
		t.Fatalf("ext = %+v", req.Video.Ext)
	}
	formattest.JSONEqual(t, body, string(formattest.RoundTrip(t, "xai.video.generate", "grok-imagine-video", body)))
}

func TestCrossFormat(t *testing.T) {
	req, _ := formattest.Decode(t, "openai.video.generate", "sora-2", `{"prompt":"x","seconds":"8","size":"720x1280"}`)
	wire, _ := formattest.MustEncode(t, "xai.video.generate", "grok-imagine-video", "openai_video", req)
	formattest.JSONEqual(t, `{"prompt":"x","duration":8,"resolution":"720p","aspect_ratio":"9:16"}`, string(wire.Body))

	ark, _ := formattest.Decode(t, "ark.video.generate", "seedance", `{"content":[{"type":"text","text":"y"}],"frames":121,"service_tier":"flex"}`)
	wire, warnings := formattest.MustEncode(t, "xai.video.generate", "grok-imagine-video", "ark_video", ark)
	formattest.JSONEqual(t, `{"prompt":"y","duration":6}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "providerOptions.bytedance.serviceTier") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}

func TestDecodeAliases(t *testing.T) {
	for _, body := range []string{
		`{"prompt":"a teapot on a shelf","seconds":"8","input_reference":{"image_url":"https://example.com/teapot.png"}}`,
		`{"prompt":"a teapot on a shelf","duration":"8","image":{"image_url":"https://example.com/teapot.png"}}`,
		`{"prompt":"a teapot on a shelf","seconds":8,"image":{"url":"https://example.com/teapot.png"}}`,
	} {
		formattest.JSONEqual(t, `{"prompt":"a teapot on a shelf","duration":8,"image":{"url":"https://example.com/teapot.png"}}`,
			string(formattest.RoundTrip(t, "xai.video.generate", "grok-imagine-video", body)))
	}
}

func TestFileIDsAndOutputRoundTrip(t *testing.T) {
	for _, body := range []string{
		`{"prompt":"the lamp from <IMAGE_1> next to the book from <IMAGE_2>","image":{"file_id":"file_teapot"},"reference_images":[{"file_id":"file_lamp"},{"url":"https://example.com/book.png"}],"output":{"upload_url":"https://bucket.example.com/lamp.mp4"}}`,
		`{"prompt":"a lamp","image":{"url":"https://example.com/lamp.png"},"last_frame":{"file_id":"file_last"},"keyframes":[{"image":{"file_id":"file_mid"},"timestamp_s":2}]}`,
	} {
		formattest.JSONEqual(t, body, string(formattest.RoundTrip(t, "xai.video.generate", "grok-imagine-video-1.5", body)))
	}
	edit := `{"prompt":"make the lamp blue","video":{"file_id":"file_clip"}}`
	formattest.JSONEqual(t, edit, string(formattest.RoundTrip(t, "xai.video.generate", "grok-imagine-video", edit)))
}

func TestFileIDCannotCrossFormats(t *testing.T) {
	req, _ := formattest.Decode(t, "xai.video.generate", "grok-imagine-video", `{"prompt":"a teapot","image":{"file_id":"file_teapot"}}`)
	_, _, err := formattest.Encode(t, "kling.video.generate~image2video", "kling-v2-1", "xai_video", req)
	var unsupported *structure.UnsupportedError
	if !errors.As(err, &unsupported) || unsupported.Field != "image.file_id" {
		t.Fatalf("err = %v, want an UnsupportedError on image.file_id", err)
	}
}

func TestUserIsNotWrittenOnExtensions(t *testing.T) {

	req, _ := formattest.Decode(t, "xai.video.generate", "grok-imagine-video", `{"prompt":"the lamp flickers","video":{"url":"https://example.com/lamp.mp4"},"duration":6}`)
	req.Video.ProviderOptions["xai"] = json.RawMessage(`{"mode":"extend-video","videoUrl":"https://example.com/lamp.mp4","user":"reader-7"}`)
	wire, _ := formattest.MustEncode(t, "xai.video.generate", "grok-imagine-video", "xai_video", req)
	formattest.JSONEqual(t, `{"prompt":"the lamp flickers","video":{"url":"https://example.com/lamp.mp4"},"duration":6}`, string(wire.Body))

	req.Video.ProviderOptions["xai"] = json.RawMessage(`{"mode":"edit-video","videoUrl":"https://example.com/lamp.mp4","user":"reader-7"}`)
	req.Video.Duration = nil
	wire, _ = formattest.MustEncode(t, "xai.video.generate", "grok-imagine-video", "xai_video", req)
	formattest.JSONEqual(t, `{"prompt":"the lamp flickers","video":{"url":"https://example.com/lamp.mp4"},"user":"reader-7"}`, string(wire.Body))
}

func TestReferenceAudioWithoutMediaType(t *testing.T) {
	body := `{"prompt":"a narrator reads from a book","reference_audios":[{"url":"https://example.com/voice"},{"url":"https://example.com/narrator.wav"}]}`
	req, _ := formattest.Decode(t, "xai.video.generate", "grok-imagine-video-1.5", body)
	if got := []string{*req.Video.InputReferences[0].MediaType, *req.Video.InputReferences[1].MediaType}; got[0] != "audio/*" || got[1] != "audio/wav" {
		t.Fatalf("media types = %v", got)
	}
	formattest.JSONEqual(t, body, string(formattest.RoundTrip(t, "xai.video.generate", "grok-imagine-video-1.5", body)))
}
