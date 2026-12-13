// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	catalog "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var addressRequestVariants = map[string][]string{
	"xai_transcription":        {"url"},
	"elevenlabs_transcription": {"source_url", "cloud_storage_url"},
	"deepgram_transcription":   {"url"},
	"mistral_transcription":    {"file_url"},
	"volcspeech_transcription": {"audio.url"},
	"dashscope_transcription":  {"input.file_urls"},
	"assemblyai_transcription": {"audio_url"},
}

func formWire(fields ...string) *structure.Wire {
	form := &structure.Form{}
	for i := 0; i+1 < len(fields); i += 2 {
		form.Add(fields[i], fields[i+1])
	}
	return &structure.Wire{Form: form, Header: http.Header{}, Query: url.Values{}, PathParams: map[string]string{}}
}

func addressRequestWire(codec, field, address string) *structure.Wire {
	switch codec {
	case "xai_transcription", "elevenlabs_transcription", "mistral_transcription":
		return formWire(field, address)
	case "deepgram_transcription":
		w := pbtWire(sttJSON(map[string]any{"url": address}))
		w.Header.Set("Content-Type", "application/json")
		return w
	case "volcspeech_transcription":
		return pbtWire(sttJSON(map[string]any{"user": map[string]any{"uid": "u1"}, "audio": map[string]any{"url": address, "format": "wav"}, "request": map[string]any{"model_name": "bigmodel"}}))
	case "dashscope_transcription":
		return pbtWire(sttJSON(map[string]any{"model": "paraformer-v2", "input": map[string]any{"file_urls": []string{address}}}))
	default:
		return pbtWire(sttJSON(map[string]any{"audio_url": address}))
	}
}

func sttJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func upstreamAudio(codec string, w *structure.Wire) (address string, bytes int) {
	body := gjson.ParseBytes(w.Body)
	switch codec {
	case "openai_transcription":
		for _, f := range formFiles(w) {
			bytes += len(f.Data)
		}
	case "xai_transcription":
		address, _ = w.Form.Value("url")
		bytes = len(formFiles(w))
	case "elevenlabs_transcription":
		address, _ = w.Form.Value("source_url")
		bytes = len(formFiles(w))
	case "mistral_transcription":
		address, _ = w.Form.Value("file_url")
		bytes = len(formFiles(w))
	case "deepgram_transcription":
		address, bytes = body.Get("url").String(), len(w.Binary)
	case "volcspeech_transcription":
		address, bytes = body.Get("audio.url").String(), len(body.Get("audio.data").String())
	case "dashscope_transcription":
		if urls := body.Get("input.file_urls").Array(); len(urls) == 1 {
			address = urls[0].String()
		}
	case "assemblyai_transcription":
		address = body.Get("audio_url").String()
	}
	return address, bytes
}

func formFiles(w *structure.Wire) []structure.FormFile {
	if w.Form == nil {
		return nil
	}
	return w.Form.Files("file")
}

func drawAudioAddress(rt *rapid.T) string {
	name := rapid.SampledFrom([]string{"teapot", "lamp", "book"}).Draw(rt, "name")
	ext := rapid.SampledFrom([]string{"wav", "mp3", "ogg", "m4a", "flac"}).Draw(rt, "ext")
	address := fmt.Sprintf("https://media.example.com/shelf-%d/%s.%s", rapid.IntRange(1, 99).Draw(rt, "shelf"), name, ext)
	if rapid.Bool().Draw(rt, "signed") {
		address += fmt.Sprintf("?sig=%d", rapid.IntRange(1000, 9999).Draw(rt, "sig"))
	}
	return address
}

func TestPropertyAudioTranscriptionAddressOnly(t *testing.T) {
	var inbound []pbtTranscriptionSpec
	for _, spec := range pbtTranscriptionSpecs {
		if _, ok := addressRequestVariants[spec.codec]; ok {
			inbound = append(inbound, spec)
		}
	}
	rapid.Check(t, func(rt *rapid.T) {
		in := rapid.SampledFrom(inbound).Draw(rt, "in")
		out := rapid.SampledFrom(pbtTranscriptionSpecs).Draw(rt, "out")
		field := rapid.SampledFrom(addressRequestVariants[in.codec]).Draw(rt, "field")
		address := drawAudioAddress(rt)
		req, _, err := pbtCodec(rt, in.codec).DecodeRequest(structure.Call{Model: in.model, Endpoint: in.endpoint, ClientCodec: in.codec}, addressRequestWire(in.codec, field, address))
		if err != nil {
			rt.Fatalf("decode the %s request that gives %s: %v", in.endpoint, field, err)
		}
		tr := req.Transcription
		if tr.Audio != "" || tr.Ext == nil || tr.Ext.TranscriptionOptions == nil || tr.Ext.TranscriptionOptions.AudioURL == nil || *tr.Ext.TranscriptionOptions.AudioURL != address {
			rt.Fatalf("%s %s: canonical audio=%q ext=%+v, want no audio and the address %s", in.endpoint, field, tr.Audio, tr.Ext, address)
		}
		wire, _, err := pbtCodec(rt, out.codec).EncodeRequest(structure.Call{Model: out.model, Endpoint: out.endpoint, ClientCodec: in.codec}, req)
		if out.codec == "openai_transcription" {
			var unsupported *structure.UnsupportedError
			if !errors.As(err, &unsupported) || unsupported.Field != "audio" {
				rt.Fatalf("%s -> %s: err = %v, want an UnsupportedError on audio", in.endpoint, out.endpoint, err)
			}
			return
		}
		if err != nil {
			rt.Fatalf("encode %s -> %s: %v", in.endpoint, out.endpoint, err)
		}
		got, bytes := upstreamAudio(out.codec, wire)
		if got != address || bytes != 0 {
			rt.Fatalf("%s -> %s: upstream address %q with %d audio bytes, want %q and none; body %s form %+v", in.endpoint, out.endpoint, got, bytes, address, wire.Body, wire.Form)
		}
		if out.codec == "deepgram_transcription" && wire.Header.Get("Content-Type") != "application/json" {
			rt.Fatalf("deepgram address request has Content-Type %q", wire.Header.Get("Content-Type"))
		}
	})
}

func TestPropertyAudioTranscriptionNeedsAudioOrAddress(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		out := rapid.SampledFrom(pbtTranscriptionSpecs).Draw(rt, "out")
		req, _, err := pbtCodec(rt, "assemblyai_transcription").DecodeRequest(structure.Call{Endpoint: "assemblyai.audio.transcribe"}, addressRequestWire("assemblyai_transcription", "audio_url", drawAudioAddress(rt)))
		if err != nil {
			rt.Fatal(err)
		}
		req.Transcription.Ext.TranscriptionOptions.AudioURL = nil
		if wire, _, err := pbtCodec(rt, out.codec).EncodeRequest(structure.Call{Model: out.model, Endpoint: out.endpoint, ClientCodec: "assemblyai_transcription"}, req); err == nil {
			rt.Fatalf("%s wrote a request with neither audio nor an address: body %s form %+v", out.endpoint, wire.Body, wire.Form)
		}
	})
}

func TestPropertyAudioTranscriptionAsyncClientRequests(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		address := drawAudioAddress(rt)
		diarize := rapid.Bool().Draw(rt, "diarize")
		callback := rapid.SampledFrom([]string{"", "https://client.example.com/hooks/teapot", "https://client.example.com/hooks/lamp?shelf=2"}).Draw(rt, "callback")
		speakers := rapid.IntRange(2, 6).Draw(rt, "speakers")
		term := rapid.SampledFrom([]string{"teapot", "reading lamp", "paperback"}).Draw(rt, "term")
		format := rapid.SampledFrom([]string{"wav", "mp3", "ogg"}).Draw(rt, "format")

		// AssemblyAI
		lang := rapid.SampledFrom([]string{"en", "en_us", "es", "zh"}).Draw(rt, "assemblyai_language")
		body := map[string]any{"audio_url": address, "language_code": lang, "speaker_labels": diarize, "prompt": "A catalogue of " + term + "s.", "keyterms_prompt": []string{term}, "speakers_expected": speakers}
		if callback != "" {
			body["webhook_url"] = callback
		}
		checkAsyncClientRequest(rt, sttSpec("assemblyai.audio.transcribe"), body, callback, "webhook_url", []string{"audio_url", "language_code", "prompt", "keyterms_prompt", "speakers_expected"}, map[string]any{"speaker_labels": diarize})

		// Paraformer
		hint := rapid.SampledFrom([]string{"zh", "en", "ja"}).Draw(rt, "hint")
		body = map[string]any{"model": "paraformer-v2", "input": map[string]any{"file_urls": []string{address}},
			"parameters": map[string]any{"language_hints": []string{hint}, "diarization_enabled": diarize, "speaker_count": speakers, "vocabulary_id": "vocab-" + term[:3], "channel_id": []int{0}}}
		checkAsyncClientRequest(rt, sttSpec("dashscope.audio.transcribe"), body, "", "", []string{"input.file_urls", "parameters.language_hints", "parameters.speaker_count", "parameters.vocabulary_id", "parameters.channel_id"}, map[string]any{"parameters.diarization_enabled": diarize})

		language := rapid.SampledFrom([]string{"zh-CN", "en-US", "ja-JP"}).Draw(rt, "volc_language")
		body = map[string]any{"user": map[string]any{"uid": "cchp"}, "audio": map[string]any{"url": address, "format": format, "language": language},
			"request": map[string]any{"model_name": "bigmodel", "enable_speaker_info": diarize, "enable_ddc": true}}
		if callback != "" {
			body["callback"] = callback
		}
		checkAsyncClientRequest(rt, sttSpec("volcspeech.audio.transcribe"), body, callback, "callback", []string{"audio.url", "audio.format", "audio.language", "request.model_name", "request.enable_ddc"}, map[string]any{"request.enable_speaker_info": diarize && language == "zh-CN"})
	})
}

func checkAsyncClientRequest(rt *rapid.T, spec pbtTranscriptionSpec, body map[string]any, callback, callbackField string, same []string, flags map[string]any) {
	raw := sttJSON(body)
	req, _, err := pbtCodec(rt, spec.codec).DecodeRequest(structure.Call{Model: spec.model, Endpoint: spec.endpoint, ClientCodec: spec.codec}, pbtWire(raw))
	if err != nil {
		rt.Fatalf("decode %s: %v (%s)", spec.endpoint, err, raw)
	}
	cb := req.Transcription.Ext.ClientCallback
	switch {
	case callback == "" && cb != nil:
		rt.Fatalf("%s: a callback %+v appeared from %s", spec.endpoint, cb, raw)
	case callback != "" && (cb == nil || cb.URL != callback || cb.WireField == nil || *cb.WireField != callbackField):
		rt.Fatalf("%s: ext.ClientCallback = %+v, want %s from %s", spec.endpoint, cb, callback, callbackField)
	}
	wire, _, err := pbtCodec(rt, spec.codec).EncodeRequest(structure.Call{Model: spec.model, Endpoint: spec.endpoint, ClientCodec: spec.codec}, req)
	if err != nil {
		rt.Fatalf("encode %s: %v", spec.endpoint, err)
	}
	in, out := gjson.ParseBytes(raw), gjson.ParseBytes(wire.Body)
	for _, p := range same {
		if in.Get(p).Raw != out.Get(p).Raw {
			rt.Fatalf("%s: %s = %s, want %s (upstream %s)", spec.endpoint, p, out.Get(p).Raw, in.Get(p).Raw, wire.Body)
		}
	}
	for p, want := range flags {
		if out.Get(p).Bool() != want.(bool) {
			rt.Fatalf("%s: %s = %s, want %v (upstream %s)", spec.endpoint, p, out.Get(p).Raw, want, wire.Body)
		}
	}
	if callbackField != "" && out.Get(callbackField).Exists() {
		rt.Fatalf("%s: the client's callback address was written to the upstream request: %s", spec.endpoint, wire.Body)
	}
}

func sttSpec(endpoint string) pbtTranscriptionSpec {
	for _, spec := range pbtTranscriptionSpecs {
		if spec.endpoint == endpoint {
			return spec
		}
	}
	panic("no transcription spec for " + endpoint)
}

func TestPropertyXAISTT(t *testing.T) {
	spec := sttSpec("xai.audio.transcribe")
	codec := func(rt *rapid.T) *convert.Codec { return pbtCodec(rt, spec.codec) }
	call := structure.Call{Model: spec.model, Endpoint: spec.endpoint, ClientCodec: spec.codec}
	rapid.Check(t, func(rt *rapid.T) {
		terms := rapid.SliceOfN(rapid.SampledFrom([]string{"teapot", "reading lamp", "paperback", "bookshelf"}), 0, 4).Draw(rt, "terms")
		language := rapid.SampledFrom([]string{"", "en", "fr"}).Draw(rt, "language")
		rateField := rapid.SampledFrom([]string{"sample_rate", "sample_rate_hertz"}).Draw(rt, "rate_field")
		form := &structure.Form{}
		bools := map[string]string{}
		for _, name := range []string{"format", "multichannel", "diarize", "filler_words"} {
			if v := rapid.SampledFrom([]string{"", "true", "false"}).Draw(rt, name); v != "" {
				bools[name] = v
				form.Add(name, v)
			}
		}
		if language != "" {
			form.Add("language", language)
		}
		form.Add("audio_format", "pcm")
		form.Add(rateField, "16000")
		form.Add("vad_threshold", "0.3")
		for _, term := range terms {
			form.Add("keyterm", term)
		}
		form.AddFile("file", structure.FormFile{Filename: "lamp.pcm", MediaType: "application/octet-stream", Data: []byte("pcm-samples")})
		req, _, err := codec(rt).DecodeRequest(call, &structure.Wire{Form: form, Header: http.Header{}, Query: url.Values{}, PathParams: map[string]string{}})
		if err != nil {
			rt.Fatalf("decode: %v", err)
		}
		wire, warnings, err := codec(rt).EncodeRequest(call, req)
		if err != nil {
			rt.Fatalf("encode: %v", err)
		}
		fields := wire.Form.Fields
		if last := fields[len(fields)-1]; last.Name != "file" || last.File == nil || len(wire.Form.Files("file")) != 1 {
			rt.Fatalf("file is not the single last part: %+v", fields)
		}
		if got := wire.Form.Values("keyterm"); !slices.Equal(got, terms) && (len(got) != 0 || len(terms) != 0) {
			rt.Fatalf("keyterm parts = %q, want %q", got, terms)
		}
		for name, want := range bools {
			got, ok := wire.Form.Value(name)
			if name == "format" && want == "true" && language == "" {
				if ok {
					rt.Fatalf("format=%s was sent without a language", got)
				}
				if !slices.Contains(warningFeatures(warnings), "format") {
					rt.Fatalf("dropping format left no warning: %+v", warnings)
				}
				continue
			}
			if !ok || got != want {
				rt.Fatalf("%s = %q (present %v), want the literal %q", name, got, ok, want)
			}
		}
		if got, _ := wire.Form.Value("sample_rate"); got != "16000" {
			rt.Fatalf("sample_rate = %q after a client wrote %s", got, rateField)
		}
		if got, _ := wire.Form.Value("vad_threshold"); got != "0.3" {
			rt.Fatalf("vad_threshold = %q", got)
		}

		n := rapid.IntRange(0, 5).Draw(rt, "words")
		diarized := rapid.Bool().Draw(rt, "diarized")
		words := make([]map[string]any, n)
		for i := range words {
			words[i] = map[string]any{"text": fmt.Sprintf("book%d", i), "start": float64(i), "end": float64(i) + 0.5}
			if diarized && rapid.Bool().Draw(rt, fmt.Sprintf("has_speaker_%d", i)) {
				words[i]["speaker"] = rapid.IntRange(0, 3).Draw(rt, fmt.Sprintf("speaker_%d", i))
			}
			if c := rapid.SampledFrom([]float64{0, 0.25, 0.9}).Draw(rt, fmt.Sprintf("confidence_%d", i)); c != 0 {
				words[i]["confidence"] = c
			}
		}
		upstream := map[string]any{"text": "a shelf of books", "language": "en", "duration": float64(n) + 1}
		if n > 0 {
			upstream["words"] = words
		}
		resp, _, err := codec(rt).DecodeResponse(call, pbtWire(sttJSON(upstream)))
		if err != nil {
			rt.Fatalf("decode response: %v", err)
		}
		back, _, err := codec(rt).EncodeResponse(call, resp)
		if err != nil {
			rt.Fatalf("encode response: %v", err)
		}
		out := gjson.ParseBytes(back.Body)
		if out.Get("language").Type != gjson.String || out.Get("duration").Type != gjson.Number || out.Get("text").String() != "a shelf of books" {
			rt.Fatalf("required text / language / duration missing: %s", back.Body)
		}
		if out.Get("words").Exists() != (n > 0) || len(out.Get("words").Array()) != n {
			rt.Fatalf("words must be omitted when empty and complete otherwise (%d words): %s", n, back.Body)
		}
		for i, w := range out.Get("words").Array() {
			want, has := words[i]["speaker"]
			if got := w.Get("speaker"); got.Exists() != has || (has && (got.Type != gjson.Number || got.Int() != int64(want.(int)))) {
				rt.Fatalf("word %d speaker = %s, want %v (present %v): %s", i, got.Raw, want, has, back.Body)
			}
			wantConfidence, hasConfidence := words[i]["confidence"]
			if got := w.Get("confidence"); got.Exists() != hasConfidence || (hasConfidence && got.Float() != wantConfidence.(float64)) {
				rt.Fatalf("word %d confidence = %s, want %v: %s", i, got.Raw, wantConfidence, back.Body)
			}
		}
	})

	empty, _, err := audioCodec(t, "openai_transcription").DecodeResponse(structure.Call{}, jsonWire(`{"text":""}`))
	require.NoError(t, err)
	w, _, err := audioCodec(t, spec.codec).EncodeResponse(call, empty)
	require.NoError(t, err)
	require.JSONEq(t, `{"text":"","language":"","duration":0}`, string(w.Body))
}

type sttLanguage struct{ iso1, iso3, name, region, volc string }

var sttLanguages = []sttLanguage{
	{"en", "eng", "english", "US", "en-US"}, {"es", "spa", "spanish", "MX", "es-MX"}, {"zh", "zho", "chinese", "CN", "zh-CN"},
	{"pt", "por", "portuguese", "BR", "pt-BR"}, {"fr", "fra", "french", "", "fr-FR"}, {"ja", "jpn", "japanese", "", "ja-JP"},
	{"de", "deu", "german", "", "de-DE"},
}

func languageRequest(rt *rapid.T, spec pbtTranscriptionSpec, l sttLanguage) (wire *structure.Wire, tag string, ok bool) {
	regional := l.iso1
	if l.region != "" {
		regional += "-" + l.region
	}
	file := structure.FormFile{Filename: "lamp.wav", MediaType: "audio/wav", Data: []byte("RIFF-lamp")}
	form := func(field, value string) *structure.Wire {
		w := formWire(field, value)
		w.Form.AddFile("file", file)
		return w
	}
	switch spec.codec {
	case "openai_transcription", "xai_transcription", "mistral_transcription":
		return form("language", l.iso1), l.iso1, true
	case "elevenlabs_transcription":

		return form("language_code", rapid.SampledFrom([]string{l.iso1, l.iso3}).Draw(rt, "elevenlabs_spelling")), l.iso1, true
	case "deepgram_transcription":

		value := rapid.SampledFrom([]string{l.iso1, regional}).Draw(rt, "deepgram_spelling")
		return &structure.Wire{Binary: file.Data, Header: http.Header{"Content-Type": {"audio/wav"}}, Query: url.Values{"language": {value}}, PathParams: map[string]string{}}, value, true
	case "volcspeech_transcription":

		audio := map[string]any{"format": "wav", "language": l.volc}
		if spec.asyncURL {
			audio["url"] = "https://media.example.com/lamp.wav"
		} else {
			audio["data"] = "UklGRi1sYW1w"
		}
		return pbtWire(sttJSON(map[string]any{"audio": audio, "request": map[string]any{"model_name": "bigmodel"}})), l.volc, true
	case "assemblyai_transcription":

		value, want := l.iso1, l.iso1
		if l.iso1 == "en" && rapid.Bool().Draw(rt, "assemblyai_regional") {
			value, want = "en_us", "en-US"
		}
		return pbtWire(sttJSON(map[string]any{"audio_url": "https://media.example.com/lamp.wav", "language_code": value})), want, true
	default:

		if !slices.Contains([]string{"zh", "en", "ja", "de", "fr"}, l.iso1) {
			return nil, "", false
		}
		return pbtWire(sttJSON(map[string]any{"model": "paraformer-v2", "input": map[string]any{"file_urls": []string{"https://media.example.com/lamp.wav"}}, "parameters": map[string]any{"language_hints": []string{l.iso1}}})), l.iso1, true
	}
}

func TestPropertyAudioTranscriptionRequestLanguage(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		in := rapid.SampledFrom(pbtTranscriptionSpecs).Draw(rt, "in")
		out := rapid.SampledFrom(pbtTranscriptionSpecs).Draw(rt, "out")
		l := rapid.SampledFrom(sttLanguages).Draw(rt, "language")
		wire, tag, ok := languageRequest(rt, in, l)
		if !ok {
			return
		}
		req, _, err := pbtCodec(rt, in.codec).DecodeRequest(structure.Call{Model: in.model, Endpoint: in.endpoint, ClientCodec: in.codec}, wire)
		if err != nil {
			rt.Fatalf("decode %s: %v", in.endpoint, err)
		}
		opts := req.Transcription.Ext.TranscriptionOptions
		if opts.Language == nil || *opts.Language != tag {
			rt.Fatalf("%s: canonical language = %v, want %s", in.endpoint, opts.Language, tag)
		}
		if req.Transcription.Audio == "" && out.codec == "openai_transcription" {
			return
		}
		if out.asyncURL && opts.AudioURL == nil {
			opts.AudioURL = structure.Ptr("https://store.example.com/staged/lamp.wav")
		}
		up, warnings, err := pbtCodec(rt, out.codec).EncodeRequest(structure.Call{Model: out.model, Endpoint: out.endpoint, ClientCodec: in.codec}, req)
		if err != nil {
			rt.Fatalf("encode %s -> %s: %v", in.endpoint, out.endpoint, err)
		}
		_, region, _ := strings.Cut(tag, "-")
		body := gjson.ParseBytes(up.Body)
		var got, want string
		keepsRegion := false
		switch out.codec {
		case "openai_transcription", "xai_transcription", "mistral_transcription":
			got, _ = up.Form.Value("language")
			want = l.iso1
		case "elevenlabs_transcription":
			got, _ = up.Form.Value("language_code")
			want = l.iso1
		case "deepgram_transcription":
			got, want, keepsRegion = up.Query.Get("language"), tag, true
		case "assemblyai_transcription":
			got, want = body.Get("language_code").String(), l.iso1
			if tag == "en-US" {
				want, keepsRegion = "en_us", true
			}
		case "volcspeech_transcription":
			got, want = body.Get("audio.language").String(), l.volc
			keepsRegion = strings.EqualFold(tag, l.volc)
		case "dashscope_transcription":
			got = body.Get("parameters.language_hints.0").String()
			if slices.Contains([]string{"zh", "en", "ja", "de", "fr"}, l.iso1) {
				want = l.iso1
			}
			if int(body.Get("parameters.language_hints.#").Int()) > 1 {
				rt.Fatalf("more than one language hint: %s", up.Body)
			}
		}
		if got != want {
			rt.Fatalf("%s (%s) -> %s: upstream language %q, want %q; body %s form %+v query %v", in.endpoint, tag, out.endpoint, got, want, up.Body, up.Form, up.Query)
		}
		if (region != "" && !keepsRegion || want == "") && !slices.Contains(warningFeatures(warnings), "language") {
			rt.Fatalf("%s (%s) -> %s wrote %q without a language warning: %+v", in.endpoint, tag, out.endpoint, got, warnings)
		}
	})
}

func TestPropertyAudioTranscriptionResultLanguage(t *testing.T) {
	sources := []string{"openai_transcription", "xai_transcription", "elevenlabs_transcription", "deepgram_transcription", "mistral_transcription", "assemblyai_transcription"}
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(sources).Draw(rt, "source")
		dst := rapid.SampledFrom(sources).Draw(rt, "client")
		l := rapid.SampledFrom(sttLanguages).Draw(rt, "language")
		lowerRegional := l.iso1
		if l.region != "" {
			lowerRegional += "-" + strings.ToLower(l.region)
		}
		var upstream map[string]any
		switch src {
		case "openai_transcription":
			upstream = map[string]any{"task": "transcribe", "language": l.name, "duration": 2.0, "text": "a lamp", "segments": []any{}}
		case "xai_transcription":
			upstream = map[string]any{"text": "a lamp", "language": rapid.SampledFrom([]string{l.iso1, lowerRegional}).Draw(rt, "xai_spelling"), "duration": 2.0}
		case "elevenlabs_transcription":
			upstream = map[string]any{"text": "a lamp", "language_code": l.iso3, "language_probability": 0.9, "words": []any{}}
		case "deepgram_transcription":
			upstream = map[string]any{"metadata": map[string]any{"duration": 2.0}, "results": map[string]any{"channels": []any{map[string]any{"detected_language": l.iso1, "alternatives": []any{map[string]any{"transcript": "a lamp", "words": []any{}}}}}}}
		case "mistral_transcription":
			upstream = map[string]any{"model": "voxtral", "text": "a lamp", "language": l.iso1, "segments": []any{}, "usage": map[string]any{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2}}
		default:
			code := l.iso1
			if l.iso1 == "en" {
				code = "en_us"
			}
			upstream = map[string]any{"id": "t1", "status": "completed", "text": "a lamp", "language_code": code, "audio_duration": 2, "words": []any{}}
		}
		resp, _, err := pbtCodec(rt, src).DecodeResponse(structure.Call{}, pbtWire(sttJSON(upstream)))
		if err != nil {
			rt.Fatalf("decode %s: %v", src, err)
		}
		if resp.Transcription.Language == nil || *resp.Transcription.Language != l.iso1 {
			rt.Fatalf("%s: canonical language = %v, want %s (upstream %s)", src, resp.Transcription.Language, l.iso1, sttJSON(upstream))
		}
		call := structure.Call{Model: "m"}
		if dst == "openai_transcription" {
			call.Request = formWire("response_format", "verbose_json")
		}
		back, _, err := pbtCodec(rt, dst).EncodeResponse(call, resp)
		if err != nil {
			rt.Fatalf("encode %s: %v", dst, err)
		}
		body := gjson.ParseBytes(back.Body)
		path, want := "language", l.iso1
		switch dst {
		case "openai_transcription":
			want = l.name
		case "elevenlabs_transcription":
			path, want = "language_code", l.iso3
		case "deepgram_transcription":
			path = "results.channels.0.detected_language"
		case "assemblyai_transcription":
			path = "language_code"
		}
		if got := body.Get(path).String(); got != want {
			rt.Fatalf("%s -> %s: %s = %q, want %q (%s)", src, dst, path, got, want, back.Body)
		}
	})
}

func TestPropertyOpenAITranscriptionRequestFields(t *testing.T) {
	spec := sttSpec("openai.audio.transcribe")
	rapid.Check(t, func(rt *rapid.T) {
		languages := rapid.SliceOfNDistinct(rapid.SampledFrom([]string{"en", "fr", "ja", "zh-cn"}), 1, 3, rapid.ID[string]).Draw(rt, "languages")
		keywords := rapid.SliceOfN(rapid.SampledFrom([]string{"teapot", "reading lamp", "paperback"}), 0, 3).Draw(rt, "keywords")
		speakers := rapid.SliceOfNDistinct(rapid.SampledFrom([]string{"librarian", "reader", "potter"}), 0, 3, rapid.ID[string]).Draw(rt, "speakers")
		chunking := rapid.SampledFrom([]string{"none", "auto", "brackets", "json"}).Draw(rt, "chunking")
		form := &structure.Form{}
		form.Add("model", "gpt-transcribe")
		for _, l := range languages {
			form.Add("languages[]", l)
		}
		for _, k := range keywords {
			form.Add("keywords[]", k)
		}
		var references []string
		for i, s := range speakers {
			form.Add("known_speaker_names[]", s)
			references = append(references, fmt.Sprintf("data:audio/wav;base64,UklGRg%d", i))
			form.Add("known_speaker_references[]", references[i])
		}
		switch chunking {
		case "auto":
			form.Add("chunking_strategy", "auto")
		case "brackets":
			form.Add("chunking_strategy[type]", "server_vad")
			form.Add("chunking_strategy[threshold]", "0.5")
			form.Add("chunking_strategy[prefix_padding_ms]", "300")
			form.Add("chunking_strategy[silence_duration_ms]", "200")
		case "json":
			form.Add("chunking_strategy", `{"type":"server_vad","threshold":0.5,"prefix_padding_ms":300,"silence_duration_ms":200}`)
		}
		audio := []byte("RIFF-book")
		form.AddFile("file", structure.FormFile{Filename: "book.wav", MediaType: "audio/wav", Data: audio})
		call := structure.Call{Model: "gpt-transcribe", Endpoint: spec.endpoint, ClientCodec: spec.codec}
		req, _, err := pbtCodec(rt, spec.codec).DecodeRequest(call, &structure.Wire{Form: form, Header: http.Header{}, Query: url.Values{}, PathParams: map[string]string{}})
		if err != nil {
			rt.Fatalf("decode: %v", err)
		}
		if len(languages) == 1 {
			want, _ := audioformat.RequestLanguage(languages[0])
			if got := req.Transcription.Ext.TranscriptionOptions.Language; got == nil || *got != want {
				rt.Fatalf("one entry in languages[] is the audio language: canonical language = %v, want %s", got, want)
			}
		}
		up, _, err := pbtCodec(rt, spec.codec).EncodeRequest(call, req)
		if err != nil {
			rt.Fatalf("encode: %v", err)
		}
		for field, want := range map[string][]string{"languages[]": languages, "keywords[]": keywords, "known_speaker_names[]": speakers, "known_speaker_references[]": references} {
			if got := up.Form.Values(field); !slices.Equal(got, want) && len(got)+len(want) > 0 {
				rt.Fatalf("%s = %q, want %q", field, got, want)
			}
		}
		if _, ok := up.Form.Value("language"); ok {
			rt.Fatalf("language was sent next to languages[]: %+v", up.Form.Fields)
		}
		if files := up.Form.Files("file"); len(files) != 1 || string(files[0].Data) != string(audio) {
			rt.Fatalf("file parts = %d", len(files))
		}
		if body, _, err := up.Form.Encode(); err != nil || len(body) == 0 {
			rt.Fatalf("multipart body: %d bytes, %v", len(body), err)
		}
		got, _ := up.Form.Value("chunking_strategy")
		switch chunking {
		case "none":
			if got != "" {
				rt.Fatalf("chunking_strategy appeared: %q", got)
			}
		case "auto":
			if got != "auto" {
				rt.Fatalf("chunking_strategy = %q, want auto", got)
			}
		default:
			cs := gjson.Parse(got)
			if cs.Get("type").String() != "server_vad" || cs.Get("threshold").Float() != 0.5 || cs.Get("prefix_padding_ms").Int() != 300 || cs.Get("silence_duration_ms").Int() != 200 {
				rt.Fatalf("chunking_strategy written as %s = %q", chunking, got)
			}
		}

		other, _, err := pbtCodec(rt, "mistral_transcription").DecodeRequest(structure.Call{Endpoint: "mistral.audio.transcribe"}, func() *structure.Wire {
			w := formWire("language", "fr")
			w.Form.AddFile("file", structure.FormFile{Filename: "book.wav", MediaType: "audio/wav", Data: audio})
			return w
		}())
		if err != nil {
			rt.Fatal(err)
		}
		model := rapid.SampledFrom([]string{"gpt-transcribe", "whisper-1", "gpt-4o-transcribe", "gpt-4o-transcribe-diarize"}).Draw(rt, "model")
		up, _, err = pbtCodec(rt, spec.codec).EncodeRequest(structure.Call{Model: model, Endpoint: spec.endpoint, ClientCodec: "mistral_transcription"}, other)
		if err != nil {
			rt.Fatal(err)
		}

		wantFormat := map[string]string{"whisper-1": "verbose_json", "gpt-4o-transcribe-diarize": "diarized_json"}[model]
		if got, _ := up.Form.Value("response_format"); got != wantFormat {
			rt.Fatalf("%s: response_format = %q, want %q", model, got, wantFormat)
		}
		if got, _ := up.Form.Value("chunking_strategy"); (got == "auto") != (model == "gpt-4o-transcribe-diarize") {
			rt.Fatalf("%s: chunking_strategy = %q", model, got)
		}
		single, hasSingle := up.Form.Value("language")
		plural := up.Form.Values("languages[]")
		if model == "gpt-transcribe" && (hasSingle || !slices.Equal(plural, []string{"fr"})) || model != "gpt-transcribe" && (single != "fr" || len(plural) != 0) {
			rt.Fatalf("%s: language=%q (present %v) languages[]=%q", model, single, hasSingle, plural)
		}
	})
}

func TestPropertyOpenAITranscriptionShape(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		usageKind := rapid.SampledFrom([]string{"tokens", "duration", "none"}).Draw(rt, "usage")
		upstreamForm := rapid.SampledFrom([]string{"json", "diarized_json", "verbose_json"}).Draw(rt, "upstream_form")
		clientForm := rapid.SampledFrom([]string{"json", "diarized_json", "verbose_json"}).Draw(rt, "client_form")
		n := rapid.IntRange(1, 4).Draw(rt, "segments")
		duration := float64(n) + 0.25
		upstream := map[string]any{"text": "tea is poured"}
		switch usageKind {
		case "tokens":
			in, out := rapid.IntRange(1, 500).Draw(rt, "input_tokens"), rapid.IntRange(1, 500).Draw(rt, "output_tokens")
			upstream["usage"] = map[string]any{"type": "tokens", "input_tokens": in, "input_token_details": map[string]any{"text_tokens": 1, "audio_tokens": in - 1}, "output_tokens": out, "total_tokens": in + out}
		case "duration":
			upstream["usage"] = map[string]any{"type": "duration", "seconds": n + 1}
		}
		var segments []map[string]any
		for i := 0; i < n; i++ {
			segments = append(segments, map[string]any{"type": "transcript.text.segment", "id": fmt.Sprintf("seg_%03d", i), "start": float64(i), "end": float64(i) + 1, "text": fmt.Sprintf("cup %d", i), "speaker": string(rune('A' + i%2))})
		}
		switch upstreamForm {
		case "json":
			upstream["logprobs"] = []any{map[string]any{"token": "tea", "logprob": -0.25, "bytes": []int{116, 101, 97}}}
			upstream["languages"] = []any{map[string]any{"code": "en"}}
		case "diarized_json":
			upstream["task"], upstream["duration"], upstream["segments"] = "transcribe", duration, segments
		case "verbose_json":
			upstream["task"], upstream["language"], upstream["duration"] = "transcribe", "english", duration
			for _, s := range segments {
				delete(s, "speaker")
			}
			upstream["segments"] = segments
		}
		raw := gjson.ParseBytes(sttJSON(upstream))
		resp, _, err := pbtCodec(rt, "openai_transcription").DecodeResponse(structure.Call{}, pbtWire([]byte(raw.Raw)))
		if err != nil {
			rt.Fatalf("decode: %v", err)
		}

		if got := gjson.ParseBytes(resp.Transcription.Usage); usageKind != "none" && (got.Get("type").String() != usageKind || got.Raw != raw.Get("usage").Raw) {
			rt.Fatalf("canonical usage = %s, want %s", resp.Transcription.Usage, raw.Get("usage").Raw)
		}
		if upstreamForm == "json" && (resp.Transcription.Language == nil || *resp.Transcription.Language != "en") {
			rt.Fatalf("languages[0].code was not read as the language: %v", resp.Transcription.Language)
		}
		back, _, err := pbtCodec(rt, "openai_transcription").EncodeResponse(structure.Call{Request: formWire("response_format", clientForm)}, resp)
		if err != nil {
			rt.Fatalf("encode: %v", err)
		}
		out := gjson.ParseBytes(back.Body)
		usage := out.Get("usage")
		switch {
		case usage.Get("type").String() == "tokens":
			for _, k := range []string{"input_tokens", "output_tokens", "total_tokens"} {
				if usage.Get(k).Type != gjson.Number {
					rt.Fatalf("token usage without %s: %s", k, back.Body)
				}
			}
		case usage.Get("type").String() == "duration":
			if usage.Get("seconds").Type != gjson.Number {
				rt.Fatalf("duration usage without seconds: %s", back.Body)
			}
		case usage.Exists():
			rt.Fatalf("usage is neither variant: %s", back.Body)
		}
		wantDuration := upstreamForm != "json"
		switch {
		case clientForm == "verbose_json":
			if usage.Exists() && usage.Get("type").String() != "duration" {
				rt.Fatalf("verbose_json usage must be the duration variant: %s", back.Body)
			}
			if usageKind == "duration" && usage.Raw != raw.Get("usage").Raw {
				rt.Fatalf("verbose_json usage = %s, want the upstream's %s", usage.Raw, raw.Get("usage").Raw)
			}
		case usageKind != "none":
			if usage.Raw != raw.Get("usage").Raw {
				rt.Fatalf("%s usage = %s, want the upstream's %s", clientForm, usage.Raw, raw.Get("usage").Raw)
			}
		case wantDuration:
			if usage.Get("type").String() != "duration" || usage.Get("seconds").Float() != duration {
				rt.Fatalf("%s usage = %s, want the duration %v", clientForm, usage.Raw, duration)
			}
		}
		if clientForm == "diarized_json" {
			if upstreamForm == "diarized_json" && len(out.Get("segments").Array()) != n {
				rt.Fatalf("diarized segments = %s", out.Get("segments").Raw)
			}
			for _, s := range out.Get("segments").Array() {
				if s.Get("type").String() != "transcript.text.segment" || s.Get("id").Type != gjson.String || s.Get("start").Type != gjson.Number || s.Get("end").Type != gjson.Number || s.Get("text").Type != gjson.String || s.Get("speaker").Type != gjson.String {
					rt.Fatalf("diarized segment misses a required field: %s", s.Raw)
				}
			}
		}
		if clientForm == "json" && upstreamForm == "json" && (out.Get("logprobs").Raw != raw.Get("logprobs").Raw || out.Get("languages").Raw != raw.Get("languages").Raw) {
			rt.Fatalf("json logprobs / languages = %s / %s, want the upstream's: %s", out.Get("logprobs").Raw, out.Get("languages").Raw, back.Body)
		}
	})
}

func openAIRequest(rt *rapid.T, mediaType, filename string, fields ...string) *composite.Request {
	w := formWire(fields...)
	w.Form.AddFile("file", structure.FormFile{Filename: filename, MediaType: mediaType, Data: []byte("audio-of-a-teapot")})
	req, _, err := pbtCodec(rt, "openai_transcription").DecodeRequest(structure.Call{Model: "whisper-1", Endpoint: "openai.audio.transcribe", ClientCodec: "openai_transcription"}, w)
	if err != nil {
		rt.Fatalf("decode the OpenAI request: %v", err)
	}
	return req
}

func encodeFor(rt *rapid.T, endpoint, client string, req *composite.Request) (*structure.Wire, []structure.Warning) {
	spec := sttSpec(endpoint)
	if req.Transcription.Ext == nil {
		req.Transcription.Ext = &composite.RequestExt{}
	}
	if req.Transcription.Ext.TranscriptionOptions == nil {
		req.Transcription.Ext.TranscriptionOptions = &ext.TranscriptionOptions{}
	}
	if spec.asyncURL && req.Transcription.Ext.TranscriptionOptions.AudioURL == nil {
		req.Transcription.Ext.TranscriptionOptions.AudioURL = structure.Ptr("https://store.example.com/staged/teapot.wav")
	}
	w, warnings, err := pbtCodec(rt, spec.codec).EncodeRequest(structure.Call{Model: spec.model, Endpoint: endpoint, ClientCodec: client}, req)
	if err != nil {
		rt.Fatalf("encode for %s: %v", endpoint, err)
	}
	return w, warnings
}

func headerDefault(endpoint, name string) (string, bool) {
	ep := catalog.Endpoints[catalog.EndpointIndex[endpoint]]
	for _, p := range ep.Parameters {
		if p.In == catalog.ParameterInHeader && p.Name == name {
			return p.Default, p.HasDefault
		}
	}
	return "", false
}

func TestPropertyTranscriptionRequestPerVendor(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		diarize := rapid.Bool().Draw(rt, "diarize")
		granularities := rapid.SliceOfNDistinct(rapid.SampledFrom([]string{"word", "segment"}), 0, 2, rapid.ID[string]).Draw(rt, "granularities")
		prompt := rapid.SampledFrom([]string{"", "A catalogue of teapots and lamps."}).Draw(rt, "prompt")
		terms := rapid.SliceOfN(rapid.SampledFrom([]string{"teapot", "reading lamp", "paperback"}), 0, 3).Draw(rt, "terms")
		var fields []string
		if diarize {
			fields = append(fields, "response_format", "diarized_json")
		}
		for _, g := range granularities {
			fields = append(fields, "timestamp_granularities[]", g)
		}
		if prompt != "" {
			fields = append(fields, "prompt", prompt)
		}
		req := openAIRequest(rt, "audio/wav", "teapot.wav", fields...)

		mistral, warnings := encodeFor(rt, "mistral.audio.transcribe", "openai_transcription", req)
		got := mistral.Form.Values("timestamp_granularities")
		wantSegment := diarize || len(granularities) > 0
		if slices.Contains(got, "word") || wantSegment != slices.Equal(got, []string{"segment"}) || !wantSegment && len(got) != 0 {
			rt.Fatalf("mistral timestamp_granularities = %q (diarize %v, asked %q)", got, diarize, granularities)
		}
		if slices.Contains(granularities, "word") && !slices.Contains(warningFeatures(warnings), "timestampGranularities") {
			rt.Fatalf("word timestamps were replaced without a warning: %+v", warnings)
		}
		if v, _ := mistral.Form.Value("diarize"); (v == "true") != diarize {
			rt.Fatalf("mistral diarize = %q", v)
		}

		deepgram, _ := encodeFor(rt, "deepgram.audio.transcribe", "openai_transcription", req)
		if deepgram.Query.Has("diarize") || deepgram.Query.Has("diarize_model") != diarize || diarize && deepgram.Query.Get("diarize_model") != "latest" {
			rt.Fatalf("deepgram query = %v (diarize %v)", deepgram.Query, diarize)
		}

		paraformer, _ := encodeFor(rt, "dashscope.audio.transcribe", "openai_transcription", req)
		if n := gjson.GetBytes(paraformer.Body, "input.file_urls.#").Int(); n != 1 {
			rt.Fatalf("paraformer file_urls has %d entries: %s", n, paraformer.Body)
		}
		if v, ok := headerDefault("dashscope.audio.transcribe", "X-DashScope-Async"); !ok || v != "enable" {
			rt.Fatalf("the catalog default of X-DashScope-Async = %q (%v)", v, ok)
		}

		for _, endpoint := range []string{"xai.audio.transcribe", "elevenlabs.audio.transcribe", "deepgram.audio.transcribe", "mistral.audio.transcribe", "dashscope.audio.transcribe", "volcspeech.audio.transcribe~flash", "assemblyai.audio.transcribe"} {
			w, warnings := encodeFor(rt, endpoint, "openai_transcription", req)
			if endpoint == "assemblyai.audio.transcribe" {
				if gjson.GetBytes(w.Body, "prompt").String() != prompt {
					rt.Fatalf("assemblyai prompt = %s", w.Body)
				}
				continue
			}
			carried := strings.Contains(string(w.Body), "catalogue") || strings.Contains(w.Query.Encode(), "catalogue")
			if w.Form != nil {
				for _, f := range w.Form.Fields {
					carried = carried || strings.Contains(f.Value, "catalogue")
				}
			}
			if carried || (prompt != "") != slices.Contains(warningFeatures(warnings), "prompt") {
				rt.Fatalf("%s: prompt carried=%v warnings=%+v", endpoint, carried, warnings)
			}
		}

		translate := openAIRequest(rt, "audio/wav", "teapot.wav")
		translate.Transcription.Ext = &composite.RequestExt{TranscriptionOptions: translationOptions()}
		translate.Transcription.Ext.TranscriptionOptions.AudioURL = structure.Ptr("https://store.example.com/staged/teapot.wav")
		for _, spec := range pbtTranscriptionSpecs {
			_, _, err := pbtCodec(rt, spec.codec).EncodeRequest(structure.Call{Model: spec.model, Endpoint: spec.endpoint, ClientCodec: "openai_transcription"}, translate)
			var unsupported *structure.UnsupportedError
			if !errors.As(err, &unsupported) || unsupported.Field != "task" {
				rt.Fatalf("%s sent a translation request: %v", spec.endpoint, err)
			}
		}

		query := url.Values{"keyterm": terms}
		version := rapid.SampledFrom([]string{"", "diarize", "v1", "latest"}).Draw(rt, "deepgram_diarize")
		switch version {
		case "":
		case "diarize":
			query.Set("diarize", "true")
		default:
			query.Set("diarize_model", version)
		}
		dgReq, _, err := pbtCodec(rt, "deepgram_transcription").DecodeRequest(structure.Call{Endpoint: "deepgram.audio.transcribe"}, &structure.Wire{Binary: []byte("audio"), Header: http.Header{"Content-Type": {"audio/wav"}}, Query: query, PathParams: map[string]string{}})
		if err != nil {
			rt.Fatal(err)
		}
		dg, _ := encodeFor(rt, "deepgram.audio.transcribe", "deepgram_transcription", dgReq)
		wantModel := map[string]string{"": "", "diarize": "latest", "v1": "v1", "latest": "latest"}[version]
		if !slices.Equal(dg.Query["keyterm"], terms) && len(terms) > 0 || dg.Query.Has("diarize") || dg.Query.Get("diarize_model") != wantModel {
			rt.Fatalf("deepgram -> deepgram query = %v, want keyterm %q and diarize_model %q", dg.Query, terms, wantModel)
		}
		if version != "" {
			toMistral, _ := encodeFor(rt, "mistral.audio.transcribe", "deepgram_transcription", dgReq)
			if v, _ := toMistral.Form.Value("diarize"); v != "true" {
				rt.Fatalf("a Deepgram request with %s is a diarization request: %+v", version, toMistral.Form.Fields)
			}
		}
		miForm := formWire()
		for _, term := range terms {
			miForm.Form.Add("context_bias", term)
		}
		miForm.Form.AddFile("file", structure.FormFile{Filename: "teapot.wav", MediaType: "audio/wav", Data: []byte("audio")})
		miReq, _, err := pbtCodec(rt, "mistral_transcription").DecodeRequest(structure.Call{Endpoint: "mistral.audio.transcribe"}, miForm)
		if err != nil {
			rt.Fatal(err)
		}
		mi, _ := encodeFor(rt, "mistral.audio.transcribe", "mistral_transcription", miReq)
		if !slices.Equal(mi.Form.Values("context_bias"), terms) && len(terms) > 0 {
			rt.Fatalf("mistral context_bias = %q, want %q", mi.Form.Values("context_bias"), terms)
		}

		numbers := rapid.SampledFrom([]string{"digits", "words"}).Draw(rt, "numbers_format")
		secondary := rapid.SliceOfNDistinct(rapid.SampledFrom([]string{"fr", "de", "spa"}), 1, 3, rapid.ID[string]).Draw(rt, "secondary")
		elForm := formWire("numbers_format", numbers)
		for _, code := range secondary {
			elForm.Form.Add("secondary_language_codes", code)
		}
		elForm.Form.AddFile("file", structure.FormFile{Filename: "teapot.wav", MediaType: "audio/wav", Data: []byte("audio")})
		elReq, _, err := pbtCodec(rt, "elevenlabs_transcription").DecodeRequest(structure.Call{Endpoint: "elevenlabs.audio.transcribe"}, elForm)
		if err != nil {
			rt.Fatal(err)
		}
		el, _ := encodeFor(rt, "elevenlabs.audio.transcribe", "elevenlabs_transcription", elReq)
		if v, _ := el.Form.Value("numbers_format"); v != numbers || !slices.Equal(el.Form.Values("secondary_language_codes"), secondary) {
			rt.Fatalf("elevenlabs numbers_format=%q secondary_language_codes=%q", v, el.Form.Values("secondary_language_codes"))
		}
	})
}

var (
	mistralVoxtral2Models     = []string{"voxtral-mini-2602", "voxtral-small-2507"}
	mistralVoxtral3Models     = []string{"voxtral-mini-transcribe-3-0", "voxtral-mini-transcribe-3", "voxtral-mini-transcribe-latest", "voxtral-small-transcribe-latest", "voxtral-small-transcribe-3"}
	mistralUnclassifiedModels = []string{"voxtral-mini-transcribe", "voxtral-mini-latest"}
)

func TestPropertyMistralWordTimestampsByModel(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		group := rapid.SampledFrom([]string{"voxtral2", "voxtral3", "unclassified"}).Draw(rt, "group")
		models := map[string][]string{"voxtral2": mistralVoxtral2Models, "voxtral3": mistralVoxtral3Models, "unclassified": mistralUnclassifiedModels}[group]
		model := rapid.SampledFrom(models).Draw(rt, "model")
		diarize := rapid.Bool().Draw(rt, "diarize")
		asked := rapid.SliceOfNDistinct(rapid.SampledFrom([]string{"word", "segment"}), 0, 2, rapid.ID[string]).Draw(rt, "granularities")
		var fields []string
		if diarize {
			fields = append(fields, "response_format", "diarized_json")
		}
		for _, g := range asked {
			fields = append(fields, "timestamp_granularities[]", g)
		}
		req := openAIRequest(rt, "audio/wav", "teapot.wav", fields...)
		w, warnings, err := pbtCodec(rt, "mistral_transcription").EncodeRequest(structure.Call{Model: model, Endpoint: "mistral.audio.transcribe", ClientCodec: "openai_transcription"}, req)
		if err != nil {
			rt.Fatalf("encode for %s: %v", model, err)
		}
		got := slices.Clone(w.Form.Values("timestamp_granularities"))
		slices.Sort(got)
		wantsWord := slices.Contains(asked, "word")
		var want []string
		if diarize || len(asked) > 0 {
			want = []string{"segment"}
		}
		if group == "voxtral2" {
			want = nil
			if diarize || slices.Contains(asked, "segment") {
				want = append(want, "segment")
			}
			if wantsWord {
				want = append(want, "word")
			}
		}
		if !slices.Equal(got, want) {
			rt.Fatalf("%s (%s): timestamp_granularities = %q, want %q (diarize %v, asked %q)", model, group, got, want, diarize, asked)
		}
		warned := slices.Contains(warningFeatures(warnings), "timestampGranularities")
		if warned != (wantsWord && group != "voxtral2") {
			rt.Fatalf("%s (%s): word asked %v, warning %v: %+v", model, group, wantsWord, warned, warnings)
		}
	})
}

var volcFormats = []struct{ format, mediaType, filename string }{
	{"wav", "audio/wav", "teapot.wav"}, {"mp3", "audio/mpeg", "teapot.mp3"}, {"ogg", "audio/ogg", "teapot.ogg"}, {"aac", "audio/aac", "teapot.aac"},
	{"m4a", "audio/mp4", "teapot.m4a"}, {"amr", "audio/amr", "teapot.amr"}, {"spx", "audio/speex", "teapot.spx"},
}

func TestPropertyVolcASR(t *testing.T) {
	for _, endpoint := range []string{"volcspeech.audio.transcribe", "volcspeech.audio.transcribe~flash"} {
		v, ok := headerDefault(endpoint, "X-Api-Sequence")
		require.True(t, ok && v == "-1", "%s X-Api-Sequence default = %q", endpoint, v)
	}
	submit := catalog.Endpoints[catalog.EndpointIndex["volcspeech.audio.transcribe"]]
	query := catalog.Endpoints[catalog.EndpointIndex["volcspeech.audio.get"]]
	require.Equal(t, "X-Api-Request-Id", submit.AsyncTask.TaskIDHeader)
	require.Equal(t, "X-Api-Request-Id", query.TaskBinding.IDParam)

	rapid.Check(t, func(rt *rapid.T) {
		f := rapid.SampledFrom(volcFormats).Draw(rt, "format")
		endpoint := rapid.SampledFrom([]string{"volcspeech.audio.transcribe", "volcspeech.audio.transcribe~flash"}).Draw(rt, "endpoint")
		spec := sttSpec(endpoint)

		up, _ := encodeFor(rt, endpoint, "openai_transcription", openAIRequest(rt, f.mediaType, f.filename))
		if got := gjson.GetBytes(up.Body, "audio.format").String(); got != f.format {
			rt.Fatalf("%s upload: audio.format = %q, want %q", f.mediaType, got, f.format)
		}
		if up.Header.Get("X-Api-Resource-Id") != spec.model {
			rt.Fatalf("X-Api-Resource-Id = %q, want the model %s", up.Header.Get("X-Api-Resource-Id"), spec.model)
		}

		language := rapid.SampledFrom([]string{"", "zh-CN", "en-US"}).Draw(rt, "language")
		speakers := rapid.Bool().Draw(rt, "enable_speaker_info")
		autoLang := rapid.Bool().Draw(rt, "enable_auto_lang")
		corpus := rapid.Bool().Draw(rt, "corpus")
		request := map[string]any{"model_name": "bigmodel", "enable_speaker_info": speakers, "enable_age_detection": true, "ssd_version": "200", "ssd_mode": 1, "enable_auto_lang": autoLang}
		if corpus {
			request["corpus"] = map[string]any{"context": `{"hotwords":[{"word":"teapot"}]}`}
		}
		audio := map[string]any{"url": "https://media.example.com/" + f.filename, "format": f.format}
		if language != "" {
			audio["language"] = language
		}
		client, _, err := pbtCodec(rt, spec.codec).DecodeRequest(structure.Call{Model: spec.model, Endpoint: endpoint, ClientCodec: spec.codec}, pbtWire(sttJSON(map[string]any{"audio": audio, "request": request})))
		if err != nil {
			rt.Fatalf("decode: %v", err)
		}
		back, warnings := encodeFor(rt, endpoint, spec.codec, client)
		body := gjson.ParseBytes(back.Body)
		if body.Get("audio.format").String() != f.format || !body.Get("request.enable_age_detection").Bool() || body.Get("request.ssd_mode").Int() != 1 || body.Get("request.ssd_version").String() != "200" {
			rt.Fatalf("format / request options changed: %s", back.Body)
		}
		if body.Get("request.corpus").Exists() != corpus || body.Get("request.corpus").Exists() && body.Get("request.enable_auto_lang").Bool() {
			rt.Fatalf("corpus (%v) and enable_auto_lang=true must not be sent together: %s", corpus, back.Body)
		}
		if !corpus && body.Get("request.enable_auto_lang").Bool() != autoLang {
			rt.Fatalf("enable_auto_lang = %s, want %v", body.Get("request.enable_auto_lang").Raw, autoLang)
		}
		if corpus && autoLang && !slices.Contains(warningFeatures(warnings), "enable_auto_lang") {
			rt.Fatalf("enable_auto_lang was dropped without a warning: %+v", warnings)
		}
		effective := speakers && (language == "" || language == "zh-CN")
		if body.Get("request.enable_speaker_info").Bool() != effective || !body.Get("request.show_utterances").Bool() {
			rt.Fatalf("enable_speaker_info with language %q = %s: %s", language, body.Get("request.enable_speaker_info").Raw, back.Body)
		}
		if speakers && !effective && !slices.Contains(warningFeatures(warnings), "diarize") {
			rt.Fatalf("speaker separation was dropped without a warning: %+v", warnings)
		}

		n := rapid.IntRange(1, 4).Draw(rt, "utterances")
		var utterances []map[string]any
		var starts []int
		at := 0
		for i := 0; i < n; i++ {
			start := at + rapid.IntRange(0, 900).Draw(rt, fmt.Sprintf("gap_%d", i))
			end := start + rapid.IntRange(1, 4000).Draw(rt, fmt.Sprintf("length_%d", i))
			at = end
			starts = append(starts, start, end)
			u := map[string]any{"text": fmt.Sprintf("cup %d", i), "start_time": start, "end_time": end, "definite": true,
				"words": []any{map[string]any{"text": "cup", "start_time": start, "end_time": end}}}
			if speakers {
				u["additions"] = map[string]any{"speaker": fmt.Sprint(i%2 + 1)}
			}
			utterances = append(utterances, u)
		}
		result := sttJSON(map[string]any{"audio_info": map[string]any{"duration": at + 10}, "result": map[string]any{"text": "cups", "utterances": utterances}})
		resp, _, err := pbtCodec(rt, spec.codec).DecodeResponse(structure.Call{Endpoint: endpoint}, pbtWire(result))
		if err != nil {
			rt.Fatalf("decode result: %v", err)
		}
		segments := resp.Transcription.Ext.TranscriptionDetail.Segments
		for i, s := range segments {
			if math.Abs(*s.StartSecond-float64(starts[2*i])/1000) > 1e-9 || math.Abs(*s.EndSecond-float64(starts[2*i+1])/1000) > 1e-9 {
				rt.Fatalf("segment %d = %v..%v s, want %d..%d ms", i, *s.StartSecond, *s.EndSecond, starts[2*i], starts[2*i+1])
			}
			if speakers != (s.Speaker != nil) || speakers && *s.Speaker != fmt.Sprintf("speaker_%d", i%2+1) {
				rt.Fatalf("segment %d speaker = %v", i, s.Speaker)
			}
		}
		if math.Abs(*resp.Transcription.DurationInSeconds-float64(at+10)/1000) > 1e-9 {
			rt.Fatalf("duration = %v", *resp.Transcription.DurationInSeconds)
		}
		again, _, err := pbtCodec(rt, spec.codec).EncodeResponse(structure.Call{Endpoint: endpoint}, resp)
		if err != nil {
			rt.Fatal(err)
		}
		for i, u := range gjson.GetBytes(again.Body, "result.utterances").Array() {
			if u.Get("start_time").Int() != int64(starts[2*i]) || u.Get("end_time").Int() != int64(starts[2*i+1]) || u.Get("start_time").Raw != fmt.Sprint(starts[2*i]) {
				rt.Fatalf("utterance %d times = %s..%s, want integer milliseconds %d..%d", i, u.Get("start_time").Raw, u.Get("end_time").Raw, starts[2*i], starts[2*i+1])
			}
			if got := u.Get("additions.speaker"); speakers != got.Exists() || speakers && (got.Type != gjson.String || got.String() != fmt.Sprint(i%2+1)) {
				rt.Fatalf("utterance %d additions.speaker = %s", i, got.Raw)
			}
		}
	})
}

func TestPropertyOpenAITranscriptionStream(t *testing.T) {
	eng := convert.NewDefault()
	stream := func(id string) audioformat.TranscriptionStream {
		codec, err := eng.Codec(id)
		require.NoError(t, err)
		s, ok := codec.TranscriptionStream()
		require.True(t, ok, id)
		return s
	}
	openai, mistral := stream("openai_transcription"), stream("mistral_transcription")
	rapid.Check(t, func(rt *rapid.T) {
		deltas := rapid.SliceOfN(rapid.SampledFrom([]string{"teapot", " lamp", " book", " kettle", " shelf"}), 1, 6).Draw(rt, "deltas")
		text := strings.Join(deltas, "")
		segmentEvent := rapid.SampledFrom([]string{"transcription.segment", "transcription.segment.delta"}).Draw(rt, "segment_event")
		start := float64(rapid.IntRange(0, 50).Draw(rt, "start"))

		dec := mistral.NewDecoder()
		enc := openai.NewEncoder(structure.Call{Request: formWire("response_format", "diarized_json", "stream", "true")})
		var client []structure.Frame
		add := func(fs []structure.Frame, err error) {
			if err != nil {
				rt.Fatal(err)
			}
			client = append(client, fs...)
		}
		for _, d := range deltas {
			ev, err := dec.Decode("transcription.text.delta", string(sttJSON(map[string]any{"type": "transcription.text.delta", "text": d})))
			if err != nil || ev.Delta != d {
				rt.Fatalf("mistral delta: %+v %v", ev, err)
			}
			add(enc.Delta(ev.Delta))
		}
		ev, err := dec.Decode(segmentEvent, string(sttJSON(map[string]any{"type": segmentEvent, "text": text, "start": start, "end": start + 2, "speaker_id": "speaker_1"})))
		if err != nil || len(ev.Segments) != 1 || ev.Segments[0].Text != text || ev.Segments[0].Start != start || ev.Segments[0].Speaker != "speaker_1" {
			rt.Fatalf("mistral %s was not read as a segment: %+v %v", segmentEvent, ev, err)
		}
		add(enc.Segment(ev.Segments[0]))
		done, err := dec.Decode("transcription.done", string(sttJSON(map[string]any{"type": "transcription.done", "model": "voxtral", "text": text, "language": "en", "segments": []any{}, "usage": map[string]any{"prompt_tokens": 3, "completion_tokens": 4, "total_tokens": 7}})))
		if err != nil || done.Final == nil {
			rt.Fatalf("mistral done: %+v %v", done, err)
		}
		add(enc.Done(*done.Final))

		got := decodeTranscriptFrames(rt, openai, client)
		last := gjson.ParseBytes(client[len(client)-1].Data)
		if last.Get("type").String() != "transcript.text.done" || last.Get("text").String() != text || got.text != text || got.finals != 1 || !got.lastDone {
			rt.Fatalf("client stream: deltas %q, last frame %s", got.text, last.Raw)
		}

		l := rapid.SampledFrom(sttLanguages).Draw(rt, "language")
		final, err := openai.NewDecoder().Decode("", string(sttJSON(map[string]any{"type": "transcript.text.done", "text": text, "languages": []any{map[string]any{"code": rapid.SampledFrom([]string{l.iso1, l.iso3}).Draw(rt, "code")}}})))
		if err != nil || final.Final == nil || final.Final.Text != text || final.Final.Language != l.iso1 {
			rt.Fatalf("openai done: %+v %v", final.Final, err)
		}
	})
}

func TestPropertyAsyncClientResultShapes(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(0, 4).Draw(rt, "segments")
		var segments []map[string]any
		for i := 0; i < n; i++ {
			segments = append(segments, map[string]any{"id": i, "start": float64(i), "end": float64(i) + 0.75, "text": fmt.Sprintf("shelf %d", i), "speaker": string(rune('A' + i%2))})
		}
		upstream := map[string]any{"task": "transcribe", "duration": float64(n) + 0.5, "text": "books on shelves", "segments": segments}
		resp, _, err := pbtCodec(rt, "openai_transcription").DecodeResponse(structure.Call{}, pbtWire(sttJSON(upstream)))
		if err != nil {
			rt.Fatal(err)
		}
		assembly, _, err := pbtCodec(rt, "assemblyai_transcription").EncodeResponse(structure.Call{Endpoint: "assemblyai.audio.transcribe"}, resp)
		if err != nil {
			rt.Fatal(err)
		}
		a := gjson.ParseBytes(assembly.Body)
		for _, k := range []string{"speech_model", "language_confidence", "language_confidence_threshold"} {
			if v := a.Get(k); !v.Exists() || v.Type != gjson.Null {
				rt.Fatalf("assemblyai %s = %q (present %v), want null: %s", k, v.Raw, v.Exists(), assembly.Body)
			}
		}
		if a.Get("language_model").String() != "assemblyai_default" || a.Get("acoustic_model").String() != "assemblyai_default" {
			rt.Fatalf("assemblyai language_model / acoustic_model: %s", assembly.Body)
		}
		if a.Get("text").String() != "books on shelves" || a.Get("audio_duration").Int() != int64(n)+1 || !a.Get("words").IsArray() {
			rt.Fatalf("assemblyai text / audio_duration / words: %s", assembly.Body)
		}
		for _, w := range append(a.Get("words").Array(), a.Get("utterances").Array()...) {
			for _, k := range []string{"confidence", "start", "end", "text", "speaker"} {
				if !w.Get(k).Exists() {
					rt.Fatalf("assemblyai word / utterance without %s: %s", k, w.Raw)
				}
			}
		}
		for _, u := range a.Get("utterances").Array() {
			if !u.Get("words").IsArray() || u.Get("speaker").Type != gjson.String {
				rt.Fatalf("assemblyai utterance: %s", u.Raw)
			}
		}

		address := drawAudioAddress(rt)
		client := pbtWire(sttJSON(map[string]any{"model": "paraformer-v2", "input": map[string]any{"file_urls": []string{address}}}))
		paraformer, _, err := pbtCodec(rt, "dashscope_transcription").EncodeResponse(structure.Call{Endpoint: "dashscope.audio.transcribe", Request: client}, resp)
		if err != nil {
			rt.Fatal(err)
		}
		p := gjson.ParseBytes(paraformer.Body)
		if p.Get("file_url").String() != address || p.Get("properties.channels").Raw != "[0]" || p.Get("properties.original_duration_in_milliseconds").Int() != int64(n)*1000+500 {
			rt.Fatalf("paraformer file_url / properties: %s", paraformer.Body)
		}
		tr := p.Get("transcripts.0")
		if !tr.Get("channel_id").Exists() || !tr.Get("content_duration_in_milliseconds").Exists() || tr.Get("text").String() != "books on shelves" || !tr.Get("sentences").IsArray() {
			rt.Fatalf("paraformer transcripts[0]: %s", paraformer.Body)
		}
	})
}

type sttItem struct {
	text       string
	start, end int
	speaker    int
}

var speakerForms = map[string]func(n int) any{
	"openai_transcription":     func(n int) any { return string(rune('A' + n)) },
	"assemblyai_transcription": func(n int) any { return string(rune('A' + n)) },
	"xai_transcription":        func(n int) any { return n },
	"deepgram_transcription":   func(n int) any { return n },
	"dashscope_transcription":  func(n int) any { return n },
	"elevenlabs_transcription": func(n int) any { return fmt.Sprintf("speaker_%d", n) },
	"mistral_transcription":    func(n int) any { return fmt.Sprintf("speaker_%d", n+1) },
	"volcspeech_transcription": func(n int) any { return fmt.Sprint(n + 1) },
}

func speakerResult(codec string, items []sttItem) []byte {
	label := speakerForms[codec]
	sec := func(ms int) float64 { return float64(ms) / 1000 }
	var texts []string
	for _, it := range items {
		texts = append(texts, it.text)
	}
	text := strings.Join(texts, " ")
	total := items[len(items)-1].end
	var list []any
	switch codec {
	case "openai_transcription":
		for i, it := range items {
			list = append(list, map[string]any{"type": "transcript.text.segment", "id": fmt.Sprintf("seg_%d", i), "start": sec(it.start), "end": sec(it.end), "text": it.text, "speaker": label(it.speaker)})
		}
		return sttJSON(map[string]any{"task": "transcribe", "duration": sec(total), "text": text, "segments": list})
	case "xai_transcription":
		for _, it := range items {
			list = append(list, map[string]any{"text": it.text, "start": sec(it.start), "end": sec(it.end), "speaker": label(it.speaker)})
		}
		return sttJSON(map[string]any{"text": text, "language": "en", "duration": sec(total), "words": list})
	case "elevenlabs_transcription":
		for _, it := range items {
			list = append(list, map[string]any{"text": it.text, "type": "word", "start": sec(it.start), "end": sec(it.end), "speaker_id": label(it.speaker), "logprob": 0})
		}
		return sttJSON(map[string]any{"language_code": "eng", "language_probability": 1, "text": text, "words": list, "audio_duration_secs": sec(total)})
	case "deepgram_transcription":
		var utterances []any
		for i, it := range items {
			list = append(list, map[string]any{"word": it.text, "punctuated_word": it.text, "start": sec(it.start), "end": sec(it.end), "confidence": 0.9, "speaker": label(it.speaker)})
			utterances = append(utterances, map[string]any{"id": fmt.Sprintf("u%d", i), "start": sec(it.start), "end": sec(it.end), "transcript": it.text, "speaker": label(it.speaker)})
		}
		return sttJSON(map[string]any{"metadata": map[string]any{"duration": sec(total), "channels": 1}, "results": map[string]any{"channels": []any{map[string]any{"alternatives": []any{map[string]any{"transcript": text, "confidence": 0.9, "words": list}}}}, "utterances": utterances}})
	case "mistral_transcription":
		for _, it := range items {
			list = append(list, map[string]any{"type": "transcription_segment", "text": it.text, "start": sec(it.start), "end": sec(it.end), "speaker_id": label(it.speaker)})
		}
		return sttJSON(map[string]any{"model": "voxtral", "text": text, "language": "en", "segments": list, "usage": map[string]any{"prompt_audio_seconds": total/1000 + 1, "prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2}})
	case "assemblyai_transcription":
		var words []any
		for _, it := range items {
			word := map[string]any{"text": it.text, "start": it.start, "end": it.end, "confidence": 0.9, "speaker": label(it.speaker)}
			words = append(words, word)
			list = append(list, map[string]any{"text": it.text, "start": it.start, "end": it.end, "confidence": 0.9, "speaker": label(it.speaker), "words": []any{word}})
		}
		return sttJSON(map[string]any{"id": "t", "status": "completed", "text": text, "audio_duration": total/1000 + 1, "words": words, "utterances": list})
	case "dashscope_transcription":
		for i, it := range items {
			list = append(list, map[string]any{"begin_time": it.start, "end_time": it.end, "text": it.text, "sentence_id": i + 1, "speaker_id": label(it.speaker),
				"words": []any{map[string]any{"begin_time": it.start, "end_time": it.end, "text": it.text, "punctuation": ""}}})
		}
		return sttJSON(map[string]any{"properties": map[string]any{"channels": []int{0}, "original_duration_in_milliseconds": total}, "transcripts": []any{map[string]any{"channel_id": 0, "content_duration_in_milliseconds": total, "text": text, "sentences": list}}})
	default:
		for _, it := range items {
			list = append(list, map[string]any{"text": it.text, "start_time": it.start, "end_time": it.end, "definite": true, "additions": map[string]any{"speaker": label(it.speaker)},
				"words": []any{map[string]any{"text": it.text, "start_time": it.start, "end_time": it.end}}})
		}
		return sttJSON(map[string]any{"audio_info": map[string]any{"duration": total}, "result": map[string]any{"text": text, "utterances": list}})
	}
}

func speakerPattern(labels []string) []int {
	seen := map[string]int{}
	out := make([]int, len(labels))
	for i, l := range labels {
		if _, ok := seen[l]; !ok {
			seen[l] = len(seen)
		}
		out[i] = seen[l]
	}
	return out
}

func canonicalSpeakers(resp *composite.Response) (labels []string, spans []ext.TranscriptionSpan) {
	detail := resp.Transcription.Ext.TranscriptionDetail
	spans = detail.Segments
	if len(spans) == 0 {
		spans = detail.Words
	}
	for _, s := range spans {
		labels = append(labels, structure.Deref(s.Speaker))
	}
	return labels, spans
}

var sttResultCodecs = []string{"openai_transcription", "xai_transcription", "elevenlabs_transcription", "deepgram_transcription", "mistral_transcription", "assemblyai_transcription", "dashscope_transcription", "volcspeech_transcription"}

func TestPropertyTranscriptionClientShape(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(sttResultCodecs).Draw(rt, "upstream")
		dst := rapid.SampledFrom(sttResultCodecs).Draw(rt, "client")
		n := rapid.IntRange(1, 6).Draw(rt, "items")
		items := make([]sttItem, n)
		at, previous := 0, -1
		for i := range items {
			speaker := rapid.IntRange(0, 2).Draw(rt, fmt.Sprintf("speaker_%d", i))
			if speaker == previous {
				speaker = (speaker + 1) % 3
			}
			previous = speaker
			start := at + rapid.IntRange(0, 500).Draw(rt, fmt.Sprintf("gap_%d", i))
			end := start + rapid.IntRange(100, 3000).Draw(rt, fmt.Sprintf("length_%d", i))
			at = end
			items[i] = sttItem{text: rapid.SampledFrom([]string{"teapot", "lamp", "book", "kettle"}).Draw(rt, fmt.Sprintf("text_%d", i)), start: start, end: end, speaker: speaker}
		}
		var want []string
		for _, it := range items {
			want = append(want, fmt.Sprint(it.speaker))
		}
		decode := func(codec string, body []byte) *composite.Response {
			resp, _, err := pbtCodec(rt, codec).DecodeResponse(structure.Call{}, pbtWire(body))
			if err != nil {
				rt.Fatalf("decode %s: %v (%s)", codec, err, body)
			}
			return resp
		}
		upstream := speakerResult(src, items)
		resp := decode(src, upstream)
		labels, spans := canonicalSpeakers(resp)
		if !slices.Equal(speakerPattern(labels), speakerPattern(want)) {
			rt.Fatalf("%s: canonical speakers %q do not partition like %q", src, labels, want)
		}
		for i, s := range spans {
			if math.Abs(*s.StartSecond-float64(items[i].start)/1000) > 1e-9 || math.Abs(*s.EndSecond-float64(items[i].end)/1000) > 1e-9 {
				rt.Fatalf("%s: item %d is %v..%v s, want %d..%d ms", src, i, *s.StartSecond, *s.EndSecond, items[i].start, items[i].end)
			}
		}
		if src == "assemblyai_transcription" && *resp.Transcription.DurationInSeconds != float64(at/1000+1) {
			rt.Fatalf("assemblyai audio_duration is seconds: got %v", *resp.Transcription.DurationInSeconds)
		}

		call := structure.Call{Model: "m"}
		if dst == "openai_transcription" {
			call.Request = formWire("response_format", "diarized_json")
		}
		back, _, err := pbtCodec(rt, dst).EncodeResponse(call, resp)
		if err != nil {
			rt.Fatalf("encode %s -> %s: %v", src, dst, err)
		}
		again, _ := canonicalSpeakers(decode(dst, back.Body))
		if !slices.Equal(speakerPattern(again), speakerPattern(want)) {
			rt.Fatalf("%s -> %s: speakers %q do not partition like %q (%s)", src, dst, again, want, back.Body)
		}
		if src == dst && !slices.Equal(again, labels) {
			rt.Fatalf("%s -> %s: speaker labels changed from %q to %q", src, dst, labels, again)
		}

		openai := pbtCodec(rt, "openai_transcription")
		if len(resp.Transcription.Ext.TranscriptionDetail.Words) > 0 {
			verbose, _, err := openai.EncodeResponse(structure.Call{Request: formWire("response_format", "verbose_json", "timestamp_granularities[]", "word")}, resp)
			if err != nil {
				rt.Fatal(err)
			}
			words := gjson.GetBytes(verbose.Body, "words").Array()
			if len(words) != n {
				rt.Fatalf("%s -> openai verbose_json: %d words, want %d (%s)", src, len(words), n, verbose.Body)
			}
			for i, w := range words {
				if w.Get("word").String() != items[i].text || math.Abs(w.Get("start").Float()-float64(items[i].start)/1000) > 1e-9 || math.Abs(w.Get("end").Float()-float64(items[i].end)/1000) > 1e-9 {
					rt.Fatalf("%s -> openai word %d = %s", src, i, w.Raw)
				}
			}
		}
		for _, format := range []string{"srt", "vtt"} {
			subtitle, _, err := openai.EncodeResponse(structure.Call{Request: formWire("response_format", format)}, resp)
			if err != nil {
				rt.Fatal(err)
			}
			body := string(subtitle.Binary)
			if !strings.HasPrefix(subtitle.Header.Get("Content-Type"), "text/plain") {
				rt.Fatalf("%s is served as %q, want text/plain", format, subtitle.Header.Get("Content-Type"))
			}
			if strings.Count(body, " --> ") != n || format == "vtt" != strings.HasPrefix(body, "WEBVTT\n") {
				rt.Fatalf("%s -> openai %s: %q", src, format, body)
			}
			rest := body
			for _, it := range items {
				i := strings.Index(rest, it.text)
				if i < 0 {
					rt.Fatalf("%s -> openai %s misses %q in order: %q", src, format, it.text, body)
				}
				rest = rest[i+len(it.text):]
			}
		}
	})
}
