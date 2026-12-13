// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package volcspeechspeech

import (
	"encoding/json"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// StreamOutput handles stream output.
func StreamOutput(request *structure.Wire) (audioformat.SpeechOutput, error) {
	return requestedOutput(request)
}

type streamDecoder struct{}

// Decode handles decode.
func (streamDecoder) Decode(event, data string) (audioformat.SpeechStreamEvent, error) {
	obj, err := readObject(event, data)
	if err != nil {
		return audioformat.SpeechStreamEvent{}, err
	}
	return audioformat.SpeechStreamEvent{Audio: obj.audio, Usage: obj.usage, Done: obj.done}, nil
}

type streamEncoder struct{ withUsage bool }

// Audio handles audio.
func (streamEncoder) Audio(chunk []byte) ([]structure.Frame, error) {
	data := audioformat.Base64(chunk)
	return audioformat.JSONFrame(eventResponse, responseFrame{Data: &data})
}

// Done handles done.
func (e streamEncoder) Done(usage json.RawMessage) ([]structure.Frame, error) {
	if !e.withUsage {
		return audioformat.JSONFrame(eventSessionFinish, finishFrame(nil))
	}
	return audioformat.JSONFrame(eventSessionFinish, finishFrame(clientUsage(usage)))
}

// Stream handles stream.
func Stream() audioformat.SpeechStream {
	return audioformat.SpeechStream{
		Output:     StreamOutput,
		NewDecoder: func() audioformat.SpeechStreamDecoder { return streamDecoder{} },
		NewEncoder: func(call structure.Call) audioformat.SpeechStreamEncoder {
			return streamEncoder{withUsage: usageRequested(call.Request)}
		},
	}
}
