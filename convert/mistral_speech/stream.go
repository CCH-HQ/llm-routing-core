// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mistralspeech

import (
	"encoding/json"
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	eventAudioDelta = "speech.audio.delta"
	eventAudioDone  = "speech.audio.done"
)

// StreamOutput handles stream output.
func StreamOutput(request *structure.Wire) (audioformat.SpeechOutput, error) {
	return requestedOutput(request), nil
}

type streamDecoder struct{}

// Decode handles decode.
func (streamDecoder) Decode(event, data string) (audioformat.SpeechStreamEvent, error) {
	doc := gjson.Parse(data)
	for _, key := range []string{"message", "detail"} {
		if e := doc.Get(key); e.Exists() && e.Type != gjson.Null {
			return audioformat.SpeechStreamEvent{}, fmt.Errorf("mistral speech stream failed: %s", e.String())
		}
	}
	switch audioformat.FrameType(event, data) {
	case eventAudioDelta:
		audio, err := structure.DecodeBase64("audio_data", doc.Get("audio_data").String())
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
	Type      string `json:"type"`
	AudioData string `json:"audio_data"`
}

type doneUsage struct {
	PromptTokensDetails json.RawMessage `json:"prompt_tokens_details,omitempty"`
	ServiceTier         *string         `json:"service_tier,omitempty"`
	PromptAudioSeconds  *int64          `json:"prompt_audio_seconds,omitempty"`
	PromptTokens        int64           `json:"prompt_tokens"`
	CompletionTokens    int64           `json:"completion_tokens"`
	TotalTokens         int64           `json:"total_tokens"`
}

type audioDone struct {
	Type  string    `json:"type"`
	Usage doneUsage `json:"usage"`
}

type streamEncoder struct{}

// Audio handles audio.
func (streamEncoder) Audio(chunk []byte) ([]structure.Frame, error) {
	return audioformat.JSONFrame(eventAudioDelta, audioDelta{Type: eventAudioDelta, AudioData: audioformat.Base64(chunk)})
}

// Done handles done.
func (streamEncoder) Done(usage json.RawMessage) ([]structure.Frame, error) {
	input, output, total, _ := audioformat.TokenUsage(usage)
	out := doneUsage{PromptTokens: input, CompletionTokens: output, TotalTokens: total}
	// Usage already in Mistral's shape is copied whole. Usage with a field of
	// the wrong type keeps the token counts read above instead of failing the
	// stream after the audio has been sent.
	if native := out; gjson.GetBytes(usage, "prompt_tokens").Exists() && json.Unmarshal(usage, &native) == nil {
		out = native
	}
	return audioformat.JSONFrame(eventAudioDone, audioDone{Type: eventAudioDone, Usage: out})
}

// Stream handles stream.
func Stream() audioformat.SpeechStream {
	return audioformat.SpeechStream{
		Output:     StreamOutput,
		NewDecoder: func() audioformat.SpeechStreamDecoder { return streamDecoder{} },
		NewEncoder: func(structure.Call) audioformat.SpeechStreamEncoder { return streamEncoder{} },
	}
}
