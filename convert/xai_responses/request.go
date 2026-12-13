// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package xairesponses

import (
	"encoding/json"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// ConvertResponseFormat handles convert response format.
func ConvertResponseFormat(x *structure.Exchange) error {
	rf := x.Canonical.Get("responseFormat")
	if rf.Get("type").String() != "json" {
		return nil
	}
	format := structure.Object{{Key: "type", Value: "json_object"}}
	if s := rf.Get("schema"); s.Exists() && s.Type != gjson.Null {
		name := "response"
		if n := rf.Get("name"); n.Type == gjson.String {
			name = n.Str
		}
		format = structure.Object{{Key: "type", Value: "json_schema"}, {Key: "strict", Value: true}, {Key: "name", Value: name}, {Key: "description", Value: nonNull(rf.Get("description"))}, {Key: "schema", Value: s}}
	}
	return x.Wire.SetRaw("text", []byte(stringify(structure.Object{{Key: "format", Value: format}})))
}

func nonNull(v gjson.Result) any {
	if !v.Exists() || v.Type == gjson.Null {
		return structure.Omit
	}
	return v
}

// DecodeResponseFormat decodes response format from wire format.
func DecodeResponseFormat(x *structure.Exchange) error {
	f := x.Wire.Get("text.format")
	switch f.Get("type").String() {
	case "json_object":
		return x.Canonical.Set("responseFormat", map[string]any{"type": "json"})
	case "json_schema":
		rf := map[string]any{"type": "json", "schema": json.RawMessage(f.Get("schema").Raw)}
		if n := f.Get("name"); n.Type == gjson.String {
			rf["name"] = n.Str
		}
		if d := f.Get("description"); d.Type == gjson.String {
			rf["description"] = d.Str
		}
		return x.Canonical.Set("responseFormat", rf)
	}
	return nil
}

// WarnUnsupportedSettings handles warn unsupported settings.
func WarnUnsupportedSettings(x *structure.Exchange) error {
	for _, f := range []string{"frequencyPenalty", "presencePenalty", "stopSequences"} {
		if v := x.Canonical.Get(f); v.Exists() && v.Type != gjson.Null {
			x.Warn(structure.Warning{Type: "unsupported", Feature: f})
		}
	}
	return nil
}
