// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openai

import (
	"encoding/json"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime"
)

type transcriptionTask struct {
	appended bool

	pending map[string]struct{}

	commitID, barrierID string

	ended, settled, closed bool
}

func (c *Codec) endTranscriptionInput() ([]realtime.Frame, error) {
	if c.d.name == DialectDashScope {
		return []realtime.Frame{realtime.Text(mustJSON(clientEnvelope{Type: "session.finish", EventID: generatedID("event")}))}, nil
	}
	if c.task.ended {
		return nil, realtime.ErrUnrepresentable
	}
	c.task.ended = true
	frames := make([]realtime.Frame, 0, 2)
	if c.task.appended {
		c.task.appended = false
		c.task.commitID = generatedID("event")
		frames = append(frames, realtime.Text(mustJSON(clientEnvelope{Type: "input_audio_buffer.commit", EventID: c.task.commitID})))
	}
	c.task.barrierID = generatedID("event")
	return append(frames, realtime.Text(mustJSON(clientEnvelope{Type: "input_audio_buffer.clear", EventID: c.task.barrierID}))), nil
}

func (c *Codec) observeTask(doc gjson.Result, ev canonical.RealtimeServerEvent) []canonical.RealtimeServerEvent {
	events := []canonical.RealtimeServerEvent{ev}
	if !c.transcribing || c.d.name == DialectDashScope {
		return events
	}
	switch ev.Type {
	case canonical.RealtimeServerInputCommitted:
		if c.task.pending == nil {
			c.task.pending = map[string]struct{}{}
		}
		c.task.pending[ev.ItemID] = struct{}{}
	case canonical.RealtimeServerInputTranscriptDone, canonical.RealtimeServerInputTranscriptFailed:
		delete(c.task.pending, ev.ItemID)
	case canonical.RealtimeServerError:
		if id := doc.Get("error.event_id").String(); c.task.ended && id != "" && (id == c.task.barrierID || id == c.task.commitID) {
			c.task.settled = c.task.settled || id == c.task.barrierID
			events[0] = canonical.RealtimeServerEvent{Type: canonical.RealtimeServerUnknown, Raw: ev.Raw}
		}
	case canonical.RealtimeServerUnknown:
		if c.task.ended && doc.Get("type").String() == "input_audio_buffer.cleared" {
			c.task.settled = true
		}
	}
	if c.task.ended && c.task.settled && !c.task.closed && len(c.task.pending) == 0 {
		c.task.closed = true
		events = append(events, canonical.RealtimeServerEvent{Type: canonical.RealtimeServerSessionClosed})
	}
	return events
}

func (c *Codec) inputItem(ev canonical.RealtimeServerEvent) (id string, commit bool) {
	if ev.ItemID != "" {
		return ev.ItemID, false
	}
	if c.inputItemID == "" {
		c.inputItemID = generatedID("item")
		return c.inputItemID, true
	}
	return c.inputItemID, false
}

func committedEvent(itemID string) realtime.Frame {
	return realtime.Text(mustJSON(map[string]any{
		"event_id": serverEventID(), "type": "input_audio_buffer.committed", "previous_item_id": nil, "item_id": itemID,
	}))
}

func (c *Codec) interimTranscriptEvent() string {
	if c.d.name == DialectDashScope && c.kind == canonical.RealtimeSessionTranscription {
		return "conversation.item.input_audio_transcription.text"
	}
	return "conversation.item.input_audio_transcription.delta"
}

func (c *Codec) sessionObject(cfg canonical.RealtimeSessionConfig) json.RawMessage {
	if c.sessionID == "" {
		c.sessionID = generatedID("sess")
	}
	object := "realtime.session"
	if cfg.SessionKind == canonical.RealtimeSessionTranscription && c.d.gaSession {
		object = "realtime.transcription_session"
	}
	raw, err := sjson.SetBytes(encodeSession(cfg, c.d), "id", c.sessionID)
	if err == nil {
		raw, err = sjson.SetBytes(raw, "object", object)
	}
	if err == nil && c.d.name == DialectXAI {

		raw, err = sjson.SetBytes(raw, "type", "realtime")
	}
	if err != nil {

		panic(err)
	}
	return raw
}

func transcriptUsage(ev canonical.RealtimeServerEvent, d dialect) map[string]any {
	if ev.HasUsage && ev.Usage.InputTokens+ev.Usage.OutputTokens > 0 {
		return map[string]any{
			"type": "tokens", "input_tokens": ev.Usage.InputTokens, "output_tokens": ev.Usage.OutputTokens,
			"total_tokens": ev.Usage.InputTokens + ev.Usage.OutputTokens,
		}
	}
	if !ev.HasUsage && d.name != DialectOpenAI {
		return nil
	}
	return map[string]any{"type": "duration", "seconds": float64(ev.Usage.AudioInputMillis) / 1000}
}

const (
	asrSilenceMinMillis = 200
	asrSilenceMaxMillis = 6000
)

func encodeTranscriptionSession(cfg canonical.RealtimeSessionConfig, d dialect) json.RawMessage {
	transcription := wireTranscription{Model: cfg.Model}
	if t := cfg.InputTranscription; t != nil {
		transcription.Language, transcription.Prompt = t.Language, t.Prompt
		if transcription.Model == "" {
			transcription.Model = t.Model
		}
	}
	manual := cfg.TurnDetection != nil && cfg.TurnDetection.Mode == canonical.RealtimeTurnNone
	turn := encodeTurnDetection(cfg.TurnDetection)
	var s wireSession
	path := "audio.input.turn_detection"
	if d.gaSession {
		s.Type = "transcription"
		s.Audio = &wireAudio{Input: &wireAudioInput{Format: encodeGAAudioFormat(cfg.InputAudioFormat, d), Transcription: &transcription, TurnDetection: turn}}
	} else {
		path = "turn_detection"
		if transcription.Language != "" {
			s.InputAudioTranscription = &wireTranscription{Language: transcription.Language}
		}
		switch cfg.InputAudioFormat.Encoding {
		case canonical.RealtimeAudioOpus:
			s.InputAudioFormat = mustJSON("opus")
		case canonical.RealtimeAudioPCM16:
			s.InputAudioFormat = mustJSON("pcm")
		}
		if rate := cfg.InputAudioFormat.SampleRate; rate > 0 {
			s.SampleRate = rate
		}
		if turn != nil {
			turn.Type = string(canonical.RealtimeTurnServerVAD)
			turn.PrefixPaddingMs, turn.CreateResponse, turn.InterruptResponse = nil, nil, nil
			if turn.SilenceDurationMs != nil {
				v := min(max(*turn.SilenceDurationMs, asrSilenceMinMillis), asrSilenceMaxMillis)
				turn.SilenceDurationMs = &v
			}
			if turn.Threshold != nil {
				v := min(max(*turn.Threshold, -1), 1)
				turn.Threshold = &v
			}
			s.TurnDetection = turn
		}
	}
	raw := mustJSON(s)
	if manual {
		patched, err := sjson.SetRawBytes(raw, path, []byte("null"))
		if err != nil {

			panic(err)
		}
		raw = patched
	}
	return raw
}
