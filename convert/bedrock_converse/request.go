// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bedrockconverse

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/tidwall/gjson"

	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	maxStopSequences = 2500
	minThinkingBud   = 1024
)

func isOpenAIModelOnConverse(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.HasPrefix(m, "openai.") || strings.Contains(m, ".openai.") || strings.Contains(m, "/openai.")
}

func isClosedOpenAIModelOnConverse(model string) bool {
	if !isOpenAIModelOnConverse(model) {
		return false
	}
	m := strings.ToLower(model)
	return !strings.Contains(m, "gpt-oss")
}

func historyHasToolBlocks(x *structure.Exchange) bool {
	for _, m := range x.Wire.Get("messages").Array() {
		for _, c := range m.Get("content").Array() {
			if c.Get("toolUse").Exists() || c.Get("toolResult").Exists() {
				return true
			}
		}
	}
	for _, m := range x.Canonical.Get("prompt").Array() {
		role := m.Get("role").String()
		if role == "tool" && len(m.Get("content").Array()) > 0 {
			return true
		}
		if role == "assistant" {
			for _, p := range m.Get("content").Array() {
				if p.Get("type").String() == "tool-call" {
					return true
				}
			}
		}
	}
	return false
}

func normalizeInputSchema(schema *v4.JSONSchema7) json.RawMessage {
	if schema == nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	raw, err := json.Marshal(schema)
	if err != nil || len(raw) == 0 || !gjson.ValidBytes(raw) {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}

	obj["type"] = "object"
	if props, exists := obj["properties"]; !exists || props == nil {
		obj["properties"] = map[string]any{}
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return b
}

// PrepareTools handles prepare tools.
func PrepareTools(x *structure.Exchange) error {
	var tools []v4.LanguageModelCallOptionsTools
	if raw := x.Canonical.Get("tools"); raw.Exists() && raw.Type != gjson.Null {
		if err := json.Unmarshal([]byte(raw.Raw), &tools); err != nil {
			return fmt.Errorf("canonical tools: %w", err)
		}
	}
	var choice *v4.LanguageModelToolChoice
	if tc := x.Canonical.Get("toolChoice"); tc.Exists() && tc.Type != gjson.Null {
		choice = &v4.LanguageModelToolChoice{}
		if err := json.Unmarshal([]byte(tc.Raw), choice); err != nil {
			return fmt.Errorf("canonical toolChoice: %w", err)
		}
	}

	hasHistoryTools := historyHasToolBlocks(x)
	if choice != nil && choice.Type == v4.LanguageModelToolChoiceTypeNone {
		if !hasHistoryTools {
			_ = x.Wire.Delete("toolConfig")
			return nil
		}
		x.AuditLossy("$.tool_choice", "Amazon Bedrock Converse ToolChoice has no none variant and requires toolConfig when messages contain tool blocks; omitted toolChoice")
	}

	var wireTools []map[string]any
	seenNames := map[string]bool{}
	for _, t := range tools {
		switch t.Type {
		case v4.LanguageModelCallOptionsToolsTypeFunction:
			name := sanitizeToolName(t.Name)
			if seenNames[name] {
				continue
			}
			seenNames[name] = true
			spec := map[string]any{
				"name":        name,
				"inputSchema": map[string]any{"json": normalizeInputSchema(t.InputSchema)},
			}
			if desc := strings.TrimSpace(structure.Deref(t.Description)); desc != "" {
				spec["description"] = structure.Deref(t.Description)
			}
			if t.Strict != nil {
				spec["strict"] = *t.Strict
			}
			wireTools = append(wireTools, map[string]any{"toolSpec": spec})
			if cp := cachePointFromOptions(t.ProviderOptions, x.Call.Model); cp != nil {
				wireTools = append(wireTools, cp)
			}
		case v4.LanguageModelCallOptionsToolsTypeProvider:
			sysName := structure.ProviderOption(t.ProviderOptions, "systemToolName", namespace, "bedrock").String()
			if sysName != "" {
				wireTools = append(wireTools, map[string]any{"systemTool": map[string]any{"name": sanitizeToolName(sysName)}})
			} else {
				id := structure.Deref(t.ID)
				x.Warn(structure.Warning{
					Type:    "unsupported",
					Feature: "provider-defined tool " + id,
					Details: "provider-defined tool " + id + " is not supported on Amazon Bedrock Converse; tool dropped",
				})
			}
		}
	}

	if len(wireTools) == 0 && hasHistoryTools {
		for _, m := range x.Canonical.Get("prompt").Array() {
			if m.Get("role").String() != "assistant" {
				continue
			}
			for _, p := range m.Get("content").Array() {
				if p.Get("type").String() != "tool-call" {
					continue
				}
				n := sanitizeToolName(p.Get("toolName").String())
				if n == "" || seenNames[n] {
					continue
				}
				seenNames[n] = true
				wireTools = append(wireTools, map[string]any{
					"toolSpec": map[string]any{
						"name":        n,
						"inputSchema": map[string]any{"json": json.RawMessage(`{"type":"object","properties":{}}`)},
					},
				})
			}
		}
		if len(wireTools) == 0 {
			wireTools = append(wireTools, map[string]any{
				"toolSpec": map[string]any{
					"name":        "placeholder_tool",
					"inputSchema": map[string]any{"json": json.RawMessage(`{"type":"object","properties":{}}`)},
				},
			})
		}
	}

	if len(wireTools) == 0 {
		return nil
	}
	rawTools, err := structure.MarshalRaw(wireTools)
	if err != nil {
		return err
	}
	if err := x.Wire.SetRaw("toolConfig.tools", rawTools); err != nil {
		return err
	}

	if choice != nil && choice.Type != v4.LanguageModelToolChoiceTypeNone {
		var wireChoice map[string]any
		switch choice.Type {
		case v4.LanguageModelToolChoiceTypeAuto:
			wireChoice = map[string]any{"auto": map[string]any{}}
		case v4.LanguageModelToolChoiceTypeRequired:
			wireChoice = map[string]any{"any": map[string]any{}}
		case v4.LanguageModelToolChoiceTypeTool:
			wireChoice = map[string]any{"tool": map[string]any{"name": sanitizeToolName(structure.Deref(choice.ToolName))}}
		}
		if wireChoice != nil {
			rawChoice, err := structure.MarshalRaw(wireChoice)
			if err != nil {
				return err
			}
			if err := x.Wire.SetRaw("toolConfig.toolChoice", rawChoice); err != nil {
				return err
			}
		}
	}
	return nil
}

// PrepareToolChoice handles prepare tool choice.
func PrepareToolChoice(x *structure.Exchange) error {
	return nil
}

// DecodeTools decodes tools from wire format.
func DecodeTools(x *structure.Exchange) error {
	arr := x.Wire.Get("toolConfig.tools")
	if !arr.IsArray() {
		return nil
	}
	var out []v4.LanguageModelCallOptionsTools
	for _, item := range arr.Array() {
		switch {
		case item.Get("cachePoint").IsObject():
			if len(out) > 0 {
				idx := len(out) - 1
				out[idx].ProviderOptions = attachCachePointOptions(out[idx].ProviderOptions, item.Get("cachePoint"))
			}
		case item.Get("toolSpec").IsObject():
			ts := item.Get("toolSpec")
			schema, dropped := structure.DecodeToolSchema(ts.Get("inputSchema.json"))
			for _, field := range dropped {
				x.Tolerate("toolConfig.tools[].toolSpec.inputSchema.json."+field, structure.TolerateSchemaFieldsDropped)
			}
			t := v4.LanguageModelCallOptionsTools{
				Type:        v4.LanguageModelCallOptionsToolsTypeFunction,
				Name:        ts.Get("name").String(),
				InputSchema: schema,
			}
			if d := ts.Get("description"); d.Exists() && d.Type == gjson.String {
				t.Description = structure.Ptr(d.Str)
			}
			if st := ts.Get("strict"); st.IsBool() {
				t.Strict = structure.Ptr(st.Bool())
			}
			out = append(out, t)
		case item.Get("systemTool").IsObject():
			name := item.Get("systemTool.name").String()
			opts := map[string]json.RawMessage{}
			mergeProviderOption(opts, namespace, "systemToolName", name)
			out = append(out, v4.LanguageModelCallOptionsTools{
				Type:            v4.LanguageModelCallOptionsToolsTypeProvider,
				ID:              structure.Ptr(namespace + "." + name),
				Name:            name,
				Args:            json.RawMessage(`{}`),
				ProviderOptions: opts,
			})
		}
	}
	if len(out) == 0 {
		return nil
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return err
	}
	return x.Canonical.SetRaw("tools", raw)
}

// DecodeToolChoice decodes tool choice from wire format.
func DecodeToolChoice(x *structure.Exchange) error {
	tc := x.Wire.Get("toolConfig.toolChoice")
	if !tc.IsObject() {
		return nil
	}
	var out *v4.LanguageModelToolChoice
	switch {
	case tc.Get("auto").IsObject():
		out = &v4.LanguageModelToolChoice{Type: v4.LanguageModelToolChoiceTypeAuto}
	case tc.Get("any").IsObject():
		out = &v4.LanguageModelToolChoice{Type: v4.LanguageModelToolChoiceTypeRequired}
	case tc.Get("tool").IsObject():
		out = &v4.LanguageModelToolChoice{
			Type:     v4.LanguageModelToolChoiceTypeTool,
			ToolName: structure.Ptr(tc.Get("tool.name").String()),
		}
	}
	if out == nil {
		return nil
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return err
	}
	return x.Canonical.SetRaw("toolChoice", raw)
}

// ApplyInferenceConfig handles apply inference config.
func ApplyInferenceConfig(x *structure.Exchange) error {
	if mt := x.Canonical.Get("maxOutputTokens"); mt.Exists() && mt.Type != gjson.Null {
		n := mt.Int()
		if n < 1 {
			n = 1
			x.AuditTransformed("$.max_tokens", "clamped maxTokens to minimum 1 for Amazon Bedrock Converse")
		}
		if err := x.Wire.Set("inferenceConfig.maxTokens", n); err != nil {
			return err
		}
	}

	if temp := x.Canonical.Get("temperature"); temp.Exists() && temp.Type != gjson.Null {
		if isClosedOpenAIModelOnConverse(x.Call.Model) {
			x.AuditLossy("$.temperature", "OpenAI closed-weight models on Bedrock Converse reject inferenceConfig.temperature")
		} else {
			v := temp.Float()
			if v < 0 {
				v = 0
				x.AuditTransformed("$.temperature", "clamped temperature to [0, 1] for Amazon Bedrock Converse")
			} else if v > 1 {
				v = 1
				x.AuditTransformed("$.temperature", "clamped temperature to [0, 1] for Amazon Bedrock Converse")
			}
			if err := x.Wire.Set("inferenceConfig.temperature", v); err != nil {
				return err
			}
		}
	}

	if tp := x.Canonical.Get("topP"); tp.Exists() && tp.Type != gjson.Null {
		if isClosedOpenAIModelOnConverse(x.Call.Model) {
			x.AuditLossy("$.top_p", "OpenAI closed-weight models on Bedrock Converse reject inferenceConfig.topP")
		} else {
			v := tp.Float()
			if v < 0 {
				v = 0
				x.AuditTransformed("$.top_p", "clamped topP to [0, 1] for Amazon Bedrock Converse")
			} else if v > 1 {
				v = 1
				x.AuditTransformed("$.top_p", "clamped topP to [0, 1] for Amazon Bedrock Converse")
			}
			if err := x.Wire.Set("inferenceConfig.topP", v); err != nil {
				return err
			}
		}
	}

	if stops := x.Canonical.Get("stopSequences"); stops.IsArray() {
		if isOpenAIModelOnConverse(x.Call.Model) {
			x.AuditLossy("$.stop", "OpenAI models on Bedrock Converse reject inferenceConfig.stopSequences")
		} else {
			var filtered []string
			droppedEmpty := false
			for _, s := range stops.Array() {
				if s.Str == "" {
					droppedEmpty = true
					continue
				}
				filtered = append(filtered, s.Str)
			}
			if droppedEmpty {
				x.AuditTransformed("$.stop", "omitted empty stop sequence items for Amazon Bedrock Converse")
			}
			if len(filtered) > maxStopSequences {
				filtered = filtered[:maxStopSequences]
				x.AuditTransformed("$.stop", "trimmed stopSequences to 2500 items for Amazon Bedrock Converse")
			}
			if len(filtered) > 0 {
				if err := x.Wire.Set("inferenceConfig.stopSequences", filtered); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// DecodeInferenceConfig decodes inference config from wire format.
func DecodeInferenceConfig(x *structure.Exchange) error {
	ic := x.Wire.Get("inferenceConfig")
	if !ic.IsObject() {
		return nil
	}
	if mt := ic.Get("maxTokens"); mt.Type == gjson.Number {
		f := math.Round(mt.Float())
		var maxTok int64
		switch {
		case !(f > 0):
			maxTok = 0
		case f >= float64(math.MaxInt64):
			maxTok = math.MaxInt64
		case !strings.ContainsAny(mt.Raw, ".eE"):
			maxTok = max(mt.Int(), 0)
		default:
			maxTok = int64(f)
		}
		if err := x.Canonical.Set("maxOutputTokens", maxTok); err != nil {
			return err
		}
	}
	if temp := ic.Get("temperature"); temp.Exists() && temp.Type != gjson.Null {
		if err := x.Canonical.Set("temperature", temp.Float()); err != nil {
			return err
		}
	}
	if tp := ic.Get("topP"); tp.Exists() && tp.Type != gjson.Null {
		if err := x.Canonical.Set("topP", tp.Float()); err != nil {
			return err
		}
	}
	if stops := ic.Get("stopSequences"); stops.IsArray() {
		var list []string
		for _, s := range stops.Array() {
			if s.Type == gjson.String && s.Str != "" {
				list = append(list, s.Str)
			}
		}
		if len(list) > 0 {
			if err := x.Canonical.Set("stopSequences", list); err != nil {
				return err
			}
		}
	}
	return nil
}

// ConvertResponseFormat handles convert response format.
func ConvertResponseFormat(x *structure.Exchange) error {
	rf := x.Canonical.Get("responseFormat")
	if !rf.IsObject() || rf.Get("type").String() != "json" {
		return nil
	}
	schemaVal := rf.Get("schema")
	var schemaStr string
	if schemaVal.IsObject() {

		normalized := ensureClosedObjectSchema([]byte(schemaVal.Raw))
		schemaStr = string(normalized)
	} else {

		x.AuditLossy("$.response_format", "Amazon Bedrock Converse outputConfig.textFormat only supports json_schema with an explicit schema")
		return nil
	}
	jsDef := map[string]any{"schema": schemaStr}
	if name := rf.Get("name").String(); name != "" {
		jsDef["name"] = sanitizeToolName(name)
	}
	if desc := rf.Get("description").String(); desc != "" {
		jsDef["description"] = desc
	}
	tf := map[string]any{
		"type":      "json_schema",
		"structure": map[string]any{"jsonSchema": jsDef},
	}
	raw, err := structure.MarshalRaw(tf)
	if err != nil {
		return err
	}
	return x.Wire.SetRaw("outputConfig.textFormat", raw)
}

func ensureClosedObjectSchema(raw []byte) []byte {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return raw
	}
	closeSchemaNode(v)
	out, err := json.Marshal(v)
	if err != nil {
		return raw
	}
	return out
}

func closeSchemaNode(node any) {
	obj, ok := node.(map[string]any)
	if !ok {
		return
	}
	if t, _ := obj["type"].(string); t == "object" {
		if _, has := obj["additionalProperties"]; !has {
			obj["additionalProperties"] = false
		}
	}
	if props, ok := obj["properties"].(map[string]any); ok {
		for _, child := range props {
			closeSchemaNode(child)
		}
	}
	if items, ok := obj["items"]; ok {
		closeSchemaNode(items)
	}
	for _, key := range []string{"anyOf", "oneOf", "allOf"} {
		if arr, ok := obj[key].([]any); ok {
			for _, elem := range arr {
				closeSchemaNode(elem)
			}
		}
	}
	for _, key := range []string{"$defs", "definitions"} {
		if defs, ok := obj[key].(map[string]any); ok {
			for _, elem := range defs {
				closeSchemaNode(elem)
			}
		}
	}
}

// DecodeResponseFormat decodes response format from wire format.
func DecodeResponseFormat(x *structure.Exchange) error {
	tf := x.Wire.Get("outputConfig.textFormat")
	if !tf.IsObject() || tf.Get("type").String() != "json_schema" {
		return nil
	}
	js := tf.Get("structure.jsonSchema")
	if !js.IsObject() {
		return nil
	}
	schemaStr := js.Get("schema").String()
	out := map[string]any{"type": "json"}
	if schemaStr != "" && gjson.Valid(schemaStr) && gjson.Parse(schemaStr).IsObject() {
		out["schema"] = json.RawMessage(schemaStr)
	}
	if name := js.Get("name").String(); name != "" {
		out["name"] = name
	}
	if desc := js.Get("description").String(); desc != "" {
		out["description"] = desc
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return err
	}
	return x.Canonical.SetRaw("responseFormat", raw)
}

// ApplyOptions handles apply options.
func ApplyOptions(x *structure.Exchange) error {
	addFields := map[string]any{}
	popts := x.Canonical.Get("providerOptions." + namespace)
	if !popts.IsObject() {
		popts = x.Canonical.Get("providerOptions.bedrock")
	}
	if popts.IsObject() {
		if amrf := popts.Get("additionalModelRequestFields"); amrf.IsObject() {
			_ = json.Unmarshal([]byte(amrf.Raw), &addFields)
		}
		if gc := popts.Get("guardrailConfig"); gc.IsObject() {
			var gcMap map[string]any
			if err := json.Unmarshal([]byte(gc.Raw), &gcMap); err == nil {
				if !x.Call.Streaming {
					delete(gcMap, "streamProcessingMode")
				}
				raw, _ := structure.MarshalRaw(gcMap)
				_ = x.Wire.SetRaw("guardrailConfig", raw)
			}
		}
		if pc := popts.Get("performanceConfig"); pc.IsObject() {
			_ = x.Wire.SetRaw("performanceConfig", []byte(pc.Raw))
		}
		if st := popts.Get("serviceTier"); st.Exists() {
			if st.IsObject() {
				_ = x.Wire.SetRaw("serviceTier", []byte(st.Raw))
			} else if s := normalizeServiceTier(st.String()); s != "" {
				_ = x.Wire.Set("serviceTier.type", s)
			}
		}
		if paths := popts.Get("additionalModelResponseFieldPaths"); paths.IsArray() {
			arr := paths.Array()
			if len(arr) > 10 {
				arr = arr[:10]
			}
			var s []string
			for _, item := range arr {
				if item.Str != "" {
					s = append(s, item.Str)
				}
			}
			if len(s) > 0 {
				_ = x.Wire.Set("additionalModelResponseFieldPaths", s)
			}
		}
		if rm := popts.Get("requestMetadata"); rm.IsObject() {
			_ = x.Wire.SetRaw("requestMetadata", []byte(rm.Raw))
		}
		if pv := popts.Get("promptVariables"); pv.IsObject() {
			_ = x.Wire.SetRaw("promptVariables", []byte(pv.Raw))
		}
		if rc := popts.Get("reasoningConfig"); rc.IsObject() {
			if eff := rc.Get("maxReasoningEffort").String(); eff != "" {
				_ = x.Wire.Set("outputConfig.effort", normalizeEffort(eff))
			}
			if bt := rc.Get("budgetTokens"); bt.Exists() && bt.Int() > 0 && isClaudeModel(x.Call.Model) {
				budget := max(minThinkingBud, bt.Int())
				addFields["thinking"] = map[string]any{"type": "enabled", "budget_tokens": budget}
			}
		}
	}

	// Canonical ext.GatewayFacts.serviceTier
	if !x.Wire.Get("serviceTier").Exists() {
		if tier := normalizeServiceTier(x.Canonical.Get("ext.GatewayFacts.serviceTier").String()); tier != "" {
			if err := x.Wire.Set("serviceTier.type", tier); err != nil {
				return err
			}
		}
	}

	// topK -> Claude additionalModelRequestFields.top_k
	if tk := x.Canonical.Get("topK"); tk.Exists() && tk.Type != gjson.Null {
		if isClaudeModel(x.Call.Model) {
			k := tk.Int()
			if k < 0 {
				k = 0
			} else if k > 500 {
				k = 500
			}
			if _, exists := addFields["top_k"]; !exists {
				addFields["top_k"] = k
			}
		} else {
			x.AuditLossy("$.top_k", "Amazon Bedrock Converse inferenceConfig has no topK field")
		}
	}

	// Canonical reasoning / ext.ReasoningConfig
	reasoning := x.Canonical.Get("reasoning")
	extR := x.Canonical.Get("ext.ReasoningConfig")
	effort := ""
	if r := reasoning.Get("effort"); r.Type == gjson.String && r.Str != "" {
		effort = r.Str
	} else if r := extR.Get("effort"); r.Type == gjson.String && r.Str != "" {
		effort = r.Str
	} else if r := extR.Get("thinkingLevel"); r.Type == gjson.String && r.Str != "" {
		effort = r.Str
	}
	if effort != "" && effort != "none" && !x.Wire.Get("outputConfig.effort").Exists() {
		if err := x.Wire.Set("outputConfig.effort", normalizeEffort(effort)); err != nil {
			return err
		}
	}

	if isClaudeModel(x.Call.Model) {
		if _, hasThinking := addFields["thinking"]; !hasThinking {
			if bt := extR.Get("budgetTokens"); bt.Exists() && bt.Int() > 0 {
				budget := max(minThinkingBud, bt.Int())
				addFields["thinking"] = map[string]any{"type": "enabled", "budget_tokens": budget}
				if mt := x.Wire.Get("inferenceConfig.maxTokens"); mt.Exists() && mt.Int() <= budget {
					_ = x.Wire.Set("inferenceConfig.maxTokens", budget+1024)
				}
			} else if effort == "none" || (extR.Get("enabled").IsBool() && !extR.Get("enabled").Bool()) {
				addFields["thinking"] = map[string]any{"type": "disabled"}
			}
		}
	}

	if len(addFields) > 0 {
		raw, err := structure.MarshalRaw(addFields)
		if err != nil {
			return err
		}
		if err := x.Wire.SetRaw("additionalModelRequestFields", raw); err != nil {
			return err
		}
	}
	return nil
}

func normalizeEffort(e string) string {
	switch strings.ToLower(strings.TrimSpace(e)) {
	case "minimal", "low":
		return "low"
	case "medium":
		return "medium"
	case "high":
		return "high"
	case "xhigh":
		return "xhigh"
	case "max":
		return "max"
	default:
		return "medium"
	}
}

func normalizeServiceTier(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "priority":
		return "priority"
	case "default", "standard", "auto":
		return "default"
	case "flex":
		return "flex"
	case "reserved":
		return "reserved"
	default:
		return ""
	}
}

// DecodeOptions decodes options from wire format.
func DecodeOptions(x *structure.Exchange) error {
	opts := map[string]any{}

	if eff := x.Wire.Get("outputConfig.effort").String(); eff != "" {
		mapped := eff
		if mapped == "max" {
			mapped = "xhigh"
		}
		switch mapped {
		case "minimal", "low", "medium", "high", "xhigh":
			_ = x.Canonical.Set("reasoning.effort", mapped)
			_ = x.Canonical.Set("ext.ReasoningConfig.effort", mapped)
		}
		opts["reasoningConfig"] = map[string]any{"maxReasoningEffort": eff}
	}

	if amrf := x.Wire.Get("additionalModelRequestFields"); amrf.IsObject() {
		var m map[string]any
		if err := json.Unmarshal([]byte(amrf.Raw), &m); err == nil {
			if tk := amrf.Get("top_k"); tk.Exists() && tk.Type != gjson.Null {
				_ = x.Canonical.Set("topK", tk.Int())
			}
			if th := amrf.Get("thinking"); th.IsObject() {
				switch th.Get("type").String() {
				case "enabled":
					_ = x.Canonical.Set("ext.ReasoningConfig.enabled", true)
					if bt := th.Get("budget_tokens"); bt.Exists() && bt.Int() > 0 {
						_ = x.Canonical.Set("ext.ReasoningConfig.budgetTokens", bt.Int())
					}
				case "adaptive":
					_ = x.Canonical.Set("ext.ReasoningConfig.enabled", true)
				case "disabled":
					_ = x.Canonical.Set("ext.ReasoningConfig.enabled", false)
					_ = x.Canonical.Set("reasoning.effort", "none")
				}
			}
			opts["additionalModelRequestFields"] = m
		}
	}

	if st := x.Wire.Get("serviceTier.type").String(); st != "" {
		_ = x.Canonical.Set("ext.GatewayFacts.serviceTier", st)
		opts["serviceTier"] = map[string]any{"type": st}
	}
	if gc := x.Wire.Get("guardrailConfig"); gc.IsObject() {
		opts["guardrailConfig"] = json.RawMessage(gc.Raw)
	}
	if pc := x.Wire.Get("performanceConfig"); pc.IsObject() {
		opts["performanceConfig"] = json.RawMessage(pc.Raw)
	}
	if paths := x.Wire.Get("additionalModelResponseFieldPaths"); paths.IsArray() {
		opts["additionalModelResponseFieldPaths"] = json.RawMessage(paths.Raw)
	}
	if rm := x.Wire.Get("requestMetadata"); rm.IsObject() {
		opts["requestMetadata"] = json.RawMessage(rm.Raw)
	}
	if pv := x.Wire.Get("promptVariables"); pv.IsObject() {
		opts["promptVariables"] = json.RawMessage(pv.Raw)
	}

	if len(opts) > 0 {
		raw, err := json.Marshal(opts)
		if err != nil {
			return err
		}
		if err := x.Canonical.SetRaw("providerOptions."+namespace, raw); err != nil {
			return err
		}
	}
	return nil
}
