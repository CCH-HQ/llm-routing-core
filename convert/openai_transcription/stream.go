// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaitranscription

import (
	"encoding/json"
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	eventTextDelta   = "transcript.text.delta"
	eventTextSegment = "transcript.text.segment"
	eventTextDone    = "transcript.text.done"
)

func StreamsModel(model string) bool {
	return model != "whisper-1"
}

type streamDecoder struct{}

// Decode handles decode.
func (streamDecoder) Decode(event, data string) (audioformat.TranscriptStreamEvent, error) {
	doc := gjson.Parse(data)
	if e := doc.Get("error"); e.Exists() && e.Type != gjson.Null {
		message := e.Get("message").String()
		if message == "" {
			message = e.String()
		}
		return audioformat.TranscriptStreamEvent{}, fmt.Errorf("openai transcription stream failed: %s", message)
	}
	switch audioformat.FrameType(event, data) {
	case eventTextDelta:
		return audioformat.TranscriptStreamEvent{Delta: doc.Get("delta").String()}, nil
	case eventTextSegment:
		span := audioformat.Span{Text: doc.Get("text").String(), Start: doc.Get("start").Float(), End: doc.Get("end").Float(), Speaker: doc.Get("speaker").String()}
		return audioformat.TranscriptStreamEvent{Segments: []audioformat.Span{span}}, nil
	case eventTextDone:
		final := &audioformat.Transcript{Text: doc.Get("text").String(), Language: audioformat.ResultLanguage(doc.Get("languages.0.code").String())}
		if u := doc.Get("usage"); u.IsObject() {
			final.Usage = json.RawMessage(u.Raw)
		}
		return audioformat.TranscriptStreamEvent{Final: final}, nil
	}
	return audioformat.TranscriptStreamEvent{}, nil
}

type textDelta struct {
	Type  string `json:"type"`
	Delta string `json:"delta"`
}

type textSegment struct {
	Type    string  `json:"type"`
	ID      string  `json:"id"`
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Text    string  `json:"text"`
	Speaker string  `json:"speaker"`
}

type tokenUsage struct {
	Type         string `json:"type"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	TotalTokens  int64  `json:"total_tokens"`
}

type textDone struct {
	Type  string      `json:"type"`
	Text  string      `json:"text"`
	Usage *tokenUsage `json:"usage,omitempty"`
}

type streamEncoder struct {
	diarized bool
	segments int
}

// Language handles language.
func (*streamEncoder) Language(string) ([]structure.Frame, error) { return nil, nil }

// Delta handles delta.
func (*streamEncoder) Delta(text string) ([]structure.Frame, error) {
	return audioformat.JSONFrame("", textDelta{Type: eventTextDelta, Delta: text})
}

// Segment handles segment.
func (e *streamEncoder) Segment(span audioformat.Span) ([]structure.Frame, error) {
	if !e.diarized {
		return nil, nil
	}
	id := fmt.Sprintf("seg_%d", e.segments)
	e.segments++
	return audioformat.JSONFrame("", textSegment{Type: eventTextSegment, ID: id, Start: span.Start, End: span.End, Text: span.Text, Speaker: span.Speaker})
}

// Done handles done.
func (*streamEncoder) Done(t audioformat.Transcript) ([]structure.Frame, error) {
	done := textDone{Type: eventTextDone, Text: t.Text}
	if input, output, total, ok := audioformat.TokenUsage(t.Usage); ok {
		done.Usage = &tokenUsage{Type: "tokens", InputTokens: input, OutputTokens: output, TotalTokens: total}
	}
	return audioformat.JSONFrame("", done)
}

// Stream handles stream.
func Stream() audioformat.TranscriptionStream {
	return audioformat.TranscriptionStream{
		Upstream:   StreamsModel,
		NewDecoder: func() audioformat.TranscriptionStreamDecoder { return streamDecoder{} },
		NewEncoder: func(call structure.Call) audioformat.TranscriptionStreamEncoder {
			return &streamEncoder{diarized: clientResponseFormat(call.Request) == formatDiarized}
		},
	}
}
