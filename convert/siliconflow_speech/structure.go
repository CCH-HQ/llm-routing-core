// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package siliconflowspeech provides siliconflowspeech primitives.
package siliconflowspeech

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/siliconflow_speech."
	namespace = "siliconflow"
	maxChars  = 128000
	minSpeed  = 0.25
	maxSpeed  = 4.0
)

var (
	formats     = []string{"mp3", "opus", "wav", "pcm"}
	presetNames = map[string]bool{
		"alex": true, "anna": true, "bella": true, "benjamin": true,
		"charles": true, "claire": true, "david": true, "diana": true,
	}
)

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)
	text := c.Get("text").String()
	if n := utf8.RuneCountInString(text); n > maxChars {
		return &structure.UnsupportedError{
			Field:  "text",
			Reason: fmt.Sprintf("SiliconFlow speech takes at most %d characters of input, got %d", maxChars, n),
		}
	}

	want, generic := audioformat.RequestedSpeech(c)
	if !generic {
		return audioformat.UnsupportedFormat(want.Format)
	}
	format := want.Format
	if !slices.Contains(formats, format) {
		format = audioformat.FormatPCM
	}

	body := map[string]any{
		"input":           text,
		"response_format": format,
		"stream":          false,
	}

	refs := po.Get("references")
	hasRefs := refs.IsArray() && len(refs.Array()) > 0
	if hasRefs {
		// SFC:4691: "The voice field and references field are mutually exclusive. Leave voice empty to use dynamic voices."
		body["voice"] = ""
		body["references"] = refs.Value()
	} else {
		voice := resolveSiliconFlowVoice(x, c.Get("voice").String(), x.Call.Model)
		body["voice"] = voice
	}

	if v := c.Get("speed"); v.Type == gjson.Number {
		sp := v.Float()
		clamped := math.Min(maxSpeed, math.Max(minSpeed, sp))
		if clamped != sp {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "speed", Details: fmt.Sprintf("SiliconFlow speech speed clamped from %v to %v", sp, clamped)})
		}
		body["speed"] = clamped
	}
	if sr := po.Get("sample_rate"); sr.Type == gjson.Number {
		body["sample_rate"] = sr.Int()
	} else if (format == audioformat.FormatPCM || format == audioformat.FormatWAV) && want.SampleRate > 0 {
		switch want.SampleRate {
		case 8000, 16000, 24000, 32000, 44100:
			body["sample_rate"] = want.SampleRate
		default:
			body["sample_rate"] = 24000
		}
	} else if format == audioformat.FormatPCM {
		body["sample_rate"] = 24000
	}
	if gain := po.Get("gain"); gain.Type == gjson.Number {
		g := math.Min(10, math.Max(-10, gain.Float()))
		body["gain"] = g
	}

	for _, ignored := range []string{"instructions", "language"} {
		if c.Get(ignored).Exists() {
			x.Warn(structure.Warning{Type: "unsupported", Feature: ignored, Details: "SiliconFlow speech does not support " + ignored + " parameter."})
		}
	}

	for k, v := range body {
		if err := x.Wire.Set(k, v); err != nil {
			return err
		}
	}
	return nil
}

func resolveSiliconFlowVoice(x *structure.Exchange, rawVoice, model string) string {
	v := strings.TrimSpace(rawVoice)
	if strings.HasPrefix(v, "speech:") || strings.Contains(v, ":") {
		return v
	}
	lower := strings.ToLower(v)
	preset := "alex"
	if presetNames[lower] {
		preset = lower
	} else if v != "" {
		x.Warn(structure.Warning{Type: "compatibility", Feature: "voice", Details: fmt.Sprintf("mapped non-SiliconFlow voice %q to preset alex", v)})
	}
	if model != "" {
		return model + ":" + preset
	}
	return "FunAudioLLM/CosyVoice2-0.5B:" + preset
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	w, c := x.Wire, x.Canonical
	in := w.Get("input")
	if in.Type != gjson.String {
		return fmt.Errorf("input must be a string")
	}
	if err := c.Set("text", in.Str); err != nil {
		return err
	}
	if v := w.Get("voice"); v.Type == gjson.String && v.Str != "" {
		if err := c.Set("voice", v.Str); err != nil {
			return err
		}
	}
	if sp := w.Get("speed"); sp.Type == gjson.Number {
		if err := c.Set("speed", sp.Float()); err != nil {
			return err
		}
	}
	format := audioformat.FormatMP3
	if f := w.Get("response_format"); f.Type == gjson.String && slices.Contains(formats, f.Str) {
		format = f.Str
	}
	out := audioformat.SpeechOutput{Format: format}
	if format == audioformat.FormatPCM || format == audioformat.FormatWAV {
		out.SampleRate = 44100
		if sr := w.Get("sample_rate"); sr.Type == gjson.Number && sr.Int() > 0 {
			out.SampleRate = int(sr.Int())
		}
	}
	if err := audioformat.SetRequestedSpeech(c, out); err != nil {
		return err
	}
	if refs := w.Get("references"); refs.IsArray() {
		if err := c.Set("providerOptions."+namespace+".references", refs.Value()); err != nil {
			return err
		}
	}
	return nil
}

func requestedOutput(w *structure.Wire) audioformat.SpeechOutput {
	out := audioformat.SpeechOutput{Format: audioformat.FormatMP3}
	if w != nil {
		if f := w.Get("response_format"); f.Type == gjson.String && slices.Contains(formats, f.Str) {
			out.Format = f.Str
		}
		if out.Format == audioformat.FormatPCM || out.Format == audioformat.FormatWAV {
			out.SampleRate = 44100
			if sr := w.Get("sample_rate"); sr.Type == gjson.Number && sr.Int() > 0 {
				out.SampleRate = int(sr.Int())
			}
		}
	}
	return out
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(x *structure.Exchange) error {
	raw := x.Wire.Binary
	if raw == nil {
		raw = x.Wire.Body
	}
	mediaType := audioformat.UpstreamMediaType(x.Wire.Header.Get("Content-Type"), requestedOutput(x.Call.Request))
	return audioformat.SetSpeechAudio(x.Canonical, raw, mediaType)
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	audio, mt, err := audioformat.SpeechAudio(x.Canonical)
	if err != nil {
		return err
	}
	audioformat.SetBinary(x.Wire, audio, audioformat.PlainMediaType(mt))
	return nil
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
}
