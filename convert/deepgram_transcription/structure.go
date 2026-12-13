// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package deepgramtranscription provides deepgramtranscription primitives.
package deepgramtranscription

import (
	"fmt"
	"strconv"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/deepgram_transcription."
	namespace = "deepgram"
)

var queryOptions = []string{
	"smart_format", "punctuate", "paragraphs", "utterances", "utt_split", "profanity_filter", "redact", "numerals",
	"dictation", "measurements", "filler_words", "detect_language", "detect_entities", "summarize", "topics", "intents",
	"sentiment", "multichannel", "keyterm", "keywords", "search", "replace", "tag", "callback", "callback_method",
	"diarize_model",
}

// EncodeRequest encodes request into wire format.
// See https://developers.deepgram.com/docs/diarization
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)
	in, err := audioformat.ReadTranscriptionInput(c)
	if err != nil {
		return err
	}
	if err := in.RejectTranslation("Deepgram listen"); err != nil {
		return err
	}
	if in.HasAudio() {
		x.Wire.Binary = in.Audio
		x.Wire.Header.Set("Content-Type", in.MediaType)
	} else {
		if err := x.Wire.Set("url", in.AudioURL()); err != nil {
			return err
		}
		x.Wire.Header.Set("Content-Type", "application/json")
	}
	if l := in.Language(); l != "" {
		x.Wire.Query.Set("language", l)
	}
	if in.Diarize() {
		x.Wire.Query.Set("diarize_model", "latest")
	}
	if !po.Exists() {
		x.Wire.Query.Set("smart_format", "true")
		x.Wire.Query.Set("utterances", "true")
	}
	for _, k := range queryOptions {
		v := po.Get(k)
		switch {
		case v.IsArray():
			for _, it := range v.Array() {
				x.Wire.Query.Add(k, it.String())
			}
		case v.Exists() && v.Type != gjson.Null:
			x.Wire.Query.Set(k, v.String())
		}
	}
	if in.Prompt() != "" {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "prompt", Details: "Deepgram listen has no prompt; use keyterm instead."})
	}
	return nil
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	w := x.Wire
	opts := ext.TranscriptionOptions{TimestampGranularities: []ext.TranscriptionOptionsTimestampGranularities{ext.TranscriptionOptionsTimestampGranularitiesWord}}
	mediaType, filename := w.Header.Get("Content-Type"), ""
	if w.Binary == nil {
		address := w.Get("url")
		if address.Type != gjson.String || address.Str == "" {
			return fmt.Errorf("the request body is audio bytes or a JSON object with url")
		}
		opts.AudioURL = structure.Ptr(address.Str)
		mediaType, filename = "", audioformat.AddressFilename(address.Str)
	}
	audioformat.SetLanguage(x, &opts, w.Query.Get("language"))
	if v := w.Query.Get("diarize"); v != "" {
		d, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("diarize: %q is not a boolean", v)
		}
		opts.Diarize = structure.Ptr(d)
	}
	if w.Query.Get("diarize_model") != "" {

		opts.Diarize = structure.Ptr(true)
	}
	c := x.Canonical
	if err := audioformat.SetTranscriptionInput(c, w.Binary, mediaType, filename, opts); err != nil {
		return err
	}
	po := map[string]any{}
	for _, k := range queryOptions {
		switch vs := w.Query[k]; {
		case len(vs) > 1:
			po[k] = vs
		case len(vs) == 1:
			po[k] = vs[0]
		}
	}
	if len(po) == 0 {
		return nil
	}
	return c.Set("providerOptions."+namespace, po)
}

func speakerLabel(v gjson.Result) string {
	if v.Type != gjson.Number {
		return ""
	}
	return "speaker_" + strconv.FormatInt(v.Int(), 10)
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(x *structure.Exchange) error {
	w := gjson.ParseBytes(x.Wire.Body)
	channel := w.Get("results.channels.0")
	alt := channel.Get("alternatives.0")
	if alt.Get("transcript").Type != gjson.String {
		return fmt.Errorf("listen response: results.channels[0].alternatives[0].transcript is required")
	}
	t := audioformat.Transcript{Text: alt.Get("transcript").Str, Language: audioformat.ResultLanguage(channel.Get("detected_language").String())}
	if d := w.Get("metadata.duration"); d.Type == gjson.Number {
		t.Duration = structure.Ptr(d.Float())
	}
	for _, it := range alt.Get("words").Array() {
		word := it.Get("punctuated_word").String()
		if word == "" {
			word = it.Get("word").String()
		}
		t.Words = append(t.Words, audioformat.Span{Text: word, Start: it.Get("start").Float(), End: it.Get("end").Float(), Speaker: speakerLabel(it.Get("speaker"))})
	}
	for _, u := range w.Get("results.utterances").Array() {
		t.Segments = append(t.Segments, audioformat.Span{Text: u.Get("transcript").String(), Start: u.Get("start").Float(), End: u.Get("end").Float(), Speaker: speakerLabel(u.Get("speaker"))})
	}
	return audioformat.SetTranscript(x.Canonical, t)
}

type dgWord struct {
	Word           string  `json:"word"`
	PunctuatedWord string  `json:"punctuated_word"`
	Start          float64 `json:"start"`
	End            float64 `json:"end"`
	Confidence     float64 `json:"confidence"`
	Speaker        *int    `json:"speaker,omitempty"`
}

type dgAlternative struct {
	Transcript string   `json:"transcript"`
	Confidence float64  `json:"confidence"`
	Words      []dgWord `json:"words"`
}

type dgChannel struct {
	DetectedLanguage string          `json:"detected_language,omitempty"`
	Alternatives     []dgAlternative `json:"alternatives"`
}

type dgUtterance struct {
	ID         string  `json:"id"`
	Start      float64 `json:"start"`
	End        float64 `json:"end"`
	Confidence float64 `json:"confidence"`
	Channel    int     `json:"channel"`
	Transcript string  `json:"transcript"`
	Speaker    *int    `json:"speaker,omitempty"`
}

type dgMetadata struct {
	Duration float64 `json:"duration"`
	Channels int     `json:"channels"`
}

type dgResults struct {
	Channels   []dgChannel   `json:"channels"`
	Utterances []dgUtterance `json:"utterances,omitempty"`
}

type dgResponse struct {
	Metadata dgMetadata `json:"metadata"`
	Results  dgResults  `json:"results"`
}

func speakerOf(numbers map[string]int, label string) *int {
	if n, ok := numbers[label]; ok {
		return structure.Ptr(n)
	}
	return nil
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	t := audioformat.ReadTranscript(x.Canonical)
	words := t.Words
	if len(words) == 0 {
		words = t.Segments
	}
	numbers := audioformat.SpeakerNumbers(append(append([]audioformat.Span(nil), words...), t.Segments...))
	alt := dgAlternative{Transcript: t.Text, Words: []dgWord{}}
	for _, w := range words {
		alt.Words = append(alt.Words, dgWord{Word: w.Text, PunctuatedWord: w.Text, Start: w.Start, End: w.End, Speaker: speakerOf(numbers, w.Speaker)})
	}
	out := dgResponse{
		Metadata: dgMetadata{Duration: t.DurationOrEnd(), Channels: 1},
		Results:  dgResults{Channels: []dgChannel{{DetectedLanguage: t.Language, Alternatives: []dgAlternative{alt}}}},
	}
	for i, s := range t.Segments {
		out.Results.Utterances = append(out.Results.Utterances, dgUtterance{ID: fmt.Sprintf("utt_%d", i), Start: s.Start, End: s.End, Transcript: s.Text, Speaker: speakerOf(numbers, s.Speaker)})
	}
	return audioformat.SetJSON(x.Wire, out)
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
}
