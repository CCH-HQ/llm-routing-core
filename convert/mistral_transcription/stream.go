// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mistraltranscription

import (
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	eventLanguage     = "transcription.language"
	eventTextDelta    = "transcription.text.delta"
	eventSegment      = "transcription.segment"
	eventSegmentDelta = "transcription.segment.delta"
	eventDone         = "transcription.done"
)

type streamDecoder struct{}

// Decode handles decode.
func (streamDecoder) Decode(event, data string) (audioformat.TranscriptStreamEvent, error) {
	doc := gjson.Parse(data)
	for _, key := range []string{"message", "detail"} {
		if e := doc.Get(key); e.Exists() && e.Type != gjson.Null {
			return audioformat.TranscriptStreamEvent{}, fmt.Errorf("mistral transcription stream failed: %s", e.String())
		}
	}
	switch audioformat.FrameType(event, data) {
	case "turn.start", "turn.eager_end", "turn.resume", "turn.end":
		kind := audioformat.FrameType(event, data)
		if ts := doc.Get("time_s"); !gjson.Valid(data) || ts.Type != gjson.Number || ts.Float() < 0 {
			return audioformat.TranscriptStreamEvent{}, fmt.Errorf("%s requires a non-negative time_s", kind)
		}
		if reason := doc.Get("end_reason"); kind == "turn.end" && reason.Str != "threshold" && reason.Str != "timeout" {
			return audioformat.TranscriptStreamEvent{}, fmt.Errorf("turn.end requires threshold or timeout as end_reason")
		}
		return audioformat.TranscriptStreamEvent{Turn: &structure.Frame{Event: kind, Data: []byte(data)}}, nil
	case eventLanguage:
		return audioformat.TranscriptStreamEvent{Language: audioformat.ResultLanguage(doc.Get("audio_language").String())}, nil
	case eventTextDelta:
		return audioformat.TranscriptStreamEvent{Delta: doc.Get("text").String()}, nil
	case eventSegment, eventSegmentDelta:
		span := segmentSpan(doc)
		return audioformat.TranscriptStreamEvent{Segments: []audioformat.Span{span}}, nil
	case eventDone:
		final := transcriptOf(doc)
		return audioformat.TranscriptStreamEvent{Final: &final}, nil
	}
	return audioformat.TranscriptStreamEvent{}, nil
}

type streamLanguage struct {
	Type          string `json:"type"`
	AudioLanguage string `json:"audio_language"`
}

type streamTextDelta struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type streamSegment struct {
	Type      string   `json:"type"`
	Text      string   `json:"text"`
	Start     *float64 `json:"start"`
	End       *float64 `json:"end"`
	SpeakerID *string  `json:"speaker_id,omitempty"`
}

type streamDone struct {
	Model    string           `json:"model"`
	Text     string           `json:"text"`
	Language *string          `json:"language"`
	Segments []mistralSegment `json:"segments"`
	Usage    mistralUsage     `json:"usage"`
	Type     string           `json:"type"`
}

func languageCode(code string) bool {
	if len(code) != 2 {
		return false
	}
	for i := range len(code) {
		c := code[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

type streamEncoder struct {
	model string
}

// Language handles language.
func (streamEncoder) Language(code string) ([]structure.Frame, error) {
	if !languageCode(code) {
		return nil, nil
	}
	return audioformat.JSONFrame(eventLanguage, streamLanguage{Type: eventLanguage, AudioLanguage: code})
}

// Delta handles delta.
func (streamEncoder) Delta(text string) ([]structure.Frame, error) {
	return audioformat.JSONFrame(eventTextDelta, streamTextDelta{Type: eventTextDelta, Text: text})
}

// Segment handles segment.
func (streamEncoder) Segment(span audioformat.Span) ([]structure.Frame, error) {
	seg := streamSegment{Type: eventSegment, Text: span.Text, Start: span.StartTime(), End: span.EndTime()}
	if span.Speaker != "" {
		seg.SpeakerID = structure.Ptr(span.Speaker)
	}
	return audioformat.JSONFrame(eventSegment, seg)
}

// Done handles done.
func (e streamEncoder) Done(t audioformat.Transcript) ([]structure.Frame, error) {
	out, err := clientTranscript(e.model, t)
	if err != nil {
		return nil, err
	}
	done := streamDone{Model: out.Model, Text: out.Text, Language: out.Language, Segments: out.Segments, Usage: out.Usage, Type: eventDone}
	if done.Language != nil && !languageCode(*done.Language) {
		done.Language = nil
	}
	return audioformat.JSONFrame(eventDone, done)
}

// Stream handles stream.
func Stream() audioformat.TranscriptionStream {
	return audioformat.TranscriptionStream{
		NewDecoder: func() audioformat.TranscriptionStreamDecoder { return streamDecoder{} },
		NewEncoder: func(call structure.Call) audioformat.TranscriptionStreamEncoder {
			return streamEncoder{model: call.Model}
		},
	}
}
