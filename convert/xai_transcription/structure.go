// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package xaitranscription provides xaitranscription primitives.
package xaitranscription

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
	pkgPath   = "pkg/convert/xai_transcription."
	namespace = "xai"
)

var fields = [][2]string{
	{"audioFormat", "audio_format"}, {"sampleRate", "sample_rate"}, {"language", "language"}, {"format", "format"},
	{"multichannel", "multichannel"}, {"channels", "channels"}, {"diarize", "diarize"}, {"fillerWords", "filler_words"},
	{"vadThreshold", "vad_threshold"},
}

const sampleRateAlias = "sample_rate_hertz"

// EncodeRequest encodes request into wire format.
// See https://docs.x.ai/developers/rest-api-reference/inference/voice
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)
	in, err := audioformat.ReadTranscriptionInput(c)
	if err != nil {
		return err
	}
	if err := in.RejectTranslation("xAI speech-to-text"); err != nil {
		return err
	}
	form := &structure.Form{}
	language := ""
	if v := po.Get("language"); v.Exists() && v.Type != gjson.Null {
		language = v.String()
	} else {

		language = in.PrimaryLanguage(x, "xAI speech-to-text", false)
	}
	for _, f := range fields {
		v := po.Get(f[0])
		switch {
		case f[1] == "language":
			if language != "" {
				form.Add("language", language)
			}
		case f[1] == "format" && v.String() == "true" && language == "":

			x.Warn(structure.Warning{Type: "unsupported", Feature: "format", Details: "xAI text formatting requires a language; format is not sent."})
		case v.Exists() && v.Type != gjson.Null:
			form.Add(f[1], v.String())
		case f[1] == "diarize" && in.Diarize():
			form.Add("diarize", "true")
		}
	}
	if k := po.Get("keyterm"); k.Exists() {
		if k.IsArray() {
			for _, it := range k.Array() {
				form.Add("keyterm", it.String())
			}
		} else {
			form.Add("keyterm", k.String())
		}
	}
	if in.HasAudio() {
		form.AddFile("file", structure.FormFile{Filename: in.Filename(), MediaType: in.MediaType, Data: in.Audio})
	} else {
		form.Add("url", in.AudioURL())
	}
	if in.Prompt() != "" {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "prompt", Details: "xAI speech-to-text has no prompt; use keyterm instead."})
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
	} else if address, _ := f.Value("url"); address != "" {
		opts.AudioURL = structure.Ptr(address)
		file.Filename = audioformat.AddressFilename(address)
	} else {
		return fmt.Errorf("either file or url is required")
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
	c := x.Canonical
	if err := audioformat.SetTranscriptionInput(c, file.Data, file.MediaType, file.Filename, opts); err != nil {
		return err
	}
	po := map[string]any{}
	for _, fd := range fields {
		if v, ok := f.Value(fd[1]); ok {
			po[fd[0]] = v
		}
	}
	if _, ok := po["sampleRate"]; !ok {
		if v, ok := f.Value(sampleRateAlias); ok {
			po["sampleRate"] = v
		}
	}
	if k := f.Values("keyterm"); len(k) > 0 {
		po["keyterm"] = k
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
	if w.Get("text").Type != gjson.String {
		return fmt.Errorf("transcription response: text is required")
	}
	t := audioformat.Transcript{Text: w.Get("text").Str, Language: audioformat.ResultLanguage(w.Get("language").String())}
	if d := w.Get("duration"); d.Type == gjson.Number {
		t.Duration = structure.Ptr(d.Float())
	}
	detailed := false
	for _, it := range w.Get("words").Array() {
		t.Words = append(t.Words, audioformat.Span{Text: it.Get("text").String(), Start: it.Get("start").Float(), End: it.Get("end").Float(), Speaker: speakerLabel(it.Get("speaker"))})
		detailed = detailed || it.Get("speaker").Type == gjson.Number || it.Get("confidence").Type == gjson.Number
	}
	if err := audioformat.SetTranscript(x.Canonical, t); err != nil {
		return err
	}
	meta := map[string]any{}
	if detailed {
		meta["words"] = json.RawMessage(w.Get("words").Raw)
	}
	if ch := w.Get("channels"); ch.IsArray() {
		meta["channels"] = json.RawMessage(ch.Raw)
	}
	if len(meta) == 0 {
		return nil
	}
	return x.Canonical.Set("providerMetadata", map[string]any{namespace: meta})
}

type xaiWord struct {
	Text       string  `json:"text"`
	Start      float64 `json:"start"`
	End        float64 `json:"end"`
	Confidence float64 `json:"confidence,omitempty"`
	Speaker    *int    `json:"speaker,omitempty"`
}

type xaiTranscript struct {
	Text     string          `json:"text"`
	Language string          `json:"language"`
	Duration float64         `json:"duration"`
	Words    []xaiWord       `json:"words,omitempty"`
	Channels json.RawMessage `json:"channels,omitempty"`
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	t := audioformat.ReadTranscript(x.Canonical)
	out := xaiTranscript{Text: t.Text, Language: t.Language, Duration: t.DurationOrEnd()}
	spans := t.Words
	if len(spans) == 0 {
		spans = t.Segments
	}
	meta := x.Canonical.Get("providerMetadata." + namespace)
	source := meta.Get("words").Array()
	speakers := audioformat.SpeakerNumbers(spans)
	for i, s := range spans {
		word := xaiWord{Text: s.Text, Start: s.Start, End: s.End}
		if n, ok := speakers[s.Speaker]; ok {
			word.Speaker = structure.Ptr(n)
		}
		if len(source) == len(spans) && source[i].Get("text").String() == s.Text {
			word.Confidence = source[i].Get("confidence").Float()
		}
		out.Words = append(out.Words, word)
	}
	if ch := meta.Get("channels"); ch.IsArray() {
		out.Channels = json.RawMessage(ch.Raw)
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
