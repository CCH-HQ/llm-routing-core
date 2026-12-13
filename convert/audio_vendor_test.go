// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func audioCodec(t *testing.T, id string) *convert.Codec {
	t.Helper()
	codec, err := convert.NewDefault().Codec(id)
	require.NoError(t, err)
	return codec
}

func jsonWire(body string) *structure.Wire {
	return &structure.Wire{Body: []byte(body), Header: http.Header{}, Query: url.Values{}, PathParams: map[string]string{}}
}

func speechHop(t *testing.T, clientCodec, clientEndpoint string, client *structure.Wire, target, targetEndpoint, model string) (*composite.Request, *structure.Wire) {
	t.Helper()
	req, _, err := audioCodec(t, clientCodec).DecodeRequest(structure.Call{Model: model, Endpoint: clientEndpoint, ClientCodec: clientCodec}, client)
	require.NoError(t, err)
	require.NoError(t, req.Validate())
	wire, _, err := audioCodec(t, target).EncodeRequest(structure.Call{Model: model, Endpoint: targetEndpoint, ClientCodec: clientCodec}, req)
	require.NoError(t, err)
	return req, wire
}

func TestOpenAISpeechToVendorRequests(t *testing.T) {
	client := jsonWire(`{"model":"tts-1","input":"hello there","voice":"21m00Tcm4TlvDq8ikWAM","response_format":"pcm","speed":1.1}`)

	_, eleven := speechHop(t, "openai_speech", "openai.audio.speech", client, "elevenlabs_speech", "elevenlabs.audio.speech", "eleven_multilingual_v2")
	require.Equal(t, "21m00Tcm4TlvDq8ikWAM", eleven.PathParams["voice_id"])
	require.Equal(t, "pcm_24000", eleven.Query.Get("output_format"))
	require.Equal(t, "hello there", gjson.GetBytes(eleven.Body, "text").String())
	require.Equal(t, 1.1, gjson.GetBytes(eleven.Body, "voice_settings.speed").Float())

	_, deepgram := speechHop(t, "openai_speech", "openai.audio.speech", client, "deepgram_speech", "deepgram.audio.speech", "aura-2-thalia-en")
	require.Equal(t, "linear16", deepgram.Query.Get("encoding"))
	require.Equal(t, "none", deepgram.Query.Get("container"))
	require.Equal(t, "24000", deepgram.Query.Get("sample_rate"))
	require.JSONEq(t, `{"text":"hello there"}`, string(deepgram.Body))

	aac := jsonWire(`{"model":"tts-1","input":"hi","voice":"male-qn-qingse","response_format":"aac"}`)
	_, minimax := speechHop(t, "openai_speech", "openai.audio.speech", aac, "minimax_speech", "minimax.audio.speech", "speech-2.8-hd")
	require.Equal(t, "pcm", gjson.GetBytes(minimax.Body, "audio_setting.format").String(), "MiniMax has no aac: ask for pcm and transcode")
	require.Equal(t, int64(24000), gjson.GetBytes(minimax.Body, "audio_setting.sample_rate").Int())
	require.Equal(t, "male-qn-qingse", gjson.GetBytes(minimax.Body, "voice_setting.voice_id").String())
	require.Equal(t, "hex", gjson.GetBytes(minimax.Body, "output_format").String())

	opus := jsonWire(`{"model":"tts-1","input":"hi","voice":"v1","response_format":"opus"}`)
	_, mistral := speechHop(t, "openai_speech", "openai.audio.speech", opus, "mistral_speech", "mistral.audio.speech", "voxtral-mini-tts")
	require.JSONEq(t, `{"input":"hi","voice_id":"v1","response_format":"opus"}`, string(mistral.Body))
}

func TestVendorSpeechToOpenAIRequests(t *testing.T) {
	eleven := jsonWire(`{"text":"hello","model_id":"eleven_flash_v2_5","voice_settings":{"stability":0.5}}`)
	eleven.PathParams["voice_id"] = "alloy"
	eleven.Query.Set("output_format", "pcm_16000")
	req, openai := speechHop(t, "elevenlabs_speech", "elevenlabs.audio.speech", eleven, "openai_speech", "openai.audio.speech", "tts-1")
	require.Equal(t, "pcm", gjson.GetBytes(openai.Body, "response_format").String())
	require.Equal(t, "alloy", gjson.GetBytes(openai.Body, "voice").String())
	require.Equal(t, int64(16000), *req.Speech.Ext.AudioOutputRequest.SampleRate)

	deepgram := jsonWire(`{"text":"hello"}`)
	deepgram.Query.Set("encoding", "mulaw")
	_, openai = speechHop(t, "deepgram_speech", "deepgram.audio.speech", deepgram, "openai_speech", "openai.audio.speech", "tts-1")
	require.Equal(t, "pcm", gjson.GetBytes(openai.Body, "response_format").String())

	minimax := jsonWire(`{"model":"speech-2.8-hd","text":"hi","voice_setting":{"voice_id":"female-shaonv"},"audio_setting":{"format":"wav","sample_rate":16000}}`)
	_, openai = speechHop(t, "minimax_speech", "minimax.audio.speech", minimax, "openai_speech", "openai.audio.speech", "tts-1")
	require.Equal(t, "wav", gjson.GetBytes(openai.Body, "response_format").String())
	require.Equal(t, "female-shaonv", gjson.GetBytes(openai.Body, "voice").String())
}

func TestSpeechConversionRejections(t *testing.T) {
	noVoice := jsonWire(`{"text":"hi"}`)
	req, _, err := audioCodec(t, "deepgram_speech").DecodeRequest(structure.Call{Endpoint: "deepgram.audio.speech"}, noVoice)
	require.NoError(t, err)
	_, _, err = audioCodec(t, "elevenlabs_speech").EncodeRequest(structure.Call{Model: "eleven", Endpoint: "elevenlabs.audio.speech", ClientCodec: "deepgram_speech"}, req)
	var unsupported *structure.UnsupportedError
	require.ErrorAs(t, err, &unsupported)
	require.Equal(t, "voice", unsupported.Field)
}

func translationOptions() *ext.TranscriptionOptions {
	task := ext.TranscriptionOptionsTaskTranslate
	return &ext.TranscriptionOptions{Task: &task}
}

func TestSpeechResponsesAcrossFormats(t *testing.T) {
	audio := []byte("ID3\x04mp3-frames")
	cases := []struct {
		codec, endpoint string
		request         *structure.Wire
		response        *structure.Wire
		wantType        string
	}{
		{"elevenlabs_speech", "elevenlabs.audio.speech", func() *structure.Wire {
			w := jsonWire(`{"text":"x"}`)
			w.Query.Set("output_format", "pcm_16000")
			return w
		}(), &structure.Wire{Binary: audio, Header: http.Header{"Content-Type": {"application/octet-stream"}}}, "audio/pcm;rate=16000"},
		{"deepgram_speech", "deepgram.audio.speech", func() *structure.Wire {
			w := jsonWire(`{"text":"x"}`)
			w.Query.Set("encoding", "linear16")
			w.Query.Set("container", "wav")
			w.Query.Set("sample_rate", "48000")
			return w
		}(), &structure.Wire{Binary: audio, Header: http.Header{"Content-Type": {"audio/wav"}}}, "audio/wav;rate=48000"},
		{"minimax_speech", "minimax.audio.speech", jsonWire(`{"text":"x","audio_setting":{"format":"mp3"}}`),
			jsonWire(`{"data":{"audio":"` + hex.EncodeToString(audio) + `","status":2},"extra_info":{"audio_format":"mp3","usage_characters":1,"audio_length":900},"base_resp":{"status_code":0,"status_msg":"success"}}`), "audio/mpeg"},
		{"mistral_speech", "mistral.audio.speech", jsonWire(`{"input":"x","response_format":"flac"}`),
			jsonWire(`{"audio_data":"` + base64.StdEncoding.EncodeToString(audio) + `"}`), "audio/flac"},
		{"openai_speech", "openai.audio.speech", jsonWire(`{"input":"x","voice":"alloy"}`),
			&structure.Wire{Binary: audio, Header: http.Header{"Content-Type": {"audio/mpeg"}}}, "audio/mpeg"},
	}
	for _, tc := range cases {
		t.Run(tc.codec, func(t *testing.T) {
			resp, _, err := audioCodec(t, tc.codec).DecodeResponse(structure.Call{Endpoint: tc.endpoint, Request: tc.request}, tc.response)
			require.NoError(t, err)
			require.NoError(t, resp.Validate())
			require.Equal(t, base64.StdEncoding.EncodeToString(audio), resp.Speech.Audio)
			require.Equal(t, tc.wantType, resp.Speech.Response.Headers["content-type"])
		})
	}

	resp, _, err := audioCodec(t, "openai_speech").DecodeResponse(structure.Call{Request: jsonWire(`{"input":"x"}`)},
		&structure.Wire{Binary: audio, Header: http.Header{"Content-Type": {"audio/mpeg"}}})
	require.NoError(t, err)
	minimax, _, err := audioCodec(t, "minimax_speech").EncodeResponse(structure.Call{Request: jsonWire(`{"text":"x"}`)}, resp)
	require.NoError(t, err)
	require.Equal(t, hex.EncodeToString(audio), gjson.GetBytes(minimax.Body, "data.audio").String())
	require.Equal(t, int64(0), gjson.GetBytes(minimax.Body, "base_resp.status_code").Int())
	require.Equal(t, "mp3", gjson.GetBytes(minimax.Body, "extra_info.audio_format").String())
	mistral, _, err := audioCodec(t, "mistral_speech").EncodeResponse(structure.Call{}, resp)
	require.NoError(t, err)
	require.Equal(t, base64.StdEncoding.EncodeToString(audio), gjson.GetBytes(mistral.Body, "audio_data").String())
	eleven, _, err := audioCodec(t, "elevenlabs_speech").EncodeResponse(structure.Call{}, resp)
	require.NoError(t, err)
	require.Equal(t, audio, eleven.Binary)
	require.Equal(t, "audio/mpeg", eleven.Header.Get("Content-Type"))

	_, _, err = audioCodec(t, "minimax_speech").DecodeResponse(structure.Call{}, jsonWire(`{"base_resp":{"status_code":1004,"status_msg":"auth failed"}}`))
	require.ErrorContains(t, err, "1004")
}

func transcribeForm(fields ...string) *structure.Wire {
	form := &structure.Form{}
	form.AddFile("file", structure.FormFile{Filename: "clip.wav", MediaType: "audio/wav", Data: []byte("RIFF-wav")})
	for i := 0; i+1 < len(fields); i += 2 {
		form.Add(fields[i], fields[i+1])
	}
	return &structure.Wire{Form: form, Header: http.Header{}, Query: url.Values{}, PathParams: map[string]string{}}
}

func TestOpenAITranscriptionToVendorRequests(t *testing.T) {
	client := transcribeForm("model", "whisper-1", "language", "en", "response_format", "diarized_json")
	decode := func(w *structure.Wire) *composite.Request {
		req, _, err := audioCodec(t, "openai_transcription").DecodeRequest(structure.Call{Model: "whisper-1", Endpoint: "openai.audio.transcribe"}, w)
		require.NoError(t, err)
		require.NoError(t, req.Validate())
		return req
	}
	req := decode(client)
	encode := func(codec, endpoint string) *structure.Wire {
		w, _, err := audioCodec(t, codec).EncodeRequest(structure.Call{Model: "m", Endpoint: endpoint, ClientCodec: "openai_transcription"}, req)
		require.NoError(t, err)
		return w
	}

	eleven := encode("elevenlabs_transcription", "elevenlabs.audio.transcribe")
	require.Equal(t, []byte("RIFF-wav"), eleven.Form.Files("file")[0].Data)
	lang, _ := eleven.Form.Value("language_code")
	diarize, _ := eleven.Form.Value("diarize")
	granularity, _ := eleven.Form.Value("timestamps_granularity")
	require.Equal(t, []string{"en", "true", "word"}, []string{lang, diarize, granularity})

	deepgram := encode("deepgram_transcription", "deepgram.audio.transcribe")
	require.Equal(t, []byte("RIFF-wav"), deepgram.Binary)
	require.Equal(t, "audio/wav", deepgram.Header.Get("Content-Type"))
	require.Equal(t, "en", deepgram.Query.Get("language"))
	require.Equal(t, "latest", deepgram.Query.Get("diarize_model"), "diarize is deprecated for diarize_model")
	require.False(t, deepgram.Query.Has("diarize"))
	require.Equal(t, "true", deepgram.Query.Get("utterances"))

	mistral := encode("mistral_transcription", "mistral.audio.transcribe")
	diarize, _ = mistral.Form.Value("diarize")
	require.Equal(t, "true", diarize)
	require.Equal(t, []string{"segment"}, mistral.Form.Values("timestamp_granularities"))

	xai := encode("xai_transcription", "xai.audio.transcribe")
	require.NotNil(t, xai.Form.Fields[len(xai.Form.Fields)-1].File, "xAI requires the file last")
	lang, _ = xai.Form.Value("language")
	require.Equal(t, "en", lang)

	translate := decode(transcribeForm("model", "whisper-1"))
	translate.Transcription.Ext = &composite.RequestExt{TranscriptionOptions: translationOptions()}
	_, _, err := audioCodec(t, "deepgram_transcription").EncodeRequest(structure.Call{Endpoint: "deepgram.audio.transcribe"}, translate)
	var unsupported *structure.UnsupportedError
	require.ErrorAs(t, err, &unsupported)
}

func TestTranscriptionResponsesToOpenAI(t *testing.T) {
	deepgram := jsonWire(`{"metadata":{"duration":2.5,"channels":1},"results":{"channels":[{"detected_language":"en","alternatives":[{"transcript":"hello world","confidence":0.9,` +
		`"words":[{"word":"hello","punctuated_word":"Hello","start":0.1,"end":0.5,"speaker":0},{"word":"world","punctuated_word":"world.","start":0.6,"end":1.2,"speaker":1}]}]}],` +
		`"utterances":[{"id":"u1","start":0.1,"end":0.5,"transcript":"Hello","speaker":0},{"id":"u2","start":0.6,"end":1.2,"transcript":"world.","speaker":1}]}}`)
	resp, _, err := audioCodec(t, "deepgram_transcription").DecodeResponse(structure.Call{}, deepgram)
	require.NoError(t, err)
	require.NoError(t, resp.Validate())

	encode := func(fields ...string) *structure.Wire {
		w, _, err := audioCodec(t, "openai_transcription").EncodeResponse(structure.Call{Request: transcribeForm(fields...)}, resp)
		require.NoError(t, err)
		return w
	}
	require.JSONEq(t, `{"text":"hello world","usage":{"type":"duration","seconds":2.5}}`, string(encode().Body))
	text := encode("response_format", "text")
	require.Equal(t, "hello world", string(text.Binary))
	require.True(t, strings.HasPrefix(text.Header.Get("Content-Type"), "text/plain"))
	srt := encode("response_format", "srt")
	require.Equal(t, "1\n00:00:00,100 --> 00:00:00,500\nHello\n\n2\n00:00:00,600 --> 00:00:01,200\nworld.\n\n", string(srt.Binary))
	verbose := gjson.ParseBytes(encode("response_format", "verbose_json", "timestamp_granularities[]", "word").Body)
	require.Equal(t, "english", verbose.Get("language").String())
	require.Equal(t, 2.5, verbose.Get("duration").Float())
	require.Equal(t, int64(2), verbose.Get("segments.#").Int())
	require.Equal(t, "world.", verbose.Get("words.1.word").String())
	diarized := gjson.ParseBytes(encode("response_format", "diarized_json").Body)
	require.Equal(t, "speaker_1", diarized.Get("segments.1.speaker").String())
	require.Equal(t, "transcript.text.segment", diarized.Get("segments.0.type").String())

	eleven := jsonWire(`{"language_code":"en","language_probability":0.98,"text":"a b c","audio_duration_secs":3,"words":[` +
		`{"text":"a","type":"word","start":0,"end":0.4,"speaker_id":"speaker_0","logprob":0},{"text":" ","type":"spacing","start":0.4,"end":0.5,"logprob":0},` +
		`{"text":"b","type":"word","start":0.5,"end":0.9,"speaker_id":"speaker_0","logprob":0},{"text":"c","type":"word","start":1,"end":1.5,"speaker_id":"speaker_1","logprob":0}]}`)
	resp, _, err = audioCodec(t, "elevenlabs_transcription").DecodeResponse(structure.Call{}, eleven)
	require.NoError(t, err)
	w, _, err := audioCodec(t, "openai_transcription").EncodeResponse(structure.Call{Request: transcribeForm("response_format", "diarized_json")}, resp)
	require.NoError(t, err)
	segments := gjson.GetBytes(w.Body, "segments").Array()
	require.Len(t, segments, 2)
	require.Equal(t, "a b", segments[0].Get("text").String())
	require.Equal(t, "speaker_1", segments[1].Get("speaker").String())
}

func TestRefreshedVendorTranscriptionFields(t *testing.T) {
	assemblyReq := jsonWire(`{"audio_url":"https://example.com/a.wav","domain":"veterinary-v1","language_codes":["yue","xh","zu"],"speech_models":["alias","universal-2"]}`)
	req, _, err := audioCodec(t, "assemblyai_transcription").DecodeRequest(structure.Call{Endpoint: "assemblyai.audio.transcribe"}, assemblyReq)
	require.NoError(t, err)
	assembly, _, err := audioCodec(t, "assemblyai_transcription").EncodeRequest(structure.Call{Endpoint: "assemblyai.audio.transcribe", Model: "assemblyai-stt-3-7"}, req)
	require.NoError(t, err)
	require.Equal(t, "veterinary-v1", gjson.GetBytes(assembly.Body, "domain").String())
	require.JSONEq(t, `["yue","xh","zu"]`, gjson.GetBytes(assembly.Body, "language_codes").Raw)
	require.JSONEq(t, `["assemblyai-stt-3-7","universal-2"]`, gjson.GetBytes(assembly.Body, "speech_models").Raw)
	assemblyCodec := audioCodec(t, "assemblyai_transcription")
	legacy, _, err := assemblyCodec.DecodeRequest(structure.Call{}, jsonWire(`{"audio_url":"https://example.com/a.wav","speech_model":"account-specific"}`))
	require.NoError(t, err)
	wire, _, err := assemblyCodec.EncodeRequest(structure.Call{}, legacy)
	require.NoError(t, err)
	require.Equal(t, "account-specific", wire.Get("speech_model").String())
	result := jsonWire(`{"status":"completed","text":"hi","language_codes":["yue","xh","zu"],"speech_models":["assemblyai-stt-3-7","universal-2"],"speech_model":"custom","speech_model_used":"assemblyai-stt-3-7"}`)
	aresp, _, err := assemblyCodec.DecodeResponse(structure.Call{}, result)
	require.NoError(t, err)
	wire, _, err = assemblyCodec.EncodeResponse(structure.Call{}, aresp)
	require.NoError(t, err)
	for _, field := range []string{"language_codes", "speech_models", "speech_model", "speech_model_used"} {
		require.JSONEq(t, result.Get(field).Raw, wire.Get(field).Raw, field)
	}

	elevenRequest := &structure.Wire{Form: &structure.Form{}}
	elevenRequest.Form.Add("source_url", "https://example.com/a.wav")
	elevenRequest.Form.Add("diarize", "true")
	elevenRequest.Form.Add("infer_speaker_names", "true")
	elevenRequest.Form.Add("numbers_format", "digits")
	elevenRequest.Form.Add("secondary_language_codes", "es")
	elevenReq, _, err := audioCodec(t, "elevenlabs_transcription").DecodeRequest(structure.Call{Endpoint: "elevenlabs.audio.transcribe"}, elevenRequest)
	require.NoError(t, err)
	eleven, _, err := audioCodec(t, "elevenlabs_transcription").EncodeRequest(structure.Call{Endpoint: "elevenlabs.audio.transcribe"}, elevenReq)
	require.NoError(t, err)
	require.Equal(t, []string{"true"}, eleven.Form.Values("infer_speaker_names"))
	require.Equal(t, []string{"digits"}, eleven.Form.Values("numbers_format"))
	require.Equal(t, []string{"es"}, eleven.Form.Values("secondary_language_codes"))

	channels := jsonWire(`{"audio_duration_secs":2,"transcripts":[{"text":"first","speaker_names":{"speaker_0":"Ada"}},{"text":"second"}]}`)
	elevenResp, _, err := audioCodec(t, "elevenlabs_transcription").DecodeResponse(structure.Call{ClientCodec: "elevenlabs_transcription"}, channels)
	require.NoError(t, err)
	elevenOut, _, err := audioCodec(t, "elevenlabs_transcription").EncodeResponse(structure.Call{}, elevenResp)
	require.NoError(t, err)
	require.JSONEq(t, string(channels.Body), string(elevenOut.Body))
	_, _, err = audioCodec(t, "elevenlabs_transcription").DecodeResponse(structure.Call{ClientCodec: "openai_transcription"}, channels)
	var unsupported *structure.UnsupportedError
	require.ErrorAs(t, err, &unsupported)
	require.Equal(t, "transcripts", unsupported.Field)
	named := jsonWire(`{"text":"hi","words":[{"type":"word","text":"hi","speaker_id":"sp.1"}],"speaker_names":{"sp.1":"Ada"}}`)
	elevenCodec := audioCodec(t, "elevenlabs_transcription")
	namedResp, _, err := elevenCodec.DecodeResponse(structure.Call{}, named)
	require.NoError(t, err)
	wire, _, err = elevenCodec.EncodeResponse(structure.Call{}, namedResp)
	require.NoError(t, err)
	require.JSONEq(t, named.Get("speaker_names").Raw, wire.Get("speaker_names").Raw)
	wire, _, err = audioCodec(t, "openai_transcription").EncodeResponse(structure.Call{Request: transcribeForm("response_format", "diarized_json")}, namedResp)
	require.NoError(t, err)
	require.Equal(t, "Ada", wire.Get("segments.0.speaker").String())
}

func TestOpenAITranscriptionToVendorResponses(t *testing.T) {
	verbose := jsonWire(`{"task":"transcribe","language":"english","duration":4.2,"text":"hi there","segments":[{"id":0,"start":0,"end":1.5,"text":"hi"},{"id":1,"start":1.5,"end":4.2,"text":"there"}]}`)
	resp, _, err := audioCodec(t, "openai_transcription").DecodeResponse(structure.Call{}, verbose)
	require.NoError(t, err)
	encode := func(codec string, call structure.Call) gjson.Result {
		w, _, err := audioCodec(t, codec).EncodeResponse(call, resp)
		require.NoError(t, err)
		return gjson.ParseBytes(w.Body)
	}
	dg := encode("deepgram_transcription", structure.Call{})
	require.Equal(t, "hi there", dg.Get("results.channels.0.alternatives.0.transcript").String())
	require.Equal(t, 4.2, dg.Get("metadata.duration").Float())
	require.Equal(t, int64(2), dg.Get("results.utterances.#").Int())
	el := encode("elevenlabs_transcription", structure.Call{})
	require.Equal(t, "eng", el.Get("language_code").String(), "ElevenLabs reports ISO 639-3 codes")
	require.Equal(t, "there", el.Get("words.1.text").String())
	mi := encode("mistral_transcription", structure.Call{Model: "voxtral-mini"})
	require.Equal(t, int64(5), mi.Get("usage.prompt_audio_seconds").Int())
	require.Equal(t, "voxtral-mini", mi.Get("model").String())
	xa := encode("xai_transcription", structure.Call{})
	require.Equal(t, 4.2, xa.Get("duration").Float())
	require.Equal(t, "hi", xa.Get("words.0.text").String())
}
