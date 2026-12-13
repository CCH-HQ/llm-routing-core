// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package googlecounttokens provides googlecounttokens primitives.
package googlecounttokens

import (
	"strings"

	"github.com/tidwall/gjson"

	googlegeneratecontent "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const pkgPath = "pkg/convert/google_count_tokens."

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	src, err := structure.TokenCountSource(x.Canonical)
	if err != nil {
		return err
	}
	for _, key := range []string{"toolChoice", "providerOptions.google"} {
		if value := x.Canonical.Get(key); value.Exists() {
			if err := src.SetRaw(key, []byte(value.Raw)); err != nil {
				return err
			}
		}
	}
	inner := &structure.Exchange{Direction: x.Direction, Call: x.Call, Canonical: src, Wire: &structure.Wire{Body: []byte("{}"), Header: x.Wire.Header}}
	if err := googlegeneratecontent.ConvertContents(inner); err != nil {
		return err
	}
	if err := googlegeneratecontent.PrepareTools(inner); err != nil {
		return err
	}
	if err := googlegeneratecontent.PrepareToolChoice(inner); err != nil {
		return err
	}
	x.Warnings = append(x.Warnings, inner.Warnings...)
	body := gjson.ParseBytes(inner.Wire.Bytes())
	if googlegeneratecontent.IsVertexEndpoint(x.Call.Endpoint) {
		for _, k := range []string{"contents", "systemInstruction", "tools"} {
			if v := body.Get(k); v.Exists() {
				if err := x.Wire.Copy(body, k); err != nil {
					return err
				}
			}
		}
		if body.Get("toolConfig").Exists() {
			x.AuditLossy("toolConfig", "Vertex AI CountTokensRequest has no toolConfig field; omitted")
		}
		return nil
	}
	if !body.Get("systemInstruction").Exists() && !body.Get("tools").Exists() && !body.Get("toolConfig").Exists() && !body.Get("cacheControl").Exists() && !body.Get("generationConfig").Exists() {
		return x.Wire.Copy(body, "contents")
	}
	if err := inner.Wire.Set("model", "models/"+strings.TrimPrefix(x.Call.Model, "models/")); err != nil {
		return err
	}
	return x.Wire.SetRaw("generateContentRequest", inner.Wire.Bytes())
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	body := x.Wire.Body
	if g := x.Wire.Get("generateContentRequest"); g.IsObject() {
		body = []byte(g.Raw)
	}
	decoded := &structure.Doc{JSON: []byte("{}")}
	inner := &structure.Exchange{Direction: x.Direction, Call: x.Call, Canonical: decoded, Wire: &structure.Wire{Body: body, Header: x.Wire.Header}}
	if err := googlegeneratecontent.DecodeContents(inner); err != nil {
		return err
	}
	if err := googlegeneratecontent.DecodeTools(inner); err != nil {
		return err
	}
	if err := googlegeneratecontent.DecodeToolChoice(inner); err != nil {
		return err
	}
	if err := structure.SetTokenCountRequest(x.Canonical, decoded, x.Call.Model); err != nil {
		return err
	}
	for _, key := range []string{"toolChoice", "providerOptions.google"} {
		if value := decoded.Get(key); value.Exists() {
			if err := x.Canonical.SetRaw(key, []byte(value.Raw)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Register handles register.
func Register(r *structure.Registry) {
	r.RequestKeys("google_count_tokens", googlegeneratecontent.CamelCountTokensRequestKeys)
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
}
