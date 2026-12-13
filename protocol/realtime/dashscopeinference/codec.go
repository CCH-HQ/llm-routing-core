// Package dashscopeinference provides dashscopeinference primitives.
package dashscopeinference

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"

	"github.com/coder/websocket"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime"
)

const Format = "dashscope_inference"

var defaultInput = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 16000, Channels: 1}

var defaultSynthesisOutput = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 24000, Channels: 1}

var clientSynthesisOutput = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioMP3, SampleRate: 22050, Channels: 1}

type Codec struct {
	rule   *catgen.UsageRule
	taskID string

	partial string

	synthesis bool
	kind      canonical.RealtimeSessionKind
	output    canonical.RealtimeAudioFormat

	sentenceID   int64
	sentenceOpen bool
	characters   int64
	hasUsage     bool
}

// New handles new.
func New(rule *catgen.UsageRule) *Codec { return &Codec{rule: rule, output: defaultSynthesisOutput} }

var (
	_ realtime.Codec            = (*Codec)(nil)
	_ realtime.SessionKindAware = (*Codec)(nil)
)

// SessionKind handles session kind.
func (c *Codec) SessionKind() canonical.RealtimeSessionKind { return c.kind }

// SetSessionKind handles set session kind.
func (c *Codec) SetSessionKind(kind canonical.RealtimeSessionKind) {
	c.kind = kind
	c.synthesis = kind == canonical.RealtimeSessionTTS
}

// Format handles format.
func (c *Codec) Format() string { return Format }

// DefaultAudioFormats handles default audio formats.
func (c *Codec) DefaultAudioFormats() (in, out canonical.RealtimeAudioFormat) {
	if c.synthesis {
		return canonical.RealtimeAudioFormat{}, c.output
	}
	return defaultInput, canonical.RealtimeAudioFormat{}
}

type wireHeader struct {
	Action    string `json:"action,omitempty"`
	TaskID    string `json:"task_id"`
	Streaming string `json:"streaming,omitempty"`
	Event     string `json:"event,omitempty"`
	ErrorCode string `json:"error_code,omitempty"`
	ErrorMsg  string `json:"error_message,omitempty"`
}

type wireRunTask struct {
	Header  wireHeader     `json:"header"`
	Payload map[string]any `json:"payload"`
}

func decodeRunTask(doc gjson.Result) canonical.RealtimeSessionConfig {
	cfg := canonical.RealtimeSessionConfig{
		Model:            doc.Get("payload.model").String(),
		InputAudioFormat: defaultInput,
		SessionKind:      canonical.RealtimeSessionTranscription,
		OutputModalities: []string{"text"},
	}
	params := doc.Get("payload.parameters")
	if rate := params.Get("sample_rate").Int(); rate > 0 {
		cfg.InputAudioFormat.SampleRate = int(rate)
	}
	switch strings.ToLower(params.Get("format").String()) {
	case "pcm", "wav", "":
	case "opus":
		cfg.InputAudioFormat.Encoding = canonical.RealtimeAudioOpus
	}
	if hints := params.Get("language_hints").Array(); len(hints) > 0 {
		cfg.InputTranscription = &canonical.RealtimeTranscription{Model: cfg.Model, Language: hints[0].String()}
	}
	if params.Exists() {
		cfg.Extras = canonical.Extras{"parameters": json.RawMessage(params.Raw)}
	}
	return cfg
}

// ParseHandshake parses handshake from its wire or text representation.
func (c *Codec) ParseHandshake(_ *http.Request, first []byte) (canonical.RealtimeSessionConfig, bool, error) {
	if first == nil {
		return canonical.RealtimeSessionConfig{InputAudioFormat: defaultInput}, true, nil
	}
	doc := gjson.ParseBytes(first)
	if doc.Get("header.action").String() != "run-task" {
		return canonical.RealtimeSessionConfig{}, false, fmt.Errorf("%w: the first inference message must be run-task", realtime.ErrMalformedFrame)
	}
	c.taskID = doc.Get("header.task_id").String()
	if doc.Get("payload.task").String() == "tts" {
		return c.decodeSynthesisTask(doc), false, nil
	}
	c.kind = canonical.RealtimeSessionTranscription
	return decodeRunTask(doc), false, nil
}

// RewriteModel handles rewrite model.
func (c *Codec) RewriteModel(frame []byte, upstreamModel string) ([]byte, error) {
	if upstreamModel == "" || gjson.GetBytes(frame, "header.action").String() != "run-task" {
		return frame, nil
	}
	var msg map[string]json.RawMessage
	if err := json.Unmarshal(frame, &msg); err != nil {
		return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
	}
	payload := map[string]json.RawMessage{}
	if raw, ok := msg["payload"]; ok {
		if err := json.Unmarshal(raw, &payload); err != nil {
			return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
		}
	}
	payload["model"] = mustJSON(upstreamModel)
	msg["payload"] = mustJSON(payload)
	return mustJSON(msg), nil
}

func (c *Codec) IsReady(t websocket.MessageType, frame []byte) bool {
	return t == websocket.MessageText && gjson.GetBytes(frame, "header.event").String() == "task-started"
}

// ResponseModel handles response model.
func (c *Codec) ResponseModel(websocket.MessageType, []byte) string { return "" }

// IsError handles is error.
func (c *Codec) IsError(t websocket.MessageType, frame []byte) (bool, bool) {
	failed := t == websocket.MessageText && gjson.GetBytes(frame, "header.event").String() == "task-failed"
	return failed, failed
}

// CloseStatus handles close status.
func (c *Codec) CloseStatus(code string) websocket.StatusCode {
	return realtime.DefaultCloseStatus(code)
}

// NewUsageObserver constructs and initializes a usage observer.
func (c *Codec) NewUsageObserver() realtime.UsageObserver {
	return realtime.NewRuleObserver(c.rule, func(frame []byte) string { return gjson.GetBytes(frame, "header.event").String() })
}

// EncodeSessionInit encodes session init into wire format.
func (c *Codec) EncodeSessionInit(cfg canonical.RealtimeSessionConfig) ([]realtime.Frame, error) {
	c.taskID = newTaskID()
	c.synthesis = cfg.SessionKind == canonical.RealtimeSessionTTS
	if c.synthesis {
		return c.synthesisRunTask(cfg)
	}
	params := map[string]any{"format": "pcm", "sample_rate": cfg.InputAudioFormat.SampleRate}
	if cfg.InputAudioFormat.SampleRate == 0 {
		params["sample_rate"] = defaultInput.SampleRate
	}
	if raw, ok := cfg.Extras["parameters"]; ok {
		var original map[string]any
		if err := json.Unmarshal(raw, &original); err != nil {
			return nil, fmt.Errorf("dashscope inference: parameters: %w", err)
		}
		for k, v := range original {
			if _, set := params[k]; !set {
				params[k] = v
			}
		}
	}
	if cfg.InputTranscription != nil && cfg.InputTranscription.Language != "" {
		params["language_hints"] = []string{cfg.InputTranscription.Language}
	}
	msg := wireRunTask{
		Header: wireHeader{Action: "run-task", TaskID: c.taskID, Streaming: "duplex"},
		Payload: map[string]any{
			"task_group": "audio", "task": "asr", "function": "recognition",
			"model": cfg.Model, "parameters": params, "input": map[string]any{},
		},
	}
	return []realtime.Frame{realtime.Text(mustJSON(msg))}, nil
}

var synthesisSampleRates = map[int]bool{8000: true, 16000: true, 22050: true, 24000: true, 44100: true, 48000: true}

func (c *Codec) synthesisRunTask(cfg canonical.RealtimeSessionConfig) ([]realtime.Frame, error) {
	if strings.TrimSpace(cfg.Voice) == "" {
		return nil, fmt.Errorf("dashscope inference: the synthesis task needs a voice")
	}
	out := cfg.OutputAudioFormat
	if out.IsZero() {
		out = defaultSynthesisOutput
	}
	if out.Encoding != canonical.RealtimeAudioPCM16 || !synthesisSampleRates[out.SampleRate] {
		return nil, fmt.Errorf("%w: cosyvoice outputs pcm16 at 8000/16000/22050/24000/44100/48000 Hz, not %s at %d", realtime.ErrUnrepresentable, out.Encoding, out.SampleRate)
	}
	c.output = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: out.SampleRate, Channels: 1}
	params := map[string]any{"text_type": "PlainText", "voice": cfg.Voice, "format": "pcm", "sample_rate": out.SampleRate}
	if raw, ok := cfg.Extras["parameters"]; ok {
		var original map[string]any
		if err := json.Unmarshal(raw, &original); err != nil {
			return nil, fmt.Errorf("dashscope inference: parameters: %w", err)
		}
		for k, v := range original {
			if _, set := params[k]; !set {
				params[k] = v
			}
		}
	}
	msg := wireRunTask{
		Header: wireHeader{Action: "run-task", TaskID: c.taskID, Streaming: "duplex"},
		Payload: map[string]any{
			"task_group": "audio", "task": "tts", "function": "SpeechSynthesizer",
			"model": cfg.Model, "parameters": params, "input": map[string]any{},
		},
	}
	return []realtime.Frame{realtime.Text(mustJSON(msg))}, nil
}

// DecodeClient decodes client from wire format.
func (c *Codec) DecodeClient(t websocket.MessageType, frame []byte) ([]canonical.RealtimeClientEvent, error) {
	if t == websocket.MessageBinary {
		return []canonical.RealtimeClientEvent{{Type: canonical.RealtimeClientInputAudioAppend, Audio: append([]byte(nil), frame...)}}, nil
	}
	if !gjson.ValidBytes(frame) {
		return nil, fmt.Errorf("%w: inference instruction is not JSON", realtime.ErrMalformedFrame)
	}
	doc := gjson.ParseBytes(frame)
	ev := canonical.RealtimeClientEvent{Raw: append(json.RawMessage(nil), frame...)}
	switch doc.Get("header.action").String() {
	case "run-task":
		c.taskID = doc.Get("header.task_id").String()
		cfg := decodeRunTask(doc)
		if doc.Get("payload.task").String() == "tts" {
			cfg = c.decodeSynthesisTask(doc)
		}
		ev.Type, ev.Config = canonical.RealtimeClientSessionUpdate, &cfg
	case "continue-task":

		text := doc.Get("payload.input.text")
		if !text.Exists() {
			ev.Type = canonical.RealtimeClientUnknown
			break
		}
		ev.Type = canonical.RealtimeClientConversationItemCreate
		ev.Item = &canonical.RealtimeItem{Role: canonical.RealtimeRoleUser, Text: text.String()}
	case "finish-task":
		ev.Type = canonical.RealtimeClientActivityEnd
		if doc.Get("payload.input.directive").String() == "cancel" {
			ev.Type = canonical.RealtimeClientResponseCancel
		}
	default:
		ev.Type = canonical.RealtimeClientUnknown
	}
	return []canonical.RealtimeClientEvent{ev}, nil
}

// EncodeClient encodes client into wire format.
func (c *Codec) EncodeClient(ev canonical.RealtimeClientEvent) ([]realtime.Frame, error) {
	finish := func(input map[string]any) []realtime.Frame {
		msg := wireRunTask{Header: wireHeader{Action: "finish-task", TaskID: c.taskID, Streaming: "duplex"}, Payload: map[string]any{"input": input}}
		return []realtime.Frame{realtime.Text(mustJSON(msg))}
	}
	switch ev.Type {
	case canonical.RealtimeClientInputAudioAppend:
		if c.synthesis {
			return nil, realtime.ErrUnrepresentable
		}
		return []realtime.Frame{realtime.Binary(ev.Audio)}, nil
	case canonical.RealtimeClientConversationItemCreate:

		if !c.synthesis || ev.Item == nil || ev.Item.Text == "" {
			return nil, realtime.ErrUnrepresentable
		}
		msg := wireRunTask{Header: wireHeader{Action: "continue-task", TaskID: c.taskID, Streaming: "duplex"}, Payload: map[string]any{"input": map[string]any{"text": ev.Item.Text}}}
		frames := []realtime.Frame{realtime.Text(mustJSON(msg))}
		if ev.TurnComplete {
			frames = append(frames, finish(map[string]any{})...)
		}
		return frames, nil
	case canonical.RealtimeClientResponseCancel:
		if !c.synthesis {
			return nil, realtime.ErrUnrepresentable
		}

		return finish(map[string]any{"directive": "cancel"}), nil
	case canonical.RealtimeClientActivityEnd, canonical.RealtimeClientSessionClose:
		return finish(map[string]any{}), nil
	}
	return nil, realtime.ErrUnrepresentable
}

// DecodeServer decodes server from wire format.
func (c *Codec) DecodeServer(t websocket.MessageType, frame []byte) ([]canonical.RealtimeServerEvent, error) {
	if c.synthesis && t == websocket.MessageBinary {

		return []canonical.RealtimeServerEvent{{Type: canonical.RealtimeServerAudioDelta, Audio: append([]byte(nil), frame...), AudioFormat: c.output}}, nil
	}
	if t != websocket.MessageText || !gjson.ValidBytes(frame) {
		return nil, fmt.Errorf("%w: inference events are JSON text", realtime.ErrMalformedFrame)
	}
	doc := gjson.ParseBytes(frame)
	ev := canonical.RealtimeServerEvent{EventID: doc.Get("header.task_id").String(), Raw: append(json.RawMessage(nil), frame...)}
	if c.synthesis {
		return c.decodeSynthesisEvent(doc, ev), nil
	}
	switch doc.Get("header.event").String() {
	case "task-started":
		ev.Type = canonical.RealtimeServerSessionReady
	case "result-generated":
		sentence := doc.Get("payload.output.sentence")
		text := sentence.Get("text").String()
		ev.StartMillis, ev.EndMillis = sentence.Get("begin_time").Int(), sentence.Get("end_time").Int()
		if sentence.Get("sentence_end").Bool() {
			ev.Type, ev.Text = canonical.RealtimeServerInputTranscriptDone, text
			c.partial = ""

			if duration := doc.Get("payload.usage.duration"); duration.Exists() {
				ev.HasUsage, ev.Usage = true, canonical.Usage{AudioInputMillis: int64(math.Round(duration.Float() * 1000))}
			}
			break
		}
		ev.Type, ev.Text = canonical.RealtimeServerInputTranscriptDelta, text
		ev.Delta = strings.TrimPrefix(text, c.partial)
		if !strings.HasPrefix(text, c.partial) {
			ev.Delta = text
		}
		c.partial = text
	case "task-finished":
		ev.Type = canonical.RealtimeServerSessionClosed
	case "task-failed":
		ev.Type, ev.Fatal = canonical.RealtimeServerError, true
		ev.ErrorCode, ev.ErrorMessage = doc.Get("header.error_code").String(), doc.Get("header.error_message").String()
	default:
		ev.Type = canonical.RealtimeServerUnknown
	}
	return []canonical.RealtimeServerEvent{ev}, nil
}

func (c *Codec) decodeSynthesisEvent(doc gjson.Result, ev canonical.RealtimeServerEvent) []canonical.RealtimeServerEvent {
	switch doc.Get("header.event").String() {
	case "task-started":
		ev.Type = canonical.RealtimeServerSessionReady
	case "result-generated":
		if doc.Get("payload.output.type").String() != "sentence-end" {
			ev.Type = canonical.RealtimeServerUnknown
			break
		}
		ev.Type, ev.Delta = canonical.RealtimeServerOutputTranscriptDelta, doc.Get("payload.output.original_text").String()
	case "task-finished":
		done := ev
		done.Type, done.Status = canonical.RealtimeServerResponseDone, canonical.RealtimeResponseCompleted
		if chars := doc.Get("payload.usage.characters"); chars.Exists() {
			done.HasUsage, done.Usage = true, canonical.Usage{SpeechInputChars: chars.Int()}
		}
		ev.Type = canonical.RealtimeServerSessionClosed
		return []canonical.RealtimeServerEvent{done, ev}
	case "task-failed":
		ev.Type, ev.Fatal = canonical.RealtimeServerError, true
		ev.ErrorCode, ev.ErrorMessage = doc.Get("header.error_code").String(), doc.Get("header.error_message").String()
	default:
		ev.Type = canonical.RealtimeServerUnknown
	}
	return []canonical.RealtimeServerEvent{ev}
}

// EncodeServer encodes server into wire format.
func (c *Codec) EncodeServer(ev canonical.RealtimeServerEvent) ([]realtime.Frame, error) {
	if c.synthesis {
		return c.encodeSynthesisEvent(ev)
	}
	header := map[string]any{"task_id": c.taskID, "attributes": map[string]any{}}
	payload := map[string]any{}
	switch ev.Type {
	case canonical.RealtimeServerSessionReady:
		header["event"] = "task-started"
	case canonical.RealtimeServerInputTranscriptDelta, canonical.RealtimeServerInputTranscriptDone:
		end := ev.Type == canonical.RealtimeServerInputTranscriptDone
		text := ev.Text
		if !end {

			c.partial += ev.Delta
			if ev.Text != "" {
				c.partial = ev.Text
			}
			text = c.partial
		} else {
			c.partial = ""
		}

		sentence := map[string]any{
			"begin_time": ev.StartMillis, "end_time": nil, "text": text, "sentence_begin": !c.sentenceOpen,
			"sentence_end": end, "sentence_id": c.sentenceID + 1, "words": []any{},
		}
		c.sentenceOpen = !end
		if end {
			sentence["end_time"] = ev.EndMillis
			c.sentenceID++
		}
		header["event"] = "result-generated"
		payload["output"] = map[string]any{"sentence": sentence}
		if end && ev.HasUsage && ev.Usage.AudioInputMillis > 0 {
			payload["usage"] = map[string]any{"duration": durationSeconds(ev.Usage.AudioInputMillis)}
		}
	case canonical.RealtimeServerSessionClosed:
		header["event"] = "task-finished"
		payload["output"] = map[string]any{}
	case canonical.RealtimeServerError:
		header["event"], header["error_code"], header["error_message"] = "task-failed", ev.ErrorCode, ev.ErrorMessage
	default:
		return nil, realtime.ErrUnrepresentable
	}
	return []realtime.Frame{realtime.Text(mustJSON(map[string]any{"header": header, "payload": payload}))}, nil
}

func durationSeconds(ms int64) any {
	if ms%1000 == 0 {
		return ms / 1000
	}
	return float64(ms) / 1000
}

func newTaskID() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(raw[:])
}

func mustJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {

		panic(err)
	}
	return raw
}
