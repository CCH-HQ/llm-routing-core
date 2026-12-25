// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var hostedToolTypes = map[string]bool{
	"code_interpreter": true, "file_search": true, "image_generation": true, "web_search_preview": true, "web_search": true,
	"mcp": true, "apply_patch": true, "computer": true, "programmatic_tool_calling": true,
}

var allowedToolTypes = map[string]bool{
	"file_search": true, "web_search": true, "web_search_preview": true, "image_generation": true, "code_interpreter": true,
	"computer": true, "apply_patch": true, "shell": true, "local_shell": true, "programmatic_tool_calling": true,
}

const mcpAllowedPrefix = "mcp:"

// PrepareTools handles prepare tools.
func (d Dialect) PrepareTools(x *structure.Exchange) error {
	if v := d.option(x, "parallelToolCalls"); v.Exists() && v.Type != gjson.Null {
		if err := x.Wire.Set("parallel_tool_calls", v.Bool()); err != nil {
			return err
		}
	}
	raw := x.Canonical.Get("tools")
	if !raw.Exists() {
		return nil
	}
	var tools []v4.LanguageModelCallOptionsTools
	if err := json.Unmarshal([]byte(raw.Raw), &tools); err != nil {
		return fmt.Errorf("canonical tools: %w", err)
	}
	if len(tools) == 0 {
		return nil
	}
	var out []any
	namespaces := map[string]map[string]any{}

	inNamespace := func(t v4.LanguageModelCallOptionsTools, tool any) bool {
		ns := d.partOption(t.ProviderOptions, "namespace")
		if !ns.IsObject() {
			return false
		}
		name := ns.Get("name").String()
		nt, ok := namespaces[name]
		if !ok {
			nt = map[string]any{"type": "namespace", "name": name, "description": ns.Get("description").String(), "tools": []any{}}
			namespaces[name] = nt
			out = append(out, nt)
		}
		nt["tools"] = append(nt["tools"].([]any), tool)
		return true
	}
	for _, t := range tools {
		if t.Type == v4.LanguageModelCallOptionsToolsTypeFunction {
			fn := map[string]any{"type": "function", "name": t.Name}
			if t.Description != nil {
				fn["description"] = *t.Description
			}
			if t.InputSchema != nil {
				fn["parameters"] = t.InputSchema
			}
			switch {
			case t.Strict != nil:
				fn["strict"] = *t.Strict
			case d.StrictDefault:
				fn["strict"] = false
			}
			if !inNamespace(t, fn) {
				out = append(out, fn)
			}
			continue
		}
		id := structure.Deref(t.ID)
		typ, ok := strings.CutPrefix(id, d.Namespace+".")
		if !ok {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "provider-defined tool " + id})
			continue
		}
		obj := map[string]json.RawMessage{}
		if len(t.Args) > 0 {
			if err := json.Unmarshal(t.Args, &obj); err != nil {
				return fmt.Errorf("provider tool %s args: %w", id, err)
			}
		}
		obj["type"] = mustJSON(typ)
		if typ == "custom" {
			obj["name"] = mustJSON(t.Name)
		}
		if !inNamespace(t, obj) {
			out = append(out, obj)
		}
	}
	return x.Wire.Set("tools", out)
}

// DecodeTools decodes tools from wire format.
func (d Dialect) DecodeTools(x *structure.Exchange) error {
	if p := x.Wire.Get("parallel_tool_calls"); p.Type == gjson.True || p.Type == gjson.False {
		if err := x.Canonical.Set("providerOptions."+d.Namespace+".parallelToolCalls", p.Bool()); err != nil {
			return err
		}
	}
	if d.Namespace == "openai" && x.Wire.Get("background").Type == gjson.True {
		if err := x.Canonical.Set("providerOptions.openai.background", true); err != nil {
			return err
		}
	}
	raw := x.Wire.Get("tools")
	if !raw.IsArray() {
		return nil
	}
	var out []v4.LanguageModelCallOptionsTools
	var fn func(path string, t gjson.Result, ns *gjson.Result) error
	fn = func(path string, t gjson.Result, ns *gjson.Result) error {
		if !t.IsObject() {
			x.Tolerate(path, structure.TolerateDropped)
			return nil
		}
		switch typ := t.Get("type").String(); typ {
		case "function":
			ft := v4.LanguageModelCallOptionsTools{Type: v4.LanguageModelCallOptionsToolsTypeFunction, Name: t.Get("name").String()}
			if v := t.Get("description"); v.Exists() {
				ft.Description = structure.Ptr(v.String())
			}
			if v := t.Get("strict"); v.Exists() && v.Type != gjson.Null {
				ft.Strict = structure.Ptr(v.Bool())
			}
			js, dropped := structure.DecodeToolSchema(t.Get("parameters"))
			for _, field := range dropped {
				x.Tolerate(path+".parameters."+field, structure.TolerateSchemaFieldsDropped)
			}
			ft.InputSchema = js
			if ns != nil {
				opts, err := d.options(map[string]any{"namespace": map[string]string{"name": ns.Get("name").String(), "description": ns.Get("description").String()}})
				if err != nil {
					return err
				}
				ft.ProviderOptions = opts
			}
			out = append(out, ft)
		case "namespace":
			for j, inner := range t.Get("tools").Array() {
				if err := fn(fmt.Sprintf("%s.tools[%d]", path, j), inner, &t); err != nil {
					return err
				}
			}
		default:
			args := map[string]json.RawMessage{}
			t.ForEach(func(k, v gjson.Result) bool {
				if k.String() != "type" {
					args[k.String()] = json.RawMessage(v.Raw)
				}
				return true
			})
			name := t.Get("name").String()
			if name == "" {
				name = typ
			}
			pt := v4.LanguageModelCallOptionsTools{Type: v4.LanguageModelCallOptionsToolsTypeProvider, ID: structure.Ptr(d.Namespace + "." + typ), Name: name, Args: mustJSON(args)}
			if ns != nil {

				opts, err := d.options(map[string]any{"namespace": map[string]string{"name": ns.Get("name").String(), "description": ns.Get("description").String()}})
				if err != nil {
					return err
				}
				pt.ProviderOptions = opts
			}
			out = append(out, pt)
		}
		return nil
	}
	for i, t := range raw.Array() {
		if err := fn(fmt.Sprintf("tools[%d]", i), t, nil); err != nil {
			return fmt.Errorf("tools: %w", err)
		}
	}
	return x.Canonical.Set("tools", out)
}

// PrepareToolChoice handles prepare tool choice.
func (d Dialect) PrepareToolChoice(x *structure.Exchange) error {
	if allowed := d.option(x, "allowedTools"); len(allowed.Get("toolNames").Array()) > 0 && len(x.Canonical.Get("tools").Array()) > 0 {
		if d.AllowedToolChoice {
			choice, err := d.allowedToolChoice(x, allowed)
			if err != nil {
				return err
			}
			return x.Wire.Set("tool_choice", choice)
		}
		x.AuditLossy("$.tool_choice.tools", "the target tool_choice has no allowed_tools form; every declared tool stays callable")
	}
	raw := x.Canonical.Get("toolChoice")
	if !raw.Exists() {
		return nil
	}
	if d.Namespace == "xai" && len(x.Canonical.Get("tools").Array()) == 0 {
		x.AuditLossy("$.tool_choice", "omitted tool_choice when tools array is empty on xAI Responses")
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
		name := structure.Deref(tc.ToolName)
		choiceNS := d.option(x, "toolChoiceNamespace").String()
		for _, t := range x.Canonical.Get("tools").Array() {
			if t.Get("type").String() != "provider" || t.Get("name").String() != name {
				continue
			}
			typ := strings.TrimPrefix(t.Get("id").String(), d.Namespace+".")
			if hostedToolTypes[typ] && choiceNS == "" {
				return x.Wire.Set("tool_choice", map[string]string{"type": typ})
			}
			if typ == "custom" {
				toolNS := t.Get("providerOptions." + d.Namespace + ".namespace.name").String()
				if choiceNS != "" && toolNS != choiceNS {
					continue
				}
				if choiceNS == "" && toolNS != "" {
					continue
				}
				choice := map[string]string{"type": "custom", "name": name}
				if choiceNS != "" && d.Namespace != "xai" {
					choice["namespace"] = choiceNS
				}
				return x.Wire.Set("tool_choice", choice)
			}
		}
		choice := map[string]string{"type": "function", "name": name}
		if choiceNS != "" && d.Namespace != "xai" {
			choice["namespace"] = choiceNS
		}
		return x.Wire.Set("tool_choice", choice)
	}
	return fmt.Errorf("unsupported tool choice %q", tc.Type)
}

func (d Dialect) allowedToolChoice(x *structure.Exchange, allowed gjson.Result) (map[string]any, error) {
	tools := x.Canonical.Get("tools").Array()
	names := allowed.Get("toolNames").Array()
	entries := make([]map[string]string, 0, len(names))
	seen := map[string]bool{}
	add := func(typ, key, value string) {
		if id := typ + "\x00" + value; !seen[id] {
			seen[id] = true
			entry := map[string]string{"type": typ}
			if key != "" {
				entry[key] = value
			}
			entries = append(entries, entry)
		}
	}
	var dropped []string
	drop := func(name, details string) {
		x.Warn(structure.Warning{Type: "unsupported", Feature: fmt.Sprintf("allowedTools entry %q", name), Details: details + "; the tool is removed from the allowed tools"})
		dropped = append(dropped, name)
	}
	for _, n := range names {
		name := n.String()
		label, server := strings.CutPrefix(name, mcpAllowedPrefix)
		matched := false
		for _, t := range tools {
			if t.Get("type").String() != "provider" {
				if server || t.Get("name").String() != name {
					continue
				}
				matched = true
				po := t.Get("providerOptions." + d.Namespace)
				switch {
				case po.Get("namespace").IsObject():
					drop(name, "tools inside an OpenAI tool namespace are not visible to tool_choice.allowed_tools")
				case po.Get("deferLoading").Bool():
					drop(name, "deferred tools are not visible to tool_choice.allowed_tools")
				default:
					add("function", "name", name)
				}
				continue
			}
			typ := strings.TrimPrefix(t.Get("id").String(), d.Namespace+".")
			if typ == "mcp" {
				if serverLabel := t.Get("args.server_label").String(); (server && serverLabel == label) || name == "mcp" {
					matched = true
					add("mcp", "server_label", serverLabel)
				}
				continue
			}
			if server || (t.Get("name").String() != name && typ != name) {
				continue
			}
			matched = true
			switch {
			case typ == "custom":
				add("custom", "name", t.Get("name").String())
			case allowedToolTypes[typ]:
				add(typ, "", "")
			default:
				drop(name, "OpenAI does not support "+typ+" tools in tool_choice.allowed_tools")
			}
		}
		switch {
		case matched:
		case server:
			drop(name, "the MCP server is not part of the tools for this request")
		default:
			x.Warn(structure.Warning{Type: "unsupported", Feature: fmt.Sprintf("allowedTools entry %q", name), Details: "the tool is not part of the tools for this request and is sent as a function tool"})
			add("function", "name", name)
		}
	}
	if len(entries) == 0 {
		return nil, &structure.UnsupportedError{Field: "tool_choice", Reason: "allowed_tools with only tools that cannot be allow-listed (" + strings.Join(dropped, ", ") + ")"}
	}
	mode := string(v4.LanguageModelToolChoiceTypeAuto)
	if allowed.Get("mode").String() == string(v4.LanguageModelToolChoiceTypeRequired) {
		mode = string(v4.LanguageModelToolChoiceTypeRequired)
	}
	return map[string]any{"type": "allowed_tools", "mode": mode, "tools": entries}, nil
}

func allowedToolName(entry gjson.Result) string {
	typ := entry.Get("type").String()
	switch typ {
	case "function", "custom":
		return entry.Get("name").String()
	case "mcp":
		if label := entry.Get("server_label").String(); label != "" {
			return mcpAllowedPrefix + label
		}
	}
	return typ
}

// DecodeToolChoice decodes tool choice from wire format.
func (d Dialect) DecodeToolChoice(x *structure.Exchange) error {
	v := x.Wire.Get("tool_choice")
	if !v.Exists() || v.Type == gjson.Null {
		return nil
	}
	tc := v4.LanguageModelToolChoice{}
	switch {
	case v.Type == gjson.String:
		switch v.Str {
		case "auto", "none", "required":
			tc.Type = v4.LanguageModelToolChoiceType(v.Str)
		default:

			x.Tolerate("tool_choice", structure.TolerateDefaultValue)
			tc.Type = v4.LanguageModelToolChoiceTypeAuto
		}
	case v.IsObject():
		tc.Type = v4.LanguageModelToolChoiceTypeTool
		name := v.Get("name").String()
		if name == "" {
			name = v.Get("type").String()
		}
		if v.Get("type").String() == "allowed_tools" {
			tc.Type = v4.LanguageModelToolChoiceType(v.Get("mode").String())
			if tc.Type != v4.LanguageModelToolChoiceTypeAuto && tc.Type != v4.LanguageModelToolChoiceTypeRequired {
				tc.Type = v4.LanguageModelToolChoiceTypeAuto
			}
			name = ""
			list := v.Get("tools")
			names := make([]string, 0, len(list.Array()))
			for i, entry := range list.Array() {
				if n := allowedToolName(entry); n != "" {
					names = append(names, n)
				} else {
					x.Tolerate(fmt.Sprintf("tool_choice.tools[%d]", i), structure.TolerateDropped)
				}
			}
			switch {
			case len(names) > 0:
				if err := x.Canonical.Set("providerOptions."+d.Namespace+".allowedTools", map[string]any{"mode": string(tc.Type), "toolNames": names}); err != nil {
					return err
				}
			case list.IsArray() && len(list.Array()) == 0 && tc.Type == v4.LanguageModelToolChoiceTypeAuto:
				tc.Type = v4.LanguageModelToolChoiceTypeNone
			}
		}
		if name != "" {
			tc.ToolName = structure.Ptr(name)
		}
		if ns := v.Get("namespace").String(); ns != "" && v.Get("type").String() != "allowed_tools" {
			if err := x.Canonical.Set("providerOptions."+d.Namespace+".toolChoiceNamespace", ns); err != nil {
				return err
			}
		}
	default:
		x.Tolerate("tool_choice", structure.TolerateDefaultValue)
		tc.Type = v4.LanguageModelToolChoiceTypeAuto
	}
	return x.Canonical.Set("toolChoice", tc)
}

// ConvertResponseFormat handles convert response format.
func (d Dialect) ConvertResponseFormat(x *structure.Exchange) error {
	rf := x.Canonical.Get("responseFormat")
	if rf.Get("type").String() == "json" {
		format := map[string]any{"type": "json_object"}
		if s := rf.Get("schema"); s.Exists() {
			strict := true
			if v := d.option(x, "strictJsonSchema"); v.Exists() && v.Type != gjson.Null {
				strict = v.Bool()
			}
			name := rf.Get("name").String()
			if name == "" {
				name = "response"
			}
			format = map[string]any{"type": "json_schema", "strict": strict, "name": name, "schema": json.RawMessage(s.Raw)}
			if desc := rf.Get("description"); desc.Exists() {
				format["description"] = desc.String()
			}
		}
		if err := x.Wire.Set("text.format", format); err != nil {
			return err
		}
	}
	if v := d.option(x, "textVerbosity"); v.Exists() {
		return x.Wire.Set("text.verbosity", v.String())
	}
	return nil
}

// DecodeResponseFormat decodes response format from wire format.
func (d Dialect) DecodeResponseFormat(x *structure.Exchange) error {
	if v := x.Wire.Get("text.verbosity"); v.Exists() {
		if err := x.Canonical.Set("providerOptions."+d.Namespace+".textVerbosity", v.String()); err != nil {
			return err
		}
	}
	f := x.Wire.Get("text.format")
	switch f.Get("type").String() {
	case "json_object":
		return x.Canonical.Set("responseFormat", map[string]string{"type": "json"})
	case "json_schema":
		rf := map[string]any{"type": "json"}
		if s := f.Get("schema"); s.Exists() {
			rf["schema"] = json.RawMessage(s.Raw)
		} else {
			x.Tolerate("text.format.schema", structure.TolerateDropped)
		}
		if n := f.Get("name"); n.Exists() {
			rf["name"] = n.String()
		}
		if desc := f.Get("description"); desc.Exists() {
			rf["description"] = desc.String()
		}
		if s := f.Get("strict"); s.Exists() {
			if err := x.Canonical.Set("providerOptions."+d.Namespace+".strictJsonSchema", s.Bool()); err != nil {
				return err
			}
		}
		return x.Canonical.Set("responseFormat", rf)
	}
	return nil
}

// ApplyReasoning handles apply reasoning.
func (d Dialect) ApplyReasoning(x *structure.Exchange) error {
	effort := d.option(x, "reasoningEffort").String()
	if effort == "" {
		if r := x.Canonical.Get("reasoning").String(); r != "" && r != string(v4.LanguageModelCallOptionsReasoningProviderDefault) {
			effort = r
		}
	}
	cfg := x.Canonical.Get("ext.ReasoningConfig")
	if effort == "" {
		effort = cfg.Get("effort").String()
	}
	summary := d.option(x, "reasoningSummary")
	if !summary.Exists() {
		summary = cfg.Get("summary")
	}
	reasoning, err := d.isReasoningModel(x)
	if err != nil {
		return err
	}

	// Persistent reasoning is an OpenAI Responses client's explicit choice; a model-trait guess never drops it. From
	// other clients an effort like "disabled" is an ordinary unknown effort.
	persistent := x.Call.ClientCodec == "openai_responses" && canonical.IsPersistentReasoning(effort, d.option(x, "reasoningExperimental"))
	reasoningMode := d.option(x, "reasoningMode")
	reasoningContext := d.option(x, "reasoningContext")
	reasoningGenerateSummary := d.option(x, "reasoningGenerateSummary")
	explicitResponsesReasoning := x.Call.ClientCodec == "openai_responses" &&
		((reasoningContext.Exists() && reasoningContext.Type != gjson.Null) ||
			(reasoningGenerateSummary.Exists() && reasoningGenerateSummary.Type != gjson.Null) ||
			(reasoningMode.Exists() && reasoningMode.Type != gjson.Null))
	if !reasoning && len(x.Call.ReasoningEfforts) == 0 && !persistent {
		if summary.Exists() {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "reasoningSummary", Details: "reasoningSummary is not supported for non-reasoning models"})
		}
		if effort != "" {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "reasoningEffort", Details: "reasoningEffort is not supported for non-reasoning models"})
		}
		if !explicitResponsesReasoning {
			return nil
		}
		out := map[string]any{}
		if reasoningMode.Exists() && reasoningMode.Type != gjson.Null {
			out["mode"] = reasoningMode.String()
		}
		if reasoningContext.Exists() && reasoningContext.Type != gjson.Null {
			out["context"] = json.RawMessage(reasoningContext.Raw)
		}
		if reasoningGenerateSummary.Exists() && reasoningGenerateSummary.Type != gjson.Null {
			out["generate_summary"] = json.RawMessage(reasoningGenerateSummary.Raw)
		}
		if len(out) > 0 {
			return x.Wire.Set("reasoning", out)
		}
		return nil
	}
	if effort == "" {
		thinkingOff := strings.EqualFold(strings.TrimSpace(cfg.Get("mode").String()), "disabled") ||
			(cfg.Get("enabled").IsBool() && !cfg.Get("enabled").Bool())
		if thinkingOff && (reasoning || len(x.Call.ReasoningEfforts) > 0) {
			effort = "none"
		}
	}
	if effort == "" && !summary.Exists() && cfg.Get("budgetTokens").Exists() {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "reasoning.budgetTokens", Details: "Responses accepts reasoning.effort only"})
	}
	out := map[string]any{}
	if effort != "" {
		effort, _ = x.ResolveReasoningEffort("reasoning.effort", effort, nil)
		out["effort"] = effort
	}
	switch {
	case summary.Exists() && summary.Type != gjson.Null:
		out["summary"] = summary.String()
	case effort != "" && effort != "none" && !persistent:
		out["summary"] = "detailed"
	}
	if reasoningMode.Exists() && reasoningMode.Type != gjson.Null {
		out["mode"] = reasoningMode.String()
	}
	if reasoningContext.Exists() && reasoningContext.Type != gjson.Null {
		out["context"] = json.RawMessage(reasoningContext.Raw)
	}
	if reasoningGenerateSummary.Exists() && reasoningGenerateSummary.Type != gjson.Null {
		out["generate_summary"] = json.RawMessage(reasoningGenerateSummary.Raw)
	}
	if e := d.option(x, "reasoningExperimental"); e.IsObject() {
		out["experimental"] = json.RawMessage(e.Raw)
	}
	if len(out) > 0 {
		if err := x.Wire.Set("reasoning", out); err != nil {
			return err
		}
	}
	if !d.store(x) {
		include := []string{}
		for _, v := range x.Wire.Get("include").Array() {
			include = append(include, v.String())
		}
		for _, v := range include {
			if v == "reasoning.encrypted_content" {
				return nil
			}
		}
		return x.Wire.Set("include", append(include, "reasoning.encrypted_content"))
	}
	return nil
}

// DecodeReasoning decodes reasoning from wire format.
func (d Dialect) DecodeReasoning(x *structure.Exchange) error {
	r := x.Wire.Get("reasoning")
	if !r.IsObject() {
		return nil
	}
	cfg := ext.ReasoningConfig{}
	if e := r.Get("effort"); e.Type == gjson.String {
		eff := ext.ReasoningConfigEffort(e.Str)
		cfg.Effort = &eff
		switch v4.LanguageModelCallOptionsReasoning(e.Str) {
		case v4.LanguageModelCallOptionsReasoningNone, v4.LanguageModelCallOptionsReasoningMinimal, v4.LanguageModelCallOptionsReasoningLow,
			v4.LanguageModelCallOptionsReasoningMedium, v4.LanguageModelCallOptionsReasoningHigh, v4.LanguageModelCallOptionsReasoningXhigh:
			if err := x.Canonical.Set("reasoning", e.Str); err != nil {
				return err
			}
		default:
			if err := x.Canonical.Set("providerOptions."+d.Namespace+".reasoningEffort", e.Str); err != nil {
				return err
			}
		}
	}
	if s := r.Get("summary"); s.Type == gjson.String {
		cfg.Summary = structure.Ptr(s.Str)
		if err := x.Canonical.Set("providerOptions."+d.Namespace+".reasoningSummary", s.Str); err != nil {
			return err
		}
	}
	// reasoning.mode, reasoning.context, reasoning.generate_summary, and reasoning.experimental
	// (persistent reasoning: {persistent: {deadline: "24h"}}) only exist on the Responses API;
	// keep them so a Responses upstream gets them back (ApplyReasoning) and other formats refuse them.
	if m := r.Get("mode"); m.Type == gjson.String {
		if err := x.Canonical.Set("providerOptions."+d.Namespace+".reasoningMode", m.Str); err != nil {
			return err
		}
	}
	if c := r.Get("context"); c.Exists() && c.Type != gjson.Null {
		if err := x.Canonical.Set("providerOptions."+d.Namespace+".reasoningContext", json.RawMessage(c.Raw)); err != nil {
			return err
		}
	}
	if gs := r.Get("generate_summary"); gs.Exists() && gs.Type != gjson.Null {
		if err := x.Canonical.Set("providerOptions."+d.Namespace+".reasoningGenerateSummary", json.RawMessage(gs.Raw)); err != nil {
			return err
		}
	}
	if e := r.Get("experimental"); e.IsObject() {
		if err := x.Canonical.Set("providerOptions."+d.Namespace+".reasoningExperimental", json.RawMessage(e.Raw)); err != nil {
			return err
		}
	}
	return x.Canonical.Set("ext.ReasoningConfig", cfg)
}

// ApplyHeaders handles apply headers.
func (d Dialect) ApplyHeaders(x *structure.Exchange) error {
	for k, v := range x.Canonical.Get("headers").Map() {
		x.Wire.Header.Set(k, v.String())
	}
	return nil
}
