// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package dashscopespeech provides dashscopespeech primitives.
package dashscopespeech

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/dashscope_speech."
	namespace = "alibaba"

	sseHeader = "X-DashScope-SSE"

	pcmSampleRate = 24000

	maxTextChars = 600
)

var languageTypes = map[string]string{
	"zh": "Chinese", "en": "English", "de": "German", "it": "Italian", "pt": "Portuguese",
	"es": "Spanish", "ja": "Japanese", "ko": "Korean", "fr": "French", "ru": "Russian",
}

func languageType(language string) string {
	language = strings.ToLower(strings.TrimSpace(language))
	if language == "" {
		return ""
	}
	if code, _, ok := strings.Cut(language, "-"); ok {
		language = code
	}
	if t, ok := languageTypes[language]; ok {
		return t
	}
	return "Auto"
}

var inputOptions = []string{"language_type", "instructions", "optimize_instructions"}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)
	voice := c.Get("voice").String()
	if voice == "" {
		return &structure.UnsupportedError{Field: "voice", Reason: "Qwen-TTS needs a voice"}
	}
	text := c.Get("text").String()
	if n := utf8.RuneCountInString(text); n > maxTextChars {
		return &structure.UnsupportedError{Field: "text", Reason: fmt.Sprintf("Qwen-TTS takes at most %d characters of text, and the request has %d", maxTextChars, n)}
	}
	if want, generic := audioformat.RequestedSpeech(c); !generic {
		return audioformat.UnsupportedFormat(want.Format)
	}
	input := map[string]any{"text": text, "voice": voice}
	if t := languageType(c.Get("language").String()); t != "" {
		input["language_type"] = t
	}
	for _, k := range inputOptions {
		if v := po.Get(k); v.Exists() && v.Type != gjson.Null {
			input[k] = json.RawMessage(v.Raw)
		}
	}
	if err := x.Wire.Set("input", input); err != nil {
		return err
	}
	x.Wire.Header.Set(sseHeader, "enable")
	if c.Get("speed").Exists() {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "speed", Details: "Qwen-TTS has no speed setting."})
	}
	if c.Get("instructions").Exists() && !po.Get("instructions").Exists() {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "instructions", Details: "Qwen-TTS reads instructions only from providerOptions.alibaba.instructions on instruction-capable models."})
	}
	return nil
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	w, c := x.Wire, x.Canonical
	if !strings.EqualFold(w.Header.Get(sseHeader), "enable") {
		return &structure.UnsupportedError{Field: "stream", Reason: "Qwen-TTS non-streaming answers carry an upstream audio address; such requests stay on DashScope"}
	}
	text := w.Get("input.text")
	if text.Type != gjson.String {
		return fmt.Errorf("input.text must be a string")
	}
	if err := c.Set("text", text.Str); err != nil {
		return err
	}
	if v := w.Get("input.voice"); v.Type == gjson.String {
		if err := c.Set("voice", v.Str); err != nil {
			return err
		}
	}
	if err := audioformat.SetRequestedSpeech(c, audioformat.SpeechOutput{Format: audioformat.FormatPCM, SampleRate: pcmSampleRate}); err != nil {
		return err
	}
	opts := map[string]any{}
	for _, k := range inputOptions {
		if v := w.Get("input." + k); v.Exists() && v.Type != gjson.Null {
			opts[k] = json.RawMessage(v.Raw)
		}
	}
	if len(opts) == 0 {
		return nil
	}
	return c.Set("providerOptions."+namespace, opts)
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(x *structure.Exchange) error {
	if x.Wire.Binary == nil {
		w := gjson.ParseBytes(x.Wire.Body)
		if code := w.Get("code").String(); code != "" {
			return fmt.Errorf("qwen-tts failed: %s: %s", code, w.Get("message").String())
		}
		return fmt.Errorf("qwen-tts answered without SSE; the audio is only at an upstream address")
	}
	frames, err := audioformat.SSEFrames(x.Wire.Binary)
	if err != nil {
		return err
	}
	var pcm []byte
	var usage gjson.Result
	for _, f := range frames {
		doc := gjson.ParseBytes(f.Data)
		if code := doc.Get("code").String(); code != "" {
			return fmt.Errorf("qwen-tts failed: %s: %s", code, doc.Get("message").String())
		}
		if data := doc.Get("output.audio.data").String(); data != "" {
			chunk, err := structure.DecodeBase64("output.audio.data", data)
			if err != nil {
				return err
			}
			pcm = append(pcm, chunk...)
		}
		if u := doc.Get("usage"); u.IsObject() {
			usage = u
		}
	}
	out := audioformat.SpeechOutput{Format: audioformat.FormatPCM, SampleRate: pcmSampleRate}
	if err := audioformat.SetSpeechAudio(x.Canonical, pcm, out.MediaType()); err != nil {
		return err
	}
	if usage.Exists() {
		return x.Canonical.SetRaw("usage", []byte(usage.Raw))
	}
	return nil
}

type audioPart struct {
	Data string `json:"data"`
	URL  string `json:"url"`
}

type outputPart struct {
	FinishReason *string   `json:"finish_reason"`
	Audio        audioPart `json:"audio"`
}

type chunk struct {
	Output outputPart      `json:"output"`
	Usage  json.RawMessage `json:"usage,omitempty"`
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	audio, _, err := audioformat.SpeechAudio(x.Canonical)
	if err != nil {
		return err
	}
	stop := "stop"
	last := chunk{Output: outputPart{FinishReason: &stop}}
	if u := x.Canonical.Get("usage"); u.IsObject() {
		last.Usage = json.RawMessage(u.Raw)
	}
	first, err := json.Marshal(chunk{Output: outputPart{Audio: audioPart{Data: audioformat.Base64(audio)}}})
	if err != nil {
		return err
	}
	end, err := json.Marshal(last)
	if err != nil {
		return err
	}
	body, err := audioformat.WriteSSE([]structure.Frame{{Data: first}, {Data: end}})
	if err != nil {
		return err
	}
	audioformat.SetBinary(x.Wire, body, audioformat.SSEMediaType)
	return nil
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
}
