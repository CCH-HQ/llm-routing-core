// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package audioformat provides audioformat primitives.
package audioformat

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"mime"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"golang.org/x/text/language"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	FormatMP3   = "mp3"
	FormatOpus  = "opus"
	FormatAAC   = "aac"
	FormatFLAC  = "flac"
	FormatWAV   = "wav"
	FormatPCM   = "pcm"
	FormatMulaw = "mulaw"
	FormatAlaw  = "alaw"
)

const DefaultSampleRate = 24000

const TelephonySampleRate = 8000

var Formats = []string{FormatMP3, FormatOpus, FormatAAC, FormatFLAC, FormatWAV, FormatPCM, FormatMulaw, FormatAlaw}

var mediaTypes = map[string]string{
	FormatMP3:   "audio/mpeg",
	FormatOpus:  "audio/ogg",
	FormatAAC:   "audio/aac",
	FormatFLAC:  "audio/flac",
	FormatWAV:   "audio/wav",
	FormatPCM:   "audio/pcm",
	FormatMulaw: "audio/basic",
	FormatAlaw:  "audio/x-alaw-basic",
}

type SpeechOutput struct {
	Format     string
	SampleRate int
}

// MediaType handles media type.
func (o SpeechOutput) MediaType() string {
	mt := mediaTypes[o.Format]
	switch {
	case o.Format == FormatPCM:
		rate := o.SampleRate
		if rate <= 0 {
			rate = DefaultSampleRate
		}
		return mt + ";rate=" + strconv.Itoa(rate)
	case o.Format == FormatWAV && o.SampleRate > 0:
		return mt + ";rate=" + strconv.Itoa(o.SampleRate)
	}
	return mt
}

// PlainMediaType handles plain media type.
func PlainMediaType(mediaType string) string {
	mt, _, err := mime.ParseMediaType(mediaType)
	if err != nil {
		return mediaType
	}
	return mt
}

// ParseMediaType parses media type from its wire or text representation.
func ParseMediaType(mediaType string) (SpeechOutput, bool) {
	mt, params, err := mime.ParseMediaType(strings.TrimSpace(mediaType))
	if err != nil {
		return SpeechOutput{}, false
	}
	out := SpeechOutput{}
	switch strings.ToLower(mt) {
	case "audio/mpeg", "audio/mp3":
		out.Format = FormatMP3
	case "audio/ogg", "audio/opus":
		out.Format = FormatOpus
	case "audio/aac":
		out.Format = FormatAAC
	case "audio/flac", "audio/x-flac":
		out.Format = FormatFLAC
	case "audio/wav", "audio/x-wav", "audio/wave":
		out.Format = FormatWAV
	case "audio/pcm", "audio/l16":
		out.Format = FormatPCM
		out.SampleRate = DefaultSampleRate
	case "audio/basic", "audio/mulaw", "audio/x-mulaw":
		out.Format = FormatMulaw
		out.SampleRate = TelephonySampleRate
	case "audio/x-alaw-basic", "audio/alaw":
		out.Format = FormatAlaw
		out.SampleRate = TelephonySampleRate
	default:
		return SpeechOutput{}, false
	}
	if r, err := strconv.Atoi(params["rate"]); err == nil && r > 0 {
		out.SampleRate = r
	}
	return out, true
}

// UpstreamMediaType handles upstream media type.
func UpstreamMediaType(contentType string, requested SpeechOutput) string {
	got, ok := ParseMediaType(contentType)
	switch {
	case !ok:
		return requested.MediaType()
	case got.Format == requested.Format:
		if _, params, err := mime.ParseMediaType(contentType); err == nil && params["rate"] == "" {
			got.SampleRate = requested.SampleRate
		}
		return got.MediaType()
	}
	return got.MediaType()
}

// RequestedSpeech handles requested speech.
func RequestedSpeech(c *structure.Doc) (SpeechOutput, bool) {
	out := SpeechOutput{Format: FormatMP3}
	if f := c.Get("outputFormat"); f.Exists() {
		if !slices.Contains(Formats, f.String()) {
			return SpeechOutput{Format: f.String()}, false
		}
		out.Format = f.String()
	}
	if r := c.Get("ext.AudioOutputRequest.sampleRate"); r.Type == gjson.Number && r.Int() > 0 && (out.Format == FormatPCM || out.Format == FormatWAV) {
		out.SampleRate = int(r.Int())
	}
	switch {
	case out.Format == FormatPCM && out.SampleRate == 0:
		out.SampleRate = DefaultSampleRate
	case out.Format == FormatMulaw || out.Format == FormatAlaw:
		out.SampleRate = TelephonySampleRate
	}
	return out, true
}

// SetRequestedSpeech handles set requested speech.
func SetRequestedSpeech(c *structure.Doc, out SpeechOutput) error {
	if err := c.Set("outputFormat", out.Format); err != nil {
		return err
	}
	req := ext.AudioOutputRequest{Format: structure.Ptr(out.Format)}
	if (out.Format == FormatPCM || out.Format == FormatWAV) && out.SampleRate > 0 {
		req.SampleRate = structure.Ptr(int64(out.SampleRate))
	}
	return c.Set("ext.AudioOutputRequest", req)
}

// UnsupportedFormat handles unsupported format.
func UnsupportedFormat(format string) error {
	return &structure.UnsupportedError{Field: "outputFormat", Reason: "audio format " + format + " can only be produced by the client's own vendor"}
}

// SetSpeechAudio handles set speech audio.
func SetSpeechAudio(c *structure.Doc, audio []byte, mediaType string) error {
	if len(audio) == 0 {
		return fmt.Errorf("speech response has no audio")
	}
	if err := c.Set("audio", base64.StdEncoding.EncodeToString(audio)); err != nil {
		return err
	}
	if mediaType != "" {
		if err := c.Set("response.headers", map[string]string{"content-type": mediaType}); err != nil {
			return err
		}
	}
	return c.SetRaw("warnings", []byte("[]"))
}

// SpeechAudio handles speech audio.
func SpeechAudio(c *structure.Doc) ([]byte, string, error) {
	audio, err := structure.DecodeBase64("audio", c.Get("audio").String())
	if err != nil {
		return nil, "", err
	}
	if len(audio) == 0 {
		return nil, "", fmt.Errorf("speech response has no audio")
	}
	return audio, c.Get("response.headers.content-type").String(), nil
}

type TranscriptionInput struct {
	Audio     []byte
	MediaType string
	Options   ext.TranscriptionOptions
}

// SetTranscriptionInput handles set transcription input.
func SetTranscriptionInput(c *structure.Doc, audio []byte, mediaType, filename string, opts ext.TranscriptionOptions) error {
	if len(audio) == 0 && structure.Deref(opts.AudioURL) == "" {
		return fmt.Errorf("transcription request has no audio")
	}
	if mt, _, err := mime.ParseMediaType(mediaType); err == nil {
		mediaType = mt
	}
	if mediaType == "" || mediaType == "application/octet-stream" {
		mediaType = structure.ExtensionToMediaType(filename)
	}
	if len(audio) > 0 {
		if err := c.Set("audio", base64.StdEncoding.EncodeToString(audio)); err != nil {
			return err
		}
	}
	if len(audio) > 0 || (mediaType != "" && mediaType != "application/octet-stream") {
		if err := c.Set("mediaType", mediaType); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(opts)
	if err != nil {
		return err
	}
	if string(raw) == "{}" {
		return nil
	}
	return c.SetRaw("ext.TranscriptionOptions", raw)
}

// AddressFilename handles address filename.
func AddressFilename(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	name := path.Base(u.Path)
	if name == "." || name == "/" {
		return ""
	}
	return name
}

// ReadTranscriptionInput handles read transcription input.
func ReadTranscriptionInput(c *structure.Doc) (TranscriptionInput, error) {
	audio, err := structure.DecodeBase64("audio", c.Get("audio").String())
	if err != nil {
		return TranscriptionInput{}, err
	}
	in := TranscriptionInput{Audio: audio, MediaType: c.Get("mediaType").String()}
	if o := c.Get("ext.TranscriptionOptions"); o.IsObject() {
		if err := json.Unmarshal([]byte(o.Raw), &in.Options); err != nil {
			return TranscriptionInput{}, fmt.Errorf("ext.TranscriptionOptions: %w", err)
		}
	}
	if !in.HasAudio() && in.AudioURL() == "" {
		return TranscriptionInput{}, fmt.Errorf("transcription request has no audio")
	}
	return in, nil
}

// SetClientCallback handles set client callback.
func SetClientCallback(c *structure.Doc, address, wireField string) error {
	if strings.TrimSpace(address) == "" {
		return nil
	}
	return c.Set("ext.ClientCallback", ext.ClientCallback{URL: address, WireField: structure.Ptr(wireField)})
}

// RequestLanguage handles request language.
func RequestLanguage(code string) (string, bool) {
	parts := strings.FieldsFunc(strings.TrimSpace(code), func(r rune) bool { return r == '-' || r == '_' })
	if len(parts) == 0 {
		return "", false
	}
	base, err := language.ParseBase(strings.ToLower(parts[0]))
	if err != nil || base.String() == "und" {
		return "", false
	}
	parts[0] = base.String()
	for i, p := range parts[1:] {
		switch len(p) {
		case 2:
			p = strings.ToUpper(p)
		case 4:
			p = strings.ToUpper(p[:1]) + strings.ToLower(p[1:])
		default:
			p = strings.ToLower(p)
		}
		parts[i+1] = p
	}
	return strings.Join(parts, "-"), true
}

// CanonicalLanguage handles canonical language.
func CanonicalLanguage(code string) (string, bool) {
	tag, ok := RequestLanguage(code)
	if !ok {
		return "", false
	}
	primary, _, _ := strings.Cut(tag, "-")
	return primary, true
}

// ResultLanguage handles result language.
func ResultLanguage(code string) string {
	canonical, _ := CanonicalLanguage(code)
	return canonical
}

// ISO3Language handles iso3language.
func ISO3Language(code string) string {
	base, err := language.ParseBase(code)
	if err != nil || base.String() == "und" {
		return code
	}
	return base.ISO3()
}

// SetLanguage handles set language.
func SetLanguage(x *structure.Exchange, opts *ext.TranscriptionOptions, code string) {
	if code == "" {
		return
	}
	tag, ok := RequestLanguage(code)
	if !ok {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "language", Details: code + " is not a language tag; the upstream detects the language."})
		return
	}
	opts.Language = structure.Ptr(tag)
}

// Language handles language.
func (in TranscriptionInput) Language() string {
	tag, _ := RequestLanguage(structure.Deref(in.Options.Language))
	return tag
}

// PrimaryLanguage handles primary language.
func (in TranscriptionInput) PrimaryLanguage(x *structure.Exchange, target string, iso6391 bool) string {
	tag := in.Language()
	if tag == "" {
		return ""
	}
	primary, rest, _ := strings.Cut(tag, "-")
	if iso6391 && len(primary) != 2 {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "language", Details: target + " takes ISO 639-1 language codes and " + primary + " has none; the upstream detects the language."})
		return ""
	}
	if rest != "" {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "language", Details: target + " takes a language code without a region; " + tag + " is sent as " + primary + "."})
	}
	return primary
}

// Prompt handles prompt.
func (in TranscriptionInput) Prompt() string { return structure.Deref(in.Options.Prompt) }

// AudioURL handles audio URL.
func (in TranscriptionInput) AudioURL() string { return structure.Deref(in.Options.AudioURL) }

func (in TranscriptionInput) HasAudio() bool { return len(in.Audio) > 0 }

// RequireAudio handles require audio.
func (in TranscriptionInput) RequireAudio(format string) ([]byte, error) {
	if in.HasAudio() {
		return in.Audio, nil
	}
	return nil, &structure.UnsupportedError{Field: "audio", Reason: format + " only takes uploaded audio, and the request gives an audio address"}
}

// RequireAudioURL handles require audio URL.
func (in TranscriptionInput) RequireAudioURL(format string) (string, error) {
	if u := in.AudioURL(); u != "" {
		return u, nil
	}
	return "", &structure.UnsupportedError{Field: "audioUrl", Reason: format + " only reads audio from an address, and the uploaded audio was not staged"}
}

func (in TranscriptionInput) Translate() bool {
	return in.Options.Task != nil && *in.Options.Task == ext.TranscriptionOptionsTaskTranslate
}

func (in TranscriptionInput) Diarize() bool {
	return structure.Deref(in.Options.Diarize) || structure.Deref(in.Options.ResponseFormat) == "diarized_json"
}

func (in TranscriptionInput) WantsWords() bool {
	return slices.Contains(in.Options.TimestampGranularities, ext.TranscriptionOptionsTimestampGranularitiesWord)
}

// Filename returns the multipart upload filename for the transcription audio.
func (in TranscriptionInput) Filename() string {
	ext := structure.MediaTypeToExtension(in.MediaType)
	if ext == "" || ext == "octet-stream" || ext == "*" {
		return "audio"
	}
	return "audio." + ext
}

// RejectTranslation handles reject translation.
func (in TranscriptionInput) RejectTranslation(format string) error {
	if in.Translate() {
		return &structure.UnsupportedError{Field: "task", Reason: format + " has no translation to English"}
	}
	return nil
}

type Span struct {
	Text         string
	Start        float64
	End          float64
	Speaker      string
	StartUnknown bool
	EndUnknown   bool
}

func (s Span) StartTime() *float64 {
	if s.StartUnknown {
		return nil
	}
	return &s.Start
}

func (s Span) EndTime() *float64 {
	if s.EndUnknown {
		return nil
	}
	return &s.End
}

type Transcript struct {
	Text     string
	Language string
	Duration *float64
	Segments []Span
	Words    []Span
	Task     string
	Usage    json.RawMessage
}

func spanOf(s Span) ext.TranscriptionSpan {
	out := ext.TranscriptionSpan{Text: s.Text, StartSecond: s.StartTime(), EndSecond: s.EndTime()}
	if s.Speaker != "" {
		out.Speaker = structure.Ptr(s.Speaker)
	}
	return out
}

// SetTranscript handles set transcript.
func SetTranscript(c *structure.Doc, t Transcript) error {
	v4Segments := make([]map[string]any, 0, len(t.Segments))
	source := t.Segments
	if len(source) == 0 {
		source = t.Words
	}
	for _, s := range source {
		if s.StartUnknown || s.EndUnknown {
			continue
		}
		v4Segments = append(v4Segments, map[string]any{"text": s.Text, "startSecond": s.Start, "endSecond": s.End})
	}
	fields := map[string]any{"text": t.Text, "segments": v4Segments, "warnings": []any{}}
	if t.Language != "" {
		fields["language"] = t.Language
	}
	if t.Duration != nil {
		fields["durationInSeconds"] = *t.Duration
	}
	if len(t.Usage) > 0 {
		fields["usage"] = t.Usage
	}
	for k, v := range fields {
		if err := c.Set(k, v); err != nil {
			return err
		}
	}
	detail := ext.TranscriptionDetail{}
	for _, s := range t.Segments {
		detail.Segments = append(detail.Segments, spanOf(s))
	}
	for _, w := range t.Words {
		detail.Words = append(detail.Words, spanOf(w))
	}
	if t.Task != "" {
		task := ext.TranscriptionDetailTask(t.Task)
		detail.Task = &task
	}
	if detail.Segments == nil && detail.Words == nil && detail.Task == nil {
		return nil
	}
	return c.Set("ext.TranscriptionDetail", detail)
}

func readSpans(r gjson.Result) []Span {
	var out []Span
	for _, s := range r.Array() {
		start, end := s.Get("startSecond"), s.Get("endSecond")
		out = append(out, Span{Text: s.Get("text").String(), Start: start.Float(), End: end.Float(), Speaker: s.Get("speaker").String(), StartUnknown: start.Type == gjson.Null, EndUnknown: end.Type == gjson.Null})
	}
	return out
}

// ReadTranscript handles read transcript.
func ReadTranscript(c *structure.Doc) Transcript {
	t := Transcript{Text: c.Get("text").String(), Language: c.Get("language").String(), Task: c.Get("ext.TranscriptionDetail.task").String()}
	if d := c.Get("durationInSeconds"); d.Type == gjson.Number {
		v := d.Float()
		t.Duration = &v
	}
	if u := c.Get("usage"); u.IsObject() {
		t.Usage = json.RawMessage(u.Raw)
	}
	detail := c.Get("ext.TranscriptionDetail")
	t.Segments = readSpans(detail.Get("segments"))
	t.Words = readSpans(detail.Get("words"))
	if len(t.Segments) == 0 && len(t.Words) == 0 {
		t.Segments = readSpans(c.Get("segments"))
	}
	return t
}

// SpeakerSegments handles speaker segments.
func (t Transcript) SpeakerSegments() []Span {
	if len(t.Segments) > 0 || len(t.Words) == 0 {
		return t.Segments
	}
	out := make([]Span, 0, len(t.Words))
	for _, w := range t.Words {
		if n := len(out); n > 0 && out[n-1].Speaker == w.Speaker {
			out[n-1].Text = strings.TrimSpace(out[n-1].Text + " " + w.Text)
			out[n-1].End = w.End
			continue
		}
		out = append(out, w)
	}
	return out
}

// SentenceSegments handles sentence segments.
func (t Transcript) SentenceSegments() []Span {
	if len(t.Segments) > 0 {
		return t.Segments
	}
	if slices.ContainsFunc(t.Words, func(w Span) bool { return w.Speaker != "" }) {
		return t.SpeakerSegments()
	}
	if t.Text == "" {
		return nil
	}
	return []Span{{Text: t.Text, End: t.DurationOrEnd()}}
}

// SpeakerNumbers handles speaker numbers.
func SpeakerNumbers(spans []Span) map[string]int {
	out := map[string]int{}
	var labels []string
	for _, s := range spans {
		if s.Speaker == "" {
			continue
		}
		if _, seen := out[s.Speaker]; !seen {
			out[s.Speaker] = len(labels)
			labels = append(labels, s.Speaker)
		}
	}
	parsed := map[string]int{}
	used := map[int]bool{}
	for _, label := range labels {
		digits := strings.TrimLeftFunc(label, func(r rune) bool { return r < '0' || r > '9' })
		n, err := strconv.Atoi(digits)
		if err != nil || digits == "" || used[n] {
			return out
		}
		used[n] = true
		parsed[label] = n
	}
	return parsed
}

const wordsPerCue = 12

// TimedSegments handles timed segments.
func (t Transcript) TimedSegments() []Span {
	if len(t.Segments) > 0 || len(t.Words) == 0 {
		return t.Segments
	}
	out := make([]Span, 0, len(t.Words))
	count := 0
	for _, w := range t.Words {
		if n := len(out); n > 0 && out[n-1].Speaker == w.Speaker && count < wordsPerCue {
			out[n-1].Text = strings.TrimSpace(out[n-1].Text + " " + w.Text)
			out[n-1].End = w.End
			count++
			continue
		}
		out = append(out, w)
		count = 1
	}
	return out
}

// DurationOrEnd handles duration or end.
func (t Transcript) DurationOrEnd() float64 {
	if t.Duration != nil {
		return *t.Duration
	}
	end := 0.0
	for _, s := range append(append([]Span(nil), t.Segments...), t.Words...) {
		end = math.Max(end, s.End)
	}
	return end
}

func subtitleTime(seconds float64, sep string) string {
	if seconds < 0 {
		seconds = 0
	}
	ms := int64(math.Round(seconds * 1000))
	return fmt.Sprintf("%02d:%02d:%02d%s%03d", ms/3600000, ms/60000%60, ms/1000%60, sep, ms%1000)
}

// SRT handles srt.
func SRT(segments []Span) string {
	var b strings.Builder
	for i, s := range segments {
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n\n", i+1, subtitleTime(s.Start, ","), subtitleTime(s.End, ","), strings.TrimSpace(s.Text))
	}
	return b.String()
}

// VTT handles vtt.
func VTT(segments []Span) string {
	var b strings.Builder
	b.WriteString("WEBVTT\n\n")
	for _, s := range segments {
		fmt.Fprintf(&b, "%s --> %s\n%s\n\n", subtitleTime(s.Start, "."), subtitleTime(s.End, "."), strings.TrimSpace(s.Text))
	}
	return b.String()
}

// SetBinary handles set binary.
func SetBinary(w *structure.Wire, data []byte, mediaType string) {
	w.Binary = data
	if mediaType != "" {
		w.Header.Set("Content-Type", mediaType)
	}
}

// ToMillis converts a duration or timestamp in seconds to the nearest integer millisecond.
func ToMillis(seconds float64) int64 {
	return int64(math.Round(seconds * 1000))
}

// AssignWordsToSegments partitions words across segments so each word belongs to
// at most one segment without duplicating zero-duration boundary words or dropping
// words that slightly straddle segment boundaries due to floating-point rounding.
func AssignWordsToSegments(segments, words []Span) [][]Span {
	if len(segments) == 0 {
		return nil
	}
	assigned := make([][]Span, len(segments))
	if len(words) == 0 {
		return assigned
	}
	ordered := true
	for i := 1; i < len(segments); i++ {
		if segments[i].Start < segments[i-1].Start || (segments[i].Start == segments[i-1].Start && segments[i].End < segments[i-1].End) {
			ordered = false
			break
		}
	}
	if !ordered {
		for _, w := range words {
			best := bestSegmentForWord(segments, w)
			assigned[best] = append(assigned[best], w)
		}
		return assigned
	}
	segIdx := 0
	prevMid := math.Inf(-1)
	for _, w := range words {
		mid := 0.5 * (w.Start + w.End)
		if mid < prevMid {
			segIdx = 0
		}
		prevMid = mid
		for segIdx+1 < len(segments) {
			cur, next := segments[segIdx], segments[segIdx+1]
			split := 0.5 * (cur.End + next.Start)
			if mid < split {
				break
			}
			if mid == split {
				if w.Speaker != "" && cur.Speaker == w.Speaker && next.Speaker != w.Speaker {
					break
				}
				if cur.Start == cur.End && cur.End == w.Start && len(assigned[segIdx]) == 0 {
					break
				}
			}
			segIdx++
		}
		assigned[segIdx] = append(assigned[segIdx], w)
	}
	return assigned
}

func bestSegmentForWord(segments []Span, w Span) int {
	mid := 0.5 * (w.Start + w.End)
	bestIdx := 0
	bestOverlap := -1.0
	bestDist := math.Inf(1)
	for i, s := range segments {
		overlap := math.Min(s.End, w.End) - math.Max(s.Start, w.Start)
		if overlap > 0 {
			if overlap > bestOverlap || (overlap == bestOverlap && w.Speaker != "" && s.Speaker == w.Speaker && segments[bestIdx].Speaker != w.Speaker) {
				bestOverlap = overlap
				bestIdx = i
			}
			continue
		}
		if bestOverlap > 0 {
			continue
		}
		var dist float64
		switch {
		case mid < s.Start:
			dist = s.Start - mid
		case mid > s.End:
			dist = mid - s.End
		default:
			dist = 0
		}
		if dist < bestDist {
			bestDist = dist
			bestIdx = i
		} else if dist == 0 && bestDist == 0 {
			if w.Speaker != "" && s.Speaker == w.Speaker && segments[bestIdx].Speaker != w.Speaker {
				bestIdx = i
			} else if mid == s.Start && mid == segments[bestIdx].End && (w.Speaker == "" || segments[bestIdx].Speaker != w.Speaker) {
				bestIdx = i
			}
		}
	}
	return bestIdx
}

// CeilSeconds handles ceil seconds.
func CeilSeconds(seconds float64) int64 {
	return int64(math.Ceil(seconds))
}

// Base64 handles base64.
func Base64(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

// SetJSON handles set JSON.
func SetJSON(w *structure.Wire, v any) error {
	body, err := structure.MarshalRaw(v)
	if err != nil {
		return err
	}
	w.Body = body
	w.Header.Set("Content-Type", "application/json")
	return nil
}
