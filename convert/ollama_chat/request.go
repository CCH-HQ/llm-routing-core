// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package ollamachat

import (
	"encoding/json"
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// PrepareTools handles prepare tools.
func PrepareTools(x *structure.Exchange) error {
	raw := x.Canonical.Get("tools")
	if !raw.Exists() {
		return nil
	}
	var tools []v4.LanguageModelCallOptionsTools
	if err := json.Unmarshal([]byte(raw.Raw), &tools); err != nil {
		return fmt.Errorf("ollama_chat tools: %w", err)
	}
	if len(tools) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		if t.Type != v4.LanguageModelCallOptionsToolsTypeFunction {
			x.AuditLossy("$.tools", "omitted non-function provider tool unsupported on Ollama /api/chat")
			continue
		}
		var params any = map[string]any{"type": "object", "properties": map[string]any{}}
		if t.InputSchema != nil {
			params = t.InputSchema
		}
		fn := map[string]any{
			"name":       t.Name,
			"parameters": params,
		}
		if t.Description != nil && *t.Description != "" {
			fn["description"] = *t.Description
		}
		out = append(out, map[string]any{
			"type":     "function",
			"function": fn,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return x.Wire.Set("tools", out)
}

// DecodeTools decodes tools from wire format.
func DecodeTools(x *structure.Exchange) error {
	raw := x.Wire.Get("tools")
	if !raw.IsArray() || len(raw.Array()) == 0 {
		return nil
	}
	var out []v4.LanguageModelCallOptionsTools
	for _, item := range raw.Array() {
		fn := item.Get("function")
		if !fn.IsObject() {
			continue
		}
		t := v4.LanguageModelCallOptionsTools{
			Type: v4.LanguageModelCallOptionsToolsTypeFunction,
			Name: fn.Get("name").String(),
		}
		if d := fn.Get("description"); d.Type == gjson.String {
			t.Description = structure.Ptr(d.Str)
		}
		var schema v4.JSONSchema7
		if p := fn.Get("parameters"); p.IsObject() && json.Unmarshal([]byte(p.Raw), &schema) == nil {
			t.InputSchema = &schema
		} else {
			_ = json.Unmarshal([]byte(`{"type":"object"}`), &schema)
			t.InputSchema = &schema
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil
	}
	return x.Canonical.Set("tools", out)
}

// PrepareToolChoice handles prepare tool choice.
func PrepareToolChoice(x *structure.Exchange) error {
	tc := x.Canonical.Get("toolChoice")
	if !tc.IsObject() {
		return nil
	}
	switch tc.Get("type").String() {
	case "none":
		if x.Wire.Get("tools").Exists() {
			_ = x.Wire.Delete("tools")
			x.AuditTransformed("$.tool_choice", "omitted tools[] to satisfy tool_choice=none on Ollama /api/chat")
		}
	case "required", "tool":
		x.AuditLossy("$.tool_choice", "Ollama /api/chat does not support forcing tool_choice")
	}
	return nil
}

// DecodeToolChoice decodes tool choice from wire format.
func DecodeToolChoice(*structure.Exchange) error { return nil }

// ConvertResponseFormat handles convert response format.
func ConvertResponseFormat(x *structure.Exchange) error {
	rf := x.Canonical.Get("responseFormat")
	if !rf.IsObject() {
		return nil
	}
	if rf.Get("type").String() == "json" {
		if s := rf.Get("schema"); s.IsObject() {
			return x.Wire.Set("format", json.RawMessage(s.Raw))
		}
		return x.Wire.Set("format", "json")
	}
	return nil
}

// DecodeResponseFormat decodes response format from wire format.
func DecodeResponseFormat(x *structure.Exchange) error {
	f := x.Wire.Get("format")
	switch {
	case f.Type == gjson.String && f.Str == "json":
		return x.Canonical.Set("responseFormat", map[string]any{"type": "json"})
	case f.IsObject():
		return x.Canonical.Set("responseFormat", map[string]any{
			"type":   "json",
			"schema": json.RawMessage(f.Raw),
		})
	}
	return nil
}

// ApplySettings handles apply settings.
func ApplySettings(x *structure.Exchange) error {
	if err := x.Wire.Set("stream", x.Call.Streaming); err != nil {
		return err
	}
	opts := map[string]any{}
	if po := x.Canonical.Get("providerOptions." + namespace + ".options"); po.IsObject() {
		_ = json.Unmarshal([]byte(po.Raw), &opts)
	}
	if mt := x.Canonical.Get("maxOutputTokens"); mt.Type == gjson.Number && mt.Int() > 0 {
		opts["num_predict"] = mt.Int()
	}
	if t := x.Canonical.Get("temperature"); t.Type == gjson.Number {
		opts["temperature"] = t.Float()
	}
	if p := x.Canonical.Get("topP"); p.Type == gjson.Number {
		opts["top_p"] = p.Float()
	}
	if k := x.Canonical.Get("topK"); k.Type == gjson.Number {
		opts["top_k"] = k.Int()
	}
	if s := x.Canonical.Get("seed"); s.Type == gjson.Number {
		opts["seed"] = s.Int()
	}
	if fp := x.Canonical.Get("frequencyPenalty"); fp.Type == gjson.Number {
		opts["frequency_penalty"] = fp.Float()
	}
	if pp := x.Canonical.Get("presencePenalty"); pp.Type == gjson.Number {
		opts["presence_penalty"] = pp.Float()
	}
	if stop := x.Canonical.Get("stopSequences"); stop.IsArray() && len(stop.Array()) > 0 {
		seqs := make([]string, 0, len(stop.Array()))
		for _, item := range stop.Array() {
			seqs = append(seqs, item.String())
		}
		opts["stop"] = seqs
	}
	if len(opts) > 0 {
		if err := x.Wire.Set("options", opts); err != nil {
			return err
		}
	}

	if th := x.Canonical.Get("providerOptions." + namespace + ".think"); th.Type == gjson.True || th.Type == gjson.False || th.Type == gjson.String {
		if err := x.Wire.Set("think", json.RawMessage(th.Raw)); err != nil {
			return err
		}
	} else {
		eff := x.Canonical.Get("reasoning").String()
		if eff == "" {
			eff = x.Canonical.Get("ext.ReasoningConfig.effort").String()
		}
		switch eff {
		case "none":
			_ = x.Wire.Set("think", false)
		case "minimal", "low":
			_ = x.Wire.Set("think", "low")
		case "medium":
			_ = x.Wire.Set("think", "medium")
		case "high":
			_ = x.Wire.Set("think", "high")
		case "xhigh", "max":
			_ = x.Wire.Set("think", "max")
		}
	}

	for _, kv := range [][2]string{
		{"keepAlive", "keep_alive"},
		{"truncate", "truncate"},
		{"shift", "shift"},
		{"logprobs", "logprobs"},
	} {
		if v := x.Canonical.Get("providerOptions." + namespace + "." + kv[0]); v.Exists() && v.Type != gjson.Null {
			_ = x.Wire.Set(kv[1], json.RawMessage(v.Raw))
		}
	}
	if tlp := x.Canonical.Get("providerOptions." + namespace + ".topLogprobs"); tlp.Type == gjson.Number {
		c := min(max(tlp.Int(), 0), 20)
		_ = x.Wire.Set("top_logprobs", c)
	}
	return nil
}

// FinalizeRequest handles finalize request.
func FinalizeRequest(x *structure.Exchange) error {
	if x.Canonical.Get("toolChoice.type").String() == "none" && x.Wire.Get("tools").Exists() {
		_ = x.Wire.Delete("tools")
		x.AuditTransformed("$.tool_choice", "omitted tools[] to satisfy tool_choice=none on Ollama /api/chat")
	}
	return nil
}

// DecodeSettings decodes settings from wire format.
func DecodeSettings(x *structure.Exchange) error {
	opts := x.Wire.Get("options")
	if opts.IsObject() {
		if np := opts.Get("num_predict"); np.Type == gjson.Number && np.Int() > 0 {
			_ = x.Canonical.Set("maxOutputTokens", np.Int())
		}
		if t := opts.Get("temperature"); t.Type == gjson.Number {
			_ = x.Canonical.Set("temperature", t.Float())
		}
		if p := opts.Get("top_p"); p.Type == gjson.Number {
			_ = x.Canonical.Set("topP", p.Float())
		}
		if k := opts.Get("top_k"); k.Type == gjson.Number {
			_ = x.Canonical.Set("topK", k.Int())
		}
		if s := opts.Get("seed"); s.Type == gjson.Number {
			_ = x.Canonical.Set("seed", s.Int())
		}
		if fp := opts.Get("frequency_penalty"); fp.Type == gjson.Number {
			_ = x.Canonical.Set("frequencyPenalty", fp.Float())
		}
		if pp := opts.Get("presence_penalty"); pp.Type == gjson.Number {
			_ = x.Canonical.Set("presencePenalty", pp.Float())
		}
		if stop := opts.Get("stop"); stop.IsArray() {
			seqs := make([]string, 0, len(stop.Array()))
			for _, item := range stop.Array() {
				seqs = append(seqs, item.String())
			}
			_ = x.Canonical.Set("stopSequences", seqs)
		}
		_ = x.Canonical.Set("providerOptions."+namespace+".options", json.RawMessage(opts.Raw))
	}
	if th := x.Wire.Get("think"); th.Exists() && th.Type != gjson.Null {
		_ = x.Canonical.Set("providerOptions."+namespace+".think", json.RawMessage(th.Raw))
		var eff ext.ReasoningConfigEffort
		switch th.Type {
		case gjson.False:
			eff = ext.ReasoningConfigEffortNone
		case gjson.True:
			eff = ext.ReasoningConfigEffortMedium
		case gjson.String:
			switch th.Str {
			case "low":
				eff = ext.ReasoningConfigEffortLow
			case "medium":
				eff = ext.ReasoningConfigEffortMedium
			case "high":
				eff = ext.ReasoningConfigEffortHigh
			case "max":
				eff = ext.ReasoningConfigEffortXhigh
			}
		}
		if eff != "" {
			_ = x.Canonical.Set("reasoning", string(eff))
			_ = x.Canonical.Set("ext.ReasoningConfig", ext.ReasoningConfig{Effort: &eff})
		}
	}
	for _, kv := range [][2]string{
		{"keep_alive", "keepAlive"},
		{"truncate", "truncate"},
		{"shift", "shift"},
		{"logprobs", "logprobs"},
		{"top_logprobs", "topLogprobs"},
	} {
		if v := x.Wire.Get(kv[0]); v.Exists() && v.Type != gjson.Null {
			_ = x.Canonical.Set("providerOptions."+namespace+"."+kv[1], json.RawMessage(v.Raw))
		}
	}
	return nil
}

// ApplyHeaders handles apply headers.
func ApplyHeaders(x *structure.Exchange) error {
	for k, v := range x.Canonical.Get("headers").Map() {
		x.Wire.Header.Set(k, v.String())
	}
	return nil
}
