// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/effortlevel"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var outputEfforts = effortlevel.AnthropicOutput()

type tool struct {
	Type         string          `json:"type,omitempty"`
	Name         string          `json:"name"`
	Description  *string         `json:"description,omitempty"`
	InputSchema  json.RawMessage `json:"input_schema,omitempty"`
	CacheControl json.RawMessage `json:"cache_control,omitempty"`
	Strict       *bool           `json:"strict,omitempty"`

	EagerInputStreaming bool `json:"eager_input_streaming,omitempty"`

	DeferLoading   *bool             `json:"defer_loading,omitempty"`
	AllowedCallers json.RawMessage   `json:"allowed_callers,omitempty"`
	InputExamples  []json.RawMessage `json:"input_examples,omitempty"`
}

const advancedToolUseBeta = "advanced-tool-use-2025-11-20"

func withToolOptions(po map[string]json.RawMessage, t gjson.Result) (map[string]json.RawMessage, error) {
	deferLoading, allowedCallers := t.Get("defer_loading"), t.Get("allowed_callers")
	hasDefer := deferLoading.Exists() && deferLoading.Type != gjson.Null
	hasCallers := allowedCallers.Exists() && allowedCallers.Type != gjson.Null
	if !hasDefer && !hasCallers {
		return po, nil
	}
	kv := map[string]json.RawMessage{}
	if raw, ok := po[namespace]; ok {
		if err := json.Unmarshal(raw, &kv); err != nil {
			return nil, fmt.Errorf("providerOptions.%s: %w", namespace, err)
		}
	}
	if hasDefer {
		kv["deferLoading"] = json.RawMessage(deferLoading.Raw)
	}
	if hasCallers {
		kv["allowedCallers"] = json.RawMessage(allowedCallers.Raw)
	}
	raw, err := structure.MarshalRaw(kv)
	if err != nil {
		return nil, err
	}
	if po == nil {
		po = map[string]json.RawMessage{}
	}
	po[namespace] = raw
	return po, nil
}

const betaHeader = "anthropic-beta"

func addBeta(w *structure.Wire, betas ...string) {
	var all []string
	for _, b := range append(strings.Split(w.Header.Get(betaHeader), ","), betas...) {
		b = strings.ToLower(strings.TrimSpace(b))
		if b != "" && !slices.Contains(all, b) {
			all = append(all, b)
		}
	}
	if len(all) > 0 {
		w.Header.Set(betaHeader, strings.Join(all, ","))
	}
}

func toolChoiceType(x *structure.Exchange) string {
	return x.Canonical.Get("toolChoice.type").String()
}

func promptHasToolBlocks(x *structure.Exchange) (bool, error) {
	prompt, _, err := x.Canonical.Prompt()
	if err != nil {
		return false, err
	}
	for _, m := range prompt {
		switch m.Role {
		case v4.LanguageModelMessageRoleAssistant:
			for _, p := range m.Assistant {
				if p.Type == v4.LanguageModelMessageAssistantContentTypeToolCall && !structure.Deref(p.ProviderExecuted) {
					return true, nil
				}
			}
		case v4.LanguageModelMessageRoleTool:
			for _, p := range m.Tool {
				if p.Type == v4.LanguageModelMessageToolContentTypeToolResult {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

func withholdsTools(x *structure.Exchange) (bool, error) {
	if toolChoiceType(x) != string(v4.LanguageModelToolChoiceTypeNone) {
		return false, nil
	}
	history, err := promptHasToolBlocks(x)
	return !history, err
}

// PrepareTools handles prepare tools.
func PrepareTools(x *structure.Exchange) error {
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
	caps := modelCapabilities(x.Call.Model)
	defaultEager := x.Call.Streaming
	if v := x.Canonical.Get("providerOptions." + namespace + ".toolStreaming"); v.Exists() && v.Type != gjson.Null {
		defaultEager = x.Call.Streaming && v.Bool()
	}

	only := ""
	if caps.rejectsForcedToolUse && toolChoiceType(x) == string(v4.LanguageModelToolChoiceTypeTool) {
		only = x.Canonical.Get("toolChoice.toolName").String()
	}

	limits, filled := narrowerEndpoints[x.Call.Endpoint], 0
	out := make([]json.RawMessage, 0, len(tools))
	for _, t := range tools {
		if only != "" && t.Name != only {
			continue
		}
		if t.Type == v4.LanguageModelCallOptionsToolsTypeFunction {
			at := tool{Name: t.Name, Description: t.Description, CacheControl: cacheControl(t.ProviderOptions), EagerInputStreaming: defaultEager}
			if v := gjson.GetBytes(t.ProviderOptions[namespace], "eagerInputStreaming"); v.Exists() && v.Type != gjson.Null {
				at.EagerInputStreaming = v.Bool()
			}
			if v := gjson.GetBytes(t.ProviderOptions[namespace], "deferLoading"); v.Exists() && v.Type != gjson.Null {
				at.DeferLoading = structure.Ptr(v.Bool())
			}
			if v := gjson.GetBytes(t.ProviderOptions[namespace], "allowedCallers"); v.Exists() && v.Type != gjson.Null {
				at.AllowedCallers = json.RawMessage(v.Raw)
				addBeta(x.Wire, advancedToolUseBeta)
			}
			if len(t.InputExamples) > 0 {
				at.InputExamples = make([]json.RawMessage, 0, len(t.InputExamples))
				for _, ex := range t.InputExamples {
					if len(ex.Input) > 0 {
						at.InputExamples = append(at.InputExamples, ex.Input)
					}
				}
				if len(at.InputExamples) > 0 {
					addBeta(x.Wire, advancedToolUseBeta)
				}
			}
			supportsStructured := caps.supportsStructuredOutput && (limits == nil || !limits.noStrictTools)
			switch {
			case supportsStructured:
				at.Strict = t.Strict
			case t.Strict != nil:
				x.Warn(structure.Warning{
					Type: "unsupported", Feature: "strict",
					Details: fmt.Sprintf("Tool '%s' has strict: %t, but strict mode is not supported by this provider. The strict property will be ignored.", t.Name, *t.Strict),
				})
				if limits != nil && limits.noStrictTools {
					x.AuditLossy("$.tools.strict", "Vertex AI Anthropic does not support strict mode on tool definitions; strict omitted")
				}
			}
			if structure.Deref(at.Strict) {
				addBeta(x.Wire, "structured-outputs-2025-11-13")
			}
			schema := json.RawMessage(`{"type":"object","properties":{}}`)
			if t.InputSchema != nil {
				b, err := structure.MarshalRaw(t.InputSchema)
				if err != nil {
					return err
				}
				schema = b
			}
			at.InputSchema = schema
			if limits != nil {
				completed, changed, err := limits.applyToTool(at)
				if err != nil {
					return err
				}
				if changed {
					at, filled = completed, filled+1
				}
			}
			b, err := structure.MarshalRaw(at)
			if err != nil {
				return err
			}
			out = append(out, b)
			continue
		}
		id := structure.Deref(t.ID)
		typ, ok := strings.CutPrefix(id, namespace+".")
		if !ok {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "tool:" + id})
			continue
		}
		if limits != nil {
			for _, prefix := range limits.unsupportedServerTools {
				if typ == prefix || strings.HasPrefix(typ, prefix+"_") {
					return limits.unsupported(x, "tools", "server-side tool "+typ)
				}
			}
		}
		obj := map[string]json.RawMessage{}
		if len(t.Args) > 0 {
			if err := json.Unmarshal(t.Args, &obj); err != nil {
				return fmt.Errorf("provider tool %s args: %w", id, err)
			}
		}
		var err error
		if obj["type"], err = structure.MarshalRaw(typ); err != nil {
			return err
		}
		if t.Name != "" && !strings.Contains(typ, "_toolset") {
			if obj["name"], err = structure.MarshalRaw(t.Name); err != nil {
				return err
			}
		}
		if cc := cacheControl(t.ProviderOptions); cc != nil {
			obj["cache_control"] = cc
		}
		b, err := structure.MarshalRaw(obj)
		if err != nil {
			return err
		}
		out = append(out, b)
	}
	if withhold, err := withholdsTools(x); err != nil || withhold {

		return err
	}
	if limits != nil {
		limits.auditTools(x, filled)
	}
	b, err := structure.MarshalRaw(out)
	if err != nil {
		return err
	}
	return x.Wire.SetRaw("tools", b)
}

// DecodeTools decodes tools from wire format.
func DecodeTools(x *structure.Exchange) error {
	raw := x.Wire.Get("tools")
	if !raw.IsArray() {
		return nil
	}
	out := make([]v4.LanguageModelCallOptionsTools, 0, len(raw.Array()))
	for i, t := range raw.Array() {
		po, err := withCacheControl(nil, rawOf(t.Get("cache_control")))
		if err != nil {
			return err
		}
		typ := t.Get("type").String()
		if typ == "" || typ == "custom" {
			if po, err = withToolOptions(po, t); err != nil {
				return fmt.Errorf("tools[%d]: %w", i, err)
			}
			ct := v4.LanguageModelCallOptionsTools{Type: v4.LanguageModelCallOptionsToolsTypeFunction, Name: t.Get("name").String(), ProviderOptions: po}
			if d := t.Get("description"); d.Exists() {
				ct.Description = structure.Ptr(d.String())
			}
			if s := t.Get("strict"); s.Exists() {
				ct.Strict = structure.Ptr(s.Bool())
			}
			if ie := t.Get("input_examples"); ie.IsArray() {
				for _, item := range ie.Array() {
					if item.IsObject() {
						ct.InputExamples = append(ct.InputExamples, v4.LanguageModelCallOptionsToolsInputExamples{Input: json.RawMessage(item.Raw)})
					}
				}
			}

			js, dropped := structure.DecodeToolSchema(t.Get("input_schema"))
			if !t.Get("input_schema").Exists() {
				x.Tolerate(fmt.Sprintf("tools[%d].input_schema", i), structure.TolerateDefaultValue)
			}
			for _, field := range dropped {
				x.Tolerate(fmt.Sprintf("tools[%d].input_schema.%s", i, field), structure.TolerateSchemaFieldsDropped)
			}
			ct.InputSchema = js
			out = append(out, ct)
			continue
		}
		args := map[string]json.RawMessage{}
		for k, v := range t.Map() {
			if k == "type" || k == "name" || k == "cache_control" {
				continue
			}
			args[k] = json.RawMessage(v.Raw)
		}
		argsRaw, err := structure.MarshalRaw(args)
		if err != nil {
			return err
		}
		out = append(out, v4.LanguageModelCallOptionsTools{
			Type: v4.LanguageModelCallOptionsToolsTypeProvider, ID: structure.Ptr(namespace + "." + typ), Name: t.Get("name").String(), Args: argsRaw, ProviderOptions: po,
		})
	}
	b, err := structure.MarshalRaw(out)
	if err != nil {
		return err
	}
	return x.Canonical.SetRaw("tools", b)
}

// PrepareToolChoice handles prepare tool choice.
func PrepareToolChoice(x *structure.Exchange) error {
	raw := x.Canonical.Get("toolChoice")
	if !raw.Exists() {
		return nil
	}
	var tc v4.LanguageModelToolChoice
	if err := json.Unmarshal([]byte(raw.Raw), &tc); err != nil {
		return fmt.Errorf("canonical toolChoice: %w", err)
	}

	if len(x.Canonical.Get("tools").Array()) == 0 {
		return nil
	}
	rejectsForced := modelCapabilities(x.Call.Model).rejectsForcedToolUse
	out := map[string]any{}
	switch tc.Type {
	case v4.LanguageModelToolChoiceTypeAuto:
		out["type"] = "auto"
	case v4.LanguageModelToolChoiceTypeNone:
		if withhold, err := withholdsTools(x); err != nil || withhold {
			return err
		}

		if limits := narrowerEndpoints[x.Call.Endpoint]; limits != nil && limits.noToolChoiceNone {
			limits.auditNoToolChoiceNone(x)
			return nil
		}
		return x.Wire.Set("tool_choice", map[string]string{"type": "none"})
	case v4.LanguageModelToolChoiceTypeRequired:
		out["type"] = "any"
		if rejectsForced {
			x.Warn(structure.Warning{
				Type: "unsupported", Feature: "toolChoice",
				Details: "toolChoice 'required' is not supported by this model because it rejects forced tool use. Using 'auto' instead. Instruct the model to use a tool in the prompt and verify that a tool call was made.",
			})
			out["type"] = "auto"
		}
		if limits := narrowerEndpoints[x.Call.Endpoint]; limits != nil && limits.noToolChoiceAny {
			tools := x.Canonical.Get("tools").Array()
			if len(tools) == 1 && tools[0].Get("type").String() == "function" {
				out = map[string]any{"type": "tool", "name": tools[0].Get("name").String()}
				x.AuditTransformed("$.tool_choice", "the endpoint has no tool_choice any ("+limits.source+"); rewrote single-tool required to tool")
			} else {
				out = map[string]any{"type": "auto"}
				x.AuditLossy("$.tool_choice", "the endpoint has no tool_choice any ("+limits.source+"); downgraded required to auto")
			}
		}
	case v4.LanguageModelToolChoiceTypeTool:
		name := structure.Deref(tc.ToolName)
		out["type"] = "tool"
		out["name"] = name
		if rejectsForced {
			x.Warn(structure.Warning{
				Type: "unsupported", Feature: "toolChoice",
				Details: "toolChoice 'tool' is not supported by this model because it rejects forced tool use. Only the '" + name + "' tool is sent with 'auto' tool choice. Instruct the model to use the tool in the prompt and verify that a tool call was made.",
			})

			out = map[string]any{"type": "auto"}
		}
	default:
		return fmt.Errorf("unsupported tool choice %q", tc.Type)
	}
	if v := x.Canonical.Get("providerOptions." + namespace + ".disableParallelToolUse"); v.Exists() && v.Type != gjson.Null {
		out["disable_parallel_tool_use"] = v.Bool()
	}
	return x.Wire.Set("tool_choice", out)
}

// DecodeToolChoice decodes tool choice from wire format.
func DecodeToolChoice(x *structure.Exchange) error {
	v := x.Wire.Get("tool_choice")
	if !v.IsObject() {
		return nil
	}
	tc := v4.LanguageModelToolChoice{}
	switch t := v.Get("type").String(); t {
	case "auto":
		tc.Type = v4.LanguageModelToolChoiceTypeAuto
	case "none":
		tc.Type = v4.LanguageModelToolChoiceTypeNone
	case "any":
		tc.Type = v4.LanguageModelToolChoiceTypeRequired
	case "tool":
		tc.Type = v4.LanguageModelToolChoiceTypeTool
		tc.ToolName = structure.Ptr(v.Get("name").String())
	default:

		x.Tolerate("tool_choice.type", structure.TolerateDefaultValue)
		tc.Type = v4.LanguageModelToolChoiceTypeAuto
	}
	b, err := structure.MarshalRaw(tc)
	if err != nil {
		return err
	}
	if err := x.Canonical.SetRaw("toolChoice", b); err != nil {
		return err
	}
	if d := v.Get("disable_parallel_tool_use"); d.Exists() {
		return x.Canonical.Set("providerOptions."+namespace+".disableParallelToolUse", d.Bool())
	}
	return nil
}

// ConvertResponseFormat handles convert response format.
func ConvertResponseFormat(x *structure.Exchange) error {
	raw := x.Canonical.Get("responseFormat")
	if !raw.Exists() || raw.Get("type").String() != "json" {
		return nil
	}
	schema := raw.Get("schema")
	if !schema.Exists() {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "responseFormat", Details: "JSON response format requires a schema"})
		return nil
	}
	return x.Wire.Set("output_config.format", map[string]any{"type": "json_schema", "schema": json.RawMessage(schema.Raw)})
}

// DecodeResponseFormat decodes response format from wire format.
func DecodeResponseFormat(x *structure.Exchange) error {
	v := x.Wire.Get("output_config.format")
	if !v.IsObject() {
		return nil
	}
	rf := map[string]any{"type": "json"}
	if s := v.Get("schema"); s.Exists() {
		rf["schema"] = json.RawMessage(s.Raw)
	}
	return x.Canonical.Set("responseFormat", rf)
}

type thinking struct {
	typ    string
	budget *int64

	display string
}

var reasoningBudgetPercent = map[string]float64{"minimal": 0.02, "low": 0.1, "medium": 0.3, "high": 0.6, "xhigh": 0.9}

func resolveReasoningConfig(x *structure.Exchange, level string, caps capabilities) (*thinking, string) {
	if level == "none" {
		switch {
		case caps.supportsBetweenToolsThinking:
			return &thinking{typ: "between_tools"}, ""
		case caps.rejectsThinkingDisabled:
			x.Warn(structure.Warning{Type: "compatibility", Feature: "reasoning", Details: fmt.Sprintf("reasoning 'none' is not supported by %s; it always uses adaptive thinking. Using effort 'low' to minimize thinking instead.", x.Call.Model)})
			return nil, "low"
		}
		return &thinking{typ: "disabled"}, ""
	}
	if caps.supportsAdaptiveThinking {
		if resolved, ok := x.ResolveReasoningEffort("output_config.effort", level, outputEfforts); ok {
			return &thinking{typ: "adaptive", display: "summarized"}, resolved
		}
		effort := map[string]string{"minimal": "low", "low": "low", "medium": "medium", "high": "high", "xhigh": "max"}
		if caps.supportsXhighEffort {
			effort["xhigh"] = "xhigh"
		}
		mapped, ok := effort[level]
		if !ok {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "reasoning", Details: fmt.Sprintf("reasoning %q is not supported by this model.", level)})
			return &thinking{typ: "adaptive", display: "summarized"}, ""
		}
		if mapped != level {
			x.Warn(structure.Warning{Type: "compatibility", Feature: "reasoning", Details: fmt.Sprintf("reasoning %q is not directly supported by this model. mapped to effort %q.", level, mapped)})
		}
		return &thinking{typ: "adaptive", display: "summarized"}, mapped
	}
	pct, ok := reasoningBudgetPercent[level]
	if !ok {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "reasoning", Details: fmt.Sprintf("reasoning %q is not supported by this model.", level)})
		return nil, ""
	}
	budget := min(caps.maxOutputTokens, max(int64(minThinkingBudget), int64(math.Round(float64(caps.maxOutputTokens)*pct))))
	return &thinking{typ: "enabled", budget: &budget}, ""
}

func requestedThinking(x *structure.Exchange) *thinking {
	if t := x.Canonical.Get("providerOptions." + namespace + ".thinking"); t.IsObject() {
		th := &thinking{typ: t.Get("type").String(), display: t.Get("display").String()}
		if b := t.Get("budgetTokens"); b.Exists() {
			th.budget = structure.Ptr(b.Int())
		}
		return th
	}
	cfg := x.Canonical.Get("ext.ReasoningConfig")
	mode := cfg.Get("mode").String()
	if mode == "" && !cfg.Get("budgetTokens").Exists() {
		return nil
	}
	if mode == "" {
		mode = "enabled"
	}
	th := &thinking{typ: mode, display: cfg.Get("display").String()}
	if b := cfg.Get("budgetTokens"); b.Exists() {
		th.budget = structure.Ptr(b.Int())
	}
	return th
}

// ApplyReasoning handles apply reasoning.
func ApplyReasoning(x *structure.Exchange) error {
	caps := modelCapabilities(x.Call.Model)
	th := requestedThinking(x)
	effort := x.Canonical.Get("providerOptions." + namespace + ".effort").String()
	level := x.Canonical.Get("reasoning").String()
	if level != "" && level != string(v4.LanguageModelCallOptionsReasoningProviderDefault) && effort == "" {
		resolved, resolvedEffort := resolveReasoningConfig(x, level, caps)
		if th == nil {
			th = resolved
		}
		if resolvedEffort != "" && (th == nil || th.typ != "disabled") {
			effort = resolvedEffort
		}
	} else if effort == "" {
		effort = x.Canonical.Get("ext.ReasoningConfig.effort").String()
	}
	if effort != "" {
		if resolved, ok := x.ResolveReasoningEffort("output_config.effort", effort, outputEfforts); ok {
			effort = resolved
		}
	}
	if caps.rejectsThinkingDisabled && th != nil {
		switch {
		case th.typ == "disabled" && caps.supportsBetweenToolsThinking:
			x.Warn(structure.Warning{Type: "unsupported", Feature: "providerOptions.anthropic.thinking", Details: fmt.Sprintf("thinking cannot be disabled for %s. Using 'between_tools' thinking, the lowest thinking setting, instead.", x.Call.Model)})
			th = &thinking{typ: "between_tools"}
		case th.typ == "disabled":
			x.Warn(structure.Warning{Type: "unsupported", Feature: "providerOptions.anthropic.thinking", Details: fmt.Sprintf("thinking cannot be disabled for %s; it always uses adaptive thinking. The thinking setting has been removed. Lower 'effort' to reduce thinking.", x.Call.Model)})
			th = nil
		}
	}
	if caps.rejectsBudgetThinking && th != nil && th.typ == "enabled" {
		details := fmt.Sprintf("budget-based thinking is not supported by %s. Using adaptive thinking instead. Use 'effort' to control how much the model thinks.", x.Call.Model)
		if caps.rejectsThinkingDisabled {
			details = fmt.Sprintf("budget-based thinking is not supported by %s; it always uses adaptive thinking. Using adaptive thinking instead. Use 'effort' to control how much the model thinks.", x.Call.Model)
		}
		x.Warn(structure.Warning{Type: "unsupported", Feature: "providerOptions.anthropic.thinking", Details: details})
		th = &thinking{typ: "adaptive"}
	}
	highEffort := effort == "xhigh" || effort == "max"
	if th != nil && highEffort && ((caps.rejectsThinkingDisabledAboveHighEffort && th.typ == "disabled") || th.typ == "between_tools") {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "providerOptions.anthropic.effort", Details: fmt.Sprintf("effort '%s' is not supported with thinking %s. The effort has been lowered to 'high'.", effort, th.typ)})
		effort = "high"
	}
	if th != nil {
		if (x.Call.Endpoint == "hunyuan.conversation.anthropic_messages.create" || x.Call.Endpoint == "siliconflow.conversation.anthropic_messages.create") && th.typ == "adaptive" {
			th.typ = "enabled"
			x.AuditTransformed("$.thinking.type", x.Call.Endpoint+" supports thinking.type enabled or disabled; mapped adaptive to enabled")
		}
		noBudget := x.Call.Endpoint == "ark.conversation.anthropic_messages.create" || x.Call.Endpoint == "ppio.conversation.anthropic_messages.create"
		if th.typ == "enabled" && th.budget == nil && !noBudget {
			x.Warn(structure.Warning{Type: "compatibility", Feature: "extended thinking", Details: "thinking budget is required when thinking is enabled. using default budget of 1024 tokens."})
			th.budget = structure.Ptr(int64(minThinkingBudget))
		}
		out := map[string]any{}
		if th.typ != "" {
			out["type"] = th.typ
		}
		if th.typ == "enabled" && th.budget != nil {
			if noBudget {
				// CN:2655179:L437: Ark Messages thinking.type has disabled / enabled / adaptive, no budget_tokens row
				x.AuditLossy("$.thinking.budget_tokens", "Ark Messages API does not support thinking.budget_tokens (https://www.volcengine.com/docs/82379/2655179)")
			} else {
				out["budget_tokens"] = *th.budget
			}
		}
		if (th.typ == "adaptive" || th.typ == "enabled") && th.display != "" && x.Call.Endpoint != "minimax.conversation.anthropic_messages.create" {
			out["display"] = th.display
		}
		if err := x.Wire.Set("thinking", out); err != nil {
			return err
		}
	}
	if effort != "" {
		return x.Wire.Set("output_config.effort", effort)
	}
	return nil
}

// DecodeReasoning decodes reasoning from wire format.
func DecodeReasoning(x *structure.Exchange) error {
	t := x.Wire.Get("thinking")
	effort := x.Wire.Get("output_config.effort")
	if !t.IsObject() && !effort.Exists() {
		return nil
	}
	cfg := ext.ReasoningConfig{}
	if t.IsObject() {
		po := map[string]any{}
		if typ := t.Get("type").String(); typ != "" {
			cfg.Mode = structure.Ptr(typ)
			cfg.Enabled = structure.Ptr(typ != "disabled")
			po["type"] = typ
		}
		if b := t.Get("budget_tokens"); b.Exists() {
			cfg.BudgetTokens = structure.Ptr(b.Int())
			po["budgetTokens"] = b.Int()
		}
		if d := t.Get("display"); d.Exists() {
			cfg.Display = structure.Ptr(d.String())
			po["display"] = d.String()
		}
		if err := x.Canonical.Set("providerOptions."+namespace+".thinking", po); err != nil {
			return err
		}
	}
	if effort.Exists() {
		e := ext.ReasoningConfigEffort(effort.String())
		cfg.Effort = &e
		if err := x.Canonical.Set("providerOptions."+namespace+".effort", effort.String()); err != nil {
			return err
		}
	}
	return x.Canonical.Set("ext.ReasoningConfig", cfg)
}

func requestedMaxTokens(x *structure.Exchange) int64 {
	if v := x.Canonical.Get("maxOutputTokens"); v.Exists() && v.Type == gjson.Number {
		return v.Int()
	}
	return modelCapabilities(x.Call.Model).maxOutputTokens
}

func thinkingEnabled(x *structure.Exchange) bool {
	switch x.Wire.Get("thinking.type").String() {
	case "enabled", "adaptive", "between_tools":
		return true
	}
	return false
}

// ApplyMaxTokens handles apply max tokens.
func ApplyMaxTokens(x *structure.Exchange) error {
	maxTokens := requestedMaxTokens(x)
	budget := int64(0)
	if thinkingEnabled(x) {
		budget = x.Wire.Get("thinking.budget_tokens").Int()
		maxTokens += budget
	}
	if caps := modelCapabilities(x.Call.Model); caps.isKnownModel && maxTokens > caps.maxOutputTokens {

		if v := x.Canonical.Get("maxOutputTokens"); v.Exists() && v.Type == gjson.Number {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "maxOutputTokens", Details: fmt.Sprintf("%d (maxOutputTokens + thinkingBudget) is greater than %s %d max output tokens. The max output tokens have been limited to %d.", maxTokens, x.Call.Model, caps.maxOutputTokens, caps.maxOutputTokens)})
		}
		maxTokens = caps.maxOutputTokens
	}
	if budget > 0 && maxTokens <= budget {
		if maxTokens > minThinkingBudget {
			adjusted := maxTokens - 1
			if err := x.Wire.Set("thinking.budget_tokens", adjusted); err != nil {
				return err
			}
			x.Warn(structure.Warning{Type: "compatibility", Feature: "thinking.budget_tokens", Details: fmt.Sprintf("thinking.budget_tokens (%d) must be less than max_tokens (%d). Adjusted thinking.budget_tokens to %d.", budget, maxTokens, adjusted)})
		} else {
			maxTokens = budget + 1
		}
	}
	return x.Wire.Set("max_tokens", maxTokens)
}

// DecodeMaxTokens decodes max tokens from wire format.
func DecodeMaxTokens(x *structure.Exchange) error {
	v := x.Wire.Get("max_tokens")
	if !v.Exists() {
		return nil
	}
	n := v.Int()
	if x.Wire.Get("thinking.type").String() == "enabled" {
		if b := x.Wire.Get("thinking.budget_tokens").Int(); b > 0 && b < n {
			n -= b
		}
	}
	return x.Canonical.Set("maxOutputTokens", n)
}

// ApplySampling handles apply sampling.
func ApplySampling(x *structure.Exchange) error {
	caps := modelCapabilities(x.Call.Model)
	present := func(p string) bool {
		v := x.Canonical.Get(p)
		return v.Exists() && v.Type != gjson.Null
	}
	rejectsSampling := (caps.isKnownModel || caps.versionedModern) && caps.rejectsSamplingParameters
	thinking := thinkingEnabled(x)
	dropTopP := !thinking && !rejectsSampling &&
		(caps.isKnownModel || strings.Contains(x.Call.Model, "claude-")) && present("topP") && present("temperature")
	for _, p := range []struct{ canonical, wire, feature string }{
		{"temperature", "temperature", "temperature"},
		{"topK", "top_k", "topK"},
		{"topP", "top_p", "topP"},
	} {
		if !present(p.canonical) {
			continue
		}
		switch {
		case rejectsSampling:
			x.Warn(structure.Warning{Type: "unsupported", Feature: p.feature, Details: p.feature + " is not supported by " + x.Call.Model + " and will be ignored"})
			continue
		case thinking:
			x.Warn(structure.Warning{Type: "unsupported", Feature: p.feature, Details: p.feature + " is not supported when thinking is enabled"})
			continue
		case p.feature == "topP" && dropTopP:
			x.Warn(structure.Warning{Type: "unsupported", Feature: "topP", Details: "topP is not supported when temperature is set. topP is ignored."})
			continue
		}
		if err := x.Wire.SetRaw(p.wire, []byte(x.Canonical.Get(p.canonical).Raw)); err != nil {
			return err
		}
	}
	return nil
}

// DecodeSampling decodes sampling from wire format.
func DecodeSampling(x *structure.Exchange) error {
	for _, p := range [][2]string{{"temperature", "temperature"}, {"top_k", "topK"}, {"top_p", "topP"}} {
		if v := x.Wire.Get(p[0]); v.Exists() && v.Type != gjson.Null {
			if err := x.Canonical.SetRaw(p[1], []byte(v.Raw)); err != nil {
				return err
			}
		}
	}
	return nil
}

const anthropicVersion = "2023-06-01"

// ApplyHeaders handles apply headers.
func ApplyHeaders(x *structure.Exchange) error {
	vertex := IsVertexEndpoint(x.Call.Endpoint)
	if !vertex && x.Wire.Header.Get("anthropic-version") == "" {
		x.Wire.Header.Set("anthropic-version", anthropicVersion)
	}
	raw := x.Canonical.Get("headers")
	for k, v := range raw.Map() {
		if vertex && strings.EqualFold(k, "anthropic-version") {
			continue
		}
		if strings.EqualFold(k, betaHeader) {
			addBeta(x.Wire, filterEndpointBetas(x.Call.Endpoint, strings.Split(v.String(), ","))...)
			continue
		}
		x.Wire.Header.Set(k, v.String())
	}
	if x.Call.Endpoint == VertexAnthropicMessagesEndpoint {
		return applyVertexAnthropicEnvelope(x)
	}
	return nil
}
