// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging_test

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func samplePNGBase64(w, h int, c color.RGBA) string {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		for y := range h {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

// BE-027(1): multi-image OpenAI Images streams (n > 1) emit multiple image_generation.completed
// frames before EOF / [DONE]; the decoder must retain all images and usage instead of stopping
// on the first completed frame.
func TestOpenAIImageStreamDecoderRetainsMultipleCompletedImages(t *testing.T) {
	eng := convert.NewDefault()
	codec, err := eng.Codec("openai_image")
	require.NoError(t, err)

	dec, err := codec.NewStreamDecoder(structure.Call{Streaming: true, Endpoint: "openai.image.generate"})
	require.NoError(t, err)

	img1 := samplePNGBase64(8, 8, color.RGBA{R: 200, G: 40, B: 40, A: 255})
	img2 := samplePNGBase64(12, 8, color.RGBA{R: 40, G: 40, B: 200, A: 255})
	frames := []structure.Frame{
		{Event: "image_generation.partial_image", Data: []byte(`{"type":"image_generation.partial_image","b64_json":"` + img1 + `","partial_image_index":0,"output_format":"png","size":"1024x1024","quality":"high"}`)},
		{Event: "image_generation.completed", Data: []byte(`{"type":"image_generation.completed","b64_json":"` + img1 + `","created_at":1760000001,"size":"1024x1024","quality":"high","background":"opaque","output_format":"png","usage":{"input_tokens":0,"output_tokens":0,"total_tokens":0}}`)},
		{Event: "image_generation.partial_image", Data: []byte(`{"type":"image_generation.partial_image","b64_json":"` + img2 + `","partial_image_index":0,"output_format":"png","size":"1024x1024","quality":"high"}`)},
		{Event: "image_generation.completed", Data: []byte(`{"type":"image_generation.completed","b64_json":"` + img2 + `","created_at":1760000002,"size":"1024x1024","quality":"high","background":"opaque","output_format":"png","usage":{"input_tokens":20,"input_tokens_details":{"image_tokens":0,"text_tokens":20},"output_tokens":8320,"total_tokens":8340}}`)},
	}

	var events []*composite.StreamEvent
	for _, f := range frames {
		evs, err := dec.Decode(f)
		require.NoError(t, err)
		for _, ev := range evs {
			require.NotEqual(t, v4.LanguageModelStreamPartTypeFinish, ev.Type, "must not terminate on first completed frame")
		}
		events = append(events, evs...)
	}
	tail, err := dec.Close()
	require.NoError(t, err)
	events = append(events, tail...)

	var files []*composite.StreamEvent
	var finishes []*composite.StreamEvent
	for _, ev := range events {
		switch ev.Type {
		case v4.LanguageModelStreamPartTypeFile:
			files = append(files, ev)
		case v4.LanguageModelStreamPartTypeFinish:
			finishes = append(finishes, ev)
		}
	}
	require.Len(t, files, 2)
	require.Equal(t, img1, files[0].Data.Data)
	require.Equal(t, img2, files[1].Data.Data)
	require.Len(t, finishes, 1)
	u, _ := finishes[0].Usage()
	require.Equal(t, int64(20), structure.Deref(u.Tokens.InputTokens.Total))
	require.Equal(t, int64(8320), structure.Deref(u.Tokens.OutputTokens.Total))

	// Round-trip through OpenAI image stream encoder emits both completed frames.
	enc, err := codec.NewStreamEncoder(structure.Call{Streaming: true, Endpoint: "openai.image.generate"})
	require.NoError(t, err)
	var outFrames []structure.Frame
	for _, ev := range events {
		fs, err := enc.Encode(ev)
		require.NoError(t, err)
		outFrames = append(outFrames, fs...)
	}
	closeFrames, err := enc.Close()
	require.NoError(t, err)
	outFrames = append(outFrames, closeFrames...)
	require.Len(t, outFrames, 2)
	require.Equal(t, img1, gjson.GetBytes(outFrames[0].Data, "b64_json").String())
	require.Equal(t, int64(0), gjson.GetBytes(outFrames[0].Data, "usage.output_tokens").Int())
	require.Equal(t, img2, gjson.GetBytes(outFrames[1].Data, "b64_json").String())
	require.Equal(t, int64(8320), gjson.GetBytes(outFrames[1].Data, "usage.output_tokens").Int())
}

// BE-027(2): OpenAI image edit streams (image_edit.completed without [DONE]) and Ark clean-EOF
// streams emit Finish on Close(), while error streams suppress Finish on Close().
func TestImageStreamDecodersEmitFinishOnCleanEOFAndSuppressAfterError(t *testing.T) {
	eng := convert.NewDefault()
	img := samplePNGBase64(8, 8, color.RGBA{R: 50, G: 180, B: 90, A: 255})

	t.Run("openai_image_edit_clean_eof_roundtrip", func(t *testing.T) {
		oai, err := eng.Codec("openai_image")
		require.NoError(t, err)
		dec, err := oai.NewStreamDecoder(structure.Call{Streaming: true, Endpoint: "openai.image.edit"})
		require.NoError(t, err)
		evs, err := dec.Decode(structure.Frame{
			Event: "image_edit.completed",
			Data:  []byte(`{"type":"image_edit.completed","b64_json":"` + img + `","created_at":1760000010,"size":"1024x1024","quality":"medium","background":"auto","output_format":"png","usage":{"input_tokens":100,"output_tokens":1056,"total_tokens":1156}}`),
		})
		require.NoError(t, err)
		tail, err := dec.Close()
		require.NoError(t, err)
		all := append(evs, tail...)

		enc, err := oai.NewStreamEncoder(structure.Call{Streaming: true, Endpoint: "openai.image.edit"})
		require.NoError(t, err)
		var out []structure.Frame
		for _, ev := range all {
			fs, err := enc.Encode(ev)
			require.NoError(t, err)
			out = append(out, fs...)
		}
		require.Len(t, out, 1)
		require.Equal(t, "image_edit.completed", out[0].Event)
		require.Equal(t, img, gjson.GetBytes(out[0].Data, "b64_json").String())
	})

	t.Run("ark_clean_eof_without_completed_emits_finish", func(t *testing.T) {
		ark, err := eng.Codec("ark_image")
		require.NoError(t, err)
		dec, err := ark.NewStreamDecoder(structure.Call{Streaming: true, Endpoint: "ark.image.generate"})
		require.NoError(t, err)
		evs, err := dec.Decode(structure.Frame{
			Event: "image_generation.partial_succeeded",
			Data:  []byte(`{"type":"image_generation.partial_succeeded","model":"doubao-seedream","created":1760000000,"image_index":0,"b64_json":"` + img + `","size":"1024x1024"}`),
		})
		require.NoError(t, err)
		require.Len(t, evs, 2) // metadata + file
		tail, err := dec.Close()
		require.NoError(t, err)
		require.Len(t, tail, 1)
		require.Equal(t, v4.LanguageModelStreamPartTypeFinish, tail[0].Type)
	})

	t.Run("error_frame_suppresses_finish_on_close", func(t *testing.T) {
		for _, tc := range []struct {
			codecID  string
			endpoint string
			errFrame structure.Frame
		}{
			{
				codecID:  "openai_image",
				endpoint: "openai.image.generate",
				errFrame: structure.Frame{Event: "error", Data: []byte(`{"error":{"message":"blocked","type":"image_generation_user_error"}}`)},
			},
			{
				codecID:  "ark_image",
				endpoint: "ark.image.generate",
				errFrame: structure.Frame{Event: "image_generation.completed", Data: []byte(`{"type":"image_generation.completed","error":{"code":"InternalServiceError","message":"boom"}}`)},
			},
		} {
			c, err := eng.Codec(tc.codecID)
			require.NoError(t, err)
			dec, err := c.NewStreamDecoder(structure.Call{Streaming: true, Endpoint: tc.endpoint})
			require.NoError(t, err)
			evs, err := dec.Decode(tc.errFrame)
			require.NoError(t, err)
			require.Len(t, evs, 1)
			require.Equal(t, v4.LanguageModelStreamPartTypeError, evs[0].Type)
			tail, err := dec.Close()
			require.NoError(t, err)
			require.Empty(t, tail, "%s must not emit Finish after upstream error", tc.codecID)
		}
	})
}

// BE-027(3): OpenAI image stream encoder rejects URL-only stream images instead of emitting empty b64_json.
func TestOpenAIImageStreamEncoderRejectsURLOnlyImages(t *testing.T) {
	eng := convert.NewDefault()
	oai, err := eng.Codec("openai_image")
	require.NoError(t, err)
	enc, err := oai.NewStreamEncoder(structure.Call{Streaming: true, Endpoint: "openai.image.generate"})
	require.NoError(t, err)

	urlPart := &composite.StreamEvent{
		LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:      v4.LanguageModelStreamPartTypeFile,
			MediaType: structure.Ptr("image/png"),
			Data: &v4.LanguageModelStreamPartData{
				Type: v4.LanguageModelStreamPartDataTypeURL,
				URL:  structure.Ptr("https://ark.example.com/generated.png"),
			},
		},
	}
	_, err = enc.Encode(urlPart)
	require.ErrorContains(t, err, "base64 image data")
}
