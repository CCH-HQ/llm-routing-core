// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package ollamachat provides ollamachat primitives.
package ollamachat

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
	pkgPath   = "pkg/convert/ollama_chat."
	namespace = "ollama"
)

type outMessage struct {
	Role       string        `json:"role"`
	Content    string        `json:"content"`
	Thinking   string        `json:"thinking,omitempty"`
	Images     []string      `json:"images,omitempty"`
	ToolCalls  []outToolCall `json:"tool_calls,omitempty"`
	ToolName   string        `json:"tool_name,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
}

type outToolCall struct {
	ID       string      `json:"id,omitempty"`
	Function outFunction `json:"function"`
}

type outFunction struct {
	Index     int             `json:"index"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// ConvertMessages handles convert messages.
func ConvertMessages(x *structure.Exchange) error {
	prompt, ok, err := x.Canonical.Prompt()
	if err != nil || !ok {
		return err
	}
	nameByCallID := map[string]string{}
	var msgs []outMessage
	for _, m := range prompt {
		switch m.Role {
		case v4.LanguageModelMessageRoleSystem:
			msgs = append(msgs, outMessage{Role: "system", Content: m.System})
		case v4.LanguageModelMessageRoleUser:
			um, err := encodeUserMessage(m.User)
			if err != nil {
				return err
			}
			msgs = append(msgs, um)
		case v4.LanguageModelMessageRoleAssistant:
			msgs = append(msgs, encodeAssistantMessage(m.Assistant, nameByCallID))
		case v4.LanguageModelMessageRoleTool:
			for _, p := range m.Tool {
				if p.Type == v4.LanguageModelMessageToolContentTypeToolApprovalResponse {
					continue
				}
				txt, err := encodeToolOutput(p.Output)
				if err != nil {
					return err
				}
				callID := structure.Deref(p.ToolCallID)
				toolName := structure.Deref(p.ToolName)
				if toolName == "" {
					toolName = nameByCallID[callID]
				}
				msgs = append(msgs, outMessage{
					Role:       "tool",
					Content:    txt,
					ToolName:   toolName,
					ToolCallID: callID,
				})
			}
		}
	}
	if len(msgs) == 0 {
		msgs = []outMessage{{Role: "user", Content: " "}}
	}
	return x.Wire.Set("messages", msgs)
}

func encodeUserMessage(parts []composite.UserPart) (outMessage, error) {
	var texts []string
	var images []string
	for _, p := range parts {
		switch p.Type {
		case v4.LanguageModelMessageUserContentTypeText:
			texts = append(texts, structure.Deref(p.Text))
		case v4.LanguageModelMessageUserContentTypeFile:
			if p.Data == nil {
				return outMessage{}, fmt.Errorf("ollama_chat: file part without data")
			}
			mediaType := structure.Deref(p.MediaType)
			if structure.TopLevelMediaType(mediaType) != "image" {
				return outMessage{}, &structure.UnsupportedError{
					Field:  "messages[].images",
					Reason: "Ollama /api/chat supports base64 image inputs only (got " + mediaType + ")",
				}
			}
			if p.Data.Type != v4.SharedFileDataTypeData {
				return outMessage{}, &structure.UnsupportedError{
					Field:  "messages[].images",
					Reason: "Ollama /api/chat requires raw base64 image data, not URL or file_id",
				}
			}

			images = append(images, stripDataURLPrefix(p.Data.Data))
		default:
			return outMessage{}, fmt.Errorf("ollama_chat: unsupported user part %q", p.Type)
		}
	}
	return outMessage{
		Role:    "user",
		Content: strings.Join(texts, ""),
		Images:  images,
	}, nil
}

func stripDataURLPrefix(s string) string {
	if strings.HasPrefix(s, "data:") {
		if comma := strings.IndexByte(s, ','); comma >= 0 {
			return s[comma+1:]
		}
	}
	return s
}

func encodeAssistantMessage(parts []composite.AssistantPart, nameByCallID map[string]string) outMessage {
	var textBuf, thinkBuf strings.Builder
	var calls []outToolCall
	for _, p := range parts {
		switch p.Type {
		case v4.LanguageModelMessageAssistantContentTypeReasoning:
			thinkBuf.WriteString(structure.Deref(p.Text))
		case v4.LanguageModelMessageAssistantContentTypeText:
			textBuf.WriteString(structure.Deref(p.Text))
		case v4.LanguageModelMessageAssistantContentTypeToolCall:
			if structure.Deref(p.ProviderExecuted) {
				continue
			}
			id := structure.Deref(p.ToolCallID)
			name := structure.Deref(p.ToolName)
			if id != "" && name != "" {
				nameByCallID[id] = name
			}
			argsObj := normalizeArgumentsObject(p.Input)
			calls = append(calls, outToolCall{
				ID: id,
				Function: outFunction{
					Index:     len(calls),
					Name:      name,
					Arguments: argsObj,
				},
			})
		}
	}
	return outMessage{
		Role:      "assistant",
		Content:   textBuf.String(),
		Thinking:  thinkBuf.String(),
		ToolCalls: calls,
	}
}

func normalizeArgumentsObject(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || !gjson.ValidBytes(raw) {
		return json.RawMessage("{}")
	}
	v := gjson.ParseBytes(raw)
	switch {
	case v.IsObject():
		return raw
	case v.Type == gjson.String && gjson.Valid(v.Str):
		inner := gjson.Parse(v.Str)
		if inner.IsObject() {
			return json.RawMessage(inner.Raw)
		}
	}
	return json.RawMessage("{}")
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
	lastCallIDByName := map[string]string{}
	nameByCallID := map[string]string{}
	for _, m := range rawMsgs.Array() {
		switch strings.ToLower(m.Get("role").String()) {
		case "system", "developer":
			out = append(out, composite.Message{
				Role:   v4.LanguageModelMessageRoleSystem,
				System: m.Get("content").String(),
			})
		case "user":
			var parts []composite.UserPart
			if txt := m.Get("content").String(); txt != "" || len(m.Get("images").Array()) == 0 {
				parts = append(parts, composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
					Type: v4.LanguageModelMessageUserContentTypeText,
					Text: structure.Ptr(txt),
				}})
			}
			for _, img := range m.Get("images").Array() {
				b64 := stripDataURLPrefix(img.String())
				parts = append(parts, composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
					Type:      v4.LanguageModelMessageUserContentTypeFile,
					MediaType: structure.Ptr("image/png"),
					Data:      &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: b64},
				}})
			}
			out = append(out, composite.Message{Role: v4.LanguageModelMessageRoleUser, User: parts})
		case "assistant":
			var parts []composite.AssistantPart
			if th := m.Get("thinking").String(); th != "" {
				parts = append(parts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
					Type: v4.LanguageModelMessageAssistantContentTypeReasoning,
					Text: structure.Ptr(th),
				}})
			}
			if txt := m.Get("content").String(); txt != "" {
				parts = append(parts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
					Type: v4.LanguageModelMessageAssistantContentTypeText,
					Text: structure.Ptr(txt),
				}})
			}
			for _, tc := range m.Get("tool_calls").Array() {
				id := tc.Get("id").String()
				name := tc.Get("function.name").String()
				if id == "" {
					id = "call_" + structure.GenerateID()
				}
				if name != "" {
					lastCallIDByName[name] = id
					nameByCallID[id] = name
				}
				args := normalizeArgumentsObject(json.RawMessage(tc.Get("function.arguments").Raw))
				parts = append(parts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
					Type:       v4.LanguageModelMessageAssistantContentTypeToolCall,
					ToolCallID: structure.Ptr(id),
					ToolName:   structure.Ptr(name),
					Input:      args,
				}})
			}
			out = append(out, composite.Message{Role: v4.LanguageModelMessageRoleAssistant, Assistant: parts})
		case "tool":
			name := m.Get("tool_name").String()
			callID := m.Get("tool_call_id").String()
			if callID == "" && name != "" {
				callID = lastCallIDByName[name]
			}
			if name == "" && callID != "" {
				name = nameByCallID[callID]
			}
			if callID == "" {
				callID = "call_" + structure.GenerateID()
			}
			val, _ := json.Marshal(m.Get("content").String())
			out = append(out, composite.Message{
				Role: v4.LanguageModelMessageRoleTool,
				Tool: []composite.ToolPart{{LanguageModelMessageToolContent: v4.LanguageModelMessageToolContent{
					Type:       v4.LanguageModelMessageToolContentTypeToolResult,
					ToolCallID: structure.Ptr(callID),
					ToolName:   structure.Ptr(name),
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
