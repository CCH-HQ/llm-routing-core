// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaispeech

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	eventAudioDelta = "speech.audio.delta"
	eventAudioDone  = "speech.audio.done"
)

func StreamsModel(model string) bool {
	return model != "tts-1" && !strings.HasPrefix(model, "tts-1-")
}

// StreamOutput handles stream output.
func StreamOutput(request *structure.Wire) (audioformat.SpeechOutput, error) {
	return requestedOutput(request), nil
}

type streamDecoder struct{}

// Decode handles decode.
func (streamDecoder) Decode(event, data string) (audioformat.SpeechStreamEvent, error) {
	doc := gjson.Parse(data)
	if e := doc.Get("error"); e.Exists() && e.Type != gjson.Null {
		message := e.Get("message").String()
		if message == "" {
			message = e.String()
		}
		return audioformat.SpeechStreamEvent{}, fmt.Errorf("openai speech stream failed: %s", message)
	}
	switch audioformat.FrameType(event, data) {
	case eventAudioDelta:
		audio, err := structure.DecodeBase64("audio", doc.Get("audio").String())
		if err != nil {
			return audioformat.SpeechStreamEvent{}, err
		}
		return audioformat.SpeechStreamEvent{Audio: audio}, nil
	case eventAudioDone:
		ev := audioformat.SpeechStreamEvent{Done: true}
		if u := doc.Get("usage"); u.IsObject() {
			ev.Usage = json.RawMessage(u.Raw)
		}
		return ev, nil
	}
	return audioformat.SpeechStreamEvent{}, nil
}

type audioDelta struct {
	Type  string `json:"type"`
	Audio string `json:"audio"`
}

type doneUsage struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	TotalTokens  int64 `json:"total_tokens"`
}

type audioDone struct {
	Type  string    `json:"type"`
	Usage doneUsage `json:"usage"`
}

type streamEncoder struct{}

// Audio handles audio.
func (streamEncoder) Audio(chunk []byte) ([]structure.Frame, error) {
	return audioformat.JSONFrame("", audioDelta{Type: eventAudioDelta, Audio: audioformat.Base64(chunk)})
}

// Done handles done.
func (streamEncoder) Done(usage json.RawMessage) ([]structure.Frame, error) {
	input, output, total, _ := audioformat.TokenUsage(usage)
	return audioformat.JSONFrame("", audioDone{Type: eventAudioDone, Usage: doneUsage{InputTokens: input, OutputTokens: output, TotalTokens: total}})
}

// Stream handles stream.
func Stream() audioformat.SpeechStream {
	return audioformat.SpeechStream{
		Upstream:   StreamsModel,
		Output:     StreamOutput,
		NewDecoder: func() audioformat.SpeechStreamDecoder { return streamDecoder{} },
		NewEncoder: func(structure.Call) audioformat.SpeechStreamEncoder { return streamEncoder{} },
	}
}
