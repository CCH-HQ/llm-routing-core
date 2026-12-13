// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googleinteractionsvideo_test

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const omniEndpoint = "google.video.generate~interactions"

func TestRoundTripOmni(t *testing.T) {
	body := `{"model":"gemini-omni-1.1-flash","input":[{"type":"image","mime_type":"image/png","data":"aW1n"},{"type":"text","text":"a paper boat on a rainy street"}],"response_format":{"type":"video","aspect_ratio":"9:16","resolution":"1080p","duration":"6s"},"generation_config":{"video_config":{"task":"image_to_video"}},"background":true}`
	req, _ := formattest.Decode(t, omniEndpoint, "gemini-omni-1.1-flash", body)
	if req.Video == nil || req.Video.Prompt == nil || *req.Video.Prompt != "a paper boat on a rainy street" || req.Video.Image == nil && len(req.Video.FrameImages) == 0 {
		t.Fatalf("decoded = %+v", req.Video)
	}
	wire, warnings := formattest.MustEncode(t, omniEndpoint, "gemini-omni-1.1-flash", "google_interactions_video", req)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
	formattest.JSONEqual(t, `{"input":[{"type":"image","mime_type":"image/png","data":"aW1n"},{"type":"text","text":"a paper boat on a rainy street"}],"response_format":{"type":"video","aspect_ratio":"9:16","resolution":"1080p","duration":"6s"},"generation_config":{"video_config":{"task":"image_to_video"}},"background":true}`, string(wire.Body))

	untasked := `{"model":"gemini-omni-1.1-flash","input":[{"type":"image","mime_type":"image/png","data":"aW1n"},{"type":"text","text":"a paper boat"}],"background":true}`
	req, _ = formattest.Decode(t, omniEndpoint, "gemini-omni-1.1-flash", untasked)
	wire, _ = formattest.MustEncode(t, omniEndpoint, "gemini-omni-1.1-flash", "google_interactions_video", req)
	if gjson.GetBytes(wire.Body, "generation_config").Exists() {
		t.Fatalf("a request without a task mode gets one: %s", wire.Body)
	}
}

func TestCrossFormatFromVeo(t *testing.T) {
	req, _ := formattest.Decode(t, "google.video.generate", "veo-3.1-generate-preview", `{"instances":[{"prompt":"a red kite","image":{"bytesBase64Encoded":"aW1n","mimeType":"image/png"}}],"parameters":{"aspectRatio":"16:9","durationSeconds":8}}`)
	wire, _ := formattest.MustEncode(t, omniEndpoint, "gemini-omni-1.1-flash", "google_video", req)
	out := gjson.ParseBytes(wire.Body)
	if out.Get("generation_config.video_config.task").String() != "image_to_video" || out.Get("input.0.type").String() != "image" || out.Get("response_format.duration").String() != "8s" || out.Get("response_format.aspect_ratio").String() != "16:9" {
		t.Fatalf("body = %s", wire.Body)
	}
}

func TestCrossFormatFromSora(t *testing.T) {
	req, _ := formattest.Decode(t, "openai.video.generate", "sora-2", `{"prompt":"a lighthouse","seconds":"12","size":"1024x1024"}`)
	wire, warnings := formattest.MustEncode(t, omniEndpoint, "gemini-omni-1.1-flash", "openai_video", req)
	out := gjson.ParseBytes(wire.Body)
	if out.Get("input").String() != "a lighthouse" || !out.Get("background").Bool() || out.Get("response_format.duration").String() != "12s" {
		t.Fatalf("body = %s", wire.Body)
	}
	if out.Get("response_format.aspect_ratio").Exists() || out.Get("generation_config").Exists() {
		t.Fatalf("body = %s", wire.Body)
	}
	if !formattest.HasFeature(warnings, "aspectRatio") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}

func TestPreviousInteraction(t *testing.T) {
	body := `{"model":"gemini-omni-1.1-flash","previous_interaction_id":"v1_prev","input":"Make the violin invisible.","background":true}`
	req, _ := formattest.Decode(t, omniEndpoint, "gemini-omni-1.1-flash", body)
	if req.Video.Ext == nil || req.Video.Ext.SessionFacts == nil || *req.Video.Ext.SessionFacts.PreviousResponseID != "v1_prev" || len(req.Video.ProviderOptions["google"]) != 0 {
		t.Fatalf("decoded = %+v", req.Video)
	}
	wire, _ := formattest.MustEncode(t, omniEndpoint, "gemini-omni-1.1-flash", "google_interactions_video", req)
	formattest.JSONEqual(t, `{"previous_interaction_id":"v1_prev","input":"Make the violin invisible.","response_format":{"type":"video"},"background":true}`, string(wire.Body))

	sora, _ := formattest.Decode(t, "openai.video.generate", "sora-2", `{"prompt":"night time"}`)
	if sora.Video.Ext == nil {
		sora.Video.Ext = &composite.RequestExt{}
	}
	sora.Video.Ext.SessionFacts = &ext.SessionFacts{PreviousResponseID: structure.Ptr("v1_prev")}
	wire, _ = formattest.MustEncode(t, omniEndpoint, "gemini-omni-1.1-flash", "openai_video", sora)
	if got := gjson.GetBytes(wire.Body, "previous_interaction_id").String(); got != "v1_prev" {
		t.Fatalf("body = %s", wire.Body)
	}
}

func TestRejectsEmptyRequest(t *testing.T) {
	req, _ := formattest.Decode(t, "openai.video.generate", "sora-2", `{"prompt":"x"}`)
	req.Video.Prompt = nil
	if _, _, err := formattest.Encode(t, omniEndpoint, "gemini-omni-1.1-flash", "openai_video", req); err == nil {
		t.Fatal("a request without a prompt or media encodes")
	}
}
