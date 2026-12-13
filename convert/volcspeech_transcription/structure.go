// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package volcspeechtranscription provides volcspeechtranscription primitives.
package volcspeechtranscription

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/volcspeech_transcription."
	namespace = "volcspeech"

	submitEndpoint = "volcspeech.audio.transcribe"

	modelName      = "bigmodel"
	StatusHeader   = "X-Api-Status-Code"
	StatusOK       = "20000000"
	MessageHeader  = "X-Api-Message"
	ResourceHeader = "X-Api-Resource-Id"
)

var languages = map[string]string{
	"zh": "zh-CN", "en": "en-US", "ja": "ja-JP", "id": "id-ID", "es": "es-MX", "pt": "pt-BR", "de": "de-DE", "fr": "fr-FR",
	"ko": "ko-KR", "fil": "fil-PH", "tl": "fil-PH", "ms": "ms-MY", "th": "th-TH", "ar": "ar-SA", "it": "it-IT", "bn": "bn-BD",
	"el": "el-GR", "nl": "nl-NL", "ru": "ru-RU", "tr": "tr-TR", "vi": "vi-VN", "pl": "pl-PL", "ro": "ro-RO", "ne": "ne-NP",
	"uk": "uk-UA", "yue": "yue-CN",
}

var containerFormats = map[string]string{
	"audio/wav": "wav", "audio/x-wav": "wav", "audio/wave": "wav", "audio/mpeg": "mp3", "audio/mp3": "mp3", "audio/ogg": "ogg", "audio/opus": "ogg",
	"audio/speex": "spx", "audio/x-speex": "spx", "audio/amr": "amr", "audio/aac": "aac", "audio/mp4": "m4a", "audio/m4a": "m4a", "audio/x-m4a": "m4a",
}

var formatMediaTypes = map[string]string{"wav": "audio/wav", "mp3": "audio/mpeg", "ogg": "audio/ogg", "spx": "audio/speex", "amr": "audio/amr", "aac": "audio/aac", "m4a": "audio/mp4"}

var requestOptions = []string{
	"enable_itn", "enable_punc", "enable_ddc", "enable_channel_split", "show_speech_rate", "show_volume", "enable_auto_lang", "enable_lid",
	"enable_emotion_detection", "enable_gender_detection", "enable_age_detection", "vad_segment", "end_window_size", "sensitive_words_filter",
	"system_reserved_filter", "filter_with_empty", "filter_with_signed", "enable_poi_fc", "enable_music_fc", "corpus", "ssd_version", "ssd_mode",
}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)
	in, err := audioformat.ReadTranscriptionInput(c)
	if err != nil {
		return err
	}
	if err := in.RejectTranslation("volcengine recorded-file recognition"); err != nil {
		return err
	}
	audio := map[string]any{}
	switch {
	case x.Call.Endpoint == submitEndpoint:
		address, err := in.RequireAudioURL("volcengine recorded-file recognition (standard)")
		if err != nil {
			return err
		}
		audio["url"] = address
	case in.HasAudio():
		audio["data"] = audioformat.Base64(in.Audio)
	default:
		audio["url"] = in.AudioURL()
	}
	if format, ok := containerFormats[strings.ToLower(in.MediaType)]; ok {
		audio["format"] = format
	}
	if tag := in.Language(); tag != "" {
		primary, _, _ := strings.Cut(tag, "-")
		switch v, ok := languages[primary]; {
		case !ok:
			x.Warn(structure.Warning{Type: "unsupported", Feature: "language", Details: "volcengine recorded-file recognition has no language " + tag + "; the model detects the language."})
		case strings.Contains(tag, "-") && !strings.EqualFold(tag, v):
			audio["language"] = v
			x.Warn(structure.Warning{Type: "unsupported", Feature: "language", Details: "volcengine recorded-file recognition has no " + tag + "; " + v + " is sent."})
		default:
			audio["language"] = v
		}
	}
	request := map[string]any{"model_name": modelName, "enable_itn": true, "enable_punc": true, "show_utterances": true}
	if in.Diarize() {

		if l, ok := audio["language"]; ok && l != "zh-CN" {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "diarize", Details: "volcengine speaker separation only works without a language or with zh-CN; enable_speaker_info is not sent."})
		} else {
			request["enable_speaker_info"] = true
		}
	}
	for _, k := range requestOptions {
		if v := po.Get(k); v.Exists() && v.Type != gjson.Null {
			request[k] = json.RawMessage(v.Raw)
		}
	}
	if _, ok := request["corpus"]; ok && po.Get("enable_auto_lang").Bool() {

		delete(request, "enable_auto_lang")
		x.Warn(structure.Warning{Type: "unsupported", Feature: "enable_auto_lang", Details: "volcengine corpus cannot be combined with enable_auto_lang; enable_auto_lang is not sent."})
	}
	for k, v := range map[string]any{"user": map[string]any{"uid": "cchp"}, "audio": audio, "request": request} {
		if err := x.Wire.Set(k, v); err != nil {
			return err
		}
	}
	if x.Call.Model != "" {

		x.Wire.Header.Set(ResourceHeader, x.Call.Model)
	}
	if in.Prompt() != "" {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "prompt", Details: "volcengine recorded-file recognition takes context only through providerOptions.volcspeech.corpus."})
	}
	return nil
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	w, c := x.Wire, x.Canonical
	var audio []byte
	opts := ext.TranscriptionOptions{TimestampGranularities: []ext.TranscriptionOptionsTimestampGranularities{ext.TranscriptionOptionsTimestampGranularitiesWord, ext.TranscriptionOptionsTimestampGranularitiesSegment}}
	format := w.Get("audio.format").String()
	filename := "audio"
	if format != "" {
		filename = "audio." + format
	}
	if data := w.Get("audio.data"); data.Type == gjson.String && data.Str != "" {
		decoded, err := structure.DecodeBase64("audio.data", data.Str)
		if err != nil {
			return err
		}
		audio = decoded
	} else if address := w.Get("audio.url"); address.Type == gjson.String && address.Str != "" {
		opts.AudioURL = structure.Ptr(address.Str)
		if !w.Get("audio.format").Exists() || format == "" {
			if addrName := audioformat.AddressFilename(address.Str); addrName != "" {
				filename = addrName
			}
		}
	} else {
		return fmt.Errorf("one of audio.url and audio.data is required")
	}
	if v := w.Get("audio.language"); v.Type == gjson.String {
		audioformat.SetLanguage(x, &opts, v.Str)
	}
	if w.Get("request.enable_speaker_info").Bool() {
		opts.Diarize = structure.Ptr(true)
	}
	mediaType := formatMediaTypes[format]
	if err := audioformat.SetTranscriptionInput(c, audio, mediaType, filename, opts); err != nil {
		return err
	}
	if err := audioformat.SetClientCallback(c, w.Get("callback").String(), "callback"); err != nil {
		return err
	}
	po := map[string]any{}
	for _, k := range requestOptions {
		if v := w.Get("request." + k); v.Exists() && v.Type != gjson.Null {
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
	if status := x.Wire.Header.Get(StatusHeader); status != "" && status != StatusOK && status != StatusSilent {
		return fmt.Errorf("volcengine recognition failed: %s %s", status, x.Wire.Header.Get(MessageHeader))
	}
	w := gjson.ParseBytes(x.Wire.Body)
	t := audioformat.Transcript{Text: w.Get("result.text").String()}
	if d := w.Get("audio_info.duration"); d.Type == gjson.Number {
		t.Duration = structure.Ptr(d.Float() / 1000)
	}
	for _, u := range w.Get("result.utterances").Array() {
		speaker := u.Get("additions.speaker").String()
		t.Segments = append(t.Segments, audioformat.Span{Text: u.Get("text").String(), Start: u.Get("start_time").Float() / 1000, End: u.Get("end_time").Float() / 1000, Speaker: speakerLabel(speaker)})
		for _, word := range u.Get("words").Array() {
			t.Words = append(t.Words, audioformat.Span{Text: word.Get("text").String(), Start: word.Get("start_time").Float() / 1000, End: word.Get("end_time").Float() / 1000, Speaker: speakerLabel(speaker)})
		}
	}
	return audioformat.SetTranscript(x.Canonical, t)
}

const StatusSilent = "20000003"

func speakerLabel(speaker string) string {
	if speaker == "" {
		return ""
	}
	return "speaker_" + speaker
}

type word struct {
	Text      string `json:"text"`
	StartTime int64  `json:"start_time"`
	EndTime   int64  `json:"end_time"`
}

type utterance struct {
	Text      string            `json:"text"`
	StartTime int64             `json:"start_time"`
	EndTime   int64             `json:"end_time"`
	Definite  bool              `json:"definite"`
	Words     []word            `json:"words"`
	Additions map[string]string `json:"additions,omitempty"`
}

type resultBody struct {
	Text       string      `json:"text"`
	Utterances []utterance `json:"utterances"`
}

type audioInfo struct {
	Duration int64 `json:"duration"`
}

type response struct {
	AudioInfo audioInfo  `json:"audio_info"`
	Result    resultBody `json:"result"`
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
	out := response{AudioInfo: audioInfo{Duration: toMillis(t.DurationOrEnd())}, Result: resultBody{Text: t.Text, Utterances: []utterance{}}}
	for i, s := range segments {
		u := utterance{Text: s.Text, StartTime: toMillis(s.Start), EndTime: toMillis(s.End), Definite: true, Words: []word{}}
		if n, ok := numbers[s.Speaker]; ok {
			u.Additions = map[string]string{"speaker": fmt.Sprint(n)}
		}
		for _, w := range wordsBySegment[i] {
			u.Words = append(u.Words, word{Text: w.Text, StartTime: toMillis(w.Start), EndTime: toMillis(w.End)})
		}
		out.Result.Utterances = append(out.Result.Utterances, u)
	}
	if err := audioformat.SetJSON(x.Wire, out); err != nil {
		return err
	}
	x.Wire.Header.Set(StatusHeader, StatusOK)
	x.Wire.Header.Set(MessageHeader, "OK")
	return nil
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
}
