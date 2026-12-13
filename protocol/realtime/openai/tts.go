package openai

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime"
)

const (
	TTSExtraLanguageType = "language_type"
	TTSExtraSpeechRate   = "speech_rate"
	TTSExtraVolume       = "volume"
	TTSExtraPitchRate    = "pitch_rate"
)

var ttsSampleRates = map[int]bool{8000: true, 16000: true, 24000: true, 48000: true}

func (c *Codec) encodeTTSSession(cfg canonical.RealtimeSessionConfig) ([]realtime.Frame, error) {
	if c.d.name != DialectDashScope {
		return nil, fmt.Errorf("%w: %s realtime sessions have no text-to-speech mode", realtime.ErrUnrepresentable, c.d.name)
	}
	if strings.TrimSpace(cfg.Voice) == "" {
		return nil, fmt.Errorf("openai realtime: the text-to-speech session needs a voice")
	}
	out := cfg.OutputAudioFormat
	if out.IsZero() {
		out = c.d.defaultOutput
	}
	if out.Encoding != canonical.RealtimeAudioPCM16 || !ttsSampleRates[out.SampleRate] {
		return nil, fmt.Errorf("%w: qwen-tts-realtime outputs pcm16 at 8000/16000/24000/48000 Hz, not %s at %d", realtime.ErrUnrepresentable, out.Encoding, out.SampleRate)
	}
	c.tts = true
	c.ttsOutput = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: out.SampleRate, Channels: 1}
	session := map[string]any{"voice": cfg.Voice, "mode": "commit", "response_format": "pcm", "sample_rate": out.SampleRate}
	for _, key := range []string{TTSExtraLanguageType, TTSExtraSpeechRate, TTSExtraVolume, TTSExtraPitchRate} {
		if raw, ok := cfg.Extras[key]; ok {
			session[key] = raw
		}
	}
	return []realtime.Frame{realtime.Text(mustJSON(map[string]any{"event_id": generatedID("event"), "type": "session.update", "session": session}))}, nil
}

func (c *Codec) encodeTTSClient(ev canonical.RealtimeClientEvent) ([]realtime.Frame, error) {
	msg := func(typ string, kv ...any) realtime.Frame {
		out := map[string]any{"event_id": generatedID("event"), "type": typ}
		for i := 0; i+1 < len(kv); i += 2 {
			out[kv[i].(string)] = kv[i+1]
		}
		return realtime.Text(mustJSON(out))
	}
	commit := func(frames []realtime.Frame) []realtime.Frame {
		if !c.ttsPending {
			return frames
		}
		c.ttsPending = false
		return append(frames, msg("input_text_buffer.commit"))
	}
	switch ev.Type {
	case canonical.RealtimeClientSessionUpdate:
		if ev.Config == nil {
			return nil, fmt.Errorf("openai realtime: session update without config")
		}
		return c.encodeTTSSession(*ev.Config)
	case canonical.RealtimeClientConversationItemCreate:
		if ev.Item == nil || ev.Item.Text == "" {
			return nil, realtime.ErrUnrepresentable
		}
		c.ttsPending = true
		frames := []realtime.Frame{msg("input_text_buffer.append", "text", ev.Item.Text)}
		if ev.TurnComplete {
			frames = commit(frames)
		}
		return frames, nil
	case canonical.RealtimeClientResponseCreate, canonical.RealtimeClientInputAudioCommit:
		frames := commit(nil)
		if len(frames) == 0 {
			return nil, realtime.ErrUnrepresentable
		}
		return frames, nil
	case canonical.RealtimeClientInputAudioClear, canonical.RealtimeClientResponseCancel:
		c.ttsPending = false
		return []realtime.Frame{msg("input_text_buffer.clear")}, nil
	case canonical.RealtimeClientActivityEnd, canonical.RealtimeClientSessionClose:
		return append(commit(nil), msg("session.finish")), nil
	}
	return nil, realtime.ErrUnrepresentable
}

var ttsSessionKeys = []string{"mode", "response_format", TTSExtraLanguageType, TTSExtraSpeechRate, TTSExtraVolume, TTSExtraPitchRate, "bit_rate"}

const ttsModeCommit = "commit"

func (c *Codec) decodeTTSClient(typ string, frame []byte) (events []canonical.RealtimeClientEvent, handled bool, err error) {
	doc := gjson.ParseBytes(frame)
	ev := canonical.RealtimeClientEvent{EventID: doc.Get("event_id").String(), Raw: append(json.RawMessage(nil), frame...)}
	switch typ {
	case "session.update":
		session := doc.Get("session")
		shaped := false
		for _, key := range ttsSessionKeys {
			shaped = shaped || session.Get(key).Exists()
		}
		if !shaped && !c.tts {
			return nil, false, nil
		}
		cfg := c.decodeTTSSession(session)
		ev.Type, ev.Config = canonical.RealtimeClientSessionUpdate, &cfg
	case "input_text_buffer.append":
		c.enterTTSClient()
		text := doc.Get("text").String()
		if c.ttsCommitMode {

			c.ttsBuffer.WriteString(text)
			return nil, true, nil
		}
		if text == "" {
			return nil, true, nil
		}
		ev.Type, ev.Item = canonical.RealtimeClientConversationItemCreate, &canonical.RealtimeItem{Role: canonical.RealtimeRoleUser, Text: text}
	case "input_text_buffer.commit":
		c.enterTTSClient()
		ev.Type = canonical.RealtimeClientResponseCreate
		if !c.ttsCommitMode {
			c.ttsAcks = append(c.ttsAcks, "input_text_buffer.committed")
			break
		}
		text := c.ttsBuffer.String()
		c.ttsBuffer.Reset()
		if text == "" {
			return nil, true, fmt.Errorf("%w: input_text_buffer.commit with an empty text buffer", realtime.ErrMalformedFrame)
		}
		c.ttsAcks = append(c.ttsAcks, "input_text_buffer.committed")
		item := canonical.RealtimeClientEvent{
			Type: canonical.RealtimeClientConversationItemCreate, EventID: ev.EventID,
			Item: &canonical.RealtimeItem{Role: canonical.RealtimeRoleUser, Text: text},
		}
		return []canonical.RealtimeClientEvent{item, ev}, true, nil
	case "session.finish":
		if !c.tts || c.ttsBuffer.Len() == 0 {
			return nil, false, nil
		}

		text := c.ttsBuffer.String()
		c.ttsBuffer.Reset()
		item := canonical.RealtimeClientEvent{
			Type: canonical.RealtimeClientConversationItemCreate,
			Item: &canonical.RealtimeItem{Role: canonical.RealtimeRoleUser, Text: text},
		}
		ev.Type = canonical.RealtimeClientActivityEnd
		return []canonical.RealtimeClientEvent{item, ev}, true, nil
	case "input_text_buffer.clear":
		c.enterTTSClient()
		if !c.ttsCommitMode {

			return nil, true, fmt.Errorf("%w: input_text_buffer.clear has no effect in server_commit mode: the text has already been sent for synthesis", realtime.ErrMalformedFrame)
		}
		c.ttsBuffer.Reset()
		c.ttsAcks = append(c.ttsAcks, "input_text_buffer.cleared")
		return nil, true, nil
	default:
		return nil, false, nil
	}
	return []canonical.RealtimeClientEvent{ev}, true, nil
}

func (c *Codec) enterTTSClient() {
	if c.tts {
		return
	}
	c.tts, c.kind, c.ttsOutput = true, canonical.RealtimeSessionTTS, c.d.defaultOutput
}

func (c *Codec) decodeTTSSession(session gjson.Result) canonical.RealtimeSessionConfig {
	c.enterTTSClient()
	if mode := session.Get("mode"); mode.Exists() {
		c.ttsCommitMode = mode.String() == ttsModeCommit
	}
	out := c.ttsOutput
	switch strings.ToLower(session.Get("response_format").String()) {
	case "pcm":
		out.Encoding = canonical.RealtimeAudioPCM16
	case "mp3":
		out.Encoding = canonical.RealtimeAudioMP3
	case "wav":
		out.Encoding = canonical.RealtimeAudioWAV
	case "opus":
		out.Encoding = canonical.RealtimeAudioOpus
	}
	if rate := session.Get("sample_rate").Int(); rate > 0 {
		out.SampleRate = int(rate)
	}
	c.ttsOutput = out
	cfg := canonical.RealtimeSessionConfig{
		Voice: session.Get("voice").String(), SessionKind: canonical.RealtimeSessionTTS,
		OutputModalities: []string{"audio"}, OutputAudioFormat: out,
	}
	for _, key := range []string{TTSExtraLanguageType, TTSExtraSpeechRate, TTSExtraVolume, TTSExtraPitchRate} {
		if v := session.Get(key); v.Exists() {
			if cfg.Extras == nil {
				cfg.Extras = canonical.Extras{}
			}
			cfg.Extras[key] = json.RawMessage(v.Raw)
		}
	}
	return cfg
}

func (c *Codec) ttsAckFrames() []realtime.Frame {
	if len(c.ttsAcks) == 0 {
		return nil
	}
	frames := make([]realtime.Frame, 0, len(c.ttsAcks))
	for _, typ := range c.ttsAcks {
		msg := map[string]any{"event_id": serverEventID(), "type": typ}
		if typ == "input_text_buffer.committed" {
			msg["item_id"] = generatedID("item")
		}
		frames = append(frames, realtime.Text(mustJSON(msg)))
	}
	c.ttsAcks = c.ttsAcks[:0]
	return frames
}

func ttsClientDrops(t canonical.RealtimeServerEventType) bool {
	switch t {
	case canonical.RealtimeServerTextDelta, canonical.RealtimeServerTextDone,
		canonical.RealtimeServerOutputTranscriptDelta, canonical.RealtimeServerOutputTranscriptDone:
		return true
	}
	return false
}
