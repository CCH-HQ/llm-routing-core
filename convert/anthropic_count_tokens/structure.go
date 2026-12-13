// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package anthropiccounttokens provides anthropiccounttokens primitives.
package anthropiccounttokens

import (
	"strings"

	"github.com/tidwall/gjson"

	anthropicmessages "github.com/CCH-HQ/llm-routing-core/convert/anthropic_messages"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const pkgPath = "pkg/convert/anthropic_count_tokens."

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	src, err := structure.TokenCountSource(x.Canonical)
	if err != nil {
		return err
	}
	if choice := x.Canonical.Get("toolChoice"); choice.Exists() {
		if err := src.SetRaw("toolChoice", []byte(choice.Raw)); err != nil {
			return err
		}
	}
	inner := &structure.Exchange{Direction: x.Direction, Call: x.Call, Canonical: src, Wire: &structure.Wire{Body: []byte("{}"), Header: x.Wire.Header}}
	if err := anthropicmessages.ConvertPrompt(inner); err != nil {
		return err
	}
	if err := anthropicmessages.PrepareTools(inner); err != nil {
		return err
	}
	if err := anthropicmessages.PrepareToolChoice(inner); err != nil {
		return err
	}
	x.Warnings = append(x.Warnings, inner.Warnings...)
	if err := x.Wire.Copy(gjson.ParseBytes(inner.Wire.Body), "system", "messages", "tools", "tool_choice"); err != nil {
		return err
	}
	if x.Call.Endpoint == anthropicmessages.VertexAnthropicCountTokensEndpoint {
		x.Wire.Header.Del("anthropic-version")
		if rawBeta := x.Wire.Header.Get("anthropic-beta"); rawBeta != "" {
			kept := anthropicmessages.FilterEndpointBetas(x.Call.Endpoint, strings.Split(rawBeta, ","))
			if len(kept) == 0 {
				x.Wire.Header.Del("anthropic-beta")
			} else {
				x.Wire.Header.Set("anthropic-beta", strings.Join(kept, ","))
			}
		}
		if m := anthropicmessages.NormalizeVertexClaudeModelID(x.Call.Model, true); m != "" {
			x.Call.Model = m
			if err := x.Wire.Set("model", m); err != nil {
				return err
			}
		}
		return x.Wire.Set("anthropic_version", anthropicmessages.DefaultVertexAnthropicVersion)
	}
	return nil
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	decoded := &structure.Doc{JSON: []byte("{}")}
	inner := &structure.Exchange{Direction: x.Direction, Call: x.Call, Canonical: decoded, Wire: x.Wire}
	if err := anthropicmessages.DecodePrompt(inner); err != nil {
		return err
	}
	if err := anthropicmessages.DecodeTools(inner); err != nil {
		return err
	}
	if err := anthropicmessages.DecodeToolChoice(inner); err != nil {
		return err
	}
	if err := structure.SetTokenCountRequest(x.Canonical, decoded, x.Call.Model); err != nil {
		return err
	}
	if choice := decoded.Get("toolChoice"); choice.Exists() {
		return x.Canonical.SetRaw("toolChoice", []byte(choice.Raw))
	}
	return nil
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
}
