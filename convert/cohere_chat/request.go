// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package coherechat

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
		return fmt.Errorf("cohere_chat tools: %w", err)
	}
	if len(tools) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(tools))
	anyStrict := false
	for _, t := range tools {
		if t.Type != v4.LanguageModelCallOptionsToolsTypeFunction {
			x.AuditLossy("$.tools", "omitted non-function provider tool unsupported on Cohere /v2/chat")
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
		if t.Strict != nil && *t.Strict {
			anyStrict = true
		}
		out = append(out, map[string]any{
			"type":     "function",
			"function": fn,
		})
	}
	if len(out) == 0 {
		return nil
	}
	if anyStrict && !x.Wire.Get("strict_tools").Exists() {
		if err := x.Wire.Set("strict_tools", true); err != nil {
			return err
		}
	}
	return x.Wire.Set("tools", out)
}

// DecodeTools decodes tools from wire format.
func DecodeTools(x *structure.Exchange) error {
	strict := x.Wire.Get("strict_tools").Type == gjson.True
	if x.Wire.Get("strict_tools").Exists() {
		_ = x.Canonical.Set("providerOptions."+namespace+".strictTools", strict)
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
		if strict {
			b := true
			t.Strict = &b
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
	case "auto":
		return nil
	case "none":
		return x.Wire.Set("tool_choice", "NONE")
	case "required", "tool":
		return x.Wire.Set("tool_choice", "REQUIRED")
	}
	return nil
}

// DecodeToolChoice decodes tool choice from wire format.
func DecodeToolChoice(x *structure.Exchange) error {
	tc := x.Wire.Get("tool_choice")
	if tc.Type != gjson.String {
		return nil
	}
	switch tc.Str {
	case "REQUIRED":
		return x.Canonical.Set("toolChoice", map[string]any{"type": "required"})
	case "NONE":
		return x.Canonical.Set("toolChoice", map[string]any{"type": "none"})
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
		out := map[string]any{"type": "json_object"}
		if s := rf.Get("schema"); s.IsObject() {
			out["json_schema"] = json.RawMessage(s.Raw)
		}
		return x.Wire.Set("response_format", out)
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
		out := map[string]any{"type": "json"}
		if s := rf.Get("json_schema"); s.IsObject() {
			out["schema"] = json.RawMessage(s.Raw)
		} else if s := rf.Get("schema"); s.IsObject() {
			out["schema"] = json.RawMessage(s.Raw)
		}
		return x.Canonical.Set("responseFormat", out)
	}
	return nil
}

// ApplySettings handles apply settings.
func ApplySettings(x *structure.Exchange) error {
	if t := x.Canonical.Get("temperature"); t.Type == gjson.Number {
		v := t.Float()
		c := min(max(v, 0.0), 1.0)
		if c != v {
			x.AuditTransformed("$.temperature", fmt.Sprintf("clamped temperature %v to [0, 1] for Cohere /v2/chat", v))
		}
		if err := x.Wire.Set("temperature", c); err != nil {
			return err
		}
	}
	if p := x.Canonical.Get("topP"); p.Type == gjson.Number {
		v := p.Float()
		c := min(max(v, 0.01), 0.99)
		if c != v {
			x.AuditTransformed("$.p", fmt.Sprintf("clamped top_p %v to p ∈ [0.01, 0.99] for Cohere /v2/chat", v))
		}
		if err := x.Wire.Set("p", c); err != nil {
			return err
		}
	}
	if k := x.Canonical.Get("topK"); k.Type == gjson.Number {
		v := k.Int()
		c := min(max(v, 0), 500)
		if c != v {
			x.AuditTransformed("$.k", fmt.Sprintf("clamped top_k %d to k ∈ [0, 500] for Cohere /v2/chat", v))
		}
		if err := x.Wire.Set("k", c); err != nil {
			return err
		}
	}
	for _, pen := range [][2]string{{"frequencyPenalty", "frequency_penalty"}, {"presencePenalty", "presence_penalty"}} {
		if v := x.Canonical.Get(pen[0]); v.Type == gjson.Number {
			f := min(max(v.Float(), 0.0), 1.0)
			if f != v.Float() {
				x.AuditTransformed("$."+pen[1], fmt.Sprintf("clamped %s %v to [0, 1] for Cohere /v2/chat", pen[1], v.Float()))
			}
			if err := x.Wire.Set(pen[1], f); err != nil {
				return err
			}
		}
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
			x.AuditTransformed("$.seed", "clamped negative seed to 0 for Cohere /v2/chat")
		}
		if err := x.Wire.Set("seed", v); err != nil {
			return err
		}
	}
	if stop := x.Canonical.Get("stopSequences"); stop.IsArray() && len(stop.Array()) > 0 {
		arr := stop.Array()
		limit := len(arr)
		if limit > 5 {
			limit = 5
			x.AuditTransformed("$.stop_sequences", "prefix-trimmed stop_sequences to 5 items for Cohere /v2/chat")
		}
		seqs := make([]string, 0, limit)
		for i := range limit {
			seqs = append(seqs, arr[i].String())
		}
		if err := x.Wire.Set("stop_sequences", seqs); err != nil {
			return err
		}
	}

	if err := applyCohereThinking(x); err != nil {
		return err
	}

	for _, kv := range [][2]string{
		{"documents", "documents"},
		{"citationOptions", "citation_options"},
		{"safetyMode", "safety_mode"},
		{"strictTools", "strict_tools"},
		{"logprobs", "logprobs"},
		{"priority", "priority"},
	} {
		if v := x.Canonical.Get("providerOptions." + namespace + "." + kv[0]); v.Exists() && v.Type != gjson.Null {
			if err := x.Wire.Set(kv[1], json.RawMessage(v.Raw)); err != nil {
				return err
			}
		}
	}
	return nil
}

func applyCohereThinking(x *structure.Exchange) error {
	if th := x.Canonical.Get("providerOptions." + namespace + ".thinking"); th.IsObject() {
		typ := th.Get("type").String()
		if typ == "" {
			typ = "enabled"
		}
		out := map[string]any{"type": typ}
		if tb := th.Get("tokenBudget"); tb.Type == gjson.Number && tb.Int() >= 1 && typ == "enabled" {
			out["token_budget"] = tb.Int()
		} else if tb := th.Get("token_budget"); tb.Type == gjson.Number && tb.Int() >= 1 && typ == "enabled" {
			out["token_budget"] = tb.Int()
		}
		return x.Wire.Set("thinking", out)
	}
	eff := x.Canonical.Get("reasoning").String()
	if eff == "" {
		eff = x.Canonical.Get("ext.ReasoningConfig.effort").String()
	}
	budget := x.Canonical.Get("ext.ReasoningConfig.budgetTokens")
	switch {
	case eff == "none":
		return x.Wire.Set("thinking", map[string]any{"type": "disabled"})
	case budget.Type == gjson.Number && budget.Int() > 0:
		return x.Wire.Set("thinking", map[string]any{"type": "enabled", "token_budget": max(budget.Int(), 1)})
	case eff != "":
		return x.Wire.Set("thinking", map[string]any{"type": "enabled"})
	}
	return nil
}

// FinalizeRequest handles finalize request.
func FinalizeRequest(x *structure.Exchange) error {
	if x.Wire.Get("response_format").Exists() &&
		(len(x.Wire.Get("tools").Array()) > 0 || len(x.Wire.Get("documents").Array()) > 0) {
		if x.Wire.Get("response_format.type").String() != "text" {
			x.AuditLossy("$.response_format", "omitted response_format because Cohere /v2/chat forbids combining response_format with tools or documents")
		}
		_ = x.Wire.Delete("response_format")
	}
	if x.Wire.Get("tool_choice").String() == "REQUIRED" {
		tools := x.Wire.Get("tools").Array()
		if len(tools) == 0 {
			_ = x.Wire.Delete("tool_choice")
		} else if x.Canonical.Get("toolChoice.type").String() == "tool" {
			target := x.Canonical.Get("toolChoice.toolName").String()
			var filtered []json.RawMessage
			for _, item := range tools {
				if item.Get("function.name").String() == target {
					filtered = append(filtered, json.RawMessage(item.Raw))
				}
			}
			if len(filtered) > 0 && len(filtered) < len(tools) {
				if err := x.Wire.Set("tools", filtered); err != nil {
					return err
				}
			}
			x.AuditTransformed("$.tool_choice", "narrowed tools[] to named function and set tool_choice=REQUIRED for Cohere /v2/chat")
		}
	}
	return nil
}

// DecodeSettings decodes settings from wire format.
func DecodeSettings(x *structure.Exchange) error {
	if t := x.Wire.Get("temperature"); t.Type == gjson.Number {
		_ = x.Canonical.Set("temperature", t.Float())
	}
	if p := x.Wire.Get("p"); p.Type == gjson.Number {
		_ = x.Canonical.Set("topP", p.Float())
	}
	if k := x.Wire.Get("k"); k.Type == gjson.Number {
		_ = x.Canonical.Set("topK", k.Int())
	}
	if fp := x.Wire.Get("frequency_penalty"); fp.Type == gjson.Number {
		_ = x.Canonical.Set("frequencyPenalty", fp.Float())
	}
	if pp := x.Wire.Get("presence_penalty"); pp.Type == gjson.Number {
		_ = x.Canonical.Set("presencePenalty", pp.Float())
	}
	if mt := x.Wire.Get("max_tokens"); mt.Type == gjson.Number {
		_ = x.Canonical.Set("maxOutputTokens", mt.Int())
	}
	if s := x.Wire.Get("seed"); s.Type == gjson.Number {
		_ = x.Canonical.Set("seed", s.Int())
	}
	if stop := x.Wire.Get("stop_sequences"); stop.IsArray() {
		seqs := make([]string, 0, len(stop.Array()))
		for _, item := range stop.Array() {
			seqs = append(seqs, item.String())
		}
		_ = x.Canonical.Set("stopSequences", seqs)
	}
	if th := x.Wire.Get("thinking"); th.IsObject() {
		_ = x.Canonical.Set("providerOptions."+namespace+".thinking", json.RawMessage(th.Raw))
		cfg := ext.ReasoningConfig{}
		switch th.Get("type").String() {
		case "disabled":
			eff := ext.ReasoningConfigEffortNone
			cfg.Effort = &eff
			_ = x.Canonical.Set("reasoning", "none")
		case "enabled":
			eff := ext.ReasoningConfigEffortMedium
			cfg.Effort = &eff
			_ = x.Canonical.Set("reasoning", "medium")
			if tb := th.Get("token_budget"); tb.Type == gjson.Number && tb.Int() > 0 {
				cfg.BudgetTokens = structure.Ptr(tb.Int())
			}
		}
		_ = x.Canonical.Set("ext.ReasoningConfig", cfg)
	}
	for _, kv := range [][2]string{
		{"documents", "documents"},
		{"citation_options", "citationOptions"},
		{"safety_mode", "safetyMode"},
		{"logprobs", "logprobs"},
		{"priority", "priority"},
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
