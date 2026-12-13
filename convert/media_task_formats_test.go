// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"errors"
	"sort"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestMediaTaskCrossFormatMapping(t *testing.T) {
	const (
		sora      = `{"prompt":"a lighthouse in a storm","seconds":"8","size":"1280x720","input_reference":{"image_url":"https://example.com/first.png"}}`
		soraLong  = `{"prompt":"a lighthouse in a storm","seconds":"12","size":"720x1280"}`
		veoFrames = `{"instances":[{"prompt":"bloom","image":{"gcsUri":"gs://b/first.png","mimeType":"image/png"},"lastFrame":{"gcsUri":"gs://b/last.png","mimeType":"image/png"}}],"parameters":{"durationSeconds":6,"resolution":"1080p","aspectRatio":"16:9","generateAudio":false,"negativePrompt":"blur"}}`
	)
	cases := []struct {
		name                 string
		from, fromModel      string
		body                 string
		to, toModel, toCodec string
		want                 string
		warnings             []string
	}{
		{
			name: "sora to veo", from: "openai.video.generate", fromModel: "sora-2", body: sora,
			to: "google.video.generate", toModel: "veo-3.1-generate-preview", toCodec: "openai_video",

			want:     `{"instances":[{"prompt":"a lighthouse in a storm"}],"parameters":{"sampleCount":1,"resolution":"720p","durationSeconds":8}}`,
			warnings: []string{"image"},
		},
		{
			name: "sora 12s to veo", from: "openai.video.generate", fromModel: "sora-2", body: soraLong,
			to: "google.video.generate", toModel: "veo-3.1-generate-preview", toCodec: "openai_video",
			want:     `{"instances":[{"prompt":"a lighthouse in a storm"}],"parameters":{"sampleCount":1,"resolution":"720p","aspectRatio":"9:16"}}`,
			warnings: []string{"duration"},
		},
		{
			name: "sora to ark", from: "openai.video.generate", fromModel: "sora-2", body: sora,
			to: "ark.video.generate", toModel: "doubao-seedance-1-0-pro", toCodec: "openai_video",
			want: `{"content":[{"type":"text","text":"a lighthouse in a storm"},{"type":"image_url","image_url":{"url":"https://example.com/first.png"}}],"duration":8,"resolution":"720p"}`,
		},
		{
			name: "sora to kling image2video", from: "openai.video.generate", fromModel: "sora-2", body: sora,
			to: "kling.video.generate~image2video", toModel: "kling-v2-1", toCodec: "openai_video",
			want:     `{"prompt":"a lighthouse in a storm","image":"https://example.com/first.png","mode":"std"}`,
			warnings: []string{"duration"},
		},
		{
			name: "sora to dashscope i2v", from: "openai.video.generate", fromModel: "sora-2", body: sora,
			to: "dashscope.video.generate", toModel: "wan2.5-i2v-preview", toCodec: "openai_video",
			want: `{"input":{"prompt":"a lighthouse in a storm","img_url":"https://example.com/first.png"},"parameters":{"duration":8,"resolution":"720P"}}`,
		},
		{
			name: "sora to minimax v1", from: "openai.video.generate", fromModel: "sora-2", body: sora,
			to: "minimax.video.generate", toModel: "MiniMax-Hailuo-02", toCodec: "openai_video",
			want:     `{"prompt":"a lighthouse in a storm","first_frame_image":"https://example.com/first.png","resolution":"720P","duration":6}`,
			warnings: []string{"duration"},
		},
		{
			name: "sora to minimax v2", from: "openai.video.generate", fromModel: "sora-2", body: sora,
			to: "minimax.video.generate~v2", toModel: "MiniMax-H3", toCodec: "openai_video",
			want:     `{"content":[{"type":"text","text":"a lighthouse in a storm"},{"type":"image_url","image_url":{"url":"https://example.com/first.png"},"role":"first_frame"}],"resolution":"768P","duration":8}`,
			warnings: []string{"aspectRatio", "resolution"},
		},
		{
			name: "sora to runway", from: "openai.video.generate", fromModel: "sora-2", body: sora,
			to: "runway.video.generate", toModel: "gen4.5", toCodec: "openai_video",
			want: `{"promptImage":"https://example.com/first.png","promptText":"a lighthouse in a storm","ratio":"1280:720","duration":8}`,
		},
		{
			name: "sora to luma", from: "openai.video.generate", fromModel: "sora-2", body: sora,
			to: "luma.video.generate", toModel: "ray-2", toCodec: "openai_video",
			want:     `{"prompt":"a lighthouse in a storm","aspect_ratio":"16:9","resolution":"720p","keyframes":{"frame0":{"type":"image","url":"https://example.com/first.png"}}}`,
			warnings: []string{"duration"},
		},
		{
			name: "sora to replicate", from: "openai.video.generate", fromModel: "sora-2", body: sora,
			to: "replicate.video.generate", toModel: "owner/model", toCodec: "openai_video",
			want: `{"input":{"prompt":"a lighthouse in a storm","image":"https://example.com/first.png","size":"1280x720","duration":8}}`,
		},
		{
			name: "sora to xai", from: "openai.video.generate", fromModel: "sora-2", body: sora,
			to: "xai.video.generate", toModel: "grok-imagine-video", toCodec: "openai_video",
			want: `{"prompt":"a lighthouse in a storm","duration":8,"resolution":"720p","image":{"url":"https://example.com/first.png"}}`,
		},
		{
			name: "veo first and last frames to ark", from: "google.video.generate", fromModel: "veo-3.1", body: veoFrames,
			to: "ark.video.generate", toModel: "doubao-seedance-1-0-pro", toCodec: "google_video",
			want:     `{"content":[{"type":"text","text":"bloom"},{"type":"image_url","image_url":{"url":"gs://b/first.png"},"role":"first_frame"},{"type":"image_url","image_url":{"url":"gs://b/last.png"},"role":"last_frame"}],"ratio":"16:9","duration":6,"resolution":"1080p","generate_audio":false}`,
			warnings: []string{"ext.VideoGenerationOptions.negativePrompt"},
		},
		{
			name: "seedance frames to veo", from: "ark.video.generate", fromModel: "seedance", body: `{"content":[{"type":"text","text":"waves"},{"type":"image_url","image_url":{"url":"https://example.com/ref.png"},"role":"reference_image"}],"frames":145,"resolution":"720p","ratio":"9:16"}`,
			to: "google.video.generate", toModel: "veo-3.1", toCodec: "ark_video",
			want:     `{"instances":[{"prompt":"waves"}],"parameters":{"sampleCount":1,"aspectRatio":"9:16","resolution":"720p"}}`,
			warnings: []string{"ext.VideoGenerationOptions.frames", "inputReferences"},
		},
		{
			name: "luma 5s to dashscope wan2.7", from: "luma.video.generate", fromModel: "ray-2", body: `{"prompt":"a fox","duration":"5s","resolution":"1080p","aspect_ratio":"9:16","loop":true}`,
			to: "dashscope.video.generate", toModel: "wan2.7-t2v", toCodec: "luma_video",
			want:     `{"input":{"prompt":"a fox"},"parameters":{"duration":5,"resolution":"1080P","ratio":"9:16"}}`,
			warnings: []string{"ext.VideoGenerationOptions.loop"},
		},
		{
			name: "dashscope size to sora", from: "dashscope.video.generate", fromModel: "wan2.2-t2v-plus", body: `{"input":{"prompt":"rain"},"parameters":{"size":"1280*720","duration":5,"audio":false}}`,
			to: "openai.video.generate", toModel: "sora-2", toCodec: "dashscope_video",
			want:     `{"prompt":"rain","size":"1280x720"}`,
			warnings: []string{"duration", "generateAudio"},
		},
		{
			name: "minimax tier to ark", from: "minimax.video.generate", fromModel: "MiniMax-Hailuo-02", body: `{"prompt":"a fox","duration":6,"resolution":"768P","prompt_optimizer":false}`,
			to: "ark.video.generate", toModel: "seedance", toCodec: "minimax_video",
			want:     `{"content":[{"type":"text","text":"a fox"}],"duration":6}`,
			warnings: []string{"ext.VideoGenerationOptions.enhancePrompt", "ext.VideoGenerationOptions.resolutionTier"},
		},
		{
			name: "tripo to meshy", from: "tripo.model3d.generate", fromModel: "v2.5", body: `{"type":"text_to_model","prompt":"a small cat","face_limit":8000,"quad":true,"texture":true}`,
			to: "meshy.model3d.generate", toModel: "meshy-6", toCodec: "tripo_model3d",
			want:     `{"mode":"preview","prompt":"a small cat","topology":"quad","target_polycount":8000}`,
			warnings: []string{"texture"},
		},
		{
			name: "meshy to tripo", from: "meshy.model3d.generate~image", fromModel: "meshy-6", body: `{"image_url":"https://example.com/shoe.png","should_texture":false,"enable_pbr":true,"target_polycount":12000}`,
			to: "tripo.model3d.generate", toModel: "v2.5", toCodec: "meshy_model3d",
			want: `{"type":"image_to_model","file":{"type":"png","url":"https://example.com/shoe.png"},"texture":false,"pbr":true,"face_limit":12000}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := formattest.Decode(t, tc.from, tc.fromModel, tc.body)
			wire, warnings := formattest.MustEncode(t, tc.to, tc.toModel, tc.toCodec, req)
			formattest.JSONEqual(t, tc.want, string(wire.Body))
			got := unsupportedFeatures(warnings)
			want := append([]string(nil), tc.warnings...)
			sort.Strings(want)
			if len(got) != len(want) {
				t.Fatalf("unsupported warnings = %v, want %v", got, want)
			}
			for i := range got {
				if got[i] != want[i] {
					t.Fatalf("unsupported warnings = %v, want %v", got, want)
				}
			}
		})
	}
}

func unsupportedFeatures(warnings []structure.Warning) []string {
	seen := map[string]bool{}
	var out []string
	for _, w := range warnings {
		if w.Type == "unsupported" && !seen[w.Feature] {
			seen[w.Feature] = true
			out = append(out, w.Feature)
		}
	}
	sort.Strings(out)
	return out
}

func TestMediaTaskCrossFormatRejects(t *testing.T) {
	cases := []struct {
		from, body, to, toCodec, field string
	}{
		{"openai.video.generate", `{"prompt":"x"}`, "runway.video.generate", "openai_video", "image"},
		{"openai.video.generate", `{"prompt":"x"}`, "kling.video.generate~image2video", "openai_video", "image"},
		{"openai.video.generate", `{"prompt":"x","input_reference":{"image_url":"https://example.com/f.png"}}`, "kling.video.generate", "openai_video", "image"},
		{"tripo.model3d.generate", `{"type":"image_to_model","file":{"type":"png","url":"https://example.com/a.png"}}`, "meshy.model3d.generate", "tripo_model3d", "images"},
		{"meshy.model3d.generate", `{"mode":"preview","prompt":"x"}`, "meshy.model3d.generate~image", "meshy_model3d", "task"},
	}
	for _, tc := range cases {
		req, _ := formattest.Decode(t, tc.from, "m", tc.body)
		_, _, err := formattest.Encode(t, tc.to, "m", tc.toCodec, req)
		var unsupported *structure.UnsupportedError
		if !errors.As(err, &unsupported) || unsupported.Field != tc.field {
			t.Fatalf("%s -> %s: err = %v", tc.from, tc.to, err)
		}
	}
}
