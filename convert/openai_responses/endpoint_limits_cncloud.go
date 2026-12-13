// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"encoding/json"
	"strings"

	"github.com/tidwall/gjson"

	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	dashscopeResponsesEndpoint = "dashscope.conversation.responses.create"
	arkResponsesEndpoint       = "ark.conversation.responses.create"
	tokenhubResponsesEndpoint  = "tokenhub.conversation.responses.create"
	ppioResponsesEndpoint      = "ppio.conversation.responses.create"
)

func (d Dialect) applyResponsesEndpointLimits(x *structure.Exchange) error {
	switch x.Call.Endpoint {
	case dashscopeResponsesEndpoint:
		return applyDashScopeResponsesLimits(x)
	case arkResponsesEndpoint:
		return applyArkResponsesLimits(x)
	case tokenhubResponsesEndpoint:
		return applyTokenHubResponsesLimits(x)
	case ppioResponsesEndpoint:
		return applyPPIOResponsesLimits(x)
	}
	return nil
}

func applyDashScopeResponsesLimits(x *structure.Exchange) error {
	if x.Wire.Get("background").Exists() {
		_ = x.Wire.Delete("background")
		x.AuditLossy("$.background", "DashScope Responses API is synchronous only and does not support background")
	}
	if t := x.Wire.Get("temperature"); t.Type == gjson.Number {
		if t.Float() < 0 {
			_ = x.Wire.Set("temperature", 0.0)
			x.AuditTransformed("$.temperature", "clamped temperature < 0 to 0")
		} else if t.Float() >= 2 {
			_ = x.Wire.Set("temperature", 1.999999)
			x.AuditTransformed("$.temperature", "clamped temperature >= 2 into [0, 2)")
		}
	}
	if p := x.Wire.Get("top_p"); p.Type == gjson.Number {
		if p.Float() <= 0 {
			_ = x.Wire.Set("top_p", 1e-6)
			x.AuditTransformed("$.top_p", "raised top_p <= 0 into (0, 1.0]")
		} else if p.Float() > 1 {
			_ = x.Wire.Set("top_p", 1.0)
			x.AuditTransformed("$.top_p", "clamped top_p > 1 to 1.0")
		}
	}
	if tc := x.Wire.Get("tool_choice"); tc.Type == gjson.String && tc.Str == "required" {
		tools := x.Wire.Get("tools").Array()
		if len(tools) != 1 {
			_ = x.Wire.Set("tool_choice", "auto")
			x.AuditLossy("$.tool_choice", "DashScope Responses tool_choice required is available only when tools has a single tool")
		}
	}
	return nil
}

var arkResponsesAllowedInclude = map[string]bool{
	"message.input_image.image_url": true,
	"reasoning.encrypted_content":   true,
	"message.input_audio.audio_url": true,
}

var arkResponsesEfforts = map[string]bool{
	"none": true, "minimal": true, "low": true, "medium": true, "high": true, "xhigh": true, "max": true,
}

func applyArkResponsesLimits(x *structure.Exchange) error {
	cfg := x.Canonical.Get("ext.ReasoningConfig")
	effort := x.Wire.Get("reasoning.effort").String()
	if effort == "" {
		if r := x.Canonical.Get("reasoning").String(); r != "" && r != string(v4.LanguageModelCallOptionsReasoningProviderDefault) {
			effort = r
		} else {
			effort = cfg.Get("effort").String()
		}
	}
	if effort != "" && !arkResponsesEfforts[effort] {
		effort = "medium"
	}

	mode := strings.ToLower(strings.TrimSpace(cfg.Get("mode").String()))
	if thOpt := x.Canonical.Get("providerOptions.bytedance.thinking.type").String(); thOpt == "enabled" || thOpt == "disabled" {
		mode = thOpt
	}
	budgetExists := cfg.Get("budgetTokens").Type == gjson.Number && cfg.Get("budgetTokens").Int() > 0

	switch {
	case mode == "disabled" || effort == "none":
		if err := x.Wire.Set("thinking", map[string]string{"type": "disabled"}); err != nil {
			return err
		}

		if x.Wire.Get("reasoning").IsObject() {
			if effort == "minimal" {
				_ = x.Wire.Set("reasoning", map[string]any{"effort": "minimal"})
			} else {
				_ = x.Wire.Delete("reasoning")
			}
		}
	case mode == "enabled" || mode == "adaptive" || effort != "" || budgetExists:
		if err := x.Wire.Set("thinking", map[string]string{"type": "enabled"}); err != nil {
			return err
		}
		if effort == "" && budgetExists {
			b := cfg.Get("budgetTokens").Int()
			switch {
			case b <= 2048:
				effort = "low"
			case b <= 8192:
				effort = "medium"
			default:
				effort = "high"
			}
			x.AuditTransformed("$.reasoning.effort", "mapped thinking budget to Ark Responses reasoning.effort")
		}
		if effort != "" {
			rObj := map[string]any{"effort": effort}
			if s := x.Wire.Get("reasoning.summary"); s.Type == gjson.String {
				rObj["summary"] = s.Str
			}
			if err := x.Wire.Set("reasoning", rObj); err != nil {
				return err
			}
		} else if x.Wire.Get("reasoning").IsObject() {

			rObj := map[string]any{}
			if e := x.Wire.Get("reasoning.effort"); e.Type == gjson.String && arkResponsesEfforts[e.Str] {
				rObj["effort"] = e.Str
			}
			if s := x.Wire.Get("reasoning.summary"); s.Type == gjson.String {
				rObj["summary"] = s.Str
			}
			if len(rObj) > 0 {
				_ = x.Wire.Set("reasoning", rObj)
			} else {
				_ = x.Wire.Delete("reasoning")
			}
		}
	}

	if c := x.Canonical.Get("providerOptions.bytedance.caching"); c.IsObject() {
		_ = x.Wire.SetRaw("caching", []byte(c.Raw))
	}
	if exp := x.Canonical.Get("providerOptions.bytedance.expire_at"); exp.Type == gjson.Number {
		_ = x.Wire.Set("expire_at", exp.Int())
	}

	if caching := x.Wire.Get("caching"); caching.IsObject() {
		cType := caching.Get("type").String()
		if cType != "enabled" && cType != "disabled" {
			_ = x.Wire.Delete("caching")
		} else if cType == "enabled" {
			hasInstructions := (x.Wire.Get("instructions").Type == gjson.String && x.Wire.Get("instructions").Str != "") ||
				(x.Canonical.Get("providerOptions.openai.instructions").Type == gjson.String && x.Canonical.Get("providerOptions.openai.instructions").Str != "")
			hasNonFnTool := false
			for _, t := range x.Wire.Get("tools").Array() {
				if t.Get("type").String() != "function" {
					hasNonFnTool = true
					break
				}
			}
			if hasInstructions || hasNonFnTool {
				_ = x.Wire.Delete("caching")
				x.AuditLossy("$.caching", "Ark Responses caching cannot be used with instructions or non-function tools (CN:1569618:L1805)")
			} else if caching.Get("prefix").Bool() && x.Call.Streaming {
				_ = x.Wire.Set("caching", map[string]any{"type": "enabled", "prefix": false})
				x.AuditLossy("$.caching.prefix", "Ark Responses prefix caching cannot be combined with streaming (CN:1398933:L635)")
			}
		}
	}

	if x.Wire.Get("service_tier").String() == "flex" {
		if err := x.Wire.Set("store", false); err != nil {
			return err
		}
	}

	// max_tool_calls ∈ [1, 10](CN:1569618:L2017)
	if mtc := x.Wire.Get("max_tool_calls"); mtc.Type == gjson.Number {
		if mtc.Int() < 1 {
			_ = x.Wire.Set("max_tool_calls", 1)
		} else if mtc.Int() > 10 {
			_ = x.Wire.Set("max_tool_calls", 10)
			x.AuditTransformed("$.max_tool_calls", "clamped max_tool_calls > 10 to 10 on Ark Responses")
		}
	}

	if inc := x.Wire.Get("include"); inc.IsArray() {
		var kept []string
		for _, it := range inc.Array() {
			if arkResponsesAllowedInclude[it.String()] {
				kept = append(kept, it.String())
			}
		}
		if len(kept) > 0 {
			_ = x.Wire.Set("include", kept)
		} else {
			_ = x.Wire.Delete("include")
		}
	}

	for _, unsupported := range []string{"background", "conversation", "parallel_tool_calls", "truncation", "user", "top_logprobs", "stream_options"} {
		if x.Wire.Get(unsupported).Exists() {
			_ = x.Wire.Delete(unsupported)
			x.AuditLossy("$."+unsupported, unsupported+" is not documented on Ark Responses")
		}
	}
	_ = json.RawMessage(nil)
	return nil
}

func applyTokenHubResponsesLimits(x *structure.Exchange) error {
	model := strings.ToLower(strings.TrimSpace(x.Call.Model))
	isCompatModel := strings.HasPrefix(model, "hy3") || strings.HasPrefix(model, "hunyuan")

	if isCompatModel && x.Wire.Get("previous_response_id").Exists() {
		_ = x.Wire.Delete("previous_response_id")
		x.AuditLossy("$.previous_response_id", "TokenHub chat-compat models reject non-empty previous_response_id (doc-1823-135873)")
	}
	if isCompatModel {
		if tc := x.Wire.Get("tool_choice"); (tc.Type == gjson.String && tc.Str == "required") || tc.IsObject() {
			_ = x.Wire.Set("tool_choice", "auto")
			x.AuditLossy("$.tool_choice", "TokenHub hy3 does not support tool_choice required or function object on Responses")
		}
	}
	if tools := x.Wire.Get("tools"); tools.IsArray() {
		changed := false
		var rewritten []json.RawMessage
		for _, t := range tools.Array() {
			typ := t.Get("type").String()
			if strings.HasPrefix(typ, "web_search_preview") {
				changed = true
				var m map[string]any
				_ = json.Unmarshal([]byte(t.Raw), &m)
				if m == nil {
					m = make(map[string]any, 1)
				}
				m["type"] = "web_search"
				b, _ := json.Marshal(m)
				rewritten = append(rewritten, b)
			} else {
				rewritten = append(rewritten, json.RawMessage(t.Raw))
			}
		}
		if changed {
			_ = x.Wire.Set("tools", rewritten)
			x.AuditTransformed("$.tools", "rewrote web_search_preview to web_search on TokenHub Responses (doc-1823-135873)")
		}
	}
	return nil
}

func applyPPIOResponsesLimits(x *structure.Exchange) error {
	if re := x.Wire.Get("reasoning.effort"); re.Type == gjson.String {
		switch re.Str {
		case "none", "low", "high", "max":
		case "minimal":
			_ = x.Wire.Set("reasoning.effort", "low")
		default:
			_ = x.Wire.Set("reasoning.effort", "high")
		}
	}
	return nil
}
