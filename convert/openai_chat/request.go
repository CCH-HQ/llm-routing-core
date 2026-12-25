// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type chatTool struct {
	Type     string            `json:"type"`
	Function chatToolFunction2 `json:"function"`
}

type chatToolFunction2 struct {
	Name        string          `json:"name"`
	Description *string         `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
	Strict      *bool           `json:"strict,omitempty"`
}

// PrepareTools handles prepare tools.
func PrepareTools(x *structure.Exchange) error {
	azureInference := x.Call.Endpoint == "azure_inference.conversation.chat_completions.create"
	ptc := option(x, "parallelToolCalls")
	hasPTC := ptc.Exists() && ptc.Type != gjson.Null

	var out []chatTool
	if raw := x.Canonical.Get("tools"); raw.Exists() {
		var tools []v4.LanguageModelCallOptionsTools
		if err := json.Unmarshal([]byte(raw.Raw), &tools); err != nil {
			return fmt.Errorf("canonical tools: %w", err)
		}
		if len(tools) > 0 {
			out = make([]chatTool, 0, len(tools))
			webSearch := false
			for _, t := range tools {
				if t.Type == v4.LanguageModelCallOptionsToolsTypeProvider && webSearchToolIDs[structure.Deref(t.ID)] && !webSearch {
					if azureInference {
						return &structure.UnsupportedError{Field: "web_search_options", Reason: "Azure AI Model Inference does not support hosted web_search_options"}
					}
					if strings.HasPrefix(x.Call.Endpoint, xaiEndpointPrefix) {
						return &structure.UnsupportedError{Field: "web_search_options", Reason: "xAI Chat Completions does not support hosted web_search_options; use /v1/responses"}
					}
					opts, err := encodeWebSearchOptions(x, t)
					if err != nil {
						return err
					}
					if err := x.Wire.Set("web_search_options", opts); err != nil {
						return err
					}
					webSearch = true
					continue
				}
				if t.Type != v4.LanguageModelCallOptionsToolsTypeFunction {
					x.Warn(structure.Warning{Type: "unsupported", Feature: "tool:" + t.Name})
					continue
				}
				fn := chatToolFunction2{Name: t.Name, Description: t.Description, Strict: t.Strict}
				if t.InputSchema != nil {
					schema, err := structure.MarshalRaw(t.InputSchema)
					if err != nil {
						return err
					}
					fn.Parameters = schema
				}
				out = append(out, chatTool{Type: "function", Function: fn})
			}
		}
	}

	if len(out) == 0 {
		if hasPTC {
			if azureInference {
				x.Warn(structure.Warning{Type: "unsupported", Feature: "parallel_tool_calls", Details: "Azure AI Model Inference does not declare parallel_tool_calls; omitted."})
			} else {
				x.AuditLossy("$.parallel_tool_calls", "omitted parallel_tool_calls because Chat Completions requires non-empty tools")
			}
		}
		return nil
	}

	if hasPTC {
		if azureInference {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "parallel_tool_calls", Details: "Azure AI Model Inference does not declare parallel_tool_calls; omitted."})
		} else if err := x.Wire.Set("parallel_tool_calls", ptc.Bool()); err != nil {
			return err
		}
	}

	b, err := structure.MarshalRaw(out)
	if err != nil {
		return err
	}
	return x.Wire.SetRaw("tools", b)
}

// DecodeTools decodes tools from wire format.
func DecodeTools(x *structure.Exchange) error {
	if p := x.Wire.Get("parallel_tool_calls"); p.Type == gjson.True || p.Type == gjson.False {
		if err := x.Canonical.Set("providerOptions."+namespace+".parallelToolCalls", p.Bool()); err != nil {
			return err
		}
	}
	raw := x.Wire.Get("tools")
	if raw.Exists() && raw.Type != gjson.Null && !raw.IsArray() {
		x.Tolerate("tools", structure.TolerateDropped)
	}
	tools := raw.Array()
	opts := x.Wire.Get("web_search_options")
	webSearch := opts.IsObject()
	if opts.Exists() && opts.Type != gjson.Null && !webSearch {
		x.Tolerate("web_search_options", structure.TolerateDropped)
	}
	if !raw.IsArray() && !webSearch {
		return nil
	}
	out := make([]v4.LanguageModelCallOptionsTools, 0, len(tools)+1)
	for i, t := range tools {
		path := fmt.Sprintf("tools[%d]", i)
		if !t.IsObject() {
			x.Tolerate(path, structure.TolerateDropped)
			continue
		}
		typ := t.Get("type").String()
		if typ != "function" {
			args := map[string]json.RawMessage{}
			t.ForEach(func(k, v gjson.Result) bool {
				if k.String() != "type" {
					args[k.String()] = json.RawMessage(v.Raw)
				}
				return true
			})
			x.Tolerate(path, structure.TolerateProviderTool)
			b, err := structure.MarshalRaw(args)
			if err != nil {
				return err
			}
			out = append(out, v4.LanguageModelCallOptionsTools{Type: v4.LanguageModelCallOptionsToolsTypeProvider, ID: structure.Ptr(namespace + "." + typ), Name: typ, Args: b})
			continue
		}
		fn := t.Get("function")
		ct := v4.LanguageModelCallOptionsTools{Type: v4.LanguageModelCallOptionsToolsTypeFunction, Name: fn.Get("name").String()}
		if d := fn.Get("description"); d.Exists() && d.Type != gjson.Null {
			ct.Description = structure.Ptr(d.String())
		}
		if s := fn.Get("strict"); s.Exists() && s.Type != gjson.Null {
			ct.Strict = structure.Ptr(s.Bool())
		}
		schema, dropped := structure.DecodeToolSchema(fn.Get("parameters"))
		for _, field := range dropped {
			x.Tolerate(path+".function.parameters."+field, structure.TolerateSchemaFieldsDropped)
		}
		ct.InputSchema = schema
		out = append(out, ct)
	}
	if webSearch {
		t, err := decodeWebSearchOptions(opts)
		if err != nil {
			return err
		}
		out = append(out, t)
	}
	b, err := structure.MarshalRaw(out)
	if err != nil {
		return err
	}
	return x.Canonical.SetRaw("tools", b)
}

func hasChatWireTools(x *structure.Exchange) bool {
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
	if !hasChatWireTools(x) {
		if tc := x.Canonical.Get("toolChoice"); tc.Exists() && tc.Type != gjson.Null {
			if strings.HasPrefix(x.Call.Endpoint, xaiEndpointPrefix) {
				x.AuditLossy("$.tool_choice", "omitted tool_choice when tools array is empty on xAI Chat Completions")
			} else {
				x.AuditLossy("$.tool_choice", "omitted tool_choice because Chat Completions requires non-empty tools")
			}
		}
		return nil
	}
	if choice := allowedToolChoice(x); choice != nil {
		return x.Wire.Set("tool_choice", choice)
	}
	raw := x.Canonical.Get("toolChoice")
	if !raw.Exists() {
		return nil
	}
	var tc v4.LanguageModelToolChoice
	if err := json.Unmarshal([]byte(raw.Raw), &tc); err != nil {
		return fmt.Errorf("canonical toolChoice: %w", err)
	}
	switch tc.Type {
	case v4.LanguageModelToolChoiceTypeAuto, v4.LanguageModelToolChoiceTypeNone, v4.LanguageModelToolChoiceTypeRequired:
		return x.Wire.Set("tool_choice", string(tc.Type))
	case v4.LanguageModelToolChoiceTypeTool:
		return x.Wire.Set("tool_choice", map[string]any{"type": "function", "function": map[string]string{"name": structure.Deref(tc.ToolName)}})
	}
	return fmt.Errorf("unsupported tool choice %q", tc.Type)
}

func allowedToolChoice(x *structure.Exchange) map[string]any {
	allowed := option(x, "allowedTools")
	names := allowed.Get("toolNames").Array()
	if len(names) == 0 {
		return nil
	}
	tools := x.Canonical.Get("tools").Array()
	if len(tools) == 0 {
		return nil
	}
	entries := make([]map[string]any, 0, len(names))
	for _, n := range names {
		for _, t := range tools {
			if t.Get("type").String() == string(v4.LanguageModelCallOptionsToolsTypeFunction) && t.Get("name").String() == n.String() {
				entries = append(entries, map[string]any{"type": "function", "function": map[string]string{"name": n.String()}})
				break
			}
		}
	}
	if len(entries) == 0 || strings.HasPrefix(x.Call.Endpoint, xaiEndpointPrefix) {
		x.AuditLossy("$.tool_choice.allowed_tools", "tool_choice cannot carry the allowed tools; every declared tool stays callable")
		return nil
	}
	mode := string(v4.LanguageModelToolChoiceTypeAuto)
	if allowed.Get("mode").String() == string(v4.LanguageModelToolChoiceTypeRequired) {
		mode = string(v4.LanguageModelToolChoiceTypeRequired)
	}
	return map[string]any{"type": "allowed_tools", "allowed_tools": map[string]any{"mode": mode, "tools": entries}}
}

// DecodeToolChoice decodes tool choice from wire format.
func DecodeToolChoice(x *structure.Exchange) error {
	v := x.Wire.Get("tool_choice")
	if !v.Exists() || v.Type == gjson.Null {
		return nil
	}
	var tc v4.LanguageModelToolChoice
	switch {
	case v.Type == gjson.String:
		switch v.Str {
		case "auto", "none", "required":
			tc.Type = v4.LanguageModelToolChoiceType(v.Str)
		default:

			x.Tolerate("tool_choice", structure.TolerateDefaultValue)
			tc.Type = v4.LanguageModelToolChoiceTypeAuto
		}
	case v.IsObject() && v.Get("type").String() == "allowed_tools":
		allowed := v.Get("allowed_tools")
		tc.Type = v4.LanguageModelToolChoiceType(allowed.Get("mode").String())
		if tc.Type != v4.LanguageModelToolChoiceTypeAuto && tc.Type != v4.LanguageModelToolChoiceTypeRequired {
			x.Tolerate("tool_choice.allowed_tools.mode", structure.TolerateDefaultValue)
			tc.Type = v4.LanguageModelToolChoiceTypeAuto
		}
		list := allowed.Get("tools")
		names := make([]string, 0, len(list.Array()))
		for i, entry := range list.Array() {
			name := entry.Get("function.name").String()
			if name == "" {
				name = entry.Get("custom.name").String()
			}
			if name == "" {
				x.Tolerate(fmt.Sprintf("tool_choice.allowed_tools.tools[%d]", i), structure.TolerateDropped)
				continue
			}
			names = append(names, name)
		}
		switch {
		case len(names) > 0:
			if err := x.Canonical.Set("providerOptions."+namespace+".allowedTools", map[string]any{"mode": string(tc.Type), "toolNames": names}); err != nil {
				return err
			}
		case list.IsArray() && len(list.Array()) == 0 && tc.Type == v4.LanguageModelToolChoiceTypeAuto:
			tc.Type = v4.LanguageModelToolChoiceTypeNone
		}
	case v.IsObject():
		tc.Type = v4.LanguageModelToolChoiceTypeTool
		tc.ToolName = structure.Ptr(v.Get("function.name").String())
	default:
		x.Tolerate("tool_choice", structure.TolerateDefaultValue)
		tc.Type = v4.LanguageModelToolChoiceTypeAuto
	}
	b, err := structure.MarshalRaw(tc)
	if err != nil {
		return err
	}
	return x.Canonical.SetRaw("toolChoice", b)
}

// ConvertResponseFormat handles convert response format.
func ConvertResponseFormat(x *structure.Exchange) error {
	raw := x.Canonical.Get("responseFormat")
	if !raw.Exists() {
		return nil
	}
	var rf v4.LanguageModelCallOptionsResponseFormat
	if err := json.Unmarshal([]byte(raw.Raw), &rf); err != nil {
		return fmt.Errorf("canonical responseFormat: %w", err)
	}
	if rf.Type != v4.LanguageModelCallOptionsResponseFormatTypeJSON {
		return nil
	}
	if rf.Schema == nil {
		return x.Wire.Set("response_format", map[string]string{"type": "json_object"})
	}
	strict := true
	if v := option(x, "strictJsonSchema"); v.Exists() && v.Type != gjson.Null {
		strict = v.Bool()
	}
	name := "response"
	if rf.Name != nil {
		name = *rf.Name
	}
	js := map[string]any{"schema": rf.Schema, "strict": strict, "name": name}
	if rf.Description != nil {
		js["description"] = *rf.Description
	}
	return x.Wire.Set("response_format", map[string]any{"type": "json_schema", "json_schema": js})
}

// DecodeResponseFormat decodes response format from wire format.
func DecodeResponseFormat(x *structure.Exchange) error {
	v := x.Wire.Get("response_format")
	if !v.Exists() || v.Type == gjson.Null {
		return nil
	}
	rf := map[string]json.RawMessage{}
	switch t := v.Get("type").String(); t {
	case "text":
		rf["type"] = mustString("text")
	case "json_object":
		rf["type"] = mustString("json")
	case "json_schema":
		rf["type"] = mustString("json")
		js := v.Get("json_schema")
		if s := js.Get("schema"); s.Exists() {
			rf["schema"] = json.RawMessage(s.Raw)
		}
		if n := js.Get("name"); n.Exists() && n.Type != gjson.Null {
			rf["name"] = mustString(n.String())
		}
		if d := js.Get("description"); d.Exists() && d.Type != gjson.Null {
			rf["description"] = mustString(d.String())
		}
		if s := js.Get("strict"); s.Type == gjson.True || s.Type == gjson.False {
			if err := x.Canonical.Set("providerOptions."+namespace+".strictJsonSchema", s.Bool()); err != nil {
				return err
			}
		}
	default:

		x.Tolerate("response_format.type", structure.TolerateDefaultValue)
		return nil
	}
	b, err := structure.MarshalRaw(rf)
	if err != nil {
		return err
	}
	return x.Canonical.SetRaw("responseFormat", b)
}

// ApplyReasoning handles apply reasoning.
func ApplyReasoning(x *structure.Exchange) error {
	effort := option(x, "reasoningEffort").String()
	if effort == "" {
		if r := x.Canonical.Get("reasoning").String(); r != "" && r != string(v4.LanguageModelCallOptionsReasoningProviderDefault) {
			effort = r
		}
	}
	cfg := x.Canonical.Get("ext.ReasoningConfig")
	if effort == "" {
		effort = cfg.Get("effort").String()
	}
	if effort == "" {
		thinkingOff := strings.EqualFold(strings.TrimSpace(cfg.Get("mode").String()), "disabled") ||
			(cfg.Get("enabled").IsBool() && !cfg.Get("enabled").Bool())
		if thinkingOff && x.Call.HasReasoningEfforts() {
			effort = "none"
		}
	}
	if effort == "" {
		if cfg.Get("budgetTokens").Exists() {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "reasoning.budgetTokens", Details: "Chat Completions accepts reasoning_effort only"})
		}
		return nil
	}
	effort, _ = x.ResolveReasoningEffort("reasoning_effort", effort, nil)
	if x.Call.Endpoint == "google.conversation.chat_completions.create~vertex" {
		switch strings.ToLower(effort) {
		case "none":
			x.AuditLossy("reasoning_effort", "Vertex AI OpenAI-compatible Chat Completions accepts minimal, low, medium, or high; none omitted")
			return nil
		case "xhigh", "max":
			x.AuditTransformed("reasoning_effort", "Vertex AI OpenAI-compatible Chat Completions supports up to high; "+effort+" lowered to high")
			effort = "high"
		}
	}
	return x.Wire.Set("reasoning_effort", effort)
}

// DecodeReasoning decodes reasoning from wire format.
func DecodeReasoning(x *structure.Exchange) error {
	v := x.Wire.Get("reasoning_effort")
	if !v.Exists() || v.Type == gjson.Null {
		return nil
	}
	switch v4.LanguageModelCallOptionsReasoning(v.Str) {
	case v4.LanguageModelCallOptionsReasoningNone, v4.LanguageModelCallOptionsReasoningMinimal, v4.LanguageModelCallOptionsReasoningLow,
		v4.LanguageModelCallOptionsReasoningMedium, v4.LanguageModelCallOptionsReasoningHigh, v4.LanguageModelCallOptionsReasoningXhigh:
		if err := x.Canonical.Set("reasoning", v.Str); err != nil {
			return err
		}
	default:

		if err := x.Canonical.Set("providerOptions."+namespace+".reasoningEffort", v.String()); err != nil {
			return err
		}
	}
	return x.Canonical.Set("ext.ReasoningConfig.effort", ext.ReasoningConfigEffort(v.String()))
}

// ApplyStreamOptions handles apply stream options.
func ApplyStreamOptions(w *structure.Wire) error {
	return w.Set("stream_options.include_usage", true)
}

// ApplyHeaders handles apply headers.
func ApplyHeaders(x *structure.Exchange) error {
	if raw := x.Canonical.Get("headers"); raw.Exists() {
		for k, v := range raw.Map() {
			x.Wire.Header.Set(k, v.String())
		}
	}
	if x.Call.Endpoint == "azure_inference.conversation.chat_completions.create" && x.Wire.Header.Get("extra-parameters") == "" {
		x.Wire.Header.Set("extra-parameters", "pass-through")
	}
	return nil
}
