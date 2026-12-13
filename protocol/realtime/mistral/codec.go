// Package mistral provides mistral primitives.
package mistral

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/coder/websocket"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime"
)

const Format = "mistral_realtime_transcription"

var defaultInput = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 16000, Channels: 1}

type Codec struct {
	rule *catgen.UsageRule

	model string

	requestID string

	transcript strings.Builder
	sentence   string
	usage      canonical.Usage
	hasUsage   bool

	audioStarted bool
}

// New handles new.
func New(rule *catgen.UsageRule) *Codec { return &Codec{rule: rule} }

var _ realtime.Codec = (*Codec)(nil)

// Format handles format.
func (c *Codec) Format() string { return Format }

// DefaultAudioFormats handles default audio formats.
func (c *Codec) DefaultAudioFormats() (in, out canonical.RealtimeAudioFormat) {
	return defaultInput, canonical.RealtimeAudioFormat{}
}

func decodeEncoding(enc string, rate int64) canonical.RealtimeAudioFormat {
	out := defaultInput
	if rate > 0 {
		out.SampleRate = int(rate)
	}
	switch enc {
	case "pcm_mulaw":
		out.Encoding = canonical.RealtimeAudioG711ULaw
	case "pcm_alaw":
		out.Encoding = canonical.RealtimeAudioG711ALaw
	}
	return out
}

func encodeEncoding(f canonical.RealtimeAudioFormat) map[string]any {
	enc := "pcm_s16le"
	switch f.Encoding {
	case canonical.RealtimeAudioG711ULaw:
		enc = "pcm_mulaw"
	case canonical.RealtimeAudioG711ALaw:
		enc = "pcm_alaw"
	}
	rate := f.SampleRate
	if rate == 0 {
		rate = defaultInput.SampleRate
	}
	return map[string]any{"encoding": enc, "sample_rate": rate}
}

// ParseHandshake parses handshake from its wire or text representation.
func (c *Codec) ParseHandshake(r *http.Request, _ []byte) (canonical.RealtimeSessionConfig, bool, error) {
	cfg := canonical.RealtimeSessionConfig{InputAudioFormat: defaultInput, SessionKind: canonical.RealtimeSessionTranscription, OutputModalities: []string{"text"}}
	if r != nil && r.URL != nil {
		cfg.Model = strings.TrimSpace(r.URL.Query().Get("model"))
		c.model = cfg.Model
	}
	return cfg, false, nil
}

// RewriteModel handles rewrite model.
func (c *Codec) RewriteModel(frame []byte, _ string) ([]byte, error) { return frame, nil }

func (c *Codec) IsReady(t websocket.MessageType, frame []byte) bool {
	return t == websocket.MessageText && gjson.GetBytes(frame, "type").String() == "session.created"
}

// ResponseModel handles response model.
func (c *Codec) ResponseModel(t websocket.MessageType, frame []byte) string {
	if !c.IsReady(t, frame) {
		return ""
	}
	return gjson.GetBytes(frame, "session.model").String()
}

// IsError handles is error.
func (c *Codec) IsError(t websocket.MessageType, frame []byte) (bool, bool) {
	return t == websocket.MessageText && gjson.GetBytes(frame, "type").String() == "error", false
}

// CloseStatus handles close status.
func (c *Codec) CloseStatus(code string) websocket.StatusCode {
	return realtime.DefaultCloseStatus(code)
}

// NewUsageObserver constructs and initializes a usage observer.
func (c *Codec) NewUsageObserver() realtime.UsageObserver {
	return realtime.NewRuleObserver(c.rule, nil)
}

// EncodeSessionInit encodes session init into wire format.
func (c *Codec) EncodeSessionInit(cfg canonical.RealtimeSessionConfig) ([]realtime.Frame, error) {
	c.model = cfg.Model
	return c.EncodeClient(canonical.RealtimeClientEvent{Type: canonical.RealtimeClientSessionUpdate, Config: &cfg})
}

// DecodeClient decodes client from wire format.
func (c *Codec) DecodeClient(t websocket.MessageType, frame []byte) ([]canonical.RealtimeClientEvent, error) {
	if t != websocket.MessageText || !gjson.ValidBytes(frame) {
		return nil, fmt.Errorf("%w: Mistral realtime client messages are JSON text", realtime.ErrMalformedFrame)
	}
	doc := gjson.ParseBytes(frame)
	ev := canonical.RealtimeClientEvent{Raw: append(json.RawMessage(nil), frame...)}
	switch doc.Get("type").String() {
	case "session.update":
		f := doc.Get("session.audio_format")
		cfg := canonical.RealtimeSessionConfig{
			Model: c.model, SessionKind: canonical.RealtimeSessionTranscription, OutputModalities: []string{"text"},
			InputAudioFormat: decodeEncoding(f.Get("encoding").String(), f.Get("sample_rate").Int()),
		}
		if delay := doc.Get("session.target_streaming_delay_ms"); delay.Exists() {
			cfg.Extras = canonical.Extras{"target_streaming_delay_ms": json.RawMessage(delay.Raw)}
		}
		if language := doc.Get("session.language").String(); language != "" {
			cfg.InputTranscription = &canonical.RealtimeTranscription{Model: c.model, Language: language}
		}
		ev.Type, ev.Config = canonical.RealtimeClientSessionUpdate, &cfg
	case "input_audio.append":
		audio, err := base64.StdEncoding.DecodeString(doc.Get("audio").String())
		if err != nil {
			return nil, fmt.Errorf("%w: input audio is not base64: %v", realtime.ErrMalformedFrame, err)
		}
		ev.Type, ev.Audio = canonical.RealtimeClientInputAudioAppend, audio
	case "input_audio.flush":
		ev.Type = canonical.RealtimeClientInputAudioCommit
	case "input_audio.end":
		ev.Type = canonical.RealtimeClientActivityEnd
	default:
		ev.Type = canonical.RealtimeClientUnknown
	}
	return []canonical.RealtimeClientEvent{ev}, nil
}

// EncodeClient encodes client into wire format.
func (c *Codec) EncodeClient(ev canonical.RealtimeClientEvent) ([]realtime.Frame, error) {
	var msg map[string]any
	switch ev.Type {
	case canonical.RealtimeClientSessionUpdate:
		if c.audioStarted {
			return nil, realtime.ErrUnrepresentable
		}
		if ev.Config == nil {
			return nil, fmt.Errorf("mistral realtime: session update without config")
		}
		session := map[string]any{"audio_format": encodeEncoding(ev.Config.InputAudioFormat)}
		if delay, ok := ev.Config.Extras["target_streaming_delay_ms"]; ok {
			session["target_streaming_delay_ms"] = delay
		}
		if t := ev.Config.InputTranscription; t != nil {
			if language := languageCode(t.Language); language != "" {
				session["language"] = language
			}
		}
		msg = map[string]any{"type": "session.update", "session": session}
	case canonical.RealtimeClientInputAudioAppend:
		c.audioStarted = true
		msg = map[string]any{"type": "input_audio.append", "audio": base64.StdEncoding.EncodeToString(ev.Audio)}
	case canonical.RealtimeClientInputAudioCommit:
		msg = map[string]any{"type": "input_audio.flush"}
	case canonical.RealtimeClientActivityEnd, canonical.RealtimeClientSessionClose:
		msg = map[string]any{"type": "input_audio.end"}
	default:
		return nil, realtime.ErrUnrepresentable
	}
	return []realtime.Frame{realtime.Text(mustJSON(msg))}, nil
}

// DecodeServer decodes server from wire format.
func (c *Codec) DecodeServer(t websocket.MessageType, frame []byte) ([]canonical.RealtimeServerEvent, error) {
	if t != websocket.MessageText || !gjson.ValidBytes(frame) {
		return nil, fmt.Errorf("%w: Mistral realtime server messages are JSON text", realtime.ErrMalformedFrame)
	}
	doc := gjson.ParseBytes(frame)
	ev := canonical.RealtimeServerEvent{Raw: append(json.RawMessage(nil), frame...)}
	switch doc.Get("type").String() {
	case "session.created", "session.updated":
		f := doc.Get("session.audio_format")
		model := doc.Get("session.model").String()
		if model == "" {
			model = c.model
		}
		cfg := canonical.RealtimeSessionConfig{Model: model, SessionKind: canonical.RealtimeSessionTranscription, InputAudioFormat: decodeEncoding(f.Get("encoding").String(), f.Get("sample_rate").Int())}
		ev.Type, ev.Config = canonical.RealtimeServerSessionReady, &cfg
		if doc.Get("type").String() == "session.updated" {
			ev.Type = canonical.RealtimeServerSessionUpdated
		}
	case "transcription.text.delta":
		ev.Type, ev.Delta = canonical.RealtimeServerInputTranscriptDelta, doc.Get("text").String()
	case "transcription.done":
		ev.Type, ev.Text = canonical.RealtimeServerInputTranscriptDone, doc.Get("text").String()
		if u := doc.Get("usage"); u.IsObject() {

			ev.HasUsage = true
			ev.Usage = canonical.Usage{
				InputTokens:      u.Get("prompt_tokens").Int(),
				OutputTokens:     u.Get("completion_tokens").Int(),
				TotalTokens:      u.Get("total_tokens").Int(),
				AudioInputMillis: u.Get("prompt_audio_seconds").Int() * 1000,
			}
		}

		return []canonical.RealtimeServerEvent{ev, {Type: canonical.RealtimeServerSessionClosed}}, nil
	case "error":

		ev.Type = canonical.RealtimeServerError
		message := doc.Get("error.message")
		ev.ErrorMessage = message.String()
		if message.IsObject() {
			ev.ErrorMessage = message.Get("detail").String()
		}
		if ev.ErrorMessage == "" {
			ev.ErrorMessage = doc.Get("error").String()
		}
		ev.ErrorCode = doc.Get("error.code").String()
	default:
		ev.Type = canonical.RealtimeServerUnknown
	}
	return []canonical.RealtimeServerEvent{ev}, nil
}

// EncodeServer encodes server into wire format.
func (c *Codec) EncodeServer(ev canonical.RealtimeServerEvent) ([]realtime.Frame, error) {
	var msg map[string]any
	switch ev.Type {
	case canonical.RealtimeServerSessionReady, canonical.RealtimeServerSessionUpdated:
		format := defaultInput
		model := c.model
		if ev.Config != nil {
			if !ev.Config.InputAudioFormat.IsZero() {
				format = ev.Config.InputAudioFormat
			}
			if ev.Config.Model != "" {
				model = ev.Config.Model
			}
		}
		if c.model == "" {

			c.model = model
		}
		name := "session.created"
		if ev.Type == canonical.RealtimeServerSessionUpdated {
			name = "session.updated"
		}

		if c.requestID == "" {
			c.requestID = generatedID()
		}
		msg = map[string]any{"type": name, "session": map[string]any{"request_id": c.requestID, "model": model, "audio_format": encodeEncoding(format)}}
	case canonical.RealtimeServerInputTranscriptDelta, canonical.RealtimeServerInputTranscriptDone, canonical.RealtimeServerSessionClosed:
		return c.aggregate(ev)
	case canonical.RealtimeServerError:
		msg = map[string]any{"type": "error", "error": map[string]any{"code": errorCode(ev.ErrorCode), "message": ev.ErrorMessage}}
	default:
		return nil, realtime.ErrUnrepresentable
	}
	return []realtime.Frame{realtime.Text(mustJSON(msg))}, nil
}

func generatedID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(err)
	}
	return "req_cchp_" + hex.EncodeToString(raw[:])
}

func errorCode(code string) int64 {
	if n, err := strconv.ParseInt(code, 10, 64); err == nil {
		return n
	}
	return int64(realtime.DefaultCloseStatus(code))
}

func mustJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {

		panic(err)
	}
	return raw
}
