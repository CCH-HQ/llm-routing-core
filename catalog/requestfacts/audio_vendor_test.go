// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package requestfacts

import (
	"context"
	"encoding/base64"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestSpeechCharFactsPerVendor(t *testing.T) {
	text := "你好,world。東京へ한국어"
	runes := int64(len([]rune(text)))
	han := catalog.HanChars(text)
	require.Equal(t, int64(4), han)

	ds := catalog.MustEndpoint("dashscope.audio.speech")
	header := http.Header{"X-Dashscope-Sse": {"enable"}}
	res, err := Extract(context.Background(), Request{Endpoint: ds, ContentType: "application/json", Header: header,
		Body: []byte(`{"model":"qwen3-tts-flash","input":{"text":"` + text + `","voice":"Cherry"}}`)}, Options{})
	require.NoError(t, err)
	chars, ok := res.Facts.Int(catgen.RequestFeatureFeatureTtsInputChars)
	require.True(t, ok)
	require.Equal(t, runes+han, chars)
	require.True(t, res.Facts.Bool(catgen.RequestFeatureFeatureStream))
	require.True(t, res.Stream, "X-DashScope-SSE: enable selects the SSE answer")

	res, err = Extract(context.Background(), Request{Endpoint: ds, ContentType: "application/json", Header: http.Header{},
		Body: []byte(`{"model":"qwen3-tts-flash","input":{"text":"hi","voice":"Cherry"}}`)}, Options{})
	require.NoError(t, err)
	require.False(t, res.Facts.Bool(catgen.RequestFeatureFeatureStream))
	require.False(t, res.Stream)

	volc := catalog.MustEndpoint("volcspeech.audio.speech")
	res, err = Extract(context.Background(), Request{Endpoint: volc, ContentType: "application/json", Header: http.Header{"X-Api-Resource-Id": {"seed-tts-2.0"}},
		Body: []byte(`{"user":{"uid":"u"},"req_params":{"text":"` + text + `","speaker":"zh_female_shuangkuaisisi_moon_bigtts"}}`)}, Options{})
	require.NoError(t, err)
	chars, ok = res.Facts.Int(catgen.RequestFeatureFeatureTtsInputChars)
	require.True(t, ok)
	require.Equal(t, runes, chars)
	model, _ := res.Facts.String(catgen.RequestFeatureFeatureModel)
	require.Equal(t, "seed-tts-2.0", model)
}

func TestBase64AudioFieldFacts(t *testing.T) {
	ep := catalog.MustEndpoint("volcspeech.audio.transcribe~flash")
	audio := wav(1500)
	body := []byte(`{"user":{"uid":"u"},"audio":{"data":"` + base64.StdEncoding.EncodeToString(audio) + `","format":"wav"},"request":{"model_name":"bigmodel"}}`)
	res, err := Extract(context.Background(), Request{Endpoint: ep, ContentType: "application/json", Body: body, Header: http.Header{"X-Api-Resource-Id": {"volc.bigasr.auc_turbo"}}},
		Options{MeasureMedia: true, Prober: ffprobeMillis(t)})
	require.NoError(t, err)
	size, ok := res.Facts.Int(catgen.RequestFeatureFeatureAudioFileBytes)
	require.True(t, ok)
	require.Equal(t, int64(len(audio)), size)
	millis, ok := res.Facts.Int(catgen.RequestFeatureFeatureAudioInputMillis)
	require.True(t, ok)
	require.Equal(t, int64(1500), millis)

	res, err = Extract(context.Background(), Request{Endpoint: ep, ContentType: "application/json", Header: http.Header{},
		Body: []byte(`{"audio":{"url":"https://example.com/a.wav"},"request":{"model_name":"bigmodel"}}`)}, Options{MeasureMedia: true, Prober: ffprobeMillis(t)})
	require.NoError(t, err)
	_, ok = res.Facts.Int(catgen.RequestFeatureFeatureAudioFileBytes)
	require.False(t, ok)
	_, ok = res.Facts.Int(catgen.RequestFeatureFeatureAudioInputMillis)
	require.False(t, ok)
	address, _ := res.Facts.String(catgen.RequestFeatureFeatureAudioInputURL)
	require.Equal(t, "https://example.com/a.wav", address)

	_, err = Extract(context.Background(), Request{Endpoint: ep, ContentType: "application/json", Header: http.Header{},
		Body: []byte(`{"audio":{"data":"not base64!"}}`)}, Options{})
	require.ErrorIs(t, err, ErrMalformedRequest)
}

func TestAsyncRecognitionSubmitFacts(t *testing.T) {
	res, err := Extract(context.Background(), Request{Endpoint: catalog.MustEndpoint("dashscope.audio.transcribe"), ContentType: "application/json",
		Body: []byte(`{"model":"paraformer-v2","input":{"file_urls":["https://a/1.wav","https://a/2.wav"]}}`)}, Options{})
	require.NoError(t, err)
	address, _ := res.Facts.String(catgen.RequestFeatureFeatureAudioInputURL)
	require.Equal(t, "https://a/1.wav", address)

	res, err = Extract(context.Background(), Request{Endpoint: catalog.MustEndpoint("assemblyai.audio.transcribe"), ContentType: "application/json",
		Body: []byte(`{"audio_url":"https://a/b.mp3","speech_models":["universal-3-pro","universal-2"]}`)}, Options{})
	require.NoError(t, err)
	model, _ := res.Facts.String(catgen.RequestFeatureFeatureModel)
	require.Equal(t, "universal-3-pro", model)
	address, _ = res.Facts.String(catgen.RequestFeatureFeatureAudioInputURL)
	require.Equal(t, "https://a/b.mp3", address)
}
