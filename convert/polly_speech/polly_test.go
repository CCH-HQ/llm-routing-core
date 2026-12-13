// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package pollyspeech_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/docrules"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var pollyEngine = convert.NewDefault()

func newTestWire() *structure.Wire {
	return &structure.Wire{
		Body:       []byte("{}"),
		Header:     http.Header{},
		Query:      url.Values{},
		PathParams: map[string]string{},
	}
}

func TestPropertyCrossSpeechCodecsToPollySatisfyDocRules(t *testing.T) {
	type speechPeer struct {
		codec    string
		endpoint string
		model    string
	}
	peers := []speechPeer{
		{"openai_speech", "openai.audio.speech", "tts-1"},
		{"xai_speech", "xai.audio.speech", "grok-tts"},
		{"elevenlabs_speech", "elevenlabs.audio.speech", "eleven_multilingual_v2"},
		{"minimax_speech", "minimax.audio.speech", "speech-2.8-hd"},
		{"mistral_speech", "mistral.audio.speech", "voxtral-mini-tts"},
		{"polly_speech", docrules.AmazonPollySpeech, "neural"},
	}

	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(peers).Draw(rt, "src")
		text := rapid.SampledFrom([]string{"Hello world", "Amazon Polly neural TTS", "Testing 123"}).Draw(rt, "text")
		voice := rapid.SampledFrom([]string{"Joanna", "Matthew", "Ruth", "alloy"}).Draw(rt, "voice")
		pollyModel := rapid.SampledFrom([]string{"neural", "generative", "standard", "long-form", "polly-neural"}).Draw(rt, "pollyModel")

		srcWire := buildSpeechRequestWire(src.codec, text, voice, rt)
		srcCodec, err := pollyEngine.Codec(src.codec)
		if err != nil {
			rt.Fatal(err)
		}
		pollyCodec, err := pollyEngine.Codec("polly_speech")
		if err != nil {
			rt.Fatal(err)
		}

		req, _, err := srcCodec.DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, srcWire)
		if err != nil {
			rt.Fatalf("decode %s: %v", src.codec, err)
		}

		outWire, _, err := pollyCodec.EncodeRequest(structure.Call{Model: pollyModel, Endpoint: docrules.AmazonPollySpeech, ClientCodec: src.codec}, req)
		if err != nil {
			var unsup *structure.UnsupportedError
			if errors.As(err, &unsup) {
				return
			}
			rt.Fatalf("encode polly from %s: %v", src.codec, err)
		}

		if errs := docrules.Check(docrules.Request{
			Endpoint: docrules.AmazonPollySpeech,
			Body:     gjson.ParseBytes(outWire.Bytes()),
		}); len(errs) > 0 {
			rt.Fatalf("src=%s violated Polly docrules: %v\nbody=%s", src.codec, errs, outWire.Bytes())
		}

		reReq, _, err := pollyCodec.DecodeRequest(structure.Call{Model: pollyModel, Endpoint: docrules.AmazonPollySpeech, ClientCodec: "polly_speech"}, outWire)
		if err != nil {
			rt.Fatalf("decode polly: %v", err)
		}
		if reReq.Speech == nil || reReq.Speech.Text != text {
			rt.Fatalf("round-trip text = %+v, want %q", reReq.Speech, text)
		}
		if _, _, err := srcCodec.EncodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: "polly_speech"}, reReq); err != nil {
			rt.Fatalf("re-encode %s from polly: %v", src.codec, err)
		}
	})
}

func buildSpeechRequestWire(codec, text, voice string, rt *rapid.T) *structure.Wire {
	w := newTestWire()
	switch codec {
	case "openai_speech":
		rf := rapid.SampledFrom([]string{"mp3", "opus", "pcm", "wav", "flac", "aac"}).Draw(rt, "rf")
		w.Body, _ = json.Marshal(map[string]any{"model": "tts-1", "input": text, "voice": voice, "response_format": rf, "speed": 1.1})
	case "xai_speech":
		w.Body, _ = json.Marshal(map[string]any{"text": text, "voice_id": voice, "output_format": map[string]any{"codec": "mp3"}})
	case "elevenlabs_speech":
		w.PathParams["voice_id"] = voice
		w.Query.Set("output_format", "mp3_44100_128")
		w.Body, _ = json.Marshal(map[string]any{"text": text, "language_code": "en"})
	case "minimax_speech":
		w.Body, _ = json.Marshal(map[string]any{"model": "speech-2.8-hd", "text": text, "voice_setting": map[string]any{"voice_id": voice}, "audio_setting": map[string]any{"format": "mp3"}})
	case "mistral_speech":
		w.Body, _ = json.Marshal(map[string]any{"model": "voxtral-mini-tts", "input": text, "voice_id": voice, "response_format": "mp3"})
	default:
		w.Body, _ = json.Marshal(map[string]any{
			"Text":         text,
			"VoiceId":      voice,
			"OutputFormat": rapid.SampledFrom([]string{"mp3", "ogg_opus", "pcm"}).Draw(rt, "pollyFmt"),
			"Engine":       "neural",
			"LexiconNames": []string{"lex1", "lex2", "lex3", "lex4", "lex5", "lex6"},
		})
	}
	return w
}

func TestOfficialPollyResponseAndRefusals(t *testing.T) {
	pollyCodec, err := pollyEngine.Codec("polly_speech")
	if err != nil {
		t.Fatal(err)
	}

	reqWire := newTestWire()
	reqWire.Body = []byte(`{"Text":"Hello AWS!","VoiceId":"Joanna","OutputFormat":"pcm","SampleRate":"16000","Engine":"neural"}`)

	rawPCM := []byte{0x01, 0x00, 0x02, 0x00, 0x03, 0x00, 0x04, 0x00}
	respWire := &structure.Wire{
		Binary: rawPCM,
		Header: http.Header{
			"Content-Type":             {"audio/pcm"},
			"X-Amzn-Requestcharacters": {"10"},
		},
	}
	decoded, _, err := pollyCodec.DecodeResponse(
		structure.Call{Endpoint: docrules.AmazonPollySpeech, Model: "neural", ClientCodec: "polly_speech", Request: reqWire},
		respWire,
	)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	reEncoded, _, err := pollyCodec.EncodeResponse(
		structure.Call{Endpoint: docrules.AmazonPollySpeech, Model: "neural", ClientCodec: "polly_speech", Request: reqWire},
		decoded,
	)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	if reEncoded.Header.Get("Content-Type") != "audio/pcm" {
		t.Fatalf("Content-Type = %q, want audio/pcm", reEncoded.Header.Get("Content-Type"))
	}
	if reEncoded.Header.Get("x-amzn-RequestCharacters") != "10" {
		t.Fatalf("x-amzn-RequestCharacters = %q, want 10", reEncoded.Header.Get("x-amzn-RequestCharacters"))
	}

	dgCodec, err := pollyEngine.Codec("deepgram_speech")
	if err != nil {
		t.Fatal(err)
	}
	dgWire := newTestWire()
	dgWire.Body = []byte(`{"text":"hello"}`)
	dgReq, _, err := dgCodec.DecodeRequest(structure.Call{Endpoint: "deepgram.audio.speech", ClientCodec: "deepgram_speech"}, dgWire)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = pollyCodec.EncodeRequest(structure.Call{Endpoint: docrules.AmazonPollySpeech, Model: "neural", ClientCodec: "deepgram_speech"}, dgReq)
	var unsup *structure.UnsupportedError
	if !errors.As(err, &unsup) || unsup.Field != "voice" {
		t.Fatalf("expected UnsupportedError(field=voice), got %v", err)
	}
}
