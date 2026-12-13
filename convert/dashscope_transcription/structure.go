// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package dashscopetranscription provides dashscopetranscription primitives.
package dashscopetranscription

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/dashscope_transcription."
	namespace = "alibaba"
)

var languageHints = map[string]bool{"zh": true, "en": true, "ja": true, "yue": true, "ko": true, "de": true, "fr": true, "ru": true}

var parameterOptions = []string{"channel_id", "vocabulary_id", "disfluency_removal_enabled", "timestamp_alignment_enabled", "special_word_filter", "language_hints", "speaker_count"}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)
	in, err := audioformat.ReadTranscriptionInput(c)
	if err != nil {
		return err
	}
	if err := in.RejectTranslation("Paraformer recorded-file recognition"); err != nil {
		return err
	}
	address, err := in.RequireAudioURL("Paraformer recorded-file recognition")
	if err != nil {
		return err
	}
	if err := x.Wire.Set("input", map[string]any{"file_urls": []string{address}}); err != nil {
		return err
	}

	if l := in.PrimaryLanguage(x, "Paraformer language_hints", false); l != "" {
		if languageHints[l] {
			if err := x.Wire.Set("parameters.language_hints", []string{l}); err != nil {
				return err
			}
		} else {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "language", Details: "Paraformer language_hints has no " + l + "; the model detects the language."})
		}
	}
	if in.Diarize() {
		if err := x.Wire.Set("parameters.diarization_enabled", true); err != nil {
			return err
		}
	}
	for _, k := range parameterOptions {
		if v := po.Get(k); v.Exists() && v.Type != gjson.Null {
			if err := x.Wire.SetRaw("parameters."+k, []byte(v.Raw)); err != nil {
				return err
			}
		}
	}
	if in.Prompt() != "" {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "prompt", Details: "Paraformer has no prompt; use providerOptions.alibaba.vocabulary_id for hot words."})
	}
	return nil
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	w, c := x.Wire, x.Canonical
	urls := w.Get("input.file_urls")
	if !urls.IsArray() || len(urls.Array()) == 0 {
		return fmt.Errorf("input.file_urls is required")
	}
	if len(urls.Array()) > 1 {
		return &structure.UnsupportedError{Field: "input.file_urls", Reason: "Paraformer requests that list more than one file stay on DashScope"}
	}
	address := urls.Array()[0]
	if address.Type != gjson.String || address.Str == "" {
		return fmt.Errorf("input.file_urls: the address is not a string")
	}
	opts := ext.TranscriptionOptions{
		AudioURL:               structure.Ptr(address.Str),
		TimestampGranularities: []ext.TranscriptionOptionsTimestampGranularities{ext.TranscriptionOptionsTimestampGranularitiesWord, ext.TranscriptionOptionsTimestampGranularitiesSegment},
	}
	if hints := w.Get("parameters.language_hints").Array(); len(hints) == 1 && hints[0].Type == gjson.String {
		audioformat.SetLanguage(x, &opts, hints[0].Str)
	}
	if w.Get("parameters.diarization_enabled").Bool() {
		opts.Diarize = structure.Ptr(true)
	}
	if err := audioformat.SetTranscriptionInput(c, nil, "", audioformat.AddressFilename(address.Str), opts); err != nil {
		return err
	}
	po := map[string]any{}
	for _, k := range parameterOptions {
		if v := w.Get("parameters." + k); v.Exists() && v.Type != gjson.Null {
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
	transcripts := w.Get("transcripts")
	if !transcripts.IsArray() {
		return fmt.Errorf("paraformer result: transcripts is required")
	}
	var texts []string
	t := audioformat.Transcript{}
	for _, tr := range transcripts.Array() {
		if s := tr.Get("text").String(); s != "" {
			texts = append(texts, s)
		}
		for _, s := range tr.Get("sentences").Array() {
			t.Segments = append(t.Segments, audioformat.Span{Text: s.Get("text").String(), Start: millis(s.Get("begin_time")), End: millis(s.Get("end_time")), Speaker: speakerLabel(s.Get("speaker_id"))})
			for _, word := range s.Get("words").Array() {
				t.Words = append(t.Words, audioformat.Span{Text: strings.TrimSpace(word.Get("text").String() + word.Get("punctuation").String()), Start: millis(word.Get("begin_time")), End: millis(word.Get("end_time")), Speaker: speakerLabel(s.Get("speaker_id"))})
			}
		}
	}
	t.Text = strings.Join(texts, "\n")
	if d := w.Get("properties.original_duration_in_milliseconds"); d.Type == gjson.Number {
		t.Duration = structure.Ptr(d.Float() / 1000)
	}
	return audioformat.SetTranscript(x.Canonical, t)
}

func millis(v gjson.Result) float64 {
	return v.Float() / 1000
}

func speakerLabel(v gjson.Result) string {
	if v.Type != gjson.Number {
		return ""
	}
	return "speaker_" + strconv.FormatInt(v.Int(), 10)
}

type word struct {
	BeginTime   int64  `json:"begin_time"`
	EndTime     int64  `json:"end_time"`
	Text        string `json:"text"`
	Punctuation string `json:"punctuation"`
}

type sentence struct {
	BeginTime  int64  `json:"begin_time"`
	EndTime    int64  `json:"end_time"`
	Text       string `json:"text"`
	SentenceID int    `json:"sentence_id"`
	SpeakerID  *int   `json:"speaker_id,omitempty"`
	Words      []word `json:"words"`
}

type transcript struct {
	ChannelID       int        `json:"channel_id"`
	ContentDuration int64      `json:"content_duration_in_milliseconds"`
	Text            string     `json:"text"`
	Sentences       []sentence `json:"sentences"`
}

type properties struct {
	Channels         []int `json:"channels"`
	OriginalDuration int64 `json:"original_duration_in_milliseconds"`
}

type result struct {
	FileURL     string       `json:"file_url,omitempty"`
	Properties  properties   `json:"properties"`
	Transcripts []transcript `json:"transcripts"`
}

func toMillis(seconds float64) int64 {
	return audioformat.ToMillis(seconds)
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	t := audioformat.ReadTranscript(x.Canonical)
	segments := t.SentenceSegments()
	numbers := audioformat.SpeakerNumbers(segments)
	wordsBySegment := audioformat.AssignWordsToSegments(segments, t.Words)
	tr := transcript{Text: t.Text, ContentDuration: toMillis(t.DurationOrEnd()), Sentences: []sentence{}}
	for i, s := range segments {
		out := sentence{BeginTime: toMillis(s.Start), EndTime: toMillis(s.End), Text: s.Text, SentenceID: i + 1, Words: []word{}}
		if n, ok := numbers[s.Speaker]; ok {
			out.SpeakerID = structure.Ptr(n)
		}
		for _, w := range wordsBySegment[i] {
			out.Words = append(out.Words, word{BeginTime: toMillis(w.Start), EndTime: toMillis(w.End), Text: w.Text})
		}
		tr.Sentences = append(tr.Sentences, out)
	}
	fileURL := ""
	if x.Call.Request != nil {
		fileURL = x.Call.Request.Get("input.file_urls.0").String()
	}
	return audioformat.SetJSON(x.Wire, result{
		FileURL:     fileURL,
		Properties:  properties{Channels: []int{0}, OriginalDuration: toMillis(t.DurationOrEnd())},
		Transcripts: []transcript{tr},
	})
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
}
