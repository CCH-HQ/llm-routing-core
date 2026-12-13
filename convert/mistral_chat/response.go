// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mistralchat

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// ParseUpstreamError parses upstream error from its wire or text representation.
func ParseUpstreamError(doc gjson.Result) (string, bool) {
	if doc.Get("object").String() == "error" {
		msg := doc.Get("message").String()
		if msg == "" {
			msg = doc.Raw
		}
		return msg, true
	}
	if e := doc.Get("error"); e.Exists() && e.Type != gjson.Null {
		if m := e.Get("message").String(); m != "" {
			return m, true
		}
		if e.Type == gjson.String {
			return e.Str, true
		}
		return e.Raw, true
	}
	if det := doc.Get("detail"); det.Exists() && det.Type != gjson.Null {
		if det.Type == gjson.String && det.Str != "" {
			return det.Str, true
		}
		if det.IsArray() {
			var parts []string
			for _, item := range det.Array() {
				if m := item.Get("msg").String(); m != "" {
					parts = append(parts, m)
				}
			}
			if len(parts) > 0 {
				return strings.Join(parts, "; "), true
			}
			return det.Raw, true
		}
	}
	return "", false
}

// MapFinishReason handles map finish reason.
func MapFinishReason(raw string) v4.LanguageModelFinishReasonUnified {
	switch raw {
	case "stop":
		return v4.LanguageModelFinishReasonUnifiedStop
	case "length", "model_length":
		return v4.LanguageModelFinishReasonUnifiedLength
	case "tool_calls":
		return v4.LanguageModelFinishReasonUnifiedToolCalls
	case "error":
		return v4.LanguageModelFinishReasonUnifiedError
	case "content_filter":
		return v4.LanguageModelFinishReasonUnifiedContentFilter
	}
	return v4.LanguageModelFinishReasonUnifiedOther
}

func wireFinishReason(u v4.LanguageModelFinishReasonUnified) string {
	switch u {
	case v4.LanguageModelFinishReasonUnifiedLength:
		return "length"
	case v4.LanguageModelFinishReasonUnifiedToolCalls:
		return "tool_calls"
	case v4.LanguageModelFinishReasonUnifiedContentFilter:
		return "content_filter"
	case v4.LanguageModelFinishReasonUnifiedError:
		return "error"
	default:
		return "stop"
	}
}

// DecodeResponseContent decodes response content from wire format.
func DecodeResponseContent(x *structure.Exchange) error {
	doc := gjson.ParseBytes(x.Wire.Bytes())
	if msg, isErr := ParseUpstreamError(doc); isErr {
		return fmt.Errorf("mistral upstream error: %s", msg)
	}
	choice := doc.Get("choices.0")
	if !choice.Exists() {
		return fmt.Errorf("mistral response did not contain choices")
	}
	msg := choice.Get("message")
	var out []composite.Content
	lastText := -1

	c := msg.Get("content")
	if c.Type == gjson.String && c.Str != "" {
		out = append(out, composite.Content{LanguageModelContent: v4.LanguageModelContent{
			Type: v4.LanguageModelContentTypeText,
			Text: structure.Ptr(c.Str),
		}})
	} else if c.IsArray() {
		for _, chunk := range c.Array() {
			switch chunk.Get("type").String() {
			case "thinking":
				txt := extractThinkingChunkText(chunk)
				item := composite.Content{LanguageModelContent: v4.LanguageModelContent{
					Type: v4.LanguageModelContentTypeReasoning,
					Text: structure.Ptr(txt),
				}}
				if sig := chunk.Get("signature"); sig.Type == gjson.String && sig.Str != "" {
					if raw, err := structure.MarshalRaw(map[string]string{"signature": sig.Str}); err == nil {
						item.ProviderMetadata = map[string]json.RawMessage{namespace: raw}
					}
				}
				out = append(out, item)
			case "text", "":
				if t := chunk.Get("text").String(); t != "" {
					lastText = len(out)
					out = append(out, composite.Content{LanguageModelContent: v4.LanguageModelContent{
						Type: v4.LanguageModelContentTypeText,
						Text: structure.Ptr(t),
					}})
				}
			case "reference":
				if lastText >= 0 && out != nil && lastText < len(out) {
					if out[lastText].Ext == nil {
						out[lastText].Ext = &composite.PartExt{}
					}
					out[lastText].Ext.Citation = append(out[lastText].Ext.Citation, ext.Citation{
						Native: json.RawMessage(chunk.Raw),
					})
				}
			case "document_url":
				u := chunk.Get("document_url").String()
				if u != "" {
					out = append(out, composite.Content{LanguageModelContent: v4.LanguageModelContent{
						Type:       v4.LanguageModelContentTypeSource,
						SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeURL),
						ID:         structure.Ptr(structure.GenerateID()),
						URL:        structure.Ptr(u),
						Title:      optStr(chunk.Get("document_name")),
					}})
				}
			}
		}
	}
	seenIDs := map[string]bool{}
	for _, tc := range msg.Get("tool_calls").Array() {
		id := tc.Get("id").String()
		if id == "" || seenIDs[id] {
			id, _ = NormalizeToolCallID(structure.GenerateID(), nil)
		}
		seenIDs[id] = true
		argStr := normalizeMistralToolArguments(tc.Get("function.arguments"))
		name := tc.Get("function.name").String()
		if restored := restoredToolNamesFromCall(x.Call)[name]; restored != "" {
			name = restored
		}
		out = append(out, composite.Content{LanguageModelContent: v4.LanguageModelContent{
			Type:       v4.LanguageModelContentTypeToolCall,
			ToolCallID: structure.Ptr(id),
			ToolName:   structure.Ptr(name),
			Input:      structure.Ptr(argStr),
		}})
	}
	if out == nil {
		out = []composite.Content{}
	}
	return x.Canonical.SetContent(out)
}

func normalizeMistralToolArguments(args gjson.Result) string {
	switch {
	case args.IsObject():
		return args.Raw
	case args.Type == gjson.String:
		trimmed := strings.TrimSpace(args.Str)
		if trimmed == "" || trimmed == "null" {
			return "{}"
		}
		if !gjson.Valid(trimmed) {
			if b, err := json.Marshal(args.Str); err == nil {
				return string(b)
			}
		}
		return trimmed
	default:
		return "{}"
	}
}

func optStr(v gjson.Result) *string {
	if v.Type == gjson.String && v.Str != "" {
		return structure.Ptr(v.Str)
	}
	return nil
}

// EncodeResponseContent encodes response content into wire format.
func EncodeResponseContent(x *structure.Exchange) error {
	content, _, err := x.Canonical.Content()
	if err != nil {
		return err
	}
	var chunks []contentChunk
	var plainText strings.Builder
	hasThinking := false
	var calls []outToolCall
	usedIDs := map[string]string{}

	for _, c := range content {
		switch c.Type {
		case v4.LanguageModelContentTypeReasoning:
			txt := structure.Deref(c.Text)
			sig := structure.ProviderOption(c.ProviderMetadata, "signature", namespace).String()
			if txt != "" || sig != "" {
				hasThinking = true
				tc := contentChunk{Type: "thinking", Signature: sig}
				if txt != "" {
					tc.Thinking = []thinkingText{{Type: "text", Text: txt}}
				}
				chunks = append(chunks, tc)
			}
		case v4.LanguageModelContentTypeText:
			txt := structure.Deref(c.Text)
			plainText.WriteString(txt)
			if txt != "" {
				chunks = append(chunks, contentChunk{Type: "text", Text: structure.Ptr(txt)})
			}
			if c.Ext != nil {
				for _, cit := range c.Ext.Citation {
					if len(cit.Native) > 0 && gjson.GetBytes(cit.Native, "type").String() == "reference" {
						chunks = append(chunks, contentChunk{
							Type:         "reference",
							ReferenceIDs: json.RawMessage(gjson.GetBytes(cit.Native, "reference_ids").Raw),
						})
					}
				}
			}
		case v4.LanguageModelContentTypeToolCall:
			if structure.Deref(c.ProviderExecuted) {
				continue
			}
			id, _ := NormalizeToolCallID(structure.Deref(c.ToolCallID), usedIDs)
			inp := strings.TrimSpace(structure.Deref(c.Input))
			if inp == "" || inp == "null" {
				inp = "{}"
			}
			calls = append(calls, outToolCall{
				ID:   id,
				Type: "function",
				Function: outFunction{
					Name:      clientToolName(structure.Deref(c.ToolName)),
					Arguments: inp,
				},
			})
		}
	}

	msg := map[string]any{"role": "assistant"}
	switch {
	case hasThinking:
		msg["content"] = chunks
	case len(calls) > 0 && plainText.Len() == 0:
		msg["content"] = nil
	default:
		msg["content"] = plainText.String()
	}
	if len(calls) > 0 {
		msg["tool_calls"] = calls
	}

	if !x.Wire.Get("id").Exists() {
		_ = x.Wire.Set("id", "cmpl-"+structure.GenerateID())
	}
	_ = x.Wire.Set("object", "chat.completion")
	if !x.Wire.Get("model").Exists() {
		_ = x.Wire.Set("model", x.Call.Model)
	}
	if !x.Wire.Get("created").Exists() {
		_ = x.Wire.Set("created", time.Now().Unix())
	}
	_ = x.Wire.Set("choices.0.index", 0)
	return x.Wire.Set("choices.0.message", msg)
}

// DecodeUsage decodes usage from wire format.
func DecodeUsage(x *structure.Exchange) error {
	u := x.Wire.Get("usage")
	if !u.IsObject() {
		return nil
	}
	inTotal := max(u.Get("prompt_tokens").Int(), 0)
	cached := max(u.Get("prompt_tokens_details.cached_tokens").Int(), 0)
	noCache := max(inTotal-cached, 0)
	outTotal := max(u.Get("completion_tokens").Int(), 0)
	var usage v4.LanguageModelUsage
	usage.InputTokens.Total = structure.Ptr(inTotal)
	usage.InputTokens.NoCache = structure.Ptr(noCache)
	usage.InputTokens.CacheRead = structure.Ptr(cached)
	usage.OutputTokens.Total = structure.Ptr(outTotal)
	usage.OutputTokens.Text = structure.Ptr(outTotal)
	usage.Raw = json.RawMessage(u.Raw)
	return x.Canonical.Set("usage", usage)
}

// EncodeUsage encodes usage into wire format.
func EncodeUsage(x *structure.Exchange) error {
	var u v4.LanguageModelUsage
	if raw := x.Canonical.Get("usage"); raw.IsObject() {
		_ = json.Unmarshal([]byte(raw.Raw), &u)
	}
	inTotal := max(structure.Deref(u.InputTokens.Total), 0)
	outTotal := max(structure.Deref(u.OutputTokens.Total), 0)
	cached := max(structure.Deref(u.InputTokens.CacheRead), 0)
	total := int64(math.MaxInt64)
	if inTotal <= math.MaxInt64-outTotal {
		total = inTotal + outTotal
	}
	wireUsage := map[string]any{
		"prompt_tokens":     inTotal,
		"completion_tokens": outTotal,
		"total_tokens":      total,
	}
	if cached > 0 {
		wireUsage["prompt_tokens_details"] = map[string]any{"cached_tokens": cached}
	}
	return x.Wire.Set("usage", wireUsage)
}

// DecodeFinishReason decodes finish reason from wire format.
func DecodeFinishReason(x *structure.Exchange) error {
	raw := x.Wire.Get("choices.0.finish_reason").String()
	fr := v4.LanguageModelFinishReason{
		Unified: MapFinishReason(raw),
	}
	if raw != "" {
		fr.Raw = structure.Ptr(raw)
	}
	return x.Canonical.Set("finishReason", fr)
}

// EncodeFinishReason encodes finish reason into wire format.
func EncodeFinishReason(x *structure.Exchange) error {
	var fr v4.LanguageModelFinishReason
	if raw := x.Canonical.Get("finishReason"); raw.IsObject() {
		_ = json.Unmarshal([]byte(raw.Raw), &fr)
	}
	return x.Wire.Set("choices.0.finish_reason", wireFinishReason(fr.Unified))
}

// DecodeResponseTimestamp decodes response timestamp from wire format.
func DecodeResponseTimestamp(x *structure.Exchange) error {
	created := x.Wire.Get("created")
	if ts, ok := structure.UnixTimestamp(created); ok && created.Int() != 0 {
		return x.Canonical.Set("response.timestamp", ts)
	}
	return nil
}

// EncodeResponseTimestamp encodes response timestamp into wire format.
func EncodeResponseTimestamp(x *structure.Exchange) error {
	created := time.Now().Unix()
	if ts := x.Canonical.Get("response.timestamp"); ts.Exists() {
		if t, err := time.Parse(time.RFC3339Nano, ts.String()); err == nil {
			created = t.Unix()
		}
	}
	return x.Wire.Set("created", created)
}

// DecodeProviderMetadata decodes provider metadata from wire format.
func DecodeProviderMetadata(x *structure.Exchange) error {
	md := map[string]any{}
	if pas := x.Wire.Get("usage.prompt_audio_seconds"); pas.Type == gjson.Number {
		md["promptAudioSeconds"] = pas.Float()
	}
	if st := x.Wire.Get("service_tier"); st.Type == gjson.String && st.Str != "" {
		md["serviceTier"] = st.Str
	}
	if len(md) == 0 {
		return nil
	}
	return x.Canonical.Set("providerMetadata."+namespace, md)
}

// EncodeProviderMetadata encodes provider metadata into wire format.
func EncodeProviderMetadata(x *structure.Exchange) error {
	if st := x.Canonical.Get("providerMetadata." + namespace + ".serviceTier"); st.Type == gjson.String && st.Str != "" {
		return x.Wire.Set("service_tier", st.Str)
	}
	return nil
}
