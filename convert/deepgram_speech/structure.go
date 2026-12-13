// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package deepgramspeech provides deepgramspeech primitives.
package deepgramspeech

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/deepgram_speech."
	namespace = "deepgram"

	minSpeed = 0.7
	maxSpeed = 1.5
)

var linear16Rates = []int{8000, 16000, 24000, 32000, 48000}

var queryOptions = []string{"encoding", "container", "sample_rate", "bit_rate", "callback", "callback_method", "mip_opt_out", "tag"}

func upstreamQuery(want audioformat.SpeechOutput) map[string]string {
	rate := audioformat.DefaultSampleRate
	if slices.Contains(linear16Rates, want.SampleRate) {
		rate = want.SampleRate
	}
	switch want.Format {
	case audioformat.FormatOpus:
		return map[string]string{"encoding": "opus", "container": "ogg"}
	case audioformat.FormatFLAC:
		return map[string]string{"encoding": "flac"}
	case audioformat.FormatAAC:
		return map[string]string{"encoding": "aac"}
	case audioformat.FormatWAV:
		return map[string]string{"encoding": "linear16", "container": "wav", "sample_rate": strconv.Itoa(rate)}
	case audioformat.FormatPCM:
		return map[string]string{"encoding": "linear16", "container": "none", "sample_rate": strconv.Itoa(rate)}
	case audioformat.FormatMulaw:
		return map[string]string{"encoding": "mulaw", "container": "none", "sample_rate": "8000"}
	case audioformat.FormatAlaw:
		return map[string]string{"encoding": "alaw", "container": "none", "sample_rate": "8000"}
	}
	return map[string]string{"encoding": "mp3"}
}

func outputOf(q map[string]string) (audioformat.SpeechOutput, bool) {
	rate, _ := strconv.Atoi(q["sample_rate"])
	switch q["encoding"] {
	case "", "mp3":
		return audioformat.SpeechOutput{Format: audioformat.FormatMP3}, true
	case "opus":
		return audioformat.SpeechOutput{Format: audioformat.FormatOpus}, true
	case "flac":
		return audioformat.SpeechOutput{Format: audioformat.FormatFLAC}, true
	case "aac":
		return audioformat.SpeechOutput{Format: audioformat.FormatAAC}, true
	case "linear16":
		if rate == 0 {
			rate = audioformat.DefaultSampleRate
		}
		if q["container"] == "none" {
			return audioformat.SpeechOutput{Format: audioformat.FormatPCM, SampleRate: rate}, true
		}
		return audioformat.SpeechOutput{Format: audioformat.FormatWAV, SampleRate: rate}, true
	case "mulaw":
		return audioformat.SpeechOutput{Format: audioformat.FormatMulaw, SampleRate: audioformat.TelephonySampleRate}, true
	case "alaw":
		return audioformat.SpeechOutput{Format: audioformat.FormatAlaw, SampleRate: audioformat.TelephonySampleRate}, true
	}
	return audioformat.SpeechOutput{}, false
}

func speedModel(model string) bool {
	return strings.HasPrefix(model, "aura-2-") && (strings.HasSuffix(model, "-en") || strings.HasSuffix(model, "-es"))
}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)
	if err := x.Wire.Set("text", c.Get("text").String()); err != nil {
		return err
	}
	query := map[string]string{"encoding": "mp3"}
	if po.Get("encoding").Exists() {
		query = map[string]string{}
	} else if c.Get("outputFormat").Exists() {
		want, generic := audioformat.RequestedSpeech(c)
		if !generic {
			return audioformat.UnsupportedFormat(want.Format)
		}
		query = upstreamQuery(want)
	}
	for _, k := range queryOptions {
		if v := po.Get(k); v.Exists() && v.Type != gjson.Null {
			query[k] = v.String()
		}
	}
	if v := c.Get("speed"); v.Type == gjson.Number {
		speed := v.Float()
		clamped := math.Min(maxSpeed, math.Max(minSpeed, speed))
		switch {
		case !speedModel(x.Call.Model):
			x.Warn(structure.Warning{Type: "unsupported", Feature: "speed", Details: "Deepgram documents the speed option only for Aura-2 English and Spanish voices. It was ignored."})
		case clamped != speed:
			x.Warn(structure.Warning{Type: "unsupported", Feature: "speed", Details: fmt.Sprintf("Deepgram text-to-speech takes a speed from %v to %v. Using %v instead of %v.", minSpeed, maxSpeed, clamped, speed)})
			fallthrough
		default:
			query["speed"] = strconv.FormatFloat(clamped, 'f', -1, 64)
		}
	}
	for k, v := range query {
		x.Wire.Query.Set(k, v)
	}
	for _, f := range []string{"voice", "language", "instructions"} {
		if c.Get(f).Exists() {
			x.Warn(structure.Warning{Type: "unsupported", Feature: f, Details: "Deepgram text-to-speech selects the voice and language by model and has no " + f + " option."})
		}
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
	q := map[string]string{}
	for _, k := range queryOptions {
		if v := w.Query.Get(k); v != "" {
			q[k] = v
		}
	}
	out, ok := outputOf(q)
	if !ok {
		return fmt.Errorf("encoding %q is not a Deepgram speak encoding", q["encoding"])
	}
	if telephony(out.Format) && q["sample_rate"] != "" && q["sample_rate"] != strconv.Itoa(audioformat.TelephonySampleRate) {

		return &structure.UnsupportedError{Field: "sample_rate", Reason: q["encoding"] + " at " + q["sample_rate"] + " Hz can only be produced by Deepgram"}
	}
	if err := audioformat.SetRequestedSpeech(c, out); err != nil {
		return err
	}
	if v := w.Query.Get("speed"); v != "" {
		speed, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(speed) || math.IsInf(speed, 0) {
			return fmt.Errorf("speed %q is not a number", v)
		}
		if err := c.Set("speed", speed); err != nil {
			return err
		}
	}
	if len(q) == 0 {
		return nil
	}
	return c.Set("providerOptions."+namespace, q)
}

func requestedOutput(w *structure.Wire) audioformat.SpeechOutput {
	if w == nil {
		return audioformat.SpeechOutput{Format: audioformat.FormatMP3}
	}
	out, ok := outputOf(map[string]string{"encoding": w.Query.Get("encoding"), "container": w.Query.Get("container"), "sample_rate": w.Query.Get("sample_rate")})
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

func telephony(format string) bool {
	return format == audioformat.FormatMulaw || format == audioformat.FormatAlaw
}

const (
	wavFormatAlaw  = 6
	wavFormatMulaw = 7
)

func g711WAV(audio []byte, format string, sampleRate int) []byte {
	tag := uint16(wavFormatMulaw)
	if format == audioformat.FormatAlaw {
		tag = wavFormatAlaw
	}
	pad := len(audio) & 1
	out := make([]byte, 0, 58+len(audio)+pad)
	out = append(out, "RIFF"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(50+len(audio)+pad))
	out = append(out, "WAVEfmt "...)
	out = binary.LittleEndian.AppendUint32(out, 18)
	out = binary.LittleEndian.AppendUint16(out, tag)
	out = binary.LittleEndian.AppendUint16(out, 1)
	out = binary.LittleEndian.AppendUint32(out, uint32(sampleRate))
	out = binary.LittleEndian.AppendUint32(out, uint32(sampleRate))
	out = binary.LittleEndian.AppendUint16(out, 1)
	out = binary.LittleEndian.AppendUint16(out, 8)
	out = binary.LittleEndian.AppendUint16(out, 0)
	out = append(out, "fact"...)
	out = binary.LittleEndian.AppendUint32(out, 4)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(audio)))
	out = append(out, "data"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(audio)))
	out = append(out, audio...)
	if pad == 1 {
		out = append(out, 0)
	}
	return out
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	audio, mediaType, err := audioformat.SpeechAudio(x.Canonical)
	if err != nil {
		return err
	}
	out, _ := audioformat.ParseMediaType(mediaType)
	contentType := audioformat.PlainMediaType(mediaType)
	switch {
	case out.Format == audioformat.FormatPCM:
		contentType = "audio/l16;rate=" + strconv.Itoa(out.SampleRate)
	case telephony(out.Format):
		if x.Call.Request != nil && x.Call.Request.Query.Get("container") != "none" {
			audio, contentType = g711WAV(audio, out.Format, out.SampleRate), "audio/wav"
		} else {
			contentType = "audio/" + out.Format + ";rate=" + strconv.Itoa(out.SampleRate)
		}
	case out.Format == audioformat.FormatOpus:
		contentType = "audio/ogg;codecs=opus"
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
