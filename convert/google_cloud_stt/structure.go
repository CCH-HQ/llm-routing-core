// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package googlecloudstt provides googlecloudstt primitives.
package googlecloudstt

import (
	"encoding/base64"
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
	pkgPath            = "pkg/convert/google_cloud_stt."
	maxInlineAudioSize = 10 * 1024 * 1024
)

func option(c *structure.Doc, key string) gjson.Result {
	for _, ns := range []string{"googleVertex", "vertex", "google"} {
		if v := c.Get("providerOptions." + ns + "." + key); v.Exists() && v.Type != gjson.Null {
			return v
		}
	}
	return gjson.Result{}
}

func parseGoogleDuration(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if !strings.HasSuffix(s, "s") {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.TrimSuffix(s, "s"), 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func formatGoogleDuration(sec float64) string {
	return fmt.Sprintf("%.3fs", sec)
}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	in, err := audioformat.ReadTranscriptionInput(c)
	if err != nil {
		return err
	}
	if err := in.RejectTranslation("Google Cloud Speech-to-Text v2 recognize"); err != nil {
		return err
	}
	if in.HasAudio() {
		if len(in.Audio) > maxInlineAudioSize {
			return &structure.UnsupportedError{
				Field:  "audio",
				Reason: fmt.Sprintf("Cloud Speech-to-Text v2 synchronous inline audio limit is %d bytes, got %d bytes", maxInlineAudioSize, len(in.Audio)),
			}
		}
		if err := x.Wire.Set("content", base64.StdEncoding.EncodeToString(in.Audio)); err != nil {
			return err
		}
	} else {
		uri := strings.TrimSpace(in.AudioURL())
		if !strings.HasPrefix(uri, "gs://") {
			return &structure.UnsupportedError{
				Field:  "audio",
				Reason: "Cloud Speech-to-Text v2 uri only accepts gs:// Cloud Storage URIs",
			}
		}
		if err := x.Wire.Set("uri", uri); err != nil {
			return err
		}
	}

	langs := []string{"auto"}
	if lc := option(c, "languageCodes"); lc.IsArray() && len(lc.Array()) > 0 {
		langs = langs[:0]
		for _, item := range lc.Array() {
			if s := strings.TrimSpace(item.String()); s != "" {
				langs = append(langs, s)
			}
		}
	} else if l := in.Language(); l != "" {
		langs = []string{l}
	}

	features := map[string]any{
		"enableWordTimeOffsets":      true,
		"enableAutomaticPunctuation": true,
	}
	if v := option(c, "enableWordTimeOffsets"); v.IsBool() {
		features["enableWordTimeOffsets"] = v.Bool()
	}
	if v := option(c, "enableAutomaticPunctuation"); v.IsBool() {
		features["enableAutomaticPunctuation"] = v.Bool()
	}
	if in.Diarize() {
		features["diarizationConfig"] = map[string]any{}
	}
	if v := option(c, "features"); v.IsObject() {
		for k, val := range v.Map() {
			features[k] = json.RawMessage(val.Raw)
		}
	}

	model := strings.TrimSpace(x.Call.Model)
	if model == "" {
		model = "chirp_2"
	}
	cfg := map[string]any{
		"model":              model,
		"languageCodes":      langs,
		"autoDecodingConfig": map[string]any{},
		"features":           features,
	}
	if exp := option(c, "explicitDecodingConfig"); exp.IsObject() {
		delete(cfg, "autoDecodingConfig")
		cfg["explicitDecodingConfig"] = json.RawMessage(exp.Raw)
	}
	if in.Prompt() != "" {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "prompt", Details: "Cloud Speech-to-Text v2 uses adaptation phraseSets rather than freeform prompt."})
	}
	x.Wire.Header.Set("Content-Type", "application/json")
	return x.Wire.Set("config", cfg)
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	w := x.Wire
	hasContent := w.Get("content").Type == gjson.String && w.Get("content").Str != ""
	hasURI := w.Get("uri").Type == gjson.String && w.Get("uri").Str != ""
	if hasContent == hasURI {
		return fmt.Errorf("cloud stt recognize: exactly one of content or uri must be provided")
	}
	opts := ext.TranscriptionOptions{
		TimestampGranularities: []ext.TranscriptionOptionsTimestampGranularities{ext.TranscriptionOptionsTimestampGranularitiesWord},
	}
	if hasContent {
		rawAudio, err := base64.StdEncoding.DecodeString(w.Get("content").Str)
		if err != nil {
			return fmt.Errorf("cloud stt recognize: content is not valid base64: %w", err)
		}
		if err := x.Canonical.Set("audio", base64.StdEncoding.EncodeToString(rawAudio)); err != nil {
			return err
		}
		if err := x.Canonical.Set("mediaType", "audio/wav"); err != nil {
			return err
		}
	} else {
		uri := w.Get("uri").Str
		opts.AudioURL = structure.Ptr(uri)
		if err := x.Canonical.Set("audio", ""); err != nil {
			return err
		}
		if err := x.Canonical.Set("mediaType", "audio/wav"); err != nil {
			return err
		}
	}
	langs := w.Get("config.languageCodes").Array()
	if len(langs) > 0 && langs[0].Str != "" && langs[0].Str != "auto" {
		audioformat.SetLanguage(x, &opts, langs[0].Str)
	}
	if w.Get("config.features.diarizationConfig").Exists() {
		opts.Diarize = structure.Ptr(true)
	}
	if m := w.Get("config.model").String(); m != "" && x.Call.Model == "" {
		x.Call.Model = m
	}
	if err := x.Canonical.Set("ext.TranscriptionOptions", opts); err != nil {
		return err
	}
	po := map[string]json.RawMessage{}
	if len(langs) > 1 {
		po["languageCodes"] = json.RawMessage(w.Get("config.languageCodes").Raw)
	}
	if exp := w.Get("config.explicitDecodingConfig"); exp.IsObject() {
		po["explicitDecodingConfig"] = json.RawMessage(exp.Raw)
	}
	if len(po) > 0 {
		return x.Canonical.Set("providerOptions.googleVertex", po)
	}
	return nil
}

type sttWord struct {
	Word         string `json:"word"`
	StartOffset  string `json:"startOffset"`
	EndOffset    string `json:"endOffset"`
	SpeakerLabel string `json:"speakerLabel,omitempty"`
}

type sttAlternative struct {
	Transcript string    `json:"transcript"`
	Confidence float64   `json:"confidence,omitempty"`
	Words      []sttWord `json:"words,omitempty"`
}

type sttResult struct {
	Alternatives    []sttAlternative `json:"alternatives"`
	LanguageCode    string           `json:"languageCode,omitempty"`
	ResultEndOffset string           `json:"resultEndOffset,omitempty"`
}

type sttMetadata struct {
	TotalBilledDuration string `json:"totalBilledDuration,omitempty"`
}

type sttResponse struct {
	Results  []sttResult `json:"results"`
	Metadata sttMetadata `json:"metadata,omitempty"`
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(x *structure.Exchange) error {
	w := gjson.ParseBytes(x.Wire.Body)
	var parts []string
	var words, segments []audioformat.Span
	var detectedLang string
	var maxEnd float64

	for _, res := range w.Get("results").Array() {
		if detectedLang == "" {
			detectedLang = res.Get("languageCode").String()
		}
		alt := res.Get("alternatives.0")
		if !alt.Exists() {
			continue
		}
		tr := strings.TrimSpace(alt.Get("transcript").String())
		if tr != "" {
			parts = append(parts, tr)
		}
		var segStart, segEnd float64
		hasSeg := false
		for _, wd := range alt.Get("words").Array() {
			start, okS := parseGoogleDuration(wd.Get("startOffset").String())
			end, okE := parseGoogleDuration(wd.Get("endOffset").String())
			if !okS || !okE || wd.Get("word").String() == "" {
				continue
			}
			if !hasSeg {
				segStart = start
				hasSeg = true
			}
			segEnd = end
			if end > maxEnd {
				maxEnd = end
			}
			span := audioformat.Span{
				Text:    wd.Get("word").String(),
				Start:   start,
				End:     end,
				Speaker: wd.Get("speakerLabel").String(),
			}
			words = append(words, span)
			segments = append(segments, span)
		}
		if endOff, ok := parseGoogleDuration(res.Get("resultEndOffset").String()); ok && endOff > maxEnd {
			maxEnd = endOff
		}
		_ = segStart
		_ = segEnd
	}

	t := audioformat.Transcript{
		Text:     strings.Join(parts, " "),
		Language: audioformat.ResultLanguage(detectedLang),
		Words:    words,
		Segments: segments,
	}
	if billed, ok := parseGoogleDuration(w.Get("metadata.totalBilledDuration").String()); ok {
		t.Duration = structure.Ptr(billed)
	} else if maxEnd > 0 {
		t.Duration = structure.Ptr(maxEnd)
	}
	return audioformat.SetTranscript(x.Canonical, t)
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	t := audioformat.ReadTranscript(x.Canonical)
	spans := t.Words
	if len(spans) == 0 {
		spans = t.Segments
	}
	alt := sttAlternative{Transcript: t.Text}
	for _, s := range spans {
		alt.Words = append(alt.Words, sttWord{
			Word:         s.Text,
			StartOffset:  formatGoogleDuration(s.Start),
			EndOffset:    formatGoogleDuration(s.End),
			SpeakerLabel: s.Speaker,
		})
	}
	dur := t.DurationOrEnd()
	out := sttResponse{
		Results: []sttResult{{
			Alternatives:    []sttAlternative{alt},
			LanguageCode:    t.Language,
			ResultEndOffset: formatGoogleDuration(dur),
		}},
		Metadata: sttMetadata{TotalBilledDuration: formatGoogleDuration(dur)},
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
