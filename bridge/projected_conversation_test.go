// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func projectedMessages(text string) []canonical.Message {
	return []canonical.Message{{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: text}}, Synthetic: true}}
}

func TestInteractionsEncodesProjectedImageRequest(t *testing.T) {
	bridge := interactionsBridge(t)
	req := &canonical.Request{
		Model:               "gemini-3-pro-image-preview",
		Operation:           canonical.OperationGenerate,
		OperationID:         "conversation.chat_completions.create",
		InboundEndpointType: "conversation",
		ClientFormat:        canonical.FormatOpenAI,
		Messages:            projectedMessages("a red fox in snow"),
		Image:               &canonical.ImageRequest{Verb: canonical.ImageVerbGenerate, Prompt: "a red fox in snow", Size: "1536x1024", OutputFormat: "png", Quality: "high"},
	}
	body, err := bridge.EncodeRequest(req)
	require.NoError(t, err)
	doc := gjson.ParseBytes(body)
	require.Equal(t, "gemini-3-pro-image-preview", doc.Get("model").String())
	require.Equal(t, "a red fox in snow", doc.Get("input.0.content.0.text").String(), string(body))
	require.JSONEq(t, `[{"type":"text"},{"type":"image","aspect_ratio":"3:2","image_size":"2K","mime_type":"image/png"}]`, doc.Get("response_format").Raw)
	var lossy []string
	for _, a := range req.FieldAudit {
		if a.Kind == canonical.FieldAuditKindLossy {
			lossy = append(lossy, a.WirePath)
		}
	}
	require.ElementsMatch(t, []string{"$.image.quality"}, lossy)
}

func TestInteractionsV1RejectsPNGOutputFormatAsLossy(t *testing.T) {
	bridge := interactionsBridgeFor(t, "google.conversation.interactions.create~v1")
	req := &canonical.Request{
		Model:               "gemini-3-pro-image-preview",
		Operation:           canonical.OperationGenerate,
		OperationID:         "conversation.chat_completions.create",
		InboundEndpointType: "conversation",
		ClientFormat:        canonical.FormatOpenAI,
		Messages:            projectedMessages("a red fox in snow"),
		Image:               &canonical.ImageRequest{Verb: canonical.ImageVerbGenerate, Prompt: "a red fox in snow", Size: "1536x1024", OutputFormat: "png", Quality: "high"},
	}
	body, err := bridge.EncodeRequest(req)
	require.NoError(t, err)
	doc := gjson.ParseBytes(body)
	require.JSONEq(t, `[{"type":"text"},{"type":"image","aspect_ratio":"3:2","image_size":"2K"}]`, doc.Get("response_format").Raw)
	var lossy []string
	for _, a := range req.FieldAudit {
		if a.Kind == canonical.FieldAuditKindLossy {
			lossy = append(lossy, a.WirePath)
		}
	}
	require.ElementsMatch(t, []string{"$.image.quality", "$.image.output_format"}, lossy)
}

func TestInteractionsProjectedImageKeepsExplicitShape(t *testing.T) {
	bridge := interactionsBridge(t)
	req := &canonical.Request{
		Model:               "gemini-3-pro-image-preview",
		Operation:           canonical.OperationGenerate,
		InboundEndpointType: "conversation",
		ClientFormat:        canonical.FormatGemini,
		Messages:            projectedMessages("skyline"),
		Image:               &canonical.ImageRequest{Verb: canonical.ImageVerbGenerate, Prompt: "skyline", AspectRatio: "21:9", Resolution: canonical.ImageResolution4K, OutputFormat: "jpeg"},
	}
	body, err := bridge.EncodeRequest(req)
	require.NoError(t, err)
	require.JSONEq(t, `[{"type":"text"},{"type":"image","aspect_ratio":"21:9","image_size":"4K","mime_type":"image/jpeg"}]`, gjson.GetBytes(body, "response_format").Raw)
	require.Empty(t, req.FieldAudit)
}

func TestInteractionsProjectedImageSupports8KBackgroundAndTask(t *testing.T) {
	bridge := interactionsBridge(t)
	req := &canonical.Request{
		Model:               "gemini-nano-banana-3",
		Operation:           canonical.OperationGenerate,
		InboundEndpointType: "conversation",
		ClientFormat:        canonical.FormatGemini,
		Messages:            projectedMessages("layered poster"),
		Image: &canonical.ImageRequest{
			Verb:        canonical.ImageVerbGenerate,
			Prompt:      "layered poster",
			AspectRatio: "3:4",
			Resolution:  canonical.ImageResolution8K,
			Background:  "transparent",
			Extras:      canonical.Extras{"task": []byte(`"SVG_LAYERING"`)},
		},
	}
	body, err := bridge.EncodeRequest(req)
	require.NoError(t, err)
	require.JSONEq(t, `[{"type":"text"},{"type":"image","aspect_ratio":"3:4","image_size":"8K","background":"transparent","mime_type":"image/png"}]`, gjson.GetBytes(body, "response_format").Raw)
	require.Equal(t, "svg_layering", gjson.GetBytes(body, "generation_config.image_config.task").String())
	require.Empty(t, req.FieldAudit)
}

func TestInteractionsProjectedImageOfficialTransparentTaskAndUnsupportedFormats(t *testing.T) {
	t.Run("typed Task encodes svg_layering and upscale", func(t *testing.T) {
		bridge := interactionsBridge(t)
		for _, tc := range []struct {
			in   string
			want string
		}{
			{"SVG_LAYERING", "svg_layering"},
			{"upscale", "upscale"},
		} {
			req := &canonical.Request{
				Model:               "gemini-nano-banana-3",
				Operation:           canonical.OperationGenerate,
				InboundEndpointType: "conversation",
				ClientFormat:        canonical.FormatGemini,
				Messages:            projectedMessages("upscale poster"),
				Image: &canonical.ImageRequest{
					Verb:   canonical.ImageVerbGenerate,
					Prompt: "upscale poster",
					Task:   tc.in,
				},
			}
			body, err := bridge.EncodeRequest(req)
			require.NoError(t, err)
			require.Equal(t, tc.want, gjson.GetBytes(body, "generation_config.image_config.task").String())
		}
	})

	t.Run("transparent with jpeg coerces to image/png with lossy audit", func(t *testing.T) {
		bridge := interactionsBridge(t)
		req := &canonical.Request{
			Model:               "gemini-nano-banana-3",
			Operation:           canonical.OperationGenerate,
			InboundEndpointType: "conversation",
			ClientFormat:        canonical.FormatGemini,
			Messages:            projectedMessages("icon"),
			Image: &canonical.ImageRequest{
				Verb:         canonical.ImageVerbGenerate,
				Prompt:       "icon",
				Background:   "transparent",
				OutputFormat: "jpeg",
			},
		}
		body, err := bridge.EncodeRequest(req)
		require.NoError(t, err)
		require.JSONEq(t, `[{"type":"text"},{"type":"image","background":"transparent","mime_type":"image/png"}]`, gjson.GetBytes(body, "response_format").Raw)
		var lossy []string
		for _, a := range req.FieldAudit {
			if a.Kind == canonical.FieldAuditKindLossy {
				lossy = append(lossy, a.WirePath)
			}
		}
		require.Contains(t, lossy, "$.image.output_format")
	})

	t.Run("gif and webp record clear lossy handling", func(t *testing.T) {
		bridge := interactionsBridge(t)
		for _, fmtName := range []string{"gif", "webp"} {
			req := &canonical.Request{
				Model:               "gemini-nano-banana-3",
				Operation:           canonical.OperationGenerate,
				InboundEndpointType: "conversation",
				ClientFormat:        canonical.FormatGemini,
				Messages:            projectedMessages("sticker"),
				Image: &canonical.ImageRequest{
					Verb:         canonical.ImageVerbGenerate,
					Prompt:       "sticker",
					OutputFormat: fmtName,
				},
			}
			body, err := bridge.EncodeRequest(req)
			require.NoError(t, err)
			require.False(t, gjson.GetBytes(body, "response_format.1.mime_type").Exists())
			var found bool
			for _, a := range req.FieldAudit {
				if a.Kind == canonical.FieldAuditKindLossy && a.WirePath == "$.image.output_format" {
					found = true
				}
			}
			require.True(t, found, "expected lossy audit for output_format=%s", fmtName)
		}
	})
}

func TestInteractionsProjectedImageSupportsTransparentPNGSeedAndMaskAnnotations(t *testing.T) {
	bridge := interactionsBridge(t)
	seed := int64(42)
	req := &canonical.Request{
		Model:               "gemini-nano-banana-3",
		Operation:           canonical.OperationGenerate,
		InboundEndpointType: "conversation",
		ClientFormat:        canonical.FormatGemini,
		Messages: []canonical.Message{{
			Role: canonical.RoleUser,
			Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeImage, Image: &canonical.ImageContent{Data: "AAAA", MediaType: "image/png", ReferenceType: "BASE_IMAGE"}},
				{Type: canonical.ContentTypeImage, Image: &canonical.ImageContent{Data: "BBBB", MediaType: "image/png", ReferenceType: "MASK"}},
				{Type: canonical.ContentTypeText, Text: "replace the masked region"},
			},
		}},
		Image: &canonical.ImageRequest{
			Verb:         canonical.ImageVerbEdit,
			Prompt:       "replace the masked region",
			Background:   "transparent",
			OutputFormat: "png",
			Seed:         &seed,
		},
	}
	body, err := bridge.EncodeRequest(req)
	require.NoError(t, err)
	doc := gjson.ParseBytes(body)
	require.JSONEq(t, `[{"type":"text"},{"type":"image","background":"transparent","mime_type":"image/png"}]`, doc.Get("response_format").Raw)
	require.Equal(t, int64(42), doc.Get("generation_config.seed").Int())
	require.Equal(t, "image_metadata", doc.Get("input.0.content.0.annotations.0.type").String())
	require.Equal(t, "base_image", doc.Get("input.0.content.0.annotations.0.reference_type").String())
	require.Equal(t, "image_metadata", doc.Get("input.0.content.1.annotations.0.type").String())
	require.Equal(t, "mask", doc.Get("input.0.content.1.annotations.0.reference_type").String())
	require.Empty(t, req.FieldAudit)
}

func TestInteractionsHardMaskAnnotationsDecodeToCanonicalReferenceType(t *testing.T) {
	bridge := interactionsBridge(t)
	wire := []byte(`{
		"model":"gemini-nano-banana-3",
		"input":[
			{"type":"image","mime_type":"image/png","data":"AAAA","annotations":[{"type":"image_metadata","reference_type":"base_image"}]},
			{"type":"image","mime_type":"image/png","data":"BBBB","annotations":[{"type":"image_metadata","reference_type":"mask"}]},
			{"type":"text","text":"replace the masked region"}
		]
	}`)
	req, err := bridge.DecodeRequest(wire, nil)
	require.NoError(t, err)
	require.Len(t, req.Messages, 1)
	require.Len(t, req.Messages[0].Content, 3)
	require.Equal(t, "BASE_IMAGE", req.Messages[0].Content[0].Image.ReferenceType)
	require.Equal(t, "MASK", req.Messages[0].Content[1].Image.ReferenceType)
}

func TestInteractionsEncodesProjectedEmbeddingRequest(t *testing.T) {
	bridge := interactionsBridge(t)
	req := &canonical.Request{
		Model:               "gemini-3-flash-preview",
		Operation:           canonical.OperationResource,
		OperationID:         "conversation.chat_completions.create",
		InboundEndpointType: "conversation",
		ClientFormat:        canonical.FormatOpenAI,
		Messages:            projectedMessages("a\nb"),
	}
	body, err := bridge.EncodeRequest(req)
	require.NoError(t, err)
	require.Equal(t, "a\nb", gjson.GetBytes(body, "input.0.content.0.text").String(), string(body))
	require.False(t, gjson.GetBytes(body, "response_format").Exists())
}

func TestProjectedConversationShape(t *testing.T) {
	base := func() *canonical.Request {
		return &canonical.Request{InboundEndpointType: "conversation", Operation: canonical.OperationGenerate, Messages: projectedMessages("x")}
	}
	require.True(t, projectedConversation(base()))
	withImage := base()
	withImage.Image = &canonical.ImageRequest{Prompt: "x"}
	require.True(t, projectedConversation(withImage))
	noMessages := base()
	noMessages.Messages = nil
	require.False(t, projectedConversation(noMessages))
	embedding := base()
	embedding.Embedding = &canonical.EmbeddingRequest{}
	require.False(t, projectedConversation(embedding))
	count := base()
	count.Operation = canonical.OperationCountTokens
	require.False(t, projectedConversation(count))
	imageEndpoint := base()
	imageEndpoint.InboundEndpointType = "image"
	require.False(t, projectedConversation(imageEndpoint))
}
