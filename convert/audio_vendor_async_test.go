// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/base64"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const stagedAddress = "https://store.example.com/tasks/org/2026/10/26/cchp_01/0-upstream_input.wav?X-Amz-Signature=abc"

func openAITranscription(t *testing.T, staged bool, fields ...string) *composite.Request {
	t.Helper()
	req, _, err := audioCodec(t, "openai_transcription").DecodeRequest(structure.Call{Model: "whisper-1", Endpoint: "openai.audio.transcribe"}, transcribeForm(fields...))
	require.NoError(t, err)
	if staged {
		if req.Transcription.Ext == nil {
			req.Transcription.Ext = &composite.RequestExt{}
		}
		if req.Transcription.Ext.TranscriptionOptions == nil {
			req.Transcription.Ext.TranscriptionOptions = &ext.TranscriptionOptions{}
		}
		address := stagedAddress
		req.Transcription.Ext.TranscriptionOptions.AudioURL = &address
	}
	require.NoError(t, req.Validate())
	return req
}

func encodeTranscription(t *testing.T, codec, endpoint, model string, req *composite.Request) (*structure.Wire, []structure.Warning, error) {
	t.Helper()
	return audioCodec(t, codec).EncodeRequest(structure.Call{Model: model, Endpoint: endpoint, ClientCodec: "openai_transcription"}, req)
}

func TestOpenAITranscriptionToAsyncRecognizers(t *testing.T) {
	req := openAITranscription(t, true, "model", "whisper-1", "language", "zh", "response_format", "diarized_json", "prompt", "会议纪要")

	paraformer, warnings, err := encodeTranscription(t, "dashscope_transcription", "dashscope.audio.transcribe", "paraformer-v2", req)
	require.NoError(t, err)
	body := gjson.ParseBytes(paraformer.Body)
	require.Equal(t, stagedAddress, body.Get("input.file_urls.0").String())
	require.Equal(t, "zh", body.Get("parameters.language_hints.0").String())
	require.True(t, body.Get("parameters.diarization_enabled").Bool())
	require.Contains(t, warningFeatures(warnings), "prompt")

	volc, _, err := encodeTranscription(t, "volcspeech_transcription", "volcspeech.audio.transcribe", "volc.bigasr.auc", req)
	require.NoError(t, err)
	body = gjson.ParseBytes(volc.Body)
	require.Equal(t, stagedAddress, body.Get("audio.url").String())
	require.False(t, body.Get("audio.data").Exists())
	require.Equal(t, "zh-CN", body.Get("audio.language").String())
	require.Equal(t, "wav", body.Get("audio.format").String())
	require.True(t, body.Get("request.enable_speaker_info").Bool())
	require.True(t, body.Get("request.show_utterances").Bool())
	require.Equal(t, "volc.bigasr.auc", volc.Header.Get("X-Api-Resource-Id"))

	flash, _, err := encodeTranscription(t, "volcspeech_transcription", "volcspeech.audio.transcribe~flash", "volc.bigasr.auc_turbo", openAITranscription(t, false, "model", "whisper-1"))
	require.NoError(t, err)
	require.Equal(t, base64.StdEncoding.EncodeToString([]byte("RIFF-wav")), gjson.GetBytes(flash.Body, "audio.data").String())
	require.Equal(t, "volc.bigasr.auc_turbo", flash.Header.Get("X-Api-Resource-Id"))

	assembly, _, err := encodeTranscription(t, "assemblyai_transcription", "assemblyai.audio.transcribe", "universal-3-pro", req)
	require.NoError(t, err)
	body = gjson.ParseBytes(assembly.Body)
	require.Equal(t, stagedAddress, body.Get("audio_url").String())
	require.Equal(t, "universal-3-pro", body.Get("speech_models.0").String())
	require.Equal(t, "zh", body.Get("language_code").String())
	require.True(t, body.Get("speaker_labels").Bool())
	require.Equal(t, "会议纪要", body.Get("prompt").String())
	best, _, err := encodeTranscription(t, "assemblyai_transcription", "assemblyai.audio.transcribe", "best", req)
	require.NoError(t, err)
	require.Equal(t, "best", gjson.GetBytes(best.Body, "speech_model").String())
	require.False(t, gjson.GetBytes(best.Body, "speech_models").Exists())

	unstaged := openAITranscription(t, false, "model", "whisper-1")
	for _, tc := range []struct{ codec, endpoint string }{
		{"dashscope_transcription", "dashscope.audio.transcribe"},
		{"volcspeech_transcription", "volcspeech.audio.transcribe"},
		{"assemblyai_transcription", "assemblyai.audio.transcribe"},
	} {
		_, _, err := encodeTranscription(t, tc.codec, tc.endpoint, "m", unstaged)
		var unsupported *structure.UnsupportedError
		require.ErrorAs(t, err, &unsupported, tc.codec)
		require.Equal(t, "audioUrl", unsupported.Field, tc.codec)
	}

	translate := openAITranscription(t, true, "model", "whisper-1")
	translate.Transcription.Ext.TranscriptionOptions.Task = translationOptions().Task
	_, _, err = encodeTranscription(t, "assemblyai_transcription", "assemblyai.audio.transcribe", "m", translate)
	var unsupported *structure.UnsupportedError
	require.ErrorAs(t, err, &unsupported)
}

func warningFeatures(warnings []structure.Warning) []string {
	var out []string
	for _, w := range warnings {
		out = append(out, w.Feature)
	}
	return out
}

func readAudioTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/audio/" + name)
	require.NoError(t, err)
	return b
}

func TestAsyncRecognitionResultsToOpenAI(t *testing.T) {
	cases := []struct {
		codec, endpoint, file string
		text                  string
		duration              float64
		segments              int
		speaker               string
	}{
		{"dashscope_transcription", "dashscope.audio.transcribe", "dashscope-transcription.json", "Hello world, this is the Alibaba speech laboratory.", 3.834, 1, "speaker_0"},
		{"volcspeech_transcription", "volcspeech.audio.transcribe", "volcspeech-transcription.json", "关闭透传。", 2.499, 1, ""},
		{"assemblyai_transcription", "assemblyai.audio.transcribe", "assemblyai-transcript.json", "Smoke from hundreds of wildfires in Canada is triggering air quality alerts.", 281, 1, "speaker_A"},
	}
	for _, tc := range cases {
		t.Run(tc.codec, func(t *testing.T) {
			resp, _, err := audioCodec(t, tc.codec).DecodeResponse(structure.Call{Endpoint: tc.endpoint}, jsonWire(string(readAudioTestdata(t, tc.file))))
			require.NoError(t, err)
			require.NoError(t, resp.Validate())
			require.Equal(t, tc.text, resp.Transcription.Text)
			require.InDelta(t, tc.duration, *resp.Transcription.DurationInSeconds, 0.001)
			w, _, err := audioCodec(t, "openai_transcription").EncodeResponse(structure.Call{Request: transcribeForm("response_format", "diarized_json")}, resp)
			require.NoError(t, err)
			diarized := gjson.ParseBytes(w.Body)
			require.Equal(t, tc.text, diarized.Get("text").String())
			require.Equal(t, int64(tc.segments), diarized.Get("segments.#").Int())
			if tc.speaker != "" {
				require.Equal(t, tc.speaker, diarized.Get("segments.0.speaker").String())
			}
			plain, _, err := audioCodec(t, "openai_transcription").EncodeResponse(structure.Call{Request: transcribeForm()}, resp)
			require.NoError(t, err)
			require.Equal(t, tc.text, gjson.GetBytes(plain.Body, "text").String())
		})
	}

	resp, _, err := audioCodec(t, "dashscope_transcription").DecodeResponse(structure.Call{}, jsonWire(string(readAudioTestdata(t, "dashscope-transcription.json"))))
	require.NoError(t, err)
	verbose, _, err := audioCodec(t, "openai_transcription").EncodeResponse(structure.Call{Request: transcribeForm("response_format", "verbose_json", "timestamp_granularities[]", "word")}, resp)
	require.NoError(t, err)
	require.Equal(t, "world,", gjson.GetBytes(verbose.Body, "words.1.word").String())
	require.InDelta(t, 0.596, gjson.GetBytes(verbose.Body, "words.1.start").Float(), 0.0001)

	_, _, err = audioCodec(t, "assemblyai_transcription").DecodeResponse(structure.Call{}, jsonWire(`{"id":"x","status":"error","error":"Download error, unable to download audio"}`))
	require.ErrorContains(t, err, "Download error")
}

func TestVolcRecognitionStatusAndClientRequests(t *testing.T) {
	codec := audioCodec(t, "volcspeech_transcription")
	failed := jsonWire(`{}`)
	failed.Header.Set("X-Api-Status-Code", "45000151")
	failed.Header.Set("X-Api-Message", "invalid audio format")
	_, _, err := codec.DecodeResponse(structure.Call{Endpoint: "volcspeech.audio.transcribe~flash"}, failed)
	require.ErrorContains(t, err, "45000151")

	silent := jsonWire(`{"audio_info":{"duration":1200},"result":{"text":"","utterances":[]}}`)
	silent.Header.Set("X-Api-Status-Code", "20000003")
	resp, _, err := codec.DecodeResponse(structure.Call{Endpoint: "volcspeech.audio.transcribe~flash"}, silent)
	require.NoError(t, err)
	require.Equal(t, "", resp.Transcription.Text)
	require.InDelta(t, 1.2, *resp.Transcription.DurationInSeconds, 0.001)

	openai, _, err := audioCodec(t, "openai_transcription").DecodeResponse(structure.Call{}, jsonWire(`{"text":"你好","duration":1.5,"segments":[{"id":0,"start":0,"end":1.5,"text":"你好","speaker":"A"}]}`))
	require.NoError(t, err)
	out, _, err := codec.EncodeResponse(structure.Call{Endpoint: "volcspeech.audio.transcribe~flash"}, openai)
	require.NoError(t, err)
	require.Equal(t, "20000000", out.Header.Get("X-Api-Status-Code"))
	require.Equal(t, int64(1500), gjson.GetBytes(out.Body, "audio_info.duration").Int())
	require.Equal(t, "你好", gjson.GetBytes(out.Body, "result.utterances.0.text").String())
	require.Equal(t, "0", gjson.GetBytes(out.Body, "result.utterances.0.additions.speaker").String())

	client := jsonWire(`{"user":{"uid":"u"},"audio":{"data":"` + base64.StdEncoding.EncodeToString([]byte("RIFF-wav")) + `","format":"wav","language":"en-US"},"request":{"model_name":"bigmodel","enable_speaker_info":true,"enable_itn":false}}`)
	req, _, err := codec.DecodeRequest(structure.Call{Endpoint: "volcspeech.audio.transcribe~flash"}, client)
	require.NoError(t, err)
	require.NoError(t, req.Validate())
	form, _, err := audioCodec(t, "openai_transcription").EncodeRequest(structure.Call{Model: "whisper-1", Endpoint: "openai.audio.transcribe", ClientCodec: "volcspeech_transcription"}, req)
	require.NoError(t, err)
	require.Equal(t, []byte("RIFF-wav"), form.Form.Files("file")[0].Data)
	lang, _ := form.Form.Value("language")
	require.Equal(t, "en", lang)

	byAddress := jsonWire(`{"audio":{"url":"https://example.com/a.wav"},"request":{"model_name":"bigmodel"}}`)
	addressed, _, err := codec.DecodeRequest(structure.Call{Endpoint: "volcspeech.audio.transcribe~flash"}, byAddress)
	require.NoError(t, err)
	require.Empty(t, addressed.Transcription.Audio)
	require.Equal(t, "https://example.com/a.wav", *addressed.Transcription.Ext.TranscriptionOptions.AudioURL)
	_, _, err = audioCodec(t, "openai_transcription").EncodeRequest(structure.Call{Model: "whisper-1", Endpoint: "openai.audio.transcribe", ClientCodec: "volcspeech_transcription"}, addressed)
	var unsupported *structure.UnsupportedError
	require.ErrorAs(t, err, &unsupported)
	require.Equal(t, "audio", unsupported.Field)
}

func TestOpenAISpeechToDashScopeAndVolcRequests(t *testing.T) {
	client := jsonWire(`{"model":"tts-1","input":"你好,world。","voice":"Cherry","response_format":"pcm","speed":1.5,"language":"zh"}`)
	_, dashscope := speechHop(t, "openai_speech", "openai.audio.speech", client, "dashscope_speech", "dashscope.audio.speech", "qwen3-tts-flash")
	require.Equal(t, "enable", dashscope.Header.Get("X-DashScope-SSE"))
	body := gjson.ParseBytes(dashscope.Body)
	require.Equal(t, "你好,world。", body.Get("input.text").String())
	require.Equal(t, "Cherry", body.Get("input.voice").String())

	eleven := jsonWire(`{"text":"hola","model_id":"eleven_multilingual_v2","language_code":"es"}`)
	eleven.PathParams["voice_id"] = "Cherry"
	_, fromEleven := speechHop(t, "elevenlabs_speech", "elevenlabs.audio.speech", eleven, "dashscope_speech", "dashscope.audio.speech", "qwen3-tts-flash")
	require.Equal(t, "Spanish", gjson.GetBytes(fromEleven.Body, "input.language_type").String())

	_, volc := speechHop(t, "openai_speech", "openai.audio.speech", client, "volcspeech_speech", "volcspeech.audio.speech", "seed-tts-2.0")
	body = gjson.ParseBytes(volc.Body)
	require.Equal(t, "你好,world。", body.Get("req_params.text").String())
	require.Equal(t, "Cherry", body.Get("req_params.speaker").String())
	require.Equal(t, "pcm", body.Get("req_params.audio_params.format").String())
	require.Equal(t, int64(24000), body.Get("req_params.audio_params.sample_rate").Int())
	require.Equal(t, int64(50), body.Get("req_params.audio_params.speech_rate").Int())
	require.Equal(t, "seed-tts-2.0", volc.Header.Get("X-Api-Resource-Id"))

	aac := jsonWire(`{"model":"tts-1","input":"hi","voice":"v","response_format":"aac"}`)
	_, volc = speechHop(t, "openai_speech", "openai.audio.speech", aac, "volcspeech_speech", "volcspeech.audio.speech", "seed-tts-2.0")
	require.Equal(t, "pcm", gjson.GetBytes(volc.Body, "req_params.audio_params.format").String())

	nonStream := jsonWire(`{"model":"qwen3-tts-flash","input":{"text":"hi","voice":"Cherry"}}`)
	_, _, err := audioCodec(t, "dashscope_speech").DecodeRequest(structure.Call{Endpoint: "dashscope.audio.speech"}, nonStream)
	var unsupported *structure.UnsupportedError
	require.ErrorAs(t, err, &unsupported)
	streamed := jsonWire(`{"model":"qwen3-tts-flash","input":{"text":"hi","voice":"Cherry","language_type":"English"}}`)
	streamed.Header.Set("X-DashScope-SSE", "enable")
	req, _, err := audioCodec(t, "dashscope_speech").DecodeRequest(structure.Call{Endpoint: "dashscope.audio.speech"}, streamed)
	require.NoError(t, err)
	out, _, err := audioCodec(t, "openai_speech").EncodeRequest(structure.Call{Model: "tts-1", Endpoint: "openai.audio.speech", ClientCodec: "dashscope_speech"}, req)
	require.NoError(t, err)
	require.Equal(t, "pcm", gjson.GetBytes(out.Body, "response_format").String())
	require.Equal(t, "Cherry", gjson.GetBytes(out.Body, "voice").String())
}

func TestSSESpeechResponses(t *testing.T) {
	pcm := []byte{0, 0, 1, 0, 2, 0, 3, 0}
	sse := func(file string) *structure.Wire {
		return &structure.Wire{Binary: readAudioTestdata(t, file), Header: http.Header{"Content-Type": {"text/event-stream"}}}
	}
	resp, _, err := audioCodec(t, "dashscope_speech").DecodeResponse(structure.Call{Endpoint: "dashscope.audio.speech"}, sse("dashscope-speech.sse"))
	require.NoError(t, err)
	audio, mediaType, err := speechAudioOf(resp)
	require.NoError(t, err)
	require.Equal(t, pcm, audio)
	require.Equal(t, "audio/pcm;rate=24000", mediaType)
	require.Equal(t, int64(12), gjson.GetBytes(resp.Speech.Usage, "characters").Int())

	volcRequest := jsonWire(`{"req_params":{"text":"x","audio_params":{"format":"pcm","sample_rate":16000}}}`)
	resp, _, err = audioCodec(t, "volcspeech_speech").DecodeResponse(structure.Call{Endpoint: "volcspeech.audio.speech", Request: volcRequest}, sse("volcspeech-speech.sse"))
	require.NoError(t, err)
	audio, mediaType, err = speechAudioOf(resp)
	require.NoError(t, err)
	require.Equal(t, pcm, audio)
	require.Equal(t, "audio/pcm;rate=16000", mediaType)
	require.Equal(t, int64(10), gjson.GetBytes(resp.Speech.Usage, "text_words").Int())

	failed := &structure.Wire{Binary: []byte("event: 153\ndata: {\"code\":45000000,\"message\":\"speaker permission denied\",\"data\":null}\n\n"), Header: http.Header{"Content-Type": {"text/event-stream"}}}
	_, _, err = audioCodec(t, "volcspeech_speech").DecodeResponse(structure.Call{Endpoint: "volcspeech.audio.speech", Request: volcRequest}, failed)
	require.ErrorContains(t, err, "speaker permission denied")
	dsFailed := &structure.Wire{Binary: []byte("id:1\nevent:error\ndata:{\"code\":\"InvalidParameter\",\"message\":\"voice not found\"}\n\n"), Header: http.Header{"Content-Type": {"text/event-stream"}}}
	_, _, err = audioCodec(t, "dashscope_speech").DecodeResponse(structure.Call{Endpoint: "dashscope.audio.speech"}, dsFailed)
	require.ErrorContains(t, err, "InvalidParameter")

	for _, tc := range []struct {
		codec, endpoint string
		lastEvent       string
		audioPath       string
	}{
		{"dashscope_speech", "dashscope.audio.speech", "", "output.audio.data"},
		{"volcspeech_speech", "volcspeech.audio.speech", "152", "data"},
	} {
		w, _, err := audioCodec(t, tc.codec).EncodeResponse(structure.Call{Endpoint: tc.endpoint}, resp)
		require.NoError(t, err, tc.codec)
		require.Equal(t, "text/event-stream", w.Header.Get("Content-Type"))
		frames, err := audioformat.SSEFrames(w.Binary)
		require.NoError(t, err)
		require.Len(t, frames, 2, tc.codec)
		require.Equal(t, base64.StdEncoding.EncodeToString(pcm), gjson.GetBytes(frames[0].Data, tc.audioPath).String(), tc.codec)
		require.Equal(t, tc.lastEvent, frames[1].Event, tc.codec)
	}
}

func speechAudioOf(resp *composite.Response) ([]byte, string, error) {
	audio, err := base64.StdEncoding.DecodeString(resp.Speech.Audio)
	return audio, strings.ReplaceAll(resp.Speech.Response.Headers["content-type"], " ", ""), err
}
