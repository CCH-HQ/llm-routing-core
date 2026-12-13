// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package minimaxspeech

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/tidwall/gjson"
	"hash"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	statusSynthesizing = 1
	statusCompleted    = 2
)

const excludeAggregatedPath = "stream_options.exclude_aggregated_audio"

// ApplyStreamOptions handles apply stream options.
func ApplyStreamOptions(w *structure.Wire) error {
	return w.Set(excludeAggregatedPath, true)
}

// StreamOutput handles stream output.
func StreamOutput(request *structure.Wire) (audioformat.SpeechOutput, error) {
	return requestedOutput(request), nil
}

type streamDecoder struct {
	emitted int
	sum     hash.Hash
}

func (d *streamDecoder) aggregated(audio []byte) bool {
	if d.emitted == 0 || len(audio) != d.emitted {
		return false
	}
	whole := sha256.Sum256(audio)
	return bytes.Equal(whole[:], d.sum.Sum(nil))
}

// Decode handles decode.
func (d *streamDecoder) Decode(_, data string) (audioformat.SpeechStreamEvent, error) {
	doc := gjson.Parse(data)
	if code := doc.Get("base_resp.status_code"); code.Exists() && code.Int() != 0 {
		return audioformat.SpeechStreamEvent{}, fmt.Errorf("minimax t2a failed: status_code %d: %s", code.Int(), doc.Get("base_resp.status_msg").String())
	}
	audio, err := hex.DecodeString(doc.Get("data.audio").String())
	if err != nil {
		return audioformat.SpeechStreamEvent{}, fmt.Errorf("data.audio is not hex: %w", err)
	}
	ev := audioformat.SpeechStreamEvent{Audio: audio}
	if doc.Get("data.status").Int() == statusCompleted {
		ev.Done = true
		if u := doc.Get("extra_info"); u.IsObject() {
			ev.Usage = json.RawMessage(u.Raw)
		}
		if d.aggregated(audio) {
			ev.Audio = nil
		}
	}
	d.emitted += len(ev.Audio)
	_, _ = d.sum.Write(ev.Audio)
	return ev, nil
}

type streamChunk struct {
	Data      t2aData     `json:"data"`
	ExtraInfo *t2aExtra   `json:"extra_info,omitempty"`
	BaseResp  t2aBaseResp `json:"base_resp"`
}

type streamEncoder struct {
	output    audioformat.SpeechOutput
	size      int
	aggregate bool
	whole     []byte
}

// Audio handles audio.
func (e *streamEncoder) Audio(chunk []byte) ([]structure.Frame, error) {
	e.size += len(chunk)
	if e.aggregate {
		e.whole = append(e.whole, chunk...)
	}
	return audioformat.JSONFrame("", streamChunk{Data: t2aData{Audio: hex.EncodeToString(chunk), Status: statusSynthesizing}})
}

// Done handles done.
func (e *streamEncoder) Done(usage json.RawMessage) ([]structure.Frame, error) {
	extra := &t2aExtra{AudioSize: e.size, AudioFormat: e.output.Format, AudioChannel: 1, AudioSampleRate: e.output.SampleRate}
	doc := gjson.ParseBytes(usage)
	if v := doc.Get("audio_length"); v.Type == gjson.Number {
		extra.AudioLength = structure.Ptr(v.Int())
	}
	if v := doc.Get("usage_characters"); v.Type == gjson.Number {
		extra.UsageCharacters = structure.Ptr(v.Int())
	}
	return audioformat.JSONFrame("", streamChunk{
		Data:      t2aData{Audio: hex.EncodeToString(e.whole), Status: statusCompleted},
		ExtraInfo: extra,
		BaseResp:  t2aBaseResp{StatusCode: 0, StatusMsg: "success"},
	})
}

// Stream handles stream.
func Stream() audioformat.SpeechStream {
	return audioformat.SpeechStream{
		Output:     StreamOutput,
		NewDecoder: func() audioformat.SpeechStreamDecoder { return &streamDecoder{sum: sha256.New()} },
		NewEncoder: func(call structure.Call) audioformat.SpeechStreamEncoder {
			exclude := call.Request != nil && call.Request.Get(excludeAggregatedPath).Bool()
			return &streamEncoder{output: requestedOutput(call.Request), aggregate: !exclude}
		},
	}
}
