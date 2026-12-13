package geminilive

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	googlegeneratecontent "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime"
)

const Format = "google_gemini_live"

var (
	defaultInput  = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 16000, Channels: 1}
	defaultOutput = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 24000, Channels: 1}
)

type Codec struct {
	rule *catgen.UsageRule
}

// NewCodec constructs and initializes a codec.
func NewCodec(rule *catgen.UsageRule) *Codec { return &Codec{rule: rule} }

var _ realtime.Codec = (*Codec)(nil)

// Format handles format.
func (c *Codec) Format() string { return Format }

// DefaultAudioFormats handles default audio formats.
func (c *Codec) DefaultAudioFormats() (in, out canonical.RealtimeAudioFormat) {
	return defaultInput, defaultOutput
}

func clientView(frame []byte) []byte {
	return googlegeneratecontent.CamelLiveClientMessageKeys(frame)
}

func decodeBytes(s string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(structure.StdBase64(s))
}

type wirePart struct {
	Text             string             `json:"text,omitempty"`
	InlineData       *wireBlob          `json:"inlineData,omitempty"`
	FunctionCall     *wireFunctionCall  `json:"functionCall,omitempty"`
	FunctionResponse *wireFunctionReply `json:"functionResponse,omitempty"`
}

type wireBlob struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type wireContent struct {
	Role  string     `json:"role,omitempty"`
	Parts []wirePart `json:"parts"`
}

type wireFunctionCall struct {
	ID   string          `json:"id,omitempty"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args,omitempty"`
}

type wireFunctionReply struct {
	ID       string          `json:"id,omitempty"`
	Name     string          `json:"name"`
	Response json.RawMessage `json:"response"`
}

type wireSetup struct {
	Model                    string             `json:"model"`
	GenerationConfig         *wireGenerationCfg `json:"generationConfig,omitempty"`
	SystemInstruction        *wireContent       `json:"systemInstruction,omitempty"`
	Tools                    []wireTool         `json:"tools,omitempty"`
	RealtimeInputConfig      *wireRealtimeInput `json:"realtimeInputConfig,omitempty"`
	SessionResumption        *wireResumption    `json:"sessionResumption,omitempty"`
	InputAudioTranscription  *struct{}          `json:"inputAudioTranscription,omitempty"`
	OutputAudioTranscription *struct{}          `json:"outputAudioTranscription,omitempty"`
}

type wireGenerationCfg struct {
	ResponseModalities []string       `json:"responseModalities,omitempty"`
	Temperature        *float64       `json:"temperature,omitempty"`
	MaxOutputTokens    int64          `json:"maxOutputTokens,omitempty"`
	SpeechConfig       *wireSpeechCfg `json:"speechConfig,omitempty"`
}

type wireSpeechCfg struct {
	VoiceConfig *struct {
		PrebuiltVoiceConfig *struct {
			VoiceName string `json:"voiceName"`
		} `json:"prebuiltVoiceConfig,omitempty"`
	} `json:"voiceConfig,omitempty"`
	LanguageCode string `json:"languageCode,omitempty"`
}

type wireTool struct {
	FunctionDeclarations []wireFunctionDecl `json:"functionDeclarations,omitempty"`
}

type wireFunctionDecl struct {
	Name                 string          `json:"name"`
	Description          string          `json:"description,omitempty"`
	Parameters           map[string]any  `json:"parameters,omitempty"`
	ParametersJSONSchema json.RawMessage `json:"parametersJsonSchema,omitempty"`
}

func (d wireFunctionDecl) parameters() map[string]any {
	if d.Parameters != nil || len(d.ParametersJSONSchema) == 0 {
		return d.Parameters
	}
	var schema map[string]any
	if json.Unmarshal(d.ParametersJSONSchema, &schema) != nil {
		return nil
	}
	return schema
}

type wireRealtimeInput struct {
	AutomaticActivityDetection *wireActivityDetection `json:"automaticActivityDetection,omitempty"`
}

type wireActivityDetection struct {
	Disabled          bool  `json:"disabled,omitempty"`
	PrefixPaddingMs   int64 `json:"prefixPaddingMs,omitempty"`
	SilenceDurationMs int64 `json:"silenceDurationMs,omitempty"`
}

type wireResumption struct {
	Handle string `json:"handle,omitempty"`
}

// ParseHandshake parses handshake from its wire or text representation.
func (c *Codec) ParseHandshake(_ *http.Request, first []byte) (canonical.RealtimeSessionConfig, bool, error) {
	if first == nil {
		return canonical.RealtimeSessionConfig{InputAudioFormat: defaultInput, OutputAudioFormat: defaultOutput}, true, nil
	}
	setup := gjson.GetBytes(clientView(first), "setup")
	if !setup.Exists() {
		return canonical.RealtimeSessionConfig{}, false, fmt.Errorf("%w: the first Gemini Live message must be setup", realtime.ErrMalformedFrame)
	}
	cfg, err := decodeSetup(json.RawMessage(setup.Raw))
	if err != nil {
		return canonical.RealtimeSessionConfig{}, false, err
	}
	return cfg, false, nil
}

// ModelName handles model name.
func ModelName(resource string) string {
	resource = strings.TrimSpace(resource)
	if i := strings.LastIndex(resource, "models/"); i >= 0 {
		return resource[i+len("models/"):]
	}
	return resource
}

// ModelResource handles model resource.
func ModelResource(upstreamModel string) string {
	if strings.Contains(upstreamModel, "/") {
		return upstreamModel
	}
	return "models/" + upstreamModel
}

// VertexModelResource handles vertex model resource.
func VertexModelResource(project, location, model string) string {
	return "projects/" + project + "/locations/" + location + "/publishers/google/models/" + ModelName(model)
}

// RewriteModel handles rewrite model.
func (c *Codec) RewriteModel(frame []byte, upstreamModel string) ([]byte, error) {
	if upstreamModel == "" || !gjson.GetBytes(frame, "setup").Exists() {
		return frame, nil
	}
	var msg map[string]json.RawMessage
	if err := json.Unmarshal(frame, &msg); err != nil {
		return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
	}
	var setup map[string]json.RawMessage
	if err := json.Unmarshal(msg["setup"], &setup); err != nil {
		return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
	}
	current := gjson.GetBytes(frame, "setup.model").String()
	setup["model"] = mustJSON(rewrittenResource(current, upstreamModel))
	msg["setup"] = mustJSON(setup)
	return mustJSON(msg), nil
}

func rewrittenResource(current, upstreamModel string) string {
	if strings.Contains(upstreamModel, "/") {
		return upstreamModel
	}
	if strings.HasPrefix(current, "projects/") {
		if i := strings.LastIndex(current, "/models/"); i >= 0 {
			return current[:i+len("/models/")] + upstreamModel
		}
	}
	return ModelResource(upstreamModel)
}

// SetResumption handles set resumption.
func SetResumption(frame []byte, handle string) ([]byte, error) {
	var msg map[string]json.RawMessage
	if err := json.Unmarshal(frame, &msg); err != nil {
		return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
	}
	var setup map[string]json.RawMessage
	if err := json.Unmarshal(msg["setup"], &setup); err != nil {
		return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
	}
	delete(setup, "session_resumption")
	setup["sessionResumption"] = mustJSON(wireResumption{Handle: handle})
	msg["setup"] = mustJSON(setup)
	return mustJSON(msg), nil
}

func (c *Codec) IsReady(_ websocket.MessageType, frame []byte) bool {
	return gjson.GetBytes(frame, "setupComplete").Exists()
}

// ResponseModel handles response model.
func (c *Codec) ResponseModel(websocket.MessageType, []byte) string { return "" }

// IsError handles is error.
func (c *Codec) IsError(_ websocket.MessageType, frame []byte) (bool, bool) {
	isErr := gjson.GetBytes(frame, "error").Exists()
	return isErr, isErr
}

// CloseStatus handles close status.
func (c *Codec) CloseStatus(code string) websocket.StatusCode {
	return realtime.DefaultCloseStatus(code)
}

// NewUsageObserver constructs and initializes a usage observer.
func (c *Codec) NewUsageObserver() realtime.UsageObserver {
	return realtime.NewRuleObserver(c.rule, func([]byte) string { return "" })
}

func decodeSetup(raw json.RawMessage) (canonical.RealtimeSessionConfig, error) {
	var s wireSetup
	if err := json.Unmarshal(raw, &s); err != nil {
		return canonical.RealtimeSessionConfig{}, fmt.Errorf("%w: setup: %v", realtime.ErrMalformedFrame, err)
	}
	cfg := canonical.RealtimeSessionConfig{
		Model:             ModelName(s.Model),
		InputAudioFormat:  defaultInput,
		OutputAudioFormat: defaultOutput,
		SessionKind:       canonical.RealtimeSessionConversation,
	}
	if g := s.GenerationConfig; g != nil {
		for _, m := range g.ResponseModalities {
			cfg.OutputModalities = append(cfg.OutputModalities, strings.ToLower(m))
		}
		cfg.Temperature = g.Temperature
		cfg.MaxOutputTokens = g.MaxOutputTokens
		if g.SpeechConfig != nil && g.SpeechConfig.VoiceConfig != nil && g.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig != nil {
			cfg.Voice = g.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig.VoiceName
		}
	}
	if s.SystemInstruction != nil {
		for _, p := range s.SystemInstruction.Parts {
			cfg.Instructions += p.Text
		}
	}
	for _, tool := range s.Tools {
		for _, fn := range tool.FunctionDeclarations {
			cfg.Tools = append(cfg.Tools, canonical.Tool{Type: "function", Name: fn.Name, Description: fn.Description, Parameters: fn.parameters()})
		}
	}
	if ri := s.RealtimeInputConfig; ri != nil && ri.AutomaticActivityDetection != nil {
		ad := ri.AutomaticActivityDetection
		if ad.Disabled {
			cfg.TurnDetection = &canonical.RealtimeTurnDetection{Mode: canonical.RealtimeTurnNone}
		} else {
			cfg.TurnDetection = &canonical.RealtimeTurnDetection{Mode: canonical.RealtimeTurnServerVAD, PrefixPaddingMillis: ad.PrefixPaddingMs, SilenceMillis: ad.SilenceDurationMs}
		}
	}
	if s.InputAudioTranscription != nil {
		cfg.InputTranscription = &canonical.RealtimeTranscription{}
	}
	cfg.OutputTranscription = s.OutputAudioTranscription != nil
	if s.SessionResumption != nil {
		cfg.Resumption = &canonical.RealtimeResumption{Handle: s.SessionResumption.Handle}
	}
	cfg.Extras = setupExtras(raw)
	return cfg, nil
}

var knownSetupKeys = map[string]bool{
	"model": true, "generationConfig": true, "systemInstruction": true, "tools": true, "realtimeInputConfig": true,
	"sessionResumption": true, "inputAudioTranscription": true, "outputAudioTranscription": true,
}

func setupExtras(raw json.RawMessage) canonical.Extras {
	var all map[string]json.RawMessage
	if json.Unmarshal(raw, &all) != nil {
		return nil
	}
	var extras canonical.Extras
	for key, value := range all {
		if knownSetupKeys[key] {
			continue
		}
		if extras == nil {
			extras = canonical.Extras{}
		}
		extras[key] = value
	}
	return extras
}

func encodeSetup(cfg canonical.RealtimeSessionConfig) json.RawMessage {
	s := wireSetup{Model: ModelResource(cfg.Model)}
	g := &wireGenerationCfg{Temperature: cfg.Temperature, MaxOutputTokens: cfg.MaxOutputTokens}
	for _, m := range cfg.OutputModalities {
		g.ResponseModalities = append(g.ResponseModalities, strings.ToUpper(m))
	}
	if cfg.Voice != "" {
		g.SpeechConfig = &wireSpeechCfg{}
		g.SpeechConfig.VoiceConfig = &struct {
			PrebuiltVoiceConfig *struct {
				VoiceName string `json:"voiceName"`
			} `json:"prebuiltVoiceConfig,omitempty"`
		}{PrebuiltVoiceConfig: &struct {
			VoiceName string `json:"voiceName"`
		}{VoiceName: cfg.Voice}}
	}
	s.GenerationConfig = g
	if cfg.Instructions != "" {
		s.SystemInstruction = &wireContent{Parts: []wirePart{{Text: cfg.Instructions}}}
	}
	var decls []wireFunctionDecl
	for _, tool := range cfg.Tools {
		decls = append(decls, wireFunctionDecl{Name: tool.Name, Description: tool.Description, Parameters: tool.Parameters})
	}
	if len(decls) > 0 {
		s.Tools = []wireTool{{FunctionDeclarations: decls}}
	}
	if td := cfg.TurnDetection; td != nil {
		ad := &wireActivityDetection{PrefixPaddingMs: td.PrefixPaddingMillis, SilenceDurationMs: td.SilenceMillis}
		if td.Mode == canonical.RealtimeTurnNone {
			ad = &wireActivityDetection{Disabled: true}
		}
		s.RealtimeInputConfig = &wireRealtimeInput{AutomaticActivityDetection: ad}
	}
	if cfg.InputTranscription != nil {
		s.InputAudioTranscription = &struct{}{}
	}
	if cfg.OutputTranscription {
		s.OutputAudioTranscription = &struct{}{}
	}
	if cfg.Resumption != nil {
		s.SessionResumption = &wireResumption{Handle: cfg.Resumption.Handle}
	}
	raw := mustJSON(s)
	if len(cfg.Extras) == 0 {
		return raw
	}
	var merged map[string]json.RawMessage
	if err := json.Unmarshal(raw, &merged); err != nil {
		panic(err)
	}
	for key, value := range cfg.Extras {
		if _, exists := merged[key]; !exists {
			merged[key] = value
		}
	}
	return mustJSON(merged)
}

// DecodeClient decodes client from wire format.
func (c *Codec) DecodeClient(t websocket.MessageType, frame []byte) ([]canonical.RealtimeClientEvent, error) {

	if !gjson.ValidBytes(frame) {
		return nil, fmt.Errorf("%w: client message is not JSON", realtime.ErrMalformedFrame)
	}
	doc := gjson.ParseBytes(clientView(frame))
	raw := append(json.RawMessage(nil), frame...)
	var events []canonical.RealtimeClientEvent
	switch {
	case doc.Get("setup").Exists():
		cfg, err := decodeSetup(json.RawMessage(doc.Get("setup").Raw))
		if err != nil {
			return nil, err
		}
		events = append(events, canonical.RealtimeClientEvent{Type: canonical.RealtimeClientSessionUpdate, Config: &cfg})
	case doc.Get("clientContent").Exists():
		cc := doc.Get("clientContent")
		turns := cc.Get("turns").Array()
		for i, turn := range turns {
			item, err := decodeTurn(turn)
			if err != nil {
				return nil, err
			}
			ev := canonical.RealtimeClientEvent{Type: canonical.RealtimeClientConversationItemCreate, Item: item}
			if i == len(turns)-1 {
				ev.TurnComplete = cc.Get("turnComplete").Bool()
			}
			events = append(events, ev)
		}
		if len(turns) == 0 && cc.Get("turnComplete").Bool() {
			events = append(events, canonical.RealtimeClientEvent{Type: canonical.RealtimeClientResponseCreate})
		}
	case doc.Get("realtimeInput").Exists():
		ri := doc.Get("realtimeInput")
		blobs := []gjson.Result{}
		for _, key := range []string{"audio", "video"} {
			if b := ri.Get(key); b.Exists() {
				blobs = append(blobs, b)
			}
		}
		blobs = append(blobs, ri.Get("mediaChunks").Array()...)
		for _, b := range blobs {
			ev, err := decodeMediaBlob(b)
			if err != nil {
				return nil, err
			}
			events = append(events, ev)
		}
		if text := ri.Get("text"); text.Exists() {
			events = append(events, canonical.RealtimeClientEvent{
				Type: canonical.RealtimeClientConversationItemCreate, TurnComplete: true,
				Item: &canonical.RealtimeItem{Role: canonical.RealtimeRoleUser, Text: text.String()},
			})
		}
		if ri.Get("activityStart").Exists() {
			events = append(events, canonical.RealtimeClientEvent{Type: canonical.RealtimeClientActivityStart})
		}
		if ri.Get("activityEnd").Exists() {
			events = append(events, canonical.RealtimeClientEvent{Type: canonical.RealtimeClientActivityEnd})
		}
		if ri.Get("audioStreamEnd").Bool() {
			events = append(events, canonical.RealtimeClientEvent{Type: canonical.RealtimeClientInputAudioCommit})
		}
	case doc.Get("toolResponse").Exists():
		ev := canonical.RealtimeClientEvent{Type: canonical.RealtimeClientToolResult}
		for _, fr := range doc.Get("toolResponse.functionResponses").Array() {
			ev.ToolResults = append(ev.ToolResults, canonical.RealtimeToolResult{CallID: fr.Get("id").String(), Name: fr.Get("name").String(), Output: fr.Get("response").Raw})
		}
		events = append(events, ev)
	}
	if len(events) == 0 {
		events = append(events, canonical.RealtimeClientEvent{Type: canonical.RealtimeClientUnknown})
	}
	for i := range events {
		events[i].Raw = raw
	}
	return events, nil
}

func decodeTurn(turn gjson.Result) (*canonical.RealtimeItem, error) {
	role := canonical.RealtimeRoleUser
	if turn.Get("role").String() == "model" {
		role = canonical.RealtimeRoleAssistant
	}
	item := &canonical.RealtimeItem{Role: role}
	for _, part := range turn.Get("parts").Array() {
		if text := part.Get("text"); text.Exists() {
			item.Text += text.String()
		}
		if blob := part.Get("inlineData"); blob.Exists() {
			data, err := decodeBytes(blob.Get("data").String())
			if err != nil {
				return nil, fmt.Errorf("%w: inlineData is not base64: %v", realtime.ErrMalformedFrame, err)
			}
			mime := blob.Get("mimeType").String()
			if strings.HasPrefix(mime, "audio/") {
				item.Audio, item.AudioFormat = append(item.Audio, data...), audioFormatOf(mime, defaultInput)
			} else {
				item.Image, item.ImageMIME = data, mime
			}
		}
		if call := part.Get("functionCall"); call.Exists() {
			item.ToolCall = &canonical.ToolCall{ID: call.Get("id").String(), Name: call.Get("name").String(), Arguments: argsJSON(call.Get("args"))}
		}
		if reply := part.Get("functionResponse"); reply.Exists() {
			item.ToolCallID, item.ToolName, item.ToolOutput = reply.Get("id").String(), reply.Get("name").String(), reply.Get("response").Raw
		}
	}
	return item, nil
}

func decodeMediaBlob(b gjson.Result) (canonical.RealtimeClientEvent, error) {
	data, err := decodeBytes(b.Get("data").String())
	if err != nil {
		return canonical.RealtimeClientEvent{}, fmt.Errorf("%w: realtime input is not base64: %v", realtime.ErrMalformedFrame, err)
	}
	mime := b.Get("mimeType").String()
	if strings.HasPrefix(mime, "audio/") {
		return canonical.RealtimeClientEvent{Type: canonical.RealtimeClientInputAudioAppend, Audio: data, AudioFormat: audioFormatOf(mime, defaultInput)}, nil
	}
	return canonical.RealtimeClientEvent{Type: canonical.RealtimeClientInputImageAppend, Image: data, ImageMIME: mime}, nil
}

func audioFormatOf(mime string, fallback canonical.RealtimeAudioFormat) canonical.RealtimeAudioFormat {
	base, params, _ := strings.Cut(mime, ";")
	out := fallback
	switch strings.TrimSpace(strings.ToLower(base)) {
	case "audio/pcm", "audio/l16", "audio/raw":
		out.Encoding = canonical.RealtimeAudioPCM16
	case "audio/pcmu", "audio/basic":
		out = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioG711ULaw, SampleRate: 8000, Channels: 1}
	case "audio/pcma":
		out = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioG711ALaw, SampleRate: 8000, Channels: 1}
	case "audio/opus", "audio/ogg":
		out.Encoding = canonical.RealtimeAudioOpus
	}
	for _, param := range strings.Split(params, ";") {
		key, value, ok := strings.Cut(strings.TrimSpace(param), "=")
		if ok && strings.EqualFold(key, "rate") {
			if rate, err := strconv.Atoi(value); err == nil && rate > 0 {
				out.SampleRate = rate
			}
		}
	}
	return out
}

func audioMIME(f canonical.RealtimeAudioFormat) string {
	switch f.Encoding {
	case canonical.RealtimeAudioG711ULaw:
		return "audio/pcmu"
	case canonical.RealtimeAudioG711ALaw:
		return "audio/pcma"
	}
	rate := f.SampleRate
	if rate == 0 {
		rate = defaultInput.SampleRate
	}
	return "audio/pcm;rate=" + strconv.Itoa(rate)
}

func argsJSON(args gjson.Result) string {
	if !args.Exists() {
		return "{}"
	}
	return args.Raw
}

// EncodeSessionInit encodes session init into wire format.
func (c *Codec) EncodeSessionInit(cfg canonical.RealtimeSessionConfig) ([]realtime.Frame, error) {
	return []realtime.Frame{realtime.Text(mustJSON(map[string]json.RawMessage{"setup": encodeSetup(cfg)}))}, nil
}

// EncodeClient encodes client into wire format.
func (c *Codec) EncodeClient(ev canonical.RealtimeClientEvent) ([]realtime.Frame, error) {
	var msg any
	switch ev.Type {
	case canonical.RealtimeClientInputAudioAppend:
		format := ev.AudioFormat
		if format.IsZero() {
			format = defaultInput
		}
		msg = map[string]any{"realtimeInput": map[string]any{"audio": wireBlob{MimeType: audioMIME(format), Data: base64.StdEncoding.EncodeToString(ev.Audio)}}}
	case canonical.RealtimeClientInputImageAppend:
		msg = map[string]any{"realtimeInput": map[string]any{"video": wireBlob{MimeType: ev.ImageMIME, Data: base64.StdEncoding.EncodeToString(ev.Image)}}}
	case canonical.RealtimeClientInputAudioCommit:
		msg = map[string]any{"realtimeInput": map[string]any{"audioStreamEnd": true}}
	case canonical.RealtimeClientActivityStart:
		msg = map[string]any{"realtimeInput": map[string]any{"activityStart": map[string]any{}}}
	case canonical.RealtimeClientActivityEnd:
		msg = map[string]any{"realtimeInput": map[string]any{"activityEnd": map[string]any{}}}
	case canonical.RealtimeClientConversationItemCreate:
		if ev.Item == nil {
			return nil, fmt.Errorf("gemini live: item create without item")
		}
		turn, ok := encodeTurn(*ev.Item)
		if !ok {
			return nil, realtime.ErrUnrepresentable
		}
		msg = map[string]any{"clientContent": map[string]any{"turns": []wireContent{turn}, "turnComplete": ev.TurnComplete}}
	case canonical.RealtimeClientResponseCreate:
		msg = map[string]any{"clientContent": map[string]any{"turnComplete": true}}
	case canonical.RealtimeClientToolResult:
		replies := make([]wireFunctionReply, 0, len(ev.ToolResults))
		for _, result := range ev.ToolResults {
			replies = append(replies, wireFunctionReply{ID: result.CallID, Name: result.Name, Response: responseObject(result.Output)})
		}
		msg = map[string]any{"toolResponse": map[string]any{"functionResponses": replies}}
	default:
		return nil, realtime.ErrUnrepresentable
	}
	return []realtime.Frame{realtime.Text(mustJSON(msg))}, nil
}

func encodeTurn(item canonical.RealtimeItem) (wireContent, bool) {
	role := "user"
	if item.Role == canonical.RealtimeRoleAssistant {
		role = "model"
	}
	turn := wireContent{Role: role}
	switch {
	case item.ToolCall != nil:
		turn.Parts = append(turn.Parts, wirePart{FunctionCall: &wireFunctionCall{ID: item.ToolCall.ID, Name: item.ToolCall.Name, Args: responseObject(item.ToolCall.Arguments)}})
		return turn, true
	case item.ToolCallID != "":
		turn.Parts = append(turn.Parts, wirePart{FunctionResponse: &wireFunctionReply{ID: item.ToolCallID, Name: item.ToolName, Response: responseObject(item.ToolOutput)}})
		return turn, true
	}
	if item.Text != "" {
		turn.Parts = append(turn.Parts, wirePart{Text: item.Text})
	}
	if len(item.Audio) > 0 && item.Text == "" && role == "user" {
		format := item.AudioFormat
		if format.IsZero() {
			format = defaultInput
		}
		turn.Parts = append(turn.Parts, wirePart{InlineData: &wireBlob{MimeType: audioMIME(format), Data: base64.StdEncoding.EncodeToString(item.Audio)}})
	}
	if len(item.Image) > 0 {
		turn.Parts = append(turn.Parts, wirePart{InlineData: &wireBlob{MimeType: item.ImageMIME, Data: base64.StdEncoding.EncodeToString(item.Image)}})
	}
	return turn, len(turn.Parts) > 0
}

func responseObject(output string) json.RawMessage {
	if trimmed := strings.TrimSpace(output); strings.HasPrefix(trimmed, "{") && gjson.Valid(trimmed) {
		return json.RawMessage(trimmed)
	}
	return mustJSON(map[string]string{"output": output})
}

// DecodeServer decodes server from wire format.
func (c *Codec) DecodeServer(t websocket.MessageType, frame []byte) ([]canonical.RealtimeServerEvent, error) {
	if !gjson.ValidBytes(frame) {
		return nil, fmt.Errorf("%w: server message is not JSON", realtime.ErrMalformedFrame)
	}
	doc := gjson.ParseBytes(frame)
	raw := append(json.RawMessage(nil), frame...)
	var events []canonical.RealtimeServerEvent
	add := func(ev canonical.RealtimeServerEvent) { ev.Raw = raw; events = append(events, ev) }
	if doc.Get("setupComplete").Exists() {
		add(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerSessionReady})
	}
	if e := doc.Get("error"); e.Exists() {
		add(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerError, ErrorCode: e.Get("status").String(), ErrorMessage: e.Get("message").String(), Fatal: true})
	}
	if va := doc.Get("voiceActivity"); va.Exists() {
		switch va.Get("voiceActivityType").String() {
		case "ACTIVITY_START":
			add(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerSpeechStarted})
		case "ACTIVITY_END":
			add(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerSpeechStopped})
		}
	}
	if sc := doc.Get("serverContent"); sc.Exists() {
		if it := sc.Get("inputTranscription.text"); it.Exists() {
			add(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerInputTranscriptDelta, Delta: it.String()})
		} else if iit := sc.Get("interimInputTranscription.text"); iit.Exists() {
			add(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerInputTranscriptDelta, Delta: iit.String()})
		}
		for _, part := range sc.Get("modelTurn.parts").Array() {
			if text := part.Get("text"); text.Exists() && !part.Get("thought").Bool() {
				add(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerTextDelta, Delta: text.String()})
			}
			if blob := part.Get("inlineData"); blob.Exists() {
				data, err := base64.StdEncoding.DecodeString(blob.Get("data").String())
				if err != nil {
					return nil, fmt.Errorf("%w: inlineData is not base64: %v", realtime.ErrMalformedFrame, err)
				}
				add(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerAudioDelta, Audio: data, AudioFormat: audioFormatOf(blob.Get("mimeType").String(), defaultOutput)})
			}
		}
		if ot := sc.Get("outputTranscription.text"); ot.Exists() {
			add(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerOutputTranscriptDelta, Delta: ot.String()})
		}
		if sc.Get("interrupted").Bool() {
			add(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerInterrupted})
		}
		if sc.Get("generationComplete").Bool() {
			add(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerAudioDone})
		}
		if sc.Get("turnComplete").Bool() {
			add(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerResponseDone, Status: canonical.RealtimeResponseCompleted})
		}
	}
	if tc := doc.Get("toolCall"); tc.Exists() {
		ev := canonical.RealtimeServerEvent{Type: canonical.RealtimeServerToolCall}
		for _, call := range tc.Get("functionCalls").Array() {
			ev.ToolCalls = append(ev.ToolCalls, canonical.ToolCall{ID: call.Get("id").String(), Name: call.Get("name").String(), Arguments: argsJSON(call.Get("args"))})
		}
		add(ev)
	}
	if cancel := doc.Get("toolCallCancellation"); cancel.Exists() {
		ev := canonical.RealtimeServerEvent{Type: canonical.RealtimeServerToolCallCancel}
		for _, id := range cancel.Get("ids").Array() {
			ev.CancelledCallIDs = append(ev.CancelledCallIDs, id.String())
		}
		add(ev)
	}
	if ga := doc.Get("goAway"); ga.Exists() {
		add(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerGoAway, TimeLeftMillis: durationMillis(ga.Get("timeLeft").String())})
	}
	if ru := doc.Get("sessionResumptionUpdate"); ru.Exists() {
		add(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerResumptionHandle, Handle: ru.Get("newHandle").String(), Resumable: ru.Get("resumable").Bool()})
	}
	if um := doc.Get("usageMetadata"); um.Exists() {
		add(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerUsageSnapshot, HasUsage: true, Usage: decodeUsageMetadata(um)})
	}
	if len(events) == 0 {
		add(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerUnknown})
	}
	return events, nil
}

func decodeUsageMetadata(um gjson.Result) canonical.Usage {
	modality := func(path, name string) int64 {
		var n int64
		for _, d := range um.Get(path).Array() {
			if strings.EqualFold(d.Get("modality").String(), name) {
				n += d.Get("tokenCount").Int()
			}
		}
		return n
	}
	output := um.Get("responseTokenCount").Int()
	if !um.Get("responseTokenCount").Exists() {
		output = um.Get("candidatesTokenCount").Int()
	}
	responseDetails := "responseTokensDetails"
	if !um.Get(responseDetails).Exists() {
		responseDetails = "candidatesTokensDetails"
	}
	u := canonical.Usage{
		InputTokens:          um.Get("promptTokenCount").Int() + um.Get("toolUsePromptTokenCount").Int(),
		OutputTokens:         output + um.Get("thoughtsTokenCount").Int(),
		ReasoningTokens:      um.Get("thoughtsTokenCount").Int(),
		CachedInputTokens:    um.Get("cachedContentTokenCount").Int(),
		InputAudioTokens:     modality("promptTokensDetails", "AUDIO") + modality("toolUsePromptTokensDetails", "AUDIO"),
		ImageInputTokens:     modality("promptTokensDetails", "IMAGE") + modality("toolUsePromptTokensDetails", "IMAGE"),
		VideoInputTokens:     modality("promptTokensDetails", "VIDEO") + modality("toolUsePromptTokensDetails", "VIDEO"),
		AudioCacheReadTokens: modality("cacheTokensDetails", "AUDIO"),
		ImageCacheReadTokens: modality("cacheTokensDetails", "IMAGE"),
		OutputAudioTokens:    modality(responseDetails, "AUDIO"),
		ImageOutputTokens:    modality(responseDetails, "IMAGE"),
	}
	u.TotalTokens = u.InputTokens + u.OutputTokens
	u.CacheReadTokens = u.CachedInputTokens
	return u
}

func durationMillis(s string) int64 {
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0
	}
	return d.Milliseconds()
}

// EncodeServer encodes server into wire format.
func (c *Codec) EncodeServer(ev canonical.RealtimeServerEvent) ([]realtime.Frame, error) {
	var msg any
	switch ev.Type {
	case canonical.RealtimeServerSessionReady:
		msg = map[string]any{"setupComplete": map[string]any{}}
	case canonical.RealtimeServerAudioDelta:
		format := ev.AudioFormat
		if format.IsZero() {
			format = defaultOutput
		}
		msg = map[string]any{"serverContent": map[string]any{"modelTurn": wireContent{Parts: []wirePart{{InlineData: &wireBlob{MimeType: audioMIME(format), Data: base64.StdEncoding.EncodeToString(ev.Audio)}}}}}}
	case canonical.RealtimeServerTextDelta:
		msg = map[string]any{"serverContent": map[string]any{"modelTurn": wireContent{Parts: []wirePart{{Text: ev.Delta}}}}}
	case canonical.RealtimeServerOutputTranscriptDelta:
		msg = map[string]any{"serverContent": map[string]any{"outputTranscription": map[string]string{"text": ev.Delta}}}
	case canonical.RealtimeServerInputTranscriptDelta:
		msg = map[string]any{"serverContent": map[string]any{"inputTranscription": map[string]string{"text": ev.Delta}}}
	case canonical.RealtimeServerInterrupted:
		msg = map[string]any{"serverContent": map[string]any{"interrupted": true}}
	case canonical.RealtimeServerAudioDone:
		msg = map[string]any{"serverContent": map[string]any{"generationComplete": true}}
	case canonical.RealtimeServerResponseDone:
		content := map[string]any{"turnComplete": true}
		if ev.Status != "" && ev.Status != canonical.RealtimeResponseCompleted {

			content = map[string]any{"interrupted": true}
		}
		msg = map[string]any{"serverContent": content}
	case canonical.RealtimeServerToolCall:
		calls := make([]wireFunctionCall, 0, len(ev.ToolCalls))
		for _, call := range ev.ToolCalls {
			calls = append(calls, wireFunctionCall{ID: call.ID, Name: call.Name, Args: responseObject(call.Arguments)})
		}
		msg = map[string]any{"toolCall": map[string]any{"functionCalls": calls}}
	case canonical.RealtimeServerToolCallCancel:
		msg = map[string]any{"toolCallCancellation": map[string]any{"ids": ev.CancelledCallIDs}}
	case canonical.RealtimeServerGoAway:
		msg = map[string]any{"goAway": map[string]any{"timeLeft": formatDuration(ev.TimeLeftMillis)}}
	case canonical.RealtimeServerResumptionHandle:
		msg = map[string]any{"sessionResumptionUpdate": map[string]any{"newHandle": ev.Handle, "resumable": ev.Resumable}}
	case canonical.RealtimeServerUsageSnapshot:
		msg = map[string]any{"usageMetadata": encodeUsageMetadata(ev.Usage)}
	default:
		return nil, realtime.ErrUnrepresentable
	}
	return []realtime.Frame{realtime.Text(mustJSON(msg))}, nil
}

func encodeUsageMetadata(u canonical.Usage) map[string]any {
	out := map[string]any{
		"promptTokenCount":   u.InputTokens,
		"responseTokenCount": u.OutputTokens - u.ReasoningTokens,
		"totalTokenCount":    u.InputTokens + u.OutputTokens,
	}
	if u.ReasoningTokens > 0 {
		out["thoughtsTokenCount"] = u.ReasoningTokens
	}
	cached := u.CachedInputTokens
	if cached == 0 {
		cached = u.CacheReadTokens
	}
	if cached > 0 {
		out["cachedContentTokenCount"] = cached
	}
	details := func(pairs ...any) []map[string]any {
		var list []map[string]any
		for i := 0; i+1 < len(pairs); i += 2 {
			if n := pairs[i+1].(int64); n > 0 {
				list = append(list, map[string]any{"modality": pairs[i], "tokenCount": n})
			}
		}
		return list
	}
	textIn := u.InputTokens - u.InputAudioTokens - u.ImageInputTokens - u.VideoInputTokens
	if d := details("TEXT", max(textIn, 0), "AUDIO", u.InputAudioTokens, "IMAGE", u.ImageInputTokens, "VIDEO", u.VideoInputTokens); d != nil {
		out["promptTokensDetails"] = d
	}
	textOut := u.OutputTokens - u.ReasoningTokens - u.OutputAudioTokens
	if d := details("TEXT", max(textOut, 0), "AUDIO", u.OutputAudioTokens); d != nil {
		out["responseTokensDetails"] = d
	}

	textCached := cached - u.AudioCacheReadTokens - u.ImageCacheReadTokens
	if d := details("TEXT", max(textCached, 0), "AUDIO", u.AudioCacheReadTokens, "IMAGE", u.ImageCacheReadTokens); d != nil {
		out["cacheTokensDetails"] = d
	}
	return out
}

func formatDuration(ms int64) string {
	return strconv.FormatFloat(float64(ms)/1000, 'f', -1, 64) + "s"
}

func mustJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {

		panic(err)
	}
	return raw
}
