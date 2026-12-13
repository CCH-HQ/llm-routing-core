// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package aliyunyikevideo_test

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func strPtr(s string) *string      { return &s }
func boolPtr(b bool) *bool         { return &b }
func numPtr(s string) *json.Number { n := json.Number(s); return &n }

func TestAliyunYikeVideoEncodeAndDecode(t *testing.T) {
	codec, err := convert.Default().Codec("aliyun_yike_video")
	require.NoError(t, err)

	call := structure.Call{
		Model:       "happyhorse-1.1",
		Endpoint:    "aliyun_yike.video.generate",
		ClientCodec: "aliyun_yike_video",
	}

	t.Run("text_to_video full round-trip", func(t *testing.T) {
		req := &composite.Request{
			Kind:  composite.KindVideo,
			Model: "happyhorse-1.1",
			Video: &composite.VideoRequest{
				Prompt:        strPtr("A golden retriever running on a sunny beach"),
				AspectRatio:   strPtr("16:9"),
				Resolution:    strPtr("1280x720"),
				Duration:      numPtr("5"),
				N:             2,
				GenerateAudio: boolPtr(true),
				Ext: &composite.RequestExt{
					VideoGenerationOptions: &ext.VideoGenerationOptions{
						Watermark:     boolPtr(false),
						EnhancePrompt: boolPtr(true),
					},
				},
				ProviderOptions: map[string]json.RawMessage{
					"aliyunYike": json.RawMessage(`{"scene":"general","clientToken":"tok-0123456789abcdef"}`),
				},
			},
		}

		wire, warnings, err := codec.EncodeRequest(call, req)
		require.NoError(t, err)
		require.Empty(t, warnings)
		require.Empty(t, wire.Body)

		require.Equal(t, "happyhorse-1.1", wire.Query.Get("Model"))
		require.Equal(t, "text_to_video", wire.Query.Get("JobType"))
		require.Equal(t, "720P", wire.Query.Get("Resolution"))
		require.Equal(t, "16:9", wire.Query.Get("AspectRatio"))
		require.Equal(t, "5", wire.Query.Get("Duration"))
		require.Equal(t, "2", wire.Query.Get("N"))
		require.Equal(t, "general", wire.Query.Get("Scene"))
		require.Equal(t, "tok-0123456789abcdef", wire.Query.Get("ClientToken"))

		input := gjson.Parse(wire.Query.Get("Input"))
		require.Equal(t, "A golden retriever running on a sunny beach", input.Get("Prompt").String())
		require.Empty(t, input.Get("Medias").Array())

		jp := gjson.Parse(wire.Query.Get("JobParameters"))
		require.True(t, jp.Get("EnableAudio").Bool())
		require.False(t, jp.Get("Watermark").Bool())
		require.True(t, jp.Get("PromptExtend").Bool())

		decoded, _, err := codec.DecodeRequest(call, wire)
		require.NoError(t, err)
		require.Equal(t, "A golden retriever running on a sunny beach", *decoded.Video.Prompt)
		require.Equal(t, "16:9", *decoded.Video.AspectRatio)
		require.Equal(t, json.Number("5"), *decoded.Video.Duration)
		require.Equal(t, int64(2), decoded.Video.N)
		require.NotNil(t, decoded.Video.GenerateAudio)
		require.True(t, *decoded.Video.GenerateAudio)
		require.NotNil(t, decoded.Video.Ext.VideoGenerationOptions)
		require.False(t, *decoded.Video.Ext.VideoGenerationOptions.Watermark)
		require.True(t, *decoded.Video.Ext.VideoGenerationOptions.EnhancePrompt)
	})

	t.Run("image_to_video and first_last_frame", func(t *testing.T) {
		i2v := &composite.Request{
			Kind:  composite.KindVideo,
			Model: "wan3.0-video",
			Video: &composite.VideoRequest{
				Prompt: strPtr("Zoom in gently"),
				Image:  &v4.VideoModelFile{Type: v4.VideoModelFileTypeURL, URL: strPtr("https://example.com/start.png")},
			},
		}
		wire, _, err := codec.EncodeRequest(call, i2v)
		require.NoError(t, err)
		require.Equal(t, "image_to_video", wire.Query.Get("JobType"))
		in := gjson.Parse(wire.Query.Get("Input"))
		require.Len(t, in.Get("Medias").Array(), 1)
		require.Equal(t, "image", in.Get("Medias.0.Type").String())
		require.Equal(t, "https://example.com/start.png", in.Get("Medias.0.Url").String())

		flf := &composite.Request{
			Kind:  composite.KindVideo,
			Model: "happyhorse-1.1",
			Video: &composite.VideoRequest{
				Prompt: strPtr("Morph smoothly between frames"),
				FrameImages: []v4.VideoModelFrameImage{
					{FrameType: v4.VideoModelFrameTypeFirstFrame, Image: v4.VideoModelFile{Type: v4.VideoModelFileTypeURL, URL: strPtr("https://example.com/first.png")}},
					{FrameType: v4.VideoModelFrameTypeLastFrame, Image: v4.VideoModelFile{Type: v4.VideoModelFileTypeURL, URL: strPtr("https://example.com/last.png")}},
				},
			},
		}
		wire, _, err = codec.EncodeRequest(call, flf)
		require.NoError(t, err)
		require.Equal(t, "first_last_frame", wire.Query.Get("JobType"))
		in = gjson.Parse(wire.Query.Get("Input"))
		require.Len(t, in.Get("Medias").Array(), 2)
		require.Equal(t, "https://example.com/first.png", in.Get("Medias.0.Url").String())
		require.Equal(t, "https://example.com/last.png", in.Get("Medias.1.Url").String())
	})

	t.Run("reference_to_video", func(t *testing.T) {
		r2v := &composite.Request{
			Kind:  composite.KindVideo,
			Model: "wan3.0-video",
			Video: &composite.VideoRequest{
				Prompt: strPtr("Character walks in forest"),
				InputReferences: []v4.VideoModelFile{
					{Type: v4.VideoModelFileTypeURL, URL: strPtr("https://example.com/ref1.jpg")},
					{Type: v4.VideoModelFileTypeURL, URL: strPtr("https://example.com/ref2.mp4")},
				},
			},
		}
		wire, _, err := codec.EncodeRequest(call, r2v)
		require.NoError(t, err)
		require.Equal(t, "reference_to_video", wire.Query.Get("JobType"))
		in := gjson.Parse(wire.Query.Get("Input"))
		require.Equal(t, "image", in.Get("Medias.0.Type").String())
		require.Equal(t, "video", in.Get("Medias.1.Type").String())
	})

	t.Run("inline base64 image returns InlineMediaError", func(t *testing.T) {
		req := &composite.Request{
			Kind:  composite.KindVideo,
			Model: "happyhorse-1.1",
			Video: &composite.VideoRequest{
				Prompt: strPtr("Animate this"),
				Image:  &v4.VideoModelFile{Type: v4.VideoModelFileTypeFile, Data: "iVBORw0KGgo=", MediaType: strPtr("image/png")},
			},
		}
		_, _, err := codec.EncodeRequest(call, req)
		var inlineErr *mediaformat.InlineMediaError
		require.ErrorAs(t, err, &inlineErr)
	})

	t.Run("URL field with data URI returns InlineMediaError and non-http/oss scheme rejected", func(t *testing.T) {
		dataURLReq := &composite.Request{
			Kind:  composite.KindVideo,
			Model: "happyhorse-1.1",
			Video: &composite.VideoRequest{
				Prompt: strPtr("Animate data URI"),
				Image:  &v4.VideoModelFile{Type: v4.VideoModelFileTypeURL, URL: strPtr("data:image/png;base64,iVBORw0KGgo=")},
			},
		}
		_, _, err := codec.EncodeRequest(call, dataURLReq)
		var inlineErr *mediaformat.InlineMediaError
		require.ErrorAs(t, err, &inlineErr)

		ftpReq := &composite.Request{
			Kind:  composite.KindVideo,
			Model: "happyhorse-1.1",
			Video: &composite.VideoRequest{
				Prompt: strPtr("Animate ftp"),
				Image:  &v4.VideoModelFile{Type: v4.VideoModelFileTypeURL, URL: strPtr("ftp://example.com/frame.png")},
			},
		}
		_, _, err = codec.EncodeRequest(call, ftpReq)
		var unsupErr *structure.UnsupportedError
		require.ErrorAs(t, err, &unsupErr)

		ossReq := &composite.Request{
			Kind:  composite.KindVideo,
			Model: "happyhorse-1.1",
			Video: &composite.VideoRequest{
				Prompt: strPtr("Animate oss"),
				Image:  &v4.VideoModelFile{Type: v4.VideoModelFileTypeURL, URL: strPtr("oss://my-bucket/input/frame.png")},
			},
		}
		wire, _, err := codec.EncodeRequest(call, ossReq)
		require.NoError(t, err)
		require.Equal(t, "image_to_video", wire.Query.Get("JobType"))
		require.Equal(t, "oss://my-bucket/input/frame.png", gjson.Parse(wire.Query.Get("Input")).Get("Medias.0.Url").String())
	})

	t.Run("decode raw RPC query", func(t *testing.T) {
		wire := &structure.Wire{
			Query: url.Values{
				"Model":       {"happyhorse-1.1"},
				"JobType":     {"first_last_frame"},
				"Input":       {`{"Prompt":"Sunset","Medias":[{"Type":"image","Url":"https://cdn.example/a.png"},{"Type":"image","Url":"https://cdn.example/b.png"}]}`},
				"Resolution":  {"1080P"},
				"AspectRatio": {"9:16"},
				"Duration":    {"8"},
			},
		}
		decoded, _, err := codec.DecodeRequest(call, wire)
		require.NoError(t, err)
		require.Equal(t, "Sunset", *decoded.Video.Prompt)
		require.Len(t, decoded.Video.FrameImages, 2)
		require.Equal(t, "9:16", *decoded.Video.AspectRatio)
	})
}
