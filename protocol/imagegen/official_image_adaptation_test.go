// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imagegen

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol/openaicompat"
)

func TestArkSeedream55AndRunwayAndFalProtocolImagegen(t *testing.T) {
	t.Parallel()

	t.Run("Ark Seedream 5.5 transparent, layer_decomposition, exclusions, and layer decode", func(t *testing.T) {
		a, err := NewFormatAdapter(FormatArk).ForEndpoint("ark.image.generate")
		if err != nil {
			t.Fatalf("ForEndpoint(ark.image.generate): %v", err)
		}
		ld, tr, maxImgs, n := true, true, 12, 3
		req := &canonical.Request{
			Model:               "doubao-seedream-5-5-260701",
			Operation:           canonical.OperationGenerate,
			InboundEndpointType: "image",
			Image: &canonical.ImageRequest{
				Verb:                 canonical.ImageVerbGenerate,
				Prompt:               "layered poster",
				Background:           "transparent",
				LayerDecomposition:   &ld,
				LayerMaxImages:       &maxImgs,
				LayerTextRecognition: &tr,
				N:                    &n,
			},
		}
		wire, err := a.EncodeRequest(req)
		if err != nil {
			t.Fatalf("EncodeRequest: %v", err)
		}
		doc := gjson.ParseBytes(wire)
		if !doc.Get("layer_decomposition").Bool() {
			t.Fatalf("layer_decomposition missing; body=%s", wire)
		}
		if doc.Get("layer_decomposition_options.max_images").Int() != 12 || !doc.Get("layer_decomposition_options.text_recognition").Bool() {
			t.Fatalf("layer_decomposition_options = %s", doc.Get("layer_decomposition_options").Raw)
		}
		if doc.Get("background").Exists() || doc.Get("sequential_image_generation").Exists() {
			t.Fatalf("layer_decomposition must omit background and sequential_image_generation; body=%s", wire)
		}

		respWire := []byte(`{"model":"doubao-seedream-5-5","data":[{"url":"https://cdn.example/0.png","z_index":0,"bounding_box":[0,0,2048,2048]},{"url":"https://cdn.example/1.png","z_index":1,"bounding_box":[10,20,300,400],"text_recognition":{"text":"HELLO"}}]}`)
		resp, err := a.DecodeResponse(respWire, nil)
		if err != nil {
			t.Fatalf("DecodeResponse: %v", err)
		}
		if len(resp.Choices) != 1 || len(resp.Choices[0].Message.Content) != 2 {
			t.Fatalf("resp.Choices = %+v, want 1 choice with 2 blocks", resp.Choices)
		}
		blocks := resp.Choices[0].Message.Content
		if blocks[0].Image.ZIndex == nil || *blocks[0].Image.ZIndex != 0 || blocks[0].Image.LayerRole != "background" {
			t.Fatalf("layer 0 = %+v", blocks[0].Image)
		}
		if blocks[1].Image.ZIndex == nil || *blocks[1].Image.ZIndex != 1 || blocks[1].Image.LayerRole != "foreground" || gjson.GetBytes(blocks[1].Image.BoundingBox, "2").Int() != 300 {
			t.Fatalf("layer 1 = %+v", blocks[1].Image)
		}
		if gjson.GetBytes(blocks[1].Image.TextRecognition, "text").String() != "HELLO" {
			t.Fatalf("text_recognition = %s", blocks[1].Image.TextRecognition)
		}
	})

	t.Run("Cross-protocol OpenAI GIF -> Canonical -> Runway preserves GIF fields and enforces ratio:auto", func(t *testing.T) {
		oai, err := openaicompat.NewAdapter().ForEndpoint("openai.image.generate")
		if err != nil {
			t.Fatalf("oai ForEndpoint: %v", err)
		}
		runway, err := NewFormatAdapter(FormatRunway).ForEndpoint("runway.image.generate")
		if err != nil {
			t.Fatalf("runway ForEndpoint: %v", err)
		}
		inBody := []byte(`{"model":"gpt-image-2.6-sunburst","prompt":"spinning coin","output_format":"gif","frame_count":10,"frame_duration_ms":145,"background":"transparent"}`)
		hdrs := http.Header{"Content-Type": {"application/json"}, "X-Gateway-Request-Path": {"/v1/images/generations"}}
		req, err := oai.DecodeRequest(inBody, hdrs)
		if err != nil {
			t.Fatalf("oai DecodeRequest: %v", err)
		}
		req.Model = "gpt_image_2.6"
		req.Image.SourceImages = []canonical.MediaRef{{Kind: canonical.MediaKindImage, SourcePath: "https://example.com/coin.png"}}
		wire, err := runway.EncodeRequest(req)
		if err != nil {
			t.Fatalf("runway EncodeRequest: %v", err)
		}
		doc := gjson.ParseBytes(wire)
		if doc.Get("outputFormat").String() != "gif" || doc.Get("ratio").String() != "auto" {
			t.Fatalf("runway wire = %s", wire)
		}
		if doc.Get("frameCount").Int() != 10 || doc.Get("frameDurationMs").Int() != 150 {
			t.Fatalf("frameCount=%d frameDurationMs=%d; wire=%s", doc.Get("frameCount").Int(), doc.Get("frameDurationMs").Int(), wire)
		}
		if doc.Get("referenceImages").Exists() || doc.Get("background").Exists() {
			t.Fatalf("runway gif must omit referenceImages and transparent background; wire=%s", wire)
		}
	})

	t.Run("Cross-protocol Seedream 5.5 layer_decomposition -> OpenAI audits lossy cleanly", func(t *testing.T) {
		ark, err := NewFormatAdapter(FormatArk).ForEndpoint("ark.image.generate")
		if err != nil {
			t.Fatalf("ark ForEndpoint: %v", err)
		}
		oai, err := openaicompat.NewAdapter().ForEndpoint("openai.image.generate")
		if err != nil {
			t.Fatalf("oai ForEndpoint: %v", err)
		}
		inBody := []byte(`{"model":"doubao-seedream-5-5","prompt":"layered poster","layer_decomposition":true,"layer_decomposition_options":{"max_images":8,"text_recognition":true}}`)
		req, err := ark.DecodeRequest(inBody, http.Header{"Content-Type": {"application/json"}})
		if err != nil {
			t.Fatalf("ark DecodeRequest: %v", err)
		}
		req.Model = "gpt-image-2.6-sunburst"
		wire, err := oai.EncodeRequest(req)
		if err != nil {
			t.Fatalf("oai EncodeRequest: %v", err)
		}
		if gjson.GetBytes(wire, "layer_decomposition").Exists() {
			t.Fatalf("OpenAI must not emit Ark layer_decomposition; wire=%s", wire)
		}
		lossy := map[string]bool{}
		for _, a := range req.FieldAudit {
			if a.Kind == canonical.FieldAuditKindLossy {
				lossy[a.WirePath] = true
			}
		}
		for _, want := range []string{"$.image.layer_decomposition", "$.image.layer_max_images", "$.image.layer_text_recognition"} {
			if !lossy[want] {
				t.Fatalf("missing lossy audit for %s; got %+v", want, lossy)
			}
		}
	})

	t.Run("fal.ai wires background/compression and decodes qwen-image-layered multi-layer response", func(t *testing.T) {
		fal, err := NewFormatAdapter(FormatFal).ForEndpoint("fal.image.generate")
		if err != nil {
			t.Fatalf("fal ForEndpoint: %v", err)
		}
		comp := 90
		req := &canonical.Request{
			Model:               "fal-ai/qwen-image-layered",
			Operation:           canonical.OperationGenerate,
			InboundEndpointType: "image",
			Image: &canonical.ImageRequest{
				Verb:              canonical.ImageVerbGenerate,
				Prompt:            "layers",
				Background:        "transparent",
				OutputFormat:      "webp",
				OutputCompression: &comp,
			},
		}
		wire, err := fal.EncodeRequest(req)
		if err != nil {
			t.Fatalf("fal EncodeRequest: %v", err)
		}
		doc := gjson.ParseBytes(wire)
		if doc.Get("background").String() != "transparent" || doc.Get("output_format").String() != "webp" || doc.Get("output_compression").Int() != 90 {
			t.Fatalf("fal wire = %s", wire)
		}
		rawResp, _ := json.Marshal(map[string]any{
			"layers": []map[string]any{
				{"url": "https://fal.media/layer0.png", "content_type": "image/png", "width": 512, "height": 512},
				{"url": "https://fal.media/layer1.png", "content_type": "image/png", "width": 512, "height": 512},
			},
		})
		resp, err := fal.DecodeResponse(rawResp, nil)
		if err != nil {
			t.Fatalf("fal DecodeResponse: %v", err)
		}
		if len(resp.Choices) != 1 || len(resp.Choices[0].Message.Content) != 2 || resp.Choices[0].Message.Content[0].Image.LayerRole != "background" || resp.Choices[0].Message.Content[1].Image.LayerRole != "foreground" {
			t.Fatalf("fal decoded layers = %+v", resp.Choices)
		}
		rawImagesResp, _ := json.Marshal(map[string]any{
			"images": []map[string]any{
				{"url": "https://fal.media/img0.png", "content_type": "image/png", "width": 512, "height": 512, "z_index": 0},
				{"url": "https://fal.media/img1.png", "content_type": "image/png", "width": 512, "height": 512, "z_index": 1},
			},
		})
		resp2, err := fal.DecodeResponse(rawImagesResp, nil)
		if err != nil {
			t.Fatalf("fal DecodeResponse images z_index: %v", err)
		}
		if len(resp2.Choices) != 1 || len(resp2.Choices[0].Message.Content) != 2 || resp2.Choices[0].Message.Content[0].Image.LayerRole != "background" || resp2.Choices[0].Message.Content[1].Image.LayerRole != "foreground" {
			t.Fatalf("fal decoded images z_index = %+v", resp2.Choices)
		}
	})

	t.Run("Ark encodeResponse and stream encoder strip literal JSON null metadata", func(t *testing.T) {
		ark, err := NewFormatAdapter(FormatArk).ForEndpoint("ark.image.generate")
		if err != nil {
			t.Fatalf("ForEndpoint(ark.image.generate): %v", err)
		}
		z0 := 0
		img := &canonical.ImageContent{
			URL:             "https://example.com/layer0.png",
			ZIndex:          &z0,
			BoundingBox:     json.RawMessage("null"),
			TextRecognition: json.RawMessage(" null "),
		}
		respBytes, err := ark.EncodeResponse(&canonical.Response{
			Model: "doubao-seedream-5-5",
			Choices: []canonical.Choice{{
				Message: canonical.Message{
					Role:    canonical.RoleAssistant,
					Content: []canonical.ContentBlock{{Type: canonical.ContentTypeImage, Image: img}},
				},
			}},
		})
		if err != nil {
			t.Fatalf("ark EncodeResponse: %v", err)
		}
		item := gjson.GetBytes(respBytes, "data.0")
		if item.Get("bounding_box").Exists() || item.Get("text_recognition").Exists() {
			t.Fatalf("ark EncodeResponse leaked literal null metadata: %s", respBytes)
		}

		enc := &arkStreamEncoder{}
		prepared, err := enc.PrepareStreamEvents(&canonical.StreamEvent{
			Type:       canonical.StreamEventDelta,
			Model:      "doubao-seedream-5-5",
			MediaDelta: []canonical.ContentBlock{{Type: canonical.ContentTypeImage, Image: img}},
		})
		if err != nil {
			t.Fatalf("ark stream PrepareStreamEvents: %v", err)
		}
		evts := prepared.Events()
		if len(evts) != 1 {
			t.Fatalf("ark stream events = %d, want 1", len(evts))
		}
		if gjson.GetBytes(evts[0].Data, "bounding_box").Exists() || gjson.GetBytes(evts[0].Data, "text_recognition").Exists() {
			t.Fatalf("ark stream encoder leaked literal null metadata: %s", evts[0].Data)
		}
	})
}
