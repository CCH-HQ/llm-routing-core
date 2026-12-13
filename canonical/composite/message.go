// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package composite

import (
	"encoding/json"
	"errors"
	"fmt"

	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

const UnavailableToolOutputText = "The earlier tool result is not available."

type Message struct {
	Role v4.LanguageModelMessageRole

	System string

	User      []UserPart
	Assistant []AssistantPart
	Tool      []ToolPart

	ProviderOptions map[string]json.RawMessage
	Ext             *MessageExt
}

type UserPart struct {
	v4.LanguageModelMessageUserContent
	Ext *PartExt `json:"ext,omitempty"`
}

type AssistantPart struct {
	v4.LanguageModelMessageAssistantContent
	Ext *PartExt `json:"ext,omitempty"`
}

type ToolPart struct {
	v4.LanguageModelMessageToolContent
	Ext *PartExt `json:"ext,omitempty"`
}

type messageWire struct {
	Role            v4.LanguageModelMessageRole `json:"role"`
	Content         json.RawMessage             `json:"content"`
	ProviderOptions map[string]json.RawMessage  `json:"providerOptions,omitempty"`
	Ext             *MessageExt                 `json:"ext,omitempty"`
}

// MarshalJSON handles marshal JSON.
func (m Message) MarshalJSON() ([]byte, error) {
	content, err := m.encodeContent()
	if err != nil {
		return nil, err
	}
	return json.Marshal(messageWire{Role: m.Role, Content: content, ProviderOptions: m.ProviderOptions, Ext: m.Ext})
}

// UnmarshalJSON handles unmarshal JSON.
func (m *Message) UnmarshalJSON(b []byte) error {
	var w messageWire
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	out := Message{Role: w.Role, ProviderOptions: w.ProviderOptions, Ext: w.Ext}
	if err := out.decodeContent(w.Content); err != nil {
		return err
	}
	*m = out
	return nil
}

func (m *Message) decodeContent(raw json.RawMessage) error {
	if len(raw) == 0 {
		return fmt.Errorf("message(role=%s).content: required", m.Role)
	}
	var err error
	switch m.Role {
	case v4.LanguageModelMessageRoleSystem:
		err = json.Unmarshal(raw, &m.System)
	case v4.LanguageModelMessageRoleUser:
		err = json.Unmarshal(raw, &m.User)
	case v4.LanguageModelMessageRoleAssistant:
		err = json.Unmarshal(raw, &m.Assistant)
	case v4.LanguageModelMessageRoleTool:
		err = json.Unmarshal(raw, &m.Tool)
	default:
		return fmt.Errorf("message.role: unknown value %q", m.Role)
	}
	if err != nil {
		return fmt.Errorf("message(role=%s).content: %w", m.Role, err)
	}
	return nil
}

func (m Message) encodeContent() (json.RawMessage, error) {
	var v any
	switch m.Role {
	case v4.LanguageModelMessageRoleSystem:
		v = m.System
	case v4.LanguageModelMessageRoleUser:
		v = nonNil(m.User)
	case v4.LanguageModelMessageRoleAssistant:
		v = nonNil(m.Assistant)
	case v4.LanguageModelMessageRoleTool:
		v = nonNil(m.Tool)
	default:
		return nil, fmt.Errorf("message.role: unknown value %q", m.Role)
	}
	return json.Marshal(v)
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// Validate validates validate invariants.
func (m *Message) Validate() error {
	if m == nil {
		return nil
	}
	role := m.Role
	if !role.Valid() {
		return fmt.Errorf("message.role: unknown value %q", role)
	}
	for _, s := range []struct {
		role v4.LanguageModelMessageRole
		set  bool
	}{
		{v4.LanguageModelMessageRoleSystem, m.System != ""},
		{v4.LanguageModelMessageRoleUser, m.User != nil},
		{v4.LanguageModelMessageRoleAssistant, m.Assistant != nil},
		{v4.LanguageModelMessageRoleTool, m.Tool != nil},
	} {
		if s.set && s.role != role {
			return fmt.Errorf("message(role=%s): content for role %s is set", role, s.role)
		}
	}
	var err error
	switch role {
	case v4.LanguageModelMessageRoleUser:
		err = checkEach("message.content", m.User)
	case v4.LanguageModelMessageRoleAssistant:
		err = checkEach("message.content", m.Assistant)
	case v4.LanguageModelMessageRoleTool:
		err = checkEach("message.content", m.Tool)
	}
	if err != nil {
		return err
	}
	return check("message.ext", m.Ext)
}

// Validate validates validate invariants.
func (p *UserPart) Validate() error {
	if p == nil {
		return nil
	}
	if err := check("part", &p.LanguageModelMessageUserContent); err != nil {
		return err
	}
	return check("part.ext", p.Ext)
}

// Validate validates validate invariants.
func (p *AssistantPart) Validate() error {
	if p == nil {
		return nil
	}
	if err := check("part", &p.LanguageModelMessageAssistantContent); err != nil {
		return err
	}
	switch p.Type {
	case v4.LanguageModelMessageAssistantContentTypeFile, v4.LanguageModelMessageAssistantContentTypeReasoningFile:
		if _, err := p.FileData(); err != nil {
			return err
		}
	}
	return check("part.ext", p.Ext)
}

// Validate validates validate invariants.
func (p *ToolPart) Validate() error {
	if p == nil {
		return nil
	}
	if err := check("part", &p.LanguageModelMessageToolContent); err != nil {
		return err
	}
	return check("part.ext", p.Ext)
}

// FileData handles file data.
func (p *AssistantPart) FileData() (v4.SharedFileData, error) {
	var d v4.SharedFileData
	switch p.Type {
	case v4.LanguageModelMessageAssistantContentTypeFile, v4.LanguageModelMessageAssistantContentTypeReasoningFile:
	default:
		return d, fmt.Errorf("part(type=%s) has no file data", p.Type)
	}
	if len(p.Data) == 0 {
		return d, fmt.Errorf("part(type=%s).data: required", p.Type)
	}
	if err := json.Unmarshal(p.Data, &d); err != nil {
		return d, fmt.Errorf("part(type=%s).data: %w", p.Type, err)
	}
	if err := d.Validate(); err != nil {
		return d, fmt.Errorf("part(type=%s).data: %w", p.Type, err)
	}
	if p.Type == v4.LanguageModelMessageAssistantContentTypeReasoningFile &&
		d.Type != v4.SharedFileDataTypeData && d.Type != v4.SharedFileDataTypeURL {
		return d, fmt.Errorf("part(type=reasoning-file).data.type: %q is not allowed (data or url)", d.Type)
	}
	return d, nil
}

// SetFileData handles set file data.
func (p *AssistantPart) SetFileData(d v4.SharedFileData) error {
	if d.DataRef != nil {
		return errors.New("part.data: DataRef is not serialised; resolve it to base64 before SetFileData")
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	p.Data = raw
	return nil
}

// ToolResultContent handles tool result content.
func ToolResultContent(o *v4.LanguageModelToolResultOutput) ([]v4.LanguageModelToolResultOutputContentValue, error) {
	if o == nil || o.Type != v4.LanguageModelToolResultOutputTypeContent {
		return nil, errors.New("tool result output is not of type content")
	}
	var parts []v4.LanguageModelToolResultOutputContentValue
	if err := json.Unmarshal(o.Value, &parts); err != nil {
		return nil, fmt.Errorf("tool result output.value: %w", err)
	}
	if err := checkEach("tool result output.value", parts); err != nil {
		return nil, err
	}
	return parts, nil
}

// MessageFromV4 handles message from v4.
func MessageFromV4(m v4.LanguageModelMessage) (Message, error) {
	out := Message{Role: m.Role, ProviderOptions: m.ProviderOptions}
	if err := out.decodeContent(m.Content); err != nil {
		return Message{}, err
	}
	return out, nil
}

// V4 handles v4.
func (m Message) V4() (v4.LanguageModelMessage, error) {
	stripped := m
	stripped.User = stripPartExt(m.User, func(p UserPart) UserPart { p.Ext = nil; return p })
	stripped.Assistant = stripPartExt(m.Assistant, func(p AssistantPart) AssistantPart { p.Ext = nil; return p })
	stripped.Tool = stripPartExt(m.Tool, func(p ToolPart) ToolPart { p.Ext = nil; return p })
	content, err := stripped.encodeContent()
	if err != nil {
		return v4.LanguageModelMessage{}, err
	}
	return v4.LanguageModelMessage{Role: m.Role, Content: content, ProviderOptions: m.ProviderOptions}, nil
}

func stripPartExt[T any](parts []T, strip func(T) T) []T {
	if parts == nil {
		return nil
	}
	out := make([]T, len(parts))
	for i, p := range parts {
		out[i] = strip(p)
	}
	return out
}
