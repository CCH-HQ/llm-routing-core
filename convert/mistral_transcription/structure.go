// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package mistraltranscription provides mistraltranscription primitives.
package mistraltranscription

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/mistral_transcription."
	namespace = "mistral"
)

var voxtral2Models = map[string]bool{"voxtral-mini-2602": true, "voxtral-small-2507": true}

// EncodeRequest encodes request into wire format.
// See https://docs.mistral.ai/studio/audio/speech-to-text/transcribe-files
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)
	in, err := audioformat.ReadTranscriptionInput(c)
	if err != nil {
		return err
	}
	if err := in.RejectTranslation("Mistral transcription"); err != nil {
		return err
	}
	form := &structure.Form{}
	if in.HasAudio() {
		form.AddFile("file", structure.FormFile{Filename: in.Filename(), MediaType: in.MediaType, Data: in.Audio})
	} else {
		form.Add("file_url", in.AudioURL())
	}
	if l := in.PrimaryLanguage(x, "Mistral transcription", true); l != "" {
		form.Add("language", l)
	}
	if in.Diarize() {
		form.Add("diarize", "true")
	}
	if voxtral2Models[x.Call.Model] {
		segment := false
		for _, g := range in.Options.TimestampGranularities {
			form.Add("timestamp_granularities", string(g))
			segment = segment || g == ext.TranscriptionOptionsTimestampGranularitiesSegment
		}
		if in.Diarize() && !segment {
			form.Add("timestamp_granularities", string(ext.TranscriptionOptionsTimestampGranularitiesSegment))
		}
	} else {
		if in.Diarize() || len(in.Options.TimestampGranularities) > 0 {
			form.Add("timestamp_granularities", string(ext.TranscriptionOptionsTimestampGranularitiesSegment))
		}
		if in.WantsWords() {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "timestampGranularities", Details: "Mistral model " + x.Call.Model + " has no word-level timestamps; segment timestamps are requested instead."})
		}
	}
	for _, it := range po.Get("context_bias").Array() {
		form.Add("context_bias", it.String())
	}
	if refs := po.Get("speaker_references"); refs.Exists() && refs.Type != gjson.Null {
		if err := checkSpeakerReferences(refs.Raw, in.Diarize()); err != nil {
			return err
		}
		form.Add("speaker_references", refs.Raw)
	}
	if v := po.Get("temperature"); v.Type == gjson.Number {
		form.Add("temperature", v.Raw)
	}
	if in.Prompt() != "" {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "prompt", Details: "Mistral transcription has no prompt; use context_bias instead."})
	}
	x.Wire.Form = form
	return nil
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	f := x.Wire.Form
	if f == nil {
		return fmt.Errorf("transcription requests are multipart/form-data")
	}
	opts := ext.TranscriptionOptions{}
	var file structure.FormFile
	if files := f.Files("file"); len(files) > 0 {
		file = files[0]
	} else if address, _ := f.Value("file_url"); address != "" {
		opts.AudioURL = structure.Ptr(address)
		file.Filename = audioformat.AddressFilename(address)
	} else if id, _ := f.Value("file_id"); id != "" {
		return &structure.UnsupportedError{Field: "file_id", Reason: "Mistral transcription requests that name a file uploaded to Mistral can only go to Mistral"}
	} else {
		return fmt.Errorf("one of file, file_url and file_id is required")
	}
	if v, ok := f.Value("language"); ok {
		audioformat.SetLanguage(x, &opts, v)
	}
	if v, ok := f.Value("diarize"); ok {
		d, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("diarize: %q is not a boolean", v)
		}
		opts.Diarize = structure.Ptr(d)
	}
	for _, g := range f.Values("timestamp_granularities") {
		granularity := ext.TranscriptionOptionsTimestampGranularities(g)
		if !granularity.Valid() {
			return fmt.Errorf("timestamp_granularities: unknown value %q", g)
		}
		opts.TimestampGranularities = append(opts.TimestampGranularities, granularity)
	}
	c := x.Canonical
	if err := audioformat.SetTranscriptionInput(c, file.Data, file.MediaType, file.Filename, opts); err != nil {
		return err
	}
	po := map[string]any{}
	if v := f.Values("context_bias"); len(v) > 0 {
		po["context_bias"] = v
	}
	if v := f.Values("speaker_references"); len(v) > 0 {
		if len(v) != 1 {
			return fmt.Errorf("speaker_references requires a single JSON object")
		}
		if err := checkSpeakerReferences(v[0], opts.Diarize != nil && *opts.Diarize); err != nil {
			return err
		}
		po["speaker_references"] = json.RawMessage(v[0])
	}
	if v, ok := f.Value("temperature"); ok {
		if !json.Valid([]byte(v)) {
			return fmt.Errorf("temperature: %q is not a number", v)
		}
		po["temperature"] = json.RawMessage(v)
	}
	if len(po) == 0 {
		return nil
	}
	return c.Set("providerOptions."+namespace, po)
}

func checkSpeakerReferences(raw string, diarize bool) error {
	refs := gjson.Parse(raw)
	if !gjson.Valid(raw) || !refs.IsObject() {
		return fmt.Errorf("speaker_references must be an object of speaker names and audio strings")
	}
	for _, value := range refs.Map() {
		if value.Type != gjson.String {
			return fmt.Errorf("speaker_references values must be strings")
		}
		if !diarize {
			return fmt.Errorf("speaker_references requires diarize=true")
		}
	}
	return nil
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(x *structure.Exchange) error {
	w := gjson.ParseBytes(x.Wire.Body)
	if w.Get("text").Type != gjson.String {
		return fmt.Errorf("transcription response: text is required")
	}
	return audioformat.SetTranscript(x.Canonical, transcriptOf(w))
}

func transcriptOf(w gjson.Result) audioformat.Transcript {
	t := audioformat.Transcript{Text: w.Get("text").String(), Language: audioformat.ResultLanguage(w.Get("language").String())}
	if u := w.Get("usage"); u.IsObject() {
		t.Usage = json.RawMessage(u.Raw)
		if s := u.Get("prompt_audio_seconds"); s.Type == gjson.Number {
			t.Duration = structure.Ptr(s.Float())
		}
	}
	for _, s := range w.Get("segments").Array() {
		t.Segments = append(t.Segments, segmentSpan(s))
	}
	return t
}

type mistralSegment struct {
	Type      string   `json:"type"`
	Text      string   `json:"text"`
	Start     *float64 `json:"start"`
	End       *float64 `json:"end"`
	SpeakerID *string  `json:"speaker_id,omitempty"`
}

func segmentSpan(s gjson.Result) audioformat.Span {
	start, end := s.Get("start"), s.Get("end")
	return audioformat.Span{Text: s.Get("text").String(), Start: start.Float(), End: end.Float(), StartUnknown: start.Type == gjson.Null, EndUnknown: end.Type == gjson.Null, Speaker: s.Get("speaker_id").String()}
}

type mistralUsage struct {
	PromptAudioSeconds  *int64          `json:"prompt_audio_seconds,omitempty"`
	PromptTokensDetails json.RawMessage `json:"prompt_tokens_details,omitempty"`
	ServiceTier         *string         `json:"service_tier,omitempty"`
	PromptTokens        int64           `json:"prompt_tokens"`
	CompletionTokens    int64           `json:"completion_tokens"`
	TotalTokens         int64           `json:"total_tokens"`
}

type mistralTranscript struct {
	Model    string           `json:"model"`
	Text     string           `json:"text"`
	Language *string          `json:"language"`
	Segments []mistralSegment `json:"segments"`
	Usage    mistralUsage     `json:"usage"`
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	return audioformat.SetJSON(x.Wire, clientTranscript(x.Call.Model, audioformat.ReadTranscript(x.Canonical)))
}

func clientTranscript(model string, t audioformat.Transcript) mistralTranscript {
	out := mistralTranscript{Model: model, Text: t.Text, Segments: []mistralSegment{}}
	if t.Language != "" {
		out.Language = structure.Ptr(t.Language)
	}
	for _, s := range t.SpeakerSegments() {
		seg := mistralSegment{Type: "transcription_segment", Text: s.Text, Start: s.StartTime(), End: s.EndTime()}
		if s.Speaker != "" {
			seg.SpeakerID = structure.Ptr(s.Speaker)
		}
		out.Segments = append(out.Segments, seg)
	}
	out.Usage = clientUsage(t)
	return out
}

// clientUsage copies usage that is already in Mistral's shape. Mistral usage
// with a field of the wrong type keeps the token counts that read as numbers,
// and any usage that is not Mistral's reports the audio duration instead.
func clientUsage(t audioformat.Transcript) mistralUsage {
	var u mistralUsage
	if doc := gjson.ParseBytes(t.Usage); doc.IsObject() && doc.Get("prompt_tokens").Exists() {
		if json.Unmarshal(t.Usage, &u) == nil {
			return u
		}
		u = mistralUsage{}
		u.PromptTokens, u.CompletionTokens, u.TotalTokens, _ = audioformat.TokenUsage(t.Usage)
	}
	if d := t.DurationOrEnd(); d > 0 {
		u.PromptAudioSeconds = structure.Ptr(audioformat.CeilSeconds(d))
	}
	return u
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
}
