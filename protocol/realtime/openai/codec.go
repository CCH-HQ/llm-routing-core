// Package openai provides openai primitives.
package openai

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/coder/websocket"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime"
)

const Format = "openai_realtime"

const (
	DialectOpenAI    = "openai"
	DialectXAI       = "xai"
	DialectDashScope = "dashscope"
)

type dialect struct {
	name string

	gaSession bool

	gaEvents bool

	topLevelVoice bool
	defaultInput  canonical.RealtimeAudioFormat
	defaultOutput canonical.RealtimeAudioFormat
}

var dialects = map[string]dialect{
	DialectOpenAI: {
		name: DialectOpenAI, gaSession: true, gaEvents: true,
		defaultInput:  canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: rate24k, Channels: 1},
		defaultOutput: canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: rate24k, Channels: 1},
	},
	DialectXAI: {
		name: DialectXAI, gaSession: true, gaEvents: true, topLevelVoice: true,
		defaultInput:  canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: rate24k, Channels: 1},
		defaultOutput: canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: rate24k, Channels: 1},
	},
	DialectDashScope: {
		name:          DialectDashScope,
		defaultInput:  canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: rate16k, Channels: 1},
		defaultOutput: canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: rate24k, Channels: 1},
	},
}

type Codec struct {
	d    dialect
	rule *catgen.UsageRule

	activeResponseID string
	activeItemID     string

	transcripts map[string]string

	encodedTranscripts map[string]string

	tts           bool
	ttsOutput     canonical.RealtimeAudioFormat
	ttsPending    bool
	ttsCommitMode bool
	ttsBuffer     strings.Builder
	ttsAcks       []string

	kind canonical.RealtimeSessionKind

	transcribing bool
	task         transcriptionTask

	inputItemID string
	sessionID   string

	omitSessionModel bool
}

// SetOmitSessionModel handles set omit session model.
func (c *Codec) SetOmitSessionModel(omit bool) { c.omitSessionModel = omit }

// New handles new.
func New(name string, rule *catgen.UsageRule) (*Codec, error) {
	d, ok := dialects[name]
	if !ok {
		return nil, fmt.Errorf("openai realtime: unknown dialect %q", name)
	}
	return &Codec{d: d, rule: rule, transcripts: map[string]string{}, encodedTranscripts: map[string]string{}}, nil
}

// EncodeSessionInit encodes session init into wire format.
func (c *Codec) EncodeSessionInit(cfg canonical.RealtimeSessionConfig) ([]realtime.Frame, error) {
	return c.EncodeClient(canonical.RealtimeClientEvent{Type: canonical.RealtimeClientSessionUpdate, Config: &cfg})
}

// DialectFor handles dialect for.
func DialectFor(provider string) string {
	switch provider {
	case DialectXAI, DialectDashScope:
		return provider
	}
	return DialectOpenAI
}

var (
	_ realtime.Codec            = (*Codec)(nil)
	_ realtime.DialConfigurer   = (*Codec)(nil)
	_ realtime.SessionKindAware = (*Codec)(nil)
)

// ConfigureDial handles configure dial.
func (c *Codec) ConfigureDial(d *realtime.Dial) error {
	if d.Config != nil && d.Config.SessionKind == canonical.RealtimeSessionTranscription && c.d.name == DialectOpenAI {
		d.Query.Set("intent", "transcription")
		d.Query.Del("model")
		d.Model = ""
	}
	return nil
}

// SessionKind handles session kind.
func (c *Codec) SessionKind() canonical.RealtimeSessionKind { return c.kind }

// SetSessionKind handles set session kind.
func (c *Codec) SetSessionKind(kind canonical.RealtimeSessionKind) {
	if kind == canonical.RealtimeSessionTTS && c.d.name == DialectDashScope {
		c.enterTTSClient()
	}
	c.kind = kind
}

// Format handles format.
func (c *Codec) Format() string { return Format }

// DefaultAudioFormats handles default audio formats.
func (c *Codec) DefaultAudioFormats() (in, out canonical.RealtimeAudioFormat) {
	if c.tts {
		return canonical.RealtimeAudioFormat{}, c.ttsOutput
	}
	if c.kind == canonical.RealtimeSessionTranscription || c.transcribing {
		return c.d.defaultInput, canonical.RealtimeAudioFormat{}
	}
	return c.d.defaultInput, c.d.defaultOutput
}

// ParseHandshake parses handshake from its wire or text representation.
// See https://developers.openai.com/api/docs/guides/realtime-transcription
func (c *Codec) ParseHandshake(r *http.Request, _ []byte) (canonical.RealtimeSessionConfig, bool, error) {
	cfg := canonical.RealtimeSessionConfig{
		InputAudioFormat:  c.d.defaultInput,
		OutputAudioFormat: c.d.defaultOutput,
	}
	if c.d.name == DialectXAI {
		cfg.SessionKind = canonical.RealtimeSessionConversation
	}
	if r != nil && r.URL != nil {
		q := r.URL.Query()
		cfg.Model = strings.TrimSpace(q.Get("model"))
		switch {
		case q.Get("intent") == "transcription":
			cfg.SessionKind = canonical.RealtimeSessionTranscription
		case c.d.name != DialectDashScope && (cfg.Model != "" || strings.TrimSpace(q.Get("call_id")) != ""):
			cfg.SessionKind = canonical.RealtimeSessionConversation
		}
	}
	c.kind = cfg.SessionKind
	return cfg, false, nil
}

// RewriteModel handles rewrite model.
func (c *Codec) RewriteModel(frame []byte, upstreamModel string) ([]byte, error) {
	if (!c.omitSessionModel && upstreamModel == "") || gjson.GetBytes(frame, "type").String() != "session.update" || !gjson.GetBytes(frame, "session.model").Exists() {
		return frame, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(frame, &obj); err != nil {
		return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
	}
	var session map[string]json.RawMessage
	if err := json.Unmarshal(obj["session"], &session); err != nil {
		return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
	}
	if c.omitSessionModel {
		delete(session, "model")
	} else {
		session["model"] = mustJSON(upstreamModel)
	}
	obj["session"] = mustJSON(session)
	return mustJSON(obj), nil
}

func (c *Codec) IsReady(t websocket.MessageType, frame []byte) bool {
	if t != websocket.MessageText {
		return false
	}
	switch gjson.GetBytes(frame, "type").String() {
	case "session.created", "transcription_session.created":
		return true
	}
	return false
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

type clientEnvelope struct {
	Type    string          `json:"type"`
	EventID string          `json:"event_id,omitempty"`
	Session json.RawMessage `json:"session,omitempty"`
	Audio   string          `json:"audio,omitempty"`

	Image          string        `json:"image,omitempty"`
	PreviousItemID string        `json:"previous_item_id,omitempty"`
	Item           *wireItem     `json:"item,omitempty"`
	ItemID         string        `json:"item_id,omitempty"`
	ContentIndex   *int          `json:"content_index,omitempty"`
	AudioEndMs     *int64        `json:"audio_end_ms,omitempty"`
	Response       *wireResponse `json:"response,omitempty"`
}

type wireItem struct {
	ID        string        `json:"id,omitempty"`
	Type      string        `json:"type"`
	Object    string        `json:"object,omitempty"`
	Status    string        `json:"status,omitempty"`
	Role      string        `json:"role,omitempty"`
	Content   []wireContent `json:"content,omitempty"`
	CallID    string        `json:"call_id,omitempty"`
	Name      string        `json:"name,omitempty"`
	Arguments string        `json:"arguments,omitempty"`
	Output    string        `json:"output,omitempty"`
}

type wireContent struct {
	Type       string `json:"type"`
	Text       string `json:"text,omitempty"`
	Audio      string `json:"audio,omitempty"`
	Transcript string `json:"transcript,omitempty"`
	ImageURL   string `json:"image_url,omitempty"`
}

type wireResponse struct {
	Object           string           `json:"object,omitempty"`
	ID               string           `json:"id,omitempty"`
	Status           string           `json:"status,omitempty"`
	StatusDetails    *wireStatus      `json:"status_details,omitempty"`
	Output           []wireItem       `json:"output,omitempty"`
	OutputModalities []string         `json:"output_modalities,omitempty"`
	Modalities       []string         `json:"modalities,omitempty"`
	Instructions     string           `json:"instructions,omitempty"`
	Conversation     string           `json:"conversation,omitempty"`
	Usage            *json.RawMessage `json:"usage,omitempty"`
}

type wireStatus struct {
	Type   string `json:"type,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// DecodeClient decodes client from wire format.
func (c *Codec) DecodeClient(t websocket.MessageType, frame []byte) ([]canonical.RealtimeClientEvent, error) {
	if t != websocket.MessageText {
		return nil, fmt.Errorf("%w: openai realtime client frames are text", realtime.ErrMalformedFrame)
	}
	var env clientEnvelope
	if err := json.Unmarshal(frame, &env); err != nil {
		return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
	}
	if c.d.name == DialectDashScope {
		if events, handled, err := c.decodeTTSClient(env.Type, frame); handled {
			return events, err
		}
	}
	ev := canonical.RealtimeClientEvent{EventID: env.EventID}
	switch env.Type {
	case "session.update", "transcription_session.update":
		cfg, err := decodeSession(env.Session, c.d)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
		}
		if env.Type == "transcription_session.update" {
			cfg.SessionKind = canonical.RealtimeSessionTranscription
		}
		if cfg.SessionKind != "" {
			c.kind = cfg.SessionKind
		}
		ev.Type, ev.Config = canonical.RealtimeClientSessionUpdate, &cfg
	case "input_audio_buffer.append":
		audio, err := base64.StdEncoding.DecodeString(env.Audio)
		if err != nil {
			return nil, fmt.Errorf("%w: input audio is not base64: %v", realtime.ErrMalformedFrame, err)
		}
		ev.Type, ev.Audio = canonical.RealtimeClientInputAudioAppend, audio
	case "input_audio_buffer.commit":
		ev.Type = canonical.RealtimeClientInputAudioCommit
	case "input_audio_buffer.clear":
		ev.Type = canonical.RealtimeClientInputAudioClear
	case "input_image_buffer.append":
		image, err := base64.StdEncoding.DecodeString(env.Image)
		if err != nil {
			return nil, fmt.Errorf("%w: input image is not base64: %v", realtime.ErrMalformedFrame, err)
		}

		ev.Type, ev.Image, ev.ImageMIME = canonical.RealtimeClientInputImageAppend, image, "image/jpeg"
	case "session.finish":

		ev.Type = canonical.RealtimeClientActivityEnd
	case "conversation.item.create":
		if env.Item == nil {
			return nil, fmt.Errorf("%w: conversation.item.create without item", realtime.ErrMalformedFrame)
		}
		item, err := decodeItem(*env.Item)
		if err != nil {
			return nil, err
		}
		ev.Type, ev.Item = canonical.RealtimeClientConversationItemCreate, item
	case "conversation.item.delete":
		ev.Type, ev.ItemID = canonical.RealtimeClientConversationItemDelete, env.ItemID
	case "conversation.item.truncate":
		ev.Type, ev.ItemID = canonical.RealtimeClientConversationItemTrunc, env.ItemID
		if env.AudioEndMs != nil {
			ev.AudioEndMillis = *env.AudioEndMs
		}
	case "response.create":
		ev.Type = canonical.RealtimeClientResponseCreate
		if env.Response != nil {
			modalities := env.Response.OutputModalities
			if len(modalities) == 0 {
				modalities = env.Response.Modalities
			}
			ev.Response = &canonical.RealtimeResponseParams{OutputModalities: modalities, Instructions: env.Response.Instructions, Conversation: env.Response.Conversation}
		}
	case "response.cancel":
		ev.Type = canonical.RealtimeClientResponseCancel
	default:
		ev.Type = canonical.RealtimeClientUnknown
	}
	ev.Raw = append(json.RawMessage(nil), frame...)
	return []canonical.RealtimeClientEvent{ev}, nil
}

func decodeItem(w wireItem) (*canonical.RealtimeItem, error) {
	item := &canonical.RealtimeItem{ID: w.ID, Role: canonical.RealtimeItemRole(w.Role)}
	switch w.Type {
	case "function_call":
		item.Role = canonical.RealtimeRoleAssistant
		item.ToolCall = &canonical.ToolCall{ID: w.CallID, Name: w.Name, Arguments: w.Arguments}
		return item, nil
	case "function_call_output":
		item.Role = canonical.RealtimeRoleUser
		item.ToolCallID, item.ToolOutput = w.CallID, w.Output
		return item, nil
	}
	for _, part := range w.Content {
		switch part.Type {
		case "input_text", "output_text", "text":
			item.Text += part.Text
		case "input_audio", "output_audio", "audio":
			if part.Audio != "" {
				audio, err := base64.StdEncoding.DecodeString(part.Audio)
				if err != nil {
					return nil, fmt.Errorf("%w: item audio is not base64: %v", realtime.ErrMalformedFrame, err)
				}
				item.Audio = append(item.Audio, audio...)
			}
			if part.Transcript != "" {
				item.Text += part.Transcript
			}
		case "input_image":
			mime, data, err := decodeDataURL(part.ImageURL)
			if err != nil {
				return nil, err
			}
			item.Image, item.ImageMIME = data, mime
		}
	}
	return item, nil
}

func decodeDataURL(url string) (string, []byte, error) {
	rest, ok := strings.CutPrefix(url, "data:")
	if !ok {
		return "", nil, fmt.Errorf("%w: image_url is not a data URL", realtime.ErrMalformedFrame)
	}
	meta, payload, ok := strings.Cut(rest, ",")
	if !ok || !strings.HasSuffix(meta, ";base64") {
		return "", nil, fmt.Errorf("%w: image_url is not a base64 data URL", realtime.ErrMalformedFrame)
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "", nil, fmt.Errorf("%w: image data is not base64: %v", realtime.ErrMalformedFrame, err)
	}
	return strings.TrimSuffix(meta, ";base64"), data, nil
}

func encodeItem(item canonical.RealtimeItem, assistantAudioOut bool) wireItem {
	if item.ToolCall != nil {
		return wireItem{ID: item.ID, Type: "function_call", CallID: item.ToolCall.ID, Name: item.ToolCall.Name, Arguments: item.ToolCall.Arguments}
	}
	if item.ToolCallID != "" {
		return wireItem{ID: item.ID, Type: "function_call_output", CallID: item.ToolCallID, Output: item.ToolOutput}
	}
	role := string(item.Role)
	if role == "" {
		role = string(canonical.RealtimeRoleUser)
	}
	w := wireItem{ID: item.ID, Type: "message", Role: role}
	assistant := item.Role == canonical.RealtimeRoleAssistant
	if len(item.Audio) > 0 && !assistant {
		w.Content = append(w.Content, wireContent{Type: "input_audio", Audio: base64.StdEncoding.EncodeToString(item.Audio), Transcript: item.Text})
	} else if item.Text != "" {
		textType := "input_text"
		if assistant {

			textType = "output_text"
			if !assistantAudioOut {
				textType = "text"
			}
		}
		w.Content = append(w.Content, wireContent{Type: textType, Text: item.Text})
	}
	if len(item.Image) > 0 {
		w.Content = append(w.Content, wireContent{Type: "input_image", ImageURL: "data:" + item.ImageMIME + ";base64," + base64.StdEncoding.EncodeToString(item.Image)})
	}
	return w
}

func (c *Codec) clientFrame(env clientEnvelope) realtime.Frame {

	if len(env.EventID) > 512 {
		env.EventID = ""
	}
	if env.EventID == "" && c.d.name == DialectDashScope {
		env.EventID = generatedID("event")
	}
	return realtime.Text(mustJSON(env))
}

// EncodeClient encodes client into wire format.
func (c *Codec) EncodeClient(ev canonical.RealtimeClientEvent) ([]realtime.Frame, error) {
	if c.tts || (ev.Type == canonical.RealtimeClientSessionUpdate && ev.Config != nil && ev.Config.SessionKind == canonical.RealtimeSessionTTS) {
		return c.encodeTTSClient(ev)
	}
	env := clientEnvelope{EventID: ev.EventID}
	switch ev.Type {
	case canonical.RealtimeClientSessionUpdate:
		if ev.Config == nil {
			return nil, fmt.Errorf("openai realtime: session update without config")
		}
		cfg := *ev.Config
		if c.omitSessionModel {
			cfg.Model = ""
		}
		c.transcribing = cfg.SessionKind == canonical.RealtimeSessionTranscription
		env.Type, env.Session = "session.update", encodeSession(cfg, c.d)
	case canonical.RealtimeClientInputAudioAppend:
		c.task.appended = true
		env.Type, env.Audio = "input_audio_buffer.append", base64.StdEncoding.EncodeToString(ev.Audio)
	case canonical.RealtimeClientInputAudioCommit:
		c.task.appended = false
		env.Type = "input_audio_buffer.commit"
	case canonical.RealtimeClientInputAudioClear:
		c.task.appended = false
		env.Type = "input_audio_buffer.clear"
	case canonical.RealtimeClientInputImageAppend:
		if c.d.name == DialectDashScope {
			if ev.ImageMIME != "image/jpeg" {
				return nil, realtime.ErrUnrepresentable
			}
			env.Type, env.Image = "input_image_buffer.append", base64.StdEncoding.EncodeToString(ev.Image)
			break
		}
		item := encodeItem(canonical.RealtimeItem{Role: canonical.RealtimeRoleUser, Image: ev.Image, ImageMIME: ev.ImageMIME}, c.d.gaEvents)
		env.Type, env.Item = "conversation.item.create", &item
	case canonical.RealtimeClientSessionClose:

		if c.d.name != DialectDashScope {
			return nil, realtime.ErrUnrepresentable
		}
		env.Type = "session.finish"
	case canonical.RealtimeClientConversationItemCreate:
		if ev.Item == nil {
			return nil, fmt.Errorf("openai realtime: item create without item")
		}
		item := encodeItem(*ev.Item, c.d.gaEvents)
		env.Type, env.Item = "conversation.item.create", &item
		frames := []realtime.Frame{c.clientFrame(env)}
		if ev.TurnComplete {
			frames = append(frames, c.clientFrame(clientEnvelope{Type: "response.create"}))
		}
		return frames, nil
	case canonical.RealtimeClientConversationItemDelete:
		env.Type, env.ItemID = "conversation.item.delete", ev.ItemID
	case canonical.RealtimeClientConversationItemTrunc:
		zero := 0
		end := ev.AudioEndMillis
		env.Type, env.ItemID, env.ContentIndex, env.AudioEndMs = "conversation.item.truncate", ev.ItemID, &zero, &end
	case canonical.RealtimeClientResponseCreate:
		env.Type = "response.create"
		if ev.Response != nil {
			resp := &wireResponse{Instructions: ev.Response.Instructions, Conversation: ev.Response.Conversation}

			if c.d.gaSession && c.d.name != DialectXAI {
				resp.OutputModalities = gaOutputModalities(ev.Response.OutputModalities)
			} else {
				resp.Modalities = ev.Response.OutputModalities
			}
			env.Response = resp
		}
	case canonical.RealtimeClientResponseCancel:
		env.Type = "response.cancel"
	case canonical.RealtimeClientToolResult:
		frames := make([]realtime.Frame, 0, len(ev.ToolResults)+1)
		for _, result := range ev.ToolResults {
			item := wireItem{Type: "function_call_output", CallID: result.CallID, Output: result.Output}
			frames = append(frames, c.clientFrame(clientEnvelope{Type: "conversation.item.create", Item: &item}))
		}

		frames = append(frames, c.clientFrame(clientEnvelope{Type: "response.create"}))
		return frames, nil
	case canonical.RealtimeClientActivityEnd:
		if c.transcribing {
			return c.endTranscriptionInput()
		}

		return []realtime.Frame{
			c.clientFrame(clientEnvelope{Type: "input_audio_buffer.commit"}),
			c.clientFrame(clientEnvelope{Type: "response.create"}),
		}, nil
	default:
		return nil, realtime.ErrUnrepresentable
	}
	return []realtime.Frame{c.clientFrame(env)}, nil
}

// DecodeServer decodes server from wire format.
func (c *Codec) DecodeServer(t websocket.MessageType, frame []byte) ([]canonical.RealtimeServerEvent, error) {
	if t != websocket.MessageText {
		return nil, fmt.Errorf("%w: openai realtime server frames are text", realtime.ErrMalformedFrame)
	}
	if !gjson.ValidBytes(frame) {
		return nil, fmt.Errorf("%w: server frame is not JSON", realtime.ErrMalformedFrame)
	}
	doc := gjson.ParseBytes(frame)
	ev := canonical.RealtimeServerEvent{
		EventID:    doc.Get("event_id").String(),
		ResponseID: doc.Get("response_id").String(),
		ItemID:     doc.Get("item_id").String(),
		Raw:        append(json.RawMessage(nil), frame...),
	}
	switch doc.Get("type").String() {
	case "session.created", "transcription_session.created", "session.updated", "transcription_session.updated":
		cfg, err := decodeSession(json.RawMessage(doc.Get("session").Raw), c.d)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
		}
		switch {
		case strings.HasPrefix(doc.Get("type").String(), "transcription_session."):
			cfg.SessionKind = canonical.RealtimeSessionTranscription
		case cfg.SessionKind == "" && c.d.name == DialectXAI:

			cfg.SessionKind = canonical.RealtimeSessionConversation
		}
		ev.Type, ev.Config = canonical.RealtimeServerSessionReady, &cfg
		if strings.HasSuffix(doc.Get("type").String(), ".updated") {
			ev.Type = canonical.RealtimeServerSessionUpdated
		}
	case "error":
		ev.Type = canonical.RealtimeServerError
		ev.ErrorCode = doc.Get("error.code").String()
		if ev.ErrorCode == "" {
			ev.ErrorCode = doc.Get("error.type").String()
		}
		ev.ErrorMessage = doc.Get("error.message").String()
	case "input_audio_buffer.speech_started":
		ev.Type = canonical.RealtimeServerSpeechStarted
	case "input_audio_buffer.speech_stopped":
		ev.Type = canonical.RealtimeServerSpeechStopped
	case "conversation.item.input_audio_transcription.delta":
		ev.Type = canonical.RealtimeServerInputTranscriptDelta
		if delta := doc.Get("delta"); delta.Exists() {
			ev.Delta = delta.String()
			break
		}

		c.cumulativeTranscript(&ev, doc.Get("text").String()+doc.Get("stash").String())
	case "conversation.item.input_audio_transcription.text":

		ev.Type = canonical.RealtimeServerInputTranscriptDelta
		c.cumulativeTranscript(&ev, doc.Get("text").String()+doc.Get("stash").String())
	case "conversation.item.input_audio_transcription.updated":

		ev.Type = canonical.RealtimeServerInputTranscriptDelta
		c.cumulativeTranscript(&ev, doc.Get("transcript").String())
	case "conversation.item.input_audio_transcription.completed":
		ev.Type, ev.Text = canonical.RealtimeServerInputTranscriptDone, doc.Get("transcript").String()
		delete(c.transcripts, ev.ItemID)

		if u := doc.Get("usage"); u.IsObject() {
			ev.HasUsage = true
			ev.Usage = canonical.Usage{
				InputTokens: u.Get("input_tokens").Int(), OutputTokens: u.Get("output_tokens").Int(), TotalTokens: u.Get("total_tokens").Int(),
				AudioInputMillis: int64(u.Get("seconds").Float() * 1000),
			}
		}
	case "conversation.item.input_audio_transcription.failed":
		ev.Type = canonical.RealtimeServerInputTranscriptFailed
		ev.ErrorCode, ev.ErrorMessage = doc.Get("error.code").String(), doc.Get("error.message").String()
		delete(c.transcripts, ev.ItemID)
	case "input_audio_buffer.committed":
		ev.Type = canonical.RealtimeServerInputCommitted
	case "response.created":
		ev.Type, ev.ResponseID = canonical.RealtimeServerResponseCreated, doc.Get("response.id").String()
	case "response.output_text.delta", "response.text.delta":
		ev.Type, ev.Delta = canonical.RealtimeServerTextDelta, doc.Get("delta").String()
	case "response.output_text.done", "response.text.done":
		ev.Type, ev.Text = canonical.RealtimeServerTextDone, doc.Get("text").String()
	case "response.output_audio.delta", "response.audio.delta":
		audio, err := base64.StdEncoding.DecodeString(doc.Get("delta").String())
		if err != nil {
			return nil, fmt.Errorf("%w: audio delta is not base64: %v", realtime.ErrMalformedFrame, err)
		}
		out := c.d.defaultOutput
		if c.tts {
			out = c.ttsOutput
		}
		ev.Type, ev.Audio, ev.AudioFormat = canonical.RealtimeServerAudioDelta, audio, out
	case "response.output_audio.done", "response.audio.done":
		ev.Type = canonical.RealtimeServerAudioDone
	case "response.output_audio_transcript.delta", "response.audio_transcript.delta":
		ev.Type, ev.Delta = canonical.RealtimeServerOutputTranscriptDelta, doc.Get("delta").String()
	case "response.output_audio_transcript.done", "response.audio_transcript.done":
		ev.Type, ev.Text = canonical.RealtimeServerOutputTranscriptDone, doc.Get("transcript").String()
	case "response.function_call_arguments.done":
		ev.Type = canonical.RealtimeServerToolCall
		ev.ToolCalls = []canonical.ToolCall{{ID: doc.Get("call_id").String(), Name: doc.Get("name").String(), Arguments: doc.Get("arguments").String()}}
	case "response.done":
		ev.Type = canonical.RealtimeServerResponseDone
		ev.ResponseID = doc.Get("response.id").String()
		ev.Status = canonical.RealtimeResponseStatus(doc.Get("response.status").String())
		ev.StatusReason = doc.Get("response.status_details.reason").String()
		if usage := doc.Get("response.usage"); usage.Exists() && usage.Type != gjson.Null {
			ev.HasUsage = true
			ev.Usage = decodeResponseUsage(usage)
		}
	case "rate_limits.updated":
		ev.Type = canonical.RealtimeServerRateLimits
	case "session.finished":

		ev.Type = canonical.RealtimeServerSessionClosed
	default:
		ev.Type = canonical.RealtimeServerUnknown
	}
	return c.observeTask(doc, ev), nil
}

func (c *Codec) cumulativeTranscript(ev *canonical.RealtimeServerEvent, full string) {
	seen := c.transcripts[ev.ItemID]
	ev.Text = full
	ev.Delta = strings.TrimPrefix(full, seen)
	if !strings.HasPrefix(full, seen) {
		ev.Delta = full
	}
	c.transcripts[ev.ItemID] = full
}

func decodeResponseUsage(u gjson.Result) canonical.Usage {
	details := func(name string) gjson.Result {
		if v := u.Get(name + "_token_details"); v.Exists() {
			return v
		}
		return u.Get(name + "_tokens_details")
	}
	in, out := details("input"), details("output")
	usage := canonical.Usage{
		InputTokens:          u.Get("input_tokens").Int(),
		OutputTokens:         u.Get("output_tokens").Int(),
		TotalTokens:          u.Get("total_tokens").Int(),
		CachedInputTokens:    in.Get("cached_tokens").Int(),
		InputAudioTokens:     in.Get("audio_tokens").Int(),
		ImageInputTokens:     in.Get("image_tokens").Int(),
		AudioCacheReadTokens: in.Get("cached_tokens_details.audio_tokens").Int(),
		ImageCacheReadTokens: in.Get("cached_tokens_details.image_tokens").Int(),
		OutputAudioTokens:    out.Get("audio_tokens").Int(),

		WebSearchCalls: u.Get("plugins.search.count").Int(),

		SpeechInputChars: u.Get("characters").Int(),
	}
	usage.CacheReadTokens = usage.CachedInputTokens
	return usage
}

func (c *Codec) eventName(ga, beta string) string {
	if c.d.gaEvents {
		return ga
	}
	return beta
}

func responseContentEvent(t canonical.RealtimeServerEventType) bool {
	switch t {
	case canonical.RealtimeServerTextDelta, canonical.RealtimeServerTextDone, canonical.RealtimeServerAudioDelta,
		canonical.RealtimeServerAudioDone, canonical.RealtimeServerOutputTranscriptDelta, canonical.RealtimeServerOutputTranscriptDone,
		canonical.RealtimeServerToolCall:
		return true
	}
	return false
}

func inputTranscriptEvent(t canonical.RealtimeServerEventType) bool {
	switch t {
	case canonical.RealtimeServerInputTranscriptDelta, canonical.RealtimeServerInputTranscriptDone, canonical.RealtimeServerInputTranscriptFailed:
		return true
	}
	return false
}

// EncodeServer encodes server into wire format.
func (c *Codec) EncodeServer(ev canonical.RealtimeServerEvent) ([]realtime.Frame, error) {
	if c.tts && ttsClientDrops(ev.Type) {
		return nil, realtime.ErrUnrepresentable
	}
	frames := c.ttsAckFrames()
	switch {
	case inputTranscriptEvent(ev.Type):
		id, commit := c.inputItem(ev)
		if ev.ItemID = id; commit {
			frames = append(frames, committedEvent(id))
		}
		if ev.Type != canonical.RealtimeServerInputTranscriptDelta {
			c.inputItemID = ""
		}
	case ev.Type == canonical.RealtimeServerResponseCreated:
		if ev.ResponseID == "" {
			ev.ResponseID = generatedID("resp")
		}
		c.activeResponseID, c.activeItemID = ev.ResponseID, generatedID("item")
	case responseContentEvent(ev.Type):
		if c.activeResponseID == "" {
			id := ev.ResponseID
			if id == "" {
				id = generatedID("resp")
			}
			created, err := c.encodeServerEvent(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerResponseCreated, ResponseID: id})
			if err != nil {
				return nil, err
			}
			frames = append(frames, created...)
			c.activeResponseID, c.activeItemID = id, generatedID("item")
		}
		if ev.ResponseID == "" {
			ev.ResponseID = c.activeResponseID
		}
		if ev.ItemID == "" {
			ev.ItemID = c.activeItemID
		}
	case ev.Type == canonical.RealtimeServerResponseDone || ev.Type == canonical.RealtimeServerInterrupted:
		if ev.ResponseID == "" {
			ev.ResponseID = c.activeResponseID
		}
		if ev.ResponseID == "" {
			ev.ResponseID = generatedID("resp")
		}
		c.activeResponseID, c.activeItemID, c.inputItemID = "", "", ""
	}
	encoded, err := c.encodeServerEvent(ev)
	if err != nil {
		return nil, err
	}
	return append(frames, encoded...), nil
}

func (c *Codec) encodeServerEvent(ev canonical.RealtimeServerEvent) ([]realtime.Frame, error) {
	out := map[string]any{"event_id": serverEventID()}
	put := func(kv ...any) {
		for i := 0; i+1 < len(kv); i += 2 {
			out[kv[i].(string)] = kv[i+1]
		}
	}
	responseFields := func() {
		put("response_id", ev.ResponseID, "item_id", ev.ItemID, "output_index", 0, "content_index", 0)
	}
	switch ev.Type {
	case canonical.RealtimeServerSessionReady, canonical.RealtimeServerSessionUpdated:
		cfg := canonical.RealtimeSessionConfig{InputAudioFormat: c.d.defaultInput, OutputAudioFormat: c.d.defaultOutput}
		if ev.Config != nil {
			cfg = *ev.Config
		}
		name := "session.created"
		if ev.Type == canonical.RealtimeServerSessionUpdated {
			name = "session.updated"
		}
		put("type", name, "session", c.sessionObject(cfg))
	case canonical.RealtimeServerError:
		errType := "server_error"
		if ev.ErrorCode == realtime.ErrorInvalidRequest {
			errType = "invalid_request_error"
		}
		put("type", "error", "error", map[string]any{"type": errType, "code": ev.ErrorCode, "message": ev.ErrorMessage})
	case canonical.RealtimeServerSpeechStarted:
		put("type", "input_audio_buffer.speech_started", "item_id", ev.ItemID)
	case canonical.RealtimeServerSpeechStopped:
		put("type", "input_audio_buffer.speech_stopped", "item_id", ev.ItemID)
	case canonical.RealtimeServerInputCommitted:
		return []realtime.Frame{committedEvent(ev.ItemID)}, nil
	case canonical.RealtimeServerInputTranscriptFailed:
		put("type", "conversation.item.input_audio_transcription.failed", "item_id", ev.ItemID, "content_index", 0,
			"error", map[string]any{"type": "transcription_error", "code": ev.ErrorCode, "message": ev.ErrorMessage})
	case canonical.RealtimeServerInputTranscriptDelta:
		put("type", c.interimTranscriptEvent(), "item_id", ev.ItemID, "content_index", 0)
		if c.d.name == DialectDashScope {

			if ev.Text != "" {
				c.encodedTranscripts[ev.ItemID] = ""
				put("text", "", "stash", ev.Text)
				break
			}
			full := c.encodedTranscripts[ev.ItemID] + ev.Delta
			c.encodedTranscripts[ev.ItemID] = full
			put("text", full, "stash", "")
			break
		}
		put("delta", ev.Delta)
	case canonical.RealtimeServerInputTranscriptDone:
		delete(c.encodedTranscripts, ev.ItemID)
		put("type", "conversation.item.input_audio_transcription.completed", "item_id", ev.ItemID, "content_index", 0, "transcript", ev.Text)
		if usage := transcriptUsage(ev, c.d); usage != nil {
			put("usage", usage)
		}
	case canonical.RealtimeServerSessionClosed:
		if c.d.name != DialectDashScope {
			return nil, realtime.ErrUnrepresentable
		}
		put("type", "session.finished")
	case canonical.RealtimeServerResponseCreated:
		put("type", "response.created", "response", map[string]any{"object": "realtime.response", "id": ev.ResponseID, "status": "in_progress", "output": []any{}})
	case canonical.RealtimeServerTextDelta:
		responseFields()
		put("type", c.eventName("response.output_text.delta", "response.text.delta"), "delta", ev.Delta)
	case canonical.RealtimeServerTextDone:
		responseFields()
		put("type", c.eventName("response.output_text.done", "response.text.done"), "text", ev.Text)
	case canonical.RealtimeServerAudioDelta:
		responseFields()
		put("type", c.eventName("response.output_audio.delta", "response.audio.delta"), "delta", base64.StdEncoding.EncodeToString(ev.Audio))
	case canonical.RealtimeServerAudioDone:
		responseFields()
		put("type", c.eventName("response.output_audio.done", "response.audio.done"))
	case canonical.RealtimeServerOutputTranscriptDelta:
		responseFields()
		put("type", c.eventName("response.output_audio_transcript.delta", "response.audio_transcript.delta"), "delta", ev.Delta)
	case canonical.RealtimeServerOutputTranscriptDone:
		responseFields()
		put("type", c.eventName("response.output_audio_transcript.done", "response.audio_transcript.done"), "transcript", ev.Text)
	case canonical.RealtimeServerToolCall:
		frames := make([]realtime.Frame, 0, 2*len(ev.ToolCalls))
		for _, call := range ev.ToolCalls {
			item := wireItem{ID: call.ID, Type: "function_call", Object: "realtime.item", Status: "completed", CallID: call.ID, Name: call.Name, Arguments: call.Arguments}
			frames = append(frames,
				realtime.Text(mustJSON(map[string]any{"event_id": serverEventID(), "type": "response.function_call_arguments.done", "response_id": ev.ResponseID, "item_id": call.ID, "output_index": 0, "call_id": call.ID, "name": call.Name, "arguments": call.Arguments})),
				realtime.Text(mustJSON(map[string]any{"event_id": serverEventID(), "type": "response.output_item.done", "response_id": ev.ResponseID, "output_index": 0, "item": item})),
			)
		}
		return frames, nil
	case canonical.RealtimeServerInterrupted:

		put("type", "response.done", "response", map[string]any{
			"object": "realtime.response", "id": ev.ResponseID, "status": "cancelled",
			"status_details": map[string]any{"type": "cancelled", "reason": "turn_detected"}, "output": []any{},
		})
	case canonical.RealtimeServerResponseDone:
		status := ev.Status
		if status == "" {
			status = canonical.RealtimeResponseCompleted
		}
		resp := map[string]any{"object": "realtime.response", "id": ev.ResponseID, "status": status, "output": []any{}}
		if ev.StatusReason != "" {
			resp["status_details"] = map[string]any{"type": string(status), "reason": ev.StatusReason}
		}
		if ev.HasUsage {
			resp["usage"] = c.encodeResponseUsage(ev.Usage)
		}
		put("type", "response.done", "response", resp)
	case canonical.RealtimeServerRateLimits:
		if len(ev.Raw) > 0 && gjson.GetBytes(ev.Raw, "type").String() == "rate_limits.updated" {
			return []realtime.Frame{realtime.Text(ev.Raw)}, nil
		}
		return nil, realtime.ErrUnrepresentable
	default:
		return nil, realtime.ErrUnrepresentable
	}
	return []realtime.Frame{realtime.Text(mustJSON(out))}, nil
}

func (c *Codec) encodeResponseUsage(u canonical.Usage) map[string]any {
	if c.tts {

		return map[string]any{"characters": u.SpeechInputChars}
	}
	cached := u.CachedInputTokens
	if cached == 0 {
		cached = u.CacheReadTokens
	}
	textIn := max(u.InputTokens-u.InputAudioTokens-u.ImageInputTokens, 0)
	textOut := max(u.OutputTokens-u.OutputAudioTokens, 0)
	detailsName := "input_token_details"
	outName := "output_token_details"
	if !c.d.gaEvents {
		detailsName, outName = "input_tokens_details", "output_tokens_details"
	}
	out := map[string]any{
		"total_tokens":  u.InputTokens + u.OutputTokens,
		"input_tokens":  u.InputTokens,
		"output_tokens": u.OutputTokens,
		detailsName: map[string]any{
			"text_tokens": textIn, "audio_tokens": u.InputAudioTokens, "image_tokens": u.ImageInputTokens, "cached_tokens": cached,
			"cached_tokens_details": map[string]any{"audio_tokens": u.AudioCacheReadTokens, "image_tokens": u.ImageCacheReadTokens, "text_tokens": max(cached-u.AudioCacheReadTokens-u.ImageCacheReadTokens, 0)},
		},
		outName: map[string]any{"text_tokens": textOut, "audio_tokens": u.OutputAudioTokens},
	}
	if c.d.name == DialectDashScope && u.WebSearchCalls > 0 {
		out["plugins"] = map[string]any{"search": map[string]any{"count": u.WebSearchCalls}}
	}
	return out
}

func serverEventID() string { return generatedID("event") }

func generatedID(prefix string) string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(err)
	}
	return prefix + "_cchp_" + hex.EncodeToString(raw[:])
}
