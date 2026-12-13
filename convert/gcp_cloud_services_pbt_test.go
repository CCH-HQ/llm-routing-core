// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/docrules"
	"github.com/CCH-HQ/llm-routing-core/convert/moderation"
	"github.com/CCH-HQ/llm-routing-core/convert/retrieval"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	epCloudTTS      = "google.audio.speech~cloud_tts"
	epCloudSTT      = "google.audio.transcribe~cloud_stt"
	epDiscoveryRank = "google.rerank.create~discovery_engine"
	epModelArmor    = "google.moderation.create~model_armor"
	epVertexImagen  = "google.image.generate~vertex"
	epVertexVeo     = "google.video.generate~vertex"
)

func TestGCPCloudTTSPropertyAndOfficialResponse(t *testing.T) {
	t.Parallel()
	codec, err := convert.Default().Codec("google_cloud_tts")
	require.NoError(t, err)

	rapid.Check(t, func(rt *rapid.T) {
		text := rapid.StringMatching(`[A-Za-z0-9 ,.?!]{1,200}`).Draw(rt, "text")
		voice := rapid.SampledFrom([]string{"", "Kore", "Puck", "en-GB-Chirp3-HD-Aoede"}).Draw(rt, "voice")
		lang := rapid.SampledFrom([]string{"", "en-US", "zh-Hans-CN", "sr-Latn-RS", "ja-JP"}).Draw(rt, "lang")
		format := rapid.SampledFrom([]string{"", "wav", "mp3", "opus", "pcm", "aac", "mulaw", "alaw"}).Draw(rt, "format")
		model := rapid.SampledFrom([]string{"", "chirp-3-hd", "gemini-2.5-flash-tts"}).Draw(rt, "model")
		hasSpeed := rapid.Bool().Draw(rt, "hasSpeed")
		var speed *float64
		if hasSpeed {
			sp := rapid.Float64Range(0.05, 4.0).Draw(rt, "speed")
			speed = &sp
		}

		req := speechCanonical{voice: voice, language: lang, outputFormat: format, speed: speed}.request(text)
		wire, _, err := codec.EncodeRequest(structure.Call{Model: model, Endpoint: epCloudTTS, ClientCodec: "openai_speech"}, req)
		require.NoError(rt, err)
		require.Empty(rt, docrules.CheckBody(epCloudTTS, "", nil, wire.Body))

		if speed != nil && (*speed < 0.25 || *speed > 2.0) {
			rate := gjson.GetBytes(wire.Body, "audioConfig.speakingRate").Float()
			require.GreaterOrEqual(rt, rate, 0.25)
			require.LessOrEqual(rt, rate, 2.0)
		}
		if strings.HasPrefix(model, "gemini-") {
			require.Equal(rt, model, gjson.GetBytes(wire.Body, "voice.modelName").String())
		}
	})

	overlong := strings.Repeat("é", 2501) // 5002 UTF-8 bytes
	_, _, err = codec.EncodeRequest(structure.Call{Endpoint: epCloudTTS, ClientCodec: "openai_speech"}, speechCanonical{voice: "Kore"}.request(overlong))
	var unsup *structure.UnsupportedError
	require.ErrorAs(t, err, &unsup)
	require.Equal(t, "text", unsup.Field)

	pcmBytes := []byte("RIFF\x24\x00\x00\x00WAVEfmt ")
	reqWire := &structure.Wire{Body: []byte(`{"audioConfig":{"audioEncoding":"MP3"}}`)}
	respBody, _ := json.Marshal(map[string]string{"audioContent": base64.StdEncoding.EncodeToString(pcmBytes)})
	outResp, _, err := codec.DecodeResponse(structure.Call{Endpoint: epCloudTTS, Request: reqWire}, &structure.Wire{Body: respBody})
	require.NoError(t, err)
	gotAudio, err := base64.StdEncoding.DecodeString(outResp.Speech.Audio)
	require.NoError(t, err)
	require.True(t, bytes.Equal(pcmBytes, gotAudio))
	require.Equal(t, "audio/mpeg", outResp.Speech.Response.Headers["content-type"])
}

func TestGCPCloudSTTPropertyAndOfficialResponse(t *testing.T) {
	t.Parallel()
	codec, err := convert.Default().Codec("google_cloud_stt")
	require.NoError(t, err)

	rapid.Check(t, func(rt *rapid.T) {
		useGCS := rapid.Bool().Draw(rt, "useGCS")
		lang := rapid.SampledFrom([]string{"", "en-US", "cmn-Hans-CN"}).Draw(rt, "lang")
		diarize := rapid.Bool().Draw(rt, "diarize")

		tr := &composite.TranscriptionRequest{
			TranscriptionModelCallOptions: v4.TranscriptionModelCallOptions{
				MediaType: "audio/wav",
			},
			Ext: &composite.RequestExt{TranscriptionOptions: &ext.TranscriptionOptions{}},
		}
		if useGCS {
			u := "gs://my-audio-bucket/clip-" + rapid.StringMatching(`[a-z0-9]{4}`).Draw(rt, "obj") + ".flac"
			tr.Ext.TranscriptionOptions.AudioURL = &u
		} else {
			raw := []byte(rapid.StringMatching(`[A-Za-z0-9]{8,64}`).Draw(rt, "bytes"))
			tr.Audio = base64.StdEncoding.EncodeToString(raw)
		}
		if lang != "" {
			tr.Ext.TranscriptionOptions.Language = &lang
		}
		if diarize {
			tr.Ext.TranscriptionOptions.Diarize = &diarize
		}
		req := &composite.Request{Kind: composite.KindTranscription, Transcription: tr}
		wire, _, err := codec.EncodeRequest(structure.Call{Model: "chirp_2", Endpoint: epCloudSTT, ClientCodec: "openai_transcription"}, req)
		require.NoError(rt, err)
		require.Empty(rt, docrules.CheckBody(epCloudSTT, "", nil, wire.Body))
	})

	httpsURL := "https://example.com/sample.wav"
	_, _, err = codec.EncodeRequest(structure.Call{Model: "chirp_2", Endpoint: epCloudSTT}, &composite.Request{
		Kind: composite.KindTranscription,
		Transcription: &composite.TranscriptionRequest{
			TranscriptionModelCallOptions: v4.TranscriptionModelCallOptions{MediaType: "audio/wav"},
			Ext:                           &composite.RequestExt{TranscriptionOptions: &ext.TranscriptionOptions{AudioURL: &httpsURL}},
		},
	})
	var unsup *structure.UnsupportedError
	require.ErrorAs(t, err, &unsup)
	require.Equal(t, "audio", unsup.Field)

	officialResp := `{
		"results": [
			{
				"alternatives": [{
					"transcript": "hello world",
					"confidence": 0.97,
					"words": [
						{"word": "hello", "startOffset": "0.100s", "endOffset": "0.500s", "speakerLabel": "1"},
						{"word": "world", "startOffset": "0.550s", "endOffset": "1.100s", "speakerLabel": "1"}
					]
				}],
				"languageCode": "en-us",
				"resultEndOffset": "1.200s"
			}
		],
		"metadata": {"totalBilledDuration": "2.000s"}
	}`
	parsed, _, err := codec.DecodeResponse(structure.Call{Endpoint: epCloudSTT}, &structure.Wire{Body: []byte(officialResp)})
	require.NoError(t, err)
	require.Equal(t, "hello world", parsed.Transcription.Text)
	require.NotNil(t, parsed.Transcription.DurationInSeconds)
	require.InDelta(t, 2.0, *parsed.Transcription.DurationInSeconds, 1e-6)
	require.Len(t, parsed.Transcription.Segments, 2)
	require.InDelta(t, 0.1, parsed.Transcription.Segments[0].StartSecond, 1e-6)
	require.InDelta(t, 0.5, parsed.Transcription.Segments[0].EndSecond, 1e-6)
}

func TestGCPDiscoveryEngineRankPropertyAndOfficialResponse(t *testing.T) {
	t.Parallel()
	ep, err := retrieval.ForEndpoint(epDiscoveryRank)
	require.NoError(t, err)

	rapid.Check(t, func(rt *rapid.T) {
		query := rapid.StringMatching(`[a-zA-Z0-9 ]{1,40}`).Draw(rt, "query")
		nDocs := rapid.IntRange(1, 8).Draw(rt, "nDocs")
		var docs []retrieval.RerankItem
		for range nDocs {
			txt := rapid.SampledFrom([]string{"", "alpha doc", "beta system", "gamma"}).Draw(rt, "doc")
			docs = append(docs, retrieval.TextRerankItem(txt))
		}
		returnDocs := rapid.Bool().Draw(rt, "returnDocs")
		hasTopN := rapid.Bool().Draw(rt, "hasTopN")
		var topN *int
		if hasTopN {
			k := rapid.IntRange(1, nDocs).Draw(rt, "topN")
			topN = &k
		}
		rr := &retrieval.RerankRequest{
			Model:           "semantic-ranker-default@latest",
			Query:           retrieval.TextRerankItem(query),
			Documents:       docs,
			TopN:            topN,
			ReturnDocuments: returnDocs,
		}
		var audit retrieval.AuditRecorder
		body, err := ep.EncodeRerank(rr, &audit)
		require.NoError(rt, err)
		require.Empty(rt, docrules.CheckBody(epDiscoveryRank, "", nil, body))
	})

	overDocs := make([]retrieval.RerankItem, 1001)
	for i := range overDocs {
		overDocs[i] = retrieval.TextRerankItem("doc")
	}
	var audit retrieval.AuditRecorder
	_, err = ep.EncodeRerank(&retrieval.RerankRequest{Query: retrieval.TextRerankItem("q"), Documents: overDocs}, &audit)
	require.Error(t, err)

	officialRankResp := `{
		"records": [
			{"id": "2", "score": 0.96, "title": "Go Spec", "content": "Go is statically typed"},
			{"id": "0", "score": 0.41, "content": "Python tutorial"}
		]
	}`
	resp, err := ep.DecodeResponse([]byte(officialRankResp))
	require.NoError(t, err)
	require.Len(t, resp.Rerank.Results, 2)
	require.Equal(t, 2, resp.Rerank.Results[0].Index)
	require.InDelta(t, 0.96, resp.Rerank.Results[0].Score, 1e-6)
	require.Equal(t, 0, resp.Rerank.Results[1].Index)
}

func TestGCPModelArmorPropertyAndOfficialResponse(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(rt *rapid.T) {
		prompt := rapid.StringMatching(`[A-Za-z0-9 ,.?!]{1,120}`).Draw(rt, "prompt")
		body, err := moderation.EncodeRequest(moderation.FormatModelArmor, "default-template", &moderation.Request{
			Inputs: []string{prompt},
			Single: true,
		})
		require.NoError(rt, err)
		require.Empty(rt, docrules.CheckBody(epModelArmor, "", nil, body))
	})

	_, err := moderation.EncodeRequest(moderation.FormatModelArmor, "default-template", &moderation.Request{
		Inputs: []string{"first", "second"},
	})
	var unsup *structure.UnsupportedError
	require.ErrorAs(t, err, &unsup)
	require.Equal(t, "input", unsup.Field)

	_, err = moderation.EncodeRequest(moderation.FormatModelArmor, "default-template", &moderation.Request{
		Inputs:      []string{"caption"},
		ImageInputs: 1,
	})
	require.ErrorAs(t, err, &unsup)
	require.Equal(t, "input[].image_url", unsup.Field)

	officialArmorResp := `{
		"sanitizationResult": {
			"filterMatchState": "MATCH_FOUND",
			"invocationResult": "SUCCESS",
			"filterResults": {
				"rai": {
					"raiFilterResult": {
						"executionState": "EXECUTION_SUCCESS",
						"matchState": "MATCH_FOUND",
						"raiFilterTypeResults": {
							"hate_speech": {"matchState": "MATCH_FOUND", "confidenceLevel": "HIGH"},
							"harassment": {"matchState": "NO_MATCH_FOUND"}
						}
					}
				},
				"pi_and_jailbreak": {
					"piAndJailbreakFilterResult": {
						"executionState": "EXECUTION_SUCCESS",
						"matchState": "MATCH_FOUND",
						"confidenceLevel": "MEDIUM_AND_ABOVE"
					}
				}
			}
		}
	}`
	decoded, err := moderation.DecodeResponse([]byte(officialArmorResp))
	require.NoError(t, err)
	require.Len(t, decoded.Results, 1)
	require.NotNil(t, decoded.Results[0].Flagged)
	require.True(t, *decoded.Results[0].Flagged)
	require.True(t, decoded.Results[0].Categories["hate_speech"])
	require.True(t, decoded.Results[0].Categories["pi_and_jailbreak"])

	openAIWire, err := moderation.EncodeResponse(moderation.FormatOpenAI, decoded)
	require.NoError(t, err)
	require.True(t, gjson.GetBytes(openAIWire, "results.0.flagged").Bool())
	require.True(t, gjson.GetBytes(openAIWire, "results.0.categories.hate").Bool())

	_, err = moderation.DecodeResponse([]byte(`{"sanitizationResult":{"filterMatchState":"NO_MATCH_FOUND","invocationResult":"FAILURE"}}`))
	require.Error(t, err)
	_, err = moderation.DecodeResponse([]byte(`{"sanitizationResult":{"filterMatchState":"NO_MATCH_FOUND","invocationResult":"PARTIAL"}}`))
	require.Error(t, err)
	partialMatch, err := moderation.DecodeResponse([]byte(`{"sanitizationResult":{"filterMatchState":"MATCH_FOUND","invocationResult":"PARTIAL"}}`))
	require.NoError(t, err)
	require.True(t, *partialMatch.Results[0].Flagged)
}

func TestGCPVertexImagenVeoAndErrorEnvelopes(t *testing.T) {
	t.Parallel()
	imagenEP := catalog.MustEndpoint(epVertexImagen)
	imagenCodec, err := convert.Default().Codec("google_image")
	require.NoError(t, err)

	rapid.Check(t, func(rt *rapid.T) {
		seed := rapid.Int64Range(-10, 2147483650).Draw(rt, "seed")
		promptStr := "a brass lantern"
		req := &composite.Request{
			Kind: composite.KindImage,
			Image: &composite.ImageRequest{
				ImageModelCallOptions: v4.ImageModelCallOptions{
					Prompt: &promptStr,
					N:      1,
					Seed:   &seed,
				},
			},
		}
		wire, _, err := imagenCodec.EncodeRequest(structure.Call{Model: "imagen-3.0-generate-002", Endpoint: epVertexImagen, ClientCodec: "openai_image"}, req)
		require.NoError(rt, err)
		require.Empty(rt, docrules.CheckBody(epVertexImagen, "", nil, wire.Body))
	})

	gcsPredResp := []byte(`{
		"predictions": [
			{"gcsUri": "gs://out-bucket/img-0.png", "mimeType": "image/png"},
			{"bytesBase64Encoded": "iVBORw0KGgo=", "mimeType": "image/png"},
			{"raiFilteredReason": "Blocked by safety policy"}
		]
	}`)
	evaluated, err := catalog.EvaluateBody(imagenEP.Usage, gcsPredResp, catalog.UsageSources{})
	require.NoError(t, err)
	require.Equal(t, int64(2), evaluated.Values[catgen.UsageTargetImageOutputCount])

	veoCodec, err := convert.Default().Codec("google_video")
	require.NoError(t, err)
	prompt := "ocean waves at sunset"
	veoWire, _, err := veoCodec.EncodeRequest(structure.Call{Model: "veo-3.0-generate-001", Endpoint: epVertexVeo, ClientCodec: "openai_video"}, &composite.Request{
		Kind: composite.KindVideo,
		Video: &composite.VideoRequest{
			VideoModelCallOptions: v4.VideoModelCallOptions{
				Prompt:          &prompt,
				N:               1,
				ProviderOptions: map[string]json.RawMessage{"vertex": json.RawMessage(`{"gcsOutputDirectory":"gs://veo-bucket/out/"}`)},
			},
		},
	})
	require.NoError(t, err)
	require.Equal(t, "gs://veo-bucket/out/", gjson.GetBytes(veoWire.Body, "parameters.storageUri").String())
	require.False(t, gjson.GetBytes(veoWire.Body, "parameters.gcsOutputDirectory").Exists())

	for _, format := range []string{"google_cloud_tts", "google_cloud_stt", "google_discovery_engine", "google_model_armor"} {
		errBody, err := convert.EncodeClientError(format, http.StatusTooManyRequests, convert.ClientError{Message: "Quota exceeded"})
		require.NoError(t, err, format)
		require.Equal(t, int64(429), gjson.GetBytes(errBody, "error.code").Int(), format)
		require.Equal(t, "Quota exceeded", gjson.GetBytes(errBody, "error.message").String(), format)
		require.Equal(t, "RESOURCE_EXHAUSTED", gjson.GetBytes(errBody, "error.status").String(), format)
	}
}
