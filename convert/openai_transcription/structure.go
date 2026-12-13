// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package openaitranscription provides openaitranscription primitives.
package openaitranscription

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
	pkgPath   = "pkg/convert/openai_transcription."
	namespace = "openai"
)

const (
	formatJSON        = "json"
	formatText        = "text"
	formatSRT         = "srt"
	formatVTT         = "vtt"
	formatVerboseJSON = "verbose_json"
	formatDiarized    = "diarized_json"
)

func isGPTTranscribeModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.HasPrefix(m, "gpt-4o-transcribe") ||
		strings.HasPrefix(m, "gpt-4o-mini-transcribe") ||
		strings.HasPrefix(m, modelGPTTranscribe)
}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)
	model := x.Call.Model
	in, err := audioformat.ReadTranscriptionInput(c)
	if err != nil {
		return err
	}
	if err := in.RejectTranslation("OpenAI /v1/audio/transcriptions"); err != nil {
		return err
	}
	audio, err := in.RequireAudio("OpenAI /v1/audio/transcriptions")
	if err != nil {
		return err
	}
	azureDated := x.Call.Endpoint == "azure.audio.transcribe~dated"
	diarize := model == "gpt-4o-transcribe-diarize"
	if azureDated && (diarize || po.Get("responseFormat").String() == formatDiarized) {
		return &structure.UnsupportedError{Field: "response_format", Reason: "Azure OpenAI deployment-path transcription does not support speaker diarization; use the v1 transcription endpoint"}
	}
	form := &structure.Form{}
	form.AddFile("file", structure.FormFile{Filename: in.Filename(), MediaType: in.MediaType, Data: audio})
	isGPT := isGPTTranscribeModel(model)
	if model == "whisper-1" {
		form.Add("response_format", "verbose_json")
	}
	if po.Exists() {
		if v := po.Get("include"); v.IsArray() {
			if azureDated {
				x.Warn(structure.Warning{Type: "unsupported", Feature: "include", Details: "Azure OpenAI deployment-path transcription does not declare include[]; omitted."})
			} else {
				for _, it := range v.Array() {
					form.Add("include[]", it.String())
				}
			}
		}
		wroteLang, wrotePrompt := false, false
		for _, k := range [][2]string{{"language", "language"}, {"prompt", "prompt"}, {"temperature", "temperature"}} {
			if v := po.Get(k[0]); v.Exists() && v.Type != gjson.Null {
				if k[0] == "language" {
					wroteLang = true
					if model == modelGPTTranscribe {
						if !po.Get("languages").IsArray() && v.String() != "" {
							form.Add("languages[]", v.String())
						}
						continue
					}
				}
				if k[0] == "prompt" {
					wrotePrompt = true
				}
				form.Add(k[1], v.String())
			}
		}
		if !wroteLang {
			if model == modelGPTTranscribe {
				if !po.Get("languages").IsArray() {
					if l := gptTranscribeLanguage(x, in); l != "" {
						form.Add("languages[]", l)
					}
				}
			} else if l := in.PrimaryLanguage(x, "OpenAI /v1/audio/transcriptions", true); l != "" {
				form.Add("language", l)
			}
		}
		if !wrotePrompt {
			if p := in.Prompt(); p != "" {
				form.Add("prompt", p)
			}
		}
		if model != "whisper-1" {
			rf := po.Get("responseFormat").String()
			if rf == "" {
				switch {
				case diarize:
					rf = "diarized_json"
				case isGPT:
					rf = "json"
				default:
					rf = "verbose_json"
				}
			} else if strings.HasPrefix(model, modelGPTTranscribe) && rf == "verbose_json" {
				x.Warn(structure.Warning{Type: "unsupported", Feature: "response_format", Details: "gpt-transcribe supports json or text response_format; using json."})
				rf = "json"
			}
			form.Add("response_format", rf)
		}
		if !isGPT {
			for _, it := range po.Get("timestampGranularities").Array() {
				form.Add("timestamp_granularities[]", it.String())
			}
		} else if po.Get("timestampGranularities").IsArray() && len(po.Get("timestampGranularities").Array()) > 0 {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "timestamp_granularities", Details: "OpenAI GPT transcribe models do not support timestamp_granularities; omitted."})
		}
		if !azureDated {
			for _, list := range listOptions {
				for _, it := range po.Get(list[0]).Array() {
					form.Add(list[1], it.String())
				}
			}
		}
	} else {
		if model == modelGPTTranscribe {
			if l := gptTranscribeLanguage(x, in); l != "" {
				form.Add("languages[]", l)
			}
		} else if l := in.PrimaryLanguage(x, "OpenAI /v1/audio/transcriptions", true); l != "" {
			form.Add("language", l)
		}
		if p := in.Prompt(); p != "" {
			form.Add("prompt", p)
		}
		if diarize {
			form.Add("response_format", "diarized_json")
		} else if !isGPT && model != "whisper-1" && len(in.Options.TimestampGranularities) > 0 {
			form.Add("response_format", "verbose_json")
		}
		if !isGPT {
			for _, g := range in.Options.TimestampGranularities {
				form.Add("timestamp_granularities[]", string(g))
			}
		} else if len(in.Options.TimestampGranularities) > 0 {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "timestamp_granularities", Details: "OpenAI GPT transcribe models do not support timestamp_granularities; omitted."})
		}
	}
	if !azureDated {
		if cs := po.Get("chunkingStrategy"); cs.Exists() {
			if cs.Type == gjson.String {
				form.Add("chunking_strategy", cs.Str)
			} else {
				obj := map[string]any{"type": cs.Get("type").String()}
				for k, wire := range map[string]string{"threshold": "threshold", "prefixPaddingMs": "prefix_padding_ms", "silenceDurationMs": "silence_duration_ms"} {
					if v := cs.Get(k); v.Exists() {
						obj[wire] = json.RawMessage(v.Raw)
					}
				}
				b, err := structure.MarshalRaw(obj)
				if err != nil {
					return err
				}
				form.Add("chunking_strategy", string(b))
			}
		} else if diarize {
			form.Add("chunking_strategy", "auto")
		}
	}
	sanitizeCompatTranscriptionForm(x.Call.Endpoint, form)
	x.Wire.Form = form
	return nil
}

func sanitizeCompatTranscriptionForm(endpoint string, form *structure.Form) {
	var allowedFormats []string
	switch endpoint {
	case "groq.audio.transcribe":
		allowedFormats = []string{"json", "text", "verbose_json"}
	case "together.audio.transcribe":
		allowedFormats = []string{"json", "verbose_json"}
	case "deepinfra.audio.transcribe", "vllm.audio.transcribe":
		allowedFormats = []string{"json", "text", "srt", "verbose_json", "vtt"}
	default:
		return
	}
	kept := form.Fields[:0]
	for _, fd := range form.Fields {
		if fd.File != nil {
			kept = append(kept, fd)
			continue
		}
		switch fd.Name {
		case "chunking_strategy", "include[]", "known_speaker_names[]", "known_speaker_references[]":
			continue
		case "response_format":
			if !slices.Contains(allowedFormats, fd.Value) {
				fd.Value = "verbose_json"
			}
		}
		kept = append(kept, fd)
	}
	form.Fields = kept
}

const modelGPTTranscribe = "gpt-transcribe"

var listOptions = [][2]string{
	{"languages", "languages[]"}, {"keywords", "keywords[]"},
	{"knownSpeakerNames", "known_speaker_names[]"}, {"knownSpeakerReferences", "known_speaker_references[]"},
}

var chunkingKeys = [][2]string{{"threshold", "threshold"}, {"prefix_padding_ms", "prefixPaddingMs"}, {"silence_duration_ms", "silenceDurationMs"}}

func gptTranscribeLanguage(x *structure.Exchange, in audioformat.TranscriptionInput) string {
	switch tag := strings.ToLower(in.Language()); tag {
	case "zh-cn", "zh-tw", "zh-hk":
		return tag
	}
	return in.PrimaryLanguage(x, "OpenAI gpt-transcribe", false)
}

func formList(f *structure.Form, bracketed string) []string {
	if v := f.Values(bracketed); len(v) > 0 {
		return v
	}
	return f.Values(strings.TrimSuffix(bracketed, "[]"))
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	f := x.Wire.Form
	if f == nil {
		return fmt.Errorf("transcription requests are multipart/form-data")
	}
	files := f.Files("file")
	if len(files) == 0 {
		return fmt.Errorf("file is required")
	}
	file := files[0]
	opts := map[string]any{}
	common := ext.TranscriptionOptions{}
	for wire, key := range map[string]string{"language": "language", "prompt": "prompt", "response_format": "responseFormat"} {
		if v, ok := f.Value(wire); ok {
			opts[key] = v
		}
	}
	for _, list := range listOptions {
		if v := formList(f, list[1]); len(v) > 0 {
			opts[list[0]] = v
		}
	}
	if v, ok := f.Value("language"); ok {
		audioformat.SetLanguage(x, &common, v)
	} else if v := formList(f, "languages[]"); len(v) == 1 {
		audioformat.SetLanguage(x, &common, v[0])
	}
	if v, ok := f.Value("prompt"); ok && v != "" {
		common.Prompt = structure.Ptr(v)
	}
	if v, ok := f.Value("response_format"); ok && v != "" {
		common.ResponseFormat = structure.Ptr(v)
	}
	if v, ok := f.Value("temperature"); ok {
		opts["temperature"] = json.RawMessage(v)
		if !json.Valid([]byte(v)) {
			return fmt.Errorf("temperature: %q is not a number", v)
		}
	}
	if v := f.Values("include[]"); len(v) > 0 {
		opts["include"] = v
	}
	if v := f.Values("timestamp_granularities[]"); len(v) > 0 {
		opts["timestampGranularities"] = v
		for _, g := range v {
			granularity := ext.TranscriptionOptionsTimestampGranularities(g)
			if !granularity.Valid() {
				return fmt.Errorf("timestamp_granularities[]: unknown value %q", g)
			}
			common.TimestampGranularities = append(common.TimestampGranularities, granularity)
		}
	}
	if v, ok := f.Value("chunking_strategy"); ok {
		if strings.HasPrefix(strings.TrimSpace(v), "{") {
			cs := gjson.Parse(v)
			obj := map[string]any{"type": cs.Get("type").String()}
			for _, k := range chunkingKeys {
				if val := cs.Get(k[0]); val.Exists() {
					obj[k[1]] = json.RawMessage(val.Raw)
				}
			}
			opts["chunkingStrategy"] = obj
		} else {
			opts["chunkingStrategy"] = v
		}
	} else if kind, ok := f.Value("chunking_strategy[type]"); ok {
		obj := map[string]any{"type": kind}
		for _, k := range chunkingKeys {
			if val, ok := f.Value("chunking_strategy[" + k[0] + "]"); ok {
				if !json.Valid([]byte(val)) {
					return fmt.Errorf("chunking_strategy[%s]: %q is not a number", k[0], val)
				}
				obj[k[1]] = json.RawMessage(val)
			}
		}
		opts["chunkingStrategy"] = obj
	}
	c := x.Canonical
	if err := audioformat.SetTranscriptionInput(c, file.Data, file.MediaType, file.Filename, common); err != nil {
		return err
	}
	if len(opts) == 0 {
		return nil
	}
	return c.Set("providerOptions."+namespace, opts)
}

var languageMap = map[string]string{
	"afrikaans": "af", "arabic": "ar", "armenian": "hy", "azerbaijani": "az", "belarusian": "be", "bosnian": "bs", "bulgarian": "bg",
	"catalan": "ca", "chinese": "zh", "croatian": "hr", "czech": "cs", "danish": "da", "dutch": "nl", "english": "en", "estonian": "et",
	"finnish": "fi", "french": "fr", "galician": "gl", "german": "de", "greek": "el", "hebrew": "he", "hindi": "hi", "hungarian": "hu",
	"icelandic": "is", "indonesian": "id", "italian": "it", "japanese": "ja", "kannada": "kn", "kazakh": "kk", "korean": "ko", "latvian": "lv",
	"lithuanian": "lt", "macedonian": "mk", "malay": "ms", "marathi": "mr", "maori": "mi", "nepali": "ne", "norwegian": "no", "persian": "fa",
	"polish": "pl", "portuguese": "pt", "romanian": "ro", "russian": "ru", "serbian": "sr", "slovak": "sk", "slovenian": "sl", "spanish": "es",
	"swahili": "sw", "swedish": "sv", "tagalog": "tl", "tamil": "ta", "thai": "th", "turkish": "tr", "ukrainian": "uk", "urdu": "ur",
	"vietnamese": "vi", "welsh": "cy",
}

func languageName(code string) string {
	for full, c := range languageMap {
		if c == code {
			return full
		}
	}
	return code
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(x *structure.Exchange) error {
	if x.Wire.Binary != nil {
		return audioformat.SetTranscript(x.Canonical, audioformat.Transcript{Text: string(x.Wire.Binary)})
	}
	w := gjson.ParseBytes(x.Wire.Body)
	if w.Get("text").Type != gjson.String {
		return fmt.Errorf("transcription response: text is required")
	}
	t := audioformat.Transcript{Text: w.Get("text").String(), Language: languageMap[w.Get("language").String()], Task: w.Get("task").String()}
	if t.Language == "" {
		t.Language = audioformat.ResultLanguage(w.Get("languages.0.code").String())
	}
	if d := w.Get("duration"); d.Type == gjson.Number {
		t.Duration = structure.Ptr(d.Float())
	}
	if u := w.Get("usage"); u.IsObject() {
		t.Usage = json.RawMessage(u.Raw)
	}
	var diarized []map[string]any
	for _, seg := range w.Get("segments").Array() {
		span := audioformat.Span{Text: seg.Get("text").String(), Start: seg.Get("start").Float(), End: seg.Get("end").Float(), Speaker: seg.Get("speaker").String()}
		t.Segments = append(t.Segments, span)
		if seg.Get("speaker").Exists() {
			diarized = append(diarized, map[string]any{"text": span.Text, "startSecond": json.RawMessage(seg.Get("start").Raw), "endSecond": json.RawMessage(seg.Get("end").Raw), "speaker": span.Speaker})
		}
	}
	for _, word := range w.Get("words").Array() {
		t.Words = append(t.Words, audioformat.Span{Text: word.Get("word").String(), Start: word.Get("start").Float(), End: word.Get("end").Float()})
	}
	if err := audioformat.SetTranscript(x.Canonical, t); err != nil {
		return err
	}
	meta := map[string]any{}
	if len(diarized) > 0 {
		meta["segments"] = diarized
	}
	for _, k := range []string{"languages", "logprobs"} {
		if v := w.Get(k); v.IsArray() {
			meta[k] = json.RawMessage(v.Raw)
		}
	}
	if len(meta) == 0 {
		return nil
	}
	return x.Canonical.Set("providerMetadata", map[string]any{namespace: meta})
}

const textMediaType = "text/plain; charset=utf-8"

func clientResponseFormat(req *structure.Wire) string {
	if req != nil && req.Form != nil {
		if v, ok := req.Form.Value("response_format"); ok && v != "" {
			return v
		}
	}
	return formatJSON
}

func clientWantsWords(req *structure.Wire) bool {
	return req != nil && req.Form != nil && slices.Contains(req.Form.Values("timestamp_granularities[]"), "word")
}

func durationUsage(t audioformat.Transcript) any {
	if t.Duration == nil {
		return nil
	}
	return map[string]any{"type": "duration", "seconds": *t.Duration}
}

func clientUsage(t audioformat.Transcript, durationOnly bool) any {
	u := gjson.ParseBytes(t.Usage)
	switch u.Get("type").String() {
	case "duration":
		if u.Get("seconds").Type == gjson.Number {
			return t.Usage
		}
	case "tokens":
		if !durationOnly && u.Get("input_tokens").Type == gjson.Number && u.Get("output_tokens").Type == gjson.Number && u.Get("total_tokens").Type == gjson.Number {
			return t.Usage
		}
	}
	return durationUsage(t)
}

type verboseSegment struct {
	ID               int     `json:"id"`
	Seek             int     `json:"seek"`
	Start            float64 `json:"start"`
	End              float64 `json:"end"`
	Text             string  `json:"text"`
	Tokens           []int   `json:"tokens"`
	Temperature      float64 `json:"temperature"`
	AvgLogprob       float64 `json:"avg_logprob"`
	CompressionRatio float64 `json:"compression_ratio"`
	NoSpeechProb     float64 `json:"no_speech_prob"`
}

type verboseWord struct {
	Word  string  `json:"word"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

type verboseTranscript struct {
	Task     string           `json:"task"`
	Language string           `json:"language"`
	Duration float64          `json:"duration"`
	Text     string           `json:"text"`
	Segments []verboseSegment `json:"segments"`
	Words    []verboseWord    `json:"words,omitempty"`
	Usage    any              `json:"usage,omitempty"`
}

type diarizedSegment struct {
	Type    string  `json:"type"`
	ID      string  `json:"id"`
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Text    string  `json:"text"`
	Speaker string  `json:"speaker"`
}

type diarizedTranscript struct {
	Task     string            `json:"task"`
	Duration float64           `json:"duration"`
	Text     string            `json:"text"`
	Segments []diarizedSegment `json:"segments"`
	Usage    any               `json:"usage,omitempty"`
}

type jsonTranscript struct {
	Text      string          `json:"text"`
	Languages json.RawMessage `json:"languages,omitempty"`
	Logprobs  json.RawMessage `json:"logprobs,omitempty"`
	Usage     any             `json:"usage,omitempty"`
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	t := audioformat.ReadTranscript(x.Canonical)
	task := t.Task
	if task == "" {
		task = "transcribe"
	}
	switch clientResponseFormat(x.Call.Request) {
	case formatText:
		audioformat.SetBinary(x.Wire, []byte(t.Text), textMediaType)
		return nil
	case formatSRT:
		audioformat.SetBinary(x.Wire, []byte(audioformat.SRT(t.TimedSegments())), textMediaType)
		return nil
	case formatVTT:
		audioformat.SetBinary(x.Wire, []byte(audioformat.VTT(t.TimedSegments())), textMediaType)
		return nil
	case formatVerboseJSON:
		out := verboseTranscript{Task: task, Language: languageName(t.Language), Duration: t.DurationOrEnd(), Text: t.Text, Segments: []verboseSegment{}, Usage: clientUsage(t, true)}
		for i, s := range t.TimedSegments() {
			out.Segments = append(out.Segments, verboseSegment{ID: i, Start: s.Start, End: s.End, Text: s.Text, Tokens: []int{}})
		}
		if clientWantsWords(x.Call.Request) {
			for _, w := range t.Words {
				out.Words = append(out.Words, verboseWord{Word: w.Text, Start: w.Start, End: w.End})
			}
		}
		return audioformat.SetJSON(x.Wire, out)
	case formatDiarized:
		out := diarizedTranscript{Task: task, Duration: t.DurationOrEnd(), Text: t.Text, Segments: []diarizedSegment{}, Usage: clientUsage(t, false)}
		names := x.Canonical.Get("providerMetadata.elevenlabs.speaker_names").Map()
		for i, s := range t.SpeakerSegments() {
			if name := names[s.Speaker]; name.Type == gjson.String && name.Str != "" {
				s.Speaker = name.Str
			}
			out.Segments = append(out.Segments, diarizedSegment{Type: "transcript.text.segment", ID: fmt.Sprintf("seg_%d", i), Start: s.Start, End: s.End, Text: s.Text, Speaker: s.Speaker})
		}
		return audioformat.SetJSON(x.Wire, out)
	default:
		out := jsonTranscript{Text: t.Text, Usage: clientUsage(t, false)}
		meta := x.Canonical.Get("providerMetadata." + namespace)
		if v := meta.Get("languages"); v.IsArray() {
			out.Languages = json.RawMessage(v.Raw)
		}
		if v := meta.Get("logprobs"); v.IsArray() {
			out.Logprobs = json.RawMessage(v.Raw)
		}
		return audioformat.SetJSON(x.Wire, out)
	}
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
}
