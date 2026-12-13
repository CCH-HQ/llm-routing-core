// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"net/http"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/catalog"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/audiovendor"
)

func TestAudioConversionsPairEverySpeechAndTranscriptionEndpoint(t *testing.T) {
	speech := []string{"openai.audio.speech", "azure.audio.speech", "azure.audio.speech~dated", "xai.audio.speech", "elevenlabs.audio.speech", "deepgram.audio.speech", "minimax.audio.speech", "minimax.audio.speech~async", "mistral.audio.speech", "dashscope.audio.speech", "volcspeech.audio.speech", "volcspeech.audio.speech~chunked", "google.audio.speech~cloud_tts", "amazon_polly.audio.speech", "siliconflow.audio.speech", "deepinfra.audio.speech", "groq.audio.speech", "ollama.audio.speech", "together.audio.speech", "vllm.audio.speech"}
	transcribe := []string{"openai.audio.transcribe", "azure.audio.transcribe", "azure.audio.transcribe~dated", "xai.audio.transcribe", "elevenlabs.audio.transcribe", "deepgram.audio.transcribe", "mistral.audio.transcribe", "volcspeech.audio.transcribe~flash", "google.audio.transcribe~cloud_stt", "dashscope.audio.transcribe", "volcspeech.audio.transcribe", "assemblyai.audio.transcribe", "siliconflow.audio.transcribe", "deepinfra.audio.transcribe", "groq.audio.transcribe", "ollama.audio.transcribe", "together.audio.transcribe", "vllm.audio.transcribe"}
	got := map[CrossFormatConversion]bool{}
	for _, c := range AudioConversions() {
		got[c] = true
	}
	want := 0
	for _, endpoints := range [][]string{speech, transcribe} {
		for _, in := range endpoints {
			for _, out := range endpoints {
				inEp, outEp := catalog.MustEndpoint(in), catalog.MustEndpoint(out)
				if in == out || !inEp.Eligibility.ClientInbound || inEp.Format == outEp.Format && catalog.RequestShapeCompatible(inEp, outEp) {
					continue
				}
				want++
				require.True(t, got[CrossFormatConversion{InboundCatalogEndpointID: in, OutboundCatalogEndpointID: out}], "%s → %s", in, out)
			}
		}
	}
	require.Len(t, got, want)
	engine := convert.Default()
	for c := range got {
		for _, key := range []string{c.InboundCatalogEndpointID, c.OutboundCatalogEndpointID} {
			codec, err := engine.RequestCodec(key)
			require.NoError(t, err, key)
			require.NotEmpty(t, codec.Info().Endpoints, key)
		}
	}
}

func TestVendorAudioAdapters(t *testing.T) {
	registry := NewRegistry()
	for _, tc := range []struct {
		format, endpoint, errorPath string
	}{
		{audiovendor.FormatElevenLabs, "elevenlabs.audio.speech", "detail.message"},
		{audiovendor.FormatDeepgram, "deepgram.audio.transcribe", "err_msg"},
		{audiovendor.FormatMiniMax, "minimax.audio.speech", "base_resp.status_msg"},
		{audiovendor.FormatMistral, "mistral.audio.transcribe", "message"},
		{audiovendor.FormatVolcSpeech, "volcspeech.audio.transcribe~flash", "message"},
		{audiovendor.FormatAssemblyAI, "assemblyai.audio.transcribe", "error"},
	} {
		t.Run(tc.format, func(t *testing.T) {
			adapter, ok := registry.Get(tc.format)
			require.True(t, ok)
			bound, err := protocol.BindEndpoint(adapter, tc.endpoint)
			require.NoError(t, err)
			require.True(t, bound.Capabilities().Streaming)
			resp, handled, err := protocol.ReadResponseFactsFor(bound, "audio.speech", []byte("audio"), http.Header{})
			require.NoError(t, err)
			require.True(t, handled)
			require.True(t, resp.Shallow)
			body, err := bound.EncodeError(http.StatusUnauthorized, protocol.ClientError{Message: "bad key"})
			require.NoError(t, err)
			require.Equal(t, "bad key", gjson.GetBytes(body, tc.errorPath).String(), "body=%s", body)
		})
	}
	minimax, _ := registry.Get(audiovendor.FormatMiniMax)
	image, err := protocol.BindEndpoint(minimax, "minimax.image.generate")
	require.NoError(t, err)
	require.NotEqual(t, audiovendor.FormatMiniMax+"-audio", image.Name())
	_, isAudio := image.(*audiovendor.Adapter)
	require.False(t, isAudio, "MiniMax image endpoints keep the image adapter")
}
