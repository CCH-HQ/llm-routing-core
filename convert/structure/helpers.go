// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"github.com/bytedance/sonic"
	sonicencoder "github.com/bytedance/sonic/encoder"
	"unicode/utf8"

	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

const idAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// GenerateID handles generate ID.
func GenerateID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("structure: crypto/rand: " + err.Error())
	}
	for i := range b {
		b[i] = idAlphabet[int(b[i])%len(idAlphabet)]
	}
	return string(b[:])
}

// ParseDataURL parses data URL from its wire or text representation.
func ParseDataURL(s string) (mediaType, data string, ok bool) {
	rest, found := strings.CutPrefix(s, "data:")
	if !found {
		return "", "", false
	}
	meta, payload, found := strings.Cut(rest, ",")
	if !found {
		return "", "", false
	}
	mt, enc, _ := strings.Cut(meta, ";")
	if enc != "base64" {
		return "", "", false
	}
	return mt, payload, true
}

// DataURL handles data URL.
func DataURL(mediaType, base64Data string) string {
	return "data:" + mediaType + ";base64," + base64Data
}

// TopLevelMediaType handles top level media type.
func TopLevelMediaType(mediaType string) string {
	top, _, _ := strings.Cut(mediaType, "/")
	return top
}

// ProviderOption handles provider option.
func ProviderOption(providerOptions map[string]json.RawMessage, key string, namespaces ...string) gjson.Result {
	for _, ns := range namespaces {
		raw, ok := providerOptions[ns]
		if !ok {
			continue
		}
		if v := gjson.GetBytes(raw, key); v.Exists() && v.Type != gjson.Null {
			return v
		}
	}
	return gjson.Result{}
}

const FeatureToolArgumentsVerbatim = "toolCallArguments.verbatim"

const FeatureToolArgumentsWrapped = "toolCallArguments.wrapped"

const ToolArgumentsWrapperKey = "input"

// ToolArgumentsInput handles tool arguments input.
func ToolArgumentsInput(s string) (input json.RawMessage, verbatim bool) {
	if strings.TrimSpace(s) == "" {
		return json.RawMessage("{}"), false
	}
	if v := gjson.Parse(s); gjson.Valid(s) && v.IsObject() {
		return json.RawMessage(s), false
	}
	return marshalText(s), true
}

func marshalText(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic("structure: marshal text: " + err.Error())
	}
	return b
}

// SerializeToolInput handles serialize tool input.
func SerializeToolInput(input json.RawMessage) string {
	v := gjson.ParseBytes(input)
	switch {
	case v.IsObject():
		return v.Raw
	case v.Type == gjson.String:
		return v.Str
	default:
		return "{}"
	}
}

// FreeformToolArguments handles freeform tool arguments.
func FreeformToolArguments(input json.RawMessage) json.RawMessage {
	v := gjson.ParseBytes(input)
	text := v.Raw
	if v.Type == gjson.String {
		text = v.Str
	}
	return marshalText(map[string]string{ToolArgumentsWrapperKey: text})
}

func IsFreeformToolCall(providerOptions map[string]json.RawMessage) bool {
	return ProviderOption(providerOptions, "custom", "openai").Bool()
}

// DecodeToolSchema decodes tool schema from wire format.
func DecodeToolSchema(raw gjson.Result) (schema *v4.JSONSchema7, dropped []string) {
	if !raw.Exists() || raw.Type == gjson.Null {
		raw = gjson.Parse(`{"type":"object","properties":{}}`)
	}
	if !raw.IsObject() {
		return &v4.JSONSchema7{Type: json.RawMessage(`"object"`), Properties: json.RawMessage(`{}`)}, []string{"$"}
	}
	var whole v4.JSONSchema7
	if err := json.Unmarshal([]byte(raw.Raw), &whole); err == nil {
		return &whole, nil
	}
	kept := map[string]json.RawMessage{}
	raw.ForEach(func(k, v gjson.Result) bool {
		var probe v4.JSONSchema7
		if err := json.Unmarshal(marshalText(map[string]json.RawMessage{k.String(): json.RawMessage(v.Raw)}), &probe); err != nil {
			dropped = append(dropped, k.String())
			return true
		}
		kept[k.String()] = json.RawMessage(v.Raw)
		return true
	})
	var out v4.JSONSchema7
	if err := json.Unmarshal(marshalText(kept), &out); err != nil {
		panic("structure: decode tool schema from fields that each decode: " + err.Error())
	}
	return &out, dropped
}

// ToolInputObject handles tool input object.
func ToolInputObject(input json.RawMessage) (object json.RawMessage, wrapped bool) {
	v := gjson.ParseBytes(input)
	switch {
	case v.IsObject():
		return json.RawMessage(v.Raw), false
	case v.Type == gjson.String:
		if inner := gjson.Parse(v.Str); gjson.Valid(v.Str) && inner.IsObject() {
			return json.RawMessage(v.Str), false
		}
		return marshalText(map[string]string{ToolArgumentsWrapperKey: v.Str}), true
	default:
		return json.RawMessage("{}"), false
	}
}

// UnixTimestamp handles unix timestamp.
func UnixTimestamp(v gjson.Result) (t time.Time, ok bool) {
	if v.Type != gjson.Number {
		return time.Time{}, false
	}
	return time.Unix(v.Int(), 0).UTC(), true
}

// ResponseModel handles response model.
func ResponseModel(evt *composite.StreamEvent) string {
	if evt.ModelID != nil && *evt.ModelID != "" {
		return *evt.ModelID
	}
	if evt.Ext != nil && evt.Ext.ResponseFacts != nil {
		return Deref(evt.Ext.ResponseFacts.FinalModel)
	}
	return ""
}

func ProviderExecuted(evt *composite.StreamEvent) bool {
	return Deref(evt.ProviderExecuted) || (evt.Ext != nil && evt.Ext.ServerToolCall != nil)
}

// Ptr handles ptr.
func Ptr[T any](v T) *T { return &v }

// NonEmpty handles non empty.
func NonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Deref handles deref.
func Deref[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

// MarshalRaw handles marshal raw.
func MarshalRaw(v any) ([]byte, error) {
	b, err := rawEncoder.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("structure: marshal: %w", err)
	}
	return stdIfInvalid(b, v)
}

func stdIfInvalid(out []byte, v any) ([]byte, error) {
	if utf8.Valid(out) {
		return out, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("structure: marshal: %w", err)
	}
	return b, nil
}

type TextJoin struct {
	first string
	b     strings.Builder
	parts int
}

// WriteString handles write string.
func (j *TextJoin) WriteString(s string) {
	switch j.parts {
	case 0:
		j.first = s
	case 1:
		j.b.Grow(len(j.first) + len(s))
		j.b.WriteString(j.first)
		j.b.WriteString(s)
	default:
		j.b.WriteString(s)
	}
	j.parts++
}

// Len handles len.
func (j *TextJoin) Len() int {
	if j.parts <= 1 {
		return len(j.first)
	}
	return j.b.Len()
}

// String returns the string representation.
func (j *TextJoin) String() string {
	if j.parts <= 1 {
		return j.first
	}
	return j.b.String()
}

// RawArray handles raw array.
func RawArray(items []json.RawMessage) []byte {
	size := 2
	for _, it := range items {
		size += len(it) + 1
	}
	out := make([]byte, 0, size)
	out = append(out, '[')
	for i, it := range items {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, it...)
	}
	return append(out, ']')
}

// MarshalTrusted handles marshal trusted.
func MarshalTrusted(v any) ([]byte, error) {
	b, err := trustedEncoder.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("structure: marshal: %w", err)
	}
	return stdIfInvalid(b, v)
}

// MarshalPrompt handles marshal prompt.
func MarshalPrompt(v any, size int) ([]byte, error) {
	buf := make([]byte, 0, size+size/8+4096)
	if err := sonicencoder.EncodeInto(&buf, v, promptOptions); err != nil {
		return nil, fmt.Errorf("structure: marshal: %w", err)
	}
	return stdIfInvalid(buf, v)
}

const promptOptions = sonicencoder.SortMapKeys | sonicencoder.NoValidateJSONMarshaler | sonicencoder.NoEncoderNewline

var trustedEncoder = sonic.Config{
	EscapeHTML:              true,
	SortMapKeys:             true,
	NoValidateJSONMarshaler: true,
	NoEncoderNewline:        true,
}.Froze()

var rawEncoder = sonic.Config{
	EscapeHTML:       true,
	SortMapKeys:      true,
	CompactMarshaler: true,
	NoEncoderNewline: true,
}.Froze()

// ToolErrorText handles tool error text.
func ToolErrorText(value json.RawMessage) (string, error) {
	var buf bytes.Buffer
	buf.WriteString(`{"error":`)
	if err := json.Compact(&buf, value); err != nil {
		return "", fmt.Errorf("structure: tool error value: %w", err)
	}
	buf.WriteString("}")
	return buf.String(), nil
}

func CompleteArguments(args string) bool {
	s := strings.TrimSpace(args)
	return s != "" && s[0] == '{' && gjson.Valid(s)
}
