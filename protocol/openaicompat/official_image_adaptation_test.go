// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaicompat

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func TestOpenAICompatGPTImage26OfficialAdaptation(t *testing.T) {
	t.Parallel()
	genAdapter, err := NewAdapter().ForEndpoint("openai.image.generate")
	if err != nil {
		t.Fatalf("ForEndpoint(openai.image.generate): %v", err)
	}
	editAdapter, err := NewAdapter().ForEndpoint("openai.image.edit")
	if err != nil {
		t.Fatalf("ForEndpoint(openai.image.edit): %v", err)
	}
	xaiAdapter, err := NewAdapter().ForEndpoint("xai.image.generate")
	if err != nil {
		t.Fatalf("ForEndpoint(xai.image.generate): %v", err)
	}

	t.Run("GIF round-trip enforces frame bounds, 10ms rounding, and mutual exclusions", func(t *testing.T) {
		fc, dur, partial, comp := 1, 125, 2, 75
		req := &canonical.Request{
			Model:               "gpt-image-2.6-sunburst",
			Operation:           canonical.OperationGenerate,
			OperationID:         operationImageGenerate,
			InboundEndpointType: "image",
			Stream:              true,
			Image: &canonical.ImageRequest{
				Verb:              canonical.ImageVerbGenerate,
				Prompt:            "looping flame",
				OutputFormat:      "gif",
				Background:        "transparent",
				Complexity:        "medium",
				FrameCount:        &fc,  // clamps to 2
				FrameDurationMs:   &dur, // rounds to 130
				PartialImages:     &partial,
				OutputCompression: &comp,
			},
		}
		wire, err := genAdapter.EncodeRequest(req)
		if err != nil {
			t.Fatalf("EncodeRequest: %v", err)
		}
		doc := gjson.ParseBytes(wire)
		if doc.Get("output_format").String() != "gif" || doc.Get("complexity").String() != "medium" {
			t.Fatalf("gif wire = %s", wire)
		}
		if doc.Get("frame_count").Int() != 2 || doc.Get("frame_duration_ms").Int() != 130 {
			t.Fatalf("frame_count=%d frame_duration_ms=%d; body=%s", doc.Get("frame_count").Int(), doc.Get("frame_duration_ms").Int(), wire)
		}
		for _, forbidden := range []string{"background", "stream", "partial_images", "output_compression"} {
			if doc.Get(forbidden).Exists() {
				t.Fatalf("gif must omit %s; body=%s", forbidden, wire)
			}
		}

		hdrs := http.Header{"Content-Type": {"application/json"}, "X-Gateway-Request-Path": {"/v1/images/generations"}}
		decoded, err := genAdapter.DecodeRequest(wire, hdrs)
		if err != nil {
			t.Fatalf("DecodeRequest: %v", err)
		}
		if decoded.Image.OutputFormat != "gif" || decoded.Image.Complexity != "medium" || *decoded.Image.FrameCount != 2 || *decoded.Image.FrameDurationMs != 130 {
			t.Fatalf("decoded.Image = %+v", decoded.Image)
		}
	})

	t.Run("SVG round-trip enforces n=1, encodes svg.model, rejects edits, decodes SVG XML", func(t *testing.T) {
		n := 3
		req := &canonical.Request{
			Model:               "gpt-image-2.6-sunburst",
			Operation:           canonical.OperationGenerate,
			OperationID:         operationImageGenerate,
			InboundEndpointType: "image",
			Stream:              true,
			Image: &canonical.ImageRequest{
				Verb:         canonical.ImageVerbGenerate,
				Prompt:       "compass icon",
				OutputFormat: "svg",
				SVGModel:     "gpt-5.2",
				N:            &n,
			},
		}
		wire, err := genAdapter.EncodeRequest(req)
		if err != nil {
			t.Fatalf("EncodeRequest: %v", err)
		}
		doc := gjson.ParseBytes(wire)
		if doc.Get("n").Int() != 1 || doc.Get("svg.model").String() != "gpt-5.2" || doc.Get("stream").Exists() {
			t.Fatalf("svg wire = %s", wire)
		}

		// Edit with svg fails with unsupported error.
		editReq := &canonical.Request{
			Model:               "gpt-image-2.6-sunburst",
			Operation:           canonical.OperationGenerate,
			OperationID:         operationImageEdit,
			InboundEndpointType: "image",
			Image: &canonical.ImageRequest{
				Verb:         canonical.ImageVerbEdit,
				Prompt:       "edit",
				OutputFormat: "svg",
				SourceImages: []canonical.MediaRef{{Kind: canonical.MediaKindImage, MIMEType: "image/png", Inline: []byte("\x89PNG\r\n\x1a\n")}},
			},
		}
		if _, err := editAdapter.EncodeRequest(editReq); err == nil {
			t.Fatalf("edit svg: expected error, got nil")
		}

		// Response decoding with background=auto and SVG b64_json.
		svgB64 := base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 320 240"></svg>`))
		opDecoder, ok := genAdapter.(protocol.OperationResponseDecoder)
		if !ok {
			t.Fatalf("genAdapter does not implement OperationResponseDecoder")
		}
		resp, err := opDecoder.DecodeOperationResponse(operationImageGenerate, []byte(`{"created":1,"background":"auto","output_format":"svg","data":[{"b64_json":"`+svgB64+`"}]}`), nil)
		if err != nil {
			t.Fatalf("DecodeResponse: %v", err)
		}
		if len(resp.Choices) != 1 || len(resp.Choices[0].Message.Content) != 1 || resp.Choices[0].Message.Content[0].Image.MediaType != "image/svg+xml" || resp.Choices[0].Message.Content[0].Image.Width != 320 || resp.Choices[0].Message.Content[0].Image.Height != 240 {
			t.Fatalf("decoded choices = %+v", resp.Choices)
		}
		reencoded, err := genAdapter.EncodeResponse(resp)
		if err != nil {
			t.Fatalf("EncodeResponse: %v", err)
		}
		if gjson.GetBytes(reencoded, "background").String() != "auto" {
			t.Fatalf("reencoded background = %q, want auto", gjson.GetBytes(reencoded, "background").String())
		}
	})

	t.Run("xAI records lossy for unsupported new image fields", func(t *testing.T) {
		fc, ld := 8, true
		req := &canonical.Request{
			Model:               "grok-imagine-image",
			Operation:           canonical.OperationGenerate,
			InboundEndpointType: "image",
			Image: &canonical.ImageRequest{
				Verb:               canonical.ImageVerbGenerate,
				Prompt:             "cityscape",
				Task:               "svg_layering",
				Complexity:         "high",
				FrameCount:         &fc,
				LayerDecomposition: &ld,
			},
		}
		if _, err := xaiAdapter.EncodeRequest(req); err != nil {
			t.Fatalf("xai EncodeRequest: %v", err)
		}
		lossy := map[string]bool{}
		for _, entry := range req.FieldAudit {
			if entry.Kind == canonical.FieldAuditKindLossy {
				lossy[entry.WireName] = true
			}
		}
		for _, want := range []string{"task", "complexity", "frame_count", "layer_decomposition"} {
			if !lossy[want] {
				t.Fatalf("xAI missing lossy audit for %s; got %+v", want, lossy)
			}
		}
	})

	t.Run("OpenAI multipart edit includes moderation", func(t *testing.T) {
		req := &canonical.Request{
			Model:                "gpt-image-2.6-flare",
			Operation:            canonical.OperationGenerate,
			OperationID:          operationImageEdit,
			InboundEndpointType:  "image",
			ProviderScopedFields: map[string]any{"provider.openai.image.multipart": true},
			Image: &canonical.ImageRequest{
				Verb:         canonical.ImageVerbEdit,
				Prompt:       "make brighter",
				Moderation:   "low",
				SourceImages: []canonical.MediaRef{{Kind: canonical.MediaKindImage, MIMEType: "image/png", Inline: []byte("\x89PNG\r\n\x1a\n")}},
			},
		}
		body, err := editAdapter.EncodeRequest(req)
		if err != nil {
			t.Fatalf("EncodeRequest: %v", err)
		}
		if !strings.Contains(string(body), `name="moderation"`) {
			t.Fatalf("OpenAI multipart edit missing moderation")
		}
	})

	t.Run("Azure dated omits and lossy-audits complexity on generate and multipart edit", func(t *testing.T) {
		azGen, err := NewAdapter().ForEndpoint("azure.image.generate~dated")
		if err != nil {
			t.Fatalf("ForEndpoint(azure.image.generate~dated): %v", err)
		}
		req := &canonical.Request{
			Model:               "gpt-image-2.6",
			Operation:           canonical.OperationGenerate,
			OperationID:         operationImageGenerate,
			InboundEndpointType: "image",
			Image: &canonical.ImageRequest{
				Verb:       canonical.ImageVerbGenerate,
				Prompt:     "poster",
				Complexity: "high",
			},
		}
		body, err := azGen.EncodeRequest(req)
		if err != nil {
			t.Fatalf("azure~dated EncodeRequest: %v", err)
		}
		if gjson.GetBytes(body, "complexity").Exists() {
			t.Fatalf("azure~dated must omit complexity; body=%s", body)
		}
		foundAudit := false
		for _, entry := range req.FieldAudit {
			if entry.Kind == canonical.FieldAuditKindLossy && entry.WireName == "complexity" {
				foundAudit = true
			}
		}
		if !foundAudit {
			t.Fatalf("expected lossy audit for complexity on azure~dated; got %+v", req.FieldAudit)
		}

		azEdit, err := NewAdapter().ForEndpoint("azure.image.edit~dated")
		if err != nil {
			t.Fatalf("ForEndpoint(azure.image.edit~dated): %v", err)
		}
		editReq := &canonical.Request{
			Model:               "gpt-image-2.6",
			Operation:           canonical.OperationGenerate,
			OperationID:         operationImageEdit,
			InboundEndpointType: "image",
			Image: &canonical.ImageRequest{
				Verb:         canonical.ImageVerbEdit,
				Prompt:       "brighten",
				Complexity:   "low",
				SourceImages: []canonical.MediaRef{{Kind: canonical.MediaKindImage, MIMEType: "image/png", Inline: []byte("\x89PNG\r\n\x1a\n")}},
			},
		}
		editBody, err := azEdit.EncodeRequest(editReq)
		if err != nil {
			t.Fatalf("azure~dated edit EncodeRequest: %v", err)
		}
		if strings.Contains(string(editBody), `name="complexity"`) {
			t.Fatalf("azure~dated multipart edit must omit complexity")
		}
	})
}
