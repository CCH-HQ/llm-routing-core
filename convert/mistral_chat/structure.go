// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package mistralchat provides mistralchat primitives.
package mistralchat

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/mistral_chat."
	namespace = "mistral"
	base62    = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

var (
	mistralToolIDPattern   = regexp.MustCompile(`^[A-Za-z0-9]{9}$`)
	mistralToolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// NormalizeToolCallID handles normalize tool call ID.
func NormalizeToolCallID(id string, used map[string]string) (string, bool) {
	if mistralToolIDPattern.MatchString(id) && !strings.EqualFold(id, "null") {
		if used != nil {
			if prev, exists := used[id]; !exists || prev == id {
				used[id] = id
				return id, false
			}
		} else {
			return id, false
		}
	}
	for salt := 0; ; salt++ {
		input := id
		if salt > 0 {
			input = fmt.Sprintf("%s#%d", id, salt)
		}
		sum := sha256.Sum256([]byte(input))
		var buf [9]byte
		for i := range buf {
			buf[i] = base62[int(sum[i])%len(base62)]
		}
		cand := string(buf[:])
		if used == nil {
			return cand, true
		}
		if prev, exists := used[cand]; !exists || prev == id {
			used[cand] = id
			return cand, true
		}
	}
}

// SanitizeToolName handles sanitize tool name.
func SanitizeToolName(name string) string {
	if mistralToolNamePattern.MatchString(name) {
		return name
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
		if b.Len() >= 64 {
			break
		}
	}
	if b.Len() == 0 {
		return "tool_fn"
	}
	return b.String()
}

func clientToolName(name string) string {
	if strings.TrimSpace(name) == "" {
		return "tool_fn"
	}
	return name
}

func restoredToolNamesFromCall(call structure.Call) map[string]string {
	var rawTools []gjson.Result
	if len(call.CanonicalRequest) > 0 {
		rawTools = gjson.GetBytes(call.CanonicalRequest, "tools").Array()
	}
	if len(rawTools) == 0 {
		return nil
	}
	exact := map[string]bool{}
	out := map[string]string{}
	ambiguous := map[string]bool{}
	for _, t := range rawTools {
		orig := t.Get("name").String()
		if orig == "" {
			continue
		}
		exact[orig] = true
		san := SanitizeToolName(orig)
		if san == orig {
			continue
		}
		if prev, seen := out[san]; seen && prev != orig {
			ambiguous[san] = true
		}
		out[san] = orig
	}
	for san := range out {
		if exact[san] || ambiguous[san] {
			delete(out, san)
		}
	}
	return out
}

type outMessage struct {
	Role       string        `json:"role"`
	Content    any           `json:"content,omitempty"`
	ToolCalls  []outToolCall `json:"tool_calls,omitempty"`
	Prefix     *bool         `json:"prefix,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
	Name       string        `json:"name,omitempty"`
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

type contentChunk struct {
	Type         string          `json:"type"`
	Text         *string         `json:"text,omitempty"`
	ImageURL     any             `json:"image_url,omitempty"`
	DocumentURL  string          `json:"document_url,omitempty"`
	DocumentName string          `json:"document_name,omitempty"`
	InputAudio   string          `json:"input_audio,omitempty"`
	Thinking     []thinkingText  `json:"thinking,omitempty"`
	Signature    string          `json:"signature,omitempty"`
	ReferenceIDs json.RawMessage `json:"reference_ids,omitempty"`
}

type thinkingText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ConvertPrompt handles convert prompt.
func ConvertPrompt(x *structure.Exchange) error {
	prompt, ok, err := x.Canonical.Prompt()
	if err != nil || !ok {
		return err
	}
	idMap := map[string]string{}
	usedIDs := map[string]string{}
	mapID := func(orig string) string {
		if m, ok := idMap[orig]; ok {
			return m
		}
		mapped, changed := NormalizeToolCallID(orig, usedIDs)
		idMap[orig] = mapped
		if changed {
			x.AuditTransformed("$.messages[].tool_call_id", "rewrote tool_call_id to 9-char alphanumeric format required by Mistral")
		}
		return mapped
	}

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

			if len(msgs) > 0 && msgs[len(msgs)-1].Role == "tool" {
				msgs = append(msgs, outMessage{Role: "assistant", Content: "Understood."})
				x.AuditTransformed("$.messages", "inserted assistant bridge message between tool and user turns for Mistral message-order constraint")
			}
			msgs = append(msgs, um)
		case v4.LanguageModelMessageRoleAssistant:
			msgs = append(msgs, encodeAssistantMessage(m.Assistant, mapID))
		case v4.LanguageModelMessageRoleTool:
			for _, p := range m.Tool {
				if p.Type == v4.LanguageModelMessageToolContentTypeToolApprovalResponse {
					continue
				}
				content, err := encodeToolOutput(p.Output)
				if err != nil {
					return err
				}
				tm := outMessage{
					Role:       "tool",
					ToolCallID: mapID(structure.Deref(p.ToolCallID)),
					Content:    content,
				}
				if p.ToolName != nil && *p.ToolName != "" {
					tm.Name = SanitizeToolName(*p.ToolName)
				}
				msgs = append(msgs, tm)
			}
		}
	}
	if len(msgs) > 0 && msgs[len(msgs)-1].Role == "assistant" {
		tc := x.Canonical.Get("toolChoice.type").String()
		if tc == "required" || tc == "tool" {
			msgs = append(msgs, outMessage{Role: "user", Content: "Continue."})
			x.AuditTransformed("$.messages", "appended user turn because Mistral forbids assistant prefix=true with forced tool_choice")
		} else if msgs[len(msgs)-1].Prefix == nil {
			msgs[len(msgs)-1].Prefix = structure.Ptr(true)
			x.AuditTransformed("$.messages[-1].prefix", "marked trailing assistant message prefix=true for Mistral serving")
		}
	}
	return x.Wire.Set("messages", msgs)
}

func encodeUserMessage(parts []composite.UserPart) (outMessage, error) {
	if len(parts) == 1 && parts[0].Type == v4.LanguageModelMessageUserContentTypeText {
		return outMessage{Role: "user", Content: structure.Deref(parts[0].Text)}, nil
	}
	out := make([]contentChunk, 0, len(parts))
	for _, p := range parts {
		switch p.Type {
		case v4.LanguageModelMessageUserContentTypeText:
			out = append(out, contentChunk{Type: "text", Text: p.Text})
		case v4.LanguageModelMessageUserContentTypeFile:
			chunk, err := encodeUserFile(p)
			if err != nil {
				return outMessage{}, err
			}
			out = append(out, chunk)
		default:
			return outMessage{}, fmt.Errorf("mistral_chat: unsupported user part %q", p.Type)
		}
	}
	return outMessage{Role: "user", Content: out}, nil
}

func encodeUserFile(p composite.UserPart) (contentChunk, error) {
	if p.Data == nil {
		return contentChunk{}, fmt.Errorf("mistral_chat: file part without data")
	}
	if p.Data.Type == v4.SharedFileDataTypeReference || p.Data.Type == v4.SharedFileDataTypeText {
		return contentChunk{}, &structure.UnsupportedError{Field: "file", Reason: "Mistral chat does not support file_id or text file parts"}
	}
	mediaType := structure.Deref(p.MediaType)
	switch structure.TopLevelMediaType(mediaType) {
	case "image":
		u := structure.Deref(p.Data.URL)
		if p.Data.Type == v4.SharedFileDataTypeData {
			u = structure.DataURL(mediaType, p.Data.Data)
		}
		if d := structure.ProviderOption(p.ProviderOptions, "imageDetail", namespace, "openai"); d.Type == gjson.String && d.Str != "" {
			return contentChunk{Type: "image_url", ImageURL: map[string]string{"url": u, "detail": d.Str}}, nil
		}
		return contentChunk{Type: "image_url", ImageURL: u}, nil
	case "audio":
		if p.Data.Type == v4.SharedFileDataTypeURL {
			return contentChunk{}, &structure.UnsupportedError{Field: "input_audio", Reason: "Mistral input_audio requires base64 audio data, not a URL"}
		}
		return contentChunk{Type: "input_audio", InputAudio: p.Data.Data}, nil
	}
	if mediaType == "application/pdf" {
		u := structure.Deref(p.Data.URL)
		if p.Data.Type == v4.SharedFileDataTypeData {
			u = structure.DataURL(mediaType, p.Data.Data)
		}
		return contentChunk{Type: "document_url", DocumentURL: u, DocumentName: structure.Deref(p.Filename)}, nil
	}
	return contentChunk{}, &structure.UnsupportedError{Field: "file", Reason: "Mistral chat does not support file media type " + mediaType}
}

func encodeAssistantMessage(parts []composite.AssistantPart, mapID func(string) string) outMessage {
	var chunks []contentChunk
	var plainText strings.Builder
	hasThinking := false
	var calls []outToolCall
	var prefix *bool
	for _, p := range parts {
		if pf := structure.ProviderOption(p.ProviderOptions, "prefix", namespace); pf.Type == gjson.True {
			prefix = structure.Ptr(true)
		}
		switch p.Type {
		case v4.LanguageModelMessageAssistantContentTypeReasoning:
			txt := structure.Deref(p.Text)
			sig := structure.ProviderOption(p.ProviderOptions, "signature", namespace).String()
			if txt != "" || sig != "" {
				hasThinking = true
				tc := contentChunk{Type: "thinking", Signature: sig}
				if txt != "" {
					tc.Thinking = []thinkingText{{Type: "text", Text: txt}}
				}
				chunks = append(chunks, tc)
			}
		case v4.LanguageModelMessageAssistantContentTypeText:
			txt := structure.Deref(p.Text)
			plainText.WriteString(txt)
			if txt != "" {
				chunks = append(chunks, contentChunk{Type: "text", Text: structure.Ptr(txt)})
			}
		case v4.LanguageModelMessageAssistantContentTypeToolCall:
			if structure.Deref(p.ProviderExecuted) {
				continue
			}
			args, err := structure.JSONStringify(p.Input)
			if err != nil || args == "" {
				args = "{}"
			}
			calls = append(calls, outToolCall{
				ID:   mapID(structure.Deref(p.ToolCallID)),
				Type: "function",
				Function: outFunction{
					Name:      SanitizeToolName(structure.Deref(p.ToolName)),
					Arguments: args,
				},
			})
		}
	}
	msg := outMessage{Role: "assistant", ToolCalls: calls, Prefix: prefix}
	switch {
	case hasThinking:
		msg.Content = chunks
	case plainText.Len() > 0:
		msg.Content = plainText.String()
	case len(calls) == 0:
		msg.Content = ""
	}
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

// DecodePrompt decodes prompt from wire format.
func DecodePrompt(x *structure.Exchange) error {
	rawMsgs := x.Wire.Get("messages")
	if !rawMsgs.IsArray() {
		return nil
	}
	var out []composite.Message
	toolNames := map[string]string{}
	for i, m := range rawMsgs.Array() {
		role := m.Get("role").String()
		switch role {
		case "system", "developer":
			out = append(out, composite.Message{
				Role:   v4.LanguageModelMessageRoleSystem,
				System: extractMessageText(m.Get("content")),
			})
		case "user":
			parts, err := decodeUserContent(m.Get("content"))
			if err != nil {
				return fmt.Errorf("messages[%d]: %w", i, err)
			}
			out = append(out, composite.Message{Role: v4.LanguageModelMessageRoleUser, User: parts})
		case "assistant":
			parts := decodeAssistantContent(m)
			for _, p := range parts {
				if p.Type == v4.LanguageModelMessageAssistantContentTypeToolCall {
					id, name := structure.Deref(p.ToolCallID), structure.Deref(p.ToolName)
					if id != "" && name != "" {
						toolNames[id] = name
					}
				}
			}
			out = append(out, composite.Message{Role: v4.LanguageModelMessageRoleAssistant, Assistant: parts})
		case "tool":
			id := m.Get("tool_call_id").String()
			name := m.Get("name").String()
			if name == "" {
				name = toolNames[id]
			}
			txt := extractMessageText(m.Get("content"))
			val, _ := json.Marshal(txt)
			out = append(out, composite.Message{
				Role: v4.LanguageModelMessageRoleTool,
				Tool: []composite.ToolPart{{LanguageModelMessageToolContent: v4.LanguageModelMessageToolContent{
					Type:       v4.LanguageModelMessageToolContentTypeToolResult,
					ToolCallID: structure.Ptr(id),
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

func extractMessageText(c gjson.Result) string {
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

func decodeUserContent(c gjson.Result) ([]composite.UserPart, error) {
	if c.Type == gjson.String {
		return []composite.UserPart{{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
			Type: v4.LanguageModelMessageUserContentTypeText,
			Text: structure.Ptr(c.Str),
		}}}, nil
	}
	var parts []composite.UserPart
	for _, item := range c.Array() {
		switch item.Get("type").String() {
		case "text", "":
			parts = append(parts, composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
				Type: v4.LanguageModelMessageUserContentTypeText,
				Text: structure.Ptr(item.Get("text").String()),
			}})
		case "image_url":
			iu := item.Get("image_url")
			u := iu.String()
			if iu.IsObject() {
				u = iu.Get("url").String()
			}
			fp, err := filePartFromURLOrData(u, "image/png", "image", "image_url")
			if err != nil {
				return nil, err
			}
			parts = append(parts, fp)
		case "document_url":
			u := item.Get("document_url").String()
			fp, err := filePartFromURLOrData(u, "application/pdf", "", "document_url")
			if err != nil {
				return nil, err
			}
			if dn := item.Get("document_name"); dn.Type == gjson.String && dn.Str != "" {
				fp.Filename = structure.Ptr(dn.Str)
			}
			parts = append(parts, fp)
		case "input_audio":
			data := item.Get("input_audio").String()
			if item.Get("input_audio").IsObject() {
				data = item.Get("input_audio.data").String()
			}
			parts = append(parts, composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
				Type:      v4.LanguageModelMessageUserContentTypeFile,
				MediaType: structure.Ptr("audio/wav"),
				Data:      &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data},
			}})
		}
	}
	return parts, nil
}

func filePartFromURLOrData(uri, defaultMime, family, field string) (composite.UserPart, error) {
	mt, data, inline := structure.SplitNativeDataURI(uri)
	if family != "image" && mt != "application/pdf" {
		var err error
		mt, data, inline, err = structure.ParseInlineURI(uri, "", family, field)
		if err != nil {
			return composite.UserPart{}, err
		}
	}
	if inline {
		return composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
			Type:      v4.LanguageModelMessageUserContentTypeFile,
			MediaType: structure.Ptr(mt),
			Data:      &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data},
		}}, nil
	}
	return composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
		Type:      v4.LanguageModelMessageUserContentTypeFile,
		MediaType: structure.Ptr(defaultMime),
		Data:      &v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: structure.Ptr(uri)},
	}}, nil
}

func decodeAssistantContent(m gjson.Result) []composite.AssistantPart {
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
				txt := extractThinkingChunkText(item)
				ap := composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
					Type: v4.LanguageModelMessageAssistantContentTypeReasoning,
					Text: structure.Ptr(txt),
				}}
				if sig := item.Get("signature"); sig.Type == gjson.String && sig.Str != "" {
					if raw, err := structure.MarshalRaw(map[string]string{"signature": sig.Str}); err == nil {
						ap.ProviderOptions = map[string]json.RawMessage{namespace: raw}
					}
				}
				parts = append(parts, ap)
			case "text", "":
				if t := item.Get("text").String(); t != "" {
					parts = append(parts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
						Type: v4.LanguageModelMessageAssistantContentTypeText,
						Text: structure.Ptr(t),
					}})
				}
			}
		}
	}
	for _, tc := range m.Get("tool_calls").Array() {
		args := tc.Get("function.arguments")
		var input json.RawMessage
		if args.Type == gjson.String {
			if gjson.Valid(args.Str) {
				input = json.RawMessage(args.Str)
			} else {
				input, _ = json.Marshal(args.Str)
			}
		} else if args.IsObject() {
			input = json.RawMessage(args.Raw)
		} else {
			input = json.RawMessage("{}")
		}
		parts = append(parts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
			Type:       v4.LanguageModelMessageAssistantContentTypeToolCall,
			ToolCallID: structure.Ptr(tc.Get("id").String()),
			ToolName:   structure.Ptr(tc.Get("function.name").String()),
			Input:      input,
		}})
	}
	if m.Get("prefix").Type == gjson.True && len(parts) > 0 {
		if raw, err := structure.MarshalRaw(map[string]bool{"prefix": true}); err == nil {
			if parts[0].ProviderOptions == nil {
				parts[0].ProviderOptions = map[string]json.RawMessage{}
			}
			parts[0].ProviderOptions[namespace] = raw
		}
	}
	return parts
}

func extractThinkingChunkText(item gjson.Result) string {
	th := item.Get("thinking")
	if th.Type == gjson.String {
		return th.Str
	}
	if th.IsArray() {
		var b strings.Builder
		for _, sub := range th.Array() {
			if sub.Type == gjson.String {
				b.WriteString(sub.Str)
			} else {
				b.WriteString(sub.Get("text").String())
			}
		}
		return b.String()
	}
	return item.Get("text").String()
}

var _ = ext.Citation{}
