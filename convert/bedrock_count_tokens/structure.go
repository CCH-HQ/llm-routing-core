// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package bedrockcounttokens provides Amazon Bedrock Runtime CountTokens conversion primitives.
package bedrockcounttokens

import (
	"github.com/tidwall/gjson"

	bedrockconverse "github.com/CCH-HQ/llm-routing-core/convert/bedrock_converse"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	codecID = "bedrock_count_tokens"
	pkgPath = "pkg/convert/bedrock_count_tokens."
)

// EncodeRequest encodes a canonical token-count request into the Amazon Bedrock CountTokens wire format:
// {"input": {"converse": {"messages": [...], "system": [...], "toolConfig": {...}, "additionalModelRequestFields": {...}}}}.
func EncodeRequest(x *structure.Exchange) error {
	src, err := structure.TokenCountSource(x.Canonical)
	if err != nil {
		return err
	}
	if choice := x.Canonical.Get("toolChoice"); choice.Exists() && choice.Type != gjson.Null {
		if err := src.SetRaw("toolChoice", []byte(choice.Raw)); err != nil {
			return err
		}
	}
	inner := &structure.Exchange{
		Direction: x.Direction,
		Call:      x.Call,
		Canonical: src,
		Wire:      &structure.Wire{Body: []byte("{}"), Header: x.Wire.Header},
	}
	if err := bedrockconverse.ConvertPrompt(inner); err != nil {
		return err
	}
	if err := bedrockconverse.PrepareTools(inner); err != nil {
		return err
	}
	if err := bedrockconverse.PrepareToolChoice(inner); err != nil {
		return err
	}
	x.Warnings = append(x.Warnings, inner.Warnings...)
	parsed := gjson.ParseBytes(inner.Wire.Body)
	hasMessages := false
	for _, key := range []string{"messages", "system", "toolConfig", "additionalModelRequestFields"} {
		v := parsed.Get(key)
		if !v.Exists() || v.Type == gjson.Null {
			continue
		}
		if key == "messages" {
			hasMessages = true
		}
		if err := x.Wire.SetRaw("input.converse."+key, []byte(v.Raw)); err != nil {
			return err
		}
	}
	if !hasMessages {
		if err := x.Wire.Set("input.converse.messages", []any{}); err != nil {
			return err
		}
	}
	return nil
}

// DecodeRequest decodes an Amazon Bedrock CountTokens wire request into canonical token-count form.
func DecodeRequest(x *structure.Exchange) error {
	decoded := &structure.Doc{JSON: []byte("{}")}
	if converse := x.Wire.Get("input.converse"); converse.IsObject() {
		inner := &structure.Exchange{
			Direction: x.Direction,
			Call:      x.Call,
			Canonical: decoded,
			Wire:      &structure.Wire{Body: []byte(converse.Raw), Header: x.Wire.Header},
		}
		if err := bedrockconverse.DecodePrompt(inner); err != nil {
			return err
		}
		if err := bedrockconverse.DecodeTools(inner); err != nil {
			return err
		}
		if err := bedrockconverse.DecodeToolChoice(inner); err != nil {
			return err
		}
	}
	if err := structure.SetTokenCountRequest(x.Canonical, decoded, x.Call.Model); err != nil {
		return err
	}
	if choice := decoded.Get("toolChoice"); choice.Exists() && choice.Type != gjson.Null {
		return x.Canonical.SetRaw("toolChoice", []byte(choice.Raw))
	}
	return nil
}

// finalizeRequest strips any top-level body model field because Bedrock CountTokens passes model in the URL path.
func finalizeRequest(x *structure.Exchange) error {
	if x.Wire.Get("model").Exists() {
		return x.Wire.Delete("model")
	}
	return nil
}

// Register registers bedrock_count_tokens structure handlers.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.RequestFinalizer(codecID, finalizeRequest)
}
