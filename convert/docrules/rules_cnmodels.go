// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package docrules

import (
	"errors"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
)

func init() {
	Register(deepseekDocRules()...)
	Register(moonshotDocRules()...)
	Register(zhipuDocRules()...)
	Register(minimaxDocRules()...)
	Register(qianfanDocRules()...)
}

func cnModelName(body gjson.Result) string {
	m := strings.ToLower(strings.TrimSpace(body.Get("model").String()))
	if idx := strings.LastIndexByte(m, '/'); idx >= 0 {
		m = m[idx+1:]
	}
	return m
}

func isDeepSeekReasoner(model string) bool {
	return model == "deepseek-reasoner" || strings.HasPrefix(model, "deepseek-reasoner-") ||
		model == "deepseek-r1" || strings.HasPrefix(model, "deepseek-r1-") || strings.HasPrefix(model, "deepseek-r1:")
}

func cnStopMaxItems(maxItems int, allowString bool) func(Request) error {
	return func(r Request) error {
		s := r.Body.Get("stop")
		if !s.Exists() || s.Type == gjson.Null {
			return nil
		}
		if allowString && s.Type == gjson.String {
			if s.String() == "" {
				return errors.New("stop string must not be empty")
			}
			return nil
		}
		if !s.IsArray() {
			return fmt.Errorf("stop must be an array, got %s", s.Type)
		}
		items := s.Array()
		if len(items) > maxItems {
			return fmt.Errorf("stop array has %d items, max %d", len(items), maxItems)
		}
		for i, it := range items {
			if it.Type != gjson.String {
				return fmt.Errorf("stop[%d] is not a string", i)
			}
		}
		return nil
	}
}

func cnNumberAboveZeroTo(field string, upper float64) func(Request) error {
	return func(r Request) error {
		v := r.Body.Get(field)
		if !v.Exists() || v.Type == gjson.Null {
			return nil
		}
		if v.Type != gjson.Number || v.Float() <= 0 || v.Float() > upper {
			return fmt.Errorf("%s %s outside (0, %v]", field, v.Raw, upper)
		}
		return nil
	}
}

func deepseekDocRules() []Rule {
	chatEndpoints := []string{DeepSeekChat, DeepSeekChatBeta}
	allEndpoints := []string{DeepSeekChat, DeepSeekChatBeta, DeepSeekMessages}
	stop17 := oaiRepeat(`{"model":"deepseek-chat","messages":[`+oaiExUser+`],"stop":[`, `"END"`, `]}`, 17)
	return []Rule{
		oaiRule(
			"deepseek.chat.stop_max_items",
			"https://api-docs.deepseek.com/api/create-chat-completion",
			"Up to 16 sequences where the API will stop generating further tokens.",
			chatEndpoints,
			cnStopMaxItems(16, true),
			oaiOn(DeepSeekChat, `{"model":"deepseek-chat","messages":[`+oaiExUser+`],"stop":["END-1","END-2"]}`),
			oaiOn(DeepSeekChat, stop17),
		),
		oaiRule(
			"deepseek.shared.max_tokens_range",
			"https://api-docs.deepseek.com/api/create-chat-completion",
			"The value must be between 1 and 384K (393216).",
			allEndpoints,
			func(r Request) error {
				for _, name := range []string{"max_tokens", "max_completion_tokens"} {
					v := r.Body.Get(name)
					if !v.Exists() || v.Type == gjson.Null {
						continue
					}
					if v.Type != gjson.Number || v.Int() < 1 || v.Int() > 393216 {
						return fmt.Errorf("%s %s outside [1, 393216]", name, v.Raw)
					}
				}
				return nil
			},
			oaiOn(DeepSeekChat, `{"model":"deepseek-chat","messages":[`+oaiExUser+`],"max_tokens":4096}`),
			oaiOn(DeepSeekChat, `{"model":"deepseek-chat","messages":[`+oaiExUser+`],"max_tokens":500000}`),
		),
		oaiRule(
			"deepseek.chat.top_p_range",
			"https://api-docs.deepseek.com/api/create-chat-completion",
			"The value must be greater than 0 and at most 1.",
			chatEndpoints,
			cnNumberAboveZeroTo("top_p", 1),
			oaiOn(DeepSeekChat, `{"model":"deepseek-chat","messages":[`+oaiExUser+`],"top_p":0.95}`),
			oaiOn(DeepSeekChat, `{"model":"deepseek-chat","messages":[`+oaiExUser+`],"top_p":0}`),
		),
		oaiRule(
			"deepseek.reasoner.no_sampling_params",
			"https://api-docs.deepseek.com/guides/thinking_mode",
			"Thinking mode does not support the temperature, presence_penalty, or frequency_penalty parameters.",
			allEndpoints,
			func(r Request) error {
				if !isDeepSeekReasoner(cnModelName(r.Body)) {
					return nil
				}
				for _, field := range []string{"temperature", "top_p", "presence_penalty", "frequency_penalty"} {
					if v := r.Body.Get(field); v.Exists() && v.Type != gjson.Null {
						return fmt.Errorf("deepseek-reasoner rejects sampling parameter %s", field)
					}
				}
				return nil
			},
			oaiOn(DeepSeekChat, `{"model":"deepseek-reasoner","messages":[`+oaiExUser+`]}`),
			oaiOn(DeepSeekChat, `{"model":"deepseek-reasoner","messages":[`+oaiExUser+`],"temperature":0.7}`),
		),
		oaiRule(
			"deepseek.reasoner.reasoning_content_turns",
			"https://api-docs.deepseek.com/guides/thinking_mode",
			"For requests carrying the tools parameter, the reasoning_content must be fully passed back in tool-call continuation turns; prior completed turns before the latest user message clear reasoning_content on deepseek-reasoner.",
			chatEndpoints,
			func(r Request) error {
				if !isDeepSeekReasoner(cnModelName(r.Body)) {
					return nil
				}
				msgs := r.Body.Get("messages")
				if !msgs.IsArray() {
					return nil
				}
				arr := msgs.Array()
				lastUserIdx := -1
				for i, m := range arr {
					if m.Get("role").String() == "user" {
						lastUserIdx = i
					}
				}
				for i, m := range arr {
					if m.Get("role").String() != "assistant" {
						continue
					}
					rc := m.Get("reasoning_content")
					if i < lastUserIdx && rc.Exists() && rc.Type != gjson.Null {
						return fmt.Errorf("messages[%d] before last user message must not carry reasoning_content on deepseek-reasoner", i)
					}
					if i > lastUserIdx && (rc.Type != gjson.String || rc.String() == "") {
						return fmt.Errorf("messages[%d] in tool-call continuation turn must carry non-empty reasoning_content on deepseek-reasoner", i)
					}
				}
				return nil
			},
			oaiOn(DeepSeekChat, `{"model":"deepseek-reasoner","messages":[{"role":"user","content":"u1"},{"role":"assistant","content":"a1"},{"role":"user","content":"u2"},{"role":"assistant","content":null,"reasoning_content":"step 1","tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c1","content":"ok"}]}`),
			[]Example{
				{Endpoint: DeepSeekChat, Body: `{"model":"deepseek-reasoner","messages":[{"role":"user","content":"u1"},{"role":"assistant","content":"a1","reasoning_content":"stale"},{"role":"user","content":"u2"}]}`},
				{Endpoint: DeepSeekChat, Body: `{"model":"deepseek-reasoner","messages":[{"role":"user","content":"u1"},{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c1","content":"ok"}]}`},
			},
		),
	}
}

func moonshotDocRules() []Rule {
	stop5 := oaiRepeat(`{"model":"kimi-k3","messages":[`+oaiExUser+`],"stop":[`, `"END"`, `]}`, 5)
	msgStop6 := oaiRepeat(`{"model":"kimi-k3","max_tokens":64,"messages":[`+oaiExUser+`],"stop_sequences":[`, `"END"`, `]}`, 6)
	return []Rule{
		oaiRule(
			"moonshot.chat.stop_max_items",
			"https://platform.moonshot.cn/docs/api/chat",
			"stop array accepts up to 4 items.",
			[]string{MoonshotChat},
			cnStopMaxItems(4, true),
			oaiOn(MoonshotChat, `{"model":"kimi-k3","messages":[`+oaiExUser+`],"stop":["END-1","END-2"]}`),
			oaiOn(MoonshotChat, stop5),
		),
		oaiRule(
			"moonshot.messages.stop_max_items",
			"https://platform.moonshot.cn/docs/api/messages#/components/schemas/MessagesRequest/properties/stop_sequences",
			"stop_sequences: maxItems 5",
			[]string{MoonshotMessages},
			func(r Request) error {
				s := r.Body.Get("stop_sequences")
				if !s.Exists() || s.Type == gjson.Null {
					return nil
				}
				if !s.IsArray() || len(s.Array()) > 5 {
					return errors.New("stop_sequences exceeds 5 items")
				}
				return nil
			},
			oaiOn(MoonshotMessages, `{"model":"kimi-k3","max_tokens":64,"messages":[`+oaiExUser+`],"stop_sequences":["A","B"]}`),
			oaiOn(MoonshotMessages, msgStop6),
		),
		oaiRule(
			"moonshot.kimi.fixed_sampling_params",
			"https://platform.moonshot.cn/docs/api/models-overview",
			"表中“固定”表示该参数不可修改：传入其他值会报错，建议不要显式传入。",
			[]string{MoonshotChat, MoonshotMessages},
			func(r Request) error {
				m := cnModelName(r.Body)
				if !strings.HasPrefix(m, "kimi-k2.5") && !strings.HasPrefix(m, "kimi-k2.6") && !strings.HasPrefix(m, "kimi-k2.7") && !strings.HasPrefix(m, "kimi-k3") {
					return nil
				}
				for _, field := range []string{"temperature", "top_p", "presence_penalty", "frequency_penalty"} {
					if v := r.Body.Get(field); v.Exists() && v.Type != gjson.Null {
						return fmt.Errorf("kimi model %s rejects explicit %s override", m, field)
					}
				}
				return nil
			},
			oaiOn(MoonshotChat, `{"model":"kimi-k2.5","messages":[`+oaiExUser+`]}`),
			oaiOn(MoonshotChat, `{"model":"kimi-k2.5","messages":[`+oaiExUser+`],"temperature":0.3}`),
		),
		oaiRule(
			"moonshot.kimi.thinking_controls",
			"https://platform.moonshot.cn/docs/api/models-overview",
			"K3 系列不支持 thinking,reasoning_effort 支持 low / high / max;kimi-k2.5 / kimi-k2.6 / kimi-k2.7-code 不支持 reasoning_effort,kimi-k2.7-code 传 thinking.type=disabled 会报错。",
			[]string{MoonshotChat},
			func(r Request) error {
				m := cnModelName(r.Body)
				switch {
				case strings.HasPrefix(m, "kimi-k2.5") || strings.HasPrefix(m, "kimi-k2.6"):
					if r.Body.Get("reasoning_effort").Exists() {
						return fmt.Errorf("%s does not accept reasoning_effort", m)
					}
					if t := r.Body.Get("thinking.type"); t.Exists() && t.String() != "enabled" && t.String() != "disabled" {
						return fmt.Errorf("invalid thinking.type %q", t.String())
					}
				case strings.HasPrefix(m, "kimi-k2.7"):
					if r.Body.Get("reasoning_effort").Exists() {
						return fmt.Errorf("%s does not accept reasoning_effort", m)
					}
					if t := r.Body.Get("thinking.type"); t.Exists() && t.String() != "enabled" {
						return fmt.Errorf("%s only accepts thinking.type=enabled", m)
					}
				case strings.HasPrefix(m, "kimi-k3"):
					if r.Body.Get("thinking").Exists() {
						return fmt.Errorf("%s does not accept thinking object", m)
					}
					if e := r.Body.Get("reasoning_effort"); e.Exists() {
						switch e.String() {
						case "low", "high", "max":
						default:
							return fmt.Errorf("%s reasoning_effort %q outside [low, high, max]", m, e.String())
						}
					}
				}
				return nil
			},
			[]Example{
				{Endpoint: MoonshotChat, Body: `{"model":"kimi-k2.5","messages":[` + oaiExUser + `],"thinking":{"type":"disabled"}}`},
				{Endpoint: MoonshotChat, Body: `{"model":"kimi-k3","messages":[` + oaiExUser + `],"reasoning_effort":"high"}`},
			},
			[]Example{
				{Endpoint: MoonshotChat, Body: `{"model":"kimi-k2.5","messages":[` + oaiExUser + `],"reasoning_effort":"high"}`},
				{Endpoint: MoonshotChat, Body: `{"model":"kimi-k3","messages":[` + oaiExUser + `],"thinking":{"type":"enabled"}}`},
			},
		),
	}
}

func zhipuDocRules() []Rule {
	stop5 := oaiRepeat(`{"model":"glm-5.3","messages":[`+oaiExUser+`],"stop":[`, `"END"`, `]}`, 5)
	return []Rule{
		oaiRule(
			"zhipu.chat.stop_max_items",
			"https://docs.bigmodel.cn/llms/api/llm-completion/chat-completions",
			"stop: array<string>, maxItems=4",
			[]string{ZhipuChat},
			cnStopMaxItems(4, true),
			oaiOn(ZhipuChat, `{"model":"glm-5.3","messages":[`+oaiExUser+`],"stop":["END-1","END-2"]}`),
			oaiOn(ZhipuChat, stop5),
		),
		oaiRule(
			"zhipu.chat.max_tokens_range",
			"https://docs.bigmodel.cn/llms/api/llm-completion/chat-completions",
			"max_tokens: integer, minimum=1, maximum=131072 (GLM-4.5 maximum 98304); Zhipu Chat schema uses max_tokens rather than max_completion_tokens.",
			[]string{ZhipuChat},
			func(r Request) error {
				if r.Body.Get("max_completion_tokens").Exists() {
					return errors.New("zhipu chat uses max_tokens, not max_completion_tokens")
				}
				v := r.Body.Get("max_tokens")
				if !v.Exists() || v.Type == gjson.Null {
					return nil
				}
				upper := int64(131072)
				if strings.HasPrefix(cnModelName(r.Body), "glm-4.5") {
					upper = 98304
				}
				if v.Type != gjson.Number || v.Int() < 1 || v.Int() > upper {
					return fmt.Errorf("max_tokens %s outside [1, %d]", v.Raw, upper)
				}
				return nil
			},
			oaiOn(ZhipuChat, `{"model":"glm-5.3","messages":[`+oaiExUser+`],"max_tokens":4096}`),
			[]Example{
				{Endpoint: ZhipuChat, Body: `{"model":"glm-5.3","messages":[` + oaiExUser + `],"max_tokens":200000}`},
				{Endpoint: ZhipuChat, Body: `{"model":"glm-4.5","messages":[` + oaiExUser + `],"max_tokens":120000}`},
			},
		),
		oaiRule(
			"zhipu.shared.temperature_range",
			"https://docs.bigmodel.cn/llms/api/llm-completion/chat-completions",
			"temperature: minimum=0, maximum=1",
			[]string{ZhipuChat, ZhipuMessages, ZhipuResponses},
			oaiNumberBetween("temperature", 0, 1),
			oaiOn(ZhipuChat, `{"model":"glm-5.3","messages":[`+oaiExUser+`],"temperature":0.8}`),
			oaiOn(ZhipuChat, `{"model":"glm-5.3","messages":[`+oaiExUser+`],"temperature":1.5}`),
		),
		oaiRule(
			"zhipu.shared.top_p_range",
			"https://docs.bigmodel.cn/llms/api/llm-completion/chat-completions",
			"top_p: minimum=0.01, maximum=1",
			[]string{ZhipuChat, ZhipuResponses},
			oaiNumberBetween("top_p", 0.01, 1),
			oaiOn(ZhipuChat, `{"model":"glm-5.3","messages":[`+oaiExUser+`],"top_p":0.95}`),
			oaiOn(ZhipuChat, `{"model":"glm-5.3","messages":[`+oaiExUser+`],"top_p":0.001}`),
		),
		oaiRule(
			"zhipu.chat.no_penalties",
			"https://docs.bigmodel.cn/llms/api/llm-completion/chat-completions",
			"Zhipu Chat Completions OpenAPI schema does not define presence_penalty or frequency_penalty.",
			[]string{ZhipuChat},
			func(r Request) error {
				for _, field := range []string{"presence_penalty", "frequency_penalty"} {
					if v := r.Body.Get(field); v.Exists() && v.Type != gjson.Null {
						return fmt.Errorf("zhipu chat does not accept %s", field)
					}
				}
				return nil
			},
			oaiOn(ZhipuChat, `{"model":"glm-5.3","messages":[`+oaiExUser+`]}`),
			oaiOn(ZhipuChat, `{"model":"glm-5.3","messages":[`+oaiExUser+`],"presence_penalty":0.5}`),
		),
		oaiRule(
			"zhipu.chat.thinking_type",
			"https://docs.bigmodel.cn/cn/guide/capabilities/thinking",
			"GLM-5.3 GLM-5.3-FLASH 不再支持关闭思考(thinking.type 传 disabled 将会报错),reasoning_effort 仅支持 max、high、low;仅 GLM-5.2 及以上支持 reasoning_effort。",
			[]string{ZhipuChat},
			func(r Request) error {
				m := cnModelName(r.Body)
				if t := r.Body.Get("thinking"); t.Exists() && t.Type != gjson.Null {
					typ := t.Get("type").String()
					if typ != "enabled" && typ != "disabled" {
						return fmt.Errorf("thinking.type %q must be enabled or disabled", typ)
					}
					if strings.HasPrefix(m, "glm-5.3") && typ == "disabled" {
						return fmt.Errorf("%s rejects thinking.type=disabled", m)
					}
				}
				if e := r.Body.Get("reasoning_effort"); e.Exists() && e.Type != gjson.Null {
					if !strings.HasPrefix(m, "glm-5.2") && !strings.HasPrefix(m, "glm-5.3") {
						return fmt.Errorf("%s does not support reasoning_effort", m)
					}
					if strings.HasPrefix(m, "glm-5.3") {
						switch e.String() {
						case "low", "high", "max":
						default:
							return fmt.Errorf("%s reasoning_effort %q outside [low, high, max]", m, e.String())
						}
					}
				}
				return nil
			},
			[]Example{
				{Endpoint: ZhipuChat, Body: `{"model":"glm-5.3","messages":[` + oaiExUser + `],"thinking":{"type":"enabled"},"reasoning_effort":"high"}`},
				{Endpoint: ZhipuChat, Body: `{"model":"glm-5","messages":[` + oaiExUser + `],"thinking":{"type":"disabled"}}`},
			},
			[]Example{
				{Endpoint: ZhipuChat, Body: `{"model":"glm-5.3","messages":[` + oaiExUser + `],"thinking":{"type":"disabled"}}`},
				{Endpoint: ZhipuChat, Body: `{"model":"glm-5","messages":[` + oaiExUser + `],"reasoning_effort":"high"}`},
			},
		),
	}
}

func minimaxDocRules() []Rule {
	chatEndpoints := []string{MiniMaxChat, MiniMaxChatV2}
	allEndpoints := []string{MiniMaxChat, MiniMaxChatV2, MiniMaxMessages}
	return []Rule{
		oaiRule(
			"minimax.shared.max_tokens_range",
			"https://platform.minimaxi.com/docs/api-reference/text-chat-openai",
			"max_completion_tokens / max_tokens: minimum=1, maximum=524288 (512K).",
			allEndpoints,
			func(r Request) error {
				for _, name := range []string{"max_tokens", "max_completion_tokens"} {
					v := r.Body.Get(name)
					if !v.Exists() || v.Type == gjson.Null {
						continue
					}
					if v.Type != gjson.Number || v.Int() < 1 || v.Int() > 524288 {
						return fmt.Errorf("%s %s outside [1, 524288]", name, v.Raw)
					}
				}
				return nil
			},
			oaiOn(MiniMaxChat, `{"model":"MiniMax-M3.1-Flash","messages":[`+oaiExUser+`],"max_completion_tokens":4096}`),
			oaiOn(MiniMaxChat, `{"model":"MiniMax-M3.1-Flash","messages":[`+oaiExUser+`],"max_completion_tokens":600000}`),
		),
		oaiRule(
			"minimax.chat.reasoning_split_and_thinking",
			"https://platform.minimaxi.com/docs/api-reference/text-openai-api",
			"reasoning_split: 为 true 时把 thinking 内容拆分到 reasoning_content 字段,MiniMax-M3.1-Flash 不支持设为 false;MiniMax-M3.1-Flash 强制开启 adaptive thinking,传入 disabled 或 reasoning_effort=none 返回 400。",
			chatEndpoints,
			func(r Request) error {
				m := cnModelName(r.Body)
				if strings.HasPrefix(m, "minimax-m") {
					if split := r.Body.Get("reasoning_split"); split.Exists() && !split.Bool() {
						return errors.New("reasoning_split must not be false on MiniMax reasoning models")
					}
				}
				if strings.HasPrefix(m, "minimax-m3.1-flash") {
					if r.Body.Get("service_tier").Exists() {
						return errors.New("MiniMax-M3.1-Flash does not support service_tier")
					}
					if t := r.Body.Get("thinking.type"); t.Exists() && t.String() != "adaptive" {
						return fmt.Errorf("MiniMax-M3.1-Flash thinking.type=%q, must be adaptive", t.String())
					}
					if e := r.Body.Get("reasoning_effort"); e.Exists() {
						switch e.String() {
						case "low", "medium", "high", "xhigh", "max":
						default:
							return fmt.Errorf("MiniMax-M3.1-Flash reasoning_effort %q outside [low..max]", e.String())
						}
					}
				} else if strings.HasPrefix(m, "minimax-m3") {
					if t := r.Body.Get("thinking.type"); t.Exists() && t.String() != "adaptive" && t.String() != "disabled" {
						return fmt.Errorf("MiniMax-M3 thinking.type=%q must be adaptive or disabled", t.String())
					}
				}
				return nil
			},
			oaiOn(MiniMaxChat, `{"model":"MiniMax-M3.1-Flash","messages":[`+oaiExUser+`],"reasoning_split":true,"thinking":{"type":"adaptive"},"reasoning_effort":"high"}`),
			[]Example{
				{Endpoint: MiniMaxChat, Body: `{"model":"MiniMax-M3.1-Flash","messages":[` + oaiExUser + `],"thinking":{"type":"disabled"}}`},
				{Endpoint: MiniMaxChat, Body: `{"model":"MiniMax-M3.1-Flash","messages":[` + oaiExUser + `],"reasoning_split":false}`},
			},
		),
		oaiRule(
			"minimax.shared.sampling_and_penalties",
			"https://platform.minimaxi.com/docs/api-reference/text-openai-api",
			"MiniMax-M3.1-Flash 和 MiniMax-M3 固定 temperature=1、top_p=0.95;旧版模型 temperature / top_p 范围 (0, 1];不支持 stop / stop_sequences、presence_penalty、frequency_penalty。",
			allEndpoints,
			func(r Request) error {
				for _, field := range []string{"stop", "stop_sequences", "presence_penalty", "frequency_penalty"} {
					if v := r.Body.Get(field); v.Exists() && v.Type != gjson.Null {
						return fmt.Errorf("minimax does not accept %s", field)
					}
				}
				m := cnModelName(r.Body)
				if strings.HasPrefix(m, "minimax-m3") {
					for _, field := range []string{"temperature", "top_p"} {
						if v := r.Body.Get(field); v.Exists() && v.Type != gjson.Null {
							return fmt.Errorf("%s fixes %s and omits overrides", m, field)
						}
					}
				}
				return nil
			},
			oaiOn(MiniMaxChat, `{"model":"MiniMax-M3.1-Flash","messages":[`+oaiExUser+`]}`),
			oaiOn(MiniMaxChat, `{"model":"MiniMax-M3.1-Flash","messages":[`+oaiExUser+`],"stop":["END"]}`),
		),
		oaiRule(
			"minimax.shared.tool_choice_auto_only",
			"https://platform.minimaxi.com/docs/api-reference/text-chat-anthropic",
			"tool_choice: 仅支持 auto,由模型自动判断是否调用工具。",
			allEndpoints,
			func(r Request) error {
				tc := r.Body.Get("tool_choice")
				if !tc.Exists() || tc.Type == gjson.Null {
					return nil
				}
				if tc.Type == gjson.String && tc.String() == "auto" {
					return nil
				}
				if tc.IsObject() && tc.Get("type").String() == "auto" {
					return nil
				}
				return fmt.Errorf("minimax tool_choice must be auto, got %s", tc.Raw)
			},
			[]Example{
				{Endpoint: MiniMaxChat, Body: `{"model":"MiniMax-M3.1-Flash","messages":[` + oaiExUser + `],"tools":[` + oaiExTool + `],"tool_choice":"auto"}`},
				{Endpoint: MiniMaxMessages, Body: `{"model":"MiniMax-M3.1-Flash","max_tokens":64,"messages":[` + oaiExUser + `],"tools":[{"name":"lookup_weather","input_schema":{"type":"object","properties":{}}}],"tool_choice":{"type":"auto"}}`},
			},
			[]Example{
				{Endpoint: MiniMaxChat, Body: `{"model":"MiniMax-M3.1-Flash","messages":[` + oaiExUser + `],"tools":[` + oaiExTool + `],"tool_choice":"required"}`},
				{Endpoint: MiniMaxMessages, Body: `{"model":"MiniMax-M3.1-Flash","max_tokens":64,"messages":[` + oaiExUser + `],"tools":[{"name":"lookup_weather","input_schema":{"type":"object","properties":{}}}],"tool_choice":{"type":"any"}}`},
			},
		),
		oaiRule(
			"minimax.messages.adaptive_thinking",
			"https://platform.minimaxi.com/docs/api-reference/text-anthropic-api",
			"MiniMax-M3.1-Flash 强制开启 thinking(type=adaptive),传入 disabled 或 enabled 返回 400;output_config.effort 可取 low、medium、high、xhigh、max。",
			[]string{MiniMaxMessages},
			func(r Request) error {
				m := cnModelName(r.Body)
				if t := r.Body.Get("thinking.type"); t.Exists() {
					if strings.HasPrefix(m, "minimax-m3.1-flash") && t.String() != "adaptive" {
						return fmt.Errorf("MiniMax-M3.1-Flash thinking.type=%q must be adaptive", t.String())
					}
					if strings.HasPrefix(m, "minimax-m3") && t.String() != "adaptive" && t.String() != "disabled" {
						return fmt.Errorf("MiniMax-M3 thinking.type=%q must be adaptive or disabled", t.String())
					}
				}
				if e := r.Body.Get("output_config.effort"); e.Exists() {
					switch e.String() {
					case "low", "medium", "high", "xhigh", "max":
					default:
						return fmt.Errorf("output_config.effort %q outside [low..max]", e.String())
					}
				}
				return nil
			},
			oaiOn(MiniMaxMessages, `{"model":"MiniMax-M3.1-Flash","max_tokens":1024,"messages":[`+oaiExUser+`],"thinking":{"type":"adaptive"},"output_config":{"effort":"high"}}`),
			oaiOn(MiniMaxMessages, `{"model":"MiniMax-M3.1-Flash","max_tokens":1024,"messages":[`+oaiExUser+`],"thinking":{"type":"disabled"}}`),
		),
	}
}

func qianfanDocRules() []Rule {
	endpoints := []string{QianfanChat}
	stop5 := oaiRepeat(`{"model":"ernie-4.5-8k-preview","messages":[`+oaiExUser+`],"stop":[`, `"END"`, `]}`, 5)
	return []Rule{
		oaiRule(
			"qianfan.chat.stop_array_and_length",
			"https://cloud.baidu.com/doc/qianfan-api/s/wmwbl48n4",
			"stop: 数组类型,最多4个元素,每个元素长度不超过20字符。",
			endpoints,
			func(r Request) error {
				s := r.Body.Get("stop")
				if !s.Exists() || s.Type == gjson.Null {
					return nil
				}
				if !s.IsArray() {
					return fmt.Errorf("qianfan stop must be an array, got %s", s.Type)
				}
				arr := s.Array()
				if len(arr) > 4 {
					return fmt.Errorf("qianfan stop has %d items, max 4", len(arr))
				}
				for i, it := range arr {
					if it.Type != gjson.String || len([]rune(it.String())) > 20 {
						return fmt.Errorf("qianfan stop[%d] exceeds 20 chars or is not a string", i)
					}
				}
				return nil
			},
			oaiOn(QianfanChat, `{"model":"ernie-4.5-8k-preview","messages":[`+oaiExUser+`],"stop":["END-1","END-2"]}`),
			[]Example{
				{Endpoint: QianfanChat, Body: stop5},
				{Endpoint: QianfanChat, Body: `{"model":"ernie-4.5-8k-preview","messages":[` + oaiExUser + `],"stop":"END"}`},
				{Endpoint: QianfanChat, Body: `{"model":"ernie-4.5-8k-preview","messages":[` + oaiExUser + `],"stop":["123456789012345678901"]}`},
			},
		),
		oaiRule(
			"qianfan.chat.max_tokens_single_and_min2",
			"https://cloud.baidu.com/doc/qianfan-api/s/wmwbl48n4",
			"max_tokens / max_completion_tokens: 至多发送其一,且下限为 2。",
			endpoints,
			func(r Request) error {
				mt := r.Body.Get("max_tokens")
				mct := r.Body.Get("max_completion_tokens")
				if mt.Exists() && mt.Type != gjson.Null && mct.Exists() && mct.Type != gjson.Null {
					return errors.New("qianfan chat must not send both max_tokens and max_completion_tokens")
				}
				for _, name := range []string{"max_tokens", "max_completion_tokens"} {
					v := r.Body.Get(name)
					if v.Exists() && v.Type != gjson.Null && (v.Type != gjson.Number || v.Int() < 2) {
						return fmt.Errorf("%s %s below minimum 2", name, v.Raw)
					}
				}
				return nil
			},
			oaiOn(QianfanChat, `{"model":"ernie-4.5-8k-preview","messages":[`+oaiExUser+`],"max_tokens":512}`),
			[]Example{
				{Endpoint: QianfanChat, Body: `{"model":"ernie-4.5-8k-preview","messages":[` + oaiExUser + `],"max_tokens":1}`},
				{Endpoint: QianfanChat, Body: `{"model":"ernie-4.5-8k-preview","messages":[` + oaiExUser + `],"max_tokens":64,"max_completion_tokens":64}`},
			},
		),
		oaiRule(
			"qianfan.chat.single_thinking_control",
			"https://cloud.baidu.com/doc/QIANFANWORKSHOP/s/Wm95lyynv",
			"不建议同时使用多个思维链控制参数(thinking、enable_thinking、thinking_budget、thinking_strategy、reasoning_effort 至多发出一个);ERNIE-5.5-Flash-Preview 不支持关闭思考。",
			endpoints,
			func(r Request) error {
				count := 0
				for _, k := range []string{"thinking", "enable_thinking", "thinking_budget", "thinking_strategy", "reasoning_effort"} {
					if v := r.Body.Get(k); v.Exists() && v.Type != gjson.Null {
						count++
					}
				}
				if count > 1 {
					return fmt.Errorf("qianfan chat has %d thinking controls, want at most 1", count)
				}
				m := cnModelName(r.Body)
				if strings.HasPrefix(m, "ernie-5.5-flash") {
					if t := r.Body.Get("thinking.type"); t.Exists() && t.String() != "enabled" {
						return errors.New("ernie-5.5-flash-preview rejects thinking.type!=enabled")
					}
				}
				return nil
			},
			[]Example{
				{Endpoint: QianfanChat, Body: `{"model":"qwen3-235b-a22b","messages":[` + oaiExUser + `],"enable_thinking":true}`},
				{Endpoint: QianfanChat, Body: `{"model":"ernie-5.5-flash-preview","messages":[` + oaiExUser + `],"thinking":{"type":"enabled"}}`},
			},
			[]Example{
				{Endpoint: QianfanChat, Body: `{"model":"qwen3-235b-a22b","messages":[` + oaiExUser + `],"enable_thinking":true,"reasoning_effort":"high"}`},
				{Endpoint: QianfanChat, Body: `{"model":"ernie-5.5-flash-preview","messages":[` + oaiExUser + `],"thinking":{"type":"disabled"}}`},
			},
		),
		oaiRule(
			"qianfan.chat.web_search_and_schema_fields",
			"https://cloud.baidu.com/doc/qianfan-api/s/wmwbl48n4",
			"web_search.search_number / reference_number 范围在 [1~28] 之间,ernie 系列不支持 search_mode;Chat 请求不支持 developer 角色与 OpenAI 专属的 service_tier / store / web_search_options 等字段。",
			endpoints,
			func(r Request) error {
				for _, k := range []string{"service_tier", "store", "web_search_options", "modalities", "audio", "n", "logprobs", "top_logprobs", "logit_bias"} {
					if v := r.Body.Get(k); v.Exists() && v.Type != gjson.Null {
						return fmt.Errorf("qianfan chat does not support %s", k)
					}
				}
				for i, msg := range r.Body.Get("messages").Array() {
					if msg.Get("role").String() == "developer" {
						return fmt.Errorf("messages[%d] uses unsupported role developer", i)
					}
				}
				ws := r.Body.Get("web_search")
				if ws.IsObject() {
					if strings.HasPrefix(cnModelName(r.Body), "ernie") && ws.Get("search_mode").Exists() {
						return errors.New("ernie models do not support web_search.search_mode")
					}
					for _, f := range []string{"search_number", "reference_number"} {
						if v := ws.Get(f); v.Exists() && (v.Type != gjson.Number || v.Int() < 1 || v.Int() > 28) {
							return fmt.Errorf("web_search.%s=%s outside [1, 28]", f, v.Raw)
						}
					}
				}
				return nil
			},
			oaiOn(QianfanChat, `{"model":"ernie-4.5-8k-preview","messages":[`+oaiExUser+`],"web_search":{"enable":true,"search_number":10}}`),
			[]Example{
				{Endpoint: QianfanChat, Body: `{"model":"ernie-4.5-8k-preview","messages":[` + oaiExUser + `],"web_search":{"enable":true,"search_mode":"required"}}`},
				{Endpoint: QianfanChat, Body: `{"model":"ernie-4.5-8k-preview","messages":[` + oaiExUser + `],"web_search":{"enable":true,"search_number":50}}`},
				{Endpoint: QianfanChat, Body: `{"model":"ernie-4.5-8k-preview","messages":[{"role":"developer","content":"sys"},` + oaiExUser + `]}`},
			},
		),
	}
}
