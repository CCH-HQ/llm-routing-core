// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googleinteractions_test

import (
	"encoding/base64"
	"testing"

	"github.com/tidwall/gjson"

	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestNanoBanana3_Interactions8KBackgroundTaskRoundTrip(t *testing.T) {
	wire := `{
		"model":"gemini-nano-banana-3",
		"input":"Minimalist jazz festival poster",
		"generation_config":{
			"image_config":{"task":"svg_layering"},
			"thinking_level":"medium"
		},
		"response_format":{
			"type":"image",
			"aspect_ratio":"3:4",
			"image_size":"8K",
			"background":"transparent",
			"mime_type":"image/png"
		}
	}`
	req := decodeRequest(t, codecID, createKey, wire)
	out, warnings, err := codec(t, codecID).EncodeRequest(structure.Call{
		Model: "gemini-nano-banana-3", WriteModel: true, Endpoint: createKey, ClientCodec: codecID,
	}, req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	for _, w := range warnings {
		if w.Type == "other" {
			t.Fatalf("unexpected deprecation warning for image_config.task: %+v", w)
		}
	}
	doc := gjson.ParseBytes(out.Body)
	if got := doc.Get("generation_config.image_config.task").String(); got != "svg_layering" {
		t.Fatalf("generation_config.image_config.task = %q, want svg_layering", got)
	}
	imgFmt := doc.Get(`response_format.#(type=="image")`)
	if imgFmt.Get("image_size").String() != "8K" || imgFmt.Get("background").String() != "transparent" || imgFmt.Get("aspect_ratio").String() != "3:4" || imgFmt.Get("mime_type").String() != "image/png" {
		t.Fatalf("encoded response_format image entry = %s", imgFmt.Raw)
	}
}

func TestNanoBanana3_InteractionsHardMaskAnnotationsRoundTrip(t *testing.T) {
	wire := `{
		"model":"gemini-nano-banana-3",
		"input":[
			{"type":"image","mime_type":"image/png","data":"AAAA","annotations":[{"type":"image_metadata","reference_type":"base_image"}]},
			{"type":"image","mime_type":"image/png","data":"BBBB","annotations":[{"type":"image_metadata","reference_type":"mask"}]},
			{"type":"text","text":"replace the masked mug"}
		],
		"response_format":{"type":"image","mime_type":"image/png","background":"transparent"}
	}`
	req := decodeRequest(t, codecID, createKey, wire)
	out, _, err := codec(t, codecID).EncodeRequest(structure.Call{
		Model: "gemini-nano-banana-3", WriteModel: true, Endpoint: createKey, ClientCodec: codecID,
	}, req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	doc := gjson.ParseBytes(out.Body)
	if got := doc.Get("input.0.content.0.annotations.0.type").String(); got != "image_metadata" {
		t.Fatalf("base image annotation type = %q, body=%s", got, out.Body)
	}
	if got := doc.Get("input.0.content.0.annotations.0.reference_type").String(); got != "base_image" {
		t.Fatalf("base image reference_type = %q, body=%s", got, out.Body)
	}
	if got := doc.Get("input.0.content.1.annotations.0.type").String(); got != "image_metadata" {
		t.Fatalf("mask annotation type = %q, body=%s", got, out.Body)
	}
	if got := doc.Get("input.0.content.1.annotations.0.reference_type").String(); got != "mask" {
		t.Fatalf("mask reference_type = %q, body=%s", got, out.Body)
	}
}

func TestNanoBanana3_InteractionsLayerDecompositionAndSVGLayering(t *testing.T) {
	pngB64 := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	svgB64 := base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><g id="fg"/></svg>`))

	t.Run("non-streaming layer decomposition counts all raster PNG layers", func(t *testing.T) {
		body := `{
			"id":"int_layers_1",
			"model":"gemini-nano-banana-3",
			"status":"completed",
			"steps":[{"type":"model_output","content":[
				{"type":"image","mime_type":"image/png","data":"` + pngB64 + `"},
				{"type":"image","mime_type":"image/png","data":"` + pngB64 + `"},
				{"type":"image","mime_type":"image/png","data":"` + pngB64 + `"}
			]}],
			"usage":{"total_input_tokens":80,"total_output_tokens":5040,"output_tokens_by_modality":[{"modality":"image","tokens":5040}]}
		}`
		resp := decodeResponse(t, codecID, body)
		u, _ := resp.Usage()
		if u.Ext.ImageOutputCount == nil || *u.Ext.ImageOutputCount != 3 {
			t.Fatalf("ImageOutputCount = %v, want 3", u.Ext.ImageOutputCount)
		}
	})

	t.Run("non-streaming SVG layering preserves image/svg+xml and counts only flattened raster preview", func(t *testing.T) {
		body := `{
			"id":"int_svg_1",
			"model":"gemini-nano-banana-3",
			"status":"completed",
			"steps":[{"type":"model_output","content":[
				{"type":"image","mime_type":"image/svg+xml","data":"` + svgB64 + `"},
				{"type":"image","mime_type":"image/png","data":"` + pngB64 + `"}
			]}],
			"usage":{"total_input_tokens":80,"total_output_tokens":2800,"output_tokens_by_modality":[{"modality":"image","tokens":1680}]}
		}`
		resp := decodeResponse(t, codecID, body)
		u, _ := resp.Usage()
		if u.Ext.ImageOutputCount == nil || *u.Ext.ImageOutputCount != 1 {
			t.Fatalf("ImageOutputCount = %v, want 1", u.Ext.ImageOutputCount)
		}
		if len(resp.Language.Content) != 2 || structure.Deref(resp.Language.Content[0].MediaType) != "image/svg+xml" || structure.Deref(resp.Language.Content[1].MediaType) != "image/png" {
			t.Fatalf("content media types = %+v", resp.Language.Content)
		}
	})

	t.Run("streaming SVG layering preserves image/svg+xml and counts only flattened raster preview", func(t *testing.T) {
		frames := []string{
			`{"event_type":"step.start","index":0,"step":{"type":"model_output","content":[{"type":"image","mime_type":"image/svg+xml","data":"` + svgB64 + `"}]}}`,
			`{"event_type":"step.stop","index":0}`,
			`{"event_type":"step.start","index":1,"step":{"type":"model_output","content":[{"type":"image","mime_type":"image/png","data":"` + pngB64 + `"}]}}`,
			`{"event_type":"step.stop","index":1}`,
			`{"event_type":"interaction.completed","interaction":{"id":"int_svg_s","status":"completed","usage":{"total_input_tokens":80,"total_output_tokens":2800}}}`,
		}
		var files []string
		var finishCount *int64
		for _, ev := range decodeStream(t, frames) {
			if ev.Type == v4.LanguageModelStreamPartTypeFile {
				files = append(files, structure.Deref(ev.MediaType))
			}
			if ev.Type == v4.LanguageModelStreamPartTypeFinish {
				if u, ok := ev.Usage(); ok {
					finishCount = u.Ext.ImageOutputCount
				}
			}
		}
		if len(files) != 2 || files[0] != "image/svg+xml" || files[1] != "image/png" {
			t.Fatalf("stream file media types = %v, want [image/svg+xml image/png]", files)
		}
		if finishCount == nil || *finishCount != 1 {
			t.Fatalf("stream ImageOutputCount = %v, want 1", finishCount)
		}
	})

	t.Run("parameterized image/svg+xml; charset=utf-8 is not double-billed", func(t *testing.T) {
		body := `{
			"id":"int_svg_param",
			"model":"gemini-nano-banana-3",
			"status":"completed",
			"steps":[{"type":"model_output","content":[
				{"type":"image","mime_type":"image/svg+xml; charset=utf-8","data":"` + svgB64 + `"},
				{"type":"image","mime_type":"image/png","data":"` + pngB64 + `"}
			]}],
			"usage":{"total_input_tokens":80,"total_output_tokens":2800}
		}`
		resp := decodeResponse(t, codecID, body)
		u, _ := resp.Usage()
		if u.Ext.ImageOutputCount == nil || *u.Ext.ImageOutputCount != 1 {
			t.Fatalf("parameterized SVG ImageOutputCount = %v, want 1", u.Ext.ImageOutputCount)
		}
	})
}
