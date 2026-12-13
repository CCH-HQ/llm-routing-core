// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaicompat

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func boundXAIAdapter(t *testing.T, key string) protocol.Adapter {
	t.Helper()
	b, err := NewAdapter().ForEndpoint(key)
	require.NoError(t, err)
	return b
}

func TestXAIImageGenerateRejectsReferenceImagesAndMasks(t *testing.T) {
	t.Parallel()
	gen := boundXAIAdapter(t, "xai.image.generate")

	req := &canonical.Request{
		Operation:           canonical.OperationGenerate,
		OperationID:         operationImageEdit,
		InboundEndpointType: "image",
		ClientFormat:        canonical.FormatOpenAI,
		Model:               "grok-imagine-image-2.0",
		Image: &canonical.ImageRequest{
			Prompt:       "make it blue",
			SourceImages: []canonical.MediaRef{{Kind: canonical.MediaKindImage, MIMEType: "image/png", Inline: []byte("\x89PNG\r\n\x1a\n")}},
		},
	}
	_, err := gen.EncodeRequest(req)
	var unsup *structure.UnsupportedError
	require.ErrorAs(t, err, &unsup)
	require.Equal(t, "image", unsup.Field)
}

func TestXAIImageEditJSONSingleMultiFileIDAndLimits(t *testing.T) {
	t.Parallel()
	edit := boundXAIAdapter(t, "xai.image.edit")

	png := []byte("\x89PNG\r\n\x1a\n")

	singleReq := &canonical.Request{
		Operation:           canonical.OperationGenerate,
		OperationID:         operationImageEdit,
		InboundEndpointType: "image",
		ClientFormat:        canonical.FormatOpenAI,
		Model:               "grok-imagine-image-2.0",
		Image: &canonical.ImageRequest{
			Prompt:       "turn day into night",
			AspectRatio:  "16:9",
			SourceImages: []canonical.MediaRef{{Kind: canonical.MediaKindImage, MIMEType: "image/png", Inline: png}},
		},
	}
	singleWire, err := edit.EncodeRequest(singleReq)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(gjson.GetBytes(singleWire, "image.url").String(), "data:image/png;base64,"))
	require.Equal(t, "image_url", gjson.GetBytes(singleWire, "image.type").String())
	require.False(t, gjson.GetBytes(singleWire, "images").Exists())
	require.False(t, gjson.GetBytes(singleWire, "aspect_ratio").Exists())
	require.Nil(t, singleReq.ProviderScopedFields["provider.openai.multipart_content_type"])

	multiReq := &canonical.Request{
		Operation:           canonical.OperationGenerate,
		OperationID:         operationImageEdit,
		InboundEndpointType: "image",
		ClientFormat:        "xai",
		Model:               "grok-imagine-image-2.0",
		Image: &canonical.ImageRequest{
			Prompt:      "combine <IMAGE_0> and <IMAGE_1>",
			AspectRatio: "21:9",
			Quality:     "medium",
			SourceImages: []canonical.MediaRef{
				{Kind: canonical.MediaKindImage, SourcePath: "file_7de029f4-eb66-42ee-87f8-b2a9d9e7466a"},
				{Kind: canonical.MediaKindImage, SourcePath: "https://example.com/ref.jpg"},
			},
		},
	}
	multiWire, err := edit.EncodeRequest(multiReq)
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(multiWire, "image").Exists())
	require.Equal(t, int64(2), gjson.GetBytes(multiWire, "images.#").Int())
	require.Equal(t, "file_7de029f4-eb66-42ee-87f8-b2a9d9e7466a", gjson.GetBytes(multiWire, "images.0.file_id").String())
	require.False(t, gjson.GetBytes(multiWire, "images.0.url").Exists())
	require.Equal(t, "https://example.com/ref.jpg", gjson.GetBytes(multiWire, "images.1.url").String())
	require.Equal(t, "21:9", gjson.GetBytes(multiWire, "aspect_ratio").String())
	require.Equal(t, "medium", gjson.GetBytes(multiWire, "quality").String())

	sixRefs := make([]canonical.MediaRef, 6)
	for i := range sixRefs {
		sixRefs[i] = canonical.MediaRef{Kind: canonical.MediaKindImage, SourcePath: "https://example.com/r.png"}
	}
	_, err = edit.EncodeRequest(&canonical.Request{
		Operation:   canonical.OperationGenerate,
		OperationID: operationImageEdit,
		Model:       "grok-imagine-image-2.0",
		Image:       &canonical.ImageRequest{Prompt: "combine all", SourceImages: sixRefs},
	})
	var unsup *structure.UnsupportedError
	require.ErrorAs(t, err, &unsup)
	require.Equal(t, "images", unsup.Field)
}

func TestXAIImageGenerateOptionsSizeMappingDeferredAndLossyAudit(t *testing.T) {
	t.Parallel()
	gen := boundXAIAdapter(t, "xai.image.generate")

	n := 14
	seed := int64(42)
	comp := 85
	partials := 2
	req := &canonical.Request{
		Operation:           canonical.OperationGenerate,
		OperationID:         operationImageGenerate,
		InboundEndpointType: "image",
		ClientFormat:        "ark",
		Model:               "grok-imagine-image-2.0",
		Stream:              true,
		Image: &canonical.ImageRequest{
			Prompt:            "a cyberpunk skyline",
			N:                 &n,
			Size:              "1792x1024",
			Quality:           "high",
			Style:             "vivid",
			Background:        "transparent",
			OutputFormat:      "webp",
			OutputCompression: &comp,
			Moderation:        "low",
			InputFidelity:     "high",
			PartialImages:     &partials,
			Seed:              &seed,
			NegativePrompt:    "blurry",
		},
	}
	wire, err := gen.EncodeRequest(req)
	require.NoError(t, err)
	require.Equal(t, int64(10), gjson.GetBytes(wire, "n").Int())
	require.Equal(t, "16:9", gjson.GetBytes(wire, "aspect_ratio").String())
	require.Equal(t, "2k", gjson.GetBytes(wire, "resolution").String())
	require.Equal(t, "b64_json", gjson.GetBytes(wire, "response_format").String())
	for _, forbidden := range []string{"size", "quality", "style", "background", "output_format", "output_compression", "moderation", "input_fidelity", "partial_images", "seed", "negative_prompt", "stream"} {
		require.False(t, gjson.GetBytes(wire, forbidden).Exists(), "forbidden key %q leaked into xAI wire body: %s", forbidden, string(wire))
	}
	audited := map[string]bool{}
	for _, entry := range req.FieldAudit {
		if entry.Kind == "lossy" {
			audited[entry.WireName] = true
		}
	}
	for _, expected := range []string{"n", "size", "quality", "style", "background", "output_format", "output_compression", "moderation", "input_fidelity", "partial_images", "seed", "negative_prompt", "stream"} {
		require.True(t, audited[expected], "missing lossy audit for %q", expected)
	}

	hdr := http.Header{"Content-Type": {"application/json"}, "X-Gateway-Request-Path": {"/v1/images/generations"}}
	xaiRaw := `{"model":"grok-imagine-image-2.0","prompt":"sunset","n":2,"deferred":true,"output":{"upload_urls":["https://u1.invalid/a","https://u1.invalid/b"]},"storage_options":{"filename":"sunset.jpg","expires_after":7200,"public_url":{"expires_after":3600}}}`
	decoded, err := gen.DecodeRequest([]byte(xaiRaw), hdr)
	require.NoError(t, err)
	require.Empty(t, decoded.FieldAudit, "deferred/output/storage_options must not be sdk_unknown")

	reencoded, err := gen.EncodeRequest(decoded)
	require.NoError(t, err)
	require.True(t, gjson.GetBytes(reencoded, "deferred").Bool())
	require.Equal(t, int64(2), gjson.GetBytes(reencoded, "output.upload_urls.#").Int())
	require.Equal(t, "sunset.jpg", gjson.GetBytes(reencoded, "storage_options.filename").String())
	require.False(t, gjson.GetBytes(reencoded, "response_format").Exists())

	decoded.Image.ResponseFormat = "b64_json"
	_, err = gen.EncodeRequest(decoded)
	var unsup *structure.UnsupportedError
	require.ErrorAs(t, err, &unsup)
	require.Equal(t, "response_format", unsup.Field)
}

func TestXAIImageResponseMIMETypeDeferredAndInt64Ticks(t *testing.T) {
	t.Parallel()
	gen := boundXAIAdapter(t, "xai.image.generate").(*Adapter)

	const bigTicks int64 = 9007199254740993
	respBody := `{"data":[{"url":"https://imgen.x.ai/x/1.jpg","mime_type":"image/jpeg"}],"usage":{"cost_in_usd_ticks":9007199254740993,"input_tokens":12,"output_tokens":256,"total_tokens":268}}`
	resp, err := gen.DecodeOperationResponse(operationImageGenerate, []byte(respBody), nil)
	require.NoError(t, err)
	require.Len(t, resp.Choices, 1)
	require.Len(t, resp.Choices[0].Message.Content, 1)
	img := resp.Choices[0].Message.Content[0].Image
	require.NotNil(t, img)
	require.Equal(t, "image/jpeg", img.MediaType)
	require.Equal(t, bigTicks, resp.UnbilledUsage["cost_in_usd_ticks"])
	require.EqualValues(t, 12, resp.Usage.InputTokens)
	require.EqualValues(t, 256, resp.Usage.OutputTokens)

	reencoded, err := gen.EncodeResponse(resp)
	require.NoError(t, err)
	var check struct {
		Data []struct {
			URL      string `json:"url"`
			MIMEType string `json:"mime_type"`
		} `json:"data"`
		Usage struct {
			CostInUSDTicks int64 `json:"cost_in_usd_ticks"`
		} `json:"usage"`
	}
	require.NoError(t, json.Unmarshal(reencoded, &check))
	require.Equal(t, bigTicks, check.Usage.CostInUSDTicks)
	require.Equal(t, "image/jpeg", check.Data[0].MIMEType)

	submitResp, err := gen.DecodeOperationResponse(operationImageGenerate, []byte(`{"request_id":"req_123"}`), nil)
	require.NoError(t, err)
	require.Equal(t, "req_123", submitResp.Resource.ID)

	_, err = gen.DecodeOperationResponse(operationImageGenerate, []byte(`{"status":"failed","error":{"code":"content_policy_violation","message":"blocked by moderation"}}`), nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "content_policy_violation")
	require.Contains(t, err.Error(), "blocked by moderation")
}

func TestMultipartOnlyOpenAICompatImageEditRejectsUnreadableReferences(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"azure.image.edit", "azure.image.edit~dated", "deepinfra.image.edit"} {
		adapter, err := NewAdapter().ForEndpoint(key)
		require.NoError(t, err)
		_, err = adapter.EncodeRequest(&canonical.Request{
			Operation:           canonical.OperationGenerate,
			OperationID:         operationImageEdit,
			InboundEndpointType: "image",
			ClientFormat:        canonical.FormatOpenAI,
			Model:               "gpt-image-1",
			Image: &canonical.ImageRequest{
				Prompt:       "make it blue",
				SourceImages: []canonical.MediaRef{{Kind: canonical.MediaKindImage, SourcePath: "https://example.com/cube.png"}},
			},
		})
		var unsup *structure.UnsupportedError
		require.True(t, errors.As(err, &unsup), "%s must reject remote URL edit with UnsupportedError, got %v", key, err)
		require.Equal(t, "image", unsup.Field)
	}
}

func TestXAIImageRefRejectsNonHTTPSchemesAndAcceptsArbitraryFileIDs(t *testing.T) {
	t.Parallel()
	edit := boundXAIAdapter(t, "xai.image.edit")

	for _, bad := range []string{"gs://my-bucket/ref.png", "s3://bucket/ref.png", "ftp://example.com/ref.png", ""} {
		_, err := edit.EncodeRequest(&canonical.Request{
			Operation:           canonical.OperationGenerate,
			OperationID:         operationImageEdit,
			InboundEndpointType: "image",
			ClientFormat:        "xai",
			Model:               "grok-imagine-image-2.0",
			Image: &canonical.ImageRequest{
				Prompt:       "edit image",
				SourceImages: []canonical.MediaRef{{Kind: canonical.MediaKindImage, SourcePath: bad}},
			},
		})
		var unsup *structure.UnsupportedError
		require.ErrorAs(t, err, &unsup, "expected UnsupportedError for %q", bad)
		require.Equal(t, "image", unsup.Field)
	}

	wire, err := edit.EncodeRequest(&canonical.Request{
		Operation:           canonical.OperationGenerate,
		OperationID:         operationImageEdit,
		InboundEndpointType: "image",
		ClientFormat:        "xai",
		Model:               "grok-imagine-image-2.0",
		Image: &canonical.ImageRequest{
			Prompt:       "edit uploaded asset",
			SourceImages: []canonical.MediaRef{{Kind: canonical.MediaKindImage, SourcePath: "019582a1-7c4d-7f00-8000-0123456789ab"}},
		},
	})
	require.NoError(t, err)
	require.Equal(t, "019582a1-7c4d-7f00-8000-0123456789ab", gjson.GetBytes(wire, "image.file_id").String())
	require.False(t, gjson.GetBytes(wire, "image.url").Exists())
}

func TestXAIImageStorageOptionsPublicURLValidationAndFileOutputRoundTrip(t *testing.T) {
	t.Parallel()
	gen := boundXAIAdapter(t, "xai.image.generate").(*Adapter)

	for _, invalidPub := range []string{`"yes"`, `123`, `[1]`} {
		_, err := gen.EncodeRequest(&canonical.Request{
			Operation:           canonical.OperationGenerate,
			OperationID:         operationImageGenerate,
			InboundEndpointType: "image",
			ClientFormat:        "xai",
			Model:               "grok-imagine-image-2.0",
			Image: &canonical.ImageRequest{
				Prompt: "sunset",
				Extras: map[string]json.RawMessage{
					"storage_options": json.RawMessage(`{"filename":"sunset.jpg","public_url":` + invalidPub + `}`),
				},
			},
		})
		var unsup *structure.UnsupportedError
		require.ErrorAs(t, err, &unsup, "expected UnsupportedError for public_url=%s", invalidPub)
		require.Equal(t, "storage_options.public_url", unsup.Field)
	}

	okWire, err := gen.EncodeRequest(&canonical.Request{
		Operation:           canonical.OperationGenerate,
		OperationID:         operationImageGenerate,
		InboundEndpointType: "image",
		ClientFormat:        "xai",
		Model:               "grok-imagine-image-2.0",
		Image: &canonical.ImageRequest{
			Prompt: "sunset",
			Extras: map[string]json.RawMessage{
				"storage_options": json.RawMessage(`{"filename":"sunset.jpg","public_url":true}`),
			},
		},
	})
	require.NoError(t, err)
	require.True(t, gjson.GetBytes(okWire, "storage_options.public_url").Bool())

	respRaw := `{"data":[{"url":"https://imgen.x.ai/x/1.jpg","mime_type":"image/jpeg","file_output":{"file_id":"019582a1-1111","filename":"sunset-0.jpg"}},{"mime_type":"image/jpeg","file_output":{"file_id":"019582a1-2222","filename":"sunset-1.jpg"},"storage_error":{"code":"public_url_failed","message":"bucket quota"}}],"usage":{"cost_in_usd_ticks":50000}}`
	decoded, err := gen.DecodeOperationResponse(operationImageGenerate, []byte(respRaw), nil)
	require.NoError(t, err)
	require.Len(t, decoded.Choices[0].Message.Content, 2)

	reencoded, err := gen.EncodeResponse(decoded)
	require.NoError(t, err)
	require.Equal(t, "019582a1-1111", gjson.GetBytes(reencoded, "data.0.file_output.file_id").String())
	require.Equal(t, "https://imgen.x.ai/x/1.jpg", gjson.GetBytes(reencoded, "data.0.url").String())
	require.Equal(t, "019582a1-2222", gjson.GetBytes(reencoded, "data.1.file_output.file_id").String())
	require.Equal(t, "public_url_failed", gjson.GetBytes(reencoded, "data.1.storage_error.code").String())
	require.False(t, gjson.GetBytes(reencoded, "data.1.url").Exists())
}

func TestXAIDecimalAspectRatiosParseNearestAndDimensions(t *testing.T) {
	t.Parallel()
	w, h, ok := canonical.ParseAspectRatio("9:19.5")
	require.True(t, ok)
	require.Equal(t, int64(90), w)
	require.Equal(t, int64(195), h)

	w2, h2, ok2 := canonical.ParseAspectRatio("19.5:9")
	require.True(t, ok2)
	require.Equal(t, int64(195), w2)
	require.Equal(t, int64(90), h2)

	require.Equal(t, "9:19.5", canonical.NearestAspectRatio(1170, 2535, xaiNumericAspectRatios20))
	require.Equal(t, "19.5:9", canonical.NearestAspectRatio(2535, 1170, xaiNumericAspectRatios20))

	dw, dh := canonical.ImageDimensionsFor("9:19.5", 2048)
	require.Equal(t, int64(945), dw)
	require.Equal(t, int64(2048), dh)
}

// XAIImageSentFields 给出出站请求实际写入的 resolution 与 quality(计费价格档按它们判定),不记录字段审计。
func TestXAIImageSentFields(t *testing.T) {
	req := &canonical.Request{ClientFormat: canonical.FormatOpenAI, Model: "grok-imagine-image-2.0",
		Image: &canonical.ImageRequest{Prompt: "a cat", Size: "2048x1152", Quality: "medium"}}
	fields, ok := XAIImageSentFields("xai.image.generate", req)
	require.True(t, ok)
	require.Equal(t, map[string]string{"resolution": "2k", "quality": "medium"}, fields)
	require.Empty(t, req.FieldAudit, "the size → resolution mapping is not recorded twice")

	req.Image = &canonical.ImageRequest{Prompt: "a cat", Size: "1280x720", Quality: "high"}
	fields, ok = XAIImageSentFields("xai.image.generate", req)
	require.True(t, ok)
	require.Empty(t, fields, "xAI defaults to 1k and the unsupported quality is dropped")

	_, ok = XAIImageSentFields("openai.image.generate", req)
	require.False(t, ok)
}
