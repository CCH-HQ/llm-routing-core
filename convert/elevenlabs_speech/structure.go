// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package elevenlabsspeech provides elevenlabsspeech primitives.
package elevenlabsspeech

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/elevenlabs_speech."
	namespace = "elevenlabs"
)

const defaultOutputFormat = "mp3_44100_128"

var pcmRates = []int{8000, 16000, 22050, 24000, 32000, 44100, 48000}

var bodyOptions = []string{
	"voice_settings", "seed", "previous_text", "next_text", "previous_request_ids", "next_request_ids",
	"apply_text_normalization", "apply_language_text_normalization", "pronunciation_dictionary_locators", "use_pvc_as_ivc",
}

var queryOptions = []string{"enable_logging", "optimize_streaming_latency"}

func outputOf(outputFormat string) (audioformat.SpeechOutput, bool) {
	codec, rest, _ := strings.Cut(outputFormat, "_")
	rateText, _, _ := strings.Cut(rest, "_")
	rate, err := strconv.Atoi(rateText)
	if err != nil {
		return audioformat.SpeechOutput{}, false
	}
	switch codec {
	case "mp3":
		return audioformat.SpeechOutput{Format: audioformat.FormatMP3}, true
	case "opus":
		return audioformat.SpeechOutput{Format: audioformat.FormatOpus}, true
	case "pcm":
		return audioformat.SpeechOutput{Format: audioformat.FormatPCM, SampleRate: rate}, true
	case "wav":
		return audioformat.SpeechOutput{Format: audioformat.FormatWAV, SampleRate: rate}, true
	case "ulaw":
		return audioformat.SpeechOutput{Format: audioformat.FormatMulaw, SampleRate: audioformat.TelephonySampleRate}, true
	case "alaw":
		return audioformat.SpeechOutput{Format: audioformat.FormatAlaw, SampleRate: audioformat.TelephonySampleRate}, true
	}
	return audioformat.SpeechOutput{}, false
}

func rateOrDefault(want int) int {
	if slices.Contains(pcmRates, want) {
		return want
	}
	return audioformat.DefaultSampleRate
}

func upstreamOutputFormat(x *structure.Exchange) (string, error) {
	c := x.Canonical
	if v := c.Get("providerOptions." + namespace + ".outputFormat"); v.Type == gjson.String {
		return v.Str, nil
	}
	if !c.Get("outputFormat").Exists() {
		return defaultOutputFormat, nil
	}
	want, generic := audioformat.RequestedSpeech(c)
	if !generic {
		return "", audioformat.UnsupportedFormat(want.Format)
	}
	switch want.Format {
	case audioformat.FormatMP3:
		return defaultOutputFormat, nil
	case audioformat.FormatOpus:
		return "opus_48000_64", nil
	case audioformat.FormatWAV:
		if want.SampleRate == 0 {
			return "wav_24000", nil
		}
		return "wav_" + strconv.Itoa(rateOrDefault(want.SampleRate)), nil
	case audioformat.FormatMulaw:
		return "ulaw_8000", nil
	case audioformat.FormatAlaw:
		return "alaw_8000", nil
	case audioformat.FormatPCM:
		return "pcm_" + strconv.Itoa(rateOrDefault(want.SampleRate)), nil
	}
	return "pcm_24000", nil
}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)
	voice := c.Get("voice").String()
	if voice == "" {
		return &structure.UnsupportedError{Field: "voice", Reason: "ElevenLabs text-to-speech needs a voice_id"}
	}
	outputFormat, err := upstreamOutputFormat(x)
	if err != nil {
		return err
	}
	x.Wire.PathParams["voice_id"] = voice
	x.Wire.Query.Set("output_format", outputFormat)
	for _, k := range queryOptions {
		if v := po.Get(k); v.Exists() && v.Type != gjson.Null {
			x.Wire.Query.Set(k, v.String())
		}
	}
	if err := x.Wire.Set("text", c.Get("text").String()); err != nil {
		return err
	}
	if v := c.Get("language"); v.Type == gjson.String && v.Str != "auto" {
		if err := x.Wire.Set("language_code", v.Str); err != nil {
			return err
		}
	}
	for _, k := range bodyOptions {
		if v := po.Get(k); v.Exists() && v.Type != gjson.Null {
			if err := x.Wire.SetRaw(k, []byte(v.Raw)); err != nil {
				return err
			}
		}
	}
	if v := c.Get("speed"); v.Exists() && v.Type != gjson.Null {
		if err := x.Wire.SetRaw("voice_settings.speed", []byte(v.Raw)); err != nil {
			return err
		}
	}
	if v := c.Get("instructions"); v.Exists() && v.Type != gjson.Null {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "instructions", Details: "ElevenLabs text-to-speech has no instructions field; use audio tags in the text to control delivery."})
	}
	return nil
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	w, c := x.Wire, x.Canonical
	text := w.Get("text")
	if text.Type != gjson.String {
		return fmt.Errorf("text must be a string")
	}
	if err := c.Set("text", text.Str); err != nil {
		return err
	}
	if voice := w.PathParams["voice_id"]; voice != "" {
		if err := c.Set("voice", voice); err != nil {
			return err
		}
	}
	if v := w.Get("language_code"); v.Type == gjson.String {
		if err := c.Set("language", v.Str); err != nil {
			return err
		}
	}
	if v := w.Get("voice_settings.speed"); v.Type == gjson.Number {
		if err := c.SetRaw("speed", []byte(v.Raw)); err != nil {
			return err
		}
	}
	outputFormat := w.Query.Get("output_format")
	if outputFormat == "" {
		outputFormat = defaultOutputFormat
	}
	out, ok := outputOf(outputFormat)
	if !ok {
		return fmt.Errorf("output_format %q is not an ElevenLabs output format", outputFormat)
	}
	if err := audioformat.SetRequestedSpeech(c, out); err != nil {
		return err
	}
	opts := map[string]any{"outputFormat": outputFormat}
	for _, k := range bodyOptions {
		if v := w.Get(k); v.Exists() && v.Type != gjson.Null {
			opts[k] = json.RawMessage(v.Raw)
		}
	}
	for _, k := range queryOptions {
		if v := w.Query.Get(k); v != "" {
			opts[k] = v
		}
	}
	return c.Set("providerOptions."+namespace, opts)
}

func requestedOutput(w *structure.Wire) audioformat.SpeechOutput {
	if w == nil {
		return audioformat.SpeechOutput{Format: audioformat.FormatMP3}
	}
	f := w.Query.Get("output_format")
	if f == "" {
		f = defaultOutputFormat
	}
	out, ok := outputOf(f)
	if !ok {
		return audioformat.SpeechOutput{Format: audioformat.FormatMP3}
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
	audioformat.SetBinary(x.Wire, audio, audioformat.PlainMediaType(mediaType))
	return nil
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
}
