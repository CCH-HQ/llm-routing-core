// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package anthropicmessages provides anthropicmessages primitives.
package anthropicmessages

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/anthropic_messages."
	namespace = "anthropic"

	defaultMaxTokens = 4096

	minThinkingBudget = 1024
)

type block struct {
	Type         string          `json:"type"`
	Text         *string         `json:"text,omitempty"`
	Source       any             `json:"source,omitempty"`
	ID           string          `json:"id,omitempty"`
	Name         string          `json:"name,omitempty"`
	Input        json.RawMessage `json:"input,omitempty"`
	ToolUseID    string          `json:"tool_use_id,omitempty"`
	Content      any             `json:"content,omitempty"`
	IsError      *bool           `json:"is_error,omitempty"`
	Thinking     *string         `json:"thinking,omitempty"`
	Signature    *string         `json:"signature,omitempty"`
	Data         *string         `json:"data,omitempty"`
	Title        *string         `json:"title,omitempty"`
	Context      *string         `json:"context,omitempty"`
	ServerName   string          `json:"server_name,omitempty"`
	CacheControl json.RawMessage `json:"cache_control,omitempty"`
	Citations    json.RawMessage `json:"citations,omitempty"`

	Tool json.RawMessage `json:"tool,omitempty"`

	ToolName string `json:"tool_name,omitempty"`

	FileID string `json:"file_id,omitempty"`
}

type message struct {
	Role         string               `json:"role"`
	Content      any                  `json:"content"`
	ClearAt      string               `json:"clear_at,omitempty"`
	OutputConfig *messageOutputConfig `json:"output_config,omitempty"`
}

type messageOutputConfig struct {
	Effort string `json:"effort"`
}

const (
	betaMidConversationSystem      = "mid-conversation-system-2026-04-07"
	betaMidConversationToolChanges = "mid-conversation-tool-changes-2026-07-01"
	betaInlineTools                = "inline-tools-2026-09-15"
	betaMidConversationClearAt     = "mid-conversation-system-clear-at-2026-08-21"
	betaMidConversationOutput      = "mid-conversation-output-config-2026-07-01"
)

type systemMessageOptions struct {
	ClearAt     *string            `json:"clearAt"`
	Effort      *string            `json:"effort"`
	ToolChanges []systemToolChange `json:"toolChanges"`
}

type systemToolChange struct {
	Type         string          `json:"type"`
	ToolName     *string         `json:"toolName,omitempty"`
	Tool         json.RawMessage `json:"tool,omitempty"`
	CacheControl json.RawMessage `json:"cacheControl,omitempty"`
	BeforeText   bool            `json:"beforeText,omitempty"`
}

type systemEntry struct {
	content        []block
	clearAt        string
	effort         string
	toolChanges    int
	inlineToolDefs bool
}

func convertSystemMessage(m composite.Message) (systemEntry, error) {
	var opts systemMessageOptions
	if raw, ok := m.ProviderOptions[namespace]; ok && gjson.ParseBytes(raw).IsObject() {
		if err := json.Unmarshal(raw, &opts); err != nil {
			return systemEntry{}, fmt.Errorf("system message providerOptions.anthropic: %w", err)
		}
	}
	var e systemEntry
	if opts.ClearAt != nil {
		ca := strings.TrimSpace(*opts.ClearAt)
		if ca == "" {
			return systemEntry{}, fmt.Errorf("system message providerOptions.anthropic.clearAt: unsupported value %q", *opts.ClearAt)
		}
		e.clearAt = ca
	}
	if opts.Effort != nil {
		switch *opts.Effort {
		case "low", "medium", "high", "xhigh", "max":
			e.effort = *opts.Effort
		default:
			return systemEntry{}, fmt.Errorf("system message providerOptions.anthropic.effort: unsupported value %q", *opts.Effort)
		}
	}
	e.content = []block{}
	appendChange := func(i int, c systemToolChange) error {
		if c.Type != "tool_addition" && c.Type != "tool_removal" {
			return fmt.Errorf("system message providerOptions.anthropic.toolChanges[%d].type: unsupported value %q", i, c.Type)
		}
		var ref json.RawMessage
		switch {
		case len(c.Tool) > 0:
			parsed := gjson.ParseBytes(c.Tool)
			if !parsed.IsObject() {
				return fmt.Errorf("system message providerOptions.anthropic.toolChanges[%d].tool must be a JSON object", i)
			}
			ref = c.Tool
			if parsed.Get("type").String() == "tool_definition" {
				e.inlineToolDefs = true
			}
		case c.ToolName != nil:
			var err error
			ref, err = structure.MarshalRaw(map[string]string{"type": "tool_reference", "name": *c.ToolName})
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("system message providerOptions.anthropic.toolChanges[%d].toolName is required", i)
		}
		e.content = append(e.content, block{Type: c.Type, Tool: ref, CacheControl: c.CacheControl})
		return nil
	}
	for i, c := range opts.ToolChanges {
		if c.BeforeText {
			if err := appendChange(i, c); err != nil {
				return systemEntry{}, err
			}
		}
	}
	if m.System != "" || (len(opts.ToolChanges) == 0 && e.clearAt == "" && e.effort == "") {
		e.content = append(e.content, block{Type: "text", Text: structure.Ptr(m.System), CacheControl: cacheControl(m.ProviderOptions)})
	}
	for i, c := range opts.ToolChanges {
		if !c.BeforeText {
			if err := appendChange(i, c); err != nil {
				return systemEntry{}, err
			}
		}
	}
	e.toolChanges = len(opts.ToolChanges)
	return e, nil
}

func cacheControl(po map[string]json.RawMessage) json.RawMessage {
	v := structure.ProviderOption(po, "cacheControl", namespace)
	if !v.Exists() {
		v = structure.ProviderOption(po, "cache_control", namespace)
	}
	if !v.Exists() {
		return nil
	}
	return json.RawMessage(v.Raw)
}

func withCacheControl(po map[string]json.RawMessage, cc json.RawMessage) (map[string]json.RawMessage, error) {
	if len(cc) == 0 {
		return po, nil
	}
	raw, err := structure.MarshalRaw(map[string]json.RawMessage{"cacheControl": cc})
	if err != nil {
		return nil, err
	}
	if po == nil {
		po = map[string]json.RawMessage{}
	}
	po[namespace] = raw
	return po, nil
}

func canonicalPrompt(x *structure.Exchange) ([]composite.Message, error) {
	prompt, _, err := x.Canonical.Prompt()
	return prompt, err
}

type systemGroup struct {
	topLevel bool
	system   []block
	messages []message
}

func convertSystemGroup(x *structure.Exchange, msgs []composite.Message, first, systemSet bool) (systemGroup, error) {
	_ = systemSet
	entries := make([]systemEntry, 0, len(msgs))
	toolChanges, inlineOptions := 0, false
	for _, m := range msgs {
		e, err := convertSystemMessage(m)
		if err != nil {
			return systemGroup{}, err
		}
		toolChanges += e.toolChanges
		inlineOptions = inlineOptions || e.clearAt != "" || e.effort != ""
		entries = append(entries, e)
	}
	var g systemGroup
	limits := narrowerEndpoints[x.Call.Endpoint]
	if first || (limits != nil && limits.noMidTurnSystem) {
		if !first && limits != nil && limits.noMidTurnSystem {
			if toolChanges > 0 || inlineOptions {
				return systemGroup{}, limits.unsupported(x, "messages", "mid-conversation system message options")
			}
			x.AuditTransformed("$.messages", "folded mid-turn system message into top-level system ("+limits.source+")")
		}
		if toolChanges > 0 {
			x.Warn(structure.Warning{Type: "other", Message: "tool changes on the initial system message are not supported by Anthropic. " +
				"Configure the initial tool set via the tools option instead. The tool changes have been ignored."})
		}
		g.system = []block{}
		for _, e := range entries {
			switch {
			case len(e.content) == 0 && e.clearAt == "" && e.effort != "":
				g.messages = append(g.messages, message{Role: "system", Content: []block{}, OutputConfig: &messageOutputConfig{Effort: e.effort}})
				addBeta(x.Wire, betaMidConversationOutput)
			case e.clearAt != "" || e.effort != "":
				x.Warn(structure.Warning{Type: "other", Message: "clearAt and effort on this initial system message are not supported by Anthropic. " +
					"Use a separate effort-only system message with empty content to set effort. These options have been ignored."})
			}
			for _, b := range e.content {
				if b.Type == "text" {
					g.system = append(g.system, b)
				}
			}
		}
		if len(g.system) > 0 || len(g.messages) == 0 {
			g.topLevel = true
		}
		return g, nil
	}
	addBeta(x.Wire, betaMidConversationSystem)
	var prevSource *int64
	for idx, e := range entries {
		var src *int64
		if m := msgs[idx]; m.Ext != nil && m.Ext.SystemBlock != nil {
			src = m.Ext.SystemBlock.SourceIndex
		}
		if len(g.messages) > 0 && src != nil && prevSource != nil && *src == *prevSource {
			last := &g.messages[len(g.messages)-1]
			if existing, ok := last.Content.([]block); ok {
				last.Content = append(existing, e.content...)
			}
			if e.clearAt != "" && last.ClearAt == "" {
				last.ClearAt = e.clearAt
			}
			if e.effort != "" {
				last.OutputConfig = &messageOutputConfig{Effort: e.effort}
			}
		} else {
			msg := message{Role: "system", Content: e.content, ClearAt: e.clearAt}
			if e.effort != "" {
				msg.OutputConfig = &messageOutputConfig{Effort: e.effort}
			}
			g.messages = append(g.messages, msg)
		}
		prevSource = src
		if e.inlineToolDefs {
			addBeta(x.Wire, betaInlineTools)
		} else if e.toolChanges > 0 {
			addBeta(x.Wire, betaMidConversationToolChanges)
		}
		if e.clearAt != "" {
			addBeta(x.Wire, betaMidConversationClearAt)
		}
		if e.effort != "" {
			addBeta(x.Wire, betaMidConversationOutput)
		}
	}
	return g, nil
}

// ConvertPrompt handles convert prompt.
func ConvertPrompt(x *structure.Exchange) error {
	prompt, err := canonicalPrompt(x)
	if err != nil {
		return err
	}

	for _, m := range prompt {
		if m.Role != v4.LanguageModelMessageRoleUser {
			continue
		}
		for _, p := range m.User {
			if p.Type == v4.LanguageModelMessageUserContentTypeFile && p.MediaType != nil && *p.MediaType == "application/pdf" {
				addBeta(x.Wire, "pdfs-2024-09-25")
			}
		}
	}
	var system []block
	systemSet := false
	var messages []message
	var pending []block
	pendingRole := ""
	flush := func() error {
		if len(pending) == 0 {
			return nil
		}
		messages = append(messages, message{Role: pendingRole, Content: pending})
		pending, pendingRole = nil, ""
		return nil
	}
	for i := 0; i < len(prompt); i++ {
		m := prompt[i]
		var role string
		var blocks []block
		switch m.Role {
		case v4.LanguageModelMessageRoleSystem:

			end := i + 1
			for end < len(prompt) && prompt[end].Role == v4.LanguageModelMessageRoleSystem {
				end++
			}
			if err := flush(); err != nil {
				return err
			}
			group, err := convertSystemGroup(x, prompt[i:end], i == 0, systemSet)
			if err != nil {
				return err
			}
			if group.topLevel {
				if systemSet {
					system = append(system, group.system...)
				} else {
					system, systemSet = group.system, true
				}
			}
			messages = append(messages, group.messages...)
			i = end - 1
			continue
		case v4.LanguageModelMessageRoleUser:
			role = "user"
			if blocks, err = encodeUserParts(m.User); err != nil {
				return err
			}
		case v4.LanguageModelMessageRoleTool:
			role = "user"
			if blocks, err = encodeToolParts(x, m.Tool); err != nil {
				return err
			}
		case v4.LanguageModelMessageRoleAssistant:
			role = "assistant"
			if blocks, err = encodeAssistantParts(x, m.Assistant); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported role %q", m.Role)
		}
		if len(blocks) == 0 {
			continue
		}
		if cc := cacheControl(m.ProviderOptions); cc != nil && len(blocks) > 0 {
			blocks[len(blocks)-1].CacheControl = cc
		}
		if role != pendingRole {
			if err := flush(); err != nil {
				return err
			}
			pendingRole = role
		}
		pending = append(pending, blocks...)
	}
	if err := flush(); err != nil {
		return err
	}
	if systemSet {
		raw, err := structure.MarshalRaw(system)
		if err != nil {
			return err
		}
		if err := x.Wire.SetRaw("system", raw); err != nil {
			return err
		}
	}
	if messages == nil {
		messages = []message{}
	}

	if limits := narrowerEndpoints[x.Call.Endpoint]; limits != nil {
		if err := limits.applyToMessages(x, messages); err != nil {
			return err
		}
	}

	raw, err := structure.MarshalPrompt(messages, x.Canonical.PromptBytes())
	if err != nil {
		return err
	}
	return x.Wire.SetRaw("messages", raw)
}

func encodeUserParts(parts []composite.UserPart) ([]block, error) {
	out := make([]block, 0, len(parts))
	for _, p := range parts {
		var b block
		switch p.Type {
		case v4.LanguageModelMessageUserContentTypeText:
			b = block{Type: "text", Text: p.Text}
		case v4.LanguageModelMessageUserContentTypeFile:
			if p.Data != nil && p.Data.Type == v4.SharedFileDataTypeReference && structure.ProviderOption(p.ProviderOptions, "containerUpload", namespace).Bool() {

				b = block{Type: "container_upload", FileID: p.Data.Reference[namespace]}
				break
			}
			fb, err := encodeFile(p.Data, structure.Deref(p.MediaType), p.Filename)
			if err != nil {
				return nil, err
			}
			if fb.Type == "document" {
				if title := structure.ProviderOption(p.ProviderOptions, "title", namespace); title.Type == gjson.String {
					fb.Title = structure.Ptr(title.Str)
				}
				if ctxOpt := structure.ProviderOption(p.ProviderOptions, "context", namespace); ctxOpt.Type == gjson.String {
					fb.Context = structure.Ptr(ctxOpt.Str)
				}
				if cits := structure.ProviderOption(p.ProviderOptions, "citations", namespace); cits.IsObject() {
					fb.Citations = json.RawMessage(cits.Raw)
				} else if cits.Type == gjson.True {
					fb.Citations = json.RawMessage(`{"enabled":true}`)
				}
			}
			b = fb
		default:
			return nil, fmt.Errorf("unsupported user part %q", p.Type)
		}
		b.CacheControl = cacheControl(p.ProviderOptions)
		out = append(out, b)
	}
	return out, nil
}

func encodeFile(d *v4.SharedFileData, mediaType string, filename *string) (block, error) {
	if d == nil {
		return block{}, fmt.Errorf("file part without data")
	}
	var source map[string]any
	switch d.Type {
	case v4.SharedFileDataTypeData:
		if mediaType == "text/plain" {
			text, err := base64.StdEncoding.DecodeString(d.Data)
			if err != nil || !utf8.Valid(text) {
				return block{}, &structure.UnsupportedError{Field: "file", Reason: "text/plain file data is not base64 of UTF-8 text"}
			}
			source = map[string]any{"type": "text", "media_type": "text/plain", "data": string(text)}
			break
		}
		source = map[string]any{"type": "base64", "media_type": mediaType, "data": d.Data}
	case v4.SharedFileDataTypeURL:
		source = map[string]any{"type": "url", "url": structure.Deref(d.URL)}
	case v4.SharedFileDataTypeText:
		source = map[string]any{"type": "text", "media_type": "text/plain", "data": structure.Deref(d.Text)}
	case v4.SharedFileDataTypeReference:
		source = map[string]any{"type": "file", "file_id": d.Reference[namespace]}
	default:
		return block{}, fmt.Errorf("unsupported file data %q", d.Type)
	}
	if structure.TopLevelMediaType(mediaType) == "image" {
		return block{Type: "image", Source: source}, nil
	}
	if mediaType != "application/pdf" && mediaType != "text/plain" && d.Type != v4.SharedFileDataTypeText && d.Type != v4.SharedFileDataTypeReference {
		return block{}, &structure.UnsupportedError{Field: "file", Reason: "media type " + mediaType}
	}
	return block{Type: "document", Source: source, Title: filename}, nil
}

func encodeToolParts(x *structure.Exchange, parts []composite.ToolPart) ([]block, error) {
	out := make([]block, 0, len(parts))
	for _, p := range parts {
		if p.Type != v4.LanguageModelMessageToolContentTypeToolResult {
			continue
		}
		content, isError, err := toolResultContent(x, p.Output)
		if err != nil {
			return nil, err
		}
		cc := cacheControl(p.ProviderOptions)
		if cc == nil {
			if cc, err = toolResultOutputCacheControl(p.Output); err != nil {
				return nil, err
			}
		}
		b := block{Type: "tool_result", ToolUseID: structure.Deref(p.ToolCallID), Content: content, CacheControl: cc}
		if isError {
			b.IsError = structure.Ptr(true)
		}
		out = append(out, b)
	}
	return out, nil
}

func toolResultOutputCacheControl(o *v4.LanguageModelToolResultOutput) (json.RawMessage, error) {
	if o == nil {
		return nil, nil
	}
	if o.Type != v4.LanguageModelToolResultOutputTypeContent {
		return cacheControl(o.ProviderOptions), nil
	}
	items, err := composite.ToolResultContent(o)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		if it.ProviderOptions != nil {
			return cacheControl(it.ProviderOptions), nil
		}
	}
	return nil, nil
}

func toolResultFileBlock(x *structure.Exchange, it v4.LanguageModelToolResultOutputContentValue) (block, bool, error) {
	mediaType := structure.Deref(it.MediaType)
	image := structure.TopLevelMediaType(mediaType) == "image"
	var source map[string]string
	typ := "document"
	switch it.Data.Type {
	case v4.SharedFileDataTypeURL:
		source = map[string]string{"type": "url", "url": structure.Deref(it.Data.URL)}
		if image {
			typ = "image"
		}
	case v4.SharedFileDataTypeData:
		switch {
		case image:
			source, typ = map[string]string{"type": "base64", "media_type": mediaType, "data": it.Data.Data}, "image"
		case mediaType == "application/pdf":
			addBeta(x.Wire, "pdfs-2024-09-25")
			source = map[string]string{"type": "base64", "media_type": "application/pdf", "data": it.Data.Data}
		default:
			x.Warn(structure.Warning{Type: "other", Message: fmt.Sprintf("unsupported tool content part type: %s with media type: %s", it.Type, mediaType)})
			return block{}, false, nil
		}
	default:
		x.Warn(structure.Warning{Type: "other", Message: fmt.Sprintf("unsupported tool content part type: %s with data type: %s", it.Type, it.Data.Type)})
		return block{}, false, nil
	}
	return block{Type: typ, Source: source}, true, nil
}

func toolResultContent(x *structure.Exchange, o *v4.LanguageModelToolResultOutput) (any, bool, error) {
	if o == nil {
		return nil, false, fmt.Errorf("tool result without output")
	}
	switch o.Type {
	case v4.LanguageModelToolResultOutputTypeText:
		return rawContent(o.Value), false, nil
	case v4.LanguageModelToolResultOutputTypeErrorText:
		return rawContent(o.Value), true, nil
	case v4.LanguageModelToolResultOutputTypeJSON:
		return string(o.Value), false, nil
	case v4.LanguageModelToolResultOutputTypeErrorJSON:
		return string(o.Value), true, nil
	case v4.LanguageModelToolResultOutputTypeExecutionDenied:
		reason := "Tool call execution denied."
		if o.Reason != nil {
			reason = *o.Reason
		}
		return reason, false, nil
	case v4.LanguageModelToolResultOutputTypeContent:
		items, err := composite.ToolResultContent(o)
		if err != nil {
			return nil, false, err
		}
		blocks := []block{}
		for _, it := range items {
			switch it.Type {
			case v4.LanguageModelToolResultOutputContentValueTypeText:
				blocks = append(blocks, block{Type: "text", Text: structure.Ptr(structure.Deref(it.Text))})
			case v4.LanguageModelToolResultOutputContentValueTypeFile:
				b, ok, err := toolResultFileBlock(x, it)
				if err != nil {
					return nil, false, err
				}
				if ok {
					blocks = append(blocks, b)
				}
			case v4.LanguageModelToolResultOutputContentValueTypeCustom:
				if structure.ProviderOption(it.ProviderOptions, "type", namespace).String() != "tool-reference" {
					x.Warn(structure.Warning{Type: "other", Message: "unsupported custom tool content part"})
					continue
				}
				blocks = append(blocks, block{Type: "tool_reference", ToolName: structure.ProviderOption(it.ProviderOptions, "toolName", namespace).String()})
			default:
				x.Warn(structure.Warning{Type: "other", Message: fmt.Sprintf("unsupported tool content part type: %s", it.Type)})
			}
		}
		return blocks, structure.ProviderOption(o.ProviderOptions, "isError", namespace).Bool(), nil
	}
	return nil, false, fmt.Errorf("unsupported tool result output %q", o.Type)
}

func rawContent(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return raw
}

func encodeAssistantParts(x *structure.Exchange, parts []composite.AssistantPart) ([]block, error) {
	out := make([]block, 0, len(parts))
	for _, p := range parts {
		var b block
		switch p.Type {
		case v4.LanguageModelMessageAssistantContentTypeText:
			if structure.ProviderOption(p.ProviderOptions, "type", namespace).String() == "compaction" {
				b = block{Type: "compaction", Content: structure.Deref(p.Text)}
				if sig := structure.ProviderOption(p.ProviderOptions, "signature", namespace); sig.Exists() && sig.Type != gjson.Null {
					b.Signature = structure.Ptr(sig.String())
				}
			} else {
				b = block{Type: "text", Text: p.Text, Citations: encodeAssistantCitations(p.Ext)}
			}
		case v4.LanguageModelMessageAssistantContentTypeReasoning:
			sig := structure.AnthropicThinkingOption(p.ProviderOptions, "signature", x.Call.Endpoint)
			redacted := structure.AnthropicThinkingOption(p.ProviderOptions, "redactedData", x.Call.Endpoint)
			switch {
			case redacted.Exists():
				b = block{Type: "redacted_thinking", Data: structure.Ptr(redacted.String())}
			case sig.Exists():
				b = block{Type: "thinking", Thinking: p.Text, Signature: structure.Ptr(sig.String())}
			default:

				continue
			}
		case v4.LanguageModelMessageAssistantContentTypeToolCall:

			input, wrapped := structure.ToolInputObject(p.Input)
			switch {
			case structure.IsFreeformToolCall(p.ProviderOptions):
				input = structure.FreeformToolArguments(p.Input)
			case wrapped:
				x.Warn(structure.Warning{Type: "compatibility", Feature: structure.FeatureToolArgumentsWrapped, Details: structure.Deref(p.ToolCallID)})
			}
			typ := "tool_use"
			var serverName string
			if structure.Deref(p.ProviderExecuted) {
				bt := structure.ProviderOption(p.ProviderOptions, "blockType", namespace).String()
				optTyp := structure.ProviderOption(p.ProviderOptions, "type", namespace).String()
				switch {
				case bt == "mcp_tool_use" || optTyp == "mcp-tool-use":
					typ = "mcp_tool_use"
					serverName = structure.ProviderOption(p.ProviderOptions, "serverName", namespace).String()
				case bt == "server_tool_use":
					typ = "server_tool_use"
				default:

					continue
				}
			}
			b = block{Type: typ, ID: structure.Deref(p.ToolCallID), Name: structure.Deref(p.ToolName), ServerName: serverName, Input: input}
		case v4.LanguageModelMessageAssistantContentTypeToolResult:
			if p.Output == nil {
				continue
			}

			typ := structure.ProviderOption(p.ProviderOptions, "blockType", namespace).String()
			if typ == "" {
				continue
			}
			b = block{Type: typ, ToolUseID: structure.Deref(p.ToolCallID), Content: rawContent(p.Output.Value)}
		default:
			continue
		}
		b.CacheControl = cacheControl(p.ProviderOptions)
		out = append(out, b)
	}
	return out, nil
}

// DecodePrompt decodes prompt from wire format.
func DecodePrompt(x *structure.Exchange) error {
	var prompt []composite.Message
	if sys := x.Wire.Get("system"); sys.Exists() && sys.Type != gjson.Null {
		if sys.Type == gjson.String {
			prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleSystem, System: sys.Str})
		} else {
			msgs, err := decodeSystem(x, gjson.Result{}, sys.Array(), -1)
			if err != nil {
				return fmt.Errorf("system: %w", err)
			}
			prompt = append(prompt, msgs...)
		}
	}
	raw := x.Wire.Get("messages")
	if !raw.IsArray() && raw.Exists() && raw.Type != gjson.Null {
		x.Tolerate("messages", structure.TolerateDropped)
	}
	toolNames := map[string]string{}
	for i, m := range raw.Array() {
		path := fmt.Sprintf("messages[%d]", i)
		if !m.IsObject() {
			x.Tolerate(path, structure.TolerateDropped)
			continue
		}
		content := m.Get("content")
		var blocks []gjson.Result
		switch {
		case content.Type == gjson.String:
			blocks = []gjson.Result{gjson.Parse(`{"type":"text","text":` + content.Raw + `}`)}
		case content.IsArray():
			blocks = content.Array()
		case content.Exists() && content.Type != gjson.Null:

			x.Tolerate(path+".content", structure.TolerateAsText)
			text := content.Raw
			if t := content.Get("text"); t.Type == gjson.String {
				text = t.Str
			}
			b, err := structure.MarshalRaw(map[string]string{"type": "text", "text": text})
			if err != nil {
				return err
			}
			blocks = []gjson.Result{gjson.ParseBytes(b)}
		}
		role := m.Get("role").String()
		switch role {
		case "system", "user", "assistant":
		default:
			x.Tolerate(path+".role", structure.TolerateRoleAsUser)
			role = "user"
		}
		switch role {
		case "system":
			msgs, err := decodeSystem(x, m, blocks, i)
			if err != nil {
				return fmt.Errorf("messages[%d]: %w", i, err)
			}
			prompt = append(prompt, msgs...)
		case "user":
			msgs, err := decodeUser(x, blocks, toolNames)
			if err != nil {
				return fmt.Errorf("messages[%d]: %w", i, err)
			}
			prompt = append(prompt, msgs...)
		case "assistant":
			parts, err := decodeAssistant(x, blocks, toolNames)
			if err != nil {
				return fmt.Errorf("messages[%d]: %w", i, err)
			}
			if len(parts) > 0 {
				prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleAssistant, Assistant: parts})
			}
		}
	}
	return x.Canonical.SetPrompt(prompt)
}

func rawOf(v gjson.Result) json.RawMessage {
	if !v.Exists() || v.Type == gjson.Null {
		return nil
	}
	return json.RawMessage(v.Raw)
}

func warnUncarriedBlock(x *structure.Exchange, role, blockType string) {
	x.Warn(structure.Warning{
		Type:    "unsupported",
		Feature: "messages[].content[]." + blockType,
		Details: fmt.Sprintf("%s content block %q has no counterpart in the prompt and is left out", role, blockType),
	})
	x.Tolerate(fmt.Sprintf("%s.content[].%s", role, blockType), structure.TolerateDropped)
}

func isPlainToolReference(ref gjson.Result) bool {
	if !ref.IsObject() || ref.Get("type").String() != "tool_reference" || ref.Get("name").Type != gjson.String {
		return false
	}
	keys := 0
	ref.ForEach(func(_, _ gjson.Result) bool {
		keys++
		return keys <= 2
	})
	return keys == 2
}

func decodeSystem(x *structure.Exchange, msg gjson.Result, blocks []gjson.Result, msgIndex int) ([]composite.Message, error) {
	var out []composite.Message
	var leadingChanges []systemToolChange
	var perTextChanges [][]systemToolChange
	for _, b := range blocks {
		switch t := b.Get("type").String(); t {
		case "text":
			po, err := withCacheControl(nil, rawOf(b.Get("cache_control")))
			if err != nil {
				return nil, err
			}
			out = append(out, composite.Message{Role: v4.LanguageModelMessageRoleSystem, System: b.Get("text").String(), ProviderOptions: po})
			perTextChanges = append(perTextChanges, nil)
		case "tool_addition", "tool_removal":
			ref := b.Get("tool")
			if !ref.IsObject() {
				warnUncarriedBlock(x, "system", t)
				continue
			}
			cc := rawOf(b.Get("cache_control"))
			var tc systemToolChange
			if isPlainToolReference(ref) {
				tc = systemToolChange{Type: t, ToolName: structure.Ptr(ref.Get("name").Str), CacheControl: cc, BeforeText: len(out) == 0}
			} else {
				tc = systemToolChange{Type: t, Tool: json.RawMessage(ref.Raw), CacheControl: cc, BeforeText: len(out) == 0}
			}
			if len(out) == 0 {
				leadingChanges = append(leadingChanges, tc)
			} else {
				perTextChanges[len(out)-1] = append(perTextChanges[len(out)-1], tc)
			}
		default:
			warnUncarriedBlock(x, "system", t)
		}
	}
	clearAt, effort := msg.Get("clear_at"), msg.Get("output_config.effort")
	hasClearAt := clearAt.Exists() && clearAt.Type == gjson.String && clearAt.Str != ""
	hasEffort := effort.Exists() && effort.Type == gjson.String && effort.Str != ""
	hasChanges := len(leadingChanges) > 0
	for _, cs := range perTextChanges {
		if len(cs) > 0 {
			hasChanges = true
			break
		}
	}
	if len(out) == 0 && !hasChanges && !hasClearAt && !hasEffort {
		return out, nil
	}
	if len(out) == 0 {
		for i := range leadingChanges {
			leadingChanges[i].BeforeText = false
		}
		out = append(out, composite.Message{Role: v4.LanguageModelMessageRoleSystem})
		perTextChanges = [][]systemToolChange{leadingChanges}
	} else if len(leadingChanges) > 0 {
		perTextChanges[0] = append(leadingChanges, perTextChanges[0]...)
	}
	var err error
	for i := range out {
		if len(perTextChanges[i]) > 0 {
			if out[i].ProviderOptions, err = mergeOption(out[i].ProviderOptions, "toolChanges", perTextChanges[i]); err != nil {
				return nil, err
			}
		}
		if len(out) > 1 && msgIndex >= 0 {
			out[i].Ext = &composite.MessageExt{
				SystemBlock: &ext.SystemBlock{
					Carrier:     ext.SystemBlockCarrierMessageSystem,
					SourceIndex: structure.Ptr(int64(msgIndex)),
				},
			}
		}
	}
	last := &out[len(out)-1]
	if hasEffort {
		if last.ProviderOptions, err = mergeOption(last.ProviderOptions, "effort", effort.Str); err != nil {
			return nil, err
		}
	}
	if hasClearAt {
		for i := range out {
			if out[i].ProviderOptions, err = mergeOption(out[i].ProviderOptions, "clearAt", clearAt.Str); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func decodeUser(x *structure.Exchange, blocks []gjson.Result, toolNames map[string]string) ([]composite.Message, error) {
	var tools []composite.ToolPart
	var user []composite.UserPart
	for _, b := range blocks {
		po, err := withCacheControl(nil, rawOf(b.Get("cache_control")))
		if err != nil {
			return nil, err
		}
		switch t := b.Get("type").String(); t {
		case "text":
			user = append(user, composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
				Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr(b.Get("text").String()), ProviderOptions: po,
			}})
		case "image", "document":
			if src := b.Get("source"); t == "document" && src.Get("type").String() == "content" {
				parts, err := decodeContentSource(src.Get("content"))
				if err != nil {
					return nil, err
				}
				if len(parts) > 0 {

					parts[len(parts)-1].ProviderOptions = po
				}
				user = append(user, parts...)
				continue
			}
			part, ok, err := decodeFile(b, po)
			if err != nil {
				return nil, err
			}
			if !ok {

				x.Tolerate("user.content[]."+t+".source", structure.TolerateDropped)
				continue
			}
			user = append(user, part)
		case "container_upload":

			opts, err := containerUploadOptions(rawOf(b.Get("cache_control")))
			if err != nil {
				return nil, err
			}
			user = append(user, composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
				Type:            v4.LanguageModelMessageUserContentTypeFile,
				MediaType:       structure.Ptr("application/octet-stream"),
				Data:            &v4.SharedFileData{Type: v4.SharedFileDataTypeReference, Reference: map[string]string{namespace: b.Get("file_id").String()}},
				ProviderOptions: opts,
			}})
		case "tool_result":
			output, err := decodeToolResultContent(b)
			if err != nil {
				return nil, err
			}
			id := b.Get("tool_use_id").String()
			tools = append(tools, composite.ToolPart{LanguageModelMessageToolContent: v4.LanguageModelMessageToolContent{
				Type: v4.LanguageModelMessageToolContentTypeToolResult, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr(toolNames[id]),
				Output: output, ProviderOptions: po,
			}})
		default:
			warnUncarriedBlock(x, "user", t)
		}
	}
	var out []composite.Message
	if len(tools) > 0 {
		out = append(out, composite.Message{Role: v4.LanguageModelMessageRoleTool, Tool: tools})
	}
	if len(user) > 0 {
		out = append(out, composite.Message{Role: v4.LanguageModelMessageRoleUser, User: user})
	}
	return out, nil
}

func containerUploadOptions(cc json.RawMessage) (map[string]json.RawMessage, error) {
	kv := map[string]json.RawMessage{"containerUpload": json.RawMessage("true")}
	if len(cc) > 0 {
		kv["cacheControl"] = cc
	}
	raw, err := structure.MarshalRaw(kv)
	if err != nil {
		return nil, err
	}
	return map[string]json.RawMessage{namespace: raw}, nil
}

func decodeContentSource(content gjson.Result) ([]composite.UserPart, error) {
	text := func(s string) composite.UserPart {
		return composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr(s)}}
	}
	if content.Type == gjson.String {
		return []composite.UserPart{text(content.Str)}, nil
	}
	var out []composite.UserPart
	for _, inner := range content.Array() {
		switch inner.Get("type").String() {
		case "text":
			out = append(out, text(inner.Get("text").String()))
		case "image":
			part, ok, err := decodeFile(inner, nil)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, part)
			}
		}
	}
	return out, nil
}

func decodeFile(b gjson.Result, po map[string]json.RawMessage) (composite.UserPart, bool, error) {
	src := b.Get("source")
	p := composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeFile}}
	mediaType := src.Get("media_type").String()
	switch src.Get("type").String() {
	case "base64":
		p.Data = &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: src.Get("data").String()}
	case "url":
		uri := src.Get("url").String()
		media, data, inline, err := decodeInlineSource(b, src)
		if err != nil {
			return composite.UserPart{}, false, err
		}
		if inline {
			p.Data = &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data}
			mediaType = media
			break
		}
		p.Data = &v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: structure.Ptr(uri)}
		if mediaType == "" {
			mediaType = "image/*"
			if b.Get("type").String() == "document" {
				mediaType = "application/pdf"
			}
		}
	case "text":
		p.Data = &v4.SharedFileData{Type: v4.SharedFileDataTypeText, Text: structure.Ptr(src.Get("data").String())}
		mediaType = "text/plain"
	case "file":
		p.Data = &v4.SharedFileData{Type: v4.SharedFileDataTypeReference, Reference: map[string]string{namespace: src.Get("file_id").String()}}
		if mediaType == "" {
			mediaType = "application/pdf"
			if b.Get("type").String() == "image" {
				mediaType = "image/*"
			}
		}
	default:
		return composite.UserPart{}, false, nil
	}
	p.MediaType = structure.Ptr(mediaType)
	if t := b.Get("title"); t.Exists() {
		p.Filename = structure.Ptr(t.String())
	}
	if ctxField := b.Get("context"); ctxField.Exists() && ctxField.Type != gjson.Null {
		if merged, err := mergeOption(po, "context", ctxField.String()); err == nil {
			po = merged
		}
	}
	if citsField := b.Get("citations"); citsField.IsObject() {
		if merged, err := mergeOption(po, "citations", json.RawMessage(citsField.Raw)); err == nil {
			po = merged
		}
	}
	p.ProviderOptions = po
	return p, true, nil
}

func decodeInlineSource(block, source gjson.Result) (string, string, bool, error) {
	family := ""
	if block.Get("type").String() == "image" {
		family = "image"
	}
	return structure.ParseInlineURI(source.Get("url").String(), source.Get("media_type").String(), family, "source.url")
}

func decodeToolResultContent(b gjson.Result) (*v4.LanguageModelToolResultOutput, error) {
	isError := b.Get("is_error").Bool()
	c := b.Get("content")
	text := func(s string) (*v4.LanguageModelToolResultOutput, error) {
		raw, err := structure.MarshalRaw(s)
		if err != nil {
			return nil, err
		}
		t := v4.LanguageModelToolResultOutputTypeText
		if isError {
			t = v4.LanguageModelToolResultOutputTypeErrorText
		}
		return &v4.LanguageModelToolResultOutput{Type: t, Value: raw}, nil
	}
	if !c.Exists() || c.Type == gjson.Null {
		return text("")
	}
	if c.Type == gjson.String {
		return text(c.Str)
	}
	items := c.Array()
	allText := true
	var sb strings.Builder
	for i, it := range items {
		if it.Get("type").String() != "text" {
			allText = false
			break
		}
		if i > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(it.Get("text").String())
	}
	if allText {
		return text(sb.String())
	}
	values := make([]map[string]any, 0, len(items))
	for _, it := range items {
		if src := it.Get("source"); src.Get("type").String() == "url" {
			typ := it.Get("type").String()
			if typ == "image" || typ == "document" {
				mt, data, inline, err := decodeInlineSource(it, src)
				if err != nil {
					return nil, err
				}
				if inline {
					part := map[string]any{"type": "file", "mediaType": mt, "data": map[string]string{"type": "data", "data": data}}
					if title := it.Get("title"); title.Type == gjson.String {
						part["filename"] = title.Str
					}
					values = append(values, part)
					continue
				}
			}
		}
		if v := decodeToolResultItem(it); v != nil {
			values = append(values, v)
			continue
		}
		values = append(values, map[string]any{"type": "text", "text": it.Raw})
	}
	raw, err := structure.MarshalRaw(values)
	if err != nil {
		return nil, err
	}
	out := &v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeContent, Value: raw}
	if isError {
		out.ProviderOptions = map[string]json.RawMessage{namespace: json.RawMessage(`{"isError":true}`)}
	}
	return out, nil
}

func decodeToolResultItem(it gjson.Result) map[string]any {
	src := it.Get("source")
	file := func(mediaType string) map[string]any {
		switch src.Get("type").String() {
		case "url":
			return map[string]any{"type": "file", "mediaType": mediaType, "data": map[string]string{"type": "url", "url": src.Get("url").String()}}
		case "file":
			return map[string]any{"type": "file", "mediaType": mediaType, "data": map[string]any{"type": "reference", "reference": map[string]string{namespace: src.Get("file_id").String()}}}
		}
		return map[string]any{"type": "file", "mediaType": mediaType, "data": map[string]string{"type": "data", "data": src.Get("data").String()}}
	}
	switch it.Get("type").String() {
	case "text":
		return map[string]any{"type": "text", "text": it.Get("text").String()}
	case "image":
		switch src.Get("type").String() {
		case "url", "file":
			return file("image/*")
		case "base64":
			return file(src.Get("media_type").String())
		}
	case "document":
		switch {
		case src.Get("type").String() == "url", src.Get("type").String() == "file":
			return file("application/pdf")
		case src.Get("type").String() == "base64" && src.Get("media_type").String() == "application/pdf":
			return file("application/pdf")
		case src.Get("type").String() == "text":
			return map[string]any{"type": "text", "text": src.Get("data").String()}
		}
	case "tool_reference":
		return map[string]any{"type": "custom", "providerOptions": map[string]any{namespace: map[string]string{"type": "tool-reference", "toolName": it.Get("tool_name").String()}}}
	}
	return nil
}

func decodeAssistantThinkingOption(x *structure.Exchange, po map[string]json.RawMessage, key, value string) (map[string]json.RawMessage, error) {
	if !structure.AnthropicClaudeEndpoint(x.Call.Endpoint) {
		return po, nil
	}
	return mergeOption(po, key, value)
}

func decodeAssistant(x *structure.Exchange, blocks []gjson.Result, toolNames map[string]string) ([]composite.AssistantPart, error) {
	var parts []composite.AssistantPart
	for _, b := range blocks {
		po, err := withCacheControl(nil, rawOf(b.Get("cache_control")))
		if err != nil {
			return nil, err
		}
		var p v4.LanguageModelMessageAssistantContent

		var px *composite.PartExt
		switch t := b.Get("type").String(); t {
		case "text":
			p = v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeText, Text: structure.Ptr(b.Get("text").String())}
			if cits := b.Get("citations").Array(); len(cits) > 0 {
				extCits := make([]ext.Citation, 0, len(cits))
				for _, ct := range cits {
					extCits = append(extCits, anthropicExtCitation(ct))
				}
				px = &composite.PartExt{Citation: extCits}
			}
		case "thinking":
			p = v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeReasoning, Text: structure.Ptr(b.Get("thinking").String())}
			if po, err = decodeAssistantThinkingOption(x, po, "signature", b.Get("signature").String()); err != nil {
				return nil, err
			}
		case "redacted_thinking":
			p = v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeReasoning, Text: structure.Ptr("")}
			if po, err = decodeAssistantThinkingOption(x, po, "redactedData", b.Get("data").String()); err != nil {
				return nil, err
			}
		case "compaction":
			p = v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeText, Text: structure.Ptr(b.Get("content").String())}
			if po, err = mergeOption(po, "type", "compaction"); err != nil {
				return nil, err
			}
			if sig := b.Get("signature"); sig.Exists() && sig.Type != gjson.Null {
				if po, err = mergeOption(po, "signature", sig.String()); err != nil {
					return nil, err
				}
			}
		case "tool_use", "server_tool_use", "mcp_tool_use":
			id, name := b.Get("id").String(), b.Get("name").String()
			toolNames[id] = name
			input := rawOf(b.Get("input"))
			if input == nil {
				input = json.RawMessage("{}")
			}
			p = v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeToolCall, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr(name), Input: input}
			if t == "server_tool_use" || t == "mcp_tool_use" {
				p.ProviderExecuted = structure.Ptr(true)
				px = nativeCall(b, name)
				if po, err = mergeOption(po, "blockType", t); err != nil {
					return nil, err
				}
				if t == "mcp_tool_use" {
					if px != nil && px.ServerToolCall != nil {
						px.ServerToolCall.Kind = ext.ServerToolCallKindMcp
					}
					if po, err = mergeOption(po, "type", "mcp-tool-use"); err != nil {
						return nil, err
					}
					if sn := b.Get("server_name"); sn.Exists() && sn.Type != gjson.Null {
						if po, err = mergeOption(po, "serverName", sn.String()); err != nil {
							return nil, err
						}
					}
				}
			}
		default:
			if !strings.HasSuffix(t, "_tool_result") {
				warnUncarriedBlock(x, "assistant", t)
				continue
			}

			id := b.Get("tool_use_id").String()
			p = v4.LanguageModelMessageAssistantContent{
				Type: v4.LanguageModelMessageAssistantContentTypeToolResult, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr(toolNames[id]),
				Output: &v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeJSON, Value: rawOf(b.Get("content"))},
			}
			px = nativeResult(b)
			if po, err = mergeOption(po, "blockType", t); err != nil {
				return nil, err
			}
		}
		p.ProviderOptions = po
		parts = append(parts, composite.AssistantPart{LanguageModelMessageAssistantContent: p, Ext: px})
	}
	return parts, nil
}

func encodeAssistantCitations(px *composite.PartExt) json.RawMessage {
	if px == nil || len(px.Citation) == 0 {
		return nil
	}
	var cits []any
	for _, c := range px.Citation {
		switch {
		case structure.IsGatewayCitation(c):
			cits = append(cits, gatewayCitation(c))
		case structure.IsAnthropicCitation(c.Native):
			clean := c.Native
			if gjson.GetBytes(clean, "file_id").Exists() {
				if stripped, err := sjson.DeleteBytes(clean, "file_id"); err == nil {
					clean = stripped
				}
			}
			cits = append(cits, json.RawMessage(clean))
		}
	}
	if len(cits) == 0 {
		return nil
	}
	raw, err := json.Marshal(cits)
	if err != nil {
		return nil
	}
	return raw
}

func mergeOption(po map[string]json.RawMessage, key string, value any) (map[string]json.RawMessage, error) {
	obj := map[string]json.RawMessage{}
	if raw, ok := po[namespace]; ok {
		if err := json.Unmarshal(raw, &obj); err != nil {
			return nil, err
		}
	}
	v, err := structure.MarshalRaw(value)
	if err != nil {
		return nil, err
	}
	obj[key] = v
	raw, err := structure.MarshalRaw(obj)
	if err != nil {
		return nil, err
	}
	if po == nil {
		po = map[string]json.RawMessage{}
	}
	po[namespace] = raw
	return po, nil
}
