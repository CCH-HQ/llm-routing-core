// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package dashscopespeech

import (
	"encoding/json"
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const eventResult = "result"

const finishStop = "stop"

// StreamOutput handles stream output.
func StreamOutput(*structure.Wire) (audioformat.SpeechOutput, error) {
	return audioformat.SpeechOutput{Format: audioformat.FormatPCM, SampleRate: pcmSampleRate}, nil
}

type streamDecoder struct{}

// Decode handles decode.
func (streamDecoder) Decode(_, data string) (audioformat.SpeechStreamEvent, error) {
	doc := gjson.Parse(data)
	if code := doc.Get("code").String(); code != "" {
		return audioformat.SpeechStreamEvent{}, fmt.Errorf("qwen-tts failed: %s: %s", code, doc.Get("message").String())
	}
	ev := audioformat.SpeechStreamEvent{Done: doc.Get("output.finish_reason").String() == finishStop}
	if encoded := doc.Get("output.audio.data").String(); encoded != "" {
		pcm, err := structure.DecodeBase64("output.audio.data", encoded)
		if err != nil {
			return audioformat.SpeechStreamEvent{}, err
		}
		ev.Audio = pcm
	}
	if u := doc.Get("usage"); u.IsObject() {
		ev.Usage = json.RawMessage(u.Raw)
	}
	return ev, nil
}

type streamEncoder struct{}

// Audio handles audio.
func (streamEncoder) Audio(pcm []byte) ([]structure.Frame, error) {
	return audioformat.JSONFrame(eventResult, chunk{Output: outputPart{Audio: audioPart{Data: audioformat.Base64(pcm)}}})
}

// Done handles done.
func (streamEncoder) Done(usage json.RawMessage) ([]structure.Frame, error) {
	stop := finishStop
	last := chunk{Output: outputPart{FinishReason: &stop}}
	if gjson.ParseBytes(usage).IsObject() {
		last.Usage = usage
	}
	return audioformat.JSONFrame(eventResult, last)
}

// Stream handles stream.
func Stream() audioformat.SpeechStream {
	return audioformat.SpeechStream{
		Output:     StreamOutput,
		NewDecoder: func() audioformat.SpeechStreamDecoder { return streamDecoder{} },
		NewEncoder: func(structure.Call) audioformat.SpeechStreamEncoder { return streamEncoder{} },
	}
}
