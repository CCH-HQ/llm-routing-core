// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package openaispeech provides openaispeech primitives.
package openaispeech

import (
	"fmt"
	"math"
	"slices"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/openai_speech."
	namespace = "openai"

	maxChars = 4096

	customVoiceOption = "customVoiceId"

	minSpeed = 0.25
	maxSpeed = 4.0
)

var formats = []string{"mp3", "opus", "aac", "flac", "wav", "pcm"}

var contentTypes = map[string]string{
	audioformat.FormatMP3:  "audio/mpeg",
	audioformat.FormatOpus: "audio/opus",
	audioformat.FormatAAC:  "audio/aac",
	audioformat.FormatFLAC: "audio/flac",
	audioformat.FormatWAV:  "audio/wav",
	audioformat.FormatPCM:  "audio/pcm",
}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	text := c.Get("text").String()
	if n := utf8.RuneCountInString(text); n > maxChars {
		return &structure.UnsupportedError{Field: "text", Reason: fmt.Sprintf("OpenAI speech takes at most %d characters of input, and the request has %d", maxChars, n)}
	}
	body := map[string]any{"input": text, "voice": "alloy", "response_format": "mp3"}
	if v := c.Get("voice"); v.Exists() {
		body["voice"] = v.String()

		if custom := c.Get("providerOptions." + namespace + "." + customVoiceOption); custom.Type == gjson.String && custom.Str != "" && custom.Str == v.String() {
			body["voice"] = map[string]string{"id": custom.Str}
		}
	}
	if f := c.Get("outputFormat"); f.Exists() {
		_, generic := audioformat.RequestedSpeech(c)
		switch {
		case slices.Contains(formats, f.String()):
			body["response_format"] = f.String()
		case generic:

			body["response_format"] = audioformat.FormatPCM
		default:
			x.Warn(structure.Warning{Type: "unsupported", Feature: "outputFormat", Details: fmt.Sprintf("Unsupported output format: %s. Using mp3 instead.", f.String())})
		}
	}
	for _, k := range []string{"speed", "instructions"} {
		if v := c.Get(k); v.Exists() {
			body[k] = v.Value()
		}
		if v := c.Get("providerOptions." + namespace + "." + k); v.Exists() && v.Type != gjson.Null {
			body[k] = v.Value()
		}
	}
	if speed, ok := body["speed"].(float64); ok {
		if clamped := math.Min(maxSpeed, math.Max(minSpeed, speed)); clamped != speed {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "speed", Details: fmt.Sprintf("OpenAI speech takes a speed from %v to %v. Using %v instead of %v.", minSpeed, maxSpeed, clamped, speed)})
			body["speed"] = clamped
		}
	}
	if instructions, ok := body["instructions"].(string); ok {
		if n := utf8.RuneCountInString(instructions); n > maxChars {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "instructions", Details: fmt.Sprintf("OpenAI speech takes at most %d characters of instructions, and the request has %d. They were left out.", maxChars, n)})
			delete(body, "instructions")
		}
	}
	if l := c.Get("language"); l.Exists() {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "language", Details: fmt.Sprintf("OpenAI speech models do not support language selection. Language parameter %q was ignored.", l.String())})
	}
	if v := c.Get("providerOptions." + namespace + ".streamFormat"); v.Exists() {
		body["stream_format"] = v.String()
	}
	if x.Call.Endpoint == "azure.audio.speech~dated" {
		if body["stream_format"] == "sse" {
			return &structure.UnsupportedError{Field: "stream_format", Reason: "Azure OpenAI deployment-path speech does not support SSE streaming; use the v1 speech endpoint"}
		}
		delete(body, "stream_format")
		if _, has := body["instructions"]; has {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "instructions", Details: "Azure OpenAI deployment-path speech does not support instructions. They were left out."})
			delete(body, "instructions")
		}
	}
	applyCompatSpeechLimits(x, body)
	for k, v := range body {
		if err := x.Wire.Set(k, v); err != nil {
			return err
		}
	}
	return nil
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	w, c := x.Wire, x.Canonical
	if err := c.Set("text", w.Get("input").String()); err != nil {
		return err
	}
	for wire, canonical := range map[string]string{"speed": "speed", "instructions": "instructions"} {
		if v := w.Get(wire); v.Exists() && v.Type != gjson.Null {
			if err := c.SetRaw(canonical, []byte(v.Raw)); err != nil {
				return err
			}
		}
	}
	switch v := w.Get("voice"); {
	case v.Type == gjson.String:
		if err := c.Set("voice", v.Str); err != nil {
			return err
		}
	case v.IsObject():
		id := v.Get("id")
		if id.Type != gjson.String || id.Str == "" {
			return fmt.Errorf("voice.id must be a non-empty string")
		}
		if err := c.Set("voice", id.Str); err != nil {
			return err
		}
		if err := c.Set("providerOptions."+namespace+"."+customVoiceOption, id.Str); err != nil {
			return err
		}
	}
	format := audioformat.FormatMP3
	if f := w.Get("response_format"); f.Type == gjson.String {
		format = f.Str
	}
	if slices.Contains(formats, format) {
		if err := audioformat.SetRequestedSpeech(c, audioformat.SpeechOutput{Format: format, SampleRate: audioformat.DefaultSampleRate}); err != nil {
			return err
		}
	} else if err := c.Set("outputFormat", format); err != nil {
		return err
	}
	if v := w.Get("stream_format"); v.Exists() {
		return c.Set("providerOptions."+namespace+".streamFormat", v.String())
	}
	return nil
}

func requestedOutput(w *structure.Wire) audioformat.SpeechOutput {
	format := audioformat.FormatMP3
	if w != nil {
		if f := w.Get("response_format"); f.Type == gjson.String && slices.Contains(formats, f.Str) {
			format = f.Str
		}
	}
	out := audioformat.SpeechOutput{Format: format}
	if format == audioformat.FormatPCM || format == audioformat.FormatWAV {
		out.SampleRate = audioformat.DefaultSampleRate
	}
	return out
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(x *structure.Exchange) error {
	mediaType := audioformat.UpstreamMediaType(x.Wire.Header.Get("Content-Type"), requestedOutput(x.Call.Request))
	return audioformat.SetSpeechAudio(x.Canonical, x.Wire.Binary, mediaType)
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	audio, mediaType, err := audioformat.SpeechAudio(x.Canonical)
	if err != nil {
		return err
	}
	out, _ := audioformat.ParseMediaType(mediaType)
	contentType, ok := contentTypes[out.Format]
	if !ok {
		contentType = audioformat.PlainMediaType(mediaType)
	}
	audioformat.SetBinary(x.Wire, audio, contentType)
	return nil
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
}

func applyCompatSpeechLimits(x *structure.Exchange, body map[string]any) {
	if v, isObj := body["voice"].(map[string]string); isObj && x.Call.Endpoint != "" && x.Call.Endpoint != "openai.audio.speech" {
		body["voice"] = v["id"]
	}
	rf, _ := body["response_format"].(string)
	switch x.Call.Endpoint {
	case "groq.audio.speech":
		delete(body, "instructions")
		delete(body, "stream_format")
		if !slices.Contains([]string{"wav", "mp3", "flac"}, rf) {
			body["response_format"] = "wav"
		}
	case "together.audio.speech":
		delete(body, "instructions")
		delete(body, "stream_format")
		delete(body, "speed")
		switch rf {
		case "mp3", "wav":
		case "pcm":
			body["response_format"] = "raw"
		default:
			body["response_format"] = "mp3"
		}
		if l := x.Canonical.Get("language"); l.Type == gjson.String && l.Str != "" {
			body["language"] = l.Str
		}
	case "deepinfra.audio.speech":
		delete(body, "instructions")
		delete(body, "stream_format")
		if !slices.Contains([]string{"mp3", "opus", "flac", "wav", "pcm"}, rf) {
			body["response_format"] = "mp3"
		}
	case "vllm.audio.speech":
		delete(body, "instructions")
		delete(body, "stream_format")
		if rf != "wav" && rf != "pcm" {
			body["response_format"] = "wav"
		}
	case "ollama.audio.speech":
		delete(body, "instructions")
		delete(body, "stream_format")
		if s, ok := body["speed"].(float64); ok && s != 1 {
			body["speed"] = 1.0
			x.AuditTransformed("$.speed", "clamped speed to 1 for Ollama /v1/audio/speech")
		}
		if rf != "wav" && rf != "pcm" {
			body["response_format"] = "wav"
		}
	}
}
