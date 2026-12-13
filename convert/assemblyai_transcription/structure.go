// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package assemblyaitranscription provides assemblyaitranscription primitives.
package assemblyaitranscription

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/assemblyai_transcription."
	namespace = "assemblyai"

	legacyModel = "best"
)

var regionalLanguages = map[string]string{"en_au": "en-AU", "en_uk": "en-GB", "en_us": "en-US"}

func languageCode(x *structure.Exchange, in audioformat.TranscriptionInput) string {
	for code, tag := range regionalLanguages {
		if strings.EqualFold(tag, in.Language()) {
			return code
		}
	}
	return in.PrimaryLanguage(x, "AssemblyAI", false)
}

var bodyOptions = []string{
	"audio_start_from", "audio_end_at", "auto_chapters", "auto_highlights", "content_safety", "content_safety_confidence",
	"custom_spelling", "disfluencies", "entity_detection", "filter_profanity", "format_text", "iab_categories",
	"language_confidence_threshold", "language_detection", "language_detection_options", "multichannel", "punctuate",
	"redact_pii", "redact_pii_audio", "redact_pii_audio_quality", "redact_pii_policies", "redact_pii_sub", "sentiment_analysis",
	"speakers_expected", "speaker_options", "speech_threshold", "summarization", "summary_model", "summary_type",
	"keyterms_prompt", "temperature", "remove_audio_tags", "domain", "language_codes",
}

var resultOptions = []string{"language_codes", "speech_model", "speech_model_used", "speech_models"}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)
	in, err := audioformat.ReadTranscriptionInput(c)
	if err != nil {
		return err
	}
	if err := in.RejectTranslation("AssemblyAI"); err != nil {
		return err
	}
	address, err := in.RequireAudioURL("AssemblyAI")
	if err != nil {
		return err
	}
	body := map[string]any{"audio_url": address}
	model := x.Call.Model
	switch {
	case po.Get("speech_models").IsArray():
		var models []string
		if err := json.Unmarshal([]byte(po.Get("speech_models").Raw), &models); err != nil {
			return fmt.Errorf("speech_models: %w", err)
		}
		if model != "" && len(models) > 0 {
			models[0] = model
		}
		body["speech_models"] = models
	case po.Get("speech_model").Type == gjson.String:
		if model == "" {
			model = po.Get("speech_model").Str
		}
		body["speech_model"] = model
	case model == legacyModel:
		body["speech_model"] = model
	case model != "":
		body["speech_models"] = []string{model}
	}
	if l := languageCode(x, in); l != "" {
		body["language_code"] = l
	}
	if in.Diarize() {
		body["speaker_labels"] = true
	}
	if p := in.Prompt(); p != "" {
		body["prompt"] = p
	}
	for _, k := range bodyOptions {
		if v := po.Get(k); v.Exists() && v.Type != gjson.Null {
			body[k] = json.RawMessage(v.Raw)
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
	address := w.Get("audio_url")
	if address.Type != gjson.String || address.Str == "" {
		return fmt.Errorf("audio_url is required")
	}
	opts := ext.TranscriptionOptions{
		AudioURL:               structure.Ptr(address.Str),
		TimestampGranularities: []ext.TranscriptionOptionsTimestampGranularities{ext.TranscriptionOptionsTimestampGranularitiesWord},
	}
	if v := w.Get("language_code"); v.Type == gjson.String {
		code := v.Str
		if tag, ok := regionalLanguages[strings.ToLower(code)]; ok {
			code = tag
		}
		audioformat.SetLanguage(x, &opts, code)
	}
	if w.Get("speaker_labels").Bool() {
		opts.Diarize = structure.Ptr(true)
	}
	if v := w.Get("prompt"); v.Type == gjson.String && v.Str != "" {
		opts.Prompt = structure.Ptr(v.Str)
	}
	if err := audioformat.SetTranscriptionInput(c, nil, "", audioformat.AddressFilename(address.Str), opts); err != nil {
		return err
	}
	if err := audioformat.SetClientCallback(c, w.Get("webhook_url").String(), "webhook_url"); err != nil {
		return err
	}
	for _, k := range []string{"webhook_auth_header_name", "webhook_auth_header_value"} {
		if w.Get(k).Exists() {
			x.Warn(structure.Warning{Type: "unsupported", Feature: k, Details: "the webhook authentication header is not carried; the gateway does not call the client's webhook with it."})
		}
	}
	po := map[string]any{}
	for _, k := range []string{"speech_model", "speech_models"} {
		if value := w.Get(k); value.Exists() && value.Type != gjson.Null {
			po[k] = json.RawMessage(value.Raw)
		}
	}
	for _, k := range bodyOptions {
		if v := w.Get(k); v.Exists() && v.Type != gjson.Null {
			po[k] = json.RawMessage(v.Raw)
		}
	}
	if len(po) == 0 {
		return nil
	}
	return c.Set("providerOptions."+namespace, po)
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(x *structure.Exchange) error {
	w := gjson.ParseBytes(x.Wire.Body)
	if w.Get("status").String() == "error" {
		return fmt.Errorf("assemblyai transcript failed: %s", w.Get("error").String())
	}
	t := audioformat.Transcript{Text: w.Get("text").String(), Language: audioformat.ResultLanguage(w.Get("language_code").String())}
	if d := w.Get("audio_duration"); d.Type == gjson.Number {
		t.Duration = structure.Ptr(d.Float())
	}
	for _, u := range w.Get("utterances").Array() {
		t.Segments = append(t.Segments, audioformat.Span{Text: u.Get("text").String(), Start: u.Get("start").Float() / 1000, End: u.Get("end").Float() / 1000, Speaker: speakerLabel(u.Get("speaker").String())})
	}
	for _, word := range w.Get("words").Array() {
		t.Words = append(t.Words, audioformat.Span{Text: word.Get("text").String(), Start: word.Get("start").Float() / 1000, End: word.Get("end").Float() / 1000, Speaker: speakerLabel(word.Get("speaker").String())})
	}
	if err := audioformat.SetTranscript(x.Canonical, t); err != nil {
		return err
	}
	for _, key := range resultOptions {
		if value := w.Get(key); value.Exists() {
			if err := x.Canonical.SetRaw("providerMetadata.assemblyai."+key, []byte(value.Raw)); err != nil {
				return err
			}
		}
	}
	return nil
}

func speakerLabel(speaker string) string {
	if speaker == "" {
		return ""
	}
	return "speaker_" + speaker
}

func letterOf(label string) string {
	if letter, ok := strings.CutPrefix(label, "speaker_"); ok && len(letter) == 1 && letter[0] >= 'A' && letter[0] <= 'Z' {
		return letter
	}
	return ""
}

func speakerLetter(n int) string {
	return string(rune('A' + n%26))
}

type word struct {
	Text       string  `json:"text"`
	Start      int64   `json:"start"`
	End        int64   `json:"end"`
	Confidence float64 `json:"confidence"`
	Speaker    *string `json:"speaker"`
}

type utterance struct {
	Text       string  `json:"text"`
	Start      int64   `json:"start"`
	End        int64   `json:"end"`
	Confidence float64 `json:"confidence"`
	Speaker    string  `json:"speaker"`
	Words      []word  `json:"words"`
}

type transcript struct {
	ID                          string      `json:"id"`
	SpeechModel                 *string     `json:"speech_model"`
	LanguageModel               string      `json:"language_model"`
	AcousticModel               string      `json:"acoustic_model"`
	Status                      string      `json:"status"`
	Text                        string      `json:"text"`
	LanguageCode                *string     `json:"language_code,omitempty"`
	LanguageConfidenceThreshold *float64    `json:"language_confidence_threshold"`
	LanguageConfidence          *float64    `json:"language_confidence"`
	AudioDuration               int64       `json:"audio_duration"`
	Words                       []word      `json:"words"`
	Utterances                  []utterance `json:"utterances,omitempty"`
}

const defaultModel = "assemblyai_default"

func toMillis(seconds float64) int64 {
	return audioformat.ToMillis(seconds)
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	t := audioformat.ReadTranscript(x.Canonical)
	words := t.Words
	if len(words) == 0 {
		words = t.Segments
	}
	spoken := append(append([]audioformat.Span(nil), t.Segments...), words...)
	numbers := audioformat.SpeakerNumbers(spoken)

	lettered := !slices.ContainsFunc(spoken, func(s audioformat.Span) bool { return s.Speaker != "" && letterOf(s.Speaker) == "" })
	speakerOf := func(label string) *string {
		if letter := letterOf(label); lettered && letter != "" {
			return structure.Ptr(letter)
		}
		if n, ok := numbers[label]; ok {
			return structure.Ptr(speakerLetter(n))
		}
		return nil
	}
	out := transcript{Status: "completed", LanguageModel: defaultModel, AcousticModel: defaultModel, Text: t.Text, AudioDuration: audioformat.CeilSeconds(t.DurationOrEnd()), Words: []word{}}
	if t.Language != "" {
		out.LanguageCode = structure.Ptr(t.Language)
	}
	for _, w := range words {
		out.Words = append(out.Words, word{Text: w.Text, Start: toMillis(w.Start), End: toMillis(w.End), Speaker: speakerOf(w.Speaker)})
	}
	for _, s := range t.Segments {
		u := utterance{Text: s.Text, Start: toMillis(s.Start), End: toMillis(s.End), Words: []word{}}
		if sp := speakerOf(s.Speaker); sp != nil {
			u.Speaker = *sp
		}
		out.Utterances = append(out.Utterances, u)
	}
	if err := audioformat.SetJSON(x.Wire, out); err != nil {
		return err
	}
	meta := x.Canonical.Get("providerMetadata." + namespace)
	for _, key := range resultOptions {
		if value := meta.Get(key); value.Exists() {
			if err := x.Wire.SetRaw(key, []byte(value.Raw)); err != nil {
				return err
			}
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
