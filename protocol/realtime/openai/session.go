package openai

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

type wireSession struct {
	Type             string            `json:"type,omitempty"`
	ID               string            `json:"id,omitempty"`
	Object           string            `json:"object,omitempty"`
	Model            string            `json:"model,omitempty"`
	Instructions     string            `json:"instructions,omitempty"`
	OutputModalities []string          `json:"output_modalities,omitempty"`
	Audio            *wireAudio        `json:"audio,omitempty"`
	Tools            []json.RawMessage `json:"tools,omitempty"`
	ToolChoice       json.RawMessage   `json:"tool_choice,omitempty"`
	MaxOutputTokens  json.RawMessage   `json:"max_output_tokens,omitempty"`

	MaxTokens json.RawMessage `json:"max_tokens,omitempty"`

	Modalities              []string           `json:"modalities,omitempty"`
	Voice                   string             `json:"voice,omitempty"`
	InputAudioFormat        json.RawMessage    `json:"input_audio_format,omitempty"`
	OutputAudioFormat       json.RawMessage    `json:"output_audio_format,omitempty"`
	InputAudioTranscription *wireTranscription `json:"input_audio_transcription,omitempty"`
	TurnDetection           *wireTurnDetection `json:"turn_detection,omitempty"`
	Temperature             *float64           `json:"temperature,omitempty"`
	MaxResponseOutputTokens json.RawMessage    `json:"max_response_output_tokens,omitempty"`

	SampleRate int `json:"sample_rate,omitempty"`
}

type wireAudio struct {
	Input  *wireAudioInput  `json:"input,omitempty"`
	Output *wireAudioOutput `json:"output,omitempty"`
}

type wireAudioInput struct {
	Format        *wireAudioFormat   `json:"format,omitempty"`
	Transcription *wireTranscription `json:"transcription,omitempty"`
	TurnDetection *wireTurnDetection `json:"turn_detection,omitempty"`
}

type wireAudioOutput struct {
	Format *wireAudioFormat `json:"format,omitempty"`
	Voice  string           `json:"voice,omitempty"`
}

type wireAudioFormat struct {
	Type       string `json:"type"`
	Rate       int    `json:"rate,omitempty"`
	SampleRate int    `json:"sample_rate,omitempty"`
}

type wireTranscription struct {
	Model        string `json:"model,omitempty"`
	Language     string `json:"language,omitempty"`
	LanguageHint string `json:"language_hint,omitempty"`
	Prompt       string `json:"prompt,omitempty"`
}

type wireTurnDetection struct {
	Type              string   `json:"type"`
	Threshold         *float64 `json:"threshold,omitempty"`
	PrefixPaddingMs   *int64   `json:"prefix_padding_ms,omitempty"`
	SilenceDurationMs *int64   `json:"silence_duration_ms,omitempty"`
	CreateResponse    *bool    `json:"create_response,omitempty"`
	InterruptResponse *bool    `json:"interrupt_response,omitempty"`
}

type wireTool struct {
	Type        string         `json:"type"`
	Name        string         `json:"name,omitempty"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
	Function    *wireFunction  `json:"function,omitempty"`
}

type wireFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

const toolTypeFunction = "function"

func decodeTool(raw json.RawMessage) (canonical.Tool, error) {
	var w wireTool
	if err := json.Unmarshal(raw, &w); err != nil {
		return canonical.Tool{}, fmt.Errorf("decode realtime tool: %w", err)
	}
	if w.Type == "" || w.Type == toolTypeFunction {
		tool := canonical.Tool{Type: toolTypeFunction, Name: w.Name, Description: w.Description, Parameters: w.Parameters}
		if w.Function != nil {
			tool.Name, tool.Description, tool.Parameters = w.Function.Name, w.Function.Description, w.Function.Parameters
		}
		return tool, nil
	}
	var config map[string]any
	if err := json.Unmarshal(raw, &config); err != nil {
		return canonical.Tool{}, fmt.Errorf("decode realtime tool: %w", err)
	}
	delete(config, "type")
	name, _ := config["name"].(string)
	if label, ok := config["server_label"].(string); ok && name == "" {
		name = label
	}
	return canonical.Tool{Type: w.Type, Name: name, Config: config}, nil
}

func encodeTool(tool canonical.Tool, d dialect) any {
	toolType := tool.Type
	if toolType == "" {
		toolType = toolTypeFunction
	}
	if toolType != toolTypeFunction {
		out := map[string]any{"type": toolType}
		for k, v := range tool.Config {
			out[k] = v
		}
		return out
	}
	if d.name == DialectDashScope {
		return wireTool{Type: toolTypeFunction, Function: &wireFunction{Name: tool.Name, Description: tool.Description, Parameters: tool.Parameters}}
	}
	return wireTool{Type: toolTypeFunction, Name: tool.Name, Description: tool.Description, Parameters: tool.Parameters}
}

const (
	rate24k = 24000
	rate16k = 16000
	rate8k  = 8000
)

func decodeSession(raw json.RawMessage, d dialect) (canonical.RealtimeSessionConfig, error) {
	var s wireSession
	if err := json.Unmarshal(raw, &s); err != nil {
		return canonical.RealtimeSessionConfig{}, fmt.Errorf("decode realtime session: %w", err)
	}
	cfg := canonical.RealtimeSessionConfig{
		Model:        s.Model,
		Instructions: s.Instructions,
		Voice:        s.Voice,
		Temperature:  s.Temperature,
	}

	switch s.Type {
	case "transcription":
		cfg.SessionKind = canonical.RealtimeSessionTranscription
	case "realtime":
		cfg.SessionKind = canonical.RealtimeSessionConversation
	}
	cfg.OutputModalities = s.OutputModalities
	if len(cfg.OutputModalities) == 0 {
		cfg.OutputModalities = s.Modalities
	}
	cfg.InputAudioFormat = d.defaultInput
	cfg.OutputAudioFormat = d.defaultOutput
	if f, ok := decodeBetaAudioFormat(s.InputAudioFormat, d.defaultInput); ok {
		cfg.InputAudioFormat = f
	}
	if s.SampleRate > 0 {
		cfg.InputAudioFormat.SampleRate = s.SampleRate
	}
	if f, ok := decodeBetaAudioFormat(s.OutputAudioFormat, d.defaultOutput); ok {
		cfg.OutputAudioFormat = f
	}
	turn := s.TurnDetection
	transcription := s.InputAudioTranscription
	if s.Audio != nil {
		if in := s.Audio.Input; in != nil {
			if in.Format != nil {
				cfg.InputAudioFormat = decodeGAAudioFormat(*in.Format, d.defaultInput)
			}
			if in.Transcription != nil {
				transcription = in.Transcription
			}
			if in.TurnDetection != nil {
				turn = in.TurnDetection
			}
		}
		if out := s.Audio.Output; out != nil {
			if out.Format != nil {
				cfg.OutputAudioFormat = decodeGAAudioFormat(*out.Format, d.defaultOutput)
			}
			if out.Voice != "" {
				cfg.Voice = out.Voice
			}
		}
	}
	if transcription != nil {
		language := transcription.Language
		if language == "" {
			language = transcription.LanguageHint
		}
		cfg.InputTranscription = &canonical.RealtimeTranscription{Model: transcription.Model, Language: language, Prompt: transcription.Prompt}
	}
	if turn != nil {
		cfg.TurnDetection = decodeTurnDetection(turn)
	} else if turnDetectionDisabled(raw) {
		cfg.TurnDetection = &canonical.RealtimeTurnDetection{Mode: canonical.RealtimeTurnNone}
	}
	for _, raw := range s.Tools {
		tool, err := decodeTool(raw)
		if err != nil {
			return canonical.RealtimeSessionConfig{}, err
		}
		cfg.Tools = append(cfg.Tools, tool)
	}
	if len(s.ToolChoice) > 0 {
		cfg.ToolChoice = decodeToolChoice(s.ToolChoice)
	}
	limit := s.MaxOutputTokens
	if len(limit) == 0 {
		limit = s.MaxResponseOutputTokens
	}
	if len(limit) == 0 {
		limit = s.MaxTokens
	}
	var n int64
	if len(limit) > 0 && json.Unmarshal(limit, &n) == nil {
		cfg.MaxOutputTokens = n
	}
	cfg.Extras = sessionExtras(raw)
	return cfg, nil
}

var knownSessionKeys = map[string]bool{
	"type": true, "id": true, "object": true, "model": true, "instructions": true, "output_modalities": true, "audio": true,
	"tools": true, "tool_choice": true, "max_output_tokens": true, "modalities": true, "voice": true,
	"input_audio_format": true, "output_audio_format": true, "input_audio_transcription": true,
	"turn_detection": true, "temperature": true, "max_response_output_tokens": true, "sample_rate": true, "max_tokens": true,
}

func sessionExtras(raw json.RawMessage) canonical.Extras {
	var all map[string]json.RawMessage
	if json.Unmarshal(raw, &all) != nil {
		return nil
	}
	var extras canonical.Extras
	for key, value := range all {
		if knownSessionKeys[key] {
			continue
		}
		if extras == nil {
			extras = canonical.Extras{}
		}
		extras[key] = value
	}
	return extras
}

func turnDetectionDisabled(raw json.RawMessage) bool {
	for _, path := range []string{"turn_detection", "audio.input.turn_detection"} {
		if v := gjson.GetBytes(raw, path); v.Exists() && v.Type == gjson.Null {
			return true
		}
	}
	return false
}

func decodeTurnDetection(t *wireTurnDetection) *canonical.RealtimeTurnDetection {
	out := &canonical.RealtimeTurnDetection{
		Mode:              canonical.RealtimeTurnDetectionMode(t.Type),
		CreateResponse:    t.CreateResponse,
		InterruptResponse: t.InterruptResponse,
	}
	if t.Type == "" {
		out.Mode = canonical.RealtimeTurnServerVAD
	}
	if t.Threshold != nil {
		out.Threshold = *t.Threshold
	}
	if t.PrefixPaddingMs != nil {
		out.PrefixPaddingMillis = *t.PrefixPaddingMs
	}
	if t.SilenceDurationMs != nil {
		out.SilenceMillis = *t.SilenceDurationMs
	}
	return out
}

func encodeTurnDetection(t *canonical.RealtimeTurnDetection) *wireTurnDetection {

	if t == nil || t.Mode == canonical.RealtimeTurnNone {
		return nil
	}
	out := &wireTurnDetection{Type: string(t.Mode), CreateResponse: t.CreateResponse, InterruptResponse: t.InterruptResponse}
	if t.Threshold > 0 {
		v := t.Threshold
		out.Threshold = &v
	}
	if t.PrefixPaddingMillis > 0 {
		v := t.PrefixPaddingMillis
		out.PrefixPaddingMs = &v
	}
	if t.SilenceMillis > 0 {
		v := t.SilenceMillis
		out.SilenceDurationMs = &v
	}
	return out
}

func decodeToolChoice(raw json.RawMessage) *canonical.ToolChoice {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return &canonical.ToolChoice{Type: s}
	}
	var obj struct {
		Type string `json:"type"`
		Name string `json:"name"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Name != "" {
		return &canonical.ToolChoice{Type: "tool", Name: obj.Name}
	}
	return nil
}

func encodeToolChoice(c *canonical.ToolChoice) json.RawMessage {
	if c == nil {
		return nil
	}
	if c.Type == "tool" && c.Name != "" {
		raw, err := json.Marshal(map[string]string{"type": "function", "name": c.Name})
		if err != nil {
			panic(err)
		}
		return raw
	}
	choice := c.Type
	if choice == "any" {
		choice = "required"
	}
	raw, err := json.Marshal(choice)
	if err != nil {
		panic(err)
	}
	return raw
}

func decodeGAAudioFormat(f wireAudioFormat, fallback canonical.RealtimeAudioFormat) canonical.RealtimeAudioFormat {
	rate := f.Rate
	if rate == 0 {
		rate = f.SampleRate
	}
	switch f.Type {
	case "audio/pcmu":
		return canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioG711ULaw, SampleRate: rate8k, Channels: 1}
	case "audio/pcma":
		return canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioG711ALaw, SampleRate: rate8k, Channels: 1}
	case "audio/opus", "opus":

		if rate == 0 {
			rate = rate24k
		}
		return canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioOpus, SampleRate: rate, Channels: 1}
	}
	if rate == 0 {
		rate = fallback.SampleRate
	}
	if rate == 0 {
		rate = rate24k
	}
	return canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: rate, Channels: 1}
}

var xaiPCMRates = map[int]bool{8000: true, 11025: true, 16000: true, 22050: true, 24000: true, 32000: true, 44100: true, 48000: true}

func encodeGAAudioFormat(f canonical.RealtimeAudioFormat, d dialect) *wireAudioFormat {
	switch f.Encoding {
	case canonical.RealtimeAudioG711ULaw:
		return &wireAudioFormat{Type: "audio/pcmu"}
	case canonical.RealtimeAudioG711ALaw:
		return &wireAudioFormat{Type: "audio/pcma"}
	case canonical.RealtimeAudioPCM16:
		rate := rate24k
		if d.name == DialectXAI && xaiPCMRates[f.SampleRate] {
			rate = f.SampleRate
		}
		return &wireAudioFormat{Type: "audio/pcm", Rate: rate}
	case canonical.RealtimeAudioOpus:
		if d.name == DialectXAI {
			return &wireAudioFormat{Type: "audio/opus"}
		}
	}
	return nil
}

func decodeBetaAudioFormat(raw json.RawMessage, fallback canonical.RealtimeAudioFormat) (canonical.RealtimeAudioFormat, bool) {
	if len(raw) == 0 {
		return canonical.RealtimeAudioFormat{}, false
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		var obj wireAudioFormat
		if json.Unmarshal(raw, &obj) != nil {
			return canonical.RealtimeAudioFormat{}, false
		}
		return decodeGAAudioFormat(obj, fallback), true
	}
	switch strings.ToLower(s) {
	case "opus":

		return canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioOpus, SampleRate: fallback.SampleRate, Channels: 1}, true
	case "g711_ulaw":
		return canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioG711ULaw, SampleRate: rate8k, Channels: 1}, true
	case "g711_alaw":
		return canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioG711ALaw, SampleRate: rate8k, Channels: 1}, true
	case "pcm24":
		return canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: rate24k, Channels: 1}, true
	case "pcm16", "pcm":
		rate := fallback.SampleRate
		if rate == 0 {
			rate = rate24k
		}
		return canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: rate, Channels: 1}, true
	}
	return canonical.RealtimeAudioFormat{}, false
}

func encodeDashScopeAudioFormat(f canonical.RealtimeAudioFormat) string {
	switch f.Encoding {
	case canonical.RealtimeAudioPCM16:
		return "pcm16"
	case canonical.RealtimeAudioOpus:
		return "opus"
	}
	return ""
}

func encodeSession(cfg canonical.RealtimeSessionConfig, d dialect) json.RawMessage {
	if cfg.SessionKind == canonical.RealtimeSessionTranscription && d.name != DialectXAI {
		return encodeTranscriptionSession(cfg, d)
	}

	xai := d.name == DialectXAI
	s := wireSession{Model: cfg.Model, Instructions: cfg.Instructions}
	if d.gaSession && !xai {
		s.Type = "realtime"
	}
	for _, tool := range cfg.Tools {
		s.Tools = append(s.Tools, mustJSON(encodeTool(tool, d)))
	}
	if !xai {
		s.ToolChoice = encodeToolChoice(cfg.ToolChoice)
	}
	var transcription *wireTranscription
	if cfg.InputTranscription != nil {
		transcription = &wireTranscription{Model: cfg.InputTranscription.Model, Language: cfg.InputTranscription.Language, Prompt: cfg.InputTranscription.Prompt}
		if xai {
			transcription = nil
			if cfg.InputTranscription.Language != "" {
				transcription = &wireTranscription{LanguageHint: cfg.InputTranscription.Language}
			}
		}
	}
	if d.gaSession {
		turn := encodeTurnDetection(cfg.TurnDetection)
		if xai && turn != nil {
			turn = &wireTurnDetection{Type: string(canonical.RealtimeTurnServerVAD)}
		}
		in := &wireAudioInput{Format: encodeGAAudioFormat(cfg.InputAudioFormat, d), Transcription: transcription, TurnDetection: turn}
		out := &wireAudioOutput{Format: encodeGAAudioFormat(cfg.OutputAudioFormat, d), Voice: cfg.Voice}
		if d.topLevelVoice {

			s.Voice, out.Voice = cfg.Voice, ""
			s.TurnDetection, in.TurnDetection = in.TurnDetection, nil
		}
		s.Audio = &wireAudio{Input: in, Output: out}
		if !xai {
			s.OutputModalities = gaOutputModalities(cfg.OutputModalities)
			if cfg.MaxOutputTokens > 0 {
				s.MaxOutputTokens = mustJSON(cfg.MaxOutputTokens)
			}
		}
	} else {
		s.Modalities = cfg.OutputModalities
		s.Voice = cfg.Voice
		s.InputAudioTranscription = transcription
		s.TurnDetection = encodeTurnDetection(cfg.TurnDetection)

		s.Temperature = cfg.Temperature
		if f := encodeDashScopeAudioFormat(cfg.InputAudioFormat); f != "" {
			s.InputAudioFormat = mustJSON(f)
		}
		if rate := cfg.InputAudioFormat.SampleRate; rate > 0 && rate != d.defaultInput.SampleRate {
			s.SampleRate = rate
		}
		if f := encodeDashScopeAudioFormat(cfg.OutputAudioFormat); f != "" {
			s.OutputAudioFormat = mustJSON(f)
		}
		if cfg.MaxOutputTokens > 0 {
			s.MaxTokens = mustJSON(cfg.MaxOutputTokens)
		}
	}
	raw := mustJSON(s)
	if cfg.TurnDetection != nil && cfg.TurnDetection.Mode == canonical.RealtimeTurnNone {

		path := "turn_detection"
		if d.gaSession && !d.topLevelVoice {
			path = "audio.input.turn_detection"
		}
		patched, err := sjson.SetRawBytes(raw, path, []byte("null"))
		if err != nil {

			panic(err)
		}
		raw = patched
	}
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

func gaOutputModalities(modalities []string) []string {
	hasText := false
	for _, m := range modalities {
		if strings.EqualFold(m, "audio") {
			return []string{"audio"}
		}
		if strings.EqualFold(m, "text") {
			hasText = true
		}
	}
	if hasText {
		return []string{"text"}
	}
	return nil
}

func mustJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {

		panic(err)
	}
	return raw
}
