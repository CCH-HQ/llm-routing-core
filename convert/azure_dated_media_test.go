// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestAzureDatedSpeechRules(t *testing.T) {
	eng := convert.NewDefault()
	speech, err := eng.Codec("openai_speech")
	if err != nil {
		t.Fatal(err)
	}

	reqBody := []byte(`{"model":"tts-1","input":"hello","voice":"alloy","instructions":"speak calmly","stream_format":"audio"}`)
	creq, _, err := speech.DecodeRequest(structure.Call{
		Model: "tts-1", Endpoint: "openai.audio.speech", ClientCodec: "openai_speech",
	}, &structure.Wire{Body: reqBody})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	wire, warnings, err := speech.EncodeRequest(structure.Call{
		Model: "tts-deploy", WriteModel: false, Endpoint: "azure.audio.speech~dated", ClientCodec: "openai_speech",
	}, creq)
	if err != nil {
		t.Fatalf("EncodeRequest dated speech: %v", err)
	}
	doc := gjson.ParseBytes(wire.Body)
	if doc.Get("model").Exists() || doc.Get("instructions").Exists() || doc.Get("stream_format").Exists() {
		t.Fatalf("dated speech leaked undeclared fields: %s", wire.Body)
	}
	if len(warnings) == 0 {
		t.Fatalf("expected warning for dropped instructions")
	}

	sseBody := []byte(`{"model":"gpt-4o-mini-tts","input":"hello","voice":"alloy","stream_format":"sse"}`)
	sseReq, _, err := speech.DecodeRequest(structure.Call{
		Model: "gpt-4o-mini-tts", Endpoint: "openai.audio.speech", ClientCodec: "openai_speech",
	}, &structure.Wire{Body: sseBody})
	if err != nil {
		t.Fatalf("DecodeRequest sse: %v", err)
	}
	_, _, err = speech.EncodeRequest(structure.Call{
		Model: "tts-deploy", WriteModel: false, Endpoint: "azure.audio.speech~dated", ClientCodec: "openai_speech",
	}, sseReq)
	var u *structure.UnsupportedError
	if !errors.As(err, &u) || u.Field != "stream_format" {
		t.Fatalf("err = %v, want UnsupportedError on stream_format", err)
	}
}

func TestAzureDatedTranscriptionRules(t *testing.T) {
	eng := convert.NewDefault()
	tr, err := eng.Codec("openai_transcription")
	if err != nil {
		t.Fatal(err)
	}
	form := &structure.Form{}
	form.Add("model", "gpt-4o-transcribe")
	form.Add("include[]", "logprobs")
	form.Add("chunking_strategy", "auto")
	form.AddFile("file", structure.FormFile{Filename: "a.wav", MediaType: "audio/wav", Data: []byte("RIFFxxxxWAVE")})

	creq, _, err := tr.DecodeRequest(structure.Call{
		Model: "gpt-4o-transcribe", Endpoint: "openai.audio.transcribe", ClientCodec: "openai_transcription",
	}, &structure.Wire{Form: form, Header: http.Header{}})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	wire, warnings, err := tr.EncodeRequest(structure.Call{
		Model: "whisper-deploy", WriteModel: false, Endpoint: "azure.audio.transcribe~dated", ClientCodec: "openai_transcription",
	}, creq)
	if err != nil {
		t.Fatalf("EncodeRequest dated transcribe: %v", err)
	}
	if _, hasModel := wire.Form.Value("model"); hasModel {
		t.Fatalf("dated transcribe form leaked model")
	}
	if _, hasInc := wire.Form.Value("include[]"); hasInc {
		t.Fatalf("dated transcribe form leaked include[]")
	}
	if _, hasCS := wire.Form.Value("chunking_strategy"); hasCS {
		t.Fatalf("dated transcribe form leaked chunking_strategy")
	}
	if len(warnings) == 0 {
		t.Fatalf("expected warning for dropped include[]")
	}

	// Diarization must be rejected on dated transcription.
	_, _, err = tr.EncodeRequest(structure.Call{
		Model: "gpt-4o-transcribe-diarize", WriteModel: false, Endpoint: "azure.audio.transcribe~dated", ClientCodec: "openai_transcription",
	}, creq)
	var u *structure.UnsupportedError
	if !errors.As(err, &u) {
		t.Fatalf("err = %v, want UnsupportedError on diarize", err)
	}
}

func TestAzureDatedImageAndModelInferenceEmbeddingRules(t *testing.T) {
	eng := convert.NewDefault()
	img, err := eng.Codec("openai_image")
	if err != nil {
		t.Fatal(err)
	}
	genReq, _, err := img.DecodeRequest(structure.Call{
		Model: "gpt-image-1", Endpoint: "openai.image.generate", ClientCodec: "openai_image",
	}, &structure.Wire{Body: []byte(`{"model":"gpt-image-1","prompt":"a lighthouse","moderation":"low","output_format":"png"}`), Header: http.Header{"Content-Type": {"application/json"}}})
	if err != nil {
		t.Fatalf("DecodeRequest image: %v", err)
	}
	wire, _, err := img.EncodeRequest(structure.Call{
		Model: "img-deploy", WriteModel: false, Endpoint: "azure.image.generate~dated", ClientCodec: "openai_image",
	}, genReq)
	if err != nil {
		t.Fatalf("EncodeRequest dated image: %v", err)
	}
	doc := gjson.ParseBytes(wire.Body)
	if doc.Get("model").Exists() || doc.Get("moderation").Exists() || doc.Get("prompt").String() != "a lighthouse" {
		t.Fatalf("dated image body = %s", wire.Body)
	}

	webpReq, _, err := img.DecodeRequest(structure.Call{
		Model: "gpt-image-1", Endpoint: "openai.image.generate", ClientCodec: "openai_image",
	}, &structure.Wire{Body: []byte(`{"model":"gpt-image-1","prompt":"a lighthouse","output_format":"webp"}`), Header: http.Header{"Content-Type": {"application/json"}}})
	if err != nil {
		t.Fatalf("DecodeRequest webp: %v", err)
	}
	_, _, err = img.EncodeRequest(structure.Call{
		Model: "img-deploy", WriteModel: false, Endpoint: "azure.image.generate~dated", ClientCodec: "openai_image",
	}, webpReq)
	var u *structure.UnsupportedError
	if !errors.As(err, &u) || u.Field != "output_format" {
		t.Fatalf("err = %v, want UnsupportedError on output_format=webp", err)
	}

	// Model Inference embedding wraps single string input into string[] and writes response id.
	oaiEmb, err := eng.Codec("openai_embedding")
	if err != nil {
		t.Fatal(err)
	}
	miEmb, err := eng.Codec("azure_inference_embedding")
	if err != nil {
		t.Fatal(err)
	}
	embReq, _, err := oaiEmb.DecodeRequest(structure.Call{
		Model: "text-embedding-3-small", Endpoint: "openai.embedding.create", ClientCodec: "openai_embedding",
	}, &structure.Wire{Body: []byte(`{"model":"text-embedding-3-small","input":"single text"}`)})
	if err != nil {
		t.Fatalf("DecodeRequest openai embedding: %v", err)
	}
	miWire, _, err := miEmb.EncodeRequest(structure.Call{
		Model: "Cohere-embed-v3-english", WriteModel: true, Endpoint: "azure_inference.embedding.create", ClientCodec: "openai_embedding",
	}, embReq)
	if err != nil {
		t.Fatalf("EncodeRequest azure_inference embedding: %v", err)
	}
	if !gjson.GetBytes(miWire.Body, "input").IsArray() || gjson.GetBytes(miWire.Body, "input.0").String() != "single text" {
		t.Fatalf("expected array input in Model Inference embedding: %s", miWire.Body)
	}
}
