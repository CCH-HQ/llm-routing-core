// Package openailive 是 OpenAI GPT-Live 会话(wss /v1/live/sessions,format openai_live)的 codec
// (https://developers.openai.com/api/docs/guides/voice-websockets)。会话由首帧 session.start 打开,模型在
// session.start.session.model;语音按会话时长计费,session.closed 的 usage 只用于核对。
package openailive

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"

	"github.com/coder/websocket"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime"
)

// Format 是格式键。
const Format = "openai_live"

var defaultAudio = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 24000, Channels: 1}

// Codec 是 GPT-Live codec。
type Codec struct {
	rule      *catgen.UsageRule
	inFormat  canonical.RealtimeAudioFormat
	outFormat canonical.RealtimeAudioFormat
}

// New 返回 codec;rule 是出站端点的用量规则(客户端侧传 nil)。
func New(rule *catgen.UsageRule) *Codec {
	return &Codec{rule: rule, inFormat: defaultAudio, outFormat: defaultAudio}
}

var _ realtime.Codec = (*Codec)(nil)

// Format 实现 realtime.Codec。
func (c *Codec) Format() string { return Format }

// DefaultAudioFormats 实现 realtime.Codec。
func (c *Codec) DefaultAudioFormats() (in, out canonical.RealtimeAudioFormat) {
	return c.inputAudioFormat(), c.outputAudioFormat()
}

func (c *Codec) inputAudioFormat() canonical.RealtimeAudioFormat {
	if c.inFormat.IsZero() {
		return defaultAudio
	}
	return c.inFormat
}

func (c *Codec) outputAudioFormat() canonical.RealtimeAudioFormat {
	if c.outFormat.IsZero() {
		return defaultAudio
	}
	return c.outFormat
}

func (c *Codec) saveAudioFormats(cfg canonical.RealtimeSessionConfig) {
	if !cfg.InputAudioFormat.IsZero() {
		c.inFormat = cfg.InputAudioFormat
	}
	if !cfg.OutputAudioFormat.IsZero() {
		c.outFormat = cfg.OutputAudioFormat
	}
}

type wireSession struct {
	Model        string          `json:"model,omitempty"`
	Instructions string          `json:"instructions,omitempty"`
	Audio        *wireAudio      `json:"audio,omitempty"`
	Delegation   json.RawMessage `json:"delegation,omitempty"`
}

type wireAudio struct {
	Format *wireFormat `json:"format,omitempty"`
	Output *wireOutput `json:"output,omitempty"`
}

type wireFormat struct {
	Type string `json:"type"`
	Rate int    `json:"rate,omitempty"`
}

type wireOutput struct {
	Voice string `json:"voice,omitempty"`
}

func decodeSession(raw string) (canonical.RealtimeSessionConfig, error) {
	var s wireSession
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return canonical.RealtimeSessionConfig{}, fmt.Errorf("%w: session: %v", realtime.ErrMalformedFrame, err)
	}
	cfg := canonical.RealtimeSessionConfig{
		Model: s.Model, Instructions: s.Instructions,
		InputAudioFormat: defaultAudio, OutputAudioFormat: defaultAudio,
		OutputModalities: []string{"audio"},
		SessionKind:      canonical.RealtimeSessionConversation,
	}
	if s.Audio != nil {
		if s.Audio.Format != nil {
			format := defaultAudio
			switch s.Audio.Format.Type {
			case "audio/pcmu":
				format = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioG711ULaw, SampleRate: 8000, Channels: 1}
			case "audio/pcma":
				format = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioG711ALaw, SampleRate: 8000, Channels: 1}
			default:
				if s.Audio.Format.Rate > 0 {
					format.SampleRate = s.Audio.Format.Rate
				}
			}
			cfg.InputAudioFormat, cfg.OutputAudioFormat = format, format
		}
		if s.Audio.Output != nil {
			cfg.Voice = s.Audio.Output.Voice
		}
	}
	if len(s.Delegation) > 0 {
		cfg.Extras = canonical.Extras{"delegation": s.Delegation}
	}
	return cfg, nil
}

func encodeSession(cfg canonical.RealtimeSessionConfig) wireSession {
	s := wireSession{Model: cfg.Model, Instructions: cfg.Instructions}
	audioCfg := cfg.InputAudioFormat
	if audioCfg.IsZero() {
		audioCfg = cfg.OutputAudioFormat
	}
	format := &wireFormat{Type: "audio/pcm", Rate: audioCfg.SampleRate}
	switch audioCfg.Encoding {
	case canonical.RealtimeAudioG711ULaw:
		format = &wireFormat{Type: "audio/pcmu", Rate: 8000}
	case canonical.RealtimeAudioG711ALaw:
		format = &wireFormat{Type: "audio/pcma", Rate: 8000}
	}
	if format.Type == "audio/pcm" && format.Rate == 0 {
		format.Rate = defaultAudio.SampleRate
	}
	s.Audio = &wireAudio{Format: format}
	if cfg.Voice != "" {
		s.Audio.Output = &wireOutput{Voice: cfg.Voice}
	}
	if delegation, ok := cfg.Extras["delegation"]; ok {
		s.Delegation = delegation
	}
	return s
}

// ParseHandshake 实现 realtime.Codec:会话配置与模型在首帧 session.start 里。
func (c *Codec) ParseHandshake(_ *http.Request, first []byte) (canonical.RealtimeSessionConfig, bool, error) {
	if first == nil {
		return canonical.RealtimeSessionConfig{InputAudioFormat: defaultAudio, OutputAudioFormat: defaultAudio}, true, nil
	}
	if gjson.GetBytes(first, "type").String() != "session.start" {
		return canonical.RealtimeSessionConfig{}, false, fmt.Errorf("%w: the first GPT-Live event must be session.start", realtime.ErrMalformedFrame)
	}
	cfg, err := decodeSession(gjson.GetBytes(first, "session").Raw)
	if err != nil {
		return canonical.RealtimeSessionConfig{}, false, err
	}
	c.saveAudioFormats(cfg)
	return cfg, false, nil
}

// RewriteModel 实现 realtime.Codec:改写 session.start.session.model。
func (c *Codec) RewriteModel(frame []byte, upstreamModel string) ([]byte, error) {
	if upstreamModel == "" || gjson.GetBytes(frame, "type").String() != "session.start" {
		return frame, nil
	}
	var msg map[string]json.RawMessage
	if err := json.Unmarshal(frame, &msg); err != nil {
		return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
	}
	session := map[string]json.RawMessage{}
	if raw, ok := msg["session"]; ok {
		if err := json.Unmarshal(raw, &session); err != nil {
			return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
		}
	}
	session["model"] = mustJSON(upstreamModel)
	msg["session"] = mustJSON(session)
	return mustJSON(msg), nil
}

// IsReady 实现 realtime.Codec。
func (c *Codec) IsReady(t websocket.MessageType, frame []byte) bool {
	return t == websocket.MessageText && gjson.GetBytes(frame, "type").String() == "session.started"
}

// ResponseModel 实现 realtime.Codec:session.started 的 session.model。
func (c *Codec) ResponseModel(t websocket.MessageType, frame []byte) string {
	if !c.IsReady(t, frame) {
		return ""
	}
	return gjson.GetBytes(frame, "session.model").String()
}

// IsError 实现 realtime.Codec:error 报告被拒绝的命令或会话错误,不结束会话;会话结束由 session.closed 表示。
func (c *Codec) IsError(t websocket.MessageType, frame []byte) (bool, bool) {
	return t == websocket.MessageText && gjson.GetBytes(frame, "type").String() == "error", false
}

// CloseStatus 实现 realtime.Codec。
func (c *Codec) CloseStatus(code string) websocket.StatusCode {
	return realtime.DefaultCloseStatus(code)
}

// NewUsageObserver 实现 realtime.Codec。
func (c *Codec) NewUsageObserver() realtime.UsageObserver {
	return realtime.NewRuleObserver(c.rule, nil)
}

// EncodeSessionInit 实现 realtime.Codec:会话以 session.start 打开。
func (c *Codec) EncodeSessionInit(cfg canonical.RealtimeSessionConfig) ([]realtime.Frame, error) {
	ws := encodeSession(cfg)
	if ws.Audio != nil && ws.Audio.Format != nil {
		decoded, err := decodeSession(string(mustJSON(ws)))
		if err == nil {
			c.saveAudioFormats(decoded)
		}
	}
	return []realtime.Frame{realtime.Text(mustJSON(map[string]any{"type": "session.start", "event_id": generatedID("event"), "session": ws}))}, nil
}

// DecodeClient 实现 realtime.Codec。
func (c *Codec) DecodeClient(t websocket.MessageType, frame []byte) ([]canonical.RealtimeClientEvent, error) {
	if t != websocket.MessageText || !gjson.ValidBytes(frame) {
		return nil, fmt.Errorf("%w: GPT-Live client events are JSON text", realtime.ErrMalformedFrame)
	}
	doc := gjson.ParseBytes(frame)
	ev := canonical.RealtimeClientEvent{EventID: doc.Get("event_id").String(), Raw: append(json.RawMessage(nil), frame...)}
	switch doc.Get("type").String() {
	case "session.start", "session.update":
		cfg, err := decodeSession(doc.Get("session").Raw)
		if err != nil {
			return nil, err
		}
		if doc.Get("type").String() == "session.start" || doc.Get("session.audio.format").Exists() {
			c.saveAudioFormats(cfg)
		}
		ev.Type, ev.Config = canonical.RealtimeClientSessionUpdate, &cfg
	case "session.input_audio.append":
		audio, err := base64.StdEncoding.DecodeString(doc.Get("audio").String())
		if err != nil {
			return nil, fmt.Errorf("%w: input audio is not base64: %v", realtime.ErrMalformedFrame, err)
		}
		ev.Type, ev.Audio = canonical.RealtimeClientInputAudioAppend, audio
	case "session.close":
		ev.Type = canonical.RealtimeClientSessionClose
	case "response.create":
		ev.Type = canonical.RealtimeClientResponseCreate
	case "response.item.create":
		if doc.Get("item.type").String() == "function_call_output" {
			ev.Type = canonical.RealtimeClientToolResult
			ev.ToolResults = []canonical.RealtimeToolResult{{
				CallID: doc.Get("item.call_id").String(),
				Output: doc.Get("item.output").String(),
			}}
			break
		}
		ev.Type = canonical.RealtimeClientUnknown
	default:
		ev.Type = canonical.RealtimeClientUnknown
	}
	return []canonical.RealtimeClientEvent{ev}, nil
}

// EncodeClient 实现 realtime.Codec。客户端给出的 event_id 原样沿用:上游的 error.client_event_id 用它指明
// 失败的命令。
func (c *Codec) EncodeClient(ev canonical.RealtimeClientEvent) ([]realtime.Frame, error) {
	eventID := ev.EventID
	if eventID == "" {
		eventID = generatedID("event")
	}
	msg := map[string]any{"event_id": eventID}
	switch ev.Type {
	case canonical.RealtimeClientSessionUpdate:
		if ev.Config == nil {
			return nil, fmt.Errorf("gpt-live: session update without config")
		}
		// 会话开始后只有 delegation 可以修改,其余字段改动会被拒绝(immutable_field_update,
		// https://developers.openai.com/api/docs/guides/live-conversations)。
		delegation, ok := ev.Config.Extras["delegation"]
		if !ok {
			return nil, realtime.ErrUnrepresentable
		}
		msg["type"], msg["session"] = "session.update", map[string]json.RawMessage{"delegation": delegation}
	case canonical.RealtimeClientInputAudioAppend:
		msg["type"], msg["audio"] = "session.input_audio.append", base64.StdEncoding.EncodeToString(ev.Audio)
	case canonical.RealtimeClientSessionClose:
		msg["type"] = "session.close"
	case canonical.RealtimeClientResponseCreate:
		msg["type"] = "response.create"
	case canonical.RealtimeClientToolResult:
		if len(ev.ToolResults) == 0 {
			return nil, realtime.ErrUnrepresentable
		}
		frames := make([]realtime.Frame, 0, len(ev.ToolResults)+1)
		for _, r := range ev.ToolResults {
			frames = append(frames, realtime.Text(mustJSON(map[string]any{
				"event_id": generatedID("event"),
				"type":     "response.item.create",
				"item":     map[string]any{"type": "function_call_output", "call_id": r.CallID, "output": r.Output},
			})))
		}
		frames = append(frames, realtime.Text(mustJSON(map[string]any{"event_id": eventID, "type": "response.create"})))
		return frames, nil
	default:
		return nil, realtime.ErrUnrepresentable
	}
	return []realtime.Frame{realtime.Text(mustJSON(msg))}, nil
}

// DecodeServer 实现 realtime.Codec。
func (c *Codec) DecodeServer(t websocket.MessageType, frame []byte) ([]canonical.RealtimeServerEvent, error) {
	if t != websocket.MessageText || !gjson.ValidBytes(frame) {
		return nil, fmt.Errorf("%w: GPT-Live server events are JSON text", realtime.ErrMalformedFrame)
	}
	doc := gjson.ParseBytes(frame)
	ev := canonical.RealtimeServerEvent{EventID: doc.Get("event_id").String(), Raw: append(json.RawMessage(nil), frame...)}
	switch doc.Get("type").String() {
	case "session.started", "session.updated":
		cfg, err := decodeSession(doc.Get("session").Raw)
		if err != nil {
			return nil, err
		}
		if doc.Get("type").String() == "session.started" || doc.Get("session.audio.format").Exists() {
			c.saveAudioFormats(cfg)
		}
		ev.Type, ev.Config = canonical.RealtimeServerSessionReady, &cfg
		if doc.Get("type").String() == "session.updated" {
			ev.Type = canonical.RealtimeServerSessionUpdated
		}
	case "session.output_audio.delta":
		audio, err := base64.StdEncoding.DecodeString(doc.Get("delta").String())
		if err != nil {
			return nil, fmt.Errorf("%w: output audio is not base64: %v", realtime.ErrMalformedFrame, err)
		}
		ev.Type, ev.Audio, ev.AudioFormat = canonical.RealtimeServerAudioDelta, audio, c.outputAudioFormat()
	case "session.input_transcript.delta":
		ev.Type, ev.Delta = canonical.RealtimeServerInputTranscriptDelta, doc.Get("delta").String()
	case "session.output_transcript.delta":
		ev.Type, ev.Delta = canonical.RealtimeServerOutputTranscriptDelta, doc.Get("delta").String()
	case "session.usage.updated":
		// usage.seconds 是会话累计语音时长的快照(不能相加)。
		ev.Type, ev.HasUsage = canonical.RealtimeServerUsageSnapshot, true
		ev.Usage = canonical.Usage{SessionDurationMillis: secondsToMillis(doc.Get("usage.seconds"))}
	case "session.closed":
		// session.closed 带最终的 usage.seconds 与结束原因 reason。
		ev.Type, ev.StatusReason = canonical.RealtimeServerSessionClosed, doc.Get("reason").String()
		if seconds := doc.Get("usage.seconds"); seconds.Exists() {
			ev.HasUsage, ev.Usage = true, canonical.Usage{SessionDurationMillis: secondsToMillis(seconds)}
		}
	case "response.event":
		inner := doc.Get("event")
		if inner.Get("type").String() == "response.output_item.done" && inner.Get("item.type").String() == "function_call" {
			item := inner.Get("item")
			callID := item.Get("call_id").String()
			if callID == "" {
				callID = item.Get("id").String()
			}
			ev.Type = canonical.RealtimeServerToolCall
			ev.ToolCalls = []canonical.ToolCall{{
				ID: callID, Name: item.Get("name").String(), Arguments: item.Get("arguments").String(),
			}}
			break
		}
		ev.Type = canonical.RealtimeServerUnknown
	case "error":
		ev.Type = canonical.RealtimeServerError
		ev.ErrorCode, ev.ErrorMessage = doc.Get("error.code").String(), doc.Get("error.message").String()
		if ev.ErrorCode == "" {
			ev.ErrorCode = doc.Get("error.type").String()
		}
	default:
		ev.Type = canonical.RealtimeServerUnknown
	}
	return []canonical.RealtimeServerEvent{ev}, nil
}

// EncodeServer 实现 realtime.Codec。
func (c *Codec) EncodeServer(ev canonical.RealtimeServerEvent) ([]realtime.Frame, error) {
	msg := map[string]any{"event_id": generatedID("event")}
	switch ev.Type {
	case canonical.RealtimeServerSessionReady, canonical.RealtimeServerSessionUpdated:
		cfg := canonical.RealtimeSessionConfig{InputAudioFormat: defaultAudio, OutputAudioFormat: defaultAudio}
		if ev.Config != nil {
			cfg = *ev.Config
		}
		msg["type"] = "session.started"
		if ev.Type == canonical.RealtimeServerSessionUpdated {
			msg["type"] = "session.updated"
		}
		msg["session"] = encodeSession(cfg)
	case canonical.RealtimeServerAudioDelta:
		msg["type"], msg["delta"] = "session.output_audio.delta", base64.StdEncoding.EncodeToString(ev.Audio)
	case canonical.RealtimeServerInputTranscriptDelta:
		msg["type"], msg["delta"] = "session.input_transcript.delta", ev.Delta
	case canonical.RealtimeServerOutputTranscriptDelta:
		msg["type"], msg["delta"] = "session.output_transcript.delta", ev.Delta
	case canonical.RealtimeServerUsageSnapshot:
		msg["type"], msg["usage"] = "session.usage.updated", map[string]any{"seconds": millisToSeconds(ev.Usage.SessionDurationMillis)}
	case canonical.RealtimeServerSessionClosed:
		msg["type"] = "session.closed"
		if ev.StatusReason != "" {
			msg["reason"] = ev.StatusReason
		}
		if ev.HasUsage {
			msg["usage"] = map[string]any{"seconds": millisToSeconds(ev.Usage.SessionDurationMillis)}
		}
	case canonical.RealtimeServerToolCall:
		frames := make([]realtime.Frame, 0, len(ev.ToolCalls))
		for _, call := range ev.ToolCalls {
			frames = append(frames, realtime.Text(mustJSON(map[string]any{
				"event_id": generatedID("event"),
				"type":     "response.event",
				"event": map[string]any{
					"type": "response.output_item.done",
					"item": map[string]any{
						"id": call.ID, "type": "function_call", "call_id": call.ID,
						"name": call.Name, "arguments": call.Arguments,
					},
				},
			})))
		}
		return frames, nil
	case canonical.RealtimeServerError:
		msg["type"], msg["error"] = "error", map[string]any{"code": ev.ErrorCode, "message": ev.ErrorMessage}
	default:
		return nil, realtime.ErrUnrepresentable
	}
	return []realtime.Frame{realtime.Text(mustJSON(msg))}, nil
}

// secondsToMillis 把秒数(整数或小数)换算为毫秒。
func secondsToMillis(seconds gjson.Result) int64 {
	return int64(math.Round(seconds.Float() * 1000))
}

// millisToSeconds 把毫秒换算为秒(整秒时写成整数)。
func millisToSeconds(ms int64) any {
	if ms%1000 == 0 {
		return ms / 1000
	}
	return float64(ms) / 1000
}

func generatedID(prefix string) string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(err)
	}
	return prefix + "_cchp_" + hex.EncodeToString(raw[:])
}

func mustJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		// 编码对象只含字符串、数、切片与来自 JSON 的原始值,不会失败。
		panic(err)
	}
	return raw
}
