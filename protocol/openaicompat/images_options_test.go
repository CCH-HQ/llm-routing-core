// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaicompat

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestOpenAIImagesOptions(t *testing.T) {
	t.Parallel()
	genAdapter, err := NewAdapter().ForEndpoint("openai.image.generate")
	require.NoError(t, err)

	// 1) IMG-116: safety_identifier precedence over user, both preserved on v1 OpenAI/Azure, audited on azure~dated.
	genHeaders := http.Header{}
	genHeaders.Set("X-Gateway-Request-Path", "/v1/images/generations")
	genHeaders.Set("Content-Type", "application/json")
	req, err := genAdapter.DecodeRequest([]byte(`{"model":"gpt-image-1","prompt":"cube","user":"legacy-user","safety_identifier":"safe-42"}`), genHeaders)
	require.NoError(t, err)
	require.Equal(t, "safe-42", req.Image.User)

	genWire, err := genAdapter.EncodeRequest(req)
	require.NoError(t, err)
	require.Equal(t, "safe-42", gjson.GetBytes(genWire, "safety_identifier").String())
	require.Equal(t, "legacy-user", gjson.GetBytes(genWire, "user").String())

	azDatedAdapter, err := NewAdapter().ForEndpoint("azure.image.generate~dated")
	require.NoError(t, err)
	reqDated, err := genAdapter.DecodeRequest([]byte(`{"model":"gpt-image-1","prompt":"cube","user":"legacy-user","safety_identifier":"safe-42"}`), genHeaders)
	require.NoError(t, err)
	azDatedWire, err := azDatedAdapter.EncodeRequest(reqDated)
	require.NoError(t, err)
	require.Equal(t, "legacy-user", gjson.GetBytes(azDatedWire, "user").String())
	require.False(t, gjson.GetBytes(azDatedWire, "safety_identifier").Exists())
	var hasSafetyLossy bool
	for _, f := range reqDated.FieldAudit {
		if f.Kind == "lossy" && f.WireName == "safety_identifier" {
			hasSafetyLossy = true
		}
	}
	require.True(t, hasSafetyLossy, "expected lossy audit for safety_identifier on azure~dated when both present")

	onlySafetyReq, err := genAdapter.DecodeRequest([]byte(`{"model":"gpt-image-1","prompt":"cube","safety_identifier":"safe-only"}`), genHeaders)
	require.NoError(t, err)
	onlySafetyWire, err := genAdapter.EncodeRequest(onlySafetyReq)
	require.NoError(t, err)
	require.Equal(t, "safe-only", gjson.GetBytes(onlySafetyWire, "safety_identifier").String())
	require.False(t, gjson.GetBytes(onlySafetyWire, "user").Exists())

	// 2) IMG-117 / GPT Image 2.6: moderation preserved on both JSON and multipart /v1/images/edits (only azure~dated omits moderation).
	editAdapter, err := NewAdapter().ForEndpoint("openai.image.edit")
	require.NoError(t, err)
	jsonEditReq := &canonical.Request{
		Operation:           canonical.OperationGenerate,
		OperationID:         operationImageEdit,
		InboundEndpointType: "image",
		ClientFormat:        canonical.FormatOpenAI,
		Model:               "gpt-image-2.6-sunburst",
		Image: &canonical.ImageRequest{
			Verb:         canonical.ImageVerbEdit,
			Prompt:       "edit sky",
			Moderation:   "low",
			SourceImages: []canonical.MediaRef{{Kind: canonical.MediaKindImage, SourcePath: "https://example.com/in.png"}},
		},
	}
	jsonEditWire, err := editAdapter.EncodeRequest(jsonEditReq)
	require.NoError(t, err)
	require.Equal(t, "low", gjson.GetBytes(jsonEditWire, "moderation").String())

	mpEditReq := &canonical.Request{
		Operation:           canonical.OperationGenerate,
		OperationID:         operationImageEdit,
		InboundEndpointType: "image",
		ClientFormat:        canonical.FormatOpenAI,
		Model:               "gpt-image-2.6-sunburst",
		ProviderScopedFields: map[string]any{
			"provider.openai.image.multipart": true,
		},
		Image: &canonical.ImageRequest{
			Verb:         canonical.ImageVerbEdit,
			Prompt:       "edit sky",
			Moderation:   "low",
			SourceImages: []canonical.MediaRef{{Kind: canonical.MediaKindImage, MIMEType: "image/png", Inline: []byte("\x89PNG\r\n\x1a\n")}},
		},
	}
	mpEditWire, err := editAdapter.EncodeRequest(mpEditReq)
	require.NoError(t, err)
	require.Contains(t, string(mpEditWire), `name="moderation"`)
	require.Contains(t, string(mpEditWire), "\r\n\r\nlow\r\n")
	for _, f := range mpEditReq.FieldAudit {
		require.NotEqual(t, "moderation", f.WireName, "unexpected lossy audit for OpenAI multipart moderation")
	}

	azDatedEditAdapter, err := NewAdapter().ForEndpoint("azure.image.edit~dated")
	require.NoError(t, err)
	azDatedEditReq := &canonical.Request{
		Operation:           canonical.OperationGenerate,
		OperationID:         operationImageEdit,
		InboundEndpointType: "image",
		ClientFormat:        canonical.FormatOpenAI,
		Model:               "gpt-image-1",
		Image: &canonical.ImageRequest{
			Verb:         canonical.ImageVerbEdit,
			Prompt:       "edit sky",
			Moderation:   "low",
			SourceImages: []canonical.MediaRef{{Kind: canonical.MediaKindImage, MIMEType: "image/png", Inline: []byte("\x89PNG\r\n\x1a\n")}},
		},
	}
	azDatedEditWire, err := azDatedEditAdapter.EncodeRequest(azDatedEditReq)
	require.NoError(t, err)
	require.NotContains(t, string(azDatedEditWire), `name="moderation"`)
	var hasModLossy bool
	for _, f := range azDatedEditReq.FieldAudit {
		if f.Kind == "lossy" && f.WireName == "moderation" {
			hasModLossy = true
		}
	}
	require.True(t, hasModLossy, "expected lossy audit for azure~dated multipart moderation, got %+v", azDatedEditReq.FieldAudit)

	// 3) IMG-120: free-form total-pixel floor (655_360) and ceiling (8_294_400).
	sw, sh := clampOpenAIFreeFormDimensions(512, 512)
	require.GreaterOrEqual(t, sw*sh, int64(655_360), fmt.Sprintf("got %dx%d (%d px)", sw, sh, sw*sh))

	hw, hh := clampOpenAIFreeFormDimensions(4096, 4096)
	require.LessOrEqual(t, hw*hh, int64(8_294_400), fmt.Sprintf("got %dx%d (%d px)", hw, hh, hw*hh))

	// 4) IMG-126: sanitize top-level response quality and background enums.
	badResp := &canonical.Response{
		Choices: []canonical.Choice{{
			Message: canonical.Message{
				Role: canonical.RoleAssistant,
				Content: []canonical.ContentBlock{{
					Type: canonical.ContentTypeImage,
					Image: &canonical.ImageContent{
						Data:       "iVBORw0KGgo=",
						MediaType:  "image/png",
						Quality:    "mock",
						Background: "bogus",
					},
				}},
			},
		}},
	}
	badRespWire, err := genAdapter.EncodeResponse(badResp)
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(badRespWire, "quality").Exists())
	require.False(t, gjson.GetBytes(badRespWire, "background").Exists())

	// 5) IMG-129: stream error envelope includes code and param keys.
	evts, err := encodeOpenAIImagesStreamError(&canonical.StreamEvent{
		Error: &canonical.StreamError{Message: "boom", Type: "server_error"},
	})
	require.NoError(t, err)
	require.Len(t, evts, 1)
	require.True(t, gjson.GetBytes(evts[0].Data, "error.code").Exists())
	require.True(t, gjson.GetBytes(evts[0].Data, "error.param").Exists())

	// 6) IMG-1119: Azure prompt_filter_results & data[].content_filter_results preserved across round-trip.
	azBound, err := NewAdapter().ForEndpoint("azure.image.generate")
	require.NoError(t, err)
	azAdapter := azBound.(*Adapter)
	azRaw := []byte(`{
		"created": 1700000000,
		"prompt_filter_results": {"hate": {"filtered": false, "severity": "safe"}},
		"data": [{
			"b64_json": "iVBORw0KGgo=",
			"revised_prompt": "a calm lake",
			"content_filter_results": {"violence": {"filtered": false, "severity": "safe"}}
		}]
	}`)
	azDecoded, err := azAdapter.DecodeOperationResponse(operationImageGenerate, azRaw, nil)
	require.NoError(t, err)
	azEncoded, err := azAdapter.EncodeResponse(azDecoded)
	require.NoError(t, err)
	require.Equal(t, "safe", gjson.GetBytes(azEncoded, "prompt_filter_results.hate.severity").String())
	require.Equal(t, "safe", gjson.GetBytes(azEncoded, "data.0.content_filter_results.violence.severity").String())
}
