// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"encoding/base64"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestEncodeRequestSynthesizesImageGenerationToolFromImageRequest(t *testing.T) {
	t.Parallel()
	a := NewAdapter()
	comp := 85
	req := &canonical.Request{
		Model: "gpt-5",
		Messages: []canonical.Message{
			{
				Role: canonical.RoleUser,
				Content: []canonical.ContentBlock{
					{Type: canonical.ContentTypeText, Text: "draw a fox"},
				},
			},
		},
		Image: &canonical.ImageRequest{
			Prompt:            "draw a fox",
			Size:              "1024x1536",
			Quality:           "high",
			Background:        "transparent",
			OutputFormat:      "webp",
			OutputCompression: &comp,
			Moderation:        "low",
			Mask:              &canonical.MediaRef{Kind: canonical.MediaKindImage, SourcePath: "file-mask123"},
		},
	}

	wire, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	tools := gjson.GetBytes(wire, "tools")
	if !tools.IsArray() || len(tools.Array()) != 1 {
		t.Fatalf("expected 1 synthesized tool, got %s", wire)
	}
	tool := tools.Array()[0]
	if got := tool.Get("type").String(); got != "image_generation" {
		t.Fatalf("tool.type = %q, want image_generation (%s)", got, tool.Raw)
	}
	if got := tool.Get("size").String(); got != "1024x1536" {
		t.Fatalf("tool.size = %q, want 1024x1536", got)
	}
	if got := tool.Get("quality").String(); got != "high" {
		t.Fatalf("tool.quality = %q, want high", got)
	}
	if got := tool.Get("background").String(); got != "transparent" {
		t.Fatalf("tool.background = %q, want transparent", got)
	}
	if got := tool.Get("output_format").String(); got != "webp" {
		t.Fatalf("tool.output_format = %q, want webp", got)
	}
	if got := tool.Get("output_compression").Int(); got != 85 {
		t.Fatalf("tool.output_compression = %d, want 85", got)
	}
	if got := tool.Get("moderation").String(); got != "low" {
		t.Fatalf("tool.moderation = %q, want low", got)
	}
	if got := tool.Get("input_image_mask.file_id").String(); got != "file-mask123" {
		t.Fatalf("tool.input_image_mask.file_id = %q, want file-mask123", got)
	}

	// Idempotent when req.Tools already declares image_generation.
	reqWithExisting := &canonical.Request{
		Model: "gpt-5",
		Messages: []canonical.Message{
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "draw"}}},
		},
		Tools: []canonical.Tool{{Type: canonical.ImageGenerationToolType}},
		Image: &canonical.ImageRequest{Prompt: "draw"},
	}
	wire2, err := a.EncodeRequest(reqWithExisting)
	if err != nil {
		t.Fatalf("EncodeRequest existing: %v", err)
	}
	if got := len(gjson.GetBytes(wire2, "tools").Array()); got != 1 {
		t.Fatalf("expected 1 tool without duplication, got %d (%s)", got, wire2)
	}
}

func TestResponsesImageGenerationToolGPTImage26GIFSVGAndDecode(t *testing.T) {
	t.Parallel()
	a := NewAdapter()

	t.Run("GIF tool synthesis rounds duration, forwards complexity, strips forbidden options", func(t *testing.T) {
		fc, dur, partial, comp := 12, 135, 2, 70
		req := &canonical.Request{
			Model: "gpt-5",
			Messages: []canonical.Message{
				{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "animate"}}},
			},
			Image: &canonical.ImageRequest{
				Prompt:            "animate",
				OutputFormat:      "gif",
				Background:        "transparent",
				Complexity:        "high",
				FrameCount:        &fc,
				FrameDurationMs:   &dur,
				PartialImages:     &partial,
				OutputCompression: &comp,
				Mask:              &canonical.MediaRef{Kind: canonical.MediaKindImage, SourcePath: "file-mask1"},
			},
		}
		wire, err := a.EncodeRequest(req)
		if err != nil {
			t.Fatalf("EncodeRequest: %v", err)
		}
		tool := gjson.GetBytes(wire, "tools.0")
		if tool.Get("output_format").String() != "gif" || tool.Get("complexity").String() != "high" {
			t.Fatalf("tool = %s", tool.Raw)
		}
		if tool.Get("frame_count").Int() != 12 || tool.Get("frame_duration_ms").Int() != 140 {
			t.Fatalf("gif params = %s", tool.Raw)
		}
		for _, forbidden := range []string{"background", "partial_images", "output_compression", "input_image_mask"} {
			if tool.Get(forbidden).Exists() {
				t.Fatalf("gif tool must omit %s; tool=%s", forbidden, tool.Raw)
			}
		}
	})

	t.Run("SVG tool synthesis forwards svg.model and strips compression/partial_images", func(t *testing.T) {
		partial, comp := 1, 80
		req := &canonical.Request{
			Model: "gpt-5",
			Messages: []canonical.Message{
				{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "vector logo"}}},
			},
			Image: &canonical.ImageRequest{
				Prompt:            "vector logo",
				OutputFormat:      "svg",
				SVGModel:          "gpt-5.2",
				Complexity:        "low",
				PartialImages:     &partial,
				OutputCompression: &comp,
			},
		}
		wire, err := a.EncodeRequest(req)
		if err != nil {
			t.Fatalf("EncodeRequest: %v", err)
		}
		tool := gjson.GetBytes(wire, "tools.0")
		if tool.Get("output_format").String() != "svg" || tool.Get("svg.model").String() != "gpt-5.2" || tool.Get("complexity").String() != "low" {
			t.Fatalf("svg tool = %s", tool.Raw)
		}
		if tool.Get("partial_images").Exists() || tool.Get("output_compression").Exists() {
			t.Fatalf("svg tool must omit partial_images & output_compression; tool=%s", tool.Raw)
		}
	})

	t.Run("EncodeResponse and DecodeResponse preserve SVG/GIF media types and image_generation_call metadata", func(t *testing.T) {
		svgRaw := `<svg xmlns="http://www.w3.org/2000/svg" width="400" height="300"><rect/></svg>`
		svgB64 := base64.StdEncoding.EncodeToString([]byte(svgRaw))
		wireResp := []byte(`{
			"id":"resp_svg_1",
			"object":"response",
			"status":"completed",
			"model":"gpt-5",
			"output":[{
				"type":"image_generation_call",
				"id":"ig_1",
				"status":"completed",
				"output_format":"svg",
				"background":"auto",
				"quality":"high",
				"size":"1024x1024",
				"revised_prompt":"clean flat compass",
				"result":"` + svgB64 + `"
			}]
		}`)
		resp, err := a.DecodeResponse(wireResp, nil)
		if err != nil {
			t.Fatalf("DecodeResponse: %v", err)
		}
		if len(resp.Choices) != 1 || len(resp.Choices[0].Message.Content) != 1 || resp.Choices[0].Message.Content[0].Image == nil {
			t.Fatalf("resp.Choices = %+v", resp.Choices)
		}
		img := resp.Choices[0].Message.Content[0].Image
		if img.MediaType != "image/svg+xml" || img.OutputFormat != "svg" || img.Background != "auto" || img.Quality != "high" || img.Size != "1024x1024" || img.RevisedPrompt != "clean flat compass" {
			t.Fatalf("decoded image = %+v", img)
		}
		encoded, err := a.EncodeResponse(resp)
		if err != nil {
			t.Fatalf("EncodeResponse: %v", err)
		}
		out0 := gjson.GetBytes(encoded, "output.0")
		if out0.Get("output_format").String() != "svg" || out0.Get("background").String() != "auto" || out0.Get("revised_prompt").String() != "clean flat compass" {
			t.Fatalf("reencoded output.0 = %s", out0.Raw)
		}
	})
}
