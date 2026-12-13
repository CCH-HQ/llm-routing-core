// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package xaispeech provides xaispeech primitives.
package xaispeech

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/xai_speech."
	namespace = "xai"

	minSpeed = 0.7
	maxSpeed = 1.5

	maxTextChars = 60000
)

var codecs = []string{"mp3", "wav", "pcm", "mulaw", "alaw"}

var sampleRates = []int64{8000, 16000, 22050, 24000, 44100, 48000}

var contentTypes = map[string]string{
	audioformat.FormatMP3:   "audio/mpeg",
	audioformat.FormatWAV:   "audio/wav",
	audioformat.FormatPCM:   "audio/pcm",
	audioformat.FormatMulaw: "audio/basic",
	audioformat.FormatAlaw:  "audio/alaw",
}

var passthroughOptions = [][2]string{
	{"optimizeStreamingLatency", "optimize_streaming_latency"}, {"textNormalization", "text_normalization"},
	{"withTimestamps", "with_timestamps"}, {"replace", "replace"},
}

func upstreamCodec(x *structure.Exchange) (string, int) {
	c := x.Canonical
	f := c.Get("outputFormat")
	if !f.Exists() {
		return "mp3", 0
	}
	want, generic := audioformat.RequestedSpeech(c)
	switch {
	case slices.Contains(codecs, f.String()):
		return f.String(), want.SampleRate
	case generic:
		return "wav", want.SampleRate
	}
	x.Warn(structure.Warning{Type: "unsupported", Feature: "outputFormat", Details: fmt.Sprintf("Unsupported output format: %s. Using mp3 instead.", f.String())})
	return "mp3", 0
}

func nearestSampleRate(rate int64) int64 {
	nearest := sampleRates[0]
	for _, r := range sampleRates[1:] {
		if abs(r-rate) <= abs(nearest-rate) {
			nearest = r
		}
	}
	return nearest
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)
	text := c.Get("text").String()
	if n := utf8.RuneCountInString(text); n > maxTextChars {
		return &structure.UnsupportedError{Field: "text", Reason: fmt.Sprintf("xAI text-to-speech takes at most %d characters of text, and the request has %d", maxTextChars, n)}
	}
	codec, rate := upstreamCodec(x)
	if c.Get("instructions").Exists() {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "instructions", Details: "xAI speech models do not support the `instructions` option. Use xAI speech tags in `text` to control delivery."})
	}
	outputFormat := map[string]any{"codec": codec}
	sampleRate := int64(rate)
	if v := po.Get("sampleRate"); v.Type == gjson.Number {
		sampleRate = v.Int()
	}
	if sampleRate > 0 {
		nearest := nearestSampleRate(sampleRate)
		if nearest != sampleRate {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "sampleRate", Details: fmt.Sprintf("xAI text-to-speech has no %d Hz output. Using %d Hz instead.", sampleRate, nearest)})
		}
		outputFormat["sample_rate"] = nearest
	}
	if v := po.Get("bitRate"); v.Type == gjson.Number {
		if codec == "mp3" {
			outputFormat["bit_rate"] = v.Int()
		} else {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "providerOptions", Details: "xAI `bitRate` is supported only for mp3 output. It was ignored."})
		}
	}
	body := map[string]any{"text": text, "voice_id": "eve", "language": "auto", "output_format": outputFormat}
	if v := c.Get("voice"); v.Exists() {
		body["voice_id"] = v.String()
	}
	if v := c.Get("language"); v.Exists() {
		body["language"] = v.String()
	}
	if v := c.Get("speed"); v.Type == gjson.Number {
		speed := v.Float()
		if clamped := math.Min(maxSpeed, math.Max(minSpeed, speed)); clamped != speed {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "speed", Details: fmt.Sprintf("xAI text-to-speech takes a speed from %v to %v. Using %v instead of %v.", minSpeed, maxSpeed, clamped, speed)})
			body["speed"] = clamped
		} else {
			body["speed"] = v.Value()
		}
	}
	for _, o := range passthroughOptions {
		if v := po.Get(o[0]); v.Exists() && v.Type != gjson.Null {
			body[o[1]] = v.Value()
		}
	}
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
	if err := c.Set("text", w.Get("text").String()); err != nil {
		return err
	}
	for wire, canonical := range map[string]string{"voice_id": "voice", "language": "language", "speed": "speed"} {
		if v := w.Get(wire); v.Exists() && v.Type != gjson.Null {
			if err := c.SetRaw(canonical, []byte(v.Raw)); err != nil {
				return err
			}
		}
	}
	codec := "mp3"
	if v := w.Get("output_format.codec"); v.Type == gjson.String {
		codec = v.Str
	}
	rate := int(w.Get("output_format.sample_rate").Int())
	if (codec == audioformat.FormatMulaw || codec == audioformat.FormatAlaw) && rate != 0 && rate != audioformat.TelephonySampleRate {

		return &structure.UnsupportedError{Field: "output_format.sample_rate", Reason: fmt.Sprintf("%s at %d Hz can only be produced by xAI", codec, rate)}
	}
	if slices.Contains(audioformat.Formats, codec) {
		if err := audioformat.SetRequestedSpeech(c, audioformat.SpeechOutput{Format: codec, SampleRate: rate}); err != nil {
			return err
		}
	} else if err := c.Set("outputFormat", codec); err != nil {
		return err
	}
	opts := map[string]any{}
	if v := w.Get("output_format.sample_rate"); v.Exists() {
		opts["sampleRate"] = v.Int()
	}
	if v := w.Get("output_format.bit_rate"); v.Exists() {
		opts["bitRate"] = v.Int()
	}
	for _, o := range passthroughOptions {
		if v := w.Get(o[1]); v.Exists() && v.Type != gjson.Null {
			opts[o[0]] = v.Value()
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
	if v := w.Get("output_format.codec"); v.Type == gjson.String {
		out.Format = v.Str
	}
	out.SampleRate = int(w.Get("output_format.sample_rate").Int())
	if out.Format == audioformat.FormatPCM && out.SampleRate == 0 {
		out.SampleRate = audioformat.DefaultSampleRate
	}
	return out
}

type audioTimestamps struct {
	GraphChars []string     `json:"graphChars"`
	GraphTimes [][2]float64 `json:"graphTimes"`
}

type speechMetadata struct {
	Duration        json.RawMessage  `json:"duration,omitempty"`
	ContentType     string           `json:"contentType,omitempty"`
	AudioTimestamps *audioTimestamps `json:"audioTimestamps,omitempty"`
}

func readTimestamps(ts gjson.Result) (*audioTimestamps, error) {
	out := &audioTimestamps{GraphChars: []string{}, GraphTimes: [][2]float64{}}
	for _, ch := range ts.Get("graph_chars").Array() {
		out.GraphChars = append(out.GraphChars, ch.String())
	}
	for i, t := range ts.Get("graph_times").Array() {
		start, end := t.Get("start"), t.Get("end")
		if pair := t.Array(); t.IsArray() && len(pair) == 2 {
			start, end = pair[0], pair[1]
		}
		if start.Type != gjson.Number || end.Type != gjson.Number {
			return nil, fmt.Errorf("audio_timestamps.graph_times[%d] is neither [start, end] nor {start, end}", i)
		}
		out.GraphTimes = append(out.GraphTimes, [2]float64{start.Float(), end.Float()})
	}
	return out, nil
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(x *structure.Exchange) error {
	requested := requestedOutput(x.Call.Request)
	raw := x.Wire.Body
	if x.Wire.Binary != nil {
		timed := x.Call.Request != nil && x.Call.Request.Get("with_timestamps").Bool()
		if !timed || !gjson.ValidBytes(x.Wire.Binary) {
			return audioformat.SetSpeechAudio(x.Canonical, x.Wire.Binary, audioformat.UpstreamMediaType(x.Wire.Header.Get("Content-Type"), requested))
		}
		raw = x.Wire.Binary
	}
	w := gjson.ParseBytes(raw)
	audio, err := structure.DecodeBase64("audio", w.Get("audio").String())
	if err != nil {
		return err
	}
	if err := audioformat.SetSpeechAudio(x.Canonical, audio, audioformat.UpstreamMediaType(w.Get("content_type").String(), requested)); err != nil {
		return err
	}
	meta := speechMetadata{ContentType: w.Get("content_type").String()}
	if v := w.Get("duration"); v.Type == gjson.Number {
		meta.Duration = json.RawMessage(v.Raw)
	}
	if ts := w.Get("audio_timestamps"); ts.IsObject() {
		if meta.AudioTimestamps, err = readTimestamps(ts); err != nil {
			return err
		}
	}
	if meta.Duration == nil && meta.ContentType == "" && meta.AudioTimestamps == nil {
		return nil
	}
	return x.Canonical.Set("providerMetadata."+namespace, meta)
}

type clientTimestamps struct {
	GraphChars []string     `json:"graph_chars"`
	GraphTimes [][2]float64 `json:"graph_times"`
}

type timestampedSpeech struct {
	Audio           string            `json:"audio"`
	ContentType     string            `json:"content_type"`
	Duration        json.RawMessage   `json:"duration"`
	AudioTimestamps *clientTimestamps `json:"audio_timestamps,omitempty"`
}

func clientDuration(meta gjson.Result, audio []byte, out audioformat.SpeechOutput) (json.RawMessage, error) {
	if v := meta.Get("duration"); v.Type == gjson.Number {
		return json.RawMessage(v.Raw), nil
	}
	seconds, ok := audioSeconds(audio, out)
	if !ok {
		return nil, fmt.Errorf("xai speech response: the duration of the %s audio cannot be read", out.Format)
	}
	return json.Marshal(math.Round(seconds*1000) / 1000)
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
	if x.Call.Request == nil || !x.Call.Request.Get("with_timestamps").Bool() {
		audioformat.SetBinary(x.Wire, audio, contentType)
		return nil
	}
	meta := x.Canonical.Get("providerMetadata." + namespace)
	duration, err := clientDuration(meta, audio, out)
	if err != nil {
		return err
	}
	resp := timestampedSpeech{Audio: base64.StdEncoding.EncodeToString(audio), ContentType: contentType, Duration: duration}
	if ts := meta.Get("audioTimestamps"); ts.IsObject() {
		var read audioTimestamps
		if err := json.Unmarshal([]byte(ts.Raw), &read); err != nil {
			return fmt.Errorf("providerMetadata.%s.audioTimestamps: %w", namespace, err)
		}
		resp.AudioTimestamps = &clientTimestamps{GraphChars: read.GraphChars, GraphTimes: read.GraphTimes}
	}
	return audioformat.SetJSON(x.Wire, resp)
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
}
