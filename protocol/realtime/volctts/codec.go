// Package volctts provides volctts primitives.
package volctts

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime"
	"github.com/CCH-HQ/llm-routing-core/protocol/volcspeech"
)

const Format = "volcspeech_tts"

const namespace = "BidirectionalTTS"

const statusOK = 20000000

const (
	ExtraReqParams = "req_params"
	ExtraUser      = "user"
)

var sampleRates = map[int]bool{8000: true, 16000: true, 22050: true, 24000: true, 32000: true, 44100: true, 48000: true}

var gatewayOutput = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 24000, Channels: 1}

var defaultOutput = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioMP3, SampleRate: 24000, Channels: 1}

// EventName handles event name.
func EventName(e volcspeech.Event) string {
	switch e {
	case volcspeech.EventStartConnection:
		return "StartConnection"
	case volcspeech.EventFinishConnection:
		return "FinishConnection"
	case volcspeech.EventConnectionStarted:
		return "ConnectionStarted"
	case volcspeech.EventConnectionFailed:
		return "ConnectionFailed"
	case volcspeech.EventConnectionFinished:
		return "ConnectionFinished"
	case volcspeech.EventStartSession:
		return "StartSession"
	case volcspeech.EventCancelSession:
		return "CancelSession"
	case volcspeech.EventFinishSession:
		return "FinishSession"
	case volcspeech.EventSessionStarted:
		return "SessionStarted"
	case volcspeech.EventSessionCanceled:
		return "SessionCanceled"
	case volcspeech.EventSessionFinished:
		return "SessionFinished"
	case volcspeech.EventSessionFailed:
		return "SessionFailed"
	case volcspeech.EventUsageResponse:
		return "UsageResponse"
	case volcspeech.EventTaskRequest:
		return "TaskRequest"
	case volcspeech.EventTTSSentenceStart:
		return "TTSSentenceStart"
	case volcspeech.EventTTSSentenceEnd:
		return "TTSSentenceEnd"
	case volcspeech.EventTTSResponse:
		return "TTSResponse"
	case volcspeech.EventTTSSubtitle:
		return "TTSSubtitle"
	}
	return "Event" + strconv.Itoa(int(e))
}

type Codec struct {
	rule *catgen.UsageRule

	driven    bool
	started   bool
	cfg       canonical.RealtimeSessionConfig
	reqParams map[string]any
	user      json.RawMessage
	sessionID string
	connectID string

	output     canonical.RealtimeAudioFormat
	configured bool

	inSession bool

	model string
}

// New handles new.
func New(rule *catgen.UsageRule) *Codec {
	return &Codec{rule: rule, output: gatewayOutput, sessionID: uuid.NewString(), connectID: uuid.NewString()}
}

var (
	_ realtime.Codec              = (*Codec)(nil)
	_ realtime.DialConfigurer     = (*Codec)(nil)
	_ realtime.HandshakeResponder = (*Codec)(nil)
	_ realtime.DeferredConfig     = (*Codec)(nil)
	_ realtime.SingleUpstream     = (*Codec)(nil)
)

// Format handles format.
func (c *Codec) Format() string { return Format }

// DeferredConfig handles deferred config.
func (c *Codec) DeferredConfig() {}

// SingleUpstream handles single upstream.
func (c *Codec) SingleUpstream() {}

// DefaultAudioFormats handles default audio formats.
func (c *Codec) DefaultAudioFormats() (in, out canonical.RealtimeAudioFormat) {
	return canonical.RealtimeAudioFormat{}, c.output
}

// ConfigureDial handles configure dial.
func (c *Codec) ConfigureDial(d *realtime.Dial) error {
	volcspeech.ConfigureDialHeaders(d.Header, d.Model, true)
	return nil
}

func frame(typ volcspeech.MessageType, event volcspeech.Event, id string, payload []byte) ([]realtime.Frame, error) {
	msg := &volcspeech.Message{Type: typ, Flags: volcspeech.FlagEvent, Serialization: volcspeech.SerializationJSON, Event: event, Payload: payload}
	if event == volcspeech.EventConnectionStarted || event == volcspeech.EventConnectionFailed || event == volcspeech.EventConnectionFinished {
		msg.ConnectID = id
	} else {
		msg.SessionID = id
	}
	data, err := msg.Marshal()
	if err != nil {
		return nil, err
	}
	return []realtime.Frame{realtime.Binary(data)}, nil
}

// OutputFormat handles output format.
func OutputFormat(params gjson.Result) canonical.RealtimeAudioFormat {
	rawRate := int(params.Get("sample_rate").Int())
	rate := rawRate
	if rate == 0 {
		rate = defaultOutput.SampleRate
	}
	switch strings.ToLower(params.Get("format").String()) {
	case "", "mp3":
		return canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioMP3, SampleRate: rate, Channels: 1}
	case "pcm":
		return canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: rate, Channels: 1}
	case "ogg_opus":
		if rawRate == 0 {
			rate = 48000
		}
		return canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioOpus, SampleRate: rate, Channels: 1}
	}
	return canonical.RealtimeAudioFormat{}
}

func audioParams(f canonical.RealtimeAudioFormat) (map[string]any, error) {
	if !sampleRates[f.SampleRate] || f.Channels > 1 {
		return nil, fmt.Errorf("%w: volcano tts outputs mono audio at 8000/16000/22050/24000/32000/44100/48000 Hz, not %d Hz", realtime.ErrUnrepresentable, f.SampleRate)
	}
	switch f.Encoding {
	case canonical.RealtimeAudioPCM16:
		return map[string]any{"format": "pcm", "sample_rate": f.SampleRate}, nil
	case canonical.RealtimeAudioMP3:
		return map[string]any{"format": "mp3", "sample_rate": f.SampleRate, "bit_rate": 64000}, nil
	}
	return nil, fmt.Errorf("%w: volcano tts outputs pcm or mp3 for the gateway, not %s", realtime.ErrUnrepresentable, f.Encoding)
}

// ParseHandshake parses handshake from its wire or text representation.
func (c *Codec) ParseHandshake(r *http.Request, first []byte) (canonical.RealtimeSessionConfig, bool, error) {
	c.model = r.Header.Get(volcspeech.HeaderResourceID)
	cfg := canonical.RealtimeSessionConfig{Model: c.model, SessionKind: canonical.RealtimeSessionTTS, OutputModalities: []string{"audio"}}
	if first == nil {
		return cfg, true, nil
	}
	msg, err := volcspeech.Parse(first)
	if err != nil {
		return canonical.RealtimeSessionConfig{}, false, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
	}
	if msg.Type != volcspeech.FullClientRequest || msg.Event != volcspeech.EventStartConnection {
		return canonical.RealtimeSessionConfig{}, false, fmt.Errorf("%w: the first bidirectional tts message must be StartConnection", realtime.ErrMalformedFrame)
	}
	c.cfg = cfg
	return cfg, false, nil
}

// RewriteModel handles rewrite model.
func (c *Codec) RewriteModel(frame []byte, _ string) ([]byte, error) { return frame, nil }

// EncodeSessionInit encodes session init into wire format.
func (c *Codec) EncodeSessionInit(cfg canonical.RealtimeSessionConfig) ([]realtime.Frame, error) {
	if strings.TrimSpace(cfg.Voice) == "" {
		return nil, fmt.Errorf("volcano tts: the session needs a speaker (voice)")
	}
	output := cfg.OutputAudioFormat
	if output.IsZero() {
		output = gatewayOutput
	}
	params, err := audioParams(output)
	if err != nil {
		return nil, err
	}
	reqParams := map[string]any{}
	if raw, ok := cfg.Extras[ExtraReqParams]; ok {
		if err := json.Unmarshal(raw, &reqParams); err != nil {
			return nil, fmt.Errorf("volcano tts: req_params: %w", err)
		}
		sanitizeBidirectionalReqParams(reqParams)
	}
	reqParams["speaker"], reqParams["audio_params"] = cfg.Voice, params
	c.driven, c.cfg, c.reqParams = true, cfg, reqParams
	c.user = cfg.Extras[ExtraUser]
	c.output, c.configured = canonical.RealtimeAudioFormat{Encoding: output.Encoding, SampleRate: output.SampleRate, Channels: 1}, true
	return frame(volcspeech.FullClientRequest, volcspeech.EventStartConnection, "", []byte(`{}`))
}

func sanitizeBidirectionalReqParams(reqParams map[string]any) {
	delete(reqParams, "text")
	delete(reqParams, "ssml")
	delete(reqParams, "tone_fidelity")
	switch additions := reqParams["additions"].(type) {
	case map[string]any:
		delete(additions, "tone_fidelity")
	case string:
		var parsed map[string]any
		if json.Unmarshal([]byte(additions), &parsed) == nil {
			if _, ok := parsed["tone_fidelity"]; ok {
				delete(parsed, "tone_fidelity")
				reqParams["additions"] = string(mustJSON(parsed))
			}
		}
	}
}

func (c *Codec) request(event volcspeech.Event, text string) []byte {
	params := map[string]any{}
	for k, v := range c.reqParams {
		params[k] = v
	}
	if text != "" {
		params["text"] = text
	}
	msg := map[string]any{"event": int(event), "namespace": namespace, "req_params": params}
	if len(c.user) > 0 {
		msg["user"] = c.user
	}
	return mustJSON(msg)
}

// RespondBeforeReady handles respond before ready.
func (c *Codec) RespondBeforeReady(t websocket.MessageType, data []byte) ([]realtime.Frame, error) {
	if !c.driven || c.started {
		return nil, nil
	}
	msg, err := volcspeech.Parse(data)
	if err != nil || msg.Event != volcspeech.EventConnectionStarted {
		return nil, nil
	}
	c.started = true
	return frame(volcspeech.FullClientRequest, volcspeech.EventStartSession, c.sessionID, c.request(volcspeech.EventStartSession, ""))
}

// DecodeClient decodes client from wire format.
func (c *Codec) DecodeClient(t websocket.MessageType, data []byte) ([]canonical.RealtimeClientEvent, error) {
	msg, err := volcspeech.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
	}
	if msg.Type != volcspeech.FullClientRequest || !msg.Flags.HasEvent() {
		return nil, fmt.Errorf("%w: bidirectional tts client messages are full client requests with an event", realtime.ErrMalformedFrame)
	}
	switch msg.Event {
	case volcspeech.EventStartConnection:
		return nil, nil
	case volcspeech.EventStartSession:
		if !gjson.ValidBytes(msg.Payload) {
			return nil, fmt.Errorf("%w: StartSession payload is not JSON", realtime.ErrMalformedFrame)
		}
		c.sessionID, c.inSession = msg.SessionID, true
		doc := gjson.ParseBytes(msg.Payload)
		params := doc.Get("req_params")
		cfg := canonical.RealtimeSessionConfig{
			Model: c.model, Voice: params.Get("speaker").String(), SessionKind: canonical.RealtimeSessionTTS,
			OutputModalities: []string{"audio"}, OutputAudioFormat: OutputFormat(params.Get("audio_params")),
		}
		if params.IsObject() {
			cfg.Extras = canonical.Extras{ExtraReqParams: json.RawMessage(params.Raw)}
		}
		if user := doc.Get("user"); user.IsObject() {
			if cfg.Extras == nil {
				cfg.Extras = canonical.Extras{}
			}
			cfg.Extras[ExtraUser] = json.RawMessage(user.Raw)
		}
		if !cfg.OutputAudioFormat.IsZero() {
			c.output, c.configured = cfg.OutputAudioFormat, true
		}
		var events []canonical.RealtimeClientEvent
		events = append(events, canonical.RealtimeClientEvent{Type: canonical.RealtimeClientSessionUpdate, Config: &cfg})
		if text := params.Get("text").String(); text != "" {
			events = append(events, canonical.RealtimeClientEvent{Type: canonical.RealtimeClientConversationItemCreate, Item: &canonical.RealtimeItem{Role: canonical.RealtimeRoleUser, Text: text}})
		}
		return events, nil
	case volcspeech.EventTaskRequest:
		text := gjson.GetBytes(msg.Payload, "req_params.text").String()
		if text == "" {
			return []canonical.RealtimeClientEvent{{Type: canonical.RealtimeClientUnknown}}, nil
		}
		return []canonical.RealtimeClientEvent{{Type: canonical.RealtimeClientConversationItemCreate, Item: &canonical.RealtimeItem{Role: canonical.RealtimeRoleUser, Text: text}}}, nil
	case volcspeech.EventFinishSession:
		return []canonical.RealtimeClientEvent{{Type: canonical.RealtimeClientActivityEnd}}, nil
	case volcspeech.EventCancelSession:
		return []canonical.RealtimeClientEvent{{Type: canonical.RealtimeClientResponseCancel}}, nil
	case volcspeech.EventFinishConnection:
		return []canonical.RealtimeClientEvent{{Type: canonical.RealtimeClientSessionClose}}, nil
	}
	return []canonical.RealtimeClientEvent{{Type: canonical.RealtimeClientUnknown}}, nil
}

// EncodeClient encodes client into wire format.
func (c *Codec) EncodeClient(ev canonical.RealtimeClientEvent) ([]realtime.Frame, error) {
	switch ev.Type {
	case canonical.RealtimeClientConversationItemCreate:
		if ev.Item == nil || ev.Item.Text == "" {
			return nil, realtime.ErrUnrepresentable
		}
		frames, err := frame(volcspeech.FullClientRequest, volcspeech.EventTaskRequest, c.sessionID, c.request(volcspeech.EventTaskRequest, ev.Item.Text))
		if err != nil || !ev.TurnComplete {
			return frames, err
		}
		finish, err := frame(volcspeech.FullClientRequest, volcspeech.EventFinishSession, c.sessionID, []byte(`{}`))
		return append(frames, finish...), err
	case canonical.RealtimeClientActivityEnd, canonical.RealtimeClientSessionClose:
		return frame(volcspeech.FullClientRequest, volcspeech.EventFinishSession, c.sessionID, []byte(`{}`))
	case canonical.RealtimeClientResponseCancel:
		return frame(volcspeech.FullClientRequest, volcspeech.EventCancelSession, c.sessionID, []byte(`{}`))
	}
	return nil, realtime.ErrUnrepresentable
}

func (c *Codec) IsReady(_ websocket.MessageType, data []byte) bool {
	msg, err := volcspeech.Parse(data)
	if err != nil {
		return false
	}
	if c.driven {
		return msg.Event == volcspeech.EventSessionStarted
	}
	return msg.Event == volcspeech.EventConnectionStarted
}

// ResponseModel handles response model.
func (c *Codec) ResponseModel(websocket.MessageType, []byte) string { return "" }

func fatal(msg *volcspeech.Message) bool {
	return msg.Type == volcspeech.ErrorResponse || msg.Event == volcspeech.EventConnectionFailed || msg.Event == volcspeech.EventSessionFailed
}

// IsError handles is error.
func (c *Codec) IsError(t websocket.MessageType, data []byte) (bool, bool) {
	if t == websocket.MessageText {
		return true, true
	}
	msg, err := volcspeech.Parse(data)
	if err != nil {
		return false, false
	}
	f := fatal(msg)
	return f, f
}

// CloseStatus handles close status.
func (c *Codec) CloseStatus(code string) websocket.StatusCode {
	return realtime.DefaultCloseStatus(code)
}

// NewUsageObserver constructs and initializes a usage observer.
func (c *Codec) NewUsageObserver() realtime.UsageObserver {
	return realtime.NewDecodedRuleObserver(c.rule, func(_ websocket.MessageType, data []byte) (string, []byte, bool, error) {
		msg, err := volcspeech.Parse(data)
		if err != nil {
			return "", nil, false, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
		}
		if msg.Serialization != volcspeech.SerializationJSON || !msg.Flags.HasEvent() || !gjson.ValidBytes(msg.Payload) {
			return "", nil, false, nil
		}
		return EventName(msg.Event), msg.Payload, true, nil
	})
}

func errorEvent(msg *volcspeech.Message) canonical.RealtimeServerEvent {
	code := gjson.GetBytes(msg.Payload, "status_code").String()
	if msg.Type == volcspeech.ErrorResponse {
		code = strconv.FormatUint(uint64(msg.ErrorCode), 10)
	}
	message := gjson.GetBytes(msg.Payload, "message").String()
	if message == "" {
		message = gjson.GetBytes(msg.Payload, "error").String()
	}
	if message == "" && !gjson.ValidBytes(msg.Payload) {
		message = string(msg.Payload)
	}
	return canonical.RealtimeServerEvent{Type: canonical.RealtimeServerError, Fatal: true, ErrorCode: code, ErrorMessage: message}
}

func textErrorEvent(data []byte) canonical.RealtimeServerEvent {
	code := gjson.GetBytes(data, "status_code").String()
	if code == "" {
		code = gjson.GetBytes(data, "code").String()
	}
	message := gjson.GetBytes(data, "message").String()
	if message == "" {
		message = gjson.GetBytes(data, "error").String()
	}
	if message == "" {
		message = strings.TrimSpace(string(data))
	}
	return canonical.RealtimeServerEvent{Type: canonical.RealtimeServerError, Fatal: true, ErrorCode: code, ErrorMessage: message}
}

// DecodeServer decodes server from wire format.
func (c *Codec) DecodeServer(t websocket.MessageType, data []byte) ([]canonical.RealtimeServerEvent, error) {
	if t == websocket.MessageText {
		return []canonical.RealtimeServerEvent{textErrorEvent(data)}, nil
	}
	msg, err := volcspeech.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
	}
	if fatal(msg) {
		return []canonical.RealtimeServerEvent{errorEvent(msg)}, nil
	}
	ev := canonical.RealtimeServerEvent{EventID: msg.SessionID}
	switch msg.Event {
	case volcspeech.EventConnectionStarted:
		ev.Type = canonical.RealtimeServerSessionReady
		if c.driven {
			ev.Type = canonical.RealtimeServerUnknown
		}
	case volcspeech.EventSessionStarted:
		ev.Type = canonical.RealtimeServerSessionUpdated
		if c.driven {
			ev.Type = canonical.RealtimeServerSessionReady
		}
	case volcspeech.EventTTSResponse:
		if len(msg.Payload) == 0 {
			ev.Type = canonical.RealtimeServerUnknown
			break
		}
		ev.Type, ev.Audio = canonical.RealtimeServerAudioDelta, msg.Payload
		if c.configured {
			ev.AudioFormat = c.output
		}
	case volcspeech.EventTTSSentenceStart:
		ev.Type = canonical.RealtimeServerOutputTranscriptDelta
		ev.Delta = gjson.GetBytes(msg.Payload, "res_params.text").String()
		if ev.Delta == "" {
			ev.Delta = gjson.GetBytes(msg.Payload, "text").String()
		}
		if ev.Delta == "" {
			ev.Type = canonical.RealtimeServerUnknown
		}
	case volcspeech.EventSessionFinished:
		done := canonical.RealtimeServerEvent{Type: canonical.RealtimeServerResponseDone, Status: canonical.RealtimeResponseCompleted, EventID: msg.SessionID}
		if words := gjson.GetBytes(msg.Payload, "usage.text_words"); words.Exists() {
			done.HasUsage, done.Usage = true, canonical.Usage{SpeechInputChars: words.Int()}
		}
		if !c.driven {
			return []canonical.RealtimeServerEvent{done}, nil
		}

		return []canonical.RealtimeServerEvent{done, {Type: canonical.RealtimeServerSessionClosed}}, nil
	case volcspeech.EventSessionCanceled:
		ev.Type, ev.Status = canonical.RealtimeServerResponseDone, canonical.RealtimeResponseCancelled
	case volcspeech.EventConnectionFinished:
		ev.Type = canonical.RealtimeServerSessionClosed
	default:
		ev.Type = canonical.RealtimeServerUnknown
	}
	return []canonical.RealtimeServerEvent{ev}, nil
}

// EncodeServer encodes server into wire format.
func (c *Codec) EncodeServer(ev canonical.RealtimeServerEvent) ([]realtime.Frame, error) {
	switch ev.Type {
	case canonical.RealtimeServerSessionReady:
		return frame(volcspeech.FullServerResponse, volcspeech.EventConnectionStarted, c.connectID, []byte(`{}`))
	case canonical.RealtimeServerSessionUpdated:
		return frame(volcspeech.FullServerResponse, volcspeech.EventSessionStarted, c.sessionID, []byte(`{}`))
	case canonical.RealtimeServerAudioDelta:
		if len(ev.Audio) == 0 {
			return nil, realtime.ErrUnrepresentable
		}
		data, err := (&volcspeech.Message{
			Type: volcspeech.AudioOnlyResponse, Flags: volcspeech.FlagEvent, Serialization: volcspeech.SerializationRaw,
			Event: volcspeech.EventTTSResponse, SessionID: c.sessionID, Payload: ev.Audio,
		}).Marshal()
		if err != nil {
			return nil, err
		}
		return []realtime.Frame{realtime.Binary(data)}, nil
	case canonical.RealtimeServerResponseDone:
		payload := map[string]any{"status_code": statusOK, "message": "ok"}
		if ev.HasUsage {
			payload["usage"] = map[string]any{"text_words": ev.Usage.SpeechInputChars}
		}
		c.inSession = false
		return frame(volcspeech.FullServerResponse, volcspeech.EventSessionFinished, c.sessionID, mustJSON(payload))
	case canonical.RealtimeServerSessionClosed:
		return frame(volcspeech.FullServerResponse, volcspeech.EventConnectionFinished, c.connectID, []byte(`{}`))
	case canonical.RealtimeServerError:
		code, err := strconv.Atoi(ev.ErrorCode)
		if err != nil || code == 0 {
			code = 55000000
		}
		payload := mustJSON(map[string]any{"status_code": code, "message": ev.ErrorMessage})
		if c.inSession {
			return frame(volcspeech.FullServerResponse, volcspeech.EventSessionFailed, c.sessionID, payload)
		}
		return frame(volcspeech.FullServerResponse, volcspeech.EventConnectionFailed, c.connectID, payload)
	}
	return nil, realtime.ErrUnrepresentable
}

func mustJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {

		panic(err)
	}
	return raw
}
