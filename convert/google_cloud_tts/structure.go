// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package googlecloudtts provides googlecloudtts primitives.
package googlecloudtts

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath        = "pkg/convert/google_cloud_tts."
	defaultVoice   = "Kore"
	defaultLang    = "en-US"
	chirp3HDInfix  = "Chirp3-HD"
	maxInputBytes  = 5000
	maxPromptBytes = 4000
	minSpeed       = 0.25
	maxSpeed       = 2.0
)

func option(c *structure.Doc, key string) gjson.Result {
	for _, ns := range []string{"googleVertex", "vertex", "google"} {
		if v := c.Get("providerOptions." + ns + "." + key); v.Exists() && v.Type != gjson.Null {
			return v
		}
	}
	return gjson.Result{}
}

func audioEncodingFor(want audioformat.SpeechOutput) (string, string) {
	switch want.Format {
	case audioformat.FormatMP3:
		return "MP3", "audio/mpeg"
	case audioformat.FormatOpus:
		return "OGG_OPUS", "audio/ogg"
	case audioformat.FormatPCM:
		return "PCM", "audio/pcm;rate=24000"
	case audioformat.FormatMulaw:
		return "MULAW", "audio/basic"
	case audioformat.FormatAlaw:
		return "ALAW", "audio/alaw"
	case audioformat.FormatAAC:
		return "M4A", "audio/aac"
	default:

		return "LINEAR16", "audio/wav"
	}
}

func formatOfEncoding(enc string, sampleRate int) audioformat.SpeechOutput {
	switch strings.ToUpper(strings.TrimSpace(enc)) {
	case "MP3":
		return audioformat.SpeechOutput{Format: audioformat.FormatMP3, SampleRate: sampleRate}
	case "OGG_OPUS":
		return audioformat.SpeechOutput{Format: audioformat.FormatOpus, SampleRate: sampleRate}
	case "PCM":
		if sampleRate == 0 {
			sampleRate = 24000
		}
		return audioformat.SpeechOutput{Format: audioformat.FormatPCM, SampleRate: sampleRate}
	case "MULAW":
		return audioformat.SpeechOutput{Format: audioformat.FormatMulaw, SampleRate: sampleRate}
	case "ALAW":
		return audioformat.SpeechOutput{Format: audioformat.FormatAlaw, SampleRate: sampleRate}
	case "M4A":
		return audioformat.SpeechOutput{Format: audioformat.FormatAAC, SampleRate: sampleRate}
	default:
		return audioformat.SpeechOutput{Format: audioformat.FormatWAV, SampleRate: sampleRate}
	}
}

func stripScriptSubtag(bcp47 string) string {
	parts := strings.Split(strings.TrimSpace(bcp47), "-")
	if len(parts) < 2 {
		return strings.TrimSpace(bcp47)
	}
	var kept []string
	for i, p := range parts {
		if i > 0 && len(p) == 4 {

			continue
		}
		kept = append(kept, p)
	}
	return strings.Join(kept, "-")
}

func composeVoice(voice, lang, model string) map[string]any {
	v := strings.TrimSpace(voice)
	if v == "" {
		v = defaultVoice
	}
	l := stripScriptSubtag(lang)
	var voiceName string
	if strings.Contains(v, chirp3HDInfix) {
		voiceName = v
		prefix := strings.TrimSuffix(strings.SplitN(v, chirp3HDInfix, 2)[0], "-")
		if l == "" {
			if prefix != "" {
				l = stripScriptSubtag(prefix)
			} else {
				l = defaultLang
			}
		}
	} else {
		if l == "" {
			l = defaultLang
		}
		if strings.Contains(v, "-") && len(strings.Split(v, "-")) >= 3 {
			voiceName = v
		} else if strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "gemini-") {
			voiceName = v
		} else {
			voiceName = l + "-" + chirp3HDInfix + "-" + v
		}
	}
	out := map[string]any{"languageCode": l, "name": voiceName}
	if m := strings.TrimSpace(model); strings.HasPrefix(strings.ToLower(m), "gemini-") {
		out["modelName"] = m
	}
	return out
}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	text := c.Get("text").String()
	ssmlOpt := option(c, "ssml")
	hasSSML := ssmlOpt.Type == gjson.String && ssmlOpt.Str != ""
	if !hasSSML && text == "" {
		return &structure.UnsupportedError{
			Field:  "text",
			Reason: "Cloud Text-to-Speech requires non-empty input.text or input.ssml",
		}
	}
	if len(text) > maxInputBytes {
		return &structure.UnsupportedError{
			Field:  "text",
			Reason: fmt.Sprintf("Cloud Text-to-Speech input is %d UTF-8 bytes, maximum is %d bytes", len(text), maxInputBytes),
		}
	}
	input := map[string]any{"text": text}
	if hasSSML {
		delete(input, "text")
		input["ssml"] = ssmlOpt.Str
	}
	if inst := c.Get("instructions").String(); inst != "" {
		if len(inst) > maxPromptBytes || len(inst)+len(text) > 8000 {
			x.AuditLossy("instructions", "Cloud Text-to-Speech prompt exceeds byte limit; omitted")
		} else {
			input["prompt"] = inst
		}
	}
	want, generic := audioformat.RequestedSpeech(c)
	if c.Get("outputFormat").Exists() && !generic {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "outputFormat", Details: "Unsupported output format; using LINEAR16 (WAV)."})
	}
	enc, _ := audioEncodingFor(want)
	audioCfg := map[string]any{"audioEncoding": enc}
	if want.SampleRate > 0 {
		audioCfg["sampleRateHertz"] = want.SampleRate
	}
	if sp := c.Get("speed"); sp.Type == gjson.Number {
		rate := sp.Float()
		switch {
		case rate < minSpeed:
			x.AuditTransformed("speed", fmt.Sprintf("Cloud Text-to-Speech speakingRate minimum is %.2f; %.2f raised to %.2f", minSpeed, rate, minSpeed))
			rate = minSpeed
		case rate > maxSpeed:
			x.AuditTransformed("speed", fmt.Sprintf("Cloud Text-to-Speech speakingRate maximum is %.1f; %.2f lowered to %.1f", maxSpeed, rate, maxSpeed))
			rate = maxSpeed
		}
		audioCfg["speakingRate"] = rate
	}
	if pitch := option(c, "pitch"); pitch.Type == gjson.Number {
		p := min(20.0, max(-20.0, pitch.Float()))
		audioCfg["pitch"] = p
	}
	if gain := option(c, "volumeGainDb"); gain.Type == gjson.Number {
		g := min(16.0, max(-96.0, gain.Float()))
		audioCfg["volumeGainDb"] = g
	}
	voice := composeVoice(c.Get("voice").String(), c.Get("language").String(), x.Call.Model)
	if gender := option(c, "ssmlGender"); gender.Type == gjson.String && gender.Str != "" {
		voice["ssmlGender"] = gender.Str
	}
	if err := x.Wire.Set("input", input); err != nil {
		return err
	}
	if err := x.Wire.Set("voice", voice); err != nil {
		return err
	}
	if err := x.Wire.Set("audioConfig", audioCfg); err != nil {
		return err
	}
	if adv := option(c, "advancedVoiceOptions"); adv.IsObject() {
		if err := x.Wire.SetRaw("advancedVoiceOptions", []byte(adv.Raw)); err != nil {
			return err
		}
	}
	return nil
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	w := x.Wire
	rawText := w.Get("input.text")
	rawSSML := w.Get("input.ssml")
	rawMarkup := w.Get("input.markup")
	hasText := rawText.Type == gjson.String && rawText.Str != ""
	hasSSML := rawSSML.Type == gjson.String && rawSSML.Str != ""
	hasMarkup := rawMarkup.Type == gjson.String && rawMarkup.Str != ""
	count := 0
	for _, set := range []bool{hasText, hasSSML, hasMarkup} {
		if set {
			count++
		}
	}
	if count > 1 {
		return &structure.UnsupportedError{
			Field:  "input",
			Reason: "Cloud Text-to-Speech SynthesisInput accepts exactly one of input.text, input.ssml, or input.markup",
		}
	}
	if count == 0 {
		return &structure.UnsupportedError{
			Field:  "input",
			Reason: "Cloud Text-to-Speech SynthesisInput requires non-empty input.text, input.ssml, or input.markup",
		}
	}
	text := rawText.String()
	po := map[string]json.RawMessage{}
	if !hasText {
		if hasSSML {
			text = rawSSML.Str
			po["ssml"] = json.RawMessage(rawSSML.Raw)
		} else if hasMarkup {
			text = rawMarkup.Str
		}
	}
	if err := x.Canonical.Set("text", text); err != nil {
		return err
	}
	if prompt := w.Get("input.prompt"); prompt.Type == gjson.String && prompt.Str != "" {
		if err := x.Canonical.Set("instructions", prompt.Str); err != nil {
			return err
		}
	}
	if name := w.Get("voice.name"); name.Type == gjson.String && name.Str != "" {
		if err := x.Canonical.Set("voice", name.Str); err != nil {
			return err
		}
	}
	if lang := w.Get("voice.languageCode"); lang.Type == gjson.String && lang.Str != "" {
		if err := x.Canonical.Set("language", lang.Str); err != nil {
			return err
		}
	}
	if rate := w.Get("audioConfig.speakingRate"); rate.Type == gjson.Number {
		if err := x.Canonical.SetRaw("speed", []byte(rate.Raw)); err != nil {
			return err
		}
	}
	enc := w.Get("audioConfig.audioEncoding").String()
	sr := int(w.Get("audioConfig.sampleRateHertz").Int())
	outFmt := formatOfEncoding(enc, sr)
	if err := x.Canonical.Set("outputFormat", outFmt.Format); err != nil {
		return err
	}
	if err := x.Canonical.Set("ext.AudioOutputRequest.format", outFmt.Format); err != nil {
		return err
	}
	if outFmt.SampleRate > 0 {
		if err := x.Canonical.Set("ext.AudioOutputRequest.sampleRate", outFmt.SampleRate); err != nil {
			return err
		}
	}
	for _, kv := range [][2]string{
		{"pitch", "audioConfig.pitch"},
		{"volumeGainDb", "audioConfig.volumeGainDb"},
		{"ssmlGender", "voice.ssmlGender"},
		{"advancedVoiceOptions", "advancedVoiceOptions"},
	} {
		if v := w.Get(kv[1]); v.Exists() && v.Type != gjson.Null {
			po[kv[0]] = json.RawMessage(v.Raw)
		}
	}
	if len(po) > 0 {
		return x.Canonical.Set("providerOptions.googleVertex", po)
	}
	return nil
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(x *structure.Exchange) error {
	w := gjson.ParseBytes(x.Wire.Body)
	b64 := w.Get("audioContent").String()
	if b64 == "" {
		return fmt.Errorf("cloud tts response: audioContent is missing or empty")
	}
	audio, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return fmt.Errorf("cloud tts response: audioContent is not valid base64: %w", err)
	}
	out := audioformat.SpeechOutput{Format: audioformat.FormatWAV}
	if x.Call.Request != nil {
		enc := x.Call.Request.Get("audioConfig.audioEncoding").String()
		sr := int(x.Call.Request.Get("audioConfig.sampleRateHertz").Int())
		out = formatOfEncoding(enc, sr)
	}
	return audioformat.SetSpeechAudio(x.Canonical, audio, out.MediaType())
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	audio, _, err := audioformat.SpeechAudio(x.Canonical)
	if err != nil {
		return err
	}
	return audioformat.SetJSON(x.Wire, map[string]string{
		"audioContent": base64.StdEncoding.EncodeToString(audio),
	})
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
}
