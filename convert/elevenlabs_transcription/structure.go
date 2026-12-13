// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package elevenlabstranscription provides elevenlabstranscription primitives.
package elevenlabstranscription

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/elevenlabs_transcription."
	namespace = "elevenlabs"
)

var formOptions = []string{
	"tag_audio_events", "num_speakers", "diarization_threshold", "file_format", "temperature", "seed", "use_multi_channel",
	"webhook", "webhook_id", "no_verbatim", "detect_speaker_roles", "keyterms", "entity_detection", "entity_redaction",
	"entity_redaction_mode", "multichannel_output_style", "use_speaker_library", "numbers_format", "secondary_language_codes",
	"infer_speaker_names",
}

var listOptions = []string{"keyterms", "entity_detection", "entity_redaction", "secondary_language_codes"}

const (
	addressField           = "source_url"
	deprecatedAddressField = "cloud_storage_url"
)

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)
	in, err := audioformat.ReadTranscriptionInput(c)
	if err != nil {
		return err
	}
	if err := in.RejectTranslation("ElevenLabs speech-to-text"); err != nil {
		return err
	}
	form := &structure.Form{}
	if in.HasAudio() {
		form.AddFile("file", structure.FormFile{Filename: in.Filename(), MediaType: in.MediaType, Data: in.Audio})
	} else {
		form.Add(addressField, in.AudioURL())
	}

	if l := in.PrimaryLanguage(x, "ElevenLabs speech-to-text", false); l != "" {
		form.Add("language_code", l)
	}
	if in.Diarize() {
		form.Add("diarize", "true")
	}
	granularity := "word"
	if v := po.Get("timestamps_granularity"); v.Type == gjson.String {
		granularity = v.Str
	}
	form.Add("timestamps_granularity", granularity)
	for _, k := range formOptions {
		v := po.Get(k)
		switch {
		case v.IsArray():
			for _, it := range v.Array() {
				form.Add(k, it.String())
			}
		case v.Exists() && v.Type != gjson.Null:
			form.Add(k, v.String())
		}
	}
	if in.Prompt() != "" {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "prompt", Details: "ElevenLabs speech-to-text has no prompt; use keyterms instead."})
	}
	x.Wire.Form = form
	return nil
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	f := x.Wire.Form
	if f == nil {
		return fmt.Errorf("speech-to-text requests are multipart/form-data")
	}
	opts := ext.TranscriptionOptions{TimestampGranularities: []ext.TranscriptionOptionsTimestampGranularities{ext.TranscriptionOptionsTimestampGranularitiesWord}}
	var file structure.FormFile
	if files := f.Files("file"); len(files) > 0 {
		file = files[0]
	} else {
		address, _ := f.Value(addressField)
		if address == "" {
			address, _ = f.Value(deprecatedAddressField)
		}
		if address == "" {
			return fmt.Errorf("one of file and source_url is required")
		}
		opts.AudioURL = structure.Ptr(address)
		file.Filename = audioformat.AddressFilename(address)
	}
	if v, ok := f.Value("language_code"); ok {
		audioformat.SetLanguage(x, &opts, v)
	}
	if v, ok := f.Value("diarize"); ok {
		d, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("diarize: %q is not a boolean", v)
		}
		opts.Diarize = structure.Ptr(d)
	}
	c := x.Canonical
	if err := audioformat.SetTranscriptionInput(c, file.Data, file.MediaType, file.Filename, opts); err != nil {
		return err
	}
	po := map[string]any{}
	if v, ok := f.Value("timestamps_granularity"); ok {
		po["timestamps_granularity"] = v
	}
	for _, k := range formOptions {
		switch vs := f.Values(k); {
		case len(vs) > 1 || slices.Contains(listOptions, k):
			if len(vs) > 0 {
				po[k] = vs
			}
		case len(vs) == 1:
			po[k] = vs[0]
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
	t := audioformat.Transcript{Language: audioformat.ResultLanguage(w.Get("language_code").String())}
	if d := w.Get("audio_duration_secs"); d.Type == gjson.Number {
		t.Duration = structure.Ptr(d.Float())
	}
	if channels := w.Get("transcripts"); channels.IsArray() {
		// Separate channels have independent timelines and speaker identifiers.
		// Keep their native shape for ElevenLabs consumers.
		if x.Call.ClientCodec != "" && x.Call.ClientCodec != "elevenlabs_transcription" {
			return &structure.UnsupportedError{Field: "transcripts", Reason: "a separate transcript per audio channel cannot be represented as a single transcript"}
		}
		var texts []string
		for _, channel := range channels.Array() {
			if channel.Get("text").Type != gjson.String {
				return fmt.Errorf("speech-to-text response: each channel requires text")
			}
			texts = append(texts, channel.Get("text").Str)
		}
		t.Text = strings.Join(texts, "\n")
		if err := audioformat.SetTranscript(x.Canonical, t); err != nil {
			return err
		}
		return x.Canonical.SetRaw("providerMetadata.elevenlabs.multichannel", []byte(w.Raw))
	}
	if w.Get("text").Type != gjson.String {
		return fmt.Errorf("speech-to-text response: text is required")
	}
	t.Text = w.Get("text").Str
	names := w.Get("speaker_names")
	for _, it := range w.Get("words").Array() {
		if it.Get("type").String() != "word" {
			continue
		}
		speaker := it.Get("speaker_id").String()
		t.Words = append(t.Words, audioformat.Span{Text: it.Get("text").String(), Start: it.Get("start").Float(), End: it.Get("end").Float(), Speaker: speaker})
	}
	if err := audioformat.SetTranscript(x.Canonical, t); err != nil {
		return err
	}
	if names.Exists() {
		return x.Canonical.SetRaw("providerMetadata.elevenlabs.speaker_names", []byte(names.Raw))
	}
	return nil
}

type elevenWord struct {
	Text      string  `json:"text"`
	Type      string  `json:"type"`
	Start     float64 `json:"start"`
	End       float64 `json:"end"`
	SpeakerID *string `json:"speaker_id,omitempty"`
	Logprob   float64 `json:"logprob"`
}

type elevenTranscript struct {
	LanguageCode        string          `json:"language_code"`
	LanguageProbability float64         `json:"language_probability"`
	Text                string          `json:"text"`
	Words               []elevenWord    `json:"words"`
	AudioDurationSecs   *float64        `json:"audio_duration_secs,omitempty"`
	SpeakerNames        json.RawMessage `json:"speaker_names,omitempty"`
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	meta := x.Canonical.Get("providerMetadata." + namespace)
	if channels := meta.Get("multichannel"); channels.IsObject() {
		return audioformat.SetJSON(x.Wire, json.RawMessage(channels.Raw))
	}
	t := audioformat.ReadTranscript(x.Canonical)
	t.Language = audioformat.ISO3Language(t.Language)
	out := elevenTranscript{LanguageCode: t.Language, Text: t.Text, Words: []elevenWord{}, AudioDurationSecs: t.Duration}
	spans := t.Words
	if len(spans) == 0 {
		spans = t.Segments
	}
	for _, s := range spans {
		word := elevenWord{Text: s.Text, Type: "word", Start: s.Start, End: s.End}
		if s.Speaker != "" {
			word.SpeakerID = structure.Ptr(s.Speaker)
		}
		out.Words = append(out.Words, word)
	}
	if names := meta.Get("speaker_names"); names.Exists() {
		out.SpeakerNames = json.RawMessage(names.Raw)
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
