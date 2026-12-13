// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package audioformat

import (
	"encoding/json"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type SpeechStreamEvent struct {
	Audio []byte

	Usage json.RawMessage

	Done bool
}

// SpeechStreamDecoder defines the interface for speech stream decoder.
type SpeechStreamDecoder interface {
	Decode(event, data string) (SpeechStreamEvent, error)
}

// SpeechStreamEncoder defines the interface for speech stream encoder.
type SpeechStreamEncoder interface {
	Audio(chunk []byte) ([]structure.Frame, error)

	Done(usage json.RawMessage) ([]structure.Frame, error)
}

type SpeechStream struct {
	Upstream func(model string) bool

	Output func(request *structure.Wire) (SpeechOutput, error)

	NewDecoder func() SpeechStreamDecoder

	NewEncoder func(call structure.Call) SpeechStreamEncoder
}

type TranscriptStreamEvent struct {
	// Turn is a Mistral turn-detection frame, independent of transcript text.
	Turn *structure.Frame

	Delta string

	Language string

	Segments []Span

	Final *Transcript
}

// TranscriptionStreamDecoder defines the interface for transcription stream decoder.
type TranscriptionStreamDecoder interface {
	Decode(event, data string) (TranscriptStreamEvent, error)
}

// TranscriptionStreamEncoder defines the interface for transcription stream encoder.
type TranscriptionStreamEncoder interface {
	Language(code string) ([]structure.Frame, error)

	Delta(text string) ([]structure.Frame, error)

	Segment(span Span) ([]structure.Frame, error)

	Done(t Transcript) ([]structure.Frame, error)
}

type TranscriptionStream struct {
	Upstream func(model string) bool

	NewDecoder func() TranscriptionStreamDecoder

	NewEncoder func(call structure.Call) TranscriptionStreamEncoder
}

func SpeechNeedsTranscode(got, want SpeechOutput) bool {
	switch {
	case got.Format != want.Format:
		return true
	case want.Format == FormatPCM:
		return got.SampleRate != want.SampleRate
	case want.Format == FormatWAV && want.SampleRate > 0:
		return got.SampleRate != want.SampleRate
	}
	return false
}

// TokenUsage handles token usage.
func TokenUsage(usage json.RawMessage) (input, output, total int64, ok bool) {
	if len(usage) == 0 {
		return 0, 0, 0, false
	}
	doc := gjson.ParseBytes(usage)
	in, out := doc.Get("input_tokens"), doc.Get("output_tokens")
	if in.Type != gjson.Number && out.Type != gjson.Number {
		in, out = doc.Get("prompt_tokens"), doc.Get("completion_tokens")
	}
	if in.Type != gjson.Number && out.Type != gjson.Number {
		return 0, 0, 0, false
	}
	input, output = in.Int(), out.Int()
	total = input + output
	if t := doc.Get("total_tokens"); t.Type == gjson.Number {
		total = t.Int()
	}
	return input, output, total, true
}

// JSONFrame handles JSON frame.
func JSONFrame(event string, v any) ([]structure.Frame, error) {
	data, err := structure.MarshalRaw(v)
	if err != nil {
		return nil, err
	}
	return []structure.Frame{{Event: event, Data: data}}, nil
}

// FrameType handles frame type.
func FrameType(event, data string) string {
	if event != "" {
		return event
	}
	return gjson.Get(data, "type").String()
}
