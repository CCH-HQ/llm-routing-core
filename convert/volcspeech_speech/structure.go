// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package volcspeechspeech provides volcspeechspeech primitives.
package volcspeechspeech

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/volcspeech_speech."
	namespace = "volcspeech"

	defaultSampleRate = 24000

	opusSampleRate = 48000

	minSpeechRate = -50
	maxSpeechRate = 100

	eventSentenceEnd   = "351"
	eventResponse      = "352"
	eventSessionFinish = "152"
	eventSessionFailed = "153"
	eventSessionCancel = "151"

	codeFinished = 20000000

	resourceHeader = "X-Api-Resource-Id"

	usageHeader = "X-Control-Require-Usage-Tokens-Return"

	resourceTTS2 = "seed-tts-2.0"
	resourceICL2 = "seed-icl-2.0"
)

var sampleRates = []int{8000, 16000, 22050, 24000, 32000, 44100, 48000}

var explicitLanguages = []string{
	"zh-cn", "en", "ja", "es-mx", "id", "pt-br", "pt", "ko", "it", "de", "fr", "th", "vi", "ru", "fil", "ms", "ar", "pl", "tr",
	"sv", "nl", "no", "uk", "fi", "da", "cs", "hu", "el", "ro", "hi", "es-es",
}

func upstreamFormat(want audioformat.SpeechOutput) (string, int) {
	switch want.Format {
	case audioformat.FormatMP3:
		return "mp3", defaultSampleRate
	case audioformat.FormatOpus:
		return "ogg_opus", opusSampleRate
	case audioformat.FormatPCM:
		if slices.Contains(sampleRates, want.SampleRate) {
			return "pcm", want.SampleRate
		}
	}
	return "pcm", defaultSampleRate
}

func genericFormat(format string, rate int) (audioformat.SpeechOutput, error) {
	if rate == 0 {
		rate = defaultSampleRate
	}
	switch format {
	case "", "mp3":
		return audioformat.SpeechOutput{Format: audioformat.FormatMP3}, nil
	case "ogg_opus":
		return audioformat.SpeechOutput{Format: audioformat.FormatOpus}, nil
	case "pcm":
		return audioformat.SpeechOutput{Format: audioformat.FormatPCM, SampleRate: rate}, nil
	case "wav":
		return audioformat.SpeechOutput{Format: audioformat.FormatWAV, SampleRate: rate}, nil
	}
	return audioformat.SpeechOutput{}, fmt.Errorf("audio_params.format %q is not a volcengine speech format", format)
}

func speechRate(speed float64) (rate int, clamped bool) {
	rate = int(math.Round((speed - 1) * 100))
	if rate < minSpeechRate || rate > maxSpeechRate {
		return max(minSpeechRate, min(maxSpeechRate, rate)), true
	}
	return rate, false
}

func speedOf(rate int64) float64 {
	return 1 + float64(rate)/100
}

func additionsObject(v gjson.Result) (string, bool) {
	switch {
	case !v.Exists() || v.Type == gjson.Null:
		return "{}", true
	case v.IsObject():
		return v.Raw, true
	case v.Type == gjson.String:
		if strings.TrimSpace(v.Str) == "" {
			return "{}", true
		}
		if gjson.Valid(v.Str) && gjson.Parse(v.Str).IsObject() {
			return v.Str, true
		}
	}
	return "", false
}

var uranusLanguages = []string{"nl", "no", "uk", "fi", "da", "cs", "hu", "el", "ro", "hi", "es-es"}

func explicitLanguage(language, speaker string) (string, bool) {
	tag := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(language), "_", "-"))
	primary, _, _ := strings.Cut(tag, "-")
	value := ""
	switch {
	case slices.Contains(explicitLanguages, tag):
		value = tag
	case primary == "zh":
		value = "zh-cn"
	case primary == "es":
		value = "es-mx"
	case slices.Contains(explicitLanguages, primary):
		value = primary
	}
	if slices.Contains(uranusLanguages, value) && (!strings.HasPrefix(speaker, "zh_") || !strings.HasSuffix(speaker, "_uranus_bigtts")) {
		return "", false
	}
	return value, value != ""
}

var reqOptions = []string{"model", "ssml", "mix_speaker"}

var audioOptions = []string{"bit_rate", "emotion", "emotion_scale", "loudness_rate", "enable_timestamp", "enable_subtitle"}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)
	voice := c.Get("voice").String()
	if voice == "" {
		return &structure.UnsupportedError{Field: "voice", Reason: "volcengine speech synthesis needs a speaker"}
	}
	want, generic := audioformat.RequestedSpeech(c)
	if !generic {
		return audioformat.UnsupportedFormat(want.Format)
	}
	format, rate := upstreamFormat(want)
	audioParams := map[string]any{"format": format, "sample_rate": rate}
	if v := c.Get("speed"); v.Type == gjson.Number {
		speechRate, clamped := speechRate(v.Float())
		if clamped {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "speed", Details: fmt.Sprintf("volcengine speech synthesis takes a speed from 0.5 to 2. Using %v instead of %v.", speedOf(int64(speechRate)), v.Float())})
		}
		audioParams["speech_rate"] = speechRate
	}
	for _, k := range audioOptions {
		v := po.Get("audio_params." + k)
		if !v.Exists() || v.Type == gjson.Null {
			continue
		}
		if k == "bit_rate" && format == "pcm" {

			x.Warn(structure.Warning{Type: "unsupported", Feature: "providerOptions", Details: "volcengine `bit_rate` is not supported for pcm output. It was ignored."})
			continue
		}
		audioParams[k] = json.RawMessage(v.Raw)
	}
	reqParams := map[string]any{"text": c.Get("text").String(), "speaker": voice, "audio_params": audioParams}
	for _, k := range reqOptions {
		if v := po.Get(k); v.Exists() && v.Type != gjson.Null {
			reqParams[k] = json.RawMessage(v.Raw)
		}
	}
	additions, ok := additionsObject(po.Get("additions"))
	if !ok {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "providerOptions", Details: "volcengine `additions` is a JSON object or its serialized string. It was ignored."})
		additions = "{}"
	}
	var err error
	if v := c.Get("instructions"); v.Type == gjson.String && v.Str != "" && !gjson.Get(additions, "context_texts").Exists() {
		if x.Call.Model == resourceTTS2 && !po.Get("model").Exists() {
			if additions, err = sjson.Set(additions, "context_texts", []string{v.Str}); err != nil {
				return err
			}
		} else {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "instructions", Details: "volcengine speech synthesis takes voice instructions (additions.context_texts) only for seed-tts-2.0 voices without req_params.model."})
		}
	}
	if v := c.Get("language"); v.Type == gjson.String && v.Str != "" && !strings.EqualFold(v.Str, "auto") && !gjson.Get(additions, "explicit_language").Exists() {
		language, known := explicitLanguage(v.Str, voice)
		if known && (x.Call.Model == resourceTTS2 || x.Call.Model == resourceICL2) {
			if additions, err = sjson.Set(additions, "explicit_language", language); err != nil {
				return err
			}
		} else {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "language", Details: fmt.Sprintf("volcengine speech synthesis has no additions.explicit_language value for %q with this resource and speaker. The speaker's own language is used.", v.Str)})
		}
	}
	if additions != "{}" {
		reqParams["additions"] = additions
	}
	if err := x.Wire.Set("user", map[string]any{"uid": "cchp"}); err != nil {
		return err
	}
	if err := x.Wire.Set("req_params", reqParams); err != nil {
		return err
	}
	if x.Call.Model != "" {

		x.Wire.Header.Set(resourceHeader, x.Call.Model)
	}
	return nil
}

func ssmlRequested(ssml gjson.Result) bool {
	return ssml.Type == gjson.True || (ssml.Type == gjson.String && ssml.Str != "")
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	w, c := x.Wire, x.Canonical
	if ssmlRequested(w.Get("req_params.ssml")) {
		return &structure.UnsupportedError{Field: "req_params.ssml", Reason: "volcengine SSML requests stay on volcengine"}
	}
	text := w.Get("req_params.text")
	if text.Type != gjson.String {
		return fmt.Errorf("req_params.text must be a string")
	}
	if err := c.Set("text", text.Str); err != nil {
		return err
	}
	if v := w.Get("req_params.speaker"); v.Type == gjson.String {
		if err := c.Set("voice", v.Str); err != nil {
			return err
		}
	}
	out, err := genericFormat(w.Get("req_params.audio_params.format").String(), int(w.Get("req_params.audio_params.sample_rate").Int()))
	if err != nil {
		return err
	}
	if err := audioformat.SetRequestedSpeech(c, out); err != nil {
		return err
	}
	if v := w.Get("req_params.audio_params.speech_rate"); v.Type == gjson.Number {
		if err := c.Set("speed", speedOf(v.Int())); err != nil {
			return err
		}
	}
	opts := map[string]any{}
	for _, k := range reqOptions {
		if v := w.Get("req_params." + k); v.Exists() && v.Type != gjson.Null {
			opts[k] = json.RawMessage(v.Raw)
		}
	}
	if v := w.Get("req_params.additions"); v.Exists() && v.Type != gjson.Null {
		opts["additions"] = json.RawMessage(v.Raw)
		if additions, ok := additionsObject(v); ok {
			if instruction := gjson.Get(additions, "context_texts.0"); instruction.Type == gjson.String && instruction.Str != "" {
				if err := c.Set("instructions", instruction.Str); err != nil {
					return err
				}
			}
		}
	}
	audioParams := map[string]any{}
	for _, k := range audioOptions {
		if v := w.Get("req_params.audio_params." + k); v.Exists() && v.Type != gjson.Null {
			audioParams[k] = json.RawMessage(v.Raw)
		}
	}
	if len(audioParams) > 0 {
		opts["audio_params"] = audioParams
	}
	if len(opts) == 0 {
		return nil
	}
	return c.Set("providerOptions."+namespace, opts)
}

func requestedOutput(w *structure.Wire) (audioformat.SpeechOutput, error) {
	if w == nil {
		return audioformat.SpeechOutput{Format: audioformat.FormatMP3}, nil
	}
	return genericFormat(w.Get("req_params.audio_params.format").String(), int(w.Get("req_params.audio_params.sample_rate").Int()))
}

// SynthesisError holds synthesis error parameters and state.
// See https://www.volcengine.com/docs/6561/2534853
type SynthesisError struct {
	Event   string
	Code    int64
	Message string
}

func (e *SynthesisError) Error() string {
	return fmt.Sprintf("volcengine speech synthesis failed: event %s code %d: %s", e.Event, e.Code, e.Message)
}

type replyObject struct {
	audio []byte

	sentence json.RawMessage

	usage json.RawMessage

	done bool
}

func readObject(event, data string) (replyObject, error) {
	doc := gjson.Parse(data)
	code := doc.Get("code").Int()
	if event == eventSessionFailed || event == eventSessionCancel || (code != 0 && code != codeFinished) {
		return replyObject{}, &SynthesisError{Event: event, Code: code, Message: doc.Get("message").String()}
	}
	out := replyObject{done: event == eventSessionFinish || code == codeFinished}
	if d := doc.Get("data"); code == 0 && d.Type == gjson.String && d.Str != "" {
		chunk, err := structure.DecodeBase64("data", d.Str)
		if err != nil {
			return replyObject{}, err
		}
		out.audio = chunk
	}
	if s := doc.Get("sentence"); s.IsObject() && len(s.Get("words").Array()) > 0 {
		out.sentence = json.RawMessage(s.Raw)
	}
	if u := doc.Get("usage"); u.IsObject() {
		out.usage = json.RawMessage(u.Raw)
	}
	return out, nil
}

func replyFrames(body []byte) ([]structure.Frame, error) {
	first := bytes.TrimSpace(body)
	if len(first) == 0 || first[0] != '{' {
		return audioformat.SSEFrames(body)
	}
	if gjson.ValidBytes(first) {
		return []structure.Frame{{Data: first}}, nil
	}
	var out []structure.Frame
	for line := range bytes.SplitSeq(body, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if !gjson.ValidBytes(line) {
			return nil, fmt.Errorf("volcengine speech synthesis answered a line that is not JSON")
		}
		out = append(out, structure.Frame{Data: line})
	}
	return out, nil
}

type speechMetadata struct {
	Sentences []json.RawMessage `json:"sentences"`
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(x *structure.Exchange) error {
	raw := x.Wire.Body
	if x.Wire.Binary != nil {
		raw = x.Wire.Binary
	}
	frames, err := replyFrames(raw)
	if err != nil {
		return err
	}
	var audio []byte
	var usage json.RawMessage
	var meta speechMetadata
	finished := false
	for _, f := range frames {
		obj, err := readObject(f.Event, string(f.Data))
		if err != nil {
			return err
		}
		audio = append(audio, obj.audio...)
		if obj.sentence != nil {
			meta.Sentences = append(meta.Sentences, obj.sentence)
		}
		if obj.usage != nil {
			usage = obj.usage
		}
		if obj.done {
			finished = true
			break
		}
	}
	if !finished {
		return fmt.Errorf("volcengine speech synthesis ended before the terminal object (event %s, code %d)", eventSessionFinish, codeFinished)
	}
	out, err := requestedOutput(x.Call.Request)
	if err != nil {
		return err
	}
	if err := audioformat.SetSpeechAudio(x.Canonical, audio, out.MediaType()); err != nil {
		return err
	}
	if len(meta.Sentences) > 0 {
		if err := x.Canonical.Set("providerMetadata."+namespace, meta); err != nil {
			return err
		}
	}
	if usage != nil {
		return x.Canonical.SetRaw("usage", usage)
	}
	return nil
}

type responseFrame struct {
	Code     int             `json:"code"`
	Message  string          `json:"message"`
	Data     *string         `json:"data"`
	Sentence json.RawMessage `json:"sentence,omitempty"`
	Usage    json.RawMessage `json:"usage,omitempty"`
}

func usageRequested(request *structure.Wire) bool {
	if request == nil {
		return false
	}
	for marker := range strings.SplitSeq(request.Header.Get(usageHeader), ",") {
		if m := strings.TrimSpace(marker); m == "*" || m == "text_words" {
			return true
		}
	}
	return false
}

func clientUsage(usage json.RawMessage) json.RawMessage {
	words := gjson.GetBytes(usage, "text_words")
	if words.Type != gjson.Number || words.Float() != float64(words.Int()) {
		return nil
	}
	return json.RawMessage(fmt.Sprintf(`{"text_words":%d}`, words.Int()))
}

func finishFrame(usage json.RawMessage) responseFrame {
	return responseFrame{Code: codeFinished, Message: "OK", Usage: usage}
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	audio, _, err := audioformat.SpeechAudio(x.Canonical)
	if err != nil {
		return err
	}
	data := audioformat.Base64(audio)
	first, err := json.Marshal(responseFrame{Data: &data})
	if err != nil {
		return err
	}
	frames := []structure.Frame{{Event: eventResponse, Data: first}}
	for _, s := range x.Canonical.Get("providerMetadata." + namespace + ".sentences").Array() {
		if !s.IsObject() {
			continue
		}
		sentence, err := json.Marshal(responseFrame{Sentence: json.RawMessage(s.Raw)})
		if err != nil {
			return err
		}
		frames = append(frames, structure.Frame{Event: eventSentenceEnd, Data: sentence})
	}
	var usage json.RawMessage
	if usageRequested(x.Call.Request) {
		upstreamUsage := x.Canonical.Get("usage")
		usage = clientUsage(json.RawMessage(upstreamUsage.Raw))
		if usage == nil && upstreamUsage.Exists() && upstreamUsage.Type != gjson.Null {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "usage", Details: "the upstream usage has no text_words, the only member of a volcengine speech usage. It was left out."})
		}
	}
	end, err := json.Marshal(finishFrame(usage))
	if err != nil {
		return err
	}
	frames = append(frames, structure.Frame{Event: eventSessionFinish, Data: end})
	if x.Call.Endpoint == "volcspeech.audio.speech~chunked" {
		var buf bytes.Buffer
		for _, f := range frames {
			buf.Write(f.Data)
			buf.WriteByte('\n')
		}
		audioformat.SetBinary(x.Wire, buf.Bytes(), "application/x-ndjson")
		return nil
	}
	body, err := audioformat.WriteSSE(frames)
	if err != nil {
		return err
	}
	audioformat.SetBinary(x.Wire, body, audioformat.SSEMediaType)
	return nil
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
}
