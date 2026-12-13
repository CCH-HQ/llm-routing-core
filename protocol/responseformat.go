package protocol

import (
	"encoding/json"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

// ParseOpenAIResponseFormat parses open ai response format from its wire or text representation.
func ParseOpenAIResponseFormat(raw json.RawMessage) *canonical.ResponseFormat {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}

	var direct canonical.ResponseFormat
	if sonic.Unmarshal(raw, &direct) == nil && direct.Type != "" {
		if direct.Type != "json_schema" || direct.Name != "" || direct.Strict || len(direct.Schema) > 0 {
			return &direct
		}
	}

	var nested struct {
		Format json.RawMessage `json:"format"`
	}
	if sonic.Unmarshal(raw, &nested) == nil && len(nested.Format) > 0 {
		return ParseOpenAIResponseFormat(nested.Format)
	}

	var envelope struct {
		Type       string `json:"type"`
		JSONSchema *struct {
			Name   string         `json:"name"`
			Schema map[string]any `json:"schema"`
			Strict bool           `json:"strict"`
		} `json:"json_schema"`
	}
	if sonic.Unmarshal(raw, &envelope) != nil || envelope.Type == "" {
		return nil
	}
	rf := &canonical.ResponseFormat{Type: envelope.Type}
	if envelope.JSONSchema != nil {
		rf.Name = envelope.JSONSchema.Name
		rf.Strict = envelope.JSONSchema.Strict
		rf.Schema = envelope.JSONSchema.Schema
	}
	return rf
}

const DefaultJSONSchemaName = "response"

// EncodeOpenAIChatResponseFormat encodes open ai chat response format into wire format.
func EncodeOpenAIChatResponseFormat(rf *canonical.ResponseFormat) any {
	if rf == nil || rf.Type == "" {
		return nil
	}
	if rf.Type != "json_schema" {
		return map[string]any{"type": rf.Type}
	}
	return map[string]any{
		"type": "json_schema",
		"json_schema": map[string]any{
			"name":   jsonSchemaName(rf),
			"schema": rf.Schema,
			"strict": rf.Strict,
		},
	}
}

// EncodeOpenAIResponsesTextFormat encodes open ai responses text format into wire format.
func EncodeOpenAIResponsesTextFormat(rf *canonical.ResponseFormat) any {
	if rf == nil || rf.Type == "" {
		return nil
	}
	if rf.Type != "json_schema" {
		return map[string]any{"type": rf.Type}
	}
	return map[string]any{
		"type":   "json_schema",
		"name":   jsonSchemaName(rf),
		"schema": rf.Schema,
		"strict": rf.Strict,
	}
}

func jsonSchemaName(rf *canonical.ResponseFormat) string {
	if rf.Name != "" {
		return rf.Name
	}
	return DefaultJSONSchemaName
}
