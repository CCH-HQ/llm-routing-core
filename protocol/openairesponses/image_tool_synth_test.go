// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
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
