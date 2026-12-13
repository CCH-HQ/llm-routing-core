// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func roundTrip(t *testing.T, codecID, endpoint, model, body string, fields ...string) *structure.Wire {
	t.Helper()
	codec, err := convert.NewDefault().Codec(codecID)
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{Model: model, Endpoint: endpoint, ClientCodec: codecID}
	req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("canonical request invalid: %v", err)
	}
	w, _, err := codec.EncodeRequest(call, req)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	in, out := gjson.Parse(body), gjson.ParseBytes(w.Body)
	for _, f := range fields {
		if !sameJSON(in.Get(f).Raw, out.Get(f).Raw) {
			t.Fatalf("%s differs:\n in %s\nout %s", f, in.Get(f).Raw, out.Get(f).Raw)
		}
	}
	return w
}

func sameJSON(a, b string) bool {
	var x, y any
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		return false
	}
	xa, _ := json.Marshal(x)
	ya, _ := json.Marshal(y)
	return string(xa) == string(ya)
}

func TestEmbeddingRoundTrip(t *testing.T) {
	roundTrip(t, "openai_embedding", "openai.embedding.create", "text-embedding-3-small", `{"input":["a","b"]}`, "input")
	roundTrip(t, "google_embedding", "google.embedding.batch_create", "gemini-embedding-001",
		`{"requests":[{"model":"models/gemini-embedding-001","content":{"parts":[{"text":"a"}]},"embedContentConfig":{"taskType":"RETRIEVAL_QUERY"}},{"model":"models/gemini-embedding-001","content":{"parts":[{"text":"b"}]},"embedContentConfig":{"taskType":"RETRIEVAL_QUERY"}}]}`,
		"requests")
	roundTrip(t, "google_embedding", "google.embedding.create", "gemini-embedding-001",
		`{"model":"models/gemini-embedding-001","content":{"parts":[{"text":"a"}]},"embedContentConfig":{"outputDimensionality":256}}`, "content", "embedContentConfig", "model")
}

func TestGeminiEmbeddingLegacyParameters(t *testing.T) {
	w := roundTrip(t, "google_embedding", "google.embedding.batch_create", "gemini-embedding-001",
		`{"requests":[{"model":"models/gemini-embedding-001","content":{"role":"user","parts":[{"text":"a"}]},"taskType":"RETRIEVAL_QUERY","outputDimensionality":256}]}`)
	want := `{"requests":[{"model":"models/gemini-embedding-001","content":{"parts":[{"text":"a"}]},"embedContentConfig":{"taskType":"RETRIEVAL_QUERY","outputDimensionality":256}}]}`
	if !sameJSON(string(w.Body), want) {
		t.Fatalf("batch request:\n got %s\nwant %s", w.Body, want)
	}
}

func TestGeminiEmbeddingMediaSelection(t *testing.T) {
	const doc = `{"content":{"parts":[{"fileData":{"mimeType":"application/pdf","fileUri":"gs://bucket/book"},"documentMetadata":{"startPage":3,"endPage":7}},{"fileData":{"mimeType":"video/mp4","fileUri":"gs://bucket/clip"},"videoMetadata":{"startOffset":"1s","contentLayers":["FRAMES"]}},{"functionResponse":{"name":"lookup","response":{"found":true},"parts":[{"fileData":{"fileUri":"gs://bucket/results","mimeType":"application/pdf","displayName":"report"},"documentMetadata":{"startPage":2}}]}}]}}`
	for _, version := range []string{"", "~v1"} {
		roundTrip(t, "google_embedding", "google.embedding.create"+version, "gemini-embedding-2", doc, "content")
		roundTrip(t, "google_embedding", "google.embedding.batch_create"+version, "gemini-embedding-2", `{"requests":[`+doc+`,{"content":{"parts":[{"text":"index"}]}}]}`, "requests.0.content", "requests.1.content")
	}
	codec, err := convert.Default().Codec("google_embedding")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{Endpoint: "google.embedding.create", Model: "gemini-embedding-2", ClientCodec: "google_embedding"}
	req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(doc)})
	if err != nil {
		t.Fatal(err)
	}
	call.Endpoint = "google.embedding.create~vertex"
	if _, _, err := codec.EncodeRequest(call, req); err == nil {
		t.Fatal("sending unselected pages to Vertex must fail")
	}
}

func TestEmbeddingResponseAcrossFormats(t *testing.T) {
	e := convert.NewDefault()
	google, err := e.Codec("google_embedding")
	if err != nil {
		t.Fatal(err)
	}
	openai, err := e.Codec("openai_embedding")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{Model: "m", Endpoint: "google.embedding.batch_create"}
	resp, _, err := google.DecodeResponse(call, &structure.Wire{Body: []byte(`{"embeddings":[{"values":[0.1,0.2]},{"values":[0.3]}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	openaiCall := structure.Call{Model: "m", Endpoint: "openai.embedding.create"}
	w, _, err := openai.EncodeResponse(openaiCall, resp)
	if err != nil {
		t.Fatal(err)
	}
	if got := gjson.GetBytes(w.Body, "data.#.embedding").Raw; got != "[[0.1,0.2],[0.3]]" {
		t.Fatalf("openai data: %s", w.Body)
	}
	back, _, err := openai.DecodeResponse(openaiCall, &structure.Wire{Body: w.Body})
	if err != nil {
		t.Fatal(err)
	}
	gw, _, err := google.EncodeResponse(call, back)
	if err != nil {
		t.Fatal(err)
	}
	if got := gjson.GetBytes(gw.Body, "embeddings.#.values").Raw; got != "[[0.1,0.2],[0.3]]" {
		t.Fatalf("google embeddings: %s", gw.Body)
	}
}

func TestImageRoundTrip(t *testing.T) {
	roundTrip(t, "openai_image", "openai.image.generate", "dall-e-3",
		`{"prompt":"a cat","n":1,"size":"1024x1024","quality":"hd","style":"vivid","response_format":"url"}`,
		"prompt", "n", "size", "quality", "style", "response_format")
	roundTrip(t, "xai_image", "xai.image.generate", "grok-imagine-image",
		`{"prompt":"a cat","n":2,"response_format":"b64_json"}`,
		"prompt", "n", "response_format")
}

func TestImageEditMultipart(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_image")
	if err != nil {
		t.Fatal(err)
	}
	form := &structure.Form{}
	form.Add("prompt", "add a hat")
	form.AddFile("image[]", structure.FormFile{Filename: "a.png", MediaType: "image/png", Data: []byte("png-bytes")})
	form.AddFile("mask", structure.FormFile{Filename: "m.png", MediaType: "image/png", Data: []byte("mask-bytes")})
	form.Add("input_fidelity", "high")
	call := structure.Call{Model: "gpt-image-1", Endpoint: "openai.image.edit"}
	req, _, err := codec.DecodeRequest(call, &structure.Wire{Form: form})
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := codec.EncodeRequest(call, req)
	if err != nil {
		t.Fatal(err)
	}
	if w.Form == nil {
		t.Fatal("edits must encode as multipart")
	}
	if p, _ := w.Form.Value("prompt"); p != "add a hat" {
		t.Fatalf("prompt %q", p)
	}
	if imgs := w.Form.Files("image"); len(imgs) != 1 || string(imgs[0].Data) != "png-bytes" || imgs[0].Filename != "a.png" {
		t.Fatalf("image files %+v", imgs)
	}
	if m := w.Form.Files("mask"); len(m) != 1 || string(m[0].Data) != "mask-bytes" {
		t.Fatalf("mask %+v", m)
	}
	if v, _ := w.Form.Value("input_fidelity"); v != "high" {
		t.Fatalf("input_fidelity %q", v)
	}
}

func TestImageEditJSON(t *testing.T) {
	const body = `{"prompt":"add a hat","images":[{"image_url":"https://example.com/a.png"},{"file_id":"file-abc123"}],"mask":{"file_id":"file-mask123"},"size":"1024x1024","quality":"high","n":2,"input_fidelity":"high"}`
	w := roundTrip(t, "openai_image", "openai.image.edit", "gpt-image-1", body,
		"prompt", "images", "mask", "size", "quality", "n", "input_fidelity")
	if w.Form != nil {
		t.Fatal("an edit whose references carry no bytes must encode as JSON")
	}

	codec, err := convert.NewDefault().Codec("openai_image")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{Model: "gpt-image-1", Endpoint: "openai.image.edit", ClientCodec: "openai_image"}
	png := []byte("\x89PNG\r\n\x1a\npng-bytes")
	inline := `{"prompt":"add a hat","images":[{"image_url":"data:image/png;base64,` + base64.StdEncoding.EncodeToString(png) + `"}]}`
	req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(inline)})
	if err != nil {
		t.Fatal(err)
	}
	encoded, _, err := codec.EncodeRequest(call, req)
	if err != nil {
		t.Fatal(err)
	}
	if encoded.Form == nil {
		t.Fatal("an edit whose references are inline must encode as a multipart upload")
	}
	if imgs := encoded.Form.Files("image"); len(imgs) != 1 || string(imgs[0].Data) != string(png) || imgs[0].MediaType != "image/png" {
		t.Fatalf("image files %+v, want the decoded data URL", imgs)
	}

	for _, bad := range []string{
		`{"prompt":"p","images":[{"image_url":"https://example.com/a.png","file_id":"file-abc123"}]}`,
		`{"prompt":"p","images":[{"image_url":"https://example.com/a.png"}],"mask":{"image_url":"https://example.com/m.png","file_id":"file-mask123"}}`,
		`{"prompt":"p","images":[{}]}`,
		`{"prompt":"p","images":[42]}`,
	} {
		if _, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(bad)}); err == nil {
			t.Fatalf("%s: decode succeeded, want an error", bad)
		}
	}
}

func TestImageEditStreamingFollowsTheBodyKind(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_image")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{Model: "gpt-image-1", Endpoint: "openai.image.edit", ClientCodec: "openai_image", Streaming: true}

	form := &structure.Form{}
	form.Add("prompt", "add a hat")
	form.AddFile("image", structure.FormFile{Filename: "a.png", MediaType: "image/png", Data: []byte("png-bytes")})
	req, _, err := codec.DecodeRequest(call, &structure.Wire{Form: form})
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := codec.EncodeRequest(call, req)
	if err != nil {
		t.Fatal(err)
	}
	if w.Form == nil || len(w.Body) != 0 {
		t.Fatalf("multipart edit encoded as form=%v body=%s, want a form only", w.Form != nil, w.Body)
	}
	if values := w.Form.Values("stream"); len(values) != 1 || values[0] != "true" {
		t.Fatalf("form stream fields = %v, want one \"true\"", values)
	}

	req, _, err = codec.DecodeRequest(call, &structure.Wire{Body: []byte(`{"prompt":"add a hat","images":[{"image_url":"https://example.com/a.png"}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	if w, _, err = codec.EncodeRequest(call, req); err != nil {
		t.Fatal(err)
	}
	if w.Form != nil || gjson.GetBytes(w.Body, "stream").Type != gjson.True {
		t.Fatalf("json edit encoded as form=%v body=%s, want a JSON body with stream true", w.Form != nil, w.Body)
	}
}

func TestSpeechRoundTrip(t *testing.T) {
	roundTrip(t, "openai_speech", "openai.audio.speech", "gpt-4o-mini-tts",
		`{"input":"hello","voice":"coral","response_format":"wav","speed":1.25,"instructions":"cheerful"}`,
		"input", "voice", "response_format", "speed", "instructions")
	roundTrip(t, "xai_speech", "xai.audio.speech", "grok-tts",
		`{"text":"hello","voice_id":"ara","language":"en","output_format":{"codec":"mp3","sample_rate":24000,"bit_rate":128000}}`,
		"text", "voice_id", "language", "output_format")
}

func TestTranscriptionRoundTrip(t *testing.T) {
	for _, tc := range []struct{ codec, model string }{{"openai_transcription", "gpt-4o-transcribe"}, {"xai_transcription", "grok-stt"}} {
		codec, err := convert.NewDefault().Codec(tc.codec)
		if err != nil {
			t.Fatal(err)
		}
		form := &structure.Form{}
		form.Add("language", "en")
		form.AddFile("file", structure.FormFile{Filename: "clip.mp3", Data: []byte("mp3-bytes")})
		call := structure.Call{Model: tc.model}
		req, _, err := codec.DecodeRequest(call, &structure.Wire{Form: form})
		if err != nil {
			t.Fatal(err)
		}
		if req.Transcription.MediaType != "audio/mpeg" {
			t.Fatalf("%s mediaType %q", tc.codec, req.Transcription.MediaType)
		}
		w, _, err := codec.EncodeRequest(call, req)
		if err != nil {
			t.Fatal(err)
		}
		files := w.Form.Files("file")
		if len(files) != 1 || string(files[0].Data) != "mp3-bytes" || files[0].Filename != "audio.mp3" {
			t.Fatalf("%s file %+v", tc.codec, files)
		}
		if l, _ := w.Form.Value("language"); l != "en" {
			t.Fatalf("%s language %q", tc.codec, l)
		}
		if last := w.Form.Fields[len(w.Form.Fields)-1]; tc.codec == "xai_transcription" && last.File == nil {
			t.Fatal("xAI requires file to be the last multipart field")
		}
	}
}

func TestVideoRoundTrip(t *testing.T) {
	roundTrip(t, "google_video", "google.video.generate", "veo-3.0-generate-001",
		`{"instances":[{"prompt":"a wave","image":{"bytesBase64Encoded":"AAAA","mimeType":"image/png"}}],"parameters":{"sampleCount":1,"aspectRatio":"16:9","resolution":"1080p","durationSeconds":8,"negativePrompt":"rain"}}`,
		"instances", "parameters")
	roundTrip(t, "xai_video", "xai.video.generate", "grok-imagine-video",
		`{"prompt":"a wave","duration":6,"aspect_ratio":"16:9","resolution":"720p","image":{"url":"https://example.com/a.png"}}`,
		"prompt", "duration", "aspect_ratio", "resolution", "image")
	roundTrip(t, "openai_video", "openai.video.generate", "sora-2", `{"prompt":"a wave","size":"1280x720","seconds":"8"}`, "prompt", "size", "seconds")
}

func TestCountTokensRoundTrip(t *testing.T) {
	roundTrip(t, "anthropic_count_tokens", "anthropic.token_count.create", "claude-sonnet-4-5",
		`{"system":[{"type":"text","text":"s"}],"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}],"tools":[{"name":"f","input_schema":{"type":"object"}}]}`,
		"system", "messages", "tools")
	roundTrip(t, "google_count_tokens", "google.token_count.create", "gemini-2.5-pro",
		`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, "contents")
	w := roundTrip(t, "google_count_tokens", "google.token_count.create", "gemini-2.5-pro",
		`{"generateContentRequest":{"model":"models/gemini-2.5-pro","systemInstruction":{"parts":[{"text":"s"}]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}}`,
		"generateContentRequest")
	if gjson.GetBytes(w.Body, "contents").Exists() {
		t.Fatalf("system instructions need generateContentRequest: %s", w.Body)
	}
}
