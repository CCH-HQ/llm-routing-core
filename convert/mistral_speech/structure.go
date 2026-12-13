// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package mistralspeech provides mistralspeech primitives.
package mistralspeech

import (
	"encoding/json"
	"fmt"
	"github.com/tidwall/gjson"
	"slices"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/mistral_speech."
	namespace = "mistral"
)

var formats = []string{"pcm", "wav", "mp3", "flac", "opus"}

var passthroughOptions = []string{"ref_audio", "conversation_history", "expressiveness", "metadata", "phoneme_hints", "prompt_cache_key", "watermarking"}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)
	want, generic := audioformat.RequestedSpeech(c)
	if !generic {
		return audioformat.UnsupportedFormat(want.Format)
	}
	format := want.Format
	if !slices.Contains(formats, format) {
		format = audioformat.FormatPCM
	}
	body := map[string]any{"input": c.Get("text").String(), "response_format": format}
	if v := c.Get("voice"); v.Type == gjson.String && v.Str != "" {
		body["voice_id"] = v.Str
	}
	if v := po.Get("ref_audio"); v.Type == gjson.String && v.Str != "" {
		body["ref_audio"] = v.Str
	}
	if body["voice_id"] == nil && body["ref_audio"] == nil {
		return &structure.UnsupportedError{Field: "voice", Reason: "Mistral speech needs a voice_id or a reference audio"}
	}
	for k, v := range body {
		if err := x.Wire.Set(k, v); err != nil {
			return err
		}
	}
	for _, k := range passthroughOptions {
		if k == "ref_audio" {
			continue
		}
		if v := po.Get(k); v.Exists() && v.Type != gjson.Null {
			if err := x.Wire.SetRaw(k, []byte(v.Raw)); err != nil {
				return err
			}
		}
	}
	for _, f := range []string{"speed", "language", "instructions"} {
		if c.Get(f).Exists() {
			x.Warn(structure.Warning{Type: "unsupported", Feature: f, Details: "Mistral speech has no " + f + " option."})
		}
	}
	return nil
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	w, c := x.Wire, x.Canonical
	input := w.Get("input")
	if input.Type != gjson.String {
		return fmt.Errorf("input must be a string")
	}
	if err := c.Set("text", input.Str); err != nil {
		return err
	}
	if v := w.Get("voice_id"); v.Type == gjson.String {
		if err := c.Set("voice", v.Str); err != nil {
			return err
		}
	}
	format := audioformat.FormatMP3
	if v := w.Get("response_format"); v.Type == gjson.String {
		format = v.Str
	}
	if !slices.Contains(formats, format) {
		return fmt.Errorf("response_format %q is not a Mistral format", format)
	}
	out := audioformat.SpeechOutput{Format: format}
	if format == audioformat.FormatPCM || format == audioformat.FormatWAV {
		out.SampleRate = audioformat.DefaultSampleRate
	}
	if err := audioformat.SetRequestedSpeech(c, out); err != nil {
		return err
	}
	opts := map[string]any{}
	for _, k := range passthroughOptions {
		if v := w.Get(k); v.Exists() && v.Type != gjson.Null {
			opts[k] = json.RawMessage(v.Raw)
		}
	}
	if len(opts) == 0 {
		return nil
	}
	return c.Set("providerOptions."+namespace, opts)
}

func requestedOutput(w *structure.Wire) audioformat.SpeechOutput {
	out := audioformat.SpeechOutput{Format: audioformat.FormatMP3}
	if w == nil {
		return out
	}
	if v := w.Get("response_format"); v.Type == gjson.String && slices.Contains(formats, v.Str) {
		out.Format = v.Str
	}
	if out.Format == audioformat.FormatPCM || out.Format == audioformat.FormatWAV {
		out.SampleRate = audioformat.DefaultSampleRate
	}
	return out
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(x *structure.Exchange) error {
	audio, err := structure.DecodeBase64("audio_data", gjson.GetBytes(x.Wire.Body, "audio_data").String())
	if err != nil {
		return err
	}
	return audioformat.SetSpeechAudio(x.Canonical, audio, requestedOutput(x.Call.Request).MediaType())
}

type speechResponse struct {
	AudioData string `json:"audio_data"`
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	audio, _, err := audioformat.SpeechAudio(x.Canonical)
	if err != nil {
		return err
	}
	return audioformat.SetJSON(x.Wire, speechResponse{AudioData: audioformat.Base64(audio)})
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
}
