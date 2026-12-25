package gemini

import (
	"encoding/base64"
	"net/http"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func TestNanoBanana3_8KBackgroundTaskRoundTrip(t *testing.T) {
	a := NewAdapter()
	reqBody := []byte(`{
		"contents":[{"role":"user","parts":[{"text":"Generate a layered poster"}]}],
		"generationConfig":{
			"responseModalities":["TEXT","IMAGE"],
			"imageConfig":{
				"aspectRatio":"3:4",
				"imageSize":"8K",
				"background":"TRANSPARENT",
				"task":"SVG_LAYERING"
			}
		}
	}`)
	req, err := a.DecodeRequest(reqBody, nil)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Image == nil {
		t.Fatal("expected req.Image")
	}
	if req.Image.Resolution != canonical.ImageResolution8K {
		t.Fatalf("Resolution = %q, want 8K", req.Image.Resolution)
	}
	if req.Image.Background != "transparent" {
		t.Fatalf("Background = %q, want transparent", req.Image.Background)
	}
	var task string
	if err := sonic.Unmarshal(req.Image.Extras["task"], &task); err != nil || task != "SVG_LAYERING" {
		t.Fatalf("task extra = %q, err = %v", task, err)
	}
	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var wire geminiRequest
	if err := sonic.Unmarshal(encoded, &wire); err != nil {
		t.Fatalf("unmarshal encoded: %v", err)
	}
	ic := wire.GenerationConfig.ImageConfig
	if ic == nil || ic.ImageSize != "8K" || ic.Background != "TRANSPARENT" || ic.Task != "SVG_LAYERING" {
		t.Fatalf("encoded imageConfig = %+v", ic)
	}
	for _, entry := range req.FieldAudit {
		if entry.WireName == "background" {
			t.Fatalf("unexpected lossy audit for background: %+v", entry)
		}
	}
}

func TestNanoBanana3_LayerDecompositionAndSVGLayering(t *testing.T) {
	a := NewAdapter()
	// 1x1 valid PNG (89 50 4E 47 ...)
	pngB64 := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	svgB64 := base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><g id="layer1"><text>PARIS</text></g></svg>`))

	t.Run("layer decomposition counts every raster PNG layer", func(t *testing.T) {
		respBody := []byte(`{
			"candidates":[{"content":{"role":"model","parts":[
				{"inlineData":{"mimeType":"image/png","data":"` + pngB64 + `"}},
				{"inlineData":{"mimeType":"image/png","data":"` + pngB64 + `"}},
				{"inlineData":{"mimeType":"image/png","data":"` + pngB64 + `"}},
				{"inlineData":{"mimeType":"image/png","data":"` + pngB64 + `"}}
			]},"finishReason":"STOP"}],
			"usageMetadata":{"promptTokenCount":120,"candidatesTokenCount":6720,"totalTokenCount":6840,"candidatesTokensDetails":[{"modality":"IMAGE","tokenCount":6720}]}
		}`)
		resp, err := a.DecodeResponse(respBody, nil)
		if err != nil {
			t.Fatalf("DecodeResponse: %v", err)
		}
		if resp.Usage.ImageOutputCount != 4 {
			t.Fatalf("ImageOutputCount = %d, want 4", resp.Usage.ImageOutputCount)
		}
		if len(resp.Choices) == 0 || len(resp.Choices[0].Message.Content) != 4 {
			t.Fatalf("content parts = %+v, want 4", resp.Choices)
		}
		for i, blk := range resp.Choices[0].Message.Content {
			if blk.Image == nil || blk.Image.MediaType != "image/png" {
				t.Fatalf("part[%d] = %+v, want image/png", i, blk)
			}
		}
	})

	t.Run("SVG layering preserves image/svg+xml MIME without double-billing raster count", func(t *testing.T) {
		respBody := []byte(`{
			"candidates":[{"content":{"role":"model","parts":[
				{"inlineData":{"mimeType":"image/svg+xml","data":"` + svgB64 + `"}},
				{"inlineData":{"mimeType":"image/png","data":"` + pngB64 + `"}}
			]},"finishReason":"STOP"}],
			"usageMetadata":{"promptTokenCount":95,"candidatesTokenCount":3200,"totalTokenCount":3295,"candidatesTokensDetails":[{"modality":"TEXT","tokenCount":1520},{"modality":"IMAGE","tokenCount":1680}]}
		}`)
		resp, err := a.DecodeResponse(respBody, nil)
		if err != nil {
			t.Fatalf("DecodeResponse: %v", err)
		}
		if resp.Usage.ImageOutputCount != 1 {
			t.Fatalf("ImageOutputCount = %d, want 1 (SVG must not double-count flattened PNG)", resp.Usage.ImageOutputCount)
		}
		if resp.Usage.ImageOutputTokens != 1680 || resp.Usage.OutputTokens != 3200 {
			t.Fatalf("tokens = %+v", resp.Usage)
		}
		if len(resp.Choices) == 0 || len(resp.Choices[0].Message.Content) != 2 {
			t.Fatalf("content parts = %+v, want 2", resp.Choices)
		}
		parts := resp.Choices[0].Message.Content
		if parts[0].Image == nil || parts[0].Image.MediaType != "image/svg+xml" {
			t.Fatalf("part[0] MediaType = %+v, want image/svg+xml", parts[0].Image)
		}
		if parts[1].Image == nil || parts[1].Image.MediaType != "image/png" {
			t.Fatalf("part[1] MediaType = %+v, want image/png", parts[1].Image)
		}
	})
}

func TestGeminiImageParamsOfficialAlignment(t *testing.T) {
	pngB64 := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	devAdapter, err := protocol.BindEndpoint(NewAdapter(), "google.conversation.gemini_generate_content.create")
	if err != nil {
		t.Fatalf("bind dev endpoint: %v", err)
	}
	vertexAdapter, err := protocol.BindEndpoint(NewAdapter(), "google.conversation.gemini_generate_content.create~vertex")
	if err != nil {
		t.Fatalf("bind vertex endpoint: %v", err)
	}
	hdrs := http.Header{"X-Gateway-Request-Path": []string{"/v1beta/models/gemini-nano-banana-3:generateContent"}}

	t.Run("task=UPSCALE without responseModalities preserves task, imageSize, and text without injecting responseModalities", func(t *testing.T) {
		body := []byte(`{
			"contents":[{"role":"user","parts":[{"text":"make sharper"},{"inlineData":{"mimeType":"image/png","data":"` + pngB64 + `"}}]}],
			"generationConfig":{"imageConfig":{"task":"UPSCALE","imageSize":"1K"}}
		}`)
		req, err := devAdapter.DecodeRequest(body, hdrs)
		if err != nil {
			t.Fatalf("DecodeRequest: %v", err)
		}
		if req.Image == nil {
			t.Fatal("expected req.Image when imageConfig is set without responseModalities")
		}
		encoded, err := devAdapter.EncodeRequest(req)
		if err != nil {
			t.Fatalf("EncodeRequest: %v", err)
		}
		doc := gjson.ParseBytes(encoded)
		if got := doc.Get("generationConfig.imageConfig.task").String(); got != "UPSCALE" {
			t.Fatalf("task = %q, want UPSCALE; body=%s", got, encoded)
		}
		if got := doc.Get("generationConfig.imageConfig.imageSize").String(); got != "1K" {
			t.Fatalf("imageSize = %q, want 1K; body=%s", got, encoded)
		}
		if doc.Get("generationConfig.responseModalities").Exists() {
			t.Fatalf("responseModalities should not be injected for native imageConfig-only Gemini request; body=%s", encoded)
		}
		if got := doc.Get("contents.0.parts.0.text").String(); got != "make sharper" {
			t.Fatalf("text part = %q, want make sharper; body=%s", got, encoded)
		}
	})

	t.Run("background=TRANSPARENT + image/png uses responseFormat.image.mimeType on Gemini Dev API and imageOutputOptions on Vertex", func(t *testing.T) {
		body := []byte(`{
			"contents":[{"role":"user","parts":[{"text":"a transparent sticker"}]}],
			"generationConfig":{
				"responseModalities":["IMAGE"],
				"seed":42,
				"imageConfig":{"background":"TRANSPARENT","aspectRatio":"1:4","imageSize":"256x256"},
				"responseFormat":{"image":{"mimeType":"IMAGE_PNG","delivery":"INLINE"}}
			}
		}`)
		req, err := devAdapter.DecodeRequest(body, hdrs)
		if err != nil {
			t.Fatalf("DecodeRequest: %v", err)
		}
		if req.Seed == nil || *req.Seed != 42 {
			t.Fatalf("req.Seed = %v, want 42", req.Seed)
		}
		if req.Image == nil || req.Image.OutputFormat != "png" || req.Image.Background != "transparent" {
			t.Fatalf("req.Image = %+v", req.Image)
		}

		devEncoded, err := devAdapter.EncodeRequest(req)
		if err != nil {
			t.Fatalf("dev EncodeRequest: %v", err)
		}
		devDoc := gjson.ParseBytes(devEncoded)
		if got := devDoc.Get("generationConfig.responseModalities").Raw; got != `["IMAGE"]` {
			t.Fatalf("responseModalities = %s, want [\"IMAGE\"]; body=%s", got, devEncoded)
		}
		if got := devDoc.Get("generationConfig.seed").Int(); got != 42 {
			t.Fatalf("seed = %d, want 42; body=%s", got, devEncoded)
		}
		if got := devDoc.Get("generationConfig.imageConfig.background").String(); got != "TRANSPARENT" {
			t.Fatalf("background = %q, want TRANSPARENT", got)
		}
		if got := devDoc.Get("generationConfig.imageConfig.imageSize").String(); got != "256x256" {
			t.Fatalf("imageSize = %q, want 256x256", got)
		}
		if got := devDoc.Get("generationConfig.imageConfig.aspectRatio").String(); got != "1:4" {
			t.Fatalf("aspectRatio = %q, want 1:4", got)
		}
		if devDoc.Get("generationConfig.imageConfig.outputMimeType").Exists() || devDoc.Get("generationConfig.imageConfig.imageOutputOptions").Exists() {
			t.Fatalf("Gemini Dev API must not emit Vertex-only outputMimeType/imageOutputOptions; body=%s", devEncoded)
		}
		if got := devDoc.Get("generationConfig.responseFormat.image.mimeType").String(); got != "IMAGE_PNG" {
			t.Fatalf("responseFormat.image.mimeType = %q, want IMAGE_PNG; body=%s", got, devEncoded)
		}
		if got := devDoc.Get("generationConfig.responseFormat.image.delivery").String(); got != "INLINE" {
			t.Fatalf("responseFormat.image.delivery = %q, want INLINE; body=%s", got, devEncoded)
		}
		for _, entry := range req.FieldAudit {
			if entry.Kind == canonical.FieldAuditKindLossy && entry.WireName == "seed" {
				t.Fatalf("unexpected lossy audit for seed: %+v", entry)
			}
		}

		// Same canonical request encoded for Vertex AI uses imageOutputOptions.mimeType (not outputMimeType).
		vertexEncoded, err := vertexAdapter.EncodeRequest(req)
		if err != nil {
			t.Fatalf("vertex EncodeRequest: %v", err)
		}
		vDoc := gjson.ParseBytes(vertexEncoded)
		if got := vDoc.Get("generationConfig.imageConfig.imageOutputOptions.mimeType").String(); got != "image/png" {
			t.Fatalf("vertex imageOutputOptions.mimeType = %q, want image/png; body=%s", got, vertexEncoded)
		}
		if vDoc.Get("generationConfig.imageConfig.outputMimeType").Exists() {
			t.Fatalf("vertex must not emit client-only outputMimeType; body=%s", vertexEncoded)
		}
	})

	t.Run("parts[].imageMetadata.referenceType round-trips in camelCase and snake_case", func(t *testing.T) {
		for name, body := range map[string]string{
			"camelCase": `{
				"contents":[{"role":"user","parts":[
					{"inlineData":{"mimeType":"image/png","data":"` + pngB64 + `"},"imageMetadata":{"referenceType":"BASE_IMAGE"}},
					{"inlineData":{"mimeType":"image/png","data":"` + pngB64 + `"},"imageMetadata":{"referenceType":"MASK"}},
					{"text":"replace masked region"}
				]}],
				"generationConfig":{"responseModalities":["IMAGE"]}
			}`,
			"snake_case": `{
				"contents":[{"role":"user","parts":[
					{"inline_data":{"mime_type":"image/png","data":"` + pngB64 + `"},"image_metadata":{"reference_type":"BASE_IMAGE"}},
					{"inline_data":{"mime_type":"image/png","data":"` + pngB64 + `"},"image_metadata":{"reference_type":"MASK"}},
					{"text":"replace masked region"}
				]}],
				"generation_config":{"response_modalities":["IMAGE"]}
			}`,
		} {
			t.Run(name, func(t *testing.T) {
				req, err := devAdapter.DecodeRequest([]byte(body), hdrs)
				if err != nil {
					t.Fatalf("DecodeRequest: %v", err)
				}
				if len(req.Messages) != 1 || len(req.Messages[0].Content) != 3 {
					t.Fatalf("messages = %+v", req.Messages)
				}
				if req.Messages[0].Content[0].Image.ReferenceType != "BASE_IMAGE" || req.Messages[0].Content[1].Image.ReferenceType != "MASK" {
					t.Fatalf("reference types = %q, %q", req.Messages[0].Content[0].Image.ReferenceType, req.Messages[0].Content[1].Image.ReferenceType)
				}
				encoded, err := devAdapter.EncodeRequest(req)
				if err != nil {
					t.Fatalf("EncodeRequest: %v", err)
				}
				doc := gjson.ParseBytes(encoded)
				if got := doc.Get("contents.0.parts.0.imageMetadata.referenceType").String(); got != "BASE_IMAGE" {
					t.Fatalf("encoded part[0] referenceType = %q; body=%s", got, encoded)
				}
				if got := doc.Get("contents.0.parts.1.imageMetadata.referenceType").String(); got != "MASK" {
					t.Fatalf("encoded part[1] referenceType = %q; body=%s", got, encoded)
				}
			})
		}
	})

	t.Run("SDK outputMimeType on Gemini Dev API translates to responseFormat.image.mimeType", func(t *testing.T) {
		body := []byte(`{
			"contents":[{"role":"user","parts":[{"text":"transparent icon"}]}],
			"generationConfig":{
				"responseModalities":["TEXT","IMAGE"],
				"imageConfig":{"background":"TRANSPARENT","outputMimeType":"image/png"}
			}
		}`)
		req, err := devAdapter.DecodeRequest(body, hdrs)
		if err != nil {
			t.Fatalf("DecodeRequest: %v", err)
		}
		encoded, err := devAdapter.EncodeRequest(req)
		if err != nil {
			t.Fatalf("EncodeRequest: %v", err)
		}
		doc := gjson.ParseBytes(encoded)
		if doc.Get("generationConfig.imageConfig.outputMimeType").Exists() {
			t.Fatalf("outputMimeType must not appear on Gemini Dev API wire body: %s", encoded)
		}
		if got := doc.Get("generationConfig.imageConfig.background").String(); got != "TRANSPARENT" {
			t.Fatalf("background = %q, want TRANSPARENT", got)
		}
		if got := doc.Get("generationConfig.responseFormat.image.mimeType").String(); got != "IMAGE_PNG" {
			t.Fatalf("responseFormat.image.mimeType = %q, want IMAGE_PNG; body=%s", got, encoded)
		}
	})

	t.Run("responseFormat.image.imageSize IMAGE_SIZE_EIGHT_K round-trips cleanly", func(t *testing.T) {
		body := []byte(`{
			"contents":[{"role":"user","parts":[{"text":"8k landscape"}]}],
			"generationConfig":{
				"responseModalities":["IMAGE"],
				"responseFormat":{"image":{"imageSize":"IMAGE_SIZE_EIGHT_K","aspectRatio":"ASPECT_RATIO_ONE_BY_FOUR"}}
			}
		}`)
		req, err := devAdapter.DecodeRequest(body, hdrs)
		if err != nil {
			t.Fatalf("DecodeRequest: %v", err)
		}
		if req.Image == nil || req.Image.Resolution != canonical.ImageResolution8K {
			t.Fatalf("Resolution = %+v, want 8K", req.Image)
		}
		if req.Image.AspectRatio != "1:4" {
			t.Fatalf("AspectRatio = %q, want 1:4", req.Image.AspectRatio)
		}
		encoded, err := devAdapter.EncodeRequest(req)
		if err != nil {
			t.Fatalf("EncodeRequest: %v", err)
		}
		doc := gjson.ParseBytes(encoded)
		if got := doc.Get("generationConfig.responseFormat.image.imageSize").String(); got != "IMAGE_SIZE_EIGHT_K" {
			t.Fatalf("responseFormat.image.imageSize = %q, want IMAGE_SIZE_EIGHT_K; body=%s", got, encoded)
		}
		if got := doc.Get("generationConfig.responseFormat.image.aspectRatio").String(); got != "ASPECT_RATIO_ONE_BY_FOUR" {
			t.Fatalf("responseFormat.image.aspectRatio = %q, want ASPECT_RATIO_ONE_BY_FOUR; body=%s", got, encoded)
		}
		// Fresh canonical 8K request without response_format style encodes to generationConfig.imageConfig.imageSize = "8K".
		freshEncoded, err := devAdapter.EncodeRequest(&canonical.Request{
			Model:     "gemini-nano-banana-3",
			Operation: canonical.OperationGenerate,
			Messages: []canonical.Message{{
				Role:    canonical.RoleUser,
				Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "8k landscape"}},
			}},
			Image: &canonical.ImageRequest{
				Verb:        canonical.ImageVerbGenerate,
				Resolution:  canonical.ImageResolution8K,
				AspectRatio: "1:4",
			},
		})
		if err != nil {
			t.Fatalf("EncodeRequest fresh 8K: %v", err)
		}
		if got := gjson.GetBytes(freshEncoded, "generationConfig.imageConfig.imageSize").String(); got != "8K" {
			t.Fatalf("imageConfig.imageSize = %q, want 8K; body=%s", got, freshEncoded)
		}
	})

	t.Run("typed Task field and transparent PNG enforcement never emits JPEG+TRANSPARENT", func(t *testing.T) {
		req := &canonical.Request{
			Model:     "gemini-nano-banana-3",
			Operation: canonical.OperationGenerate,
			Messages: []canonical.Message{{
				Role:    canonical.RoleUser,
				Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "layered icon"}},
			}},
			Image: &canonical.ImageRequest{
				Verb:         canonical.ImageVerbGenerate,
				Prompt:       "layered icon",
				Task:         "svg_layering",
				Background:   "transparent",
				OutputFormat: "jpeg",
				Resolution:   canonical.ImageResolution8K,
			},
		}
		devEncoded, err := devAdapter.EncodeRequest(req)
		if err != nil {
			t.Fatalf("dev EncodeRequest: %v", err)
		}
		devDoc := gjson.ParseBytes(devEncoded)
		if got := devDoc.Get("generationConfig.imageConfig.task").String(); got != "SVG_LAYERING" {
			t.Fatalf("task = %q, want SVG_LAYERING; body=%s", got, devEncoded)
		}
		if got := devDoc.Get("generationConfig.imageConfig.background").String(); got != "TRANSPARENT" {
			t.Fatalf("background = %q, want TRANSPARENT", got)
		}
		if got := devDoc.Get("generationConfig.responseFormat.image.mimeType").String(); got != "IMAGE_PNG" {
			t.Fatalf("responseFormat.image.mimeType = %q, want IMAGE_PNG (never JPEG with TRANSPARENT); body=%s", got, devEncoded)
		}
		var sawLossy bool
		for _, a := range req.FieldAudit {
			if a.Kind == canonical.FieldAuditKindLossy && a.WirePath == "$.image.output_format" {
				sawLossy = true
			}
		}
		if !sawLossy {
			t.Fatalf("expected lossy audit when coercing jpeg->png for transparent; got %+v", req.FieldAudit)
		}

		// Vertex must also coerce jpeg->image/png when transparent.
		reqVertex := *req
		reqVertex.FieldAudit = nil
		vertexEncoded, err := vertexAdapter.EncodeRequest(&reqVertex)
		if err != nil {
			t.Fatalf("vertex EncodeRequest: %v", err)
		}
		if got := gjson.GetBytes(vertexEncoded, "generationConfig.imageConfig.imageOutputOptions.mimeType").String(); got != "image/png" {
			t.Fatalf("vertex mimeType = %q, want image/png; body=%s", got, vertexEncoded)
		}

		// Decode back confirms typed Task is populated alongside Extras["task"].
		decoded, err := devAdapter.DecodeRequest(devEncoded, hdrs)
		if err != nil {
			t.Fatalf("DecodeRequest: %v", err)
		}
		if decoded.Image == nil || decoded.Image.Task != "svg_layering" {
			t.Fatalf("decoded.Image.Task = %+v, want svg_layering", decoded.Image)
		}
	})

	t.Run("gif on Gemini Dev and Vertex records clear lossy handling", func(t *testing.T) {
		for name, adapter := range map[string]protocol.Adapter{"dev": devAdapter, "vertex": vertexAdapter} {
			t.Run(name, func(t *testing.T) {
				frames := 6
				req := &canonical.Request{
					Model:     "gemini-nano-banana-3",
					Operation: canonical.OperationGenerate,
					Messages:  []canonical.Message{{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "loop"}}}},
					Image: &canonical.ImageRequest{
						Verb:         canonical.ImageVerbGenerate,
						Prompt:       "loop",
						OutputFormat: "gif",
						FrameCount:   &frames,
					},
				}
				encoded, err := adapter.EncodeRequest(req)
				if err != nil {
					t.Fatalf("EncodeRequest: %v", err)
				}
				doc := gjson.ParseBytes(encoded)
				if doc.Get("generationConfig.responseFormat.image.mimeType").Exists() || doc.Get("generationConfig.imageConfig.imageOutputOptions.mimeType").Exists() {
					t.Fatalf("gif must not emit mimeType on Gemini; body=%s", encoded)
				}
				lossyPaths := map[string]bool{}
				for _, a := range req.FieldAudit {
					if a.Kind == canonical.FieldAuditKindLossy {
						lossyPaths[a.WirePath] = true
					}
				}
				if !lossyPaths["$.image.output_format"] || !lossyPaths["$.image.frame_count"] {
					t.Fatalf("expected lossy audit for output_format & frame_count; got %+v", req.FieldAudit)
				}
			})
		}
	})

	t.Run("multi-layer RGBA and SVG_LAYERING annotate layer metadata and bill accurately", func(t *testing.T) {
		pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\nIDATx\x9cc\x00\x01\x00\x00\x05\x00\x01\r\n-\xb4\x00\x00\x00\x00IEND\xaeB`\x82")
		layerB64 := base64.StdEncoding.EncodeToString(pngBytes)
		multiBody := []byte(`{"candidates":[{"content":{"role":"model","parts":[` +
			`{"inlineData":{"mimeType":"image/png","data":"` + layerB64 + `"}},` +
			`{"inlineData":{"mimeType":"image/png","data":"` + layerB64 + `"}},` +
			`{"inlineData":{"mimeType":"image/png","data":"` + layerB64 + `"}}` +
			`]},"finishReason":"STOP"}]}`)
		resp, err := devAdapter.DecodeResponse(multiBody, nil)
		if err != nil {
			t.Fatalf("DecodeResponse multi-layer: %v", err)
		}
		if len(resp.Choices) != 1 || len(resp.Choices[0].Message.Content) != 3 {
			t.Fatalf("resp.Choices = %+v, want 1 choice with 3 blocks", resp.Choices)
		}
		blocks := resp.Choices[0].Message.Content
		if blocks[0].Image.ZIndex == nil || *blocks[0].Image.ZIndex != 0 || blocks[0].Image.LayerRole != "background" {
			t.Fatalf("layer 0 = %+v, want z=0 background", blocks[0].Image)
		}
		if blocks[1].Image.ZIndex == nil || *blocks[1].Image.ZIndex != 1 || blocks[1].Image.LayerRole != "foreground" {
			t.Fatalf("layer 1 = %+v, want z=1 foreground", blocks[1].Image)
		}
		if blocks[2].Image.ZIndex == nil || *blocks[2].Image.ZIndex != 2 || blocks[2].Image.LayerRole != "foreground" {
			t.Fatalf("layer 2 = %+v, want z=2 foreground", blocks[2].Image)
		}
		if resp.Usage.ImageOutputCount != 3 {
			t.Fatalf("ImageOutputCount = %d, want 3", resp.Usage.ImageOutputCount)
		}

		svgB64 := base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="512" height="512"><g id="bg"/></svg>`))
		svgBody := []byte(`{"candidates":[{"content":{"role":"model","parts":[` +
			`{"inlineData":{"mimeType":"image/svg+xml","data":"` + svgB64 + `"}},` +
			`{"inlineData":{"mimeType":"image/png","data":"` + layerB64 + `"}}` +
			`]},"finishReason":"STOP"}]}`)
		svgResp, err := devAdapter.DecodeResponse(svgBody, nil)
		if err != nil {
			t.Fatalf("DecodeResponse svg_layering: %v", err)
		}
		if len(svgResp.Choices) != 1 || len(svgResp.Choices[0].Message.Content) != 2 {
			t.Fatalf("svgResp.Choices = %+v, want 1 choice with 2 blocks", svgResp.Choices)
		}
		svgBlocks := svgResp.Choices[0].Message.Content
		if svgBlocks[0].Image.MediaType != "image/svg+xml" || svgBlocks[0].Image.LayerRole != "vector" {
			t.Fatalf("svg part = %+v, want image/svg+xml vector", svgBlocks[0].Image)
		}
		if svgBlocks[1].Image.MediaType != "image/png" || svgBlocks[1].Image.LayerRole != "preview" {
			t.Fatalf("preview part = %+v, want image/png preview", svgBlocks[1].Image)
		}
		if svgResp.Usage.ImageOutputCount != 1 {
			t.Fatalf("SVG_LAYERING ImageOutputCount = %d, want 1 (non-double-billed)", svgResp.Usage.ImageOutputCount)
		}

		// Regression: parameterized MIME (image/svg+xml; charset=utf-8) must still be classified as vector and not double-billed.
		paramSVGBody := []byte(`{"candidates":[{"content":{"role":"model","parts":[` +
			`{"inlineData":{"mimeType":"image/svg+xml; charset=utf-8","data":"` + svgB64 + `"}},` +
			`{"inlineData":{"mimeType":"image/png","data":"` + layerB64 + `"}}` +
			`]},"finishReason":"STOP"}]}`)
		paramResp, err := devAdapter.DecodeResponse(paramSVGBody, nil)
		if err != nil {
			t.Fatalf("DecodeResponse parameterized svg_layering: %v", err)
		}
		if len(paramResp.Choices) != 1 || len(paramResp.Choices[0].Message.Content) != 2 {
			t.Fatalf("paramResp.Choices = %+v, want 1 choice with 2 blocks", paramResp.Choices)
		}
		paramBlocks := paramResp.Choices[0].Message.Content
		if paramBlocks[0].Image.LayerRole != "vector" || paramBlocks[0].Image.ZIndex != nil {
			t.Fatalf("parameterized svg part = %+v, want LayerRole=vector and nil ZIndex", paramBlocks[0].Image)
		}
		if paramBlocks[1].Image.LayerRole != "preview" || paramBlocks[1].Image.ZIndex != nil {
			t.Fatalf("parameterized preview part = %+v, want LayerRole=preview and nil ZIndex", paramBlocks[1].Image)
		}
		if paramResp.Usage.ImageOutputCount != 1 {
			t.Fatalf("parameterized SVG_LAYERING ImageOutputCount = %d, want 1", paramResp.Usage.ImageOutputCount)
		}
	})
}
