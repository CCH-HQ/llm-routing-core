// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mistralchat

import (
	"encoding/json"
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func callOption(x *structure.Exchange, key string) gjson.Result {
	v := x.Canonical.Get("providerOptions." + namespace + "." + key)
	if v.Exists() {
		return v
	}
	return x.Canonical.Get("providerOptions.openai." + key)
}

// PrepareTools handles prepare tools.
func PrepareTools(x *structure.Exchange) error {
	ptc := callOption(x, "parallelToolCalls")
	hasPTC := ptc.Type == gjson.True || ptc.Type == gjson.False

	var out []map[string]any
	if raw := x.Canonical.Get("tools"); raw.Exists() {
		var tools []v4.LanguageModelCallOptionsTools
		if err := json.Unmarshal([]byte(raw.Raw), &tools); err != nil {
			return fmt.Errorf("mistral_chat tools: %w", err)
		}
		if len(tools) > 0 {
			out = make([]map[string]any, 0, len(tools))
			for _, t := range tools {
				if t.Type != v4.LanguageModelCallOptionsToolsTypeFunction {
					x.AuditLossy("$.tools", "omitted non-function provider tool unsupported on Mistral Chat")
					continue
				}
				fn := map[string]any{
					"name": SanitizeToolName(t.Name),
				}
				if fn["name"] != t.Name {
					x.AuditTransformed("$.tools[].function.name", "sanitized function name to match ^[a-zA-Z0-9_-]{1,64}$ for Mistral")
				}
				if t.Description != nil && *t.Description != "" {
					fn["description"] = *t.Description
				}
				if t.InputSchema != nil {
					fn["parameters"] = t.InputSchema
				} else {
					fn["parameters"] = map[string]any{"type": "object", "properties": map[string]any{}}
				}
				if t.Strict != nil {
					fn["strict"] = *t.Strict
				}
				out = append(out, map[string]any{
					"type":     "function",
					"function": fn,
				})
			}
		}
	}
	if len(out) == 0 {
		if hasPTC {
			x.AuditLossy("$.parallel_tool_calls", "omitted parallel_tool_calls because Mistral Chat Completions requires non-empty tools")
		}
		return nil
	}
	if hasPTC {
		if err := x.Wire.Set("parallel_tool_calls", ptc.Bool()); err != nil {
			return err
		}
	}
	return x.Wire.Set("tools", out)
}

// DecodeTools decodes tools from wire format.
func DecodeTools(x *structure.Exchange) error {
	if ptc := x.Wire.Get("parallel_tool_calls"); ptc.Type == gjson.True || ptc.Type == gjson.False {
		if err := x.Canonical.Set("providerOptions."+namespace+".parallelToolCalls", ptc.Bool()); err != nil {
			return err
		}
	}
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
		if s := fn.Get("strict"); s.Type == gjson.True || s.Type == gjson.False {
			b := s.Bool()
			t.Strict = &b
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil
	}
	return x.Canonical.Set("tools", out)
}

func hasMistralWireTools(x *structure.Exchange) bool {
	if wt := x.Wire.Get("tools"); wt.Exists() {
		return wt.IsArray() && len(wt.Array()) > 0
	}
	for _, t := range x.Canonical.Get("tools").Array() {
		if t.Get("type").String() == string(v4.LanguageModelCallOptionsToolsTypeFunction) {
			return true
		}
	}
	return false
}

// PrepareToolChoice handles prepare tool choice.
func PrepareToolChoice(x *structure.Exchange) error {
	tc := x.Canonical.Get("toolChoice")
	if !tc.IsObject() {
		return nil
	}
	if !hasMistralWireTools(x) {
		x.AuditLossy("$.tool_choice", "omitted tool_choice because Mistral Chat Completions requires non-empty tools")
		return nil
	}
	switch tc.Get("type").String() {
	case "auto":
		return x.Wire.Set("tool_choice", "auto")
	case "none":
		return x.Wire.Set("tool_choice", "none")
	case "required":
		return x.Wire.Set("tool_choice", "any")
	case "tool":
		return x.Wire.Set("tool_choice", map[string]any{
			"type":     "function",
			"function": map[string]any{"name": SanitizeToolName(tc.Get("toolName").String())},
		})
	}
	return nil
}

// DecodeToolChoice decodes tool choice from wire format.
func DecodeToolChoice(x *structure.Exchange) error {
	tc := x.Wire.Get("tool_choice")
	if !tc.Exists() || tc.Type == gjson.Null {
		return nil
	}
	if tc.Type == gjson.String {
		switch tc.Str {
		case "auto":
			return x.Canonical.Set("toolChoice", map[string]any{"type": "auto"})
		case "none":
			return x.Canonical.Set("toolChoice", map[string]any{"type": "none"})
		case "any", "required":
			return x.Canonical.Set("toolChoice", map[string]any{"type": "required"})
		}
		return nil
	}
	if tc.IsObject() {
		if name := tc.Get("function.name").String(); name != "" {
			return x.Canonical.Set("toolChoice", map[string]any{"type": "tool", "toolName": name})
		}
	}
	return nil
}

// ConvertResponseFormat handles convert response format.
func ConvertResponseFormat(x *structure.Exchange) error {
	rf := x.Canonical.Get("responseFormat")
	if !rf.IsObject() {
		return nil
	}
	switch rf.Get("type").String() {
	case "text":
		return x.Wire.Set("response_format", map[string]any{"type": "text"})
	case "json":
		schema := rf.Get("schema")
		if !schema.IsObject() {
			return x.Wire.Set("response_format", map[string]any{"type": "json_object"})
		}
		name := rf.Get("name").String()
		if name == "" {
			name = "response"
		}
		js := map[string]any{
			"name":   SanitizeToolName(name),
			"schema": json.RawMessage(schema.Raw),
		}
		if desc := rf.Get("description"); desc.Type == gjson.String && desc.Str != "" {
			js["description"] = desc.Str
		}
		if st := callOption(x, "strictJsonSchema"); st.Type == gjson.True || st.Type == gjson.False {
			js["strict"] = st.Bool()
		}
		return x.Wire.Set("response_format", map[string]any{
			"type":        "json_schema",
			"json_schema": js,
		})
	}
	return nil
}

// DecodeResponseFormat decodes response format from wire format.
func DecodeResponseFormat(x *structure.Exchange) error {
	rf := x.Wire.Get("response_format")
	if !rf.IsObject() {
		return nil
	}
	switch rf.Get("type").String() {
	case "text":
		return x.Canonical.Set("responseFormat", map[string]any{"type": "text"})
	case "json_object":
		return x.Canonical.Set("responseFormat", map[string]any{"type": "json"})
	case "json_schema":
		js := rf.Get("json_schema")
		out := map[string]any{"type": "json"}
		if s := js.Get("schema"); s.IsObject() {
			out["schema"] = json.RawMessage(s.Raw)
		}
		if n := js.Get("name"); n.Type == gjson.String && n.Str != "" {
			out["name"] = n.Str
		}
		if d := js.Get("description"); d.Type == gjson.String && d.Str != "" {
			out["description"] = d.Str
		}
		if st := js.Get("strict"); st.Type == gjson.True || st.Type == gjson.False {
			_ = x.Canonical.Set("providerOptions."+namespace+".strictJsonSchema", st.Bool())
		}
		return x.Canonical.Set("responseFormat", out)
	}
	return nil
}

// ApplySettings handles apply settings.
func ApplySettings(x *structure.Exchange) error {
	if t := x.Canonical.Get("temperature"); t.Type == gjson.Number {
		v := t.Float()
		clamped := min(max(v, 0.0), 1.5)
		if clamped != v {
			x.AuditTransformed("$.temperature", fmt.Sprintf("clamped temperature %v to [0, 1.5] for Mistral", v))
		}
		if err := x.Wire.Set("temperature", clamped); err != nil {
			return err
		}
	}
	if p := x.Canonical.Get("topP"); p.Type == gjson.Number {
		v := p.Float()
		clamped := v
		if clamped <= 0 {
			clamped = 1e-6
		} else if clamped > 1 {
			clamped = 1
		}
		if clamped != v {
			x.AuditTransformed("$.top_p", fmt.Sprintf("clamped top_p %v to (0, 1] for Mistral", v))
		}
		if err := x.Wire.Set("top_p", clamped); err != nil {
			return err
		}
	}
	if k := x.Canonical.Get("topK"); k.Type == gjson.Number {
		x.AuditLossy("$.top_k", "Mistral Chat Completions does not support top_k")
	}
	if mt := x.Canonical.Get("maxOutputTokens"); mt.Type == gjson.Number && mt.Int() > 0 {
		if err := x.Wire.Set("max_tokens", mt.Int()); err != nil {
			return err
		}
	}
	if s := x.Canonical.Get("seed"); s.Type == gjson.Number {
		v := s.Int()
		if v < 0 {
			v = 0
			x.AuditTransformed("$.random_seed", "clamped negative seed to 0 for Mistral random_seed")
		}
		if err := x.Wire.Set("random_seed", v); err != nil {
			return err
		}
	}
	if stop := x.Canonical.Get("stopSequences"); stop.IsArray() && len(stop.Array()) > 0 {
		seqs := make([]string, 0, len(stop.Array()))
		for _, item := range stop.Array() {
			seqs = append(seqs, item.String())
		}
		if err := x.Wire.Set("stop", seqs); err != nil {
			return err
		}
	}
	for _, pen := range [][2]string{{"frequencyPenalty", "frequency_penalty"}, {"presencePenalty", "presence_penalty"}} {
		if v := x.Canonical.Get(pen[0]); v.Type == gjson.Number {
			f := min(max(v.Float(), -2.0), 2.0)
			if f != v.Float() {
				x.AuditTransformed("$."+pen[1], fmt.Sprintf("clamped %s to [-2, 2] for Mistral", pen[1]))
			}
			if err := x.Wire.Set(pen[1], f); err != nil {
				return err
			}
		}
	}
	if sp := x.Canonical.Get("providerOptions." + namespace + ".safePrompt"); sp.Type == gjson.True || sp.Type == gjson.False {
		if err := x.Wire.Set("safe_prompt", sp.Bool()); err != nil {
			return err
		}
	}
	if pm := x.Canonical.Get("providerOptions." + namespace + ".promptMode"); pm.Type == gjson.String && pm.Str != "" {
		if err := x.Wire.Set("prompt_mode", pm.Str); err != nil {
			return err
		}
	}
	if dil := x.Canonical.Get("providerOptions." + namespace + ".documentImageLimit"); dil.Type == gjson.Number {
		_ = x.Wire.Set("document_image_limit", dil.Int())
	}
	if dpl := x.Canonical.Get("providerOptions." + namespace + ".documentPageLimit"); dpl.Type == gjson.Number {
		_ = x.Wire.Set("document_page_limit", dpl.Int())
	}

	if re := x.Canonical.Get("providerOptions." + namespace + ".reasoningEffort"); re.Type == gjson.String && (re.Str == "none" || re.Str == "high") {
		if err := x.Wire.Set("reasoning_effort", re.Str); err != nil {
			return err
		}
	}
	return nil
}

// DecodeSettings decodes settings from wire format.
func DecodeSettings(x *structure.Exchange) error {
	if t := x.Wire.Get("temperature"); t.Type == gjson.Number {
		if err := x.Canonical.Set("temperature", t.Float()); err != nil {
			return err
		}
	}
	if p := x.Wire.Get("top_p"); p.Type == gjson.Number {
		if err := x.Canonical.Set("topP", p.Float()); err != nil {
			return err
		}
	}
	if mt := x.Wire.Get("max_tokens"); mt.Type == gjson.Number {
		if err := x.Canonical.Set("maxOutputTokens", mt.Int()); err != nil {
			return err
		}
	}
	if rs := x.Wire.Get("random_seed"); rs.Type == gjson.Number {
		if err := x.Canonical.Set("seed", rs.Int()); err != nil {
			return err
		}
	}
	if stop := x.Wire.Get("stop"); stop.Exists() {
		if stop.Type == gjson.String {
			_ = x.Canonical.Set("stopSequences", []string{stop.Str})
		} else if stop.IsArray() {
			seqs := make([]string, 0, len(stop.Array()))
			for _, item := range stop.Array() {
				seqs = append(seqs, item.String())
			}
			_ = x.Canonical.Set("stopSequences", seqs)
		}
	}
	if fp := x.Wire.Get("frequency_penalty"); fp.Type == gjson.Number {
		_ = x.Canonical.Set("frequencyPenalty", fp.Float())
	}
	if pp := x.Wire.Get("presence_penalty"); pp.Type == gjson.Number {
		_ = x.Canonical.Set("presencePenalty", pp.Float())
	}
	if sp := x.Wire.Get("safe_prompt"); sp.Type == gjson.True || sp.Type == gjson.False {
		_ = x.Canonical.Set("providerOptions."+namespace+".safePrompt", sp.Bool())
	}
	if pm := x.Wire.Get("prompt_mode"); pm.Type == gjson.String && pm.Str != "" {
		_ = x.Canonical.Set("providerOptions."+namespace+".promptMode", pm.Str)
		if pm.Str == "reasoning" {
			eff := ext.ReasoningConfigEffortMedium
			_ = x.Canonical.Set("reasoning", "medium")
			_ = x.Canonical.Set("ext.ReasoningConfig", ext.ReasoningConfig{Effort: &eff})
		}
	}
	if re := x.Wire.Get("reasoning_effort"); re.Type == gjson.String && re.Str != "" {
		_ = x.Canonical.Set("providerOptions."+namespace+".reasoningEffort", re.Str)
		if re.Str == "none" || re.Str == "high" {
			eff := ext.ReasoningConfigEffort(re.Str)
			_ = x.Canonical.Set("reasoning", re.Str)
			_ = x.Canonical.Set("ext.ReasoningConfig", ext.ReasoningConfig{Effort: &eff})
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
