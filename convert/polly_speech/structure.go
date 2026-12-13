// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package pollyspeech provides pollyspeech primitives.
package pollyspeech

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/polly_speech."
	namespace = "polly"

	maxTotalChars = 6000

	maxLexicons = 5
)

var (
	validEngines   = []string{"standard", "neural", "long-form", "generative"}
	mp3VorbisRates = []int{8000, 16000, 22050, 24000}
	opusRates      = []int{8000, 16000, 24000}
	pcmRates       = []int{8000, 16000}

	pollyLanguageAliases = map[string]string{
		"en": "en-US", "en-us": "en-US", "en-gb": "en-GB", "en-au": "en-AU", "en-in": "en-IN",
		"zh": "cmn-CN", "zh-cn": "cmn-CN", "cmn-cn": "cmn-CN", "yue-cn": "yue-CN",
		"ja": "ja-JP", "ja-jp": "ja-JP", "ko": "ko-KR", "ko-kr": "ko-KR",
		"fr": "fr-FR", "fr-fr": "fr-FR", "fr-ca": "fr-CA",
		"de": "de-DE", "de-de": "de-DE", "es": "es-ES", "es-es": "es-ES", "es-us": "es-US", "es-mx": "es-MX",
		"it": "it-IT", "it-it": "it-IT", "pt": "pt-BR", "pt-br": "pt-BR", "pt-pt": "pt-PT",
		"ru": "ru-RU", "ru-ru": "ru-RU", "ar": "arb", "hi": "hi-IN", "tr": "tr-TR", "nl": "nl-NL", "pl": "pl-PL", "sv": "sv-SE",
	}

	validPollyLanguageCodes = map[string]bool{
		"arb": true, "cmn-CN": true, "cy-GB": true, "da-DK": true, "de-DE": true, "de-AT": true, "de-CH": true,
		"en-AU": true, "en-GB": true, "en-GB-WLS": true, "en-IN": true, "en-NZ": true, "en-US": true, "en-ZA": true,
		"es-ES": true, "es-MX": true, "es-US": true, "fi-FI": true, "fr-BE": true, "fr-CA": true, "fr-FR": true,
		"hi-IN": true, "is-IS": true, "it-IT": true, "ja-JP": true, "ko-KR": true, "nb-NO": true, "nl-BE": true,
		"nl-NL": true, "pl-PL": true, "pt-BR": true, "pt-PT": true, "ro-RO": true, "ru-RU": true, "sv-SE": true,
		"tr-TR": true, "ca-ES": true, "cs-CZ": true, "yue-CN": true, "ar-AE": true, "en-IE": true, "en-SG": true,
	}
)

func resolveEngine(model string, po gjson.Result) string {
	if e := po.Get("Engine"); e.Type == gjson.String && slices.Contains(validEngines, e.Str) {
		return e.Str
	}
	if e := po.Get("engine"); e.Type == gjson.String && slices.Contains(validEngines, e.Str) {
		return e.Str
	}
	m := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(model)), "polly-")
	if slices.Contains(validEngines, m) {
		return m
	}
	return "neural"
}

func normalizeLanguageCode(lang string) (string, bool) {
	lang = strings.TrimSpace(lang)
	if lang == "" || lang == "auto" {
		return "", true
	}
	if validPollyLanguageCodes[lang] {
		return lang, true
	}
	if mapped, ok := pollyLanguageAliases[strings.ToLower(lang)]; ok {
		return mapped, true
	}
	return "", false
}

func upstreamFormatAndRate(x *structure.Exchange) (string, string, error) {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)
	if f := po.Get("OutputFormat"); f.Type == gjson.String && f.Str != "" {
		if f.Str == "json" {
			return "", "", &structure.UnsupportedError{Field: "OutputFormat", Reason: "Amazon Polly OutputFormat=json returns speech marks metadata, not synthesized audio"}
		}
		sr := po.Get("SampleRate").String()
		return f.Str, sr, nil
	}
	if !c.Get("outputFormat").Exists() {
		return "mp3", "", nil
	}
	want, generic := audioformat.RequestedSpeech(c)
	if !generic {
		return "", "", audioformat.UnsupportedFormat(want.Format)
	}
	switch want.Format {
	case audioformat.FormatMP3:
		if slices.Contains(mp3VorbisRates, want.SampleRate) {
			return "mp3", strconv.Itoa(want.SampleRate), nil
		}
		return "mp3", "", nil
	case audioformat.FormatOpus:
		rate := 24000
		if slices.Contains(opusRates, want.SampleRate) {
			rate = want.SampleRate
		}
		return "ogg_opus", strconv.Itoa(rate), nil
	case audioformat.FormatMulaw, audioformat.FormatAlaw:
		return "pcm", "8000", nil
	default:
		rate := 16000
		if slices.Contains(pcmRates, want.SampleRate) {
			rate = want.SampleRate
		}
		return "pcm", strconv.Itoa(rate), nil
	}
}

func outputOf(outputFormat, sampleRate string) (audioformat.SpeechOutput, bool) {
	rate, _ := strconv.Atoi(sampleRate)
	switch outputFormat {
	case "", "mp3":
		return audioformat.SpeechOutput{Format: audioformat.FormatMP3, SampleRate: rate}, true
	case "ogg_opus":
		return audioformat.SpeechOutput{Format: audioformat.FormatOpus, SampleRate: rate}, true
	case "ogg_vorbis":
		return audioformat.SpeechOutput{Format: "ogg_vorbis", SampleRate: rate}, true
	case "pcm":
		if rate == 0 {
			rate = 16000
		}
		return audioformat.SpeechOutput{Format: audioformat.FormatPCM, SampleRate: rate}, true
	}
	return audioformat.SpeechOutput{}, false
}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)

	text := c.Get("text").String()
	if text == "" {
		return &structure.UnsupportedError{Field: "text", Reason: "Amazon Polly SynthesizeSpeech requires non-empty Text"}
	}
	if utf8.RuneCountInString(text) > maxTotalChars {
		return &structure.UnsupportedError{Field: "text", Reason: "Amazon Polly SynthesizeSpeech Text exceeds 6000-character synchronous limit"}
	}

	voice := c.Get("voice").String()
	if v := po.Get("VoiceId"); voice == "" && v.Type == gjson.String {
		voice = v.Str
	}
	if voice == "" {
		return &structure.UnsupportedError{Field: "voice", Reason: "Amazon Polly SynthesizeSpeech requires VoiceId"}
	}

	outFmt, sampleRate, err := upstreamFormatAndRate(x)
	if err != nil {
		return err
	}

	if err := x.Wire.Set("Text", text); err != nil {
		return err
	}
	if err := x.Wire.Set("VoiceId", voice); err != nil {
		return err
	}
	if err := x.Wire.Set("OutputFormat", outFmt); err != nil {
		return err
	}
	if err := x.Wire.Set("Engine", resolveEngine(x.Call.Model, po)); err != nil {
		return err
	}
	if sampleRate != "" {
		if err := x.Wire.Set("SampleRate", sampleRate); err != nil {
			return err
		}
	}

	if v := po.Get("LanguageCode"); v.Type == gjson.String && v.Str != "" {
		if err := x.Wire.Set("LanguageCode", v.Str); err != nil {
			return err
		}
	} else if v := c.Get("language"); v.Type == gjson.String && v.Str != "" {
		if lc, ok := normalizeLanguageCode(v.Str); ok {
			if lc != "" {
				if err := x.Wire.Set("LanguageCode", lc); err != nil {
					return err
				}
			}
		} else {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "language", Details: fmt.Sprintf("Amazon Polly does not recognize LanguageCode %q; omitted so VoiceId determines language.", v.Str)})
		}
	}

	if tt := po.Get("TextType"); tt.Type == gjson.String && (tt.Str == "text" || tt.Str == "ssml") {
		if err := x.Wire.Set("TextType", tt.Str); err != nil {
			return err
		}
	}
	if lex := po.Get("LexiconNames"); lex.IsArray() {
		var names []string
		for _, item := range lex.Array() {
			if s := strings.TrimSpace(item.String()); s != "" {
				names = append(names, s)
			}
		}
		if len(names) > maxLexicons {
			names = names[:maxLexicons]
			x.Warn(structure.Warning{Type: "other", Feature: "LexiconNames", Details: "LexiconNames trimmed to Polly maximum of 5 items"})
		}
		if len(names) > 0 {
			if err := x.Wire.Set("LexiconNames", names); err != nil {
				return err
			}
		}
	}

	if c.Get("speed").Exists() {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "speed", Details: "Amazon Polly SynthesizeSpeech has no JSON speed parameter; use SSML <prosody rate>."})
	}
	if c.Get("instructions").Exists() {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "instructions", Details: "Amazon Polly SynthesizeSpeech does not support style instructions."})
	}
	return nil
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	w, c := x.Wire, x.Canonical
	text := w.Get("Text")
	if text.Type != gjson.String || text.Str == "" {
		return fmt.Errorf("polly Text must be a non-empty string")
	}
	if err := c.Set("text", text.Str); err != nil {
		return err
	}
	voice := w.Get("VoiceId")
	if voice.Type != gjson.String || voice.Str == "" {
		return fmt.Errorf("VoiceId must be a non-empty string")
	}
	if err := c.Set("voice", voice.Str); err != nil {
		return err
	}

	outFmt := w.Get("OutputFormat").String()
	if outFmt == "json" {
		return &structure.UnsupportedError{Field: "OutputFormat", Reason: "Amazon Polly OutputFormat=json speech marks cannot be converted as audio"}
	}
	sampleRate := w.Get("SampleRate").String()
	out, ok := outputOf(outFmt, sampleRate)
	if !ok {
		return fmt.Errorf("OutputFormat %q is not an Amazon Polly audio format", outFmt)
	}
	if out.Format == "ogg_vorbis" {
		if err := c.Set("outputFormat", "ogg_vorbis"); err != nil {
			return err
		}
	} else if err := audioformat.SetRequestedSpeech(c, out); err != nil {
		return err
	}

	if lc := w.Get("LanguageCode"); lc.Type == gjson.String && lc.Str != "" {
		if err := c.Set("language", lc.Str); err != nil {
			return err
		}
	}

	opts := map[string]any{}
	if outFmt != "" {
		opts["OutputFormat"] = outFmt
	}
	if sampleRate != "" {
		opts["SampleRate"] = sampleRate
	}
	for _, k := range []string{"Engine", "LanguageCode", "TextType"} {
		if v := w.Get(k); v.Type == gjson.String && v.Str != "" {
			opts[k] = v.Str
		}
	}
	if lex := w.Get("LexiconNames"); lex.IsArray() {
		var names []string
		for _, item := range lex.Array() {
			if item.Type == gjson.String {
				names = append(names, item.Str)
			}
		}
		if len(names) > 0 {
			opts["LexiconNames"] = names
		}
	}
	if len(opts) > 0 {
		return c.Set("providerOptions."+namespace, opts)
	}
	return nil
}

func requestedOutput(w *structure.Wire) audioformat.SpeechOutput {
	if w == nil {
		return audioformat.SpeechOutput{Format: audioformat.FormatMP3}
	}
	out, ok := outputOf(w.Get("OutputFormat").String(), w.Get("SampleRate").String())
	if !ok || out.Format == "ogg_vorbis" {
		return audioformat.SpeechOutput{Format: audioformat.FormatMP3}
	}
	return out
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(x *structure.Exchange) error {
	ct := x.Wire.Header.Get("Content-Type")
	reqOut := requestedOutput(x.Call.Request)
	var mediaType string
	switch reqOut.Format {
	case audioformat.FormatPCM:
		rate := reqOut.SampleRate
		if rate == 0 {
			rate = 16000
		}
		mediaType = fmt.Sprintf("audio/pcm;rate=%d", rate)
	case audioformat.FormatOpus:
		mediaType = "audio/ogg;codecs=opus"
	default:
		mediaType = audioformat.UpstreamMediaType(ct, reqOut)
	}
	return audioformat.SetSpeechAudio(x.Canonical, x.Wire.Binary, mediaType)
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	audio, mediaType, err := audioformat.SpeechAudio(x.Canonical)
	if err != nil {
		return err
	}
	out, _ := audioformat.ParseMediaType(mediaType)
	contentType := audioformat.PlainMediaType(mediaType)
	switch out.Format {
	case audioformat.FormatPCM:
		contentType = "audio/pcm"
	case audioformat.FormatOpus:
		contentType = "audio/ogg"
	case audioformat.FormatMP3:
		contentType = "audio/mpeg"
	}
	audioformat.SetBinary(x.Wire, audio, contentType)
	if x.Call.Request != nil {
		if txt := x.Call.Request.Get("Text"); txt.Type == gjson.String {
			x.Wire.Header.Set("x-amzn-RequestCharacters", strconv.Itoa(utf8.RuneCountInString(txt.Str)))
		}
	}
	return nil
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
}
