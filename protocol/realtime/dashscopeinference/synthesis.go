// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package dashscopeinference

import (
	"encoding/json"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime"
)

func (c *Codec) decodeSynthesisTask(doc gjson.Result) canonical.RealtimeSessionConfig {
	params := doc.Get("payload.parameters")
	out := clientSynthesisOutput
	switch strings.ToLower(params.Get("format").String()) {
	case "pcm":
		out.Encoding = canonical.RealtimeAudioPCM16
	case "wav":
		out.Encoding = canonical.RealtimeAudioWAV
	case "opus":
		out.Encoding = canonical.RealtimeAudioOpus
	}
	if rate := params.Get("sample_rate").Int(); rate > 0 {
		out.SampleRate = int(rate)
	}
	c.synthesis, c.kind, c.output = true, canonical.RealtimeSessionTTS, out
	cfg := canonical.RealtimeSessionConfig{
		Model: doc.Get("payload.model").String(), Voice: params.Get("voice").String(),
		SessionKind: canonical.RealtimeSessionTTS, OutputModalities: []string{"audio"}, OutputAudioFormat: out,
	}
	if params.Exists() {
		cfg.Extras = canonical.Extras{"parameters": json.RawMessage(params.Raw)}
	}
	return cfg
}

func (c *Codec) encodeSynthesisEvent(ev canonical.RealtimeServerEvent) ([]realtime.Frame, error) {
	header := map[string]any{"task_id": c.taskID, "attributes": map[string]any{}}
	payload := map[string]any{}
	switch ev.Type {
	case canonical.RealtimeServerSessionReady:
		header["event"] = "task-started"
	case canonical.RealtimeServerAudioDelta:
		if len(ev.Audio) == 0 {
			return nil, realtime.ErrUnrepresentable
		}
		return []realtime.Frame{realtime.Binary(ev.Audio)}, nil
	case canonical.RealtimeServerResponseDone:

		if ev.HasUsage {
			c.characters, c.hasUsage = c.characters+ev.Usage.SpeechInputChars, true
		}
		return nil, nil
	case canonical.RealtimeServerSessionClosed:
		header["event"] = "task-finished"
		if c.hasUsage {
			payload["usage"] = map[string]any{"characters": c.characters}
		}
	case canonical.RealtimeServerError:
		header["event"], header["error_code"], header["error_message"] = "task-failed", ev.ErrorCode, ev.ErrorMessage
	default:
		return nil, realtime.ErrUnrepresentable
	}
	return []realtime.Frame{realtime.Text(mustJSON(map[string]any{"header": header, "payload": payload}))}, nil
}
