// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var (
	minimaxV1Keys = []string{"prompt", "prompt_optimizer", "fast_pretreatment", "duration", "resolution", "first_frame_image", "last_frame_image", "subject_reference", "aigc_watermark"}
	minimaxV2Keys = []string{"content", "duration", "resolution", "ratio", "aigc_watermark"}
)

func pbtBodyKeys(rt *rapid.T, body []byte) []string {
	var keys []string
	root := gjson.ParseBytes(body)
	if !root.IsObject() {
		rt.Fatalf("the encoded body is not a JSON object: %s", body)
	}
	root.ForEach(func(k, _ gjson.Result) bool {
		keys = append(keys, k.String())
		return true
	})
	return keys
}

func pbtWarned(warnings []structure.Warning, features ...string) bool {
	return slices.ContainsFunc(warnings, func(w structure.Warning) bool { return w.Type == "unsupported" && slices.Contains(features, w.Feature) })
}

func TestPropertyVideoMiniMaxV2ToV1(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		prompt := pbtText(rt, "prompt")
		content := []any{map[string]any{"type": "text", "text": prompt}}
		mode := rapid.SampledFrom([]string{"text", "first", "first_last", "references"}).Draw(rt, "mode")
		switch mode {
		case "first", "first_last":
			content = append(content, map[string]any{"type": "image_url", "image_url": map[string]string{"url": "https://cdn.example.test/teapot.png"}, "role": "first_frame"})
			if mode == "first_last" {
				content = append(content, map[string]any{"type": "image_url", "image_url": map[string]string{"url": "https://cdn.example.test/lamp.png"}, "role": "last_frame"})
			}
		case "references":
			content = append(content,
				map[string]any{"type": "image_url", "image_url": map[string]string{"url": "https://cdn.example.test/book.png"}, "role": "reference_image"},
				map[string]any{"type": "audio_url", "audio_url": map[string]string{"url": "https://cdn.example.test/rain.mp3"}, "role": "reference_audio"})
		}
		duration := rapid.IntRange(4, 15).Draw(rt, "duration")
		resolution := rapid.SampledFrom([]string{"480P", "768P", "2K"}).Draw(rt, "resolution")
		body := map[string]any{"model": "MiniMax-H3", "content": content, "duration": duration, "resolution": resolution}
		if rapid.Bool().Draw(rt, "withRatio") {
			body["ratio"] = rapid.SampledFrom([]string{"21:9", "16:9", "4:3", "1:1", "3:4", "9:16"}).Draw(rt, "ratio")
		}
		if rapid.Bool().Draw(rt, "withWatermark") {
			body["aigc_watermark"] = rapid.Bool().Draw(rt, "watermark")
		}
		raw, _ := json.Marshal(body)
		req, _, err := pbtCodec(rt, "minimax_video_v2").DecodeRequest(structure.Call{Model: "MiniMax-H3", Endpoint: "minimax.video.generate~v2", ClientCodec: "minimax_video_v2"}, pbtWire(raw))
		if err != nil {
			rt.Fatalf("decode the second-generation request: %v", err)
		}
		wire, warnings, err := pbtCodec(rt, "minimax_video").EncodeRequest(structure.Call{Model: "MiniMax-Hailuo-02", Endpoint: "minimax.video.generate", ClientCodec: "minimax_video_v2"}, req)
		if err != nil {
			rt.Fatalf("encode the first-generation request: %v", err)
		}
		out := gjson.ParseBytes(wire.Body)
		for _, key := range pbtBodyKeys(rt, wire.Body) {
			if !slices.Contains(minimaxV1Keys, key) {
				rt.Fatalf("the first-generation body carries %q, which is not a first-generation field: %s", key, wire.Body)
			}
		}
		if out.Get("prompt").String() != prompt {
			rt.Fatalf("prompt = %q, want %q", out.Get("prompt").String(), prompt)
		}
		if got := out.Get("duration").Int(); got != 6 && got != 10 {
			rt.Fatalf("duration = %s, want 6 or 10: %s", out.Get("duration").Raw, wire.Body)
		}
		if int(out.Get("duration").Int()) != duration && !pbtWarned(warnings, "duration") {
			rt.Fatalf("the duration changed from %d to %d without a warning", duration, out.Get("duration").Int())
		}
		if got := out.Get("resolution").String(); !slices.Contains([]string{"512P", "720P", "768P", "1080P"}, got) {
			rt.Fatalf("resolution = %q is not a first-generation value: %s", got, wire.Body)
		}
		if out.Get("resolution").String() != resolution && !pbtWarned(warnings, "resolution", "ext.VideoGenerationOptions.resolutionTier") {
			rt.Fatalf("the resolution changed from %s to %s without a warning: %+v", resolution, out.Get("resolution").String(), warnings)
		}
		wantFirst := mode == "first" || mode == "first_last"
		if out.Get("first_frame_image").Exists() != wantFirst || out.Get("last_frame_image").Exists() != (mode == "first_last") {
			rt.Fatalf("frame images of mode %s: %s", mode, wire.Body)
		}
		if mode == "references" && (!pbtWarned(warnings, "inputReferences") || !pbtWarned(warnings, "providerOptions.minimax.referenceAudioUrls")) {
			rt.Fatalf("the dropped references have no warning: %+v", warnings)
		}
		if _, ok := body["ratio"]; ok && !pbtWarned(warnings, "aspectRatio") {
			rt.Fatalf("the dropped ratio has no warning: %+v", warnings)
		}
		if wm, ok := body["aigc_watermark"]; ok && out.Get("aigc_watermark").Bool() != wm.(bool) {
			rt.Fatalf("aigc_watermark = %s, want %v", out.Get("aigc_watermark").Raw, wm)
		}
	})
}

func TestPropertyVideoMiniMaxV1ToV2(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		prompt := pbtText(rt, "prompt")
		body := map[string]any{"model": "MiniMax-Hailuo-02", "prompt": prompt}
		duration := rapid.SampledFrom([]int{6, 10}).Draw(rt, "duration")
		resolution := rapid.SampledFrom([]string{"512P", "720P", "768P", "1080P"}).Draw(rt, "resolution")
		body["duration"], body["resolution"] = duration, resolution
		frames := rapid.SampledFrom([]string{"none", "first", "first_last"}).Draw(rt, "frames")
		if frames != "none" {
			body["first_frame_image"] = "https://cdn.example.test/teapot.png"
		}
		if frames == "first_last" {
			body["last_frame_image"] = "https://cdn.example.test/lamp.png"
		}
		optimizer := rapid.Bool().Draw(rt, "withOptimizer")
		if optimizer {
			body["prompt_optimizer"] = rapid.Bool().Draw(rt, "optimizer")
		}
		pretreatment := rapid.Bool().Draw(rt, "withPretreatment")
		if pretreatment {
			body["fast_pretreatment"] = true
		}
		if rapid.Bool().Draw(rt, "withWatermark") {
			body["aigc_watermark"] = rapid.Bool().Draw(rt, "watermark")
		}
		raw, _ := json.Marshal(body)
		req, _, err := pbtCodec(rt, "minimax_video").DecodeRequest(structure.Call{Model: "MiniMax-Hailuo-02", Endpoint: "minimax.video.generate", ClientCodec: "minimax_video"}, pbtWire(raw))
		if err != nil {
			rt.Fatalf("decode the first-generation request: %v", err)
		}
		wire, warnings, err := pbtCodec(rt, "minimax_video_v2").EncodeRequest(structure.Call{Model: "MiniMax-H3", Endpoint: "minimax.video.generate~v2", ClientCodec: "minimax_video"}, req)
		if err != nil {
			rt.Fatalf("encode the second-generation request: %v", err)
		}
		out := gjson.ParseBytes(wire.Body)
		for _, key := range pbtBodyKeys(rt, wire.Body) {
			if !slices.Contains(minimaxV2Keys, key) {
				rt.Fatalf("the second-generation body carries %q, which is not a second-generation field: %s", key, wire.Body)
			}
		}
		items := out.Get("content").Array()
		if len(items) == 0 || items[0].Get("type").String() != "text" || items[0].Get("text").String() != prompt {
			rt.Fatalf("content[0] = %s, want the prompt as a text item", out.Get("content.0").Raw)
		}
		wantItems := map[string]int{"none": 1, "first": 2, "first_last": 3}[frames]
		if len(items) != wantItems {
			rt.Fatalf("content has %d items, want %d: %s", len(items), wantItems, wire.Body)
		}
		if frames != "none" && (items[1].Get("role").String() != "first_frame" || items[1].Get("image_url.url").String() != "https://cdn.example.test/teapot.png") {
			rt.Fatalf("first frame item = %s", items[1].Raw)
		}
		if frames == "first_last" && (items[2].Get("role").String() != "last_frame" || items[2].Get("image_url.url").String() != "https://cdn.example.test/lamp.png") {
			rt.Fatalf("last frame item = %s", items[2].Raw)
		}
		if d := out.Get("duration"); d.Type != gjson.Number || d.Int() != int64(duration) {
			rt.Fatalf("duration = %s, want %d (within the second-generation range)", d.Raw, duration)
		}
		got := out.Get("resolution").String()
		if !slices.Contains([]string{"768P", "2K"}, got) {
			rt.Fatalf("resolution = %q is not a MiniMax-H3 value: %s", got, wire.Body)
		}
		if got != resolution && !pbtWarned(warnings, "resolution", "ext.VideoGenerationOptions.resolutionTier") {
			rt.Fatalf("the resolution changed from %s to %s without a warning: %+v", resolution, got, warnings)
		}
		if optimizer && !pbtWarned(warnings, "ext.VideoGenerationOptions.enhancePrompt") {
			rt.Fatalf("the dropped prompt_optimizer has no warning: %+v", warnings)
		}
		if pretreatment && !pbtWarned(warnings, "providerOptions.minimax.fastPretreatment") {
			rt.Fatalf("the dropped fast_pretreatment has no warning: %+v", warnings)
		}
	})
}
