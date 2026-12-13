// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"encoding/json"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func videoReq(model string, edit func(v *composite.VideoRequest)) *composite.Request {
	v := &composite.VideoRequest{VideoModelCallOptions: v4.VideoModelCallOptions{N: 1, ProviderOptions: map[string]json.RawMessage{}}}
	if edit != nil {
		edit(v)
	}
	return &composite.Request{Kind: composite.KindVideo, Model: model, Video: v}
}

func model3dReq(model string, edit func(m *composite.Model3DRequest)) *composite.Request {
	m := &composite.Model3DRequest{Model3DRequest: ext.Model3DRequest{Task: ext.Model3DRequestTaskTextToModel, Prompt: ptr("a ceramic teapot")}}
	if edit != nil {
		edit(m)
	}
	return &composite.Request{Kind: composite.KindModel3D, Model: model, Model3D: m}
}

func seconds(s string) *json.Number {
	n := json.Number(s)
	return &n
}

func videoOptions(v *composite.VideoRequest) *ext.VideoGenerationOptions {
	if v.Ext == nil {
		v.Ext = &composite.RequestExt{}
	}
	if v.Ext.VideoGenerationOptions == nil {
		v.Ext.VideoGenerationOptions = &ext.VideoGenerationOptions{}
	}
	return v.Ext.VideoGenerationOptions
}

type predictedSegment struct {
	millis, width, height int64
	audio                 *bool
	mode                  string
}

func checkSegments(t *testing.T, name string, got []ext.VideoOutputSegment, count int, want predictedSegment) {
	t.Helper()
	if len(got) != count {
		t.Fatalf("%s: %d segments, want %d: %+v", name, len(got), count, got)
	}
	for _, seg := range got {
		if seg.Millis != want.millis || seg.Width == nil || *seg.Width != want.width || seg.Height == nil || *seg.Height != want.height {
			t.Errorf("%s: segment %+v (%dx%d), want %d ms %dx%d", name, seg, deref(seg.Width), deref(seg.Height), want.millis, want.width, want.height)
		}
		switch {
		case want.audio == nil && seg.WithAudio != nil:
			t.Errorf("%s: audio = %v, want unset", name, *seg.WithAudio)
		case want.audio != nil && (seg.WithAudio == nil || *seg.WithAudio != *want.audio):
			t.Errorf("%s: audio = %v, want %v", name, seg.WithAudio, *want.audio)
		}
		if textOf(seg.Mode) != want.mode {
			t.Errorf("%s: mode = %q, want %q", name, textOf(seg.Mode), want.mode)
		}
	}
}

func deref(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func predict(t *testing.T, endpoint string, req *composite.Request) composite.Usage {
	t.Helper()
	u, err := PredictUsage(endpoint, req)
	if err != nil {
		t.Fatalf("PredictUsage(%s): %v", endpoint, err)
	}
	return u
}

func TestPredictVideoPerSecond(t *testing.T) {
	yes, no := ptr(true), ptr(false)
	cases := []struct {
		name, endpoint, model string
		edit                  func(v *composite.VideoRequest)
		count                 int
		want                  predictedSegment
	}{

		{"veo explicit", "google.video.generate", "veo-3.1-generate-preview", func(v *composite.VideoRequest) {
			v.Duration, v.Resolution = seconds("8"), ptr("1280x720")
		}, 1, predictedSegment{8000, 1280, 720, yes, ""}},
		{"veo fast default", "google.video.generate", "veo-3.1-fast-generate-preview", nil, 1, predictedSegment{8000, 1280, 720, yes, "fast"}},
		{"veo audio off, two samples", "google.video.generate~vertex", "veo-3.1-generate-001", func(v *composite.VideoRequest) {
			v.N, v.GenerateAudio = 2, no
			tier := ext.VideoGenerationOptionsResolutionTier1080p
			videoOptions(v).ResolutionTier = &tier
			v.AspectRatio = ptr("9:16")
		}, 2, predictedSegment{8000, 1080, 1920, no, ""}},
		{"veo 2 has no audio", "google.video.generate", "veo-2.0-generate-001", nil, 1, predictedSegment{8000, 1280, 720, nil, ""}},

		{"sora default", "openai.video.generate", "sora-2", nil, 1, predictedSegment{4000, 720, 1280, nil, ""}},

		{"xai default", "xai.video.generate", "grok-imagine-video-1.5", nil, 1, predictedSegment{8000, 1920, 1080, nil, ""}},
		{"xai explicit", "xai.video.generate", "grok-imagine-video-1.5", func(v *composite.VideoRequest) {
			v.Duration = seconds("5")
			tier := ext.VideoGenerationOptionsResolutionTier480p
			videoOptions(v).ResolutionTier = &tier
		}, 1, predictedSegment{5000, 854, 480, nil, ""}},

		{"dashscope default", "dashscope.video.generate", "wan2.7-t2v", nil, 1, predictedSegment{5000, 1920, 1080, nil, ""}},
		{"dashscope 720p", "dashscope.video.generate", "wan2.7-t2v", func(v *composite.VideoRequest) {
			v.Duration, v.Resolution = seconds("10"), ptr("1280*720")
		}, 1, predictedSegment{10000, 1280, 720, nil, ""}},

		{"kling default", "kling.video.generate", "kling-v2-6", nil, 1, predictedSegment{5000, 1280, 720, nil, "std"}},
		{"kling pro", "kling.video.generate~image2video", "kling-v2-6", func(v *composite.VideoRequest) {
			mode := ext.VideoGenerationOptionsModePro
			videoOptions(v).Mode = &mode
			v.Duration = seconds("10")
		}, 1, predictedSegment{10000, 1920, 1080, nil, "pro"}},

		{"minimax v2 default", "minimax.video.generate~v2", "MiniMax-H3", nil, 1, predictedSegment{6000, 1366, 768, nil, ""}},

		{"runway default", "runway.video.generate", "gen4_turbo", nil, 1, predictedSegment{10000, 1280, 720, nil, ""}},
	}
	for _, tc := range cases {
		u := predict(t, tc.endpoint, videoReq(tc.model, tc.edit))
		checkSegments(t, tc.name, u.Ext.VideoOutputs, tc.count, tc.want)
		if u.Ext.VideoOutputCount != nil || u.Ext.VideoOutputTokens != nil {
			t.Errorf("%s: per-second vendors predict no clip count or tokens: %+v", tc.name, u.Ext)
		}
	}
}

func TestPredictVideoPerClip(t *testing.T) {

	u := predict(t, "minimax.video.generate", videoReq("MiniMax-Hailuo-2.3", nil))
	if deref(u.Ext.VideoOutputCount) != 1 {
		t.Errorf("minimax v1 count = %v", u.Ext.VideoOutputCount)
	}
	checkSegments(t, "minimax v1", u.Ext.VideoOutputs, 1, predictedSegment{6000, 1366, 768, nil, ""})

	u = predict(t, "luma.video.generate", videoReq("ray-3.2", nil))
	if deref(u.Ext.VideoOutputCount) != 1 {
		t.Errorf("luma count = %v", u.Ext.VideoOutputCount)
	}
	checkSegments(t, "luma", u.Ext.VideoOutputs, 1, predictedSegment{5000, 1920, 1080, nil, ""})

	u = predict(t, "replicate.video.generate", videoReq("wavespeedai/wan-2.1-i2v-480p", nil))
	if deref(u.Ext.VideoOutputCount) != 1 || len(u.Ext.VideoOutputs) != 0 {
		t.Errorf("replicate without parameters = %+v", u.Ext)
	}
	u = predict(t, "replicate.video.generate", videoReq("wavespeedai/wan-2.1-i2v-480p", func(v *composite.VideoRequest) {
		v.Duration, v.Resolution = seconds("5"), ptr("832x480")
	}))
	if deref(u.Ext.VideoOutputCount) != 1 {
		t.Errorf("replicate count = %v", u.Ext.VideoOutputCount)
	}
	checkSegments(t, "replicate", u.Ext.VideoOutputs, 1, predictedSegment{5000, 832, 480, nil, ""})
}

func TestPredictSeedanceTokens(t *testing.T) {
	cases := []struct {
		name, model string
		edit        func(v *composite.VideoRequest)
		tokens      int64
	}{

		{"pro default", "doubao-seedance-1-0-pro-250528", nil, 246840},

		{"lite default", "doubao-seedance-1-0-lite-t2v-250428", nil, 103818},

		{"tier only", "doubao-seedance-1-0-pro-250528", func(v *composite.VideoRequest) {
			tier := ext.VideoGenerationOptionsResolutionTier720p
			videoOptions(v).ResolutionTier = &tier
			v.AspectRatio = ptr("16:9")
		}, 103818},

		{"frames", "doubao-seedance-1-0-pro-250528", func(v *composite.VideoRequest) {
			tier := ext.VideoGenerationOptionsResolutionTier1080p
			frames := int64(145)
			o := videoOptions(v)
			o.ResolutionTier, o.Frames = &tier, &frames
			v.AspectRatio = ptr("9:16")
		}, 295800},

		{"two clips", "doubao-seedance-1-0-pro-250528", func(v *composite.VideoRequest) {
			v.N, v.Duration, v.Resolution = 2, seconds("10"), ptr("854x480")
		}, 2 * 97605},
	}
	for _, tc := range cases {
		u := predict(t, "ark.video.generate", videoReq(tc.model, tc.edit))
		if got := deref(u.Ext.VideoOutputTokens); got != tc.tokens {
			t.Errorf("%s: tokens = %d, want %d", tc.name, got, tc.tokens)
		}
		if len(u.Ext.VideoOutputs) == 0 {
			t.Errorf("%s: the per-second segments are predicted too", tc.name)
		}
	}
}

func TestPredictModel3DCredits(t *testing.T) {
	no := ptr(false)
	detailed, quad := "detailed", ext.Model3DRequestTopologyQuad
	cases := []struct {
		name, endpoint, model string
		edit                  func(m *composite.Model3DRequest)
		credits               int64
	}{

		{"tripo text without texture", "tripo.model3d.generate", "v3.1-20260211", func(m *composite.Model3DRequest) { m.Texture = no }, 10},
		{"tripo text default", "tripo.model3d.generate", "v3.1-20260211", nil, 20},
		{"tripo image default", "tripo.model3d.generate", "v3.1-20260211", func(m *composite.Model3DRequest) { m.Task = ext.Model3DRequestTaskImageToModel }, 30},
		{"tripo image detailed quad", "tripo.model3d.generate", "v3.1-20260211", func(m *composite.Model3DRequest) {
			m.Task, m.TextureQuality, m.Topology = ext.Model3DRequestTaskImageToModel, &detailed, &quad
		}, 45},
		{"tripo undocumented task", "tripo.model3d.generate", "v3.1-20260211", func(m *composite.Model3DRequest) { m.Task = ext.Model3DRequestTaskRig }, 50},

		{"meshy preview", "meshy.model3d.generate", "meshy-6", nil, 20},
		{"meshy lite preview", "meshy.model3d.generate", "meshy-6-lite", nil, 5},
		{"meshy refine", "meshy.model3d.generate", "meshy-6", func(m *composite.Model3DRequest) {
			m.Ext = &composite.RequestExt{TaskRef: &ext.TaskRef{TaskID: "cchp_01JAKQ9V4G8E2N6X5W7Y3Z1T0R"}}
		}, 10},
		{"meshy image textured", "meshy.model3d.generate~image", "meshy-6", func(m *composite.Model3DRequest) { m.Task = ext.Model3DRequestTaskImageToModel }, 30},
		{"meshy image mesh only", "meshy.model3d.generate~image", "meshy-6", func(m *composite.Model3DRequest) {
			m.Task, m.Texture = ext.Model3DRequestTaskImageToModel, no
		}, 20},
		{"meshy image 8k ultra", "meshy.model3d.generate~image", "latest", func(m *composite.Model3DRequest) {
			m.Task = ext.Model3DRequestTaskImageToModel
			m.ProviderOptions = json.RawMessage(`{"meshy":{"texture_resolution":"8k","geometry_resolution":"4k"}}`)
		}, 40},
	}
	for _, tc := range cases {
		u := predict(t, tc.endpoint, model3dReq(tc.model, tc.edit))
		if deref(u.Ext.Model3dOutputCount) != 1 {
			t.Errorf("%s: model count = %v", tc.name, u.Ext.Model3dOutputCount)
		}
		if got := deref(u.Ext.Model3dCreditsMilli); got != tc.credits*1000 {
			t.Errorf("%s: credits milli = %d, want %d", tc.name, got, tc.credits*1000)
		}
	}
}

func TestPredictUsageRejectsMismatches(t *testing.T) {
	if _, err := PredictUsage("ark.video.generate", nil); err == nil {
		t.Error("a nil request must fail")
	}
	if _, err := PredictUsage("ark.video.generate", model3dReq("x", nil)); err == nil {
		t.Error("a 3D request does not fit a video endpoint")
	}
	if _, err := PredictUsage("meshy.model3d.generate", videoReq("x", nil)); err == nil {
		t.Error("a video request does not fit a 3D endpoint")
	}
	if _, err := PredictUsage("openai.conversation.chat_completions.create", videoReq("x", nil)); err == nil {
		t.Error("an endpoint without an asynchronous task must fail")
	}
}

func arkRequest(t *testing.T, body string) *composite.Request {
	t.Helper()
	codec, err := convert.NewDefault().CodecForEndpoint("ark.video.generate")
	if err != nil {
		t.Fatal(err)
	}
	model := gjson.Get(body, "model").String()
	req, _, err := codec.DecodeRequest(structure.Call{Model: model, Endpoint: "ark.video.generate"}, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return req
}

func TestPredictSeedanceGenerations(t *testing.T) {
	const text = `{"type":"text","text":"a cat yawns"}`
	const video = `{"type":"video_url","video_url":{"url":"https://example.com/in.mp4"},"role":"reference_video"}`
	const image = `{"type":"image_url","image_url":{"url":"https://example.com/in.png"},"role":"reference_image"}`
	const firstFrame = `{"type":"image_url","image_url":{"url":"https://example.com/first.png"},"role":"first_frame"}`
	const lastFrame = `{"type":"image_url","image_url":{"url":"https://example.com/last.png"},"role":"last_frame"}`
	yes := true
	cases := []struct {
		name, body string
		tokens     int64
		segment    predictedSegment
	}{

		{"2.0 defaults", `{"model":"doubao-seedance-2-0-260128","content":[` + text + `]}`, 109587, predictedSegment{5000, 1280, 720, &yes, ""}},

		{"2.0 fast defaults", `{"model":"doubao-seedance-2-0-fast-260128","content":[` + text + `]}`, 109587, predictedSegment{5000, 1280, 720, &yes, ""}},
		{"2.0 mini defaults", `{"model":"doubao-seedance-2-0-mini-260615","content":[` + text + `]}`, 109587, predictedSegment{5000, 1280, 720, &yes, ""}},

		{"2.0 480p 16:9", `{"model":"doubao-seedance-2-0-260128","content":[` + text + `],"resolution":"480p","ratio":"16:9","duration":5}`, 50639, predictedSegment{5000, 854, 480, &yes, ""}},

		{"2.5 480p 16:9", `{"model":"doubao-seedance-2-5-260628","content":[` + text + `],"resolution":"480p","ratio":"16:9","duration":5}`, 48438, predictedSegment{5000, 854, 480, &yes, ""}},

		{"2.0 4k", `{"model":"doubao-seedance-2-0-260128","content":[` + text + `],"resolution":"4k","ratio":"16:9","duration":5,"generate_audio":false}`, 980100, predictedSegment{5000, 3840, 2160, ptr(false), ""}},

		{"2.0 smart duration", `{"model":"doubao-seedance-2-0-260128","content":[` + text + `],"duration":-1}`, 326948, predictedSegment{15_000, 1280, 720, &yes, ""}},

		{"2.5 defaults", `{"model":"doubao-seedance-2-5-260628","content":[` + text + `]}`, 652990, predictedSegment{30_000, 1280, 720, &yes, ""}},

		{"2.0 reference video", `{"model":"doubao-seedance-2-0-260128","content":[` + text + `,` + image + `,` + video + `],"resolution":"720p","ratio":"16:9","duration":5}`, 432900, predictedSegment{5000, 1280, 720, &yes, ""}},

		{"2.5 reference video", `{"model":"doubao-seedance-2-5-260628","content":[` + text + `,` + video + `],"resolution":"1080p","ratio":"16:9","duration":5}`, 1703025, predictedSegment{5000, 1920, 1080, &yes, ""}},

		{"2.0 reference image only", `{"model":"doubao-seedance-2-0-260128","content":[` + text + `,` + image + `],"resolution":"720p","ratio":"16:9","duration":5}`, 108900, predictedSegment{5000, 1280, 720, &yes, ""}},

		{"2.0 first and last frames drop references", `{"model":"doubao-seedance-2-0-260128","content":[` + text + `,` + firstFrame + `,` + lastFrame + `,` + video + `],"resolution":"720p","ratio":"16:9","duration":5}`, 108900, predictedSegment{5000, 1280, 720, &yes, ""}},

		{"dreamina 2.0 fast", `{"model":"dreamina-seedance-2-0-fast-260128","content":[` + text + `]}`, 109587, predictedSegment{5000, 1280, 720, &yes, ""}},
		{"generic seedance-2.0", `{"model":"seedance-2.0","content":[` + text + `],"resolution":"480p","ratio":"16:9","duration":5}`, 50639, predictedSegment{5000, 854, 480, &yes, ""}},

		{"1.5 pro defaults", `{"model":"seedance-1-5-pro-251215","content":[` + text + `]}`, 113740, predictedSegment{5000, 1280, 720, &yes, ""}},

		{"1.0 pro defaults", `{"model":"doubao-seedance-1-0-pro-250528","content":[` + text + `]}`, 246840, predictedSegment{5000, 1920, 1080, nil, ""}},

		{"endpoint id smart duration", `{"model":"ep-20261026-abcde","content":[` + text + `],"duration":-1}`, 1470840, predictedSegment{30_000, 1920, 1080, nil, ""}},
	}
	for _, tc := range cases {
		u := predict(t, "ark.video.generate", arkRequest(t, tc.body))
		if got := deref(u.Ext.VideoOutputTokens); got != tc.tokens {
			t.Errorf("%s: tokens = %d, want %d", tc.name, got, tc.tokens)
		}

		if got := u.OutputTokens(); got != tc.tokens {
			t.Errorf("%s: output tokens = %d, want %d", tc.name, got, tc.tokens)
		}
		checkSegments(t, tc.name, u.Ext.VideoOutputs, 1, tc.segment)
	}
}
