// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package coherechat provides coherechat primitives.
package coherechat

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/cohere_chat."
	namespace = "cohere"
)

type outMessage struct {
	Role       string        `json:"role"`
	Content    any           `json:"content,omitempty"`
	ToolPlan   string        `json:"tool_plan,omitempty"`
	ToolCalls  []outToolCall `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
}

type outToolCall struct {
	ID       string      `json:"id"`
	Type     string      `json:"type"`
	Function outFunction `json:"function"`
}

type outFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type contentBlock struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	Thinking string          `json:"thinking,omitempty"`
	ImageURL *cohereImageURL `json:"image_url,omitempty"`
}

type cohereImageURL struct {
	URL    string `json:"url"`
	Detail string `json:"detail,omitempty"`
}

// ConvertMessages handles convert messages.
func ConvertMessages(x *structure.Exchange) error {
	prompt, ok, err := x.Canonical.Prompt()
	if err != nil || !ok {
		return err
	}
	var sysParts []string
	var bodyMsgs []outMessage
	seenCallIDs := map[string]string{}
	usedCallIDs := map[string]bool{}

	allocCallID := func(orig string) string {
		if orig != "" {
			if m, exists := seenCallIDs[orig]; exists {
				return m
			}
			if !usedCallIDs[orig] {
				seenCallIDs[orig] = orig
				usedCallIDs[orig] = true
				return orig
			}
		}
		fresh := "call_" + structure.GenerateID()
		for usedCallIDs[fresh] {
			fresh = "call_" + structure.GenerateID()
		}
		if orig != "" {
			seenCallIDs[orig] = fresh
		}
		usedCallIDs[fresh] = true
		return fresh
	}

	for idx, m := range prompt {
		switch m.Role {
		case v4.LanguageModelMessageRoleSystem:
			if m.System != "" {
				if idx > 0 && len(bodyMsgs) > 0 {
					x.AuditTransformed("$.messages[].role", "hoisted mid-conversation system message to leading system turn for Cohere /v2/chat")
				}
				sysParts = append(sysParts, m.System)
			}
		case v4.LanguageModelMessageRoleUser:
			um, err := encodeUserMessage(m.User)
			if err != nil {
				return err
			}
			bodyMsgs = append(bodyMsgs, um)
		case v4.LanguageModelMessageRoleAssistant:
			bodyMsgs = append(bodyMsgs, encodeAssistantMessage(x, m.Assistant, allocCallID))
		case v4.LanguageModelMessageRoleTool:
			for _, p := range m.Tool {
				if p.Type == v4.LanguageModelMessageToolContentTypeToolApprovalResponse {
					continue
				}
				txt, err := encodeToolOutput(p.Output)
				if err != nil {
					return err
				}
				origID := structure.Deref(p.ToolCallID)
				mappedID, known := seenCallIDs[origID]
				if !known {

					bodyMsgs = append(bodyMsgs, outMessage{
						Role:    "user",
						Content: fmt.Sprintf("[Tool result %s]: %s", origID, txt),
					})
					x.AuditTransformed("$.messages[].tool_call_id", "converted unmatched tool result into user context for Cohere /v2/chat")
					continue
				}
				bodyMsgs = append(bodyMsgs, outMessage{
					Role:       "tool",
					ToolCallID: mappedID,
					Content:    txt,
				})
			}
		}
	}

	out := make([]outMessage, 0, len(bodyMsgs)+1)
	if len(sysParts) > 0 {
		out = append(out, outMessage{Role: "system", Content: strings.Join(sysParts, "\n\n")})
	}
	out = append(out, bodyMsgs...)
	if len(out) == 0 {
		out = []outMessage{{Role: "user", Content: " "}}
	}
	return x.Wire.Set("messages", out)
}

func encodeUserMessage(parts []composite.UserPart) (outMessage, error) {
	if len(parts) == 1 && parts[0].Type == v4.LanguageModelMessageUserContentTypeText {
		return outMessage{Role: "user", Content: structure.Deref(parts[0].Text)}, nil
	}
	blocks := make([]contentBlock, 0, len(parts))
	for _, p := range parts {
		switch p.Type {
		case v4.LanguageModelMessageUserContentTypeText:
			blocks = append(blocks, contentBlock{Type: "text", Text: structure.Deref(p.Text)})
		case v4.LanguageModelMessageUserContentTypeFile:
			if p.Data == nil {
				return outMessage{}, fmt.Errorf("cohere_chat: file part without data")
			}
			mediaType := structure.Deref(p.MediaType)
			if structure.TopLevelMediaType(mediaType) != "image" || p.Data.Type == v4.SharedFileDataTypeReference || p.Data.Type == v4.SharedFileDataTypeText {
				return outMessage{}, &structure.UnsupportedError{
					Field:  "messages[].content",
					Reason: "Cohere /v2/chat user content supports text and image_url only (got " + mediaType + ")",
				}
			}
			u := structure.Deref(p.Data.URL)
			if p.Data.Type == v4.SharedFileDataTypeData {
				u = structure.DataURL(mediaType, p.Data.Data)
			}
			img := &cohereImageURL{URL: u}
			if d := structure.ProviderOption(p.ProviderOptions, "imageDetail", namespace, "openai"); d.Type == gjson.String {
				switch d.Str {
				case "auto", "low", "high":
					img.Detail = d.Str
				}
			}
			blocks = append(blocks, contentBlock{Type: "image_url", ImageURL: img})
		default:
			return outMessage{}, fmt.Errorf("cohere_chat: unsupported user part %q", p.Type)
		}
	}
	return outMessage{Role: "user", Content: blocks}, nil
}

func encodeAssistantMessage(x *structure.Exchange, parts []composite.AssistantPart, allocID func(string) string) outMessage {
	var thinkingBlocks []contentBlock
	var textParts []string
	var toolPlans []string
	var calls []outToolCall

	for _, p := range parts {
		if tp := structure.ProviderOption(p.ProviderOptions, "toolPlan", namespace); tp.Type == gjson.String && tp.Str != "" {
			toolPlans = append(toolPlans, tp.Str)
		}
		switch p.Type {
		case v4.LanguageModelMessageAssistantContentTypeReasoning:
			if t := structure.Deref(p.Text); t != "" {
				thinkingBlocks = append(thinkingBlocks, contentBlock{Type: "thinking", Thinking: t})
			}
		case v4.LanguageModelMessageAssistantContentTypeText:
			if t := structure.Deref(p.Text); t != "" {
				textParts = append(textParts, t)
			}
		case v4.LanguageModelMessageAssistantContentTypeToolCall:
			if structure.Deref(p.ProviderExecuted) {
				continue
			}
			args, err := structure.JSONStringify(p.Input)
			if err != nil || args == "" || args == "null" {
				args = "{}"
			}
			calls = append(calls, outToolCall{
				ID:   allocID(structure.Deref(p.ToolCallID)),
				Type: "function",
				Function: outFunction{
					Name:      structure.Deref(p.ToolName),
					Arguments: args,
				},
			})
		}
	}

	msg := outMessage{Role: "assistant", ToolCalls: calls}
	if len(calls) > 0 {

		if len(textParts) > 0 {
			toolPlans = append(toolPlans, strings.Join(textParts, "\n"))
			x.AuditTransformed("$.messages[].tool_plan", "moved assistant text accompanying tool_calls into tool_plan for Cohere /v2/chat")
		}
		if len(toolPlans) > 0 {
			msg.ToolPlan = strings.Join(toolPlans, "\n")
		}
		if len(thinkingBlocks) > 0 {
			msg.Content = thinkingBlocks
		}
		return msg
	}

	if len(thinkingBlocks) > 0 {
		blocks := append([]contentBlock(nil), thinkingBlocks...)
		if len(textParts) > 0 {
			blocks = append(blocks, contentBlock{Type: "text", Text: strings.Join(textParts, "")})
		}
		msg.Content = blocks
		return msg
	}
	msg.Content = strings.Join(textParts, "")
	return msg
}

func encodeToolOutput(o *v4.LanguageModelToolResultOutput) (string, error) {
	if o == nil {
		return "", nil
	}
	switch o.Type {
	case v4.LanguageModelToolResultOutputTypeText:
		var s string
		if err := json.Unmarshal(o.Value, &s); err == nil {
			return s, nil
		}
		return string(o.Value), nil
	case v4.LanguageModelToolResultOutputTypeErrorText, v4.LanguageModelToolResultOutputTypeErrorJSON:
		return structure.ToolErrorText(o.Value)
	case v4.LanguageModelToolResultOutputTypeExecutionDenied:
		if o.Reason != nil && *o.Reason != "" {
			return *o.Reason, nil
		}
		return "Tool execution denied.", nil
	case v4.LanguageModelToolResultOutputTypeJSON, v4.LanguageModelToolResultOutputTypeContent:
		return string(o.Value), nil
	}
	return "", nil
}

// DecodeMessages decodes messages from wire format.
func DecodeMessages(x *structure.Exchange) error {
	rawMsgs := x.Wire.Get("messages")
	if !rawMsgs.IsArray() {
		return nil
	}
	var out []composite.Message
	toolNames := map[string]string{}
	for _, m := range rawMsgs.Array() {
		switch m.Get("role").String() {
		case "system", "developer":
			out = append(out, composite.Message{
				Role:   v4.LanguageModelMessageRoleSystem,
				System: extractCohereText(m.Get("content")),
			})
		case "user":
			parts, err := decodeCohereUser(m.Get("content"))
			if err != nil {
				return err
			}
			out = append(out, composite.Message{
				Role: v4.LanguageModelMessageRoleUser,
				User: parts,
			})
		case "assistant":
			parts := decodeCohereAssistant(m)
			for _, p := range parts {
				if p.Type == v4.LanguageModelMessageAssistantContentTypeToolCall {
					id, name := structure.Deref(p.ToolCallID), structure.Deref(p.ToolName)
					if id != "" && name != "" {
						toolNames[id] = name
					}
				}
			}
			out = append(out, composite.Message{
				Role:      v4.LanguageModelMessageRoleAssistant,
				Assistant: parts,
			})
		case "tool":
			callID := m.Get("tool_call_id").String()
			toolName := m.Get("name").String()
			if toolName == "" {
				toolName = toolNames[callID]
			}
			txt := extractCohereToolText(m.Get("content"))
			val, _ := json.Marshal(txt)
			out = append(out, composite.Message{
				Role: v4.LanguageModelMessageRoleTool,
				Tool: []composite.ToolPart{{LanguageModelMessageToolContent: v4.LanguageModelMessageToolContent{
					Type:       v4.LanguageModelMessageToolContentTypeToolResult,
					ToolCallID: structure.Ptr(callID),
					ToolName:   structure.Ptr(toolName),
					Output: &v4.LanguageModelToolResultOutput{
						Type:  v4.LanguageModelToolResultOutputTypeText,
						Value: val,
					},
				}}},
			})
		}
	}
	return x.Canonical.SetPrompt(out)
}

func extractCohereText(c gjson.Result) string {
	if c.Type == gjson.String {
		return c.Str
	}
	if !c.IsArray() {
		return ""
	}
	var b strings.Builder
	for _, item := range c.Array() {
		if item.Get("type").String() == "text" || !item.Get("type").Exists() {
			b.WriteString(item.Get("text").String())
		}
	}
	return b.String()
}

func extractCohereToolText(c gjson.Result) string {
	if c.Type == gjson.String {
		return c.Str
	}
	if !c.IsArray() {
		return ""
	}
	var parts []string
	for _, item := range c.Array() {
		switch item.Get("type").String() {
		case "document":
			if d := item.Get("document.data"); d.IsObject() || d.Type == gjson.String {
				if d.Type == gjson.String {
					parts = append(parts, d.Str)
				} else {
					parts = append(parts, d.Raw)
				}
			}
		default:
			if t := item.Get("text").String(); t != "" {
				parts = append(parts, t)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func decodeCohereUser(c gjson.Result) ([]composite.UserPart, error) {
	if c.Type == gjson.String {
		return []composite.UserPart{{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
			Type: v4.LanguageModelMessageUserContentTypeText,
			Text: structure.Ptr(c.Str),
		}}}, nil
	}
	var parts []composite.UserPart
	for _, item := range c.Array() {
		switch item.Get("type").String() {
		case "image_url":
			u := item.Get("image_url.url").String()
			part, err := parseImageURLPart(u, item.Get("image_url.detail").String())
			if err != nil {
				return nil, err
			}
			parts = append(parts, part)
		default:
			parts = append(parts, composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
				Type: v4.LanguageModelMessageUserContentTypeText,
				Text: structure.Ptr(item.Get("text").String()),
			}})
		}
	}
	return parts, nil
}

func parseImageURLPart(u, detail string) (composite.UserPart, error) {
	var po map[string]json.RawMessage
	if detail != "" {
		if raw, err := structure.MarshalRaw(map[string]string{"imageDetail": detail}); err == nil {
			po = map[string]json.RawMessage{namespace: raw}
		}
	}
	if mt, data, ok := structure.SplitNativeDataURI(u); ok {
		return composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
			Type:            v4.LanguageModelMessageUserContentTypeFile,
			MediaType:       structure.Ptr(mt),
			Data:            &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data},
			ProviderOptions: po,
		}}, nil
	}
	return composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
		Type:            v4.LanguageModelMessageUserContentTypeFile,
		MediaType:       structure.Ptr("image/png"),
		Data:            &v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: structure.Ptr(u)},
		ProviderOptions: po,
	}}, nil
}

func decodeCohereAssistant(m gjson.Result) []composite.AssistantPart {
	var parts []composite.AssistantPart
	c := m.Get("content")
	if c.Type == gjson.String && c.Str != "" {
		parts = append(parts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
			Type: v4.LanguageModelMessageAssistantContentTypeText,
			Text: structure.Ptr(c.Str),
		}})
	} else if c.IsArray() {
		for _, item := range c.Array() {
			switch item.Get("type").String() {
			case "thinking":
				if th := item.Get("thinking").String(); th != "" {
					parts = append(parts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
						Type: v4.LanguageModelMessageAssistantContentTypeReasoning,
						Text: structure.Ptr(th),
					}})
				}
			default:
				if t := item.Get("text").String(); t != "" {
					parts = append(parts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
						Type: v4.LanguageModelMessageAssistantContentTypeText,
						Text: structure.Ptr(t),
					}})
				}
			}
		}
	}
	tp := m.Get("tool_plan").String()
	for i, tc := range m.Get("tool_calls").Array() {
		argStr := normalizeCohereArguments(tc.Get("function.arguments"))
		ap := composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
			Type:       v4.LanguageModelMessageAssistantContentTypeToolCall,
			ToolCallID: structure.Ptr(tc.Get("id").String()),
			ToolName:   structure.Ptr(tc.Get("function.name").String()),
			Input:      json.RawMessage(argStr),
		}}
		if i == 0 && tp != "" {
			if raw, err := structure.MarshalRaw(map[string]string{"toolPlan": tp}); err == nil {
				ap.ProviderOptions = map[string]json.RawMessage{namespace: raw}
			}
		}
		parts = append(parts, ap)
	}
	if len(m.Get("tool_calls").Array()) == 0 && tp != "" {
		parts = append(parts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
			Type: v4.LanguageModelMessageAssistantContentTypeReasoning,
			Text: structure.Ptr(tp),
		}})
	}
	return parts
}

func normalizeCohereArguments(args gjson.Result) string {
	switch {
	case args.Type == gjson.String:
		s := strings.TrimSpace(args.Str)
		if s == "" || s == "null" {
			return "{}"
		}
		if gjson.Valid(s) {
			return s
		}
		b, _ := json.Marshal(s)
		return string(b)
	case args.IsObject():
		return args.Raw
	default:
		return "{}"
	}
}

var _ = ext.Citation{}
