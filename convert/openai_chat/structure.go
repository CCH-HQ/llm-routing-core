// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package openaichat provides openaichat primitives.
package openaichat

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath = "pkg/convert/openai_chat."

	namespace = "openai"
)

type chatMessage struct {
	Role             string          `json:"role"`
	Content          json.RawMessage `json:"content,omitempty"`
	Name             string          `json:"name,omitempty"`
	ToolCalls        []chatToolCall  `json:"tool_calls,omitempty"`
	ToolCallID       string          `json:"tool_call_id,omitempty"`
	ReasoningContent *string         `json:"reasoning_content,omitempty"`
	Reasoning        *string         `json:"reasoning,omitempty"`
	ReasoningDetails json.RawMessage `json:"reasoning_details,omitempty"`
	Audio            json.RawMessage `json:"audio,omitempty"`
}

type chatAudioRef struct {
	ID string `json:"id"`
}

type chatOutMessage struct {
	Role             string          `json:"role"`
	Content          any             `json:"content,omitempty"`
	Name             string          `json:"name,omitempty"`
	ToolCalls        []chatToolCall  `json:"tool_calls,omitempty"`
	ToolCallID       string          `json:"tool_call_id,omitempty"`
	ReasoningContent *string         `json:"reasoning_content,omitempty"`
	Reasoning        *string         `json:"reasoning,omitempty"`
	ReasoningDetails json.RawMessage `json:"reasoning_details,omitempty"`
	Audio            *chatAudioRef   `json:"audio,omitempty"`
}

var jsonNull = json.RawMessage("null")

type chatToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function chatToolFunction `json:"function"`
}

type chatToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type chatContentPart struct {
	Type       string                 `json:"type"`
	Text       *string                `json:"text,omitempty"`
	ImageURL   *chatImageURL          `json:"image_url,omitempty"`
	InputAudio *chatInputAudio        `json:"input_audio,omitempty"`
	File       *chatFile              `json:"file,omitempty"`
	FileURL    *chatPerplexityFileURL `json:"file_url,omitempty"`
	FileName   string                 `json:"file_name,omitempty"`
}

type chatPerplexityFileURL struct {
	URL string `json:"url"`
}

type chatImageURL struct {
	URL    string          `json:"url"`
	Detail json.RawMessage `json:"detail,omitempty"`
}

type chatInputAudio struct {
	Data   string `json:"data"`
	Format string `json:"format"`
}

type chatFile struct {
	FileID   string `json:"file_id,omitempty"`
	Filename string `json:"filename,omitempty"`
	FileData string `json:"file_data,omitempty"`
	URL      string `json:"url,omitempty"`
}

func canonicalPrompt(x *structure.Exchange) ([]composite.Message, error) {
	prompt, _, err := x.Canonical.Prompt()
	return prompt, err
}

func option(x *structure.Exchange, key string) gjson.Result {
	return x.Canonical.Get("providerOptions." + namespace + "." + key)
}

func isReasoningModel(x *structure.Exchange) (bool, error) {
	if v := option(x, "forceReasoning"); v.Exists() && v.Type != gjson.Null {
		return v.Bool(), nil
	}
	return structure.ModelHasTrait("openai.reasoning", x.Call.Model)
}

// ConvertPrompt handles convert prompt.
func ConvertPrompt(x *structure.Exchange) error {
	prompt, err := canonicalPrompt(x)
	if err != nil {
		return err
	}
	blankReasoning := requiresAssistantReasoningContent(x)
	reasoner := isDeepSeekReasonerModel(x.Call.Model)
	lastUserIdx := -1
	if reasoner {
		for i := range prompt {
			if prompt[i].Role == v4.LanguageModelMessageRoleUser {
				lastUserIdx = i
			}
		}
	}
	limits := limitsFor(x.Call.Endpoint)
	xai := strings.HasPrefix(x.Call.Endpoint, "xai.")
	mode := option(x, "systemMessageMode").String()
	if mode == "" {
		reasoning, err := isReasoningModel(x)
		if err != nil {
			return err
		}
		mode = "system"
		if reasoning {
			mode = "developer"
		}
	}
	if mode == "developer" && !limits.allowsDeveloperRole(x.Call.Model) {
		mode = "system"
		x.AuditTransformed("$.messages[].role", "mapped developer role to system for "+x.Call.Endpoint)
	}
	messages := make([]chatOutMessage, 0, len(prompt))
	for i, m := range prompt {
		switch m.Role {
		case v4.LanguageModelMessageRoleSystem:
			switch mode {
			case "remove":
				x.Warn(structure.Warning{Type: "other", Message: "system messages are removed for this model"})
			case "system", "developer":
				messages = append(messages, chatOutMessage{Role: mode, Content: m.System})
			default:
				return fmt.Errorf("unsupported system message mode %q", mode)
			}
		case v4.LanguageModelMessageRoleUser:
			msg, err := encodeUserMessage(m.User, x, limits)
			if err != nil {
				return err
			}
			messages = append(messages, msg)
		case v4.LanguageModelMessageRoleAssistant:
			omitReasoning := reasoner && i < lastUserIdx
			needBlank := blankReasoning || (reasoner && i > lastUserIdx)
			messages = append(messages, encodeAssistantMessage(m.Assistant, needBlank, omitReasoning, xai, limits))
		case v4.LanguageModelMessageRoleTool:
			for _, p := range m.Tool {
				if p.Type == v4.LanguageModelMessageToolContentTypeToolApprovalResponse {
					continue
				}
				content, err := toolResultText(p.Output)
				if err != nil {
					return err
				}
				messages = append(messages, chatOutMessage{Role: "tool", ToolCallID: structure.Deref(p.ToolCallID), Content: content})
			}
		default:
			return fmt.Errorf("unsupported role %q", m.Role)
		}
	}
	if limits != nil && limits.strictAlternatingRoles {
		messages = normalizePerplexityMessages(x, messages)
	}

	raw, err := structure.MarshalPrompt(messages, x.Canonical.PromptBytes())
	if err != nil {
		return err
	}
	return x.Wire.SetRaw("messages", raw)
}

func mustString(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

func encodeUserMessage(parts []composite.UserPart, x *structure.Exchange, limits *chatEndpointLimits) (chatOutMessage, error) {
	if len(parts) == 1 && parts[0].Type == v4.LanguageModelMessageUserContentTypeText {
		return chatOutMessage{Role: "user", Content: structure.Deref(parts[0].Text)}, nil
	}
	out := make([]chatContentPart, 0, len(parts))
	for i, p := range parts {
		switch p.Type {
		case v4.LanguageModelMessageUserContentTypeText:
			out = append(out, chatContentPart{Type: "text", Text: p.Text})
		case v4.LanguageModelMessageUserContentTypeFile:
			part, err := encodeUserFile(p, i, x, limits)
			if err != nil {
				return chatOutMessage{}, err
			}
			out = append(out, part)
		default:
			return chatOutMessage{}, fmt.Errorf("unsupported user part %q", p.Type)
		}
	}
	return chatOutMessage{Role: "user", Content: out}, nil
}

func encodeUserFile(p composite.UserPart, index int, x *structure.Exchange, limits *chatEndpointLimits) (chatContentPart, error) {
	if p.Data == nil {
		return chatContentPart{}, fmt.Errorf("file part without data")
	}
	mediaType := structure.Deref(p.MediaType)
	switch p.Data.Type {
	case v4.SharedFileDataTypeReference:
		if limits != nil && limits.noFilePart {
			return chatContentPart{}, &structure.UnsupportedError{Field: "file", Reason: "file_id references are not supported on " + x.Call.Endpoint}
		}
		return chatContentPart{Type: "file", File: &chatFile{FileID: p.Data.Reference[namespace]}}, nil
	case v4.SharedFileDataTypeText:
		return chatContentPart{}, &structure.UnsupportedError{Field: "file", Reason: "text file parts are not supported"}
	}
	switch structure.TopLevelMediaType(mediaType) {
	case "image":
		url := structure.Deref(p.Data.URL)
		if p.Data.Type == v4.SharedFileDataTypeData {
			url = structure.DataURL(mediaType, p.Data.Data)
		} else if endpointRejectsImageURL(x.Call.Endpoint) && hasHTTPImageURLScheme(url) {
			return chatContentPart{}, &structure.UnsupportedError{Field: "image_url", Reason: "external HTTP(S) image URLs are not supported on " + x.Call.Endpoint + "; use a base64 data URI"}
		}
		img := &chatImageURL{URL: url}
		if d := structure.ProviderOption(p.ProviderOptions, "imageDetail", namespace); d.Exists() {
			img.Detail = json.RawMessage(d.Raw)
		}
		return chatContentPart{Type: "image_url", ImageURL: img}, nil
	case "audio":
		if limits != nil && limits.noInputAudio {
			return chatContentPart{}, &structure.UnsupportedError{Field: "input_audio", Reason: "input_audio content parts are not supported on " + x.Call.Endpoint}
		}
		if p.Data.Type == v4.SharedFileDataTypeURL {
			return chatContentPart{}, &structure.UnsupportedError{Field: "file", Reason: "audio file parts with URLs are not supported"}
		}
		switch mediaType {
		case "audio/wav":
			return chatContentPart{Type: "input_audio", InputAudio: &chatInputAudio{Data: p.Data.Data, Format: "wav"}}, nil
		case "audio/mp3", "audio/mpeg":
			if limits != nil && limits.wavInputAudioOnly {
				return chatContentPart{}, &structure.UnsupportedError{Field: "input_audio", Reason: x.Call.Endpoint + " accepts wav input_audio only"}
			}
			return chatContentPart{Type: "input_audio", InputAudio: &chatInputAudio{Data: p.Data.Data, Format: "mp3"}}, nil
		}
		return chatContentPart{}, &structure.UnsupportedError{Field: "file", Reason: "audio content parts with media type " + mediaType}
	}
	if mediaType != "application/pdf" {
		return chatContentPart{}, &structure.UnsupportedError{Field: "file", Reason: "file part media type " + mediaType}
	}
	if limits != nil && limits.perplexityFileURL {
		name := structure.Deref(p.Filename)
		if p.Data.Type == v4.SharedFileDataTypeURL {
			return chatContentPart{Type: "file_url", FileURL: &chatPerplexityFileURL{URL: structure.Deref(p.Data.URL)}, FileName: name}, nil
		}
		return chatContentPart{Type: "file_url", FileURL: &chatPerplexityFileURL{URL: p.Data.Data}, FileName: name}, nil
	}
	if limits != nil && limits.noFilePart {
		return chatContentPart{}, &structure.UnsupportedError{Field: "file", Reason: "PDF file content parts are not supported on " + x.Call.Endpoint}
	}
	if limits != nil && limits.xaiFileRefOnly {
		if p.Data.Type == v4.SharedFileDataTypeURL {
			return chatContentPart{Type: "file", File: &chatFile{URL: structure.Deref(p.Data.URL), Filename: structure.Deref(p.Filename)}}, nil
		}
		return chatContentPart{}, &structure.UnsupportedError{Field: "file", Reason: "inline base64 file_data is not supported on " + x.Call.Endpoint + "; use file_id or file.url"}
	}
	if p.Data.Type == v4.SharedFileDataTypeURL {
		return chatContentPart{}, &structure.UnsupportedError{Field: "file", Reason: "PDF file parts with URLs are not supported"}
	}
	name := structure.Deref(p.Filename)
	if name == "" {
		name = fmt.Sprintf("part-%d.pdf", index)
	}
	return chatContentPart{Type: "file", File: &chatFile{Filename: name, FileData: structure.DataURL("application/pdf", p.Data.Data)}}, nil
}

const audioPartKind = namespace + ".audio"

func encodeAssistantMessage(parts []composite.AssistantPart, blankReasoning, omitReasoning, xai bool, limits *chatEndpointLimits) chatOutMessage {
	var audio *chatAudioRef
	var text strings.Builder
	var calls []chatToolCall
	var reasoning []string
	var reasoningDetails json.RawMessage
	for _, p := range parts {
		switch p.Type {
		case v4.LanguageModelMessageAssistantContentTypeText:
			text.WriteString(structure.Deref(p.Text))
		case v4.LanguageModelMessageAssistantContentTypeReasoning:
			if r := structure.Deref(p.Text); r != "" {
				reasoning = append(reasoning, r)
			}
			if limits != nil && limits.replayReasoningDetails && len(reasoningDetails) == 0 {
				if rd := structure.ProviderOption(p.ProviderOptions, "reasoningDetails", namespace); rd.IsArray() {
					reasoningDetails = json.RawMessage(rd.Raw)
				}
			}
		case v4.LanguageModelMessageAssistantContentTypeCustom:
			if id := structure.ProviderOption(p.ProviderOptions, "audioId", namespace); structure.Deref(p.Kind) == audioPartKind && id.Type == gjson.String {
				audio = &chatAudioRef{ID: id.Str}
			}
		case v4.LanguageModelMessageAssistantContentTypeToolCall:
			if structure.Deref(p.ProviderExecuted) {

				continue
			}

			arguments := structure.SerializeToolInput(p.Input)
			if structure.IsFreeformToolCall(p.ProviderOptions) {
				arguments = string(structure.FreeformToolArguments(p.Input))
			}
			calls = append(calls, chatToolCall{
				ID:       structure.Deref(p.ToolCallID),
				Type:     "function",
				Function: chatToolFunction{Name: structure.Deref(p.ToolName), Arguments: arguments},
			})
		}
	}
	msg := chatOutMessage{Role: "assistant", ToolCalls: calls, Content: text.String(), Audio: audio}
	if audio != nil && text.Len() == 0 {
		msg.Content = nil
	}
	var reasoningStr *string
	if !omitReasoning {
		switch {
		case len(reasoning) > 0:
			reasoningStr = structure.Ptr(strings.Join(reasoning, "\n"))
		case blankReasoning:
			reasoningStr = structure.Ptr(" ")
		}
	}
	if limits != nil && limits.replayReasoningDetails && len(reasoningDetails) > 0 {
		msg.ReasoningDetails = reasoningDetails
	}
	if reasoningStr != nil {
		if limits != nil && limits.assistantReasoningField == "reasoning" {
			msg.Reasoning = reasoningStr
		} else {
			msg.ReasoningContent = reasoningStr
		}
	}
	if len(calls) > 0 && text.Len() == 0 {
		switch {
		case !xai:
			msg.Content = jsonNull
		case reasoningStr == nil:
			msg.Content = nil
		}
	}
	return msg
}

func requiresAssistantReasoningContent(x *structure.Exchange) bool {
	return isDeepSeekV4OrNewerModel(x.Call.Model) && reasoningRequested(x)
}

func isDeepSeekV4OrNewerModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if idx := strings.LastIndexByte(m, '/'); idx >= 0 {
		m = m[idx+1:]
	}
	idx := strings.Index(m, "deepseek-v")
	if idx < 0 {
		return false
	}
	rest := m[idx+len("deepseek-v"):]
	if len(rest) == 0 || rest[0] < '0' || rest[0] > '9' {
		return false
	}
	v := 0
	for i := 0; i < len(rest) && rest[i] >= '0' && rest[i] <= '9'; i++ {
		v = v*10 + int(rest[i]-'0')
	}
	return v >= 4
}

func isDeepSeekReasonerModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if idx := strings.LastIndexByte(m, '/'); idx >= 0 {
		m = m[idx+1:]
	}
	return m == "deepseek-reasoner" || strings.HasPrefix(m, "deepseek-reasoner-") ||
		m == "deepseek-r1" || strings.HasPrefix(m, "deepseek-r1-") || strings.HasPrefix(m, "deepseek-r1:")
}

func reasoningRequested(x *structure.Exchange) bool {
	switch r := x.Canonical.Get("reasoning").String(); r {
	case "", string(v4.LanguageModelCallOptionsReasoningProviderDefault):
	case string(v4.LanguageModelCallOptionsReasoningNone):
		return false
	default:
		return true
	}
	cfg := x.Canonical.Get("ext.ReasoningConfig")
	if !cfg.IsObject() {
		return false
	}
	mode := strings.ToLower(strings.TrimSpace(cfg.Get("mode").String()))
	if mode == "disabled" {
		return false
	}
	if enabled := cfg.Get("enabled"); enabled.Exists() && enabled.Type != gjson.Null {
		return enabled.Bool()
	}
	if mode != "" {
		return true
	}
	for _, key := range []string{"display", "effort", "thinkingLevel", "summary"} {
		if strings.TrimSpace(cfg.Get(key).String()) != "" {
			return true
		}
	}
	return cfg.Get("budgetTokens").Exists() || cfg.Get("includeThoughts").Exists()
}

const (
	toolResultImageOmitted = "[image omitted: OpenAI Chat Completions tool messages carry text only]"
	toolResultFileOmitted  = "[file omitted: OpenAI Chat Completions tool messages carry text only]"
)

func toolResultText(o *v4.LanguageModelToolResultOutput) (string, error) {
	if o == nil {
		return "", fmt.Errorf("tool result without output")
	}
	switch o.Type {
	case v4.LanguageModelToolResultOutputTypeText:
		var s string
		if err := json.Unmarshal(o.Value, &s); err != nil {
			return "", fmt.Errorf("tool result %s value: %w", o.Type, err)
		}
		return s, nil
	case v4.LanguageModelToolResultOutputTypeErrorText, v4.LanguageModelToolResultOutputTypeErrorJSON:
		return structure.ToolErrorText(o.Value)
	case v4.LanguageModelToolResultOutputTypeExecutionDenied:
		if o.Reason != nil {
			return *o.Reason, nil
		}
		return "Tool call execution denied.", nil
	case v4.LanguageModelToolResultOutputTypeContent:
		return contentToolResultText(o)
	case v4.LanguageModelToolResultOutputTypeJSON:
		return string(o.Value), nil
	}
	return "", fmt.Errorf("unsupported tool result output %q", o.Type)
}

func contentToolResultText(o *v4.LanguageModelToolResultOutput) (string, error) {
	items, err := composite.ToolResultContent(o)
	if err != nil {
		return "", err
	}
	pieces := make([]string, 0, len(items))
	for _, it := range items {
		switch {
		case it.Type == v4.LanguageModelToolResultOutputContentValueTypeText:
			pieces = append(pieces, structure.Deref(it.Text))
		case it.Type == v4.LanguageModelToolResultOutputContentValueTypeFile && structure.TopLevelMediaType(structure.Deref(it.MediaType)) == "image":
			pieces = append(pieces, toolResultImageOmitted)
		case it.Type == v4.LanguageModelToolResultOutputContentValueTypeFile:
			pieces = append(pieces, toolResultFileOmitted)
		default:
			raw, err := structure.MarshalRaw(it)
			if err != nil {
				return "", err
			}
			pieces = append(pieces, string(raw))
		}
	}
	return strings.Join(pieces, "\n"), nil
}

// DecodePrompt decodes prompt from wire format.
func DecodePrompt(x *structure.Exchange) error {
	raw := x.Wire.Get("messages")
	if !raw.IsArray() {
		if raw.Exists() && raw.Type != gjson.Null {
			x.Tolerate("messages", structure.TolerateDropped)
		}
		return x.Canonical.SetRaw("prompt", []byte("[]"))
	}
	toolNames := map[string]string{}
	prompt := make([]composite.Message, 0, len(raw.Array()))
	for i, mv := range raw.Array() {
		path := fmt.Sprintf("messages[%d]", i)
		if !mv.IsObject() {
			x.Tolerate(path, structure.TolerateDropped)
			continue
		}
		m := chatMessageOf(mv)
		switch m.Role {
		case "system", "developer", "user", "assistant", "tool":
		default:
			x.Tolerate(path+".role", structure.TolerateRoleAsUser)
			m.Role = "user"
		}
		switch m.Role {
		case "system", "developer":
			prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleSystem, System: contentText(x, path+".content", m.Content)})
		case "user":
			parts, msgOpts, err := decodeUserContent(x, path+".content", m.Content)
			if err != nil {
				return err
			}
			msg := composite.Message{Role: v4.LanguageModelMessageRoleUser, User: parts}
			if len(msgOpts) > 0 {
				msg.ProviderOptions = msgOpts
			}
			prompt = append(prompt, msg)
		case "assistant":
			parts, err := decodeAssistant(x, i, m, toolNames)
			if err != nil {
				return fmt.Errorf("messages[%d]: %w", i, err)
			}
			prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleAssistant, Assistant: parts})
		case "tool":
			text := contentText(x, path+".content", m.Content)
			value := mustString(text)
			part := composite.ToolPart{LanguageModelMessageToolContent: v4.LanguageModelMessageToolContent{
				Type:       v4.LanguageModelMessageToolContentTypeToolResult,
				ToolCallID: structure.Ptr(m.ToolCallID),
				ToolName:   structure.Ptr(toolNames[m.ToolCallID]),
				Output:     &v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeText, Value: value},
			}}
			if n := len(prompt); n > 0 && prompt[n-1].Role == v4.LanguageModelMessageRoleTool {
				prompt[n-1].Tool = append(prompt[n-1].Tool, part)
				continue
			}
			prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleTool, Tool: []composite.ToolPart{part}})
		}
	}
	return x.Canonical.SetPrompt(prompt)
}

func chatMessageOf(v gjson.Result) chatMessage {
	m := chatMessage{
		Role:       v.Get("role").String(),
		Name:       v.Get("name").String(),
		ToolCallID: v.Get("tool_call_id").String(),
	}
	if c := v.Get("content"); c.Exists() {
		m.Content = json.RawMessage(c.Raw)
	}
	if r := v.Get("reasoning_content"); r.Type == gjson.String {
		m.ReasoningContent = structure.Ptr(r.Str)
	} else if r := v.Get("reasoning"); r.Type == gjson.String {
		m.Reasoning = structure.Ptr(r.Str)
	}
	if rd := v.Get("reasoning_details"); rd.IsArray() {
		m.ReasoningDetails = json.RawMessage(rd.Raw)
	}
	if a := v.Get("audio"); a.IsObject() {
		m.Audio = json.RawMessage(a.Raw)
	}
	for _, tc := range v.Get("tool_calls").Array() {
		args := tc.Get("function.arguments")
		arguments := args.Str
		if args.Exists() && args.Type != gjson.String && args.Type != gjson.Null {
			arguments = args.Raw
		}
		m.ToolCalls = append(m.ToolCalls, chatToolCall{
			ID: tc.Get("id").String(), Type: tc.Get("type").String(),
			Function: chatToolFunction{Name: tc.Get("function.name").String(), Arguments: arguments},
		})
	}
	return m
}

func partText(p gjson.Result) string {
	if t := p.Get("text"); t.Type == gjson.String {
		return t.Str
	}
	return p.Raw
}

func contentText(x *structure.Exchange, path string, raw json.RawMessage) string {
	v := gjson.ParseBytes(raw)
	switch {
	case !v.Exists() || v.Type == gjson.Null:
		return ""
	case v.Type == gjson.String:
		return v.Str
	case v.IsArray():
		var sb strings.Builder
		for j, p := range v.Array() {
			if p.Get("type").String() != "text" {
				x.Tolerate(fmt.Sprintf("%s[%d]", path, j), structure.TolerateAsText)
				sb.WriteString(partText(p))
				continue
			}
			sb.WriteString(p.Get("text").String())
		}
		return sb.String()
	}
	x.Tolerate(path, structure.TolerateAsText)
	return partText(v)
}

func decodeUserContent(x *structure.Exchange, path string, raw json.RawMessage) ([]composite.UserPart, map[string]json.RawMessage, error) {
	v := gjson.ParseBytes(raw)
	if v.Type == gjson.String {
		return []composite.UserPart{textPart(v.Str)}, nil, nil
	}
	if !v.Exists() || v.Type == gjson.Null {
		return nil, nil, nil
	}
	if !v.IsArray() {
		x.Tolerate(path, structure.TolerateAsText)
		return []composite.UserPart{textPart(partText(v))}, nil, nil
	}
	var msgOpts map[string]json.RawMessage
	out := make([]composite.UserPart, 0, len(v.Array()))
	for j, pv := range v.Array() {
		partPath := fmt.Sprintf("%s[%d]", path, j)
		var p chatContentPart
		if !pv.IsObject() || json.Unmarshal([]byte(pv.Raw), &p) != nil {

			x.Tolerate(partPath, structure.TolerateAsText)
			out = append(out, textPart(partText(pv)))
			continue
		}
		switch p.Type {
		case "text":
			cc := pv.Get("cache_control")
			if !pv.Get("text").Exists() && cc.IsObject() {

				if len(out) > 0 {
					out[len(out)-1].ProviderOptions = attachAnthropicCacheControl(out[len(out)-1].ProviderOptions, cc.Raw)
				} else {
					msgOpts = attachAnthropicCacheControl(msgOpts, cc.Raw)
				}
				continue
			}
			tp := textPart(structure.Deref(p.Text))
			if cc.IsObject() {
				tp.ProviderOptions = attachAnthropicCacheControl(tp.ProviderOptions, cc.Raw)
			}
			out = append(out, tp)
		case "image_url":
			if p.ImageURL == nil || p.ImageURL.URL == "" {
				x.Tolerate(partPath, structure.TolerateDropped)
				continue
			}
			part, err := imagePart(p.ImageURL)
			if err != nil {
				return nil, nil, err
			}
			out = append(out, part)
		case "input_audio":
			if p.InputAudio == nil {
				x.Tolerate(partPath, structure.TolerateDropped)
				continue
			}
			mediaType := "audio/wav"
			if p.InputAudio.Format == "mp3" {
				mediaType = "audio/mpeg"
			}
			out = append(out, filePart(mediaType, v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: p.InputAudio.Data}, ""))
		case "file":
			if p.File == nil {
				x.Tolerate(partPath, structure.TolerateDropped)
				continue
			}
			if structure.IsDataURI(p.File.URL) && (p.File.FileData != "" || p.File.FileID != "") {
				return nil, nil, &structure.InvalidInlineURIError{UnsupportedError: structure.UnsupportedError{
					Field: partPath + ".file.url", Reason: "inline file URL conflicts with another file carrier",
				}}
			}
			if p.File.FileID != "" {
				out = append(out, filePart("application/pdf", v4.SharedFileData{Type: v4.SharedFileDataTypeReference, Reference: map[string]string{namespace: p.File.FileID}}, p.File.Filename))
				continue
			}
			if p.File.URL != "" {
				mt, data, inline, err := structure.ParseInlineURI(p.File.URL, pv.Get("file.mime_type").String(), "", partPath+".file.url")
				if err != nil {
					return nil, nil, err
				}
				if inline {
					out = append(out, filePart(mt, v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data}, p.File.Filename))
				} else {
					out = append(out, filePart("application/pdf", v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: structure.Ptr(p.File.URL)}, p.File.Filename))
				}
				continue
			}
			mt, data, ok := structure.ParseDataURL(p.File.FileData)
			if !ok {
				x.Tolerate(partPath+".file.file_data", structure.TolerateDropped)
				continue
			}
			out = append(out, filePart(mt, v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data}, p.File.Filename))
		default:
			x.Tolerate(partPath, structure.TolerateAsText)
			out = append(out, textPart(partText(pv)))
		}
	}
	return out, msgOpts, nil
}

func attachAnthropicCacheControl(opts map[string]json.RawMessage, rawCC string) map[string]json.RawMessage {
	if opts == nil {
		opts = map[string]json.RawMessage{}
	}
	var anth map[string]json.RawMessage
	if existing, ok := opts["anthropic"]; ok {
		_ = json.Unmarshal(existing, &anth)
	}
	if anth == nil {
		anth = map[string]json.RawMessage{}
	}
	anth["cacheControl"] = json.RawMessage(rawCC)
	if b, err := structure.MarshalRaw(anth); err == nil {
		opts["anthropic"] = b
	}
	return opts
}

func textPart(s string) composite.UserPart {
	return composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr(s)}}
}

func filePart(mediaType string, data v4.SharedFileData, filename string) composite.UserPart {
	p := composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
		Type:      v4.LanguageModelMessageUserContentTypeFile,
		MediaType: structure.Ptr(mediaType),
		Data:      &data,
	}}
	if filename != "" {
		p.Filename = structure.Ptr(filename)
	}
	return p
}

func imagePart(img *chatImageURL) (composite.UserPart, error) {
	var p composite.UserPart
	if mt, data, ok := structure.SplitNativeDataURI(img.URL); ok {
		p = filePart(mt, v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data}, "")
	} else {
		p = filePart("image/*", v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: structure.Ptr(img.URL)}, "")
	}
	if len(img.Detail) > 0 {
		opts, err := structure.MarshalRaw(map[string]json.RawMessage{"imageDetail": img.Detail})
		if err != nil {
			return composite.UserPart{}, err
		}
		p.ProviderOptions = map[string]json.RawMessage{namespace: opts}
	}
	return p, nil
}

func decodeAssistant(x *structure.Exchange, index int, m chatMessage, toolNames map[string]string) ([]composite.AssistantPart, error) {
	var parts []composite.AssistantPart
	reasoning := m.ReasoningContent
	if (reasoning == nil || *reasoning == "") && m.Reasoning != nil {
		reasoning = m.Reasoning
	}
	if (reasoning != nil && *reasoning != "") || len(m.ReasoningDetails) > 0 {
		rp := composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
			Type: v4.LanguageModelMessageAssistantContentTypeReasoning, Text: reasoning,
		}}
		if len(m.ReasoningDetails) > 0 {
			if opts, err := structure.MarshalRaw(map[string]json.RawMessage{"reasoningDetails": m.ReasoningDetails}); err == nil {
				rp.ProviderOptions = map[string]json.RawMessage{namespace: opts}
			}
		}
		parts = append(parts, rp)
	}
	text := contentText(x, fmt.Sprintf("messages[%d].content", index), m.Content)
	if text != "" {
		parts = append(parts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
			Type: v4.LanguageModelMessageAssistantContentTypeText, Text: structure.Ptr(text),
		}})
	}
	if id := gjson.GetBytes(m.Audio, "id"); id.Type == gjson.String && id.Str != "" {
		opts, err := structure.MarshalRaw(map[string]string{"audioId": id.Str})
		if err != nil {
			return nil, err
		}
		parts = append(parts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
			Type: v4.LanguageModelMessageAssistantContentTypeCustom, Kind: structure.Ptr(audioPartKind), ProviderOptions: map[string]json.RawMessage{namespace: opts},
		}})
	}
	for j, c := range m.ToolCalls {
		input, verbatim := structure.ToolArgumentsInput(c.Function.Arguments)
		if verbatim {
			x.Warn(structure.Warning{Type: "compatibility", Feature: structure.FeatureToolArgumentsVerbatim, Details: fmt.Sprintf("messages[%d].tool_calls[%d].function.arguments", index, j)})
		}
		toolNames[c.ID] = c.Function.Name
		parts = append(parts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
			Type:       v4.LanguageModelMessageAssistantContentTypeToolCall,
			ToolCallID: structure.Ptr(c.ID),
			ToolName:   structure.Ptr(c.Function.Name),
			Input:      input,
		}})
	}
	return parts, nil
}
