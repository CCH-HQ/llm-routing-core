// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func pngOf(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		for y := range h {
			img.Set(x, y, color.RGBA{R: 200, G: 30, B: 30, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

var (
	samplePNG       = pngOf(16, 12)
	samplePNGBase64 = base64.StdEncoding.EncodeToString(samplePNG)
)

func stabilityMultipart(fields map[string]string, files map[string][]byte) (string, http.Header) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, k := range []string{"model", "prompt", "negative_prompt", "aspect_ratio", "seed", "output_format", "style_preset", "strength"} {
		if v, ok := fields[k]; ok {
			if err := w.WriteField(k, v); err != nil {
				panic(err)
			}
		}
	}
	for _, k := range []string{"image", "mask"} {
		data, ok := files[k]
		if !ok {
			continue
		}
		part, err := w.CreateFormFile(k, k+".png")
		if err != nil {
			panic(err)
		}
		if _, err := part.Write(data); err != nil {
			panic(err)
		}
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	return buf.String(), http.Header{"Content-Type": {w.FormDataContentType()}}
}

func imageGenCases() []ConversionCase {
	var out []ConversionCase
	out = append(out, arkImageCases()...)
	out = append(out, dashScopeImageCases()...)
	out = append(out, miniMaxImageCases()...)
	out = append(out, stabilityCases()...)
	out = append(out, asyncImageCases()...)
	return out
}

func imageReq(model, prompt string, mutate func(*canonical.ImageRequest)) func() *canonical.Request {
	return func() *canonical.Request {
		img := &canonical.ImageRequest{Verb: "generate", Prompt: prompt}
		if mutate != nil {
			mutate(img)
		}
		return &canonical.Request{Model: model, OperationID: "image.generate", InboundEndpointType: "image", Image: img}
	}
}

func int64Ptr(n int64) *int64 { return &n }

func imageResp(images ...canonical.ImageContent) func() *canonical.Response {
	return func() *canonical.Response {
		msg := canonical.Message{Role: canonical.RoleAssistant}
		for i := range images {
			img := images[i]
			msg.Content = append(msg.Content, canonical.ContentBlock{Type: canonical.ContentTypeImage, Image: &img})
		}
		return &canonical.Response{Model: "m", Choices: []canonical.Choice{{Message: msg}}, Resource: canonical.CanonicalResource{OperationID: "image.generate", Timestamp: "1760000000"}}
	}
}

func arkImageCases() []ConversionCase {
	const p, ep = "ark", "ark.image.generate"
	return []ConversionCase{
		{
			Name: p + "/decode_request/seedream_group", Protocol: p, Endpoint: ep, Direction: DirDecodeRequest,
			Field: "image[] / size 2K / sequential_image_generation", SourceRef: "volcengine docs 82379/1541523",
			WireBody: `{"model":"doubao-seedream-4-5-251128","prompt":"four seasons of one tree","image":["https://example.com/a.png","data:image/png;base64,` + samplePNGBase64 + `"],"size":"2K","seed":42,"sequential_image_generation":"auto","sequential_image_generation_options":{"max_images":4},"watermark":false,"stream":true,"optimize_prompt_options":{"mode":"fast"}}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "doubao-seedream-4-5-251128", req.Model)
				assert.True(t, req.Stream)
				img := req.Image
				require.NotNil(t, img)
				assert.Equal(t, "edit", img.Verb)
				assert.Equal(t, canonical.ImageResolution2K, img.Resolution)
				assert.Equal(t, 4, *img.N)
				assert.Equal(t, int64(42), *img.Seed)
				assert.False(t, *img.Watermark)
				require.Len(t, img.SourceImages, 2)
				assert.Equal(t, "https://example.com/a.png", img.SourceImages[0].SourcePath)
				assert.Equal(t, samplePNG, img.SourceImages[1].Inline)
				assert.JSONEq(t, `{"mode":"fast"}`, string(img.Extras["optimize_prompt_options"]))
				require.Len(t, req.Messages, 1)
				assert.Equal(t, "four seasons of one tree", req.Messages[0].Content[0].Text)
			},
		},
		{
			Name: p + "/encode_request/from_openai_size_and_n", Protocol: p, Endpoint: ep, Direction: DirEncodeRequest,
			Field: "size WxH / n → sequential", SourceRef: "volcengine docs 82379/1541523",
			NewRequest: imageReq("doubao-seedream-4-5-251128", "a fox", func(img *canonical.ImageRequest) {
				img.Size, img.N = "1536x1024", intPtr(3)
				img.Quality = "high"
			}),
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, "1536x1024", doc.Get("size").String())
				assert.Equal(t, "auto", doc.Get("sequential_image_generation").String())
				assert.Equal(t, int64(3), doc.Get("sequential_image_generation_options.max_images").Int())
				assert.Equal(t, "b64_json", doc.Get("response_format").String())
				assert.False(t, doc.Get("quality").Exists())
			},
		},
		{
			Name: p + "/decode_response/partial_failure", Protocol: p, Endpoint: ep, Direction: DirDecodeResponse,
			Field: "data[].error / usage.generated_images", SourceRef: "volcengine docs 82379/1541523",
			WireBody: `{"model":"doubao-seedream-4-5-251128","created":1760000000,"data":[{"url":"https://ark.example.com/1.png","size":"2048x2048"},{"error":{"code":"OutputImageSensitiveContentDetected","message":"blocked"}},{"b64_json":"` + samplePNGBase64 + `","size":"16x12"}],"usage":{"generated_images":2,"output_tokens":32768,"total_tokens":32768}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				blocks := resp.Choices[0].Message.Content
				require.Len(t, blocks, 2)
				assert.Equal(t, "https://ark.example.com/1.png", blocks[0].Image.URL)
				require.NotNil(t, blocks[0].Image.ExpiresAt)
				assert.Equal(t, 16, blocks[1].Image.Width)
				assert.Equal(t, int64(2), resp.Usage.ImageOutputCount)
				assert.Equal(t, int64(1), resp.Usage.ImageOutputCount2048px)
				assert.Equal(t, int64(32768), resp.Usage.ImageOutputTokens)
				require.Len(t, resp.FieldAudit, 1)
				assert.Equal(t, canonical.FieldAuditKindImageNotDelivered, resp.FieldAudit[0].Kind)
			},
		},
		{
			Name: p + "/encode_response/images", Protocol: p, Endpoint: ep, Direction: DirEncodeResponse,
			Field: "data[] / usage.generated_images", SourceRef: "volcengine docs 82379/1541523",
			NewResponse: imageResp(canonical.ImageContent{Data: samplePNGBase64, MediaType: "image/png", Width: 16, Height: 12}),
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, samplePNGBase64, doc.Get("data.0.b64_json").String())
				assert.Equal(t, "16x12", doc.Get("data.0.size").String())
				assert.Equal(t, int64(1), doc.Get("usage.generated_images").Int())
			},
		},
		{
			Name: p + "/decode_stream/partial_succeeded", Protocol: p, Endpoint: ep, Direction: DirDecodeStream,
			Field: "image_generation.partial_succeeded", SourceRef: "volcengine docs 82379/1824121",
			EventType: "image_generation.partial_succeeded",
			WireBody:  `{"type":"image_generation.partial_succeeded","model":"doubao-seedream-4-5-251128","created":1760000000,"image_index":0,"url":"https://ark.example.com/0.png","size":"2048x2048"}`,
			CheckEvents: func(t *testing.T, events []*canonical.StreamEvent) {
				require.Len(t, events, 1)
				require.Len(t, events[0].MediaDelta, 1)
				assert.Equal(t, "https://ark.example.com/0.png", events[0].MediaDelta[0].Image.URL)
				assert.Equal(t, int64(1), events[0].UsageDelta.ImageOutputCount)
			},
		},
		{
			Name: p + "/decode_stream/partial_failed", Protocol: p, Endpoint: ep, Direction: DirDecodeStream,
			Field: "image_generation.partial_failed", SourceRef: "volcengine docs 82379/1824121",
			EventType: "image_generation.partial_failed",
			WireBody:  `{"type":"image_generation.partial_failed","image_index":1,"error":{"code":"OutputImageSensitiveContentDetected","message":"blocked"}}`,
			CheckEvents: func(t *testing.T, events []*canonical.StreamEvent) {
				require.Len(t, events, 1)
				require.Len(t, events[0].FieldAudit, 1)
				assert.Equal(t, canonical.FieldAuditKindImageNotDelivered, events[0].FieldAudit[0].Kind)
				assert.Zero(t, events[0].UsageDelta.ImageOutputCount)
			},
		},
		{
			Name: p + "/decode_stream/completed_usage", Protocol: p, Endpoint: ep, Direction: DirDecodeStream,
			Field: "image_generation.completed usage", SourceRef: "volcengine docs 82379/1824121",
			EventType: "image_generation.completed",
			WireBody:  `{"type":"image_generation.completed","model":"doubao-seedream-4-5-251128","created":1760000000,"usage":{"generated_images":1,"output_tokens":16384,"total_tokens":16384}}`,
			CheckEvents: func(t *testing.T, events []*canonical.StreamEvent) {
				require.Len(t, events, 1)
				assert.Equal(t, canonical.StreamEventDone, events[0].Type)
				require.NotNil(t, events[0].Usage)
				assert.Equal(t, int64(16384), events[0].Usage.ImageOutputTokens)
			},
		},
		{
			Name: p + "/encode_stream/image_to_partial_succeeded", Protocol: p, Endpoint: ep, Direction: DirEncodeStream,
			Field: "MediaDelta → partial_succeeded", SourceRef: "imagegen/ark.go arkStreamEncoder",
			NewStreamEvent: func() *canonical.StreamEvent {
				img := canonical.ImageContent{Data: samplePNGBase64, MediaType: "image/png", Width: 16, Height: 12}
				return &canonical.StreamEvent{Type: canonical.StreamEventDelta, Model: "gemini-3.1-flash-image", MediaDelta: []canonical.ContentBlock{{Type: canonical.ContentTypeImage, Image: &img}}}
			},
			CheckEncodedEvent: func(t *testing.T, name string, data []byte) {
				assert.Equal(t, "image_generation.partial_succeeded", name)
				assert.Equal(t, samplePNGBase64, gjson.GetBytes(data, "b64_json").String())
				assert.Equal(t, "16x12", gjson.GetBytes(data, "size").String())
			},
		},
		{
			Name: p + "/encode_error/openai_shape", Protocol: p, Endpoint: ep, Direction: DirEncodeResponse,
			Field: "error 信封(经 EncodeResponse 的空响应)", SourceRef: "imagegen/ark.go encodeResponse",
			NewResponse: imageResp(),
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, `[]`, gjson.GetBytes(body, "data").Raw)
				assert.Equal(t, int64(0), gjson.GetBytes(body, "usage.generated_images").Int())
			},
		},
	}
}

func dashScopeImageCases() []ConversionCase {
	const p = "dashscope"
	const sync, async = "dashscope.image.generate", "dashscope.image.generate~async"
	return []ConversionCase{
		{
			Name: p + "/decode_request/qwen_image_edit", Protocol: p, Endpoint: sync, Direction: DirDecodeRequest,
			Field: "input.messages[].content[] / parameters", SourceRef: "help.aliyun.com/zh/model-studio/qwen-image-edit-api",
			WireBody: `{"model":"qwen-image-edit-plus","input":{"messages":[{"role":"user","content":[{"image":"https://example.com/a.png"},{"text":"把天空改成晚霞"}]}]},"parameters":{"n":2,"negative_prompt":"低清晰度","size":"1024*1536","seed":7,"prompt_extend":true,"watermark":false}}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				img := req.Image
				assert.Equal(t, "qwen-image-edit-plus", req.Model)
				assert.Equal(t, "edit", img.Verb)
				assert.Equal(t, "把天空改成晚霞", img.Prompt)
				assert.Equal(t, "低清晰度", img.NegativePrompt)
				assert.Equal(t, "1024x1536", img.Size)
				assert.Equal(t, 2, *img.N)
				assert.True(t, *img.PromptExtend)
				require.Len(t, img.SourceImages, 1)
			},
		},
		{
			Name: p + "/encode_request/sync_from_openai", Protocol: p, Endpoint: sync, Direction: DirEncodeRequest,
			Field: "messages content / size 宽*高", SourceRef: "help.aliyun.com/zh/model-studio/qwen-image-api",
			NewRequest: imageReq("qwen-image-plus", "a red lantern", func(img *canonical.ImageRequest) {
				img.Size, img.N, img.Seed = "1328x1328", intPtr(1), int64Ptr(9)
			}),
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, "a red lantern", doc.Get("input.messages.0.content.0.text").String())
				assert.Equal(t, "1328*1328", doc.Get("parameters.size").String())
				assert.Equal(t, int64(9), doc.Get("parameters.seed").Int())
			},
		},
		{
			Name: p + "/encode_request/async_wanx", Protocol: p, Endpoint: async, Direction: DirEncodeRequest,
			Field: "input.prompt / negative_prompt", SourceRef: "help.aliyun.com/zh/model-studio/text-to-image-v2-api-reference",
			NewRequest: imageReq("wan2.5-t2i-preview", "雪山", func(img *canonical.ImageRequest) {
				img.NegativePrompt, img.AspectRatio, img.Resolution = "人物", "16:9", canonical.ImageResolution1K
			}),
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, "雪山", doc.Get("input.prompt").String())
				assert.Equal(t, "人物", doc.Get("input.negative_prompt").String())
				assert.Equal(t, "1024*576", doc.Get("parameters.size").String())
			},
		},
		{
			Name: p + "/decode_response/sync_urls", Protocol: p, Endpoint: sync, Direction: DirDecodeResponse,
			Field: "output.choices[].message.content[].image / usage.image_count", SourceRef: "help.aliyun.com/zh/model-studio/qwen-image-api",
			WireBody: `{"request_id":"r1","output":{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":[{"image":"https://dashscope-result.example.com/1.png"},{"image":"https://dashscope-result.example.com/2.png"}]}}]},"usage":{"width":1328,"height":1328,"image_count":2}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				blocks := resp.Choices[0].Message.Content
				require.Len(t, blocks, 2)
				assert.Equal(t, "1328x1328", blocks[0].Image.Size)
				require.NotNil(t, blocks[0].Image.ExpiresAt)
				assert.Equal(t, int64(2), resp.Usage.ImageOutputCount)
				assert.Equal(t, int64(2), resp.Usage.ImageOutputCount2048px)
			},
		},
		{
			Name: p + "/decode_response/async_submit", Protocol: p, Endpoint: async, Direction: DirDecodeResponse,
			Field: "output.task_id", SourceRef: "help.aliyun.com/zh/model-studio/text-to-image-v2-api-reference",
			WireBody: `{"request_id":"r2","output":{"task_id":"86ecf553-d340-4e21-af6e-a0c6a421c010","task_status":"PENDING"}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, "86ecf553-d340-4e21-af6e-a0c6a421c010", resp.Resource.ID)
				assert.Equal(t, "PENDING", resp.Resource.Status)
				assert.Empty(t, resp.Choices[0].Message.Content)
			},
		},
		{
			Name: p + "/encode_response/sync_from_base64", Protocol: p, Endpoint: sync, Direction: DirEncodeResponse,
			Field: "content[].image 写 data URL", SourceRef: "imagegen/dashscope.go encodeResponse",
			NewResponse: imageResp(canonical.ImageContent{Data: samplePNGBase64, MediaType: "image/png", Width: 16, Height: 12}),
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, "data:image/png;base64,"+samplePNGBase64, doc.Get("output.choices.0.message.content.0.image").String())
				assert.Equal(t, int64(1), doc.Get("usage.image_count").Int())
				assert.Equal(t, int64(16), doc.Get("usage.width").Int())
			},
		},
	}
}

func miniMaxImageCases() []ConversionCase {
	const p, ep = "minimax", "minimax.image.generate"
	return []ConversionCase{
		{
			Name: p + "/decode_request/image01", Protocol: p, Endpoint: ep, Direction: DirDecodeRequest,
			Field: "aspect_ratio / n / response_format base64 / subject_reference", SourceRef: "platform.minimaxi.com/document/image_generation",
			WireBody: `{"model":"image-01","prompt":"a girl","aspect_ratio":"16:9","response_format":"base64","n":3,"prompt_optimizer":true,"subject_reference":[{"type":"character","image_file":"https://example.com/face.png"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				img := req.Image
				assert.Equal(t, "image-01", req.Model)
				assert.Equal(t, "16:9", img.AspectRatio)
				assert.Equal(t, "b64_json", img.ResponseFormat)
				assert.Equal(t, 3, *img.N)
				require.Len(t, img.SourceImages, 1)
			},
		},
		{
			Name: p + "/encode_request/from_openai_size", Protocol: p, Endpoint: ep, Direction: DirEncodeRequest,
			Field: "size → width / height(8 的倍数)", SourceRef: "platform.minimaxi.com/document/image_generation",
			NewRequest: imageReq("image-01", "cat", func(img *canonical.ImageRequest) { img.Size, img.N = "1030x770", intPtr(12) }),
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, int64(1024), doc.Get("width").Int())
				assert.Equal(t, int64(768), doc.Get("height").Int())
				assert.Equal(t, int64(9), doc.Get("n").Int())
				assert.Equal(t, "base64", doc.Get("response_format").String())
			},
		},
		{
			Name: p + "/decode_response/base64_and_failed", Protocol: p, Endpoint: ep, Direction: DirDecodeResponse,
			Field: "data.image_base64 / metadata.failed_count", SourceRef: "platform.minimaxi.com/document/image_generation",
			WireBody: `{"id":"0391","data":{"image_base64":["` + samplePNGBase64 + `"]},"metadata":{"success_count":"1","failed_count":"1"},"base_resp":{"status_code":0,"status_msg":"success"}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				require.Len(t, resp.Choices[0].Message.Content, 1)
				assert.Equal(t, int64(1), resp.Usage.ImageOutputCount)
				require.Len(t, resp.FieldAudit, 1)
			},
		},
		{
			Name: p + "/decode_response/base_resp_error", Protocol: p, Endpoint: ep, Direction: DirDecodeResponse,
			Field: "base_resp.status_code 非 0", SourceRef: "platform.minimaxi.com/document/image_generation",
			WireBody: `{"base_resp":{"status_code":1026,"status_msg":"input new_sensitive"}}`,
			WantErr:  true,
		},
		{
			Name: p + "/encode_response/urls", Protocol: p, Endpoint: ep, Direction: DirEncodeResponse,
			Field: "data.image_urls / metadata", SourceRef: "platform.minimaxi.com/document/image_generation",
			NewResponse: imageResp(canonical.ImageContent{URL: "https://cdn.example.com/1.jpeg"}),
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, "https://cdn.example.com/1.jpeg", doc.Get("data.image_urls.0").String())
				assert.Equal(t, "1", doc.Get("metadata.success_count").String())
				assert.Equal(t, int64(0), doc.Get("base_resp.status_code").Int())
			},
		},
	}
}

func stabilityCases() []ConversionCase {
	const p = "stability"
	coreBody, coreHeaders := stabilityMultipart(map[string]string{"prompt": "a lighthouse", "negative_prompt": "blurry", "aspect_ratio": "16:9", "seed": "5", "output_format": "webp"}, nil)
	coreHeaders.Set("Accept", "image/*")
	editBody, editHeaders := stabilityMultipart(map[string]string{"prompt": "a red door", "output_format": "png"}, map[string][]byte{"image": samplePNG, "mask": samplePNG})
	editHeaders.Set("Accept", "application/json")
	return []ConversionCase{
		{
			Name: p + "/decode_request/core_multipart", Protocol: p, Endpoint: "stability.image.generate", Direction: DirDecodeRequest,
			Field: "multipart prompt / aspect_ratio / seed / Accept image/*", SourceRef: "platform.stability.ai/docs/api-reference#tag/Generate",
			WireBody: coreBody, WireHeaders: coreHeaders,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				img := req.Image
				assert.Equal(t, "stable-image-core", req.Model)
				assert.Equal(t, "a lighthouse", img.Prompt)
				assert.Equal(t, "blurry", img.NegativePrompt)
				assert.Equal(t, "16:9", img.AspectRatio)
				assert.Equal(t, int64(5), *img.Seed)
				assert.Equal(t, "webp", img.OutputFormat)
				assert.Equal(t, "binary", img.ResponseFormat)
			},
		},
		{
			Name: p + "/decode_request/inpaint", Protocol: p, Endpoint: "stability.image.edit", Direction: DirDecodeRequest,
			Field: "multipart image + mask", SourceRef: "platform.stability.ai/docs/api-reference#tag/Edit",
			WireBody: editBody, WireHeaders: editHeaders,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				img := req.Image
				assert.Equal(t, "edit", img.Verb)
				require.Len(t, img.SourceImages, 1)
				assert.Equal(t, samplePNG, img.SourceImages[0].Inline)
				require.NotNil(t, img.Mask)
				assert.Equal(t, "b64_json", img.ResponseFormat)
			},
		},
		{
			Name: p + "/encode_request/from_openai_size", Protocol: p, Endpoint: "stability.image.generate~ultra", Direction: DirEncodeRequest,
			Field: "size → aspect_ratio / Accept application/json", SourceRef: "platform.stability.ai/docs/api-reference#tag/Generate",
			NewRequest: imageReq("stable-image-ultra", "a dragon", func(img *canonical.ImageRequest) { img.Size, img.OutputFormat = "1792x1024", "jpeg" }),
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Contains(t, string(body), `name="aspect_ratio"`)
				assert.Contains(t, string(body), "16:9")
				assert.Contains(t, string(body), `name="output_format"`)
				assert.Contains(t, string(body), "jpeg")
			},
		},
		{
			Name: p + "/decode_response/json_base64", Protocol: p, Endpoint: "stability.image.generate", Direction: DirDecodeResponse,
			Field: "{image, finish_reason, seed}", SourceRef: "platform.stability.ai/docs/api-reference",
			WireBody:    `{"image":"` + samplePNGBase64 + `","finish_reason":"SUCCESS","seed":5}`,
			WireHeaders: http.Header{"Content-Type": {"application/json"}},
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				require.Len(t, resp.Choices[0].Message.Content, 1)
				img := resp.Choices[0].Message.Content[0].Image
				assert.Equal(t, "image/png", img.MediaType)
				assert.Equal(t, 16, img.Width)
				assert.Equal(t, int64(1), resp.Usage.ImageOutputCount)
			},
		},
		{
			Name: p + "/decode_response/content_filtered", Protocol: p, Endpoint: "stability.image.generate", Direction: DirDecodeResponse,
			Field: "finish_reason CONTENT_FILTERED", SourceRef: "platform.stability.ai/docs/api-reference",
			WireBody:    `{"image":"` + samplePNGBase64 + `","finish_reason":"CONTENT_FILTERED","seed":5}`,
			WireHeaders: http.Header{"Content-Type": {"application/json"}},
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				require.Len(t, resp.FieldAudit, 1)
				assert.Equal(t, canonical.FieldAuditKindImageNotDelivered, resp.FieldAudit[0].Kind)
			},
		},
		{
			Name: p + "/encode_response/json", Protocol: p, Endpoint: "stability.image.generate", Direction: DirEncodeResponse,
			Field: "图片块 → {image}", SourceRef: "platform.stability.ai/docs/api-reference",
			NewResponse: imageResp(canonical.ImageContent{Data: "data:image/png;base64," + samplePNGBase64, MediaType: "image/png"}),
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, samplePNGBase64, gjson.GetBytes(body, "image").String())
				assert.Equal(t, "SUCCESS", gjson.GetBytes(body, "finish_reason").String())
			},
		},
	}
}

func asyncImageCases() []ConversionCase {
	return []ConversionCase{
		{
			Name: "kling/decode_request/image_generation", Protocol: "kling", Endpoint: "kling.image.generate", Direction: DirDecodeRequest,
			Field: "model_name / resolution / n / image", SourceRef: "app.klingai.com document-api imageGeneration",
			WireBody: `{"model_name":"kling-v2","prompt":"a cat astronaut","negative_prompt":"text","resolution":"2k","n":2,"aspect_ratio":"3:4","image":"` + samplePNGBase64 + `","image_reference":"subject"}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				img := req.Image
				assert.Equal(t, "kling-v2", req.Model)
				assert.Equal(t, canonical.ImageResolution2K, img.Resolution)
				assert.Equal(t, "3:4", img.AspectRatio)
				require.Len(t, img.SourceImages, 1)
				assert.Equal(t, samplePNG, img.SourceImages[0].Inline)
				assert.JSONEq(t, `"subject"`, string(img.Extras["image_reference"]))
			},
		},
		{
			Name: "kling/encode_request/raw_base64_reference", Protocol: "kling", Endpoint: "kling.image.generate", Direction: DirEncodeRequest,
			Field: "参考图写裸 base64", SourceRef: "app.klingai.com document-api imageGeneration",
			NewRequest: imageReq("kling-v2", "dog", func(img *canonical.ImageRequest) {
				img.Size = "2048x1152"
				img.SourceImages = []canonical.MediaRef{{Kind: canonical.MediaKindImage, MIMEType: "image/png", Inline: samplePNG}}
			}),
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, samplePNGBase64, doc.Get("image").String())
				assert.Equal(t, "16:9", doc.Get("aspect_ratio").String())
				assert.Equal(t, "2k", doc.Get("resolution").String())
			},
		},
		{
			Name: "kling/decode_response/task_result", Protocol: "kling", Endpoint: "kling.image.get", Direction: DirDecodeResponse,
			Field: "data.task_result.images[]", SourceRef: "app.klingai.com document-api imageGeneration",
			WireBody: `{"code":0,"message":"SUCCEED","request_id":"rq","data":{"task_id":"t1","task_status":"succeed","created_at":1760000000000,"task_result":{"images":[{"index":0,"url":"https://kling.example.com/0.png"}]}}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, "t1", resp.Resource.ID)
				require.Len(t, resp.Choices[0].Message.Content, 1)
				assert.Equal(t, int64(1), resp.Usage.ImageOutputCount)
			},
		},
		{
			Name: "runway/encode_request/ratio_and_references", Protocol: "runway", Endpoint: "runway.image.generate", Direction: DirEncodeRequest,
			Field: "ratio / referenceImages[]", SourceRef: "docs.dev.runwayml.com/api text_to_image",
			NewRequest: imageReq("gen4_image", "@ref1 in a forest", func(img *canonical.ImageRequest) {
				img.Size = "1920x1080"
				img.SourceImages = []canonical.MediaRef{{Kind: canonical.MediaKindImage, SourcePath: "https://example.com/p.png"}}
			}),
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, "1920:1080", doc.Get("ratio").String())
				assert.Equal(t, "@ref1 in a forest", doc.Get("promptText").String())
				assert.Equal(t, "https://example.com/p.png", doc.Get("referenceImages.0.uri").String())
				assert.Equal(t, "ref1", doc.Get("referenceImages.0.tag").String())
			},
		},
		{
			Name: "runway/decode_response/succeeded", Protocol: "runway", Endpoint: "runway.image.generate", Direction: DirDecodeResponse,
			Field: "status / output[]", SourceRef: "docs.dev.runwayml.com/api tasks",
			WireBody: `{"id":"17f20503-6c24-4c16-946b-35dbbce2af2f","status":"SUCCEEDED","createdAt":"2026-10-10T08:00:00Z","output":["https://runway.example.com/a.png"]}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, "SUCCEEDED", resp.Resource.Status)
				assert.Equal(t, int64(1), resp.Usage.ImageOutputCount)
			},
		},
		{
			Name: "replicate/decode_request/model_from_path", Protocol: "replicate", Endpoint: "replicate.image.generate", Direction: DirDecodeRequest,
			Field: "路径里的模型 / input", SourceRef: "replicate.com/docs/reference/http#models.predictions.create",
			WireBody:    `{"input":{"prompt":"a bear","aspect_ratio":"3:2","num_outputs":2,"seed":3,"output_format":"webp","input_image":"https://example.com/a.png","input_image_2":"https://example.com/b.png","safety_tolerance":2}}`,
			WireHeaders: http.Header{"X-Gateway-Request-Path": {"/v1/models/black-forest-labs/flux-2-pro/predictions"}},
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "black-forest-labs/flux-2-pro", req.Model)
				assert.Equal(t, 2, *req.Image.N)
				require.Len(t, req.Image.SourceImages, 2)
				assert.JSONEq(t, `2`, string(req.Image.Extras["safety_tolerance"]))
			},
		},
		{
			Name: "replicate/encode_request/flux2_input_images", Protocol: "replicate", Endpoint: "replicate.image.generate", Direction: DirEncodeRequest,
			Field: "FLUX.2 的 input_image / input_image_2", SourceRef: "aisdk replicate-image-model.ts",
			NewRequest: imageReq("black-forest-labs/flux-2-pro", "mix", func(img *canonical.ImageRequest) {
				img.AspectRatio = "1:1"
				img.SourceImages = []canonical.MediaRef{{SourcePath: "https://example.com/a.png"}, {SourcePath: "https://example.com/b.png"}}
			}),
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, "https://example.com/a.png", doc.Get("input.input_image").String())
				assert.Equal(t, "https://example.com/b.png", doc.Get("input.input_image_2").String())
				assert.Equal(t, "1:1", doc.Get("input.aspect_ratio").String())
			},
		},
		{
			Name: "replicate/decode_response/succeeded_inline", Protocol: "replicate", Endpoint: "replicate.image.generate", Direction: DirDecodeResponse,
			Field: "Prefer: wait 的终态应答", SourceRef: "replicate.com/docs/topics/predictions/create-a-prediction",
			WireBody: `{"id":"q1","model":"black-forest-labs/flux-schnell","status":"succeeded","created_at":"2026-10-10T08:00:00.1Z","output":["https://replicate.delivery/a.webp","https://replicate.delivery/b.webp"]}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				require.Len(t, resp.Choices[0].Message.Content, 2)
				assert.Equal(t, int64(2), resp.Usage.ImageOutputCount)
			},
		},
		{
			Name: "fal/decode_request/flux_dev", Protocol: "fal", Endpoint: "fal.image.generate~app", Direction: DirDecodeRequest,
			Field: "image_size / num_images / 路径里的模型", SourceRef: "fal.ai/models/fal-ai/flux/dev/api",
			WireBody:    `{"prompt":"a duck","image_size":"landscape_16_9","num_images":2,"seed":11,"enable_safety_checker":true}`,
			WireHeaders: http.Header{"X-Gateway-Request-Path": {"/fal-ai/flux/dev"}},
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "fal-ai/flux/dev", req.Model)
				assert.Equal(t, "1024x576", req.Image.Size)
				assert.Equal(t, 2, *req.Image.N)
				assert.JSONEq(t, `true`, string(req.Image.Extras["enable_safety_checker"]))
			},
		},
		{
			Name: "fal/decode_response/queue_submit", Protocol: "fal", Endpoint: "fal.image.generate", Direction: DirDecodeResponse,
			Field: "request_id", SourceRef: "fal.ai/docs/model-apis/model-endpoints/queue",
			WireBody: `{"request_id":"764cabcf-b745-4b3e-ae38-1200304cf45b","response_url":"https://queue.fal.run/fal-ai/recraft-v3/requests/764cabcf-b745-4b3e-ae38-1200304cf45b","status_url":"https://queue.fal.run/fal-ai/recraft-v3/requests/764cabcf-b745-4b3e-ae38-1200304cf45b/status"}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, "764cabcf-b745-4b3e-ae38-1200304cf45b", resp.Resource.ID)
				assert.Equal(t, "IN_QUEUE", resp.Resource.Status)
			},
		},
		{
			Name: "fal/decode_response/result_nsfw", Protocol: "fal", Endpoint: "fal.image.get", Direction: DirDecodeResponse,
			Field: "images[] / has_nsfw_concepts[]", SourceRef: "fal.ai/models/fal-ai/flux/dev/api",
			WireBody: `{"images":[{"url":"https://v3.fal.media/a.jpg","width":1024,"height":768,"content_type":"image/jpeg"}],"seed":11,"has_nsfw_concepts":[true]}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				img := resp.Choices[0].Message.Content[0].Image
				assert.Equal(t, "image/jpeg", img.MediaType)
				assert.Equal(t, 1024, img.Width)
				assert.Equal(t, int64(1), resp.Usage.ImageOutputCount)
				assert.Equal(t, int64(787), resp.Usage.ImageOutputMegapixelMillis)
				require.Len(t, resp.FieldAudit, 1)
			},
		},
		{
			Name: "aliyun_yike/decode_request/image_input", Protocol: "aliyun_yike", Endpoint: "aliyun_yike.image.generate", Direction: DirDecodeRequest,
			Field: "Prompt / Medias[].URL", SourceRef: "alibabacloud-go/yike-20260707 SubmitImageGenerationJob",
			WireBody: `{"Prompt":"a bamboo forest at dawn","Medias":[{"Type":"image","URL":"https://example.com/ref.png"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.NotNil(t, req.Image)
				assert.Equal(t, "a bamboo forest at dawn", req.Image.Prompt)
				require.Len(t, req.Image.SourceImages, 1)
				assert.Equal(t, "https://example.com/ref.png", req.Image.SourceImages[0].SourcePath)
			},
		},
		{
			Name: "aliyun_yike/decode_response/task_result", Protocol: "aliyun_yike", Endpoint: "aliyun_yike.image.get", Direction: DirDecodeResponse,
			Field: "ImageGenerationJob.Output", SourceRef: "alibabacloud-go/yike-20260707 GetImageGenerationJob",
			WireBody: `{"RequestId":"req-yike-1","ImageGenerationJob":{"JobId":"job-yike-img-1","Status":"Finished","Model":"wan-image-v1","Output":"{\"Medias\":[{\"MediaId\":\"m-1\",\"OutputUrl\":\"https://yike.example.com/0.png\"}]}"}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, "job-yike-img-1", resp.Resource.ID)
				assert.Equal(t, "Finished", resp.Resource.Status)
				assert.Equal(t, "req-yike-1", resp.ProviderResponseID)
				require.Len(t, resp.Choices[0].Message.Content, 1)
				assert.Equal(t, "https://yike.example.com/0.png", resp.Choices[0].Message.Content[0].Image.URL)
				assert.Equal(t, int64(1), resp.Usage.ImageOutputCount)
			},
		},
		{
			Name: "aliyun_yike/encode_response/task_result", Protocol: "aliyun_yike", Endpoint: "aliyun_yike.image.get", Direction: DirEncodeResponse,
			Field: "ImageGenerationJob.Output JSON string", SourceRef: "alibabacloud-go/yike-20260707 GetImageGenerationJob",
			NewResponse: func() *canonical.Response {
				resp := imageResp(canonical.ImageContent{URL: "https://yike.example.com/1.png", MediaType: "image/png"})()
				resp.ID = "job-yike-img-2"
				resp.Model = "wan-image-v1"
				resp.ProviderResponseID = "req-yike-2"
				resp.Resource.ID = "job-yike-img-2"
				resp.Resource.Status = "Finished"
				return resp
			},
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, "req-yike-2", doc.Get("RequestId").String())
				assert.Equal(t, "job-yike-img-2", doc.Get("ImageGenerationJob.JobId").String())
				assert.Equal(t, "Finished", doc.Get("ImageGenerationJob.Status").String())
				outDoc := gjson.Parse(doc.Get("ImageGenerationJob.Output").String())
				assert.Equal(t, "https://yike.example.com/1.png", outDoc.Get("Medias.0.OutputUrl").String())
			},
		},
	}
}

func imageGenCrossCases() []ConversionCase {
	headers := http.Header{"X-Gateway-Request-Path": {"/v1/images/generations"}}
	openAIBody := `{"model":"m","prompt":"a koi pond","n":2,"size":"1536x1024","quality":"high"}`
	return []ConversionCase{
		{
			Name: "cross/openaicompat_images_to_ark", Protocol: "openaicompat", Endpoint: "openai.image.generate", TargetProtocol: "ark", TargetEndpoint: "ark.image.generate",
			Direction: DirCrossRequest, Field: "Images → Seedream", SourceRef: "issue #1129 §5",
			WireBody: openAIBody, WireHeaders: headers,
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, "a koi pond", doc.Get("prompt").String())
				assert.Equal(t, "1536x1024", doc.Get("size").String())
				assert.Equal(t, int64(2), doc.Get("sequential_image_generation_options.max_images").Int())
			},
		},
		{
			Name: "cross/openaicompat_images_to_dashscope", Protocol: "openaicompat", Endpoint: "openai.image.generate", TargetProtocol: "dashscope", TargetEndpoint: "dashscope.image.generate",
			Direction: DirCrossRequest, Field: "Images → 千问图像", SourceRef: "issue #1129 §5",
			WireBody: openAIBody, WireHeaders: headers,
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, "1536*1024", doc.Get("parameters.size").String())
				assert.Equal(t, int64(2), doc.Get("parameters.n").Int())
			},
		},
		{
			Name: "cross/openaicompat_images_to_minimax", Protocol: "openaicompat", Endpoint: "openai.image.generate", TargetProtocol: "minimax", TargetEndpoint: "minimax.image.generate",
			Direction: DirCrossRequest, Field: "Images → MiniMax", SourceRef: "issue #1129 §5",
			WireBody: openAIBody, WireHeaders: headers,
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, int64(1536), doc.Get("width").Int())
				assert.Equal(t, int64(2), doc.Get("n").Int())
			},
		},
		{
			Name: "cross/openaicompat_images_to_stability", Protocol: "openaicompat", Endpoint: "openai.image.generate", TargetProtocol: "stability", TargetEndpoint: "stability.image.generate",
			Direction: DirCrossRequest, Field: "Images → Stable Image Core", SourceRef: "issue #1129 §5",
			WireBody: openAIBody, WireHeaders: headers,
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Contains(t, string(body), "3:2")
				assert.Contains(t, string(body), "a koi pond")
			},
		},
		{
			Name: "cross/openaicompat_images_to_kling", Protocol: "openaicompat", Endpoint: "openai.image.generate", TargetProtocol: "kling", TargetEndpoint: "kling.image.generate",
			Direction: DirCrossRequest, Field: "Images → 可灵", SourceRef: "issue #1129 §5",
			WireBody: openAIBody, WireHeaders: headers,
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, "3:2", doc.Get("aspect_ratio").String())
				assert.Equal(t, "2k", doc.Get("resolution").String())
				assert.Equal(t, int64(2), doc.Get("n").Int())
			},
		},
		{
			Name: "cross/openaicompat_images_to_fal", Protocol: "openaicompat", Endpoint: "openai.image.generate", TargetProtocol: "fal", TargetEndpoint: "fal.image.generate~app",
			Direction: DirCrossRequest, Field: "Images → fal", SourceRef: "issue #1129 §5",
			WireBody: openAIBody, WireHeaders: headers,
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, int64(1536), doc.Get("image_size.width").Int())
				assert.Equal(t, int64(2), doc.Get("num_images").Int())
			},
		},
		{
			Name: "cross/openaicompat_images_to_replicate", Protocol: "openaicompat", Endpoint: "openai.image.generate", TargetProtocol: "replicate", TargetEndpoint: "replicate.image.generate",
			Direction: DirCrossRequest, Field: "Images → Replicate", SourceRef: "issue #1129 §5",
			WireBody: openAIBody, WireHeaders: headers,
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, "1536x1024", doc.Get("input.size").String())
				assert.Equal(t, int64(2), doc.Get("input.num_outputs").Int())
			},
		},
		{
			Name: "cross/openaicompat_images_to_runway", Protocol: "openaicompat", Endpoint: "openai.image.generate", TargetProtocol: "runway", TargetEndpoint: "runway.image.generate",
			Direction: DirCrossRequest, Field: "Images → Runway", SourceRef: "issue #1129 §5",
			WireBody: openAIBody, WireHeaders: headers,
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "1440:1080", gjson.GetBytes(body, "ratio").String())
			},
		},
		{
			Name: "cross/openaicompat_images_to_vertex_imagen", Protocol: "openaicompat", Endpoint: "openai.image.generate", TargetProtocol: "gemini", TargetEndpoint: "google.image.generate~vertex",
			Direction: DirCrossRequest, Field: "Images → Vertex Imagen predict", SourceRef: "issue #1129 S3",
			WireBody: openAIBody, WireHeaders: headers,
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, "a koi pond", doc.Get("instances.0.prompt").String())
				assert.Equal(t, int64(2), doc.Get("parameters.sampleCount").Int())

				assert.Equal(t, "4:3", doc.Get("parameters.aspectRatio").String())
				assert.False(t, doc.Get("contents").Exists(), "Imagen takes a predict body, not generateContent")
			},
		},
		{
			Name: "cross/ark_to_openaicompat_images", Protocol: "ark", Endpoint: "ark.image.generate", TargetProtocol: "openaicompat",
			Direction: DirCrossRequest, Field: "Seedream → Images", SourceRef: "issue #1129 §5",
			WireBody: `{"model":"m","prompt":"two cats","size":"1024x1024","sequential_image_generation":"auto","sequential_image_generation_options":{"max_images":2}}`,
			CheckJSON: func(t *testing.T, body []byte) {
				doc := gjson.ParseBytes(body)
				assert.Equal(t, "two cats", doc.Get("prompt").String())
				assert.Equal(t, int64(2), doc.Get("n").Int())
				assert.Equal(t, "1024x1024", doc.Get("size").String())
			},
		},
	}
}
