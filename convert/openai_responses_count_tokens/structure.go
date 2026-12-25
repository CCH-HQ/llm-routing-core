// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package openairesponsescounttokens provides OpenAI Responses input_tokens counting conversion primitives.
package openairesponsescounttokens

import (
	"github.com/tidwall/gjson"

	openairesponses "github.com/CCH-HQ/llm-routing-core/convert/openai_responses"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const pkgPath = "pkg/convert/openai_responses_count_tokens."

// EncodeRequest encodes a canonical token-count request into the OpenAI Responses input_tokens wire format.
func EncodeRequest(x *structure.Exchange) error {
	src, err := structure.TokenCountSource(x.Canonical)
	if err != nil {
		return err
	}
	for _, path := range []string{"toolChoice", "responseFormat", "reasoning", "providerOptions", "ext.ReasoningConfig"} {
		if v := x.Canonical.Get(path); v.Exists() && v.Type != gjson.Null && !src.Get(path).Exists() {
			if err := src.SetRaw(path, []byte(v.Raw)); err != nil {
				return err
			}
		}
	}
	inner := &structure.Exchange{
		Direction: x.Direction,
		Call:      x.Call,
		Canonical: src,
		Wire:      &structure.Wire{Body: []byte("{}"), Header: x.Wire.Header},
	}
	if err := openairesponses.OpenAI.ConvertInput(inner); err != nil {
		return err
	}
	if err := openairesponses.OpenAI.PrepareTools(inner); err != nil {
		return err
	}
	if err := openairesponses.OpenAI.PrepareToolChoice(inner); err != nil {
		return err
	}
	if err := openairesponses.OpenAI.ConvertResponseFormat(inner); err != nil {
		return err
	}
	if err := openairesponses.OpenAI.ApplyReasoning(inner); err != nil {
		return err
	}
	x.Warnings = append(x.Warnings, inner.Warnings...)
	parsed := gjson.ParseBytes(inner.Wire.Body)
	if err := x.Wire.Copy(parsed, "input", "instructions", "tools", "tool_choice", "parallel_tool_calls", "reasoning", "text"); err != nil {
		return err
	}
	if v := x.Canonical.Get("providerOptions.openai.truncation"); v.Type == gjson.String && v.Str != "" {
		if err := x.Wire.Set("truncation", v.Str); err != nil {
			return err
		}
	}
	if v := x.Canonical.Get("providerOptions.openai.parallelToolCalls"); v.IsBool() && !x.Wire.Get("parallel_tool_calls").Exists() {
		if err := x.Wire.Set("parallel_tool_calls", v.Bool()); err != nil {
			return err
		}
	}
	if v := firstString(x.Canonical, "ext.PreviousResponseID", "providerOptions.openai.previousResponseId"); v != "" {
		if err := x.Wire.Set("previous_response_id", v); err != nil {
			return err
		}
	}
	if v := firstString(x.Canonical, "ext.Conversation", "providerOptions.openai.conversation"); v != "" {
		if err := x.Wire.Set("conversation", map[string]any{"id": v}); err != nil {
			return err
		}
	}
	return nil
}

// DecodeRequest decodes an OpenAI Responses input_tokens wire request into canonical token-count form.
func DecodeRequest(x *structure.Exchange) error {
	decoded := &structure.Doc{JSON: []byte("{}")}
	inner := &structure.Exchange{
		Direction: x.Direction,
		Call:      x.Call,
		Canonical: decoded,
		Wire:      x.Wire,
	}
	if err := openairesponses.OpenAI.DecodeInput(inner); err != nil {
		return err
	}
	if err := openairesponses.OpenAI.DecodeTools(inner); err != nil {
		return err
	}
	if err := openairesponses.OpenAI.DecodeToolChoice(inner); err != nil {
		return err
	}
	if err := openairesponses.OpenAI.DecodeResponseFormat(inner); err != nil {
		return err
	}
	if err := openairesponses.OpenAI.DecodeReasoning(inner); err != nil {
		return err
	}
	model := x.Call.Model
	if model == "" {
		if m := x.Wire.Get("model"); m.Type == gjson.String {
			model = m.Str
		}
	}
	if err := structure.SetTokenCountRequest(x.Canonical, decoded, model); err != nil {
		return err
	}
	for _, path := range []string{"toolChoice", "responseFormat", "reasoning", "providerOptions", "ext.ReasoningConfig"} {
		if v := decoded.Get(path); v.Exists() && v.Type != gjson.Null {
			if err := x.Canonical.SetRaw(path, []byte(v.Raw)); err != nil {
				return err
			}
		}
	}
	if v := x.Wire.Get("truncation"); v.Type == gjson.String && v.Str != "" {
		if err := x.Canonical.Set("providerOptions.openai.truncation", v.Str); err != nil {
			return err
		}
	}
	if v := x.Wire.Get("parallel_tool_calls"); v.IsBool() {
		if err := x.Canonical.Set("providerOptions.openai.parallelToolCalls", v.Bool()); err != nil {
			return err
		}
	}
	if v := x.Wire.Get("previous_response_id"); v.Type == gjson.String && v.Str != "" {
		if err := x.Canonical.Set("ext.PreviousResponseID", v.Str); err != nil {
			return err
		}
	}
	if conv := x.Wire.Get("conversation"); conv.Exists() && conv.Type != gjson.Null {
		if id := conv.Get("id"); id.Type == gjson.String && id.Str != "" {
			if err := x.Canonical.Set("ext.Conversation", id.Str); err != nil {
				return err
			}
		} else if conv.Type == gjson.String && conv.Str != "" {
			if err := x.Canonical.Set("ext.Conversation", conv.Str); err != nil {
				return err
			}
		}
	}
	return nil
}

// DecodeResponse decodes an OpenAI Responses input_tokens wire response into canonical TokenCountResult.
func DecodeResponse(x *structure.Exchange) error {
	if v := x.Wire.Get("input_tokens"); v.Exists() && v.Type != gjson.Null {
		return x.Canonical.Set("ext.TokenCountResult.totalTokens", v.Int())
	}
	return nil
}

// EncodeResponse encodes canonical TokenCountResult into the OpenAI Responses input_tokens wire response.
func EncodeResponse(x *structure.Exchange) error {
	if v := x.Canonical.Get("ext.TokenCountResult.totalTokens"); v.Exists() && v.Type != gjson.Null {
		if err := x.Wire.Set("object", "response.input_tokens"); err != nil {
			return err
		}
		return x.Wire.Set("input_tokens", v.Int())
	}
	return nil
}

func firstString(doc *structure.Doc, paths ...string) string {
	for _, p := range paths {
		if v := doc.Get(p); v.Type == gjson.String && v.Str != "" {
			return v.Str
		}
	}
	return ""
}

// Register registers openai_responses_count_tokens structure handlers.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
}
