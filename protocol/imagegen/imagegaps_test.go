// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imagegen

import (
	"encoding/json"
	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestImageGapsArkMiniMaxDashScopeFalKlingReplicateStability(t *testing.T) {
	// 1. Ark: 3K resolution, native default response_format omitted, 200 top-level error rejected.
	arkEp := catalog.MustEndpoint("ark.image.generate")
	arkReq := &canonical.Request{
		Model:        "doubao-seedream-4-5",
		ClientFormat: canonical.ClientFormat(FormatArk),
		Image:        &canonical.ImageRequest{Prompt: "bamboo", Resolution: "3K"},
	}
	arkBody, _, err := (arkCodec{}).encodeRequest(arkEp, arkReq)
	if err != nil {
		t.Fatalf("ark encode: %v", err)
	}
	if got := gjson.GetBytes(arkBody, "size").String(); got != "3K" {
		t.Fatalf("ark size = %q, want 3K (%s)", got, arkBody)
	}
	if gjson.GetBytes(arkBody, "response_format").Exists() {
		t.Fatalf("native ark client should omit default response_format: %s", arkBody)
	}
	if _, err := (arkCodec{}).decodeResponse(arkEp, []byte(`{"error":{"code":"InvalidParameter","message":"bad size"}}`), nil); err == nil {
		t.Fatalf("ark HTTP-200 error body must return error")
	}

	// 2. MiniMax: native default response_format omitted, all-blocked HTTP-200 rejected.
	mmEp := catalog.MustEndpoint("minimax.image.generate")
	mmReq := &canonical.Request{
		Model:        "image-01",
		ClientFormat: canonical.ClientFormat(FormatMiniMax),
		Image:        &canonical.ImageRequest{Prompt: "lantern"},
	}
	mmBody, _, err := (miniMaxCodec{}).encodeRequest(mmEp, mmReq)
	if err != nil {
		t.Fatalf("minimax encode: %v", err)
	}
	if gjson.GetBytes(mmBody, "response_format").Exists() {
		t.Fatalf("native minimax client should omit default response_format: %s", mmBody)
	}
	if _, err := (miniMaxCodec{}).decodeResponse(mmEp, []byte(`{"id":"1","data":{},"metadata":{"success_count":0,"failed_count":2},"base_resp":{"status_code":0,"status_msg":"success"}}`), nil); err == nil {
		t.Fatalf("minimax all-blocked HTTP-200 response must return error")
	}

	// 3. DashScope: output_image_count usage fallback and HTTP-200 code error.
	dsEp := catalog.MustEndpoint("dashscope.image.generate")
	dsResp, err := (dashScopeCodec{}).decodeResponse(dsEp, []byte(`{"request_id":"r1","output":{"choices":[{"message":{"role":"assistant","content":[{"image":"https://example.com/a.png"}]}}]},"usage":{"output_image_count":2}}`), nil)
	if err != nil {
		t.Fatalf("dashscope decode: %v", err)
	}
	if dsResp.Usage.ImageOutputCount != 2 {
		t.Fatalf("dashscope ImageOutputCount = %d, want 2", dsResp.Usage.ImageOutputCount)
	}
	if _, err := (dashScopeCodec{}).decodeResponse(dsEp, []byte(`{"request_id":"r2","code":"DataInspectionFailed","message":"blocked","output":{}}`), nil); err == nil {
		t.Fatalf("dashscope HTTP-200 code error must return error")
	}

	// 4. fal: single image object response decoded.
	falEp := catalog.MustEndpoint("fal.image.generate")
	falResp, err := (falCodec{}).decodeResponse(falEp, []byte(`{"image":{"url":"https://fal.media/out.png","width":512,"height":512,"content_type":"image/png"}}`), nil)
	if err != nil || len(responseImages(falResp)) != 1 {
		t.Fatalf("fal single image decode: resp=%+v err=%v", falResp, err)
	}

	// 5. Kling: negative_prompt omitted with audit when reference image present; failed task_status_msg audited.
	klingEp := catalog.MustEndpoint("kling.image.generate")
	klingReq := &canonical.Request{
		Model: "kling-v2",
		Image: &canonical.ImageRequest{
			Prompt:         "mountain",
			NegativePrompt: "blurry",
			SourceImages:   []canonical.MediaRef{{Kind: canonical.MediaKindImage, SourcePath: "https://example.com/ref.png", MIMEType: "image/png"}},
		},
	}
	klingBody, _, err := (klingCodec{}).encodeRequest(klingEp, klingReq)
	if err != nil {
		t.Fatalf("kling encode: %v", err)
	}
	if gjson.GetBytes(klingBody, "negative_prompt").Exists() {
		t.Fatalf("kling with reference image must omit negative_prompt: %s", klingBody)
	}
	if len(klingReq.FieldAudit) == 0 {
		t.Fatalf("kling dropping negative_prompt must record FieldAudit")
	}
	klingFailed, err := (klingCodec{}).decodeResponse(klingEp, []byte(`{"code":0,"message":"OK","data":{"task_id":"t1","task_status":"failed","task_status_msg":"content filtered"}}`), nil)
	if err != nil || len(klingFailed.FieldAudit) == 0 {
		t.Fatalf("kling failed task must record task_status_msg audit: %+v err=%v", klingFailed, err)
	}

	// 6. Replicate: input_images array decoded and data: URI output decoded as inline base64.
	repEp := catalog.MustEndpoint("replicate.image.generate")
	repReq := &canonical.Request{Image: &canonical.ImageRequest{}}
	if err := (replicateCodec{}).decodeRequest(repEp, []byte(`{"input":{"prompt":"edit","input_images":["https://example.com/1.png","https://example.com/2.png"]}}`), nil, repReq); err != nil {
		t.Fatalf("replicate decode input_images: %v", err)
	}
	if len(repReq.Image.SourceImages) != 2 {
		t.Fatalf("replicate SourceImages = %d, want 2", len(repReq.Image.SourceImages))
	}
	repResp, err := (replicateCodec{}).decodeResponse(repEp, []byte(`{"id":"p1","status":"succeeded","output":"data:image/png;base64,iVBORw0KGgo="}`), nil)
	if err != nil || len(responseImages(repResp)) != 1 || responseImages(repResp)[0].Data != "iVBORw0KGgo=" {
		t.Fatalf("replicate data URI output decode failed: %+v err=%v", repResp, err)
	}

	// 7. Stability: no duplicate style_preset; SD3 i2i sets mode & strength and omits aspect_ratio; fast upscale omits seed.
	sd3Ep := catalog.MustEndpoint("stability.image.generate~sd3")
	sd3Req := &canonical.Request{
		Model:        "sd3.5-large",
		ClientFormat: canonical.ClientFormat(FormatStability),
		Image: &canonical.ImageRequest{
			Prompt:       "castle",
			AspectRatio:  "16:9",
			Style:        "cinematic",
			SourceImages: []canonical.MediaRef{{Kind: canonical.MediaKindImage, Inline: []byte("pngbytes"), MIMEType: "image/png"}},
		},
	}
	sd3Body, sd3Hdr, err := (stabilityCodec{}).encodeRequest(sd3Ep, sd3Req)
	if err != nil {
		t.Fatalf("stability sd3 i2i encode: %v", err)
	}
	form, err := readMultipart(sd3Body, sd3Hdr.Get("Content-Type"))
	if err != nil {
		t.Fatalf("read sd3 multipart: %v", err)
	}
	if form.fields["mode"] != "image-to-image" || form.fields["strength"] != "0.7" {
		t.Fatalf("sd3 i2i fields = %+v, want mode=image-to-image and strength=0.7", form.fields)
	}
	if _, hasRatio := form.fields["aspect_ratio"]; hasRatio {
		t.Fatalf("sd3 i2i must omit aspect_ratio: %+v", form.fields)
	}
	if strings.Count(string(sd3Body), `name="style_preset"`) != 1 {
		t.Fatalf("style_preset count != 1 in multipart:\n%s", sd3Body)
	}

	fastEp := catalog.MustEndpoint("stability.image.upscale")
	seed := int64(42)
	fastReq := &canonical.Request{
		Image: &canonical.ImageRequest{
			Seed:         &seed,
			SourceImages: []canonical.MediaRef{{Kind: canonical.MediaKindImage, Inline: []byte("pngbytes"), MIMEType: "image/png"}},
		},
	}
	fastBody, fastHdr, err := (stabilityCodec{}).encodeRequest(fastEp, fastReq)
	if err != nil {
		t.Fatalf("stability fast upscale encode: %v", err)
	}
	fastForm, err := readMultipart(fastBody, fastHdr.Get("Content-Type"))
	if err != nil {
		t.Fatalf("read fast upscale multipart: %v", err)
	}
	if _, hasSeed := fastForm.fields["seed"]; hasSeed {
		t.Fatalf("fast upscale must omit seed: %+v", fastForm.fields)
	}
}

func TestImageGenVendorOptions(t *testing.T) {
	t.Parallel()

	// 1) IMG-1037: Non-HTTP(S) gs:// URLs rejected across HTTP-only vendor encoders.
	gcsRef := canonical.MediaRef{Kind: canonical.MediaKindImage, SourcePath: "gs://bucket/ref.png", MIMEType: "image/png"}
	for _, tc := range []struct {
		endpoint string
		model    string
		codec    codec
	}{
		{"ark.image.generate", "doubao-seedream-4-5", arkCodec{}},
		{"kling.image.generate", "kling-v2", klingCodec{}},
		{"fal.image.generate", "fal-ai/nano-banana-2/edit", falCodec{}},
		{"replicate.image.generate", "black-forest-labs/flux-kontext-pro", replicateCodec{}},
		{"runway.image.generate", "gen4_image", runwayCodec{}},
	} {
		ep := catalog.MustEndpoint(tc.endpoint)
		_, _, err := tc.codec.encodeRequest(ep, &canonical.Request{
			Model: tc.model,
			Image: &canonical.ImageRequest{Prompt: "edit", SourceImages: []canonical.MediaRef{gcsRef}},
		})
		require.Error(t, err, "expected non-HTTP gs:// error on %s", tc.endpoint)
	}

	// 2) Ark (IMG-248..250, 255, 256): 1.5K preserved on 4.0, 2K floor & output_format on 5.0-lite, 3,686,400 px floor on 4.5, background.
	arkEp := catalog.MustEndpoint("ark.image.generate")
	ark40Body, _, err := (arkCodec{}).encodeRequest(arkEp, &canonical.Request{
		Model: "doubao-seedream-4-0",
		Image: &canonical.ImageRequest{Prompt: "lotus", Resolution: "1.5K"},
	})
	require.NoError(t, err)
	require.Equal(t, "1.5K", gjson.GetBytes(ark40Body, "size").String())

	ark5Body, _, err := (arkCodec{}).encodeRequest(arkEp, &canonical.Request{
		Model: "doubao-seedream-5.0-lite",
		Image: &canonical.ImageRequest{Prompt: "lotus", Resolution: "1K", OutputFormat: "png"},
	})
	require.NoError(t, err)
	require.Equal(t, "2K", gjson.GetBytes(ark5Body, "size").String())
	require.Equal(t, "png", gjson.GetBytes(ark5Body, "output_format").String())

	ark45Req := &canonical.Request{
		Model: "doubao-seedream-4-5",
		Image: &canonical.ImageRequest{Prompt: "lotus", AspectRatio: "1:1", Resolution: "1K", OutputFormat: "png"},
	}
	ark45Body, _, err := (arkCodec{}).encodeRequest(arkEp, ark45Req)
	require.NoError(t, err)
	dims := strings.Split(gjson.GetBytes(ark45Body, "size").String(), "x")
	require.Len(t, dims, 2)
	w, _ := strconv.Atoi(dims[0])
	h, _ := strconv.Atoi(dims[1])
	require.GreaterOrEqual(t, w*h, 3_686_400)
	require.False(t, gjson.GetBytes(ark45Body, "output_format").Exists())

	arkBgBody, _, err := (arkCodec{}).encodeRequest(arkEp, &canonical.Request{
		Model: "doubao-seededit-3-0-i2i",
		Image: &canonical.ImageRequest{Prompt: "cutout", Background: "transparent"},
	})
	require.NoError(t, err)
	require.Equal(t, "transparent", gjson.GetBytes(arkBgBody, "background").String())

	// 3) DashScope (IMG-308, 312,  item 6, IMG-1018): wan2.6 tier size, usage.size & output_width/output_height, async excess ref audit.
	dsEp := catalog.MustEndpoint("dashscope.image.generate")
	dsWanBody, _, err := (dashScopeCodec{}).encodeRequest(dsEp, &canonical.Request{
		Model: "wan2.6-image",
		Image: &canonical.ImageRequest{Prompt: "pagoda", Resolution: "2K"},
	})
	require.NoError(t, err)
	require.Equal(t, "2K", gjson.GetBytes(dsWanBody, "parameters.size").String())

	dsQwenResp, err := (dashScopeCodec{}).decodeResponse(dsEp, []byte(`{
		"request_id":"r-qwen3",
		"output":{"choices":[{"message":{"role":"assistant","content":[{"image":"https://example.com/q.png"}]}}]},
		"usage":{"output_image_count":1,"output_width":2048,"output_height":1024}
	}`), nil)
	require.NoError(t, err)
	require.Equal(t, int64(1), dsQwenResp.Usage.ImageOutputCount)
	require.Equal(t, "2048x1024", responseImages(dsQwenResp)[0].Size)

	dsAsyncEp := catalog.MustEndpoint("dashscope.image.generate~async")
	dsAsyncReq := &canonical.Request{
		Model: "wanx2.1-imageedit",
		Image: &canonical.ImageRequest{
			Prompt: "stylize",
			SourceImages: []canonical.MediaRef{
				{Kind: canonical.MediaKindImage, SourcePath: "https://example.com/1.png"},
				{Kind: canonical.MediaKindImage, SourcePath: "https://example.com/2.png"},
			},
		},
	}
	_, _, err = (dashScopeCodec{}).encodeRequest(dsAsyncEp, dsAsyncReq)
	require.NoError(t, err)
	require.NotEmpty(t, dsAsyncReq.FieldAudit)

	// 4) fal (IMG-352..357, 359): nano-banana-2 aspect_ratio + resolution + webp + image_urls, gpt-image mask_image_url, bounds.
	falEp := catalog.MustEndpoint("fal.image.generate")
	falBody, _, err := (falCodec{}).encodeRequest(falEp, &canonical.Request{
		Model: "fal-ai/nano-banana-2/edit",
		Image: &canonical.ImageRequest{
			Prompt:       "paint",
			AspectRatio:  "16:9",
			Resolution:   "2K",
			OutputFormat: "webp",
			SourceImages: []canonical.MediaRef{
				{Kind: canonical.MediaKindImage, SourcePath: "https://example.com/1.png"},
				{Kind: canonical.MediaKindImage, SourcePath: "https://example.com/2.png"},
			},
			Mask: &canonical.MediaRef{Kind: canonical.MediaKindImage, SourcePath: "https://example.com/mask.png"},
		},
	})
	require.NoError(t, err)
	require.Equal(t, "16:9", gjson.GetBytes(falBody, "aspect_ratio").String())
	require.Equal(t, "2K", gjson.GetBytes(falBody, "resolution").String())
	require.Equal(t, "webp", gjson.GetBytes(falBody, "output_format").String())
	require.Len(t, gjson.GetBytes(falBody, "image_urls").Array(), 2)
	require.Equal(t, "https://example.com/mask.png", gjson.GetBytes(falBody, "mask_url").String())

	falMaskBody, _, err := (falCodec{}).encodeRequest(falEp, &canonical.Request{
		Model: "fal-ai/gpt-image-1.5/edit",
		Image: &canonical.ImageRequest{
			Prompt:       "inpaint",
			SourceImages: []canonical.MediaRef{{Kind: canonical.MediaKindImage, SourcePath: "https://example.com/1.png"}},
			Mask:         &canonical.MediaRef{Kind: canonical.MediaKindImage, SourcePath: "https://example.com/mask.png"},
		},
	})
	require.NoError(t, err)
	require.Equal(t, "https://example.com/mask.png", gjson.GetBytes(falMaskBody, "mask_image_url").String())

	falHugeReq := &canonical.Request{
		Model: "fal-ai/flux/dev",
		Image: &canonical.ImageRequest{Prompt: "huge", Size: "20000x1024"},
	}
	falHugeBody, _, err := (falCodec{}).encodeRequest(falEp, falHugeReq)
	require.NoError(t, err)
	require.Equal(t, int64(14142), gjson.GetBytes(falHugeBody, "image_size.width").Int())
	require.NotEmpty(t, falHugeReq.FieldAudit)

	falMissingWidth := &canonical.Request{Image: &canonical.ImageRequest{}}
	require.NoError(t, (falCodec{}).decodeRequest(falEp, []byte(`{"prompt":"x","image_size":{"height":768}}`), http.Header{}, falMissingWidth))
	require.Empty(t, falMissingWidth.Image.Size)

	// 5) Kling (IMG-439, 441, 442, 444): legacy model decode, n>9 clamp, 4K->2k clamp.
	klingEp := catalog.MustEndpoint("kling.image.generate")
	klingDecReq := &canonical.Request{Image: &canonical.ImageRequest{}}
	require.NoError(t, (klingCodec{}).decodeRequest(klingEp, []byte(`{"model":"kling-v1-5","prompt":"sky"}`), http.Header{}, klingDecReq))
	require.Equal(t, "kling-v1-5", klingDecReq.Model)

	twelve := 12
	klingEncReq := &canonical.Request{
		Model: "kling-v2",
		Image: &canonical.ImageRequest{Prompt: "sky", N: &twelve, Resolution: "4K"},
	}
	klingBody, _, err := (klingCodec{}).encodeRequest(klingEp, klingEncReq)
	require.NoError(t, err)
	require.Equal(t, int64(9), gjson.GetBytes(klingBody, "n").Int())
	require.Equal(t, "2k", gjson.GetBytes(klingBody, "resolution").String())

	// 6) MiniMax (IMG-486..489): image-01-live aspect_ratio-only & no 21:9; out-of-range pixel fallback; n>9 clamp.
	mmEp := catalog.MustEndpoint("minimax.image.generate")
	ten := 10
	mmLiveBody, _, err := (miniMaxCodec{}).encodeRequest(mmEp, &canonical.Request{
		Model: "image-01-live",
		Image: &canonical.ImageRequest{Prompt: "anime", Size: "1024x1024", N: &ten},
	})
	require.NoError(t, err)
	require.Equal(t, "1:1", gjson.GetBytes(mmLiveBody, "aspect_ratio").String())
	require.False(t, gjson.GetBytes(mmLiveBody, "width").Exists())
	require.Equal(t, int64(9), gjson.GetBytes(mmLiveBody, "n").Int())

	mmTinyBody, _, err := (miniMaxCodec{}).encodeRequest(mmEp, &canonical.Request{
		Model: "image-01",
		Image: &canonical.ImageRequest{Prompt: "tiny", Size: "256x256"},
	})
	require.NoError(t, err)
	require.Equal(t, "1:1", gjson.GetBytes(mmTinyBody, "aspect_ratio").String())
	require.False(t, gjson.GetBytes(mmTinyBody, "width").Exists())

	// 7) Replicate (IMG-545, 546, 550, 553, 554): per-model image keys, jpeg + output_quality, processing output + completed_at.
	repEp := catalog.MustEndpoint("replicate.image.generate")
	comp := 90
	repFluxBody, _, err := (replicateCodec{}).encodeRequest(repEp, &canonical.Request{
		Model: "black-forest-labs/flux-kontext-pro",
		Image: &canonical.ImageRequest{
			Prompt:            "relight",
			OutputFormat:      "jpg",
			OutputCompression: &comp,
			SourceImages: []canonical.MediaRef{
				{Kind: canonical.MediaKindImage, SourcePath: "https://example.com/a.png"},
				{Kind: canonical.MediaKindImage, SourcePath: "https://example.com/b.png"},
			},
		},
	})
	require.NoError(t, err)
	require.Equal(t, "https://example.com/a.png", gjson.GetBytes(repFluxBody, "input.input_image").String())
	require.Equal(t, "jpg", gjson.GetBytes(repFluxBody, "input.output_format").String())
	require.Equal(t, int64(90), gjson.GetBytes(repFluxBody, "input.output_quality").Int())

	repGPTBody, _, err := (replicateCodec{}).encodeRequest(repEp, &canonical.Request{
		Model: "openai/gpt-image-1",
		Image: &canonical.ImageRequest{
			Prompt:            "relight",
			OutputFormat:      "jpeg",
			OutputCompression: &comp,
			SourceImages:      []canonical.MediaRef{{Kind: canonical.MediaKindImage, SourcePath: "https://example.com/a.png"}},
		},
	})
	require.NoError(t, err)
	require.Equal(t, "jpeg", gjson.GetBytes(repGPTBody, "input.output_format").String())
	require.Equal(t, int64(90), gjson.GetBytes(repGPTBody, "input.output_compression").Int())
	require.Len(t, gjson.GetBytes(repGPTBody, "input.input_images").Array(), 1)

	repNanoBody, _, err := (replicateCodec{}).encodeRequest(repEp, &canonical.Request{
		Model: "google/nano-banana",
		Image: &canonical.ImageRequest{
			Prompt:       "blend",
			SourceImages: []canonical.MediaRef{{Kind: canonical.MediaKindImage, SourcePath: "https://example.com/a.png"}},
		},
	})
	require.NoError(t, err)
	require.Len(t, gjson.GetBytes(repNanoBody, "input.image_input").Array(), 1)

	repProcResp, err := (replicateCodec{}).decodeResponse(repEp, []byte(`{
		"id":"pred-1",
		"status":"processing",
		"completed_at":"2026-11-17T00:00:00Z",
		"output":["https://replicate.delivery/pbxt/out.png"]
	}`), nil)
	require.NoError(t, err)
	require.Len(t, responseImages(repProcResp), 1)
	require.NotNil(t, responseImages(repProcResp)[0].ExpiresAt)

	// 8) Runway (IMG-597..605): gen4_image_turbo requires >=1 ref; tag preservation; >3 refs audit.
	rwEp := catalog.MustEndpoint("runway.image.generate")
	_, _, err = (runwayCodec{}).encodeRequest(rwEp, &canonical.Request{
		Model: "gen4_image_turbo",
		Image: &canonical.ImageRequest{Prompt: "missing ref"},
	})
	require.Error(t, err)

	rwDecReq := &canonical.Request{ClientFormat: canonical.ClientFormat(FormatRunway), Image: &canonical.ImageRequest{}}
	require.NoError(t, (runwayCodec{}).decodeRequest(rwEp, []byte(`{
		"model":"gen4_image",
		"promptText":"@hero in a forest",
		"ratio":"1920:1080",
		"referenceImages":[{"uri":"https://example.com/hero.png","tag":"hero"}]
	}`), http.Header{}, rwDecReq))
	rwEncBody, _, err := (runwayCodec{}).encodeRequest(rwEp, rwDecReq)
	require.NoError(t, err)
	require.Equal(t, "hero", gjson.GetBytes(rwEncBody, "referenceImages.0.tag").String())

	// 9) Stability (IMG-659, 661, 665, 675): style_preset + seed clamp + excess refs on edit; cfg_scale on sd3.
	stabEditEp := catalog.MustEndpoint("stability.image.edit")
	bigSeed := int64(5_000_000_000)
	stabEditReq := &canonical.Request{
		ClientFormat: canonical.ClientFormat(FormatStability),
		Model:        "sd3-large",
		Image: &canonical.ImageRequest{
			Verb:   canonical.ImageVerbEdit,
			Prompt: "oil painting",
			Style:  "cinematic",
			Seed:   &bigSeed,
			SourceImages: []canonical.MediaRef{
				{Kind: canonical.MediaKindImage, MIMEType: "image/png", Inline: []byte("\x89PNG\r\n\x1a\n")},
				{Kind: canonical.MediaKindImage, MIMEType: "image/png", Inline: []byte("\x89PNG\r\n\x1a\n")},
			},
		},
	}
	stabBody, _, err := (stabilityCodec{}).encodeRequest(stabEditEp, stabEditReq)
	require.NoError(t, err)
	stabStr := string(stabBody)
	require.Contains(t, stabStr, "cinematic")
	require.Contains(t, stabStr, "4294967294")
	require.NotEmpty(t, stabEditReq.FieldAudit)

	stabSD3Ep := catalog.MustEndpoint("stability.image.generate~sd3")
	stabSD3Body, _, err := (stabilityCodec{}).encodeRequest(stabSD3Ep, &canonical.Request{
		ClientFormat: canonical.ClientFormat(FormatStability),
		Model:        "sd3.5-large",
		Image: &canonical.ImageRequest{
			Prompt: "castle",
			Extras: canonical.Extras{"cfg_scale": json.RawMessage(`"7.5"`)},
		},
	})
	require.NoError(t, err)
	require.Contains(t, string(stabSD3Body), "cfg_scale")
}
