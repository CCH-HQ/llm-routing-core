// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestMistralEmbeddingMedia(t *testing.T) {
	codec := audioCodec(t, "mistral_embedding")
	call := structure.Call{Endpoint: "mistral.embedding.create", Model: "embed"}
	for _, input := range []string{
		`{"type":"image_url","image_url":"https://example.test/a.png"}`,
		`{"type":"input_audio","input_audio":"YQ=="}`,
		`["hello",{"type":"image_url","image_url":{"url":"data:image/png;base64,YQ==","detail":"high"}},{"type":"input_audio","input_audio":"data:audio/wav;base64,Yg=="}]`,
	} {
		req, _, err := codec.DecodeRequest(call, jsonWire(`{"input":`+input+`}`))
		require.NoError(t, err)
		wire, _, err := codec.EncodeRequest(call, req)
		require.NoError(t, err)
		require.JSONEq(t, input, gjson.GetBytes(wire.Body, "input").Raw)
		_, _, err = audioCodec(t, "openai_embedding").EncodeRequest(structure.Call{Endpoint: "openai.embedding.create"}, req)
		require.Error(t, err)
	}
	resp, _, err := codec.DecodeResponse(call, jsonWire(`{"data":[{"embedding":[0.5]}],"usage":{"prompt_tokens":8,"total_tokens":8,"prompt_tokens_details":{"audio_tokens":4},"service_tier":"priority"}}`))
	require.NoError(t, err)
	wire, _, err := codec.EncodeResponse(call, resp)
	require.NoError(t, err)
	require.Equal(t, "priority", wire.Get("usage.service_tier").Str)
	require.EqualValues(t, 4, wire.Get("usage.prompt_tokens_details.audio_tokens").Int())
}

func TestMistralModerationNewInputs(t *testing.T) {
	const content = `[{"type":"resource","uri":"file:///text","content":{"type":"text","text":"x"}},{"type":"resource","uri":"file:///image","content":{"type":"image_url","image_url":{"url":"https://example.test/pic","detail":"low"}}},{"type":"resource_link","uri":"file:///link","metadata":{"count":2}},{"type":"thinking","signature":"sig","thinking":[{"type":"reference","reference_ids":["a",3]}]}]`
	message := `[{"role":"user","content":` + content + `}]`
	for _, input := range []string{message, `[` + message + `,` + message + `]`} {
		codec := audioCodec(t, "mistral_chat_moderation")
		call := structure.Call{Endpoint: "mistral.moderation.create~chat"}
		req, _, err := codec.DecodeRequest(call, jsonWire(`{"input":`+input+`}`))
		require.NoError(t, err)
		wire, _, err := codec.EncodeRequest(call, req)
		require.NoError(t, err)
		require.JSONEq(t, input, wire.Get("input").Raw)
		_, _, err = audioCodec(t, "openai_moderation").EncodeRequest(structure.Call{Endpoint: "openai.moderation.create"}, req)
		require.ErrorAs(t, err, new(*convert.UnsupportedError))
	}
	codec := audioCodec(t, "mistral_moderation")
	call := structure.Call{Endpoint: "mistral.moderation.create"}
	req, _, err := codec.DecodeRequest(call, jsonWire(`{"input":"x","queries":{"check":"user-defined criterion"}}`))
	require.NoError(t, err)
	wire, _, err := codec.EncodeRequest(call, req)
	require.NoError(t, err)
	require.Equal(t, "user-defined criterion", wire.Get("queries.check").Str)
	_, _, err = audioCodec(t, "openai_moderation").EncodeRequest(structure.Call{Endpoint: "openai.moderation.create"}, req)
	require.ErrorContains(t, err, "queries")
	for _, bad := range []string{`{}`, `[]`, `{"q":null}`} {
		_, _, err = codec.DecodeRequest(call, jsonWire(`{"input":"x","queries":`+bad+`}`))
		require.ErrorContains(t, err, "queries")
	}
}

func TestMistralSpeechSettings(t *testing.T) {
	codec := audioCodec(t, "mistral_speech")
	call := structure.Call{Endpoint: "mistral.audio.speech", Model: "tts"}
	for key, value := range map[string]string{
		"watermarking": "false", "phoneme_hints": `{"cat":["k","æ","t"]}`, "expressiveness": "3.5", "metadata": `{"label":"sample"}`, "prompt_cache_key": `"bucket"`,
		"conversation_history": `[{"role":"user","audio":{"data":"YQ=="}},{"role":"assistant","text":"hello","audio":{"data":"Yg=="}},{"role":"user","audio":{"data":"Yw=="}}]`,
	} {
		t.Run(key, func(t *testing.T) {
			req, _, err := codec.DecodeRequest(call, jsonWire(`{"voice_id":"voice","input":"hi","`+key+`":`+value+`}`))
			require.NoError(t, err)
			wire, _, err := codec.EncodeRequest(call, req)
			require.NoError(t, err)
			require.JSONEq(t, value, wire.Get(key).Raw)
			_, _, err = audioCodec(t, "openai_speech").EncodeRequest(structure.Call{Endpoint: "openai.audio.speech"}, req)
			require.ErrorContains(t, err, key)
		})
	}
	const usage = `{"prompt_tokens":4,"completion_tokens":3,"total_tokens":7,"prompt_tokens_details":{"audio_tokens":2},"service_tier":"priority"}`
	s, _ := codec.SpeechStream()
	ev, err := s.NewDecoder().Decode("speech.audio.done", `{"usage":`+usage+`}`)
	require.NoError(t, err)
	frames, err := s.NewEncoder(call).Done(ev.Usage)
	require.NoError(t, err)
	require.Len(t, frames, 1)
	require.JSONEq(t, usage, gjson.GetBytes(frames[0].Data, "usage").Raw)
}

func TestMistralTranscriptionReferencesSegmentsAndUsage(t *testing.T) {
	codec := audioCodec(t, "mistral_transcription")
	call := structure.Call{Endpoint: "mistral.audio.transcribe", Model: "voxtral-mini-2602"}
	const refs = `{"Alice":"YQ==","Bob":"Yg=="}`
	form := &structure.Form{}
	form.AddFile("file", structure.FormFile{Filename: "x.wav", Data: []byte("abc"), MediaType: "audio/wav"})
	form.Add("diarize", "true")
	form.Add("speaker_references", refs)
	req, _, err := codec.DecodeRequest(call, &structure.Wire{Form: form})
	require.NoError(t, err)
	wire, _, err := codec.EncodeRequest(call, req)
	require.NoError(t, err)
	require.Len(t, wire.Form.Values("speaker_references"), 1)
	require.JSONEq(t, refs, wire.Form.Values("speaker_references")[0])
	_, _, err = audioCodec(t, "openai_transcription").EncodeRequest(structure.Call{Endpoint: "openai.audio.transcribe"}, req)
	require.ErrorContains(t, err, "speaker_references")
	const usage = `{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3,"service_tier":"standard","prompt_tokens_details":{"cached_tokens":0,"audio_tokens":1}}`
	const segment = `{"type":"transcription_segment","text":"abc","start":null,"end":0}`
	body := `{"text":"abc","segments":[` + segment + `],"usage":` + usage + `}`
	resp, _, err := codec.DecodeResponse(call, jsonWire(body))
	require.NoError(t, err)
	wire, _, err = codec.EncodeResponse(call, resp)
	require.NoError(t, err)
	require.JSONEq(t, segment, wire.Get("segments.0").Raw)
	require.JSONEq(t, usage, wire.Get("usage").Raw)
	s, _ := codec.TranscriptionStream()
	event, err := s.NewDecoder().Decode("transcription.done", body)
	require.NoError(t, err)
	frames, err := s.NewEncoder(call).Done(*event.Final)
	require.NoError(t, err)
	require.Len(t, frames, 1)
	require.JSONEq(t, usage, gjson.GetBytes(frames[0].Data, "usage").Raw)
	require.JSONEq(t, segment, gjson.GetBytes(frames[0].Data, "segments.0").Raw)
}
