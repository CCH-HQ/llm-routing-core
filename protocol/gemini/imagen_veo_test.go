// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package gemini

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestImagenAndVeoOptions(t *testing.T) {
	t.Parallel()
	a := NewAdapter()

	// 1) IMG-210 & IMG-222: Auto-mask mode without mask image bytes + prompt-less edit.
	autoMaskReq := &canonical.Request{
		OperationID:  "image.edit",
		ClientFormat: canonical.FormatGemini,
		Model:        "imagen-3.0-capability-001",
		Image: &canonical.ImageRequest{
			Verb:     canonical.ImageVerbEdit,
			MaskMode: "MASK_MODE_BACKGROUND",
			SourceImages: []canonical.MediaRef{
				{Kind: canonical.MediaKindImage, Inline: []byte("\x89PNG\r\n\x1a\n"), MIMEType: "image/png"},
			},
			Extras: canonical.Extras{
				"maskImageConfig": json.RawMessage(`{"dilation":0.02,"maskClasses":[125]}`),
			},
		},
	}
	autoMaskBody, err := a.EncodeRequest(autoMaskReq)
	require.NoError(t, err)
	refs := gjson.GetBytes(autoMaskBody, "instances.0.referenceImages").Array()
	require.Len(t, refs, 2)
	require.Equal(t, "REFERENCE_TYPE_MASK", refs[1].Get("referenceType").String())
	require.Equal(t, "MASK_MODE_BACKGROUND", refs[1].Get("maskImageConfig.maskMode").String())
	require.InDelta(t, 0.02, refs[1].Get("maskImageConfig.dilation").Float(), 1e-6)
	require.False(t, refs[1].Get("referenceImage").Exists())

	// 2) IMG-214 / IMG-1125: Cross-format N==nil defaults sampleCount=1; N>4 clamped to 4; N<1 rejected.
	crossReq := &canonical.Request{
		OperationID:  "image.generate",
		ClientFormat: canonical.FormatOpenAI,
		Model:        "imagen-4.0-generate-001",
		Image: &canonical.ImageRequest{
			Prompt:      "sunset",
			AspectRatio: "21:9", // IMG-217: snaps to 16:9
			Resolution:  "4K",   // IMG-216: clamps to 2K
		},
	}
	crossBody, err := a.EncodeRequest(crossReq)
	require.NoError(t, err)
	require.Equal(t, int64(1), gjson.GetBytes(crossBody, "parameters.sampleCount").Int())
	require.Equal(t, "16:9", gjson.GetBytes(crossBody, "parameters.aspectRatio").String())
	require.Equal(t, "2K", gjson.GetBytes(crossBody, "parameters.sampleImageSize").String())

	six := 6
	clampReq := &canonical.Request{
		OperationID:  "image.generate",
		ClientFormat: canonical.FormatGemini,
		Model:        "imagen-3.0-generate-002",
		Image: &canonical.ImageRequest{
			Prompt:       "forest",
			N:            &six,
			Resolution:   "2K",   // IMG-216: omitted on imagen-3
			OutputFormat: "webp", // IMG-215: omitted on Imagen
		},
	}
	clampBody, err := a.EncodeRequest(clampReq)
	require.NoError(t, err)
	require.Equal(t, int64(4), gjson.GetBytes(clampBody, "parameters.sampleCount").Int())
	require.False(t, gjson.GetBytes(clampBody, "parameters.sampleImageSize").Exists())
	require.False(t, gjson.GetBytes(clampBody, "parameters.outputOptions.mimeType").Exists())

	comp := 80
	pngCompReq := &canonical.Request{
		OperationID:  "image.generate",
		ClientFormat: canonical.FormatGemini,
		Model:        "imagen-4.0-generate-001",
		Image: &canonical.ImageRequest{
			Prompt:            "ocean",
			OutputFormat:      "png",
			OutputCompression: &comp,
		},
	}
	pngCompBody, err := a.EncodeRequest(pngCompReq)
	require.NoError(t, err)
	require.Equal(t, "image/png", gjson.GetBytes(pngCompBody, "parameters.outputOptions.mimeType").String())
	require.False(t, gjson.GetBytes(pngCompBody, "parameters.outputOptions.compressionQuality").Exists())

	zero := 0
	_, err = a.EncodeRequest(&canonical.Request{
		OperationID: "image.generate",
		Model:       "imagen-4.0-generate-001",
		Image:       &canonical.ImageRequest{Prompt: "bad", N: &zero},
	})
	require.Error(t, err)

	// 3) IMG-221 / IMG-1023: All-RAI-filtered HTTP 200 predictions return error.
	_, err = a.DecodeOperationResponse("image.generate", []byte(`{"predictions":[{"raiFilteredReason":"Responsible AI safety filter"}]}`), nil)
	require.Error(t, err)

	// 4) VID-174: Veo preserves storageUri and normalizes gcsOutputDirectory -> storageUri.
	veoReq, err := decodeGeminiVeoRequest([]byte(`{
		"instances":[{"prompt":"waves crashing"}],
		"parameters":{"gcsOutputDirectory":"gs://my-bucket/veo-out/","generateAudio":true,"seed":7}
	}`), "/v1beta/models/veo-3.0-generate-001:predictLongRunning")
	require.NoError(t, err)
	veoWire, err := a.EncodeRequest(veoReq)
	require.NoError(t, err)
	require.Equal(t, "gs://my-bucket/veo-out/", gjson.GetBytes(veoWire, "parameters.storageUri").String())
	require.True(t, gjson.GetBytes(veoWire, "parameters.generateAudio").Bool())
	require.Equal(t, int64(7), gjson.GetBytes(veoWire, "parameters.seed").Int())
}

func TestImagenResponseGCSURIMustBeCloudStorage(t *testing.T) {
	t.Parallel()
	a := NewAdapter()

	for _, body := range []string{
		`{"predictions":[{"gcsUri":"0"}]}`,
		`{"predictions":[{"gcsUri":"https://cdn.example.test/a.png"}]}`,
		`{"predictions":[{"bytesBase64Encoded":"aGk=","mimeType":"image/png"},{"gcsUri":"https://cdn.example.test/a.png"}]}`,
	} {
		_, err := a.DecodeOperationResponse(operationImageGenerate, []byte(body), nil)
		require.ErrorContains(t, err, "is not a gs:// URI", body)
	}

	_, err := a.DecodeOperationResponse(operationImageGenerate, []byte(`{"predictions":[{"raiFilteredReason":"blocked","gcsUri":" "}]}`), nil)
	require.ErrorContains(t, err, "blocked all predictions")

	resp, err := a.DecodeOperationResponse(operationImageGenerate, []byte(`{"predictions":[{"gcsUri":" gs://b/o.png ","mimeType":"image/png"}]}`), nil)
	require.NoError(t, err)
	wire, err := a.EncodeResponse(resp)
	require.NoError(t, err)
	require.Equal(t, "gs://b/o.png", gjson.GetBytes(wire, "predictions.0.gcsUri").String())
}
