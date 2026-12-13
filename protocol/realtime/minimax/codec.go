// Package minimax provides minimax primitives.
package minimax

import (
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

const Format = "minimax_t2a_ws"

const (
	eventConnected = "connected_success"
	eventStart     = "task_start"
	eventStarted   = "task_started"
	eventContinue  = "task_continue"
	eventContinued = "task_continued"
	eventFinish    = "task_finish"
	eventFinished  = "task_finished"
	eventFailed    = "task_failed"
)

const FinalEventType = "task_continued.final"

var startExtras = []string{"voice_setting", "audio_setting", "pronunciation_dict", "timbre_weights", "language_boost",
	"text_normalization_mode", "voice_modify", "subtitle_enable", "subtitle_type", "continuous_sound"}

var defaultOutput = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioMP3, SampleRate: 32000, Channels: 1}

var gatewayOutput = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 24000, Channels: 1}

var sampleRates = map[int]bool{8000: true, 16000: true, 22050: true, 24000: true, 32000: true, 44100: true}

type Codec struct {
	rule      *catgen.UsageRule
	sessionID string
	traceID   string

	output     canonical.RealtimeAudioFormat
	configured bool
	cfg        canonical.RealtimeSessionConfig
}

// New handles new.
func New(rule *catgen.UsageRule) *Codec {
	return &Codec{rule: rule, output: gatewayOutput, sessionID: realtime.GeneratedID("session"), traceID: realtime.GeneratedID("trace")}
}

var (
	_ realtime.Codec          = (*Codec)(nil)
	_ realtime.Greeter        = (*Codec)(nil)
	_ realtime.SingleUpstream = (*Codec)(nil)
)

// Format handles format.
func (c *Codec) Format() string { return Format }

// SingleUpstream handles single upstream.
func (c *Codec) SingleUpstream() {}

// DefaultAudioFormats handles default audio formats.
func (c *Codec) DefaultAudioFormats() (in, out canonical.RealtimeAudioFormat) {
	return canonical.RealtimeAudioFormat{}, c.output
}

// Greeting handles greeting.
func (c *Codec) Greeting() []realtime.Frame {
	return []realtime.Frame{realtime.Text(c.message(eventConnected, nil))}
}

func (c *Codec) IsGreeting(t websocket.MessageType, frame []byte) bool {
	return t == websocket.MessageText && gjson.GetBytes(frame, "event").String() == eventConnected
}

func (c *Codec) message(event string, fields map[string]any) []byte {
	msg := map[string]any{"session_id": c.sessionID, "trace_id": c.traceID, "base_resp": map[string]any{"status_code": 0, "status_msg": "success"}}
	if event != "" {
		msg["event"] = event
	}
	for k, v := range fields {
		msg[k] = v
	}
	return mustJSON(msg)
}

// OutputFormat handles output format.
func OutputFormat(setting gjson.Result) canonical.RealtimeAudioFormat {
	rate := int(setting.Get("sample_rate").Int())
	if rate == 0 {
		rate = defaultOutput.SampleRate
	}
	channels := int(setting.Get("channel").Int())
	if channels == 0 {
		channels = 1
	}
	switch strings.ToLower(setting.Get("format").String()) {
	case "", "mp3":
		return canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioMP3, SampleRate: rate, Channels: channels}
	case "pcm":
		return canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: rate, Channels: channels}
	case "pcmu_raw":
		return canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioG711ULaw, SampleRate: 8000, Channels: 1}
	}
	return canonical.RealtimeAudioFormat{}
}

func audioSetting(f canonical.RealtimeAudioFormat) (map[string]any, error) {
	channels := max(f.Channels, 1)
	switch {
	case f.Encoding == canonical.RealtimeAudioPCM16 && sampleRates[f.SampleRate]:
		return map[string]any{"format": "pcm", "sample_rate": f.SampleRate, "channel": channels}, nil
	case f.Encoding == canonical.RealtimeAudioMP3 && sampleRates[f.SampleRate]:
		return map[string]any{"format": "mp3", "sample_rate": f.SampleRate, "bitrate": 128000, "channel": channels}, nil
	case f.Encoding == canonical.RealtimeAudioG711ULaw && f.SampleRate == 8000:
		return map[string]any{"format": "pcmu_raw", "sample_rate": 8000, "channel": 1}, nil
	}
	return nil, fmt.Errorf("%w: minimax t2a outputs pcm or mp3 at 8000/16000/22050/24000/32000/44100 Hz or pcmu_raw, not %s at %d", realtime.ErrUnrepresentable, f.Encoding, f.SampleRate)
}

func decodeStart(doc gjson.Result) canonical.RealtimeSessionConfig {
	cfg := canonical.RealtimeSessionConfig{
		Model: doc.Get("model").String(), Voice: doc.Get("voice_setting.voice_id").String(),
		SessionKind: canonical.RealtimeSessionTTS, OutputModalities: []string{"audio"},
		OutputAudioFormat: OutputFormat(doc.Get("audio_setting")),
	}
	for _, key := range startExtras {
		if v := doc.Get(key); v.Exists() && v.Type != gjson.Null {
			if cfg.Extras == nil {
				cfg.Extras = canonical.Extras{}
			}
			cfg.Extras[key] = json.RawMessage(v.Raw)
		}
	}
	return cfg
}

// ParseHandshake parses handshake from its wire or text representation.
func (c *Codec) ParseHandshake(_ *http.Request, first []byte) (canonical.RealtimeSessionConfig, bool, error) {
	if first == nil {
		return canonical.RealtimeSessionConfig{SessionKind: canonical.RealtimeSessionTTS, OutputModalities: []string{"audio"}}, true, nil
	}
	doc := gjson.ParseBytes(first)
	if doc.Get("event").String() != eventStart {
		return canonical.RealtimeSessionConfig{}, false, fmt.Errorf("%w: the first t2a_v2 message must be task_start", realtime.ErrMalformedFrame)
	}
	cfg := decodeStart(doc)
	c.cfg = cfg
	if !cfg.OutputAudioFormat.IsZero() {
		c.output, c.configured = cfg.OutputAudioFormat, true
	}
	return cfg, false, nil
}

// RewriteModel handles rewrite model.
func (c *Codec) RewriteModel(frame []byte, upstreamModel string) ([]byte, error) {
	if upstreamModel == "" || gjson.GetBytes(frame, "event").String() != eventStart {
		return frame, nil
	}
	var msg map[string]json.RawMessage
	if err := json.Unmarshal(frame, &msg); err != nil {
		return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
	}
	msg["model"] = mustJSON(upstreamModel)
	return mustJSON(msg), nil
}

// EncodeSessionInit encodes session init into wire format.
func (c *Codec) EncodeSessionInit(cfg canonical.RealtimeSessionConfig) ([]realtime.Frame, error) {
	if strings.TrimSpace(cfg.Voice) == "" {
		return nil, fmt.Errorf("minimax t2a: the task needs a voice (voice_setting.voice_id)")
	}
	output := cfg.OutputAudioFormat
	if output.IsZero() {
		output = gatewayOutput
	}
	setting, err := audioSetting(output)
	if err != nil {
		return nil, err
	}
	voice := map[string]any{"voice_id": cfg.Voice}
	if raw, ok := cfg.Extras["voice_setting"]; ok {
		var original map[string]any
		if err := json.Unmarshal(raw, &original); err != nil {
			return nil, fmt.Errorf("minimax t2a: voice_setting: %w", err)
		}
		for k, v := range original {
			if k != "voice_id" {
				voice[k] = v
			}
		}
	}
	msg := map[string]any{"event": eventStart, "model": cfg.Model, "voice_setting": voice, "audio_setting": setting}
	for _, key := range startExtras {
		if key == "voice_setting" || key == "audio_setting" {
			continue
		}
		if raw, ok := cfg.Extras[key]; ok {
			msg[key] = raw
		}
	}
	c.output = canonical.RealtimeAudioFormat{Encoding: output.Encoding, SampleRate: output.SampleRate, Channels: max(output.Channels, 1)}
	c.configured = true
	return []realtime.Frame{realtime.Text(mustJSON(msg))}, nil
}

// DecodeClient decodes client from wire format.
func (c *Codec) DecodeClient(t websocket.MessageType, frame []byte) ([]canonical.RealtimeClientEvent, error) {
	if t != websocket.MessageText || !gjson.ValidBytes(frame) {
		return nil, fmt.Errorf("%w: t2a_v2 messages are JSON text", realtime.ErrMalformedFrame)
	}
	doc := gjson.ParseBytes(frame)
	raw := append(json.RawMessage(nil), frame...)
	switch doc.Get("event").String() {
	case eventStart:
		cfg := decodeStart(doc)
		return []canonical.RealtimeClientEvent{{Type: canonical.RealtimeClientSessionUpdate, Config: &cfg, Raw: raw}}, nil
	case eventContinue:
		text := doc.Get("text").String()
		if text == "" {
			return []canonical.RealtimeClientEvent{{Type: canonical.RealtimeClientUnknown, Raw: raw}}, nil
		}
		return []canonical.RealtimeClientEvent{
			{Type: canonical.RealtimeClientConversationItemCreate, Raw: raw, Item: &canonical.RealtimeItem{Role: canonical.RealtimeRoleUser, Text: text}},
			{Type: canonical.RealtimeClientResponseCreate},
		}, nil
	case eventFinish:
		return []canonical.RealtimeClientEvent{{Type: canonical.RealtimeClientActivityEnd, Raw: raw}}, nil
	}
	return []canonical.RealtimeClientEvent{{Type: canonical.RealtimeClientUnknown, Raw: raw}}, nil
}

// EncodeClient encodes client into wire format.
func (c *Codec) EncodeClient(ev canonical.RealtimeClientEvent) ([]realtime.Frame, error) {
	switch ev.Type {
	case canonical.RealtimeClientConversationItemCreate:
		if ev.Item == nil || ev.Item.Text == "" {
			return nil, realtime.ErrUnrepresentable
		}
		frames := []realtime.Frame{realtime.Text(mustJSON(map[string]any{"event": eventContinue, "text": ev.Item.Text}))}
		if ev.TurnComplete {
			frames = append(frames, realtime.Text(mustJSON(map[string]any{"event": eventFinish})))
		}
		return frames, nil
	case canonical.RealtimeClientActivityEnd, canonical.RealtimeClientSessionClose:
		return []realtime.Frame{realtime.Text(mustJSON(map[string]any{"event": eventFinish}))}, nil
	}
	return nil, realtime.ErrUnrepresentable
}

func eventType(doc gjson.Result) string {
	event := doc.Get("event").String()
	if event == "" && (doc.Get("data").Exists() || doc.Get("is_final").Exists()) {
		event = eventContinued
	}
	if event == eventContinued && doc.Get("is_final").Bool() {
		return FinalEventType
	}
	return event
}

func statusCode(doc gjson.Result) int64 { return doc.Get("base_resp.status_code").Int() }

// DecodeServer decodes server from wire format.
func (c *Codec) DecodeServer(t websocket.MessageType, frame []byte) ([]canonical.RealtimeServerEvent, error) {
	if t != websocket.MessageText || !gjson.ValidBytes(frame) {
		return nil, fmt.Errorf("%w: t2a_v2 server messages are JSON text", realtime.ErrMalformedFrame)
	}
	doc := gjson.ParseBytes(frame)
	raw := append(json.RawMessage(nil), frame...)
	ev := canonical.RealtimeServerEvent{EventID: doc.Get("trace_id").String(), Raw: raw}
	typ := eventType(doc)
	if typ == eventFailed || statusCode(doc) != 0 {
		ev.Type, ev.Fatal = canonical.RealtimeServerError, typ == eventFailed || typ == eventConnected
		ev.ErrorCode, ev.ErrorMessage = strconv.FormatInt(statusCode(doc), 10), doc.Get("base_resp.status_msg").String()
		return []canonical.RealtimeServerEvent{ev}, nil
	}
	switch typ {
	case eventStarted:
		ev.Type = canonical.RealtimeServerSessionReady
	case eventFinished:
		ev.Type = canonical.RealtimeServerSessionClosed
	case eventContinued, FinalEventType:
		var events []canonical.RealtimeServerEvent
		if hexAudio := doc.Get("data.audio").String(); hexAudio != "" {
			audio, err := hex.DecodeString(hexAudio)
			if err != nil {
				return nil, fmt.Errorf("%w: data.audio is not hex: %v", realtime.ErrMalformedFrame, err)
			}
			audioEv := ev
			audioEv.Type, audioEv.Audio = canonical.RealtimeServerAudioDelta, audio
			if c.configured {
				audioEv.AudioFormat = c.output
			}
			events = append(events, audioEv)
		}
		if subtitle := doc.Get("data.subtitle.text").String(); subtitle != "" {
			events = append(events, canonical.RealtimeServerEvent{Type: canonical.RealtimeServerOutputTranscriptDelta, Delta: subtitle})
		}
		if typ == FinalEventType {
			done := canonical.RealtimeServerEvent{Type: canonical.RealtimeServerResponseDone, Status: canonical.RealtimeResponseCompleted, EventID: ev.EventID}
			if info := doc.Get("extra_info"); info.Exists() {
				done.HasUsage = true
				done.Usage = canonical.Usage{SpeechInputChars: info.Get("usage_characters").Int(), AudioOutputMillis: info.Get("audio_length").Int()}
			}
			events = append(events, done)
		}
		if len(events) == 0 {
			ev.Type = canonical.RealtimeServerUnknown
			events = append(events, ev)
		}
		return events, nil
	default:
		ev.Type = canonical.RealtimeServerUnknown
	}
	return []canonical.RealtimeServerEvent{ev}, nil
}

// EncodeServer encodes server into wire format.
func (c *Codec) EncodeServer(ev canonical.RealtimeServerEvent) ([]realtime.Frame, error) {
	switch ev.Type {
	case canonical.RealtimeServerSessionReady:
		return []realtime.Frame{realtime.Text(c.message(eventStarted, nil))}, nil
	case canonical.RealtimeServerAudioDelta:
		if len(ev.Audio) == 0 {
			return nil, realtime.ErrUnrepresentable
		}
		return []realtime.Frame{realtime.Text(c.message(eventContinued, map[string]any{
			"data": map[string]any{"audio": hex.EncodeToString(ev.Audio)}, "is_final": false,
		}))}, nil
	case canonical.RealtimeServerResponseDone:
		fields := map[string]any{"data": map[string]any{"audio": ""}, "is_final": true}
		if ev.HasUsage {
			info := map[string]any{"usage_characters": ev.Usage.SpeechInputChars, "audio_length": ev.Usage.AudioOutputMillis}
			if !c.output.IsZero() {
				info["audio_sample_rate"] = c.output.SampleRate
				info["audio_channel"] = max(c.output.Channels, 1)
				info["audio_format"] = formatName(c.output)
			}
			fields["extra_info"] = info
		}
		return []realtime.Frame{realtime.Text(c.message(eventContinued, fields))}, nil
	case canonical.RealtimeServerSessionClosed:
		return []realtime.Frame{realtime.Text(c.message(eventFinished, nil))}, nil
	case canonical.RealtimeServerError:
		code, err := strconv.Atoi(ev.ErrorCode)
		if err != nil || code == 0 {
			code = 1000
		}
		return []realtime.Frame{realtime.Text(c.message(eventFailed, map[string]any{
			"base_resp": map[string]any{"status_code": code, "status_msg": ev.ErrorMessage},
		}))}, nil
	}
	return nil, realtime.ErrUnrepresentable
}

func formatName(f canonical.RealtimeAudioFormat) string {
	switch f.Encoding {
	case canonical.RealtimeAudioPCM16:
		return "pcm"
	case canonical.RealtimeAudioG711ULaw:
		return "pcmu_raw"
	}
	return "mp3"
}

func (c *Codec) IsReady(t websocket.MessageType, frame []byte) bool {
	if t != websocket.MessageText {
		return false
	}
	doc := gjson.ParseBytes(frame)
	return doc.Get("event").String() == eventStarted && statusCode(doc) == 0
}

// ResponseModel handles response model.
func (c *Codec) ResponseModel(websocket.MessageType, []byte) string { return "" }

// IsError handles is error.
func (c *Codec) IsError(t websocket.MessageType, frame []byte) (bool, bool) {
	if t != websocket.MessageText || !gjson.ValidBytes(frame) {
		return false, false
	}
	doc := gjson.ParseBytes(frame)
	typ := eventType(doc)
	if typ == eventFailed {
		return true, true
	}
	if statusCode(doc) != 0 {
		return true, typ == eventConnected
	}
	return false, false
}

// CloseStatus handles close status.
func (c *Codec) CloseStatus(code string) websocket.StatusCode {
	return realtime.DefaultCloseStatus(code)
}

// NewUsageObserver constructs and initializes a usage observer.
func (c *Codec) NewUsageObserver() realtime.UsageObserver {
	return realtime.NewRuleObserver(c.rule, func(frame []byte) string { return eventType(gjson.ParseBytes(frame)) })
}

func mustJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {

		panic(err)
	}
	return raw
}
