// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package xairesponses

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func option(po map[string]json.RawMessage, key string) gjson.Result {
	return gjson.GetBytes(po[namespace], key)
}

func stringify(v any) string {
	s, err := structure.JSONStringify(v)
	if err != nil {
		panic("xairesponses: " + err.Error())
	}
	return s
}

func imageURL(p composite.UserPart) string {
	if p.Data.Type == v4.SharedFileDataTypeURL {
		return structure.Deref(p.Data.URL)
	}
	return structure.DataURL(structure.Deref(p.MediaType), p.Data.Data)
}

func inlineFile(data, mediaType, filename string, index int) structure.Object {
	if filename == "" {
		filename = structure.PartFilename(index, mediaType)
	}
	return structure.Object{{Key: "type", Value: "input_file"}, {Key: "filename", Value: filename}, {Key: "file_data", Value: data}, {Key: "mime_type", Value: mediaType}}
}

// ConvertInput handles convert input.
func ConvertInput(x *structure.Exchange) error {
	prompt, _, err := x.Canonical.Prompt()
	if err != nil {
		return err
	}
	input := []structure.Object{}
	for _, m := range prompt {
		switch m.Role {
		case v4.LanguageModelMessageRoleSystem:
			input = append(input, structure.Object{{Key: "role", Value: "system"}, {Key: "content", Value: m.System}})
		case v4.LanguageModelMessageRoleUser:
			parts := []structure.Object{}
			for i, p := range m.User {
				switch p.Type {
				case v4.LanguageModelMessageUserContentTypeText:
					parts = append(parts, structure.Object{{Key: "type", Value: "input_text"}, {Key: "text", Value: structure.Deref(p.Text)}})
				case v4.LanguageModelMessageUserContentTypeFile:
					if p.Data == nil {
						return fmt.Errorf("file part without data")
					}
					switch p.Data.Type {
					case v4.SharedFileDataTypeReference:
						id, ok := p.Data.Reference[namespace]
						if !ok {
							return &structure.UnsupportedError{Field: "file", Reason: "file reference has no xai entry"}
						}
						parts = append(parts, structure.Object{{Key: "type", Value: "input_file"}, {Key: "file_id", Value: id}})
					case v4.SharedFileDataTypeText:
						return &structure.UnsupportedError{Field: "file", Reason: "'text file parts' functionality not supported."}
					default:
						if structure.TopLevelMediaType(structure.Deref(p.MediaType)) == "image" {
							img := structure.Object{{Key: "type", Value: "input_image"}, {Key: "image_url", Value: imageURL(p)}}
							if d := option(p.ProviderOptions, "imageDetail"); d.Exists() && d.Type != gjson.Null {
								img = append(img, structure.Field{Key: "detail", Value: d})
							}
							parts = append(parts, img)
						} else if p.Data.Type == v4.SharedFileDataTypeURL {
							parts = append(parts, structure.Object{{Key: "type", Value: "input_file"}, {Key: "file_url", Value: structure.Deref(p.Data.URL)}})
						} else if top := structure.TopLevelMediaType(structure.Deref(p.MediaType)); top == "audio" || top == "video" {

							return &structure.UnsupportedError{Field: "file", Reason: fmt.Sprintf("'file part media type %s as inline data (xAI file inputs are text-based formats and PDF)' functionality not supported.", structure.Deref(p.MediaType))}
						} else {
							parts = append(parts, inlineFile(p.Data.Data, structure.Deref(p.MediaType), structure.Deref(p.Filename), i))
						}
					}
				}
			}
			input = append(input, structure.Object{{Key: "role", Value: "user"}, {Key: "content", Value: parts}})
		case v4.LanguageModelMessageRoleAssistant:
			for _, p := range m.Assistant {
				itemID := option(p.ProviderOptions, "itemId")
				switch p.Type {
				case v4.LanguageModelMessageAssistantContentTypeText:
					msg := structure.Object{{Key: "role", Value: "assistant"}, {Key: "content", Value: structure.Deref(p.Text)}, {Key: "id", Value: structure.Omit}}
					if itemID.Type == gjson.String {
						msg[2].Value = itemID.Str
					}
					input = append(input, msg)
				case v4.LanguageModelMessageAssistantContentTypeToolCall:
					if structure.Deref(p.ProviderExecuted) {
						continue
					}
					id := structure.Deref(p.ToolCallID)
					if itemID.Type == gjson.String {
						id = itemID.Str
					}

					args := gjson.ParseBytes(p.Input)
					arguments := args.Str
					switch {
					case structure.IsFreeformToolCall(p.ProviderOptions):

						arguments = string(structure.FreeformToolArguments(p.Input))
					case args.Type != gjson.String:
						arguments = stringify(args)
					}
					input = append(input, structure.Object{
						{Key: "type", Value: "function_call"}, {Key: "id", Value: id}, {Key: "call_id", Value: structure.Deref(p.ToolCallID)},
						{Key: "name", Value: structure.Deref(p.ToolName)}, {Key: "arguments", Value: arguments}, {Key: "status", Value: "completed"},
					})
				case v4.LanguageModelMessageAssistantContentTypeToolResult:
				case v4.LanguageModelMessageAssistantContentTypeReasoning:
					enc := option(p.ProviderOptions, "reasoningEncryptedContent")
					if itemID.Type != gjson.String && enc.Type != gjson.String {
						x.Warn(structure.Warning{Type: "other", Message: "Reasoning parts without itemId or encrypted content cannot be sent back to xAI. Skipping."})
						continue
					}
					idStr := itemID.String()
					if idStr != "" && len(input) > 0 {
						merged := false
						for idx := len(input) - 1; idx >= 0; idx-- {
							prev := input[idx]
							if objectStringField(prev, "type") != "reasoning" || objectStringField(prev, "id") != idStr {
								continue
							}
							if t := structure.Deref(p.Text); t != "" {
								prev = appendReasoningSummary(prev, structure.Object{{Key: "type", Value: "summary_text"}, {Key: "text", Value: t}})
							}
							if enc.Type == gjson.String && objectStringField(prev, "encrypted_content") == "" {
								prev = append(prev, structure.Field{Key: "encrypted_content", Value: enc.Str})
							}
							input[idx] = prev
							merged = true
							break
						}
						if merged {
							continue
						}
					}
					summary := []structure.Object{}
					if t := structure.Deref(p.Text); t != "" {
						summary = append(summary, structure.Object{{Key: "type", Value: "summary_text"}, {Key: "text", Value: t}})
					}
					item := structure.Object{{Key: "type", Value: "reasoning"}, {Key: "id", Value: idStr}, {Key: "summary", Value: summary}, {Key: "status", Value: "completed"}}
					if enc.Type == gjson.String {
						item = append(item, structure.Field{Key: "encrypted_content", Value: enc.Str})
					}
					input = append(input, item)
				case v4.LanguageModelMessageAssistantContentTypeCustom:

					text := option(p.ProviderOptions, "itemJSON")
					raw := gjson.Parse(text.Str)
					if !strings.HasPrefix(structure.Deref(p.Kind), namespace+".") || text.Type != gjson.String || !gjson.Valid(text.Str) || !raw.IsObject() {
						x.Warn(structure.Warning{Type: "other", Message: fmt.Sprintf("xAI Responses API does not support %s in assistant messages", p.Type)})
						continue
					}
					item := structure.Object{}
					raw.ForEach(func(key, value gjson.Result) bool {
						item = append(item, structure.Field{Key: key.Str, Value: value})
						return true
					})
					input = append(input, item)
				default:
					x.Warn(structure.Warning{Type: "other", Message: fmt.Sprintf("xAI Responses API does not support %s in assistant messages", p.Type)})
				}
			}
		case v4.LanguageModelMessageRoleTool:
			for _, p := range m.Tool {
				if p.Type != v4.LanguageModelMessageToolContentTypeToolResult || p.Output == nil {
					continue
				}
				input = append(input, structure.Object{{Key: "type", Value: "function_call_output"}, {Key: "call_id", Value: structure.Deref(p.ToolCallID)}, {Key: "output", Value: toolOutput(p.Output)}})
			}
		default:
			x.Warn(structure.Warning{Type: "other", Message: "unsupported message role"})
		}
	}
	return x.Wire.SetRaw("input", []byte(stringify(input)))
}

func toolOutput(o *v4.LanguageModelToolResultOutput) any {
	v := gjson.ParseBytes(o.Value)
	switch o.Type {
	case v4.LanguageModelToolResultOutputTypeText, v4.LanguageModelToolResultOutputTypeErrorText:
		return v.String()
	case v4.LanguageModelToolResultOutputTypeExecutionDenied:
		if o.Reason != nil {
			return *o.Reason
		}
		return "tool execution denied"
	case v4.LanguageModelToolResultOutputTypeJSON, v4.LanguageModelToolResultOutputTypeErrorJSON:
		return stringify(v)
	case v4.LanguageModelToolResultOutputTypeContent:
		out := []structure.Object{}
		for i, it := range v.Array() {
			switch it.Get("type").String() {
			case "text":
				out = append(out, structure.Object{{Key: "type", Value: "input_text"}, {Key: "text", Value: it.Get("text")}})
			case "file":
				mt := it.Get("mediaType").String()
				dt := it.Get("data.type").String()
				if dt != "data" && dt != "url" {
					continue
				}
				if structure.TopLevelMediaType(mt) != "image" {
					if dt == "url" {
						out = append(out, structure.Object{{Key: "type", Value: "input_file"}, {Key: "file_url", Value: it.Get("data.url")}})
					} else {
						out = append(out, inlineFile(it.Get("data.data").String(), mt, it.Get("filename").String(), i))
					}
					continue
				}
				url := it.Get("data.url").String()
				if dt == "data" {
					url = structure.DataURL(mt, it.Get("data.data").String())
				}
				out = append(out, structure.Object{{Key: "type", Value: "input_image"}, {Key: "image_url", Value: url}})
			}
		}
		return out
	}
	return ""
}

func objectStringField(obj structure.Object, key string) string {
	for _, f := range obj {
		if f.Key == key {
			if s, ok := f.Value.(string); ok {
				return s
			}
		}
	}
	return ""
}

func appendReasoningSummary(obj structure.Object, entry structure.Object) structure.Object {
	for i, f := range obj {
		if f.Key == "summary" {
			if existing, ok := f.Value.([]structure.Object); ok {
				obj[i].Value = append(existing, entry)
				return obj
			}
		}
	}
	return append(obj, structure.Field{Key: "summary", Value: []structure.Object{entry}})
}
