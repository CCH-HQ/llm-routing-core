// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat

import (
	"encoding/json"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	dashscopeChatEndpoint   = "dashscope.conversation.chat_completions.create"
	arkChatEndpoint         = "ark.conversation.chat_completions.create"
	hunyuanChatEndpoint     = "hunyuan.conversation.chat_completions.create"
	tokenhubChatEndpoint    = "tokenhub.conversation.chat_completions.create"
	siliconflowChatEndpoint = "siliconflow.conversation.chat_completions.create"
	infiniaiChatEndpoint    = "infiniai.conversation.chat_completions.create"
	modelscopeChatEndpoint  = "modelscope.conversation.chat_completions.create"
	ppioChatEndpoint        = "ppio.conversation.chat_completions.create"
	qianfanChatEndpoint     = "qianfan.conversation.chat_completions.create"
)

func applyChatEndpointLimits(x *structure.Exchange) error {
	switch x.Call.Endpoint {
	case dashscopeChatEndpoint:
		return applyDashScopeChatLimits(x)
	case arkChatEndpoint:
		return applyArkChatLimits(x)
	case hunyuanChatEndpoint:
		return applyHunyuanChatLimits(x)
	case tokenhubChatEndpoint:
		return applyTokenHubChatLimits(x)
	case siliconflowChatEndpoint:
		return applySiliconFlowChatLimits(x)
	case infiniaiChatEndpoint:
		return applyInfiniAIChatLimits(x)
	case ppioChatEndpoint:
		return applyPPIOChatLimits(x)
	case qianfanChatEndpoint:
		return applyQianfanChatLimits(x)
	}
	return nil
}

func parseCNModelMajorMinor(model, prefix string) (int, int, bool) {
	idx := strings.Index(model, prefix)
	if idx < 0 {
		return 0, 0, false
	}
	rest := model[idx+len(prefix):]
	if len(rest) == 0 || rest[0] < '0' || rest[0] > '9' {
		return 0, 0, false
	}
	maj, i := 0, 0
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		maj = maj*10 + int(rest[i]-'0')
		i++
	}
	minVal := 0
	if i < len(rest) && (rest[i] == '.' || rest[i] == '-') {
		sep := rest[i]
		j := i + 1
		start := j
		for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
			j++
		}
		// Treat 3+ digit hyphenated numbers (e.g. glm-5-0520, glm-5-20260520) as release-date suffixes, not minor versions.
		if digits := j - start; digits > 0 && (sep == '.' || digits <= 2) {
			for k := start; k < j; k++ {
				minVal = minVal*10 + int(rest[k]-'0')
			}
		}
	}
	return maj, minVal, true
}

func isCNGLMAtLeast(model string, wantMaj, wantMin int) bool {
	maj, minVal, ok := parseCNModelMajorMinor(model, "glm-")
	return ok && (maj > wantMaj || (maj == wantMaj && minVal >= wantMin))
}

func isCNKimiKAtLeast(model string, wantMaj int) bool {
	maj, _, ok := parseCNModelMajorMinor(model, "kimi-k")
	return ok && maj >= wantMaj
}

func isCNMiniMaxMAtLeast(model string, wantMaj int) bool {
	maj, _, ok := parseCNModelMajorMinor(model, "minimax-m")
	return ok && maj >= wantMaj
}

func applyDashScopeChatLimits(x *structure.Exchange) error {
	model := strings.ToLower(strings.TrimSpace(x.Call.Model))
	cfg := x.Canonical.Get("ext.ReasoningConfig")

	effort := x.Wire.Get("reasoning_effort").String()
	if effort == "" {
		if r := x.Canonical.Get("reasoning").String(); r != "" && r != string(v4.LanguageModelCallOptionsReasoningProviderDefault) {
			effort = r
		} else {
			effort = cfg.Get("effort").String()
		}
	}

	var explicitEnable *bool
	if en := x.Canonical.Get("providerOptions.alibaba.enable_thinking"); en.IsBool() {
		v := en.Bool()
		explicitEnable = &v
	}
	var budget int64
	if b := x.Canonical.Get("providerOptions.alibaba.thinking_budget"); b.Type == gjson.Number && b.Int() > 0 {
		budget = b.Int()
	} else if b := cfg.Get("budgetTokens"); b.Type == gjson.Number && b.Int() > 0 {
		budget = b.Int()
	}

	mode := strings.ToLower(strings.TrimSpace(cfg.Get("mode").String()))
	enabledFalse := cfg.Get("enabled").IsBool() && !cfg.Get("enabled").Bool()
	thinkingOff := (explicitEnable != nil && !*explicitEnable) || mode == "disabled" || enabledFalse || effort == "none"
	thinkingOn := false

	switch {
	case thinkingOff && budget == 0:
		_ = x.Wire.Delete("reasoning_effort")
		_ = x.Wire.Delete("thinking_budget")
		if isCNGLMAtLeast(model, 5, 3) {
			// QC/api-reference__chat__openai-chat.md:277: glm-5.3+ passing enable_thinking=false causes request failure
			_ = x.Wire.Delete("enable_thinking")
			x.AuditLossy("$.enable_thinking", "glm-5.3+ rejects enable_thinking: false (docs.qwencloud.com/api-reference/chat/openai-chat)")
		} else {
			if err := x.Wire.Set("enable_thinking", false); err != nil {
				return err
			}
		}
	case budget > 0:
		thinkingOn = true
		if err := x.Wire.Set("enable_thinking", true); err != nil {
			return err
		}

		if x.Wire.Get("reasoning_effort").Exists() {
			_ = x.Wire.Delete("reasoning_effort")
			x.AuditLossy("$.reasoning_effort", "omitted reasoning_effort because thinking_budget is set (mutually exclusive on DashScope)")
		}
		if isCNKimiKAtLeast(model, 3) {
			_ = x.Wire.Delete("thinking_budget")
			x.AuditLossy("$.thinking_budget", "kimi-k3+ models do not support thinking_budget on DashScope")
		} else if err := x.Wire.Set("thinking_budget", budget); err != nil {
			return err
		}
	case effort != "" && effort != "none":
		thinkingOn = true
		_ = x.Wire.Delete("reasoning_effort")
		if err := x.Wire.Set("enable_thinking", true); err != nil {
			return err
		}
		if !isCNKimiKAtLeast(model, 3) {
			if err := x.Wire.Set("thinking_budget", dashscopeBudgetForEffort(effort)); err != nil {
				return err
			}
		}
	case (explicitEnable != nil && *explicitEnable) || mode == "enabled" || mode == "adaptive":
		thinkingOn = true
		_ = x.Wire.Delete("reasoning_effort")
		if err := x.Wire.Set("enable_thinking", true); err != nil {
			return err
		}
	default:

		if model == "qwen4-max-preview" || strings.HasPrefix(model, "qwen3.8-max") {
			thinkingOn = true
		}
	}

	for _, key := range []string{"preserve_thinking", "clear_thinking", "tool_stream", "enable_code_interpreter", "enable_search", "search_options", "include_tool_usage", "repetition_penalty", "vl_high_resolution_images", "top_k"} {
		if opt := x.Canonical.Get("providerOptions.alibaba." + key); opt.Exists() && opt.Type != gjson.Null {
			if err := x.Wire.SetRaw(key, []byte(opt.Raw)); err != nil {
				return err
			}
		}
	}
	if !x.Wire.Get("top_k").Exists() {
		if v := x.Canonical.Get("topK"); v.Type == gjson.Number && v.Int() >= 0 {
			if err := x.Wire.Set("top_k", v.Int()); err != nil {
				return err
			}
		}
	}

	if x.Wire.Get("web_search_options").Exists() {
		_ = x.Wire.Delete("web_search_options")
		if err := x.Wire.Set("enable_search", true); err != nil {
			return err
		}
		x.AuditTransformed("$.web_search_options", "rewrote web_search_options to enable_search: true for DashScope compatible chat")
	}

	if x.Wire.Get("frequency_penalty").Exists() {
		_ = x.Wire.Delete("frequency_penalty")
		x.AuditLossy("$.frequency_penalty", "DashScope compatible chat does not support frequency_penalty")
	}

	// temperature ∈ [0, 2)
	if t := x.Wire.Get("temperature"); t.Type == gjson.Number {
		v := t.Float()
		if v < 0 {
			_ = x.Wire.Set("temperature", 0.0)
			x.AuditTransformed("$.temperature", "clamped temperature < 0 to 0")
		} else if v >= 2 {
			_ = x.Wire.Set("temperature", 1.999999)
			x.AuditTransformed("$.temperature", "clamped temperature >= 2 into [0, 2)")
		}
	}
	// top_p ∈ (0, 1]
	if p := x.Wire.Get("top_p"); p.Type == gjson.Number {
		v := p.Float()
		if v <= 0 {
			_ = x.Wire.Set("top_p", 1e-6)
			x.AuditTransformed("$.top_p", "raised top_p <= 0 into (0, 1.0]")
		} else if v > 1 {
			_ = x.Wire.Set("top_p", 1.0)
			x.AuditTransformed("$.top_p", "clamped top_p > 1 to 1.0")
		}
	}
	// presence_penalty ∈ [-2, 2]
	if pp := x.Wire.Get("presence_penalty"); pp.Type == gjson.Number {
		v := pp.Float()
		if v < -2 {
			_ = x.Wire.Set("presence_penalty", -2.0)
			x.AuditTransformed("$.presence_penalty", "clamped presence_penalty < -2 to -2")
		} else if v > 2 {
			_ = x.Wire.Set("presence_penalty", 2.0)
			x.AuditTransformed("$.presence_penalty", "clamped presence_penalty > 2 to 2")
		}
	}
	// seed ∈ [0, 2^31-1]
	if sd := x.Wire.Get("seed"); sd.Type == gjson.Number {
		v := sd.Int()
		if v < 0 || v > math.MaxInt32 {
			folded := int64(int32(uint32(v)^uint32(v>>32))) & math.MaxInt32
			_ = x.Wire.Set("seed", folded)
			x.AuditTransformed("$.seed", "folded seed into [0, 2^31-1]")
		}
	}
	// top_logprobs ∈ [0, 5]
	if tl := x.Wire.Get("top_logprobs"); tl.Type == gjson.Number {
		if !x.Wire.Get("logprobs").Bool() {
			_ = x.Wire.Delete("top_logprobs")
		} else if tl.Int() < 0 {
			_ = x.Wire.Set("top_logprobs", 0)
		} else if tl.Int() > 5 {
			_ = x.Wire.Set("top_logprobs", 5)
			x.AuditTransformed("$.top_logprobs", "clamped top_logprobs > 5 to 5")
		}
	}

	if thinkingOn {
		for _, k := range []string{"max_tokens", "max_completion_tokens"} {
			if mt := x.Wire.Get(k); mt.Type == gjson.Number {
				if mt.Int() < 1 {
					_ = x.Wire.Set(k, 1)
				} else if mt.Int() > 32768 {
					_ = x.Wire.Set(k, 32768)
					x.AuditTransformed("$."+k, "clamped "+k+" to 32768 when enable_thinking is true")
				}
			}
		}
	}

	tools := x.Wire.Get("tools")
	hasTools := tools.IsArray() && len(tools.Array()) > 0

	if n := x.Wire.Get("n"); n.Type == gjson.Number {
		if hasTools || thinkingOn {
			if n.Int() != 1 {
				_ = x.Wire.Set("n", 1)
				x.AuditLossy("$.n", "DashScope requires n=1 when tools or thinking mode is enabled")
			}
		} else if n.Int() < 1 {
			_ = x.Wire.Set("n", 1)
		} else if n.Int() > 4 {
			_ = x.Wire.Set("n", 4)
			x.AuditLossy("$.n", "clamped n > 4 to 4 on DashScope")
		}
	}

	if tc := x.Wire.Get("tool_choice"); tc.Exists() {
		if thinkingOn {
			if tc.Type == gjson.String && tc.Str != "auto" && tc.Str != "none" {
				_ = x.Wire.Set("tool_choice", "auto")
				x.AuditLossy("$.tool_choice", "DashScope thinking mode only supports tool_choice auto or none")
			} else if tc.IsObject() {
				_ = x.Wire.Set("tool_choice", "auto")
				x.AuditLossy("$.tool_choice", "DashScope thinking mode does not support forcing a specific tool; downgraded to auto")
			}
		} else if tc.Type == gjson.String && tc.Str == "required" && (model == "" || strings.Contains(model, "qwen") || strings.Contains(model, "qwq") || strings.Contains(model, "qvq")) {
			if hasTools && len(tools.Array()) == 1 {
				name := tools.Array()[0].Get("function.name").String()
				_ = x.Wire.Set("tool_choice", map[string]any{"type": "function", "function": map[string]any{"name": name}})
				x.AuditTransformed("$.tool_choice", "rewrote tool_choice required with single tool to specific function for Qwen")
			} else {
				_ = x.Wire.Set("tool_choice", "auto")
				x.AuditLossy("$.tool_choice", "Qwen models do not support tool_choice required; downgraded to auto")
			}
		}
	}
	return nil
}

func dashscopeBudgetForEffort(effort string) int64 {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "minimal", "low":
		return 4096
	case "medium":
		return 8192
	default:
		return 16384
	}
}

var arkReasoningEfforts = map[string]bool{
	"none": true, "minimal": true, "low": true, "medium": true, "high": true, "xhigh": true, "max": true,
}

func applyArkChatLimits(x *structure.Exchange) error {
	model := strings.ToLower(strings.TrimSpace(x.Call.Model))
	cfg := x.Canonical.Get("ext.ReasoningConfig")

	effort := x.Wire.Get("reasoning_effort").String()
	if effort == "" {
		if r := x.Canonical.Get("reasoning").String(); r != "" && r != string(v4.LanguageModelCallOptionsReasoningProviderDefault) {
			effort = r
		} else {
			effort = cfg.Get("effort").String()
		}
	}
	if effort == "ultra" {
		effort = "max"
	}
	if effort != "" && !arkReasoningEfforts[effort] {
		effort = "medium"
	}

	mode := strings.ToLower(strings.TrimSpace(cfg.Get("mode").String()))
	enabledFalse := cfg.Get("enabled").IsBool() && !cfg.Get("enabled").Bool()
	budgetExists := cfg.Get("budgetTokens").Type == gjson.Number && cfg.Get("budgetTokens").Int() > 0
	if thOpt := x.Canonical.Get("providerOptions.bytedance.thinking.type").String(); thOpt == "enabled" || thOpt == "disabled" {
		mode = thOpt
	}

	isKimiAlwaysOn := strings.HasPrefix(model, "kimi-k3-1-pro")
	isGLMNoDisable := strings.HasPrefix(model, "glm-5-3-flash") || strings.HasPrefix(model, "glm-5.3-flash")

	switch {
	case mode == "disabled" || enabledFalse || effort == "none":
		if isKimiAlwaysOn {
			_ = x.Wire.Delete("thinking")
			_ = x.Wire.Delete("reasoning_effort")
			x.AuditLossy("$.thinking", "kimi-k3-1-pro always enables thinking and rejects thinking parameter (CN:1449737:L545)")
		} else if isGLMNoDisable {
			_ = x.Wire.Delete("thinking")
			_ = x.Wire.Set("reasoning_effort", "low")
			x.AuditLossy("$.thinking", "glm-5-3-flash cannot disable thinking; set reasoning_effort to low (CN:1449737:L472)")
		} else {
			_ = x.Wire.Delete("reasoning_effort")
			if err := x.Wire.Set("thinking", map[string]string{"type": "disabled"}); err != nil {
				return err
			}
		}
	case mode == "enabled" || mode == "adaptive" || effort != "" || budgetExists:
		if !isKimiAlwaysOn {
			if err := x.Wire.Set("thinking", map[string]string{"type": "enabled"}); err != nil {
				return err
			}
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
			x.AuditTransformed("$.reasoning_effort", "mapped thinking budget to Ark reasoning_effort")
		}
		if effort != "" {
			if err := x.Wire.Set("reasoning_effort", effort); err != nil {
				return err
			}
		}
	}

	hasMax := x.Wire.Get("max_tokens").Type == gjson.Number
	hasMaxComp := x.Wire.Get("max_completion_tokens").Type == gjson.Number
	if hasMax && hasMaxComp {
		_ = x.Wire.Delete("max_tokens")
	}
	if hasMaxComp {
		mc := x.Wire.Get("max_completion_tokens").Int()
		if mc < 1 {
			_ = x.Wire.Set("max_completion_tokens", 1)
		} else if mc > 65536 {
			_ = x.Wire.Set("max_completion_tokens", 65536)
			x.AuditTransformed("$.max_completion_tokens", "clamped max_completion_tokens > 65536 to 65536")
		}
	} else if hasMax {
		mt := x.Wire.Get("max_tokens").Int()
		if mt < 1 {
			_ = x.Wire.Set("max_tokens", 1)
		} else if mt > 65536 {
			_ = x.Wire.Set("max_tokens", 65536)
			x.AuditTransformed("$.max_tokens", "clamped max_tokens > 65536 to 65536")
		}
	}

	if stops := x.Wire.Get("stop"); stops.IsArray() {
		maxStops := 4
		if isDeepSeekV4OrNewerModel(model) {
			maxStops = 16
		} else if strings.Contains(model, "kimi-") {
			maxStops = 5
		}
		arr := stops.Array()
		if len(arr) > maxStops {
			trimmed := make([]json.RawMessage, maxStops)
			for i := range maxStops {
				trimmed[i] = json.RawMessage(arr[i].Raw)
			}
			_ = x.Wire.Set("stop", trimmed)
			x.AuditLossy("$.stop", "truncated stop sequences to Ark model limit")
		}
	}

	if isKimiAlwaysOn {
		if x.Wire.Get("temperature").Exists() && x.Wire.Get("temperature").Float() != 1.0 {
			_ = x.Wire.Set("temperature", 1.0)
			x.AuditLossy("$.temperature", "kimi-k3-1-pro requires temperature=1.0 on Ark")
		}
		if x.Wire.Get("top_p").Exists() && x.Wire.Get("top_p").Float() != 0.95 {
			_ = x.Wire.Set("top_p", 0.95)
			x.AuditLossy("$.top_p", "kimi-k3-1-pro requires top_p=0.95 on Ark")
		}
	} else {
		if t := x.Wire.Get("temperature"); t.Type == gjson.Number {
			if t.Float() < 0 {
				_ = x.Wire.Set("temperature", 0.0)
			} else if t.Float() > 2 {
				_ = x.Wire.Set("temperature", 2.0)
			}
		}
		if p := x.Wire.Get("top_p"); p.Type == gjson.Number {
			if p.Float() < 0 {
				_ = x.Wire.Set("top_p", 0.0)
			} else if p.Float() > 1 {
				_ = x.Wire.Set("top_p", 1.0)
			}
		}
	}

	if strings.HasPrefix(model, "doubao-seed-2-") || strings.HasPrefix(model, "doubao-seed-2.") || strings.HasPrefix(model, "deepseek-v4-1-flash") || strings.HasPrefix(model, "deepseek-v4.1-flash") {
		for _, pen := range []string{"presence_penalty", "frequency_penalty"} {
			if x.Wire.Get(pen).Exists() {
				_ = x.Wire.Delete(pen)
				x.AuditLossy("$."+pen, "model does not support "+pen+" on Ark")
			}
		}
	}

	if tools := x.Wire.Get("tools"); tools.IsArray() && len(tools.Array()) > 0 && x.Wire.Get("web_search_options").Exists() {
		_ = x.Wire.Delete("web_search_options")
		x.AuditLossy("$.web_search_options", "Ark ignores web_search_options when tools are present (CN:1494384:L1477)")
	}

	for _, unsupported := range []string{"seed", "user", "metadata", "store"} {
		if x.Wire.Get(unsupported).Exists() {
			_ = x.Wire.Delete(unsupported)
			x.AuditLossy("$."+unsupported, unsupported+" is not documented on Ark Chat Completions")
		}
	}
	return nil
}

func applyHunyuanChatLimits(x *structure.Exchange) error {
	if msgs := x.Wire.Get("messages"); msgs.IsArray() && len(msgs.Array()) > 40 {
		arr := msgs.Array()
		var kept []json.RawMessage
		if arr[0].Get("role").String() == "system" || arr[0].Get("role").String() == "developer" {
			kept = append(kept, json.RawMessage(arr[0].Raw))
			tail := arr[len(arr)-39:]
			for _, m := range tail {
				kept = append(kept, json.RawMessage(m.Raw))
			}
		} else {
			for _, m := range arr[len(arr)-40:] {
				kept = append(kept, json.RawMessage(m.Raw))
			}
		}
		_ = x.Wire.Set("messages", kept)
		x.AuditLossy("$.messages", "truncated oldest messages to fit Hunyuan 40-message limit (doc-1729-111007)")
	}

	if sd := x.Wire.Get("seed"); sd.Type == gjson.Number {
		s := sd.Int()
		if s < 1 || s > 10000 {
			u := uint64(s)
			if s < 0 {
				u = uint64(-s)
			}
			folded := int64(u%10000) + 1
			_ = x.Wire.Set("seed", folded)
			x.AuditTransformed("$.seed", "folded seed into [1, 10000] (non-zero positive integer on Hunyuan)")
		}
	}
	if t := x.Wire.Get("temperature"); t.Type == gjson.Number {
		if t.Float() < 0 {
			_ = x.Wire.Set("temperature", 0.0)
		} else if t.Float() > 2 {
			_ = x.Wire.Set("temperature", 2.0)
		}
	}
	if p := x.Wire.Get("top_p"); p.Type == gjson.Number {
		if p.Float() < 0 {
			_ = x.Wire.Set("top_p", 0.0)
		} else if p.Float() > 1 {
			_ = x.Wire.Set("top_p", 1.0)
		}
	}

	if mc := x.Wire.Get("max_completion_tokens"); mc.Type == gjson.Number {
		if !x.Wire.Get("max_tokens").Exists() {
			_ = x.Wire.Set("max_tokens", mc.Int())
		}
		_ = x.Wire.Delete("max_completion_tokens")
	}
	if x.Wire.Get("web_search_options").Exists() {
		_ = x.Wire.Delete("web_search_options")
		_ = x.Wire.Set("enable_enhancement", true)
		_ = x.Wire.Set("search_info", true)
		x.AuditTransformed("$.web_search_options", "rewrote web_search_options to enable_enhancement + search_info on Hunyuan")
	}
	for _, key := range []string{"citation", "enable_enhancement", "enable_multimedia", "enable_recommended_questions", "force_search_enhancement", "search_info"} {
		if opt := x.Canonical.Get("providerOptions.hunyuan." + key); opt.IsBool() {
			_ = x.Wire.Set(key, opt.Bool())
		}
	}
	for _, unsupported := range []string{"frequency_penalty", "presence_penalty", "logprobs", "top_logprobs", "response_format", "user", "store", "metadata", "reasoning_effort", "parallel_tool_calls"} {
		if x.Wire.Get(unsupported).Exists() {
			_ = x.Wire.Delete(unsupported)
			x.AuditLossy("$."+unsupported, unsupported+" is not documented on Hunyuan OpenAI-compatible Chat Completions")
		}
	}
	return nil
}

func applyTokenHubChatLimits(x *structure.Exchange) error {
	model := strings.ToLower(strings.TrimSpace(x.Call.Model))
	cfg := x.Canonical.Get("ext.ReasoningConfig")

	if stops := x.Wire.Get("stop"); stops.IsArray() && len(stops.Array()) > 4 {
		arr := stops.Array()
		trimmed := make([]json.RawMessage, 4)
		for i := range 4 {
			trimmed[i] = json.RawMessage(arr[i].Raw)
		}
		_ = x.Wire.Set("stop", trimmed)
		x.AuditLossy("$.stop", "truncated stop to 4 items on TokenHub (doc-1823-135872)")
	}

	thinkingOn := false
	mode := strings.ToLower(strings.TrimSpace(cfg.Get("mode").String()))
	budget := cfg.Get("budgetTokens").Int()
	re := x.Wire.Get("reasoning_effort").String()

	if th := x.Canonical.Get("providerOptions.tokenhub.thinking"); th.IsObject() {
		thMap := map[string]any{}
		_ = json.Unmarshal([]byte(th.Raw), &thMap)
		tStr, _ := thMap["type"].(string)
		if tStr != "enabled" && tStr != "disabled" && tStr != "adaptive" {
			tStr = "enabled"
			thMap["type"] = tStr
		}
		thinkingOn = tStr != "disabled"
		_ = x.Wire.Set("thinking", thMap)
	} else if mode == "disabled" || (cfg.Get("enabled").IsBool() && !cfg.Get("enabled").Bool()) || re == "none" {
		_ = x.Wire.Delete("reasoning_effort")
		re = ""
		_ = x.Wire.Set("thinking", map[string]any{"type": "disabled"})
	} else if budget > 0 {
		thinkingOn = true
		_ = x.Wire.Set("thinking", map[string]any{"type": "enabled", "budget_tokens": budget})
	} else if mode == "enabled" || mode == "adaptive" {
		thinkingOn = true
		_ = x.Wire.Set("thinking", map[string]any{"type": mode})
	}

	if re != "" && re != "none" {
		thinkingOn = true
		switch re {
		case "minimal", "low":
			_ = x.Wire.Set("reasoning_effort", "low")
		case "medium":
			_ = x.Wire.Set("reasoning_effort", "medium")
		default:
			_ = x.Wire.Set("reasoning_effort", "high")
		}
	}

	if thinkingOn {
		if n := x.Wire.Get("n"); n.Type == gjson.Number && n.Int() != 1 {
			_ = x.Wire.Set("n", 1)
			x.AuditLossy("$.n", "TokenHub requires n=1 when thinking is enabled (doc-1823-135872)")
		}
		if isDeepSeekV4OrNewerModel(model) {
			if tc := x.Wire.Get("tool_choice"); (tc.Type == gjson.String && tc.Str == "required") || tc.IsObject() {
				_ = x.Wire.Set("tool_choice", "auto")
				x.AuditLossy("$.tool_choice", "TokenHub deepseek-v4+ rejects forced tool_choice while thinking is enabled")
			}
		}
	}

	if tl := x.Wire.Get("top_logprobs"); tl.Exists() {
		if !x.Wire.Get("logprobs").Bool() {
			_ = x.Wire.Delete("top_logprobs")
			x.AuditLossy("$.top_logprobs", "TokenHub requires logprobs=true when top_logprobs is set")
		} else if tl.Type == gjson.Number {
			if tl.Int() < 0 {
				_ = x.Wire.Set("top_logprobs", 0)
			} else if tl.Int() > 20 {
				_ = x.Wire.Set("top_logprobs", 20)
			}
		}
	}
	return nil
}

func applySiliconFlowChatLimits(x *structure.Exchange) error {
	model := strings.ToLower(strings.TrimSpace(x.Call.Model))
	cfg := x.Canonical.Get("ext.ReasoningConfig")

	effort := x.Wire.Get("reasoning_effort").String()
	if effort == "" {
		if r := x.Canonical.Get("reasoning").String(); r != "" && r != string(v4.LanguageModelCallOptionsReasoningProviderDefault) {
			effort = r
		} else {
			effort = cfg.Get("effort").String()
		}
	}
	var budget int64
	if b := x.Canonical.Get("providerOptions.siliconflow.thinking_budget"); b.Type == gjson.Number && b.Int() > 0 {
		budget = b.Int()
	} else if b := cfg.Get("budgetTokens"); b.Type == gjson.Number && b.Int() > 0 {
		budget = b.Int()
	}
	mode := strings.ToLower(strings.TrimSpace(cfg.Get("mode").String()))
	hasTools := x.Wire.Get("tools").IsArray() && len(x.Wire.Get("tools").Array()) > 0

	supportsEffort := isDeepSeekV4OrNewerModel(model) || isCNGLMAtLeast(model, 5, 2)
	enabledFalse := cfg.Get("enabled").IsBool() && !cfg.Get("enabled").Bool()
	if mode == "disabled" || enabledFalse || effort == "none" || (strings.Contains(model, "deepseek-v3.1") && hasTools && budget == 0 && effort == "") {
		_ = x.Wire.Delete("reasoning_effort")
		_ = x.Wire.Delete("thinking_budget")
		_ = x.Wire.Set("enable_thinking", false)
	} else if budget > 0 {
		clamped := min(max(budget, 128), 32768)
		if clamped != budget {
			x.AuditTransformed("$.thinking_budget", "clamped SiliconFlow thinking_budget into [128, 32768] (SFC:3223-3229)")
		}
		_ = x.Wire.Set("enable_thinking", true)
		_ = x.Wire.Set("thinking_budget", clamped)
		if !supportsEffort {
			_ = x.Wire.Delete("reasoning_effort")
		}
	} else if effort != "" {
		_ = x.Wire.Set("enable_thinking", true)
		if supportsEffort {
			if effort == "max" || effort == "xhigh" {
				_ = x.Wire.Set("reasoning_effort", "max")
			} else {
				_ = x.Wire.Set("reasoning_effort", "high")
			}
		} else {
			_ = x.Wire.Delete("reasoning_effort")
			_ = x.Wire.Set("thinking_budget", dashscopeBudgetForEffort(effort))
		}
	} else if mode == "enabled" || mode == "adaptive" {
		_ = x.Wire.Delete("reasoning_effort")
		_ = x.Wire.Set("enable_thinking", true)
	}

	if mc := x.Wire.Get("max_completion_tokens"); mc.Type == gjson.Number {
		if !x.Wire.Get("max_tokens").Exists() {
			_ = x.Wire.Set("max_tokens", mc.Int())
		}
		_ = x.Wire.Delete("max_completion_tokens")
	}
	if stops := x.Wire.Get("stop"); stops.IsArray() && len(stops.Array()) > 4 {
		arr := stops.Array()
		trimmed := make([]json.RawMessage, 4)
		for i := range 4 {
			trimmed[i] = json.RawMessage(arr[i].Raw)
		}
		_ = x.Wire.Set("stop", trimmed)
		x.AuditLossy("$.stop", "truncated stop sequences to SiliconFlow maxItems 4")
	}
	if t := x.Wire.Get("temperature"); t.Type == gjson.Number {
		if t.Float() < 0 {
			_ = x.Wire.Set("temperature", 0.0)
		} else if t.Float() > 2 {
			_ = x.Wire.Set("temperature", 2.0)
		}
	}
	if p := x.Wire.Get("top_p"); p.Type == gjson.Number {
		if p.Float() < 0 {
			_ = x.Wire.Set("top_p", 0.0)
		} else if p.Float() > 1 {
			_ = x.Wire.Set("top_p", 1.0)
		}
	}
	if fp := x.Wire.Get("frequency_penalty"); fp.Type == gjson.Number {
		if fp.Float() < -2 {
			_ = x.Wire.Set("frequency_penalty", -2.0)
		} else if fp.Float() > 2 {
			_ = x.Wire.Set("frequency_penalty", 2.0)
		}
	}
	for _, extKey := range []string{"min_p", "top_k", "prefix", "suffix"} {
		if opt := x.Canonical.Get("providerOptions.siliconflow." + extKey); opt.Exists() && opt.Type != gjson.Null {
			_ = x.Wire.SetRaw(extKey, []byte(opt.Raw))
		}
	}
	for _, unsupported := range []string{"presence_penalty", "seed", "logprobs", "top_logprobs", "parallel_tool_calls", "user", "store", "metadata", "web_search_options", "repetition_penalty"} {
		if x.Wire.Get(unsupported).Exists() {
			_ = x.Wire.Delete(unsupported)
			x.AuditLossy("$."+unsupported, unsupported+" is not documented or ignored on SiliconFlow Chat Completions")
		}
	}
	return nil
}

func isInfiniAIThinkingTypeOnlyModel(bare string) bool {
	return strings.HasPrefix(bare, "glm-") ||
		strings.HasPrefix(bare, "kimi-") ||
		strings.HasPrefix(bare, "deepseek-") ||
		strings.HasPrefix(bare, "mimo-") ||
		isCNMiniMaxMAtLeast(bare, 3)
}

func isInfiniAIRejectsThinkingDisabledModel(bare string) bool {
	return isCNGLMAtLeast(bare, 5, 3) ||
		strings.HasPrefix(bare, "kimi-k2.7-code")
}

func fitsInfiniAIChatEndpoint(body []byte) bool {
	return fitsInfiniAIChatEndpointGJSON(gjson.ParseBytes(body))
}

func fitsInfiniAIChatEndpointGJSON(doc gjson.Result) bool {
	if doc.Get("max_tokens").Exists() && doc.Get("max_completion_tokens").Exists() {
		return false
	}
	if n := doc.Get("n"); n.Type == gjson.Number && n.Int() != 1 {
		return false
	}
	if doc.Get("stop").Type == gjson.String {
		return false
	}
	bare := strings.ToLower(strings.TrimSpace(doc.Get("model").String()))
	if idx := strings.LastIndexByte(bare, '/'); idx >= 0 {
		bare = bare[idx+1:]
	}
	if isInfiniAIRejectsThinkingDisabledModel(bare) && strings.EqualFold(doc.Get("thinking.type").String(), "disabled") {
		return false
	}
	if strings.HasPrefix(bare, "qwen3.8-max") && doc.Get("reasoning_effort").Exists() && doc.Get("thinking_budget").Exists() {
		return false
	}
	if isInfiniAIThinkingTypeOnlyModel(bare) && doc.Get("reasoning_effort").Exists() {
		return false
	}
	return true
}

func applyInfiniAIChatLimits(x *structure.Exchange) error {
	model := strings.ToLower(strings.TrimSpace(x.Call.Model))
	bare := model
	if idx := strings.LastIndexByte(bare, '/'); idx >= 0 {
		bare = bare[idx+1:]
	}
	cfg := x.Canonical.Get("ext.ReasoningConfig")

	if x.Wire.Get("max_tokens").Exists() && x.Wire.Get("max_completion_tokens").Exists() {
		_ = x.Wire.Delete("max_tokens")
	}
	if n := x.Wire.Get("n"); n.Type == gjson.Number && n.Int() != 1 {
		_ = x.Wire.Set("n", 1)
		x.AuditLossy("$.n", "Infini-AI Chat Completions fixes n at 1")
	}
	if st := x.Wire.Get("stop"); st.Type == gjson.String {
		_ = x.Wire.Set("stop", []string{st.Str})
	}

	var budget int64
	if b := x.Canonical.Get("providerOptions.infiniai.thinking_budget"); b.Type == gjson.Number && b.Int() > 0 {
		budget = b.Int()
	} else if b := x.Canonical.Get("providerOptions.alibaba.thinking_budget"); b.Type == gjson.Number && b.Int() > 0 {
		budget = b.Int()
	} else if b := cfg.Get("budgetTokens"); b.Type == gjson.Number && b.Int() > 0 {
		budget = b.Int()
	}
	if strings.HasPrefix(bare, "qwen") && budget > 0 {
		_ = x.Wire.Set("thinking_budget", budget)
		if x.Wire.Get("reasoning_effort").Exists() {
			_ = x.Wire.Delete("reasoning_effort")
			x.AuditLossy("$.reasoning_effort", "Infini-AI Qwen thinking_budget and reasoning_effort are mutually exclusive; kept thinking_budget")
		}
	}

	if isInfiniAIThinkingTypeOnlyModel(bare) {
		eff := strings.ToLower(strings.TrimSpace(x.Wire.Get("reasoning_effort").String()))
		mode := strings.ToLower(strings.TrimSpace(cfg.Get("mode").String()))
		disabled := mode == "disabled" || (cfg.Get("enabled").IsBool() && !cfg.Get("enabled").Bool())
		if eff != "" {
			_ = x.Wire.Delete("reasoning_effort")
			thType := "enabled"
			if eff == "none" || disabled {
				thType = "disabled"
			} else if isCNMiniMaxMAtLeast(bare, 3) {
				thType = "adaptive"
			}
			_ = x.Wire.Set("thinking", map[string]any{"type": thType})
			x.AuditTransformed("$.reasoning_effort", "mapped reasoning_effort to thinking.type="+thType+" on Infini-AI "+bare)
		} else if !x.Wire.Get("thinking").IsObject() && (mode == "enabled" || mode == "adaptive" || disabled) {
			thType := mode
			if disabled {
				thType = "disabled"
			} else if thType == "adaptive" && !isCNMiniMaxMAtLeast(bare, 3) {
				thType = "enabled"
			}
			_ = x.Wire.Set("thinking", map[string]any{"type": thType})
		}
	}

	if isInfiniAIRejectsThinkingDisabledModel(bare) && strings.EqualFold(x.Wire.Get("thinking.type").String(), "disabled") {
		_ = x.Wire.Delete("thinking")
		x.AuditLossy("$.thinking", "Infini-AI "+bare+" rejects thinking.type=disabled")
	}

	if isCNKimiKAtLeast(bare, 3) {
		if x.Wire.Get("temperature").Exists() && x.Wire.Get("temperature").Float() != 1.0 {
			_ = x.Wire.Set("temperature", 1.0)
			x.AuditLossy("$.temperature", "Infini-AI kimi-k3+ requires temperature=1.0")
		}
		if x.Wire.Get("top_p").Exists() && x.Wire.Get("top_p").Float() != 0.95 {
			_ = x.Wire.Set("top_p", 0.95)
			x.AuditLossy("$.top_p", "Infini-AI kimi-k3+ requires top_p=0.95")
		}
		for _, pen := range []string{"presence_penalty", "frequency_penalty"} {
			if x.Wire.Get(pen).Exists() {
				_ = x.Wire.Delete(pen)
				x.AuditLossy("$."+pen, "Infini-AI kimi-k3+ rejects non-zero "+pen)
			}
		}
		if x.Wire.Get("tool_choice").IsObject() {
			_ = x.Wire.Set("tool_choice", "auto")
			x.AuditLossy("$.tool_choice", "Infini-AI kimi-k3+ rejects object tool_choice when thinking is enabled")
		}
	}
	if strings.Contains(bare, "deepseek-v4-pro") && x.Wire.Get("tool_choice").IsObject() {
		_ = x.Wire.Set("tool_choice", "auto")
		x.AuditLossy("$.tool_choice", "Infini-AI deepseek-v4-pro has known 500 on object tool_choice; downgraded to auto")
	}
	if strings.Contains(bare, "kimi-k2.7-code") && x.Wire.Get("tool_choice").String() == "required" {
		_ = x.Wire.Set("tool_choice", "auto")
		x.AuditLossy("$.tool_choice", "Infini-AI kimi-k2.7-code does not support tool_choice required")
	}
	return nil
}

func applyPPIOChatLimits(x *structure.Exchange) error {
	model := strings.ToLower(strings.TrimSpace(x.Call.Model))

	if mc := x.Wire.Get("max_completion_tokens"); mc.Type == gjson.Number {
		if !x.Wire.Get("max_tokens").Exists() {
			_ = x.Wire.Set("max_tokens", mc.Int())
		}
		_ = x.Wire.Delete("max_completion_tokens")
	}
	if !x.Wire.Get("max_tokens").Exists() {
		_ = x.Wire.Set("max_tokens", 4096)
	}
	if st := x.Wire.Get("stop"); st.IsArray() {
		arr := st.Array()
		if len(arr) == 0 {
			_ = x.Wire.Delete("stop")
		} else {
			_ = x.Wire.Set("stop", arr[0].String())
			if len(arr) > 1 {
				x.AuditLossy("$.stop", "PPIO Chat Completions stop accepts string | null only; kept first stop sequence")
			}
		}
	}
	if n := x.Wire.Get("n"); n.Type == gjson.Number {
		if n.Int() < 1 {
			_ = x.Wire.Set("n", 1)
		} else if n.Int() >= 128 {
			_ = x.Wire.Set("n", 127)
			x.AuditLossy("$.n", "clamped n >= 128 to 127 on PPIO Chat Completions")
		}
	}
	if strings.Contains(model, "deepseek-r1-turbo") && !x.Wire.Get("separate_reasoning").Exists() {
		_ = x.Wire.Set("separate_reasoning", true)
	}
	if isCNGLMAtLeast(model, 5, 3) && x.Wire.Get("thinking.type").String() == "disabled" {
		_ = x.Wire.Delete("thinking")
		x.AuditLossy("$.thinking", "PPIO GLM-5.3+ rejects thinking.type=disabled (ppio.com/docs/model/llm-thinking-mode)")
	}
	return nil
}

var qianfanDropTopLevel = []string{
	"n", "logprobs", "top_logprobs", "logit_bias", "audio", "modalities",
	"prediction", "service_tier", "store", "functions", "function_call",
	"safety_identifier", "prompt_cache_key", "prompt_cache_retention",
}

func fitsQianfanChatEndpoint(body []byte) bool {
	return fitsQianfanChatEndpointGJSON(gjson.ParseBytes(body))
}

func fitsQianfanChatEndpointGJSON(doc gjson.Result) bool {
	for _, k := range qianfanDropTopLevel {
		if v := doc.Get(k); v.Exists() && v.Type != gjson.Null {
			return false
		}
	}
	if doc.Get("web_search_options").Exists() || (doc.Get("max_tokens").Exists() && doc.Get("max_completion_tokens").Exists()) {
		return false
	}
	if sd := doc.Get("seed"); sd.Type == gjson.Number && (sd.Int() <= 0 || sd.Int() >= math.MaxInt32) {
		return false
	}
	if st := doc.Get("stop"); st.Exists() && st.Type != gjson.Null {
		if !st.IsArray() || len(st.Array()) == 0 || len(st.Array()) > 4 {
			return false
		}
		for _, item := range st.Array() {
			if item.Type != gjson.String || item.Str == "" || utf8.RuneCountInString(item.Str) > 20 {
				return false
			}
		}
	}
	reasoningKnobs := 0
	for _, rk := range []string{"thinking", "enable_thinking", "thinking_budget", "reasoning_effort"} {
		if v := doc.Get(rk); v.Exists() && v.Type != gjson.Null {
			reasoningKnobs++
		}
	}
	if reasoningKnobs > 1 {
		return false
	}
	msgs := doc.Get("messages").Array()
	acceptsDeveloper := AcceptsDeveloperRole(qianfanChatEndpoint, doc.Get("model").String())
	if len(msgs) > 0 {
		for _, m := range msgs {
			if !acceptsDeveloper && m.Get("role").String() == "developer" {
				return false
			}
			for _, p := range m.Get("content").Array() {
				switch p.Get("type").String() {
				case "input_audio", "file":
					return false
				case "image_url":
					u := p.Get("image_url.url").String()
					if (strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")) && len(u) > 1024 {
						return false
					}
				}
			}
		}
		last := msgs[len(msgs)-1]
		if last.Get("role").String() == "user" {
			if txt := qianfanMessageText(last.Get("content")); strings.TrimSpace(txt) == "" && !qianfanHasNonTextPart(last.Get("content")) {
				return false
			}
		}
	}
	return true
}

func qianfanMessageText(content gjson.Result) string {
	if content.Type == gjson.String {
		return content.Str
	}
	var b strings.Builder
	for _, p := range content.Array() {
		if p.Get("type").String() == "text" {
			b.WriteString(p.Get("text").String())
		}
	}
	return b.String()
}

func qianfanHasNonTextPart(content gjson.Result) bool {
	for _, p := range content.Array() {
		if t := p.Get("type").String(); t != "" && t != "text" {
			return true
		}
	}
	return false
}

func applyQianfanChatLimits(x *structure.Exchange) error {

	msgs := x.Wire.Get("messages").Array()
	acceptsDeveloper := AcceptsDeveloperRole(x.Call.Endpoint, x.Call.Model)
	if len(msgs) > 0 {
		rewroteMessages := false
		outMsgs := make([]json.RawMessage, 0, len(msgs))
		for i, m := range msgs {
			rawMsg := []byte(m.Raw)
			if !acceptsDeveloper && m.Get("role").String() == "developer" {
				w := &structure.Wire{Body: rawMsg}
				_ = w.Set("role", "system")
				rawMsg = w.Bytes()
				rewroteMessages = true
				x.AuditTransformed("$.messages[].role", "mapped developer role to system for Baidu Qianfan V2")
			}
			for _, p := range m.Get("content").Array() {
				switch p.Get("type").String() {
				case "input_audio":
					return &structure.UnsupportedError{
						Field:  "messages[].content[].input_audio",
						Reason: "Baidu Qianfan V2 Chat Completions does not support input_audio parts",
					}
				case "file":
					return &structure.UnsupportedError{
						Field:  "messages[].content[].file",
						Reason: "Baidu Qianfan V2 Chat Completions does not support file content parts",
					}
				case "image_url":
					u := p.Get("image_url.url").String()
					if (strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")) && len(u) > 1024 {
						return &structure.UnsupportedError{
							Field:  "messages[].content[].image_url.url",
							Reason: "Baidu Qianfan V2 requires HTTP(S) image_url.url <= 1024 bytes",
						}
					}
				}
			}
			if i == len(msgs)-1 && gjson.GetBytes(rawMsg, "role").String() == "user" {
				c := gjson.GetBytes(rawMsg, "content")
				if strings.TrimSpace(qianfanMessageText(c)) == "" && !qianfanHasNonTextPart(c) {
					return &structure.UnsupportedError{
						Field:  "messages[-1].content",
						Reason: "Baidu Qianfan V2 rejects empty or whitespace-only final user messages",
					}
				}
			}
			outMsgs = append(outMsgs, rawMsg)
		}
		if rewroteMessages {
			if err := x.Wire.Set("messages", outMsgs); err != nil {
				return err
			}
		}
	}

	for _, k := range qianfanDropTopLevel {
		if v := x.Wire.Get(k); v.Exists() && v.Type != gjson.Null {
			_ = x.Wire.Delete(k)
			x.AuditLossy("$."+k, "omitted unsupported field on Baidu Qianfan V2 Chat Completions")
		} else if v.Exists() {
			_ = x.Wire.Delete(k)
		}
	}

	if mct := x.Wire.Get("max_completion_tokens"); mct.Type == gjson.Number {
		if !x.Wire.Get("max_tokens").Exists() {
			_ = x.Wire.Set("max_tokens", mct.Int())
		}
		_ = x.Wire.Delete("max_completion_tokens")
		x.AuditTransformed("$.max_completion_tokens", "mapped max_completion_tokens to max_tokens for Baidu Qianfan V2")
	} else if mct.Exists() {
		_ = x.Wire.Delete("max_completion_tokens")
	}
	if mt := x.Wire.Get("max_tokens"); mt.Type == gjson.Number && mt.Int() < 2 {
		_ = x.Wire.Set("max_tokens", 2)
		x.AuditTransformed("$.max_tokens", "raised max_tokens < 2 to 2 for Baidu Qianfan V2")
	}

	if st := x.Wire.Get("stop"); st.Exists() && st.Type != gjson.Null {
		var seqs []string
		if st.Type == gjson.String {
			if st.Str != "" {
				seqs = []string{st.Str}
			}
		} else if st.IsArray() {
			for _, item := range st.Array() {
				if item.Type == gjson.String && item.Str != "" {
					seqs = append(seqs, item.Str)
				}
			}
		}
		if len(seqs) > 4 {
			seqs = seqs[:4]
			x.AuditLossy("$.stop", "truncated stop sequences to Baidu Qianfan V2 maxItems 4")
		}
		truncatedRune := false
		for i, s := range seqs {
			if utf8.RuneCountInString(s) > 20 {
				seqs[i] = string([]rune(s)[:20])
				truncatedRune = true
			}
		}
		if truncatedRune {
			x.AuditTransformed("$.stop", "truncated stop sequence items to 20 Unicode characters for Baidu Qianfan V2")
		}
		if len(seqs) == 0 {
			_ = x.Wire.Delete("stop")
		} else if err := x.Wire.Set("stop", seqs); err != nil {
			return err
		}
	}

	// 5. seed ∈ (0, 2147483647)
	if sd := x.Wire.Get("seed"); sd.Type == gjson.Number {
		v := sd.Int()
		if v <= 0 || v >= math.MaxInt32 {
			folded := (int64(int32(uint32(v)^uint32(v>>32))) & (math.MaxInt32 - 2)) + 1
			_ = x.Wire.Set("seed", folded)
			x.AuditTransformed("$.seed", "folded seed into (0, 2147483647) for Baidu Qianfan V2")
		}
	}

	// 6. web_search_options -> web_search: {"enable": true, "enable_citation": true}
	if x.Wire.Get("web_search_options").Exists() {
		_ = x.Wire.Delete("web_search_options")
		if err := x.Wire.Set("web_search", map[string]bool{"enable": true, "enable_citation": true}); err != nil {
			return err
		}
		x.AuditTransformed("$.web_search_options", "rewrote web_search_options to web_search for Baidu Qianfan V2")
	}

	for _, key := range []string{"penalty_score", "repetition_penalty", "web_search", "plugins", "plugin_options", "thinking", "enable_thinking", "thinking_budget"} {
		if opt := x.Canonical.Get("providerOptions.qianfan." + key); opt.Exists() && opt.Type != gjson.Null {
			if err := x.Wire.SetRaw(key, []byte(opt.Raw)); err != nil {
				return err
			}
		}
	}

	cfg := x.Canonical.Get("ext.ReasoningConfig")
	if !x.Wire.Get("thinking").Exists() && !x.Wire.Get("enable_thinking").Exists() && !x.Wire.Get("thinking_budget").Exists() {
		if b := cfg.Get("budgetTokens"); b.Type == gjson.Number && b.Int() > 0 {
			_ = x.Wire.Delete("reasoning_effort")
			_ = x.Wire.Set("thinking_budget", max(b.Int(), int64(100)))
		} else if strings.EqualFold(cfg.Get("mode").String(), "disabled") || (cfg.Get("enabled").IsBool() && !cfg.Get("enabled").Bool()) || x.Wire.Get("reasoning_effort").String() == "none" {
			_ = x.Wire.Delete("reasoning_effort")
			_ = x.Wire.Set("enable_thinking", false)
		}
	}
	if tb := x.Wire.Get("thinking_budget"); tb.Type == gjson.Number && tb.Int() < 100 {
		_ = x.Wire.Set("thinking_budget", 100)
	}
	kept := ""
	for _, rk := range []string{"thinking", "thinking_budget", "enable_thinking", "reasoning_effort"} {
		if v := x.Wire.Get(rk); v.Exists() && v.Type != gjson.Null {
			if kept == "" {
				kept = rk
			} else {
				_ = x.Wire.Delete(rk)
				x.AuditLossy("$."+rk, "Baidu Qianfan V2 accepts at most one reasoning control field; kept "+kept)
			}
		}
	}
	return nil
}
