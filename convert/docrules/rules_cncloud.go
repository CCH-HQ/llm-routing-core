// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package docrules

import (
	"fmt"
	"math"
	"strings"

	"github.com/tidwall/gjson"
)

func init() {
	Register(dashscopeRules()...)
	Register(arkRules()...)
	Register(tencentRules()...)
	Register(aggregatorRules()...)
}

func dashscopeRules() []Rule {
	const (
		srcChat      = "https://docs.qwencloud.com/api-reference/chat/openai-chat"
		srcResponses = "https://docs.qwencloud.com/api-reference/chat/openai-responses"
		srcThinking  = "https://docs.qwencloud.com/developer-guides/text-generation/thinking"
		srcTools     = "https://docs.qwencloud.com/developer-guides/tool-calling/function-calling"
		srcOverview  = "https://docs.qwencloud.com/api-reference/toolkitframework/openai-compatible/overview"
		srcNative    = "https://docs.qwencloud.com/api-reference/chat/dashscope"
	)
	chatValid := Example{Endpoint: DashScopeChat, Body: `{"model":"qwen-plus","messages":[{"role":"user","content":"hi"}]}`}
	respValid := Example{Endpoint: DashScopeResponses, Body: `{"model":"qwen-plus","input":"hi"}`}
	nativeValid := Example{Endpoint: DashScopeNativeChat, Body: `{"model":"qwen-plus","input":{"messages":[{"role":"user","content":"hi"}]},"parameters":{"result_format":"message"}}`}

	return []Rule{
		{
			ID:        "dashscope.chat.temperature_below_two",
			Source:    srcChat,
			Quote:     "temperature: The value must be greater than or equal to 0 and less than 2.",
			Endpoints: []string{DashScopeChat, DashScopeResponses},
			Check: func(r Request) error {
				t := r.Body.Get("temperature")
				if !t.Exists() || t.Type == gjson.Null {
					return nil
				}
				if t.Type != gjson.Number || t.Float() < 0 || t.Float() >= 2 {
					return fmt.Errorf("temperature %s is outside [0, 2)", t.Raw)
				}
				return nil
			},
			Valid: []Example{
				chatValid,
				{Endpoint: DashScopeChat, Body: `{"model":"qwen-plus","temperature":0.7,"messages":[{"role":"user","content":"hi"}]}`},
			},
			Invalid: []Example{
				{Endpoint: DashScopeChat, Body: `{"model":"qwen-plus","temperature":2.0,"messages":[{"role":"user","content":"hi"}]}`},
				{Endpoint: DashScopeResponses, Body: `{"model":"qwen-plus","temperature":-0.1,"input":"hi"}`},
			},
		},
		{
			ID:        "dashscope.chat.top_p_half_open",
			Source:    srcChat,
			Quote:     "top_p: Value range: (0, 1.0]",
			Endpoints: []string{DashScopeChat, DashScopeResponses},
			Check: func(r Request) error {
				p := r.Body.Get("top_p")
				if !p.Exists() || p.Type == gjson.Null {
					return nil
				}
				if p.Type != gjson.Number || p.Float() <= 0 || p.Float() > 1 {
					return fmt.Errorf("top_p %s is outside (0, 1.0]", p.Raw)
				}
				return nil
			},
			Valid: []Example{
				chatValid,
				{Endpoint: DashScopeChat, Body: `{"model":"qwen-plus","top_p":0.95,"messages":[{"role":"user","content":"hi"}]}`},
			},
			Invalid: []Example{
				{Endpoint: DashScopeChat, Body: `{"model":"qwen-plus","top_p":0,"messages":[{"role":"user","content":"hi"}]}`},
				{Endpoint: DashScopeResponses, Body: `{"model":"qwen-plus","top_p":1.1,"input":"hi"}`},
			},
		},
		{
			ID:        "dashscope.chat.thinking_budget_no_reasoning_effort",
			Source:    srcChat,
			Quote:     "Cannot be set together with thinking_budget — setting both will cause an error.",
			Endpoints: []string{DashScopeChat},
			Check: func(r Request) error {
				tb := r.Body.Get("thinking_budget")
				re := r.Body.Get("reasoning_effort")
				if tb.Exists() && tb.Type != gjson.Null && re.Exists() && re.Type != gjson.Null {
					return fmt.Errorf("thinking_budget (%s) and reasoning_effort (%s) are both set", tb.Raw, re.Raw)
				}
				return nil
			},
			Valid: []Example{
				{Endpoint: DashScopeChat, Body: `{"model":"qwen-plus","enable_thinking":true,"thinking_budget":4096,"messages":[{"role":"user","content":"hi"}]}`},
			},
			Invalid: []Example{
				{Endpoint: DashScopeChat, Body: `{"model":"qwen-plus","enable_thinking":true,"thinking_budget":4096,"reasoning_effort":"medium","messages":[{"role":"user","content":"hi"}]}`},
			},
		},
		{
			ID:        "dashscope.chat.thinking_max_tokens",
			Source:    srcThinking,
			Quote:     "When thinking mode is enabled (`enable_thinking` is `true`), the valid range for the `max_tokens` parameter is `[1, 32768]`.",
			Endpoints: []string{DashScopeChat},
			Check: func(r Request) error {
				if !r.Body.Get("enable_thinking").Bool() {
					return nil
				}
				for _, k := range []string{"max_tokens", "max_completion_tokens"} {
					if v := r.Body.Get(k); v.Exists() && v.Type != gjson.Null {
						if v.Type != gjson.Number || v.Int() < 1 || v.Int() > 32768 {
							return fmt.Errorf("%s %s is outside [1, 32768] with enable_thinking=true", k, v.Raw)
						}
					}
				}
				return nil
			},
			Valid: []Example{
				{Endpoint: DashScopeChat, Body: `{"model":"qwen-plus","enable_thinking":true,"max_tokens":32768,"messages":[{"role":"user","content":"hi"}]}`},
			},
			Invalid: []Example{
				{Endpoint: DashScopeChat, Body: `{"model":"qwen-plus","enable_thinking":true,"max_tokens":65536,"messages":[{"role":"user","content":"hi"}]}`},
			},
		},
		{
			ID:        "dashscope.chat.thinking_tool_choice",
			Source:    srcTools,
			Quote:     "Thinking mode only supports `tool_choice` set to `\"auto\"` or `\"none\"`.",
			Endpoints: []string{DashScopeChat},
			Check: func(r Request) error {
				if !r.Body.Get("enable_thinking").Bool() {
					return nil
				}
				tc := r.Body.Get("tool_choice")
				if !tc.Exists() || tc.Type == gjson.Null {
					return nil
				}
				if tc.Type != gjson.String || (tc.Str != "auto" && tc.Str != "none") {
					return fmt.Errorf("tool_choice %s is not allowed when enable_thinking=true", tc.Raw)
				}
				return nil
			},
			Valid: []Example{
				{Endpoint: DashScopeChat, Body: `{"model":"qwen-plus","enable_thinking":true,"tool_choice":"auto","messages":[{"role":"user","content":"hi"}]}`},
			},
			Invalid: []Example{
				{Endpoint: DashScopeChat, Body: `{"model":"qwen-plus","enable_thinking":true,"tool_choice":{"type":"function","function":{"name":"lookup_weather"}},"messages":[{"role":"user","content":"hi"}]}`},
			},
		},
		{
			ID:        "dashscope.chat.no_web_search_options",
			Source:    srcOverview,
			Quote:     "`web_search_options` is not supported (use `enable_search` instead).",
			Endpoints: []string{DashScopeChat},
			Check: func(r Request) error {
				if v := r.Body.Get("web_search_options"); v.Exists() && v.Type != gjson.Null {
					return fmt.Errorf("web_search_options is not supported on DashScope")
				}
				return nil
			},
			Valid:   []Example{chatValid},
			Invalid: []Example{{Endpoint: DashScopeChat, Body: `{"model":"qwen-plus","web_search_options":{},"messages":[{"role":"user","content":"hi"}]}`}},
		},
		{
			ID:        "dashscope.chat.seed_int31",
			Source:    srcChat,
			Quote:     "seed: Valid values: [0, 2^31-1]",
			Endpoints: []string{DashScopeChat},
			Check: func(r Request) error {
				sd := r.Body.Get("seed")
				if !sd.Exists() || sd.Type == gjson.Null {
					return nil
				}
				if sd.Type != gjson.Number || sd.Int() < 0 || sd.Int() > math.MaxInt32 {
					return fmt.Errorf("seed %s is outside [0, 2^31-1]", sd.Raw)
				}
				return nil
			},
			Valid:   []Example{{Endpoint: DashScopeChat, Body: `{"model":"qwen-plus","seed":42,"messages":[{"role":"user","content":"hi"}]}`}},
			Invalid: []Example{{Endpoint: DashScopeChat, Body: `{"model":"qwen-plus","seed":-1,"messages":[{"role":"user","content":"hi"}]}`}},
		},
		{
			ID:        "dashscope.responses.no_background",
			Source:    srcResponses,
			Quote:     "Unsupported parameters: ... such as `background` (synchronous only).",
			Endpoints: []string{DashScopeResponses},
			Check: func(r Request) error {
				if bg := r.Body.Get("background"); bg.Exists() && bg.Type != gjson.Null {
					return fmt.Errorf("background (%s) is unsupported on DashScope Responses", bg.Raw)
				}
				return nil
			},
			Valid:   []Example{respValid},
			Invalid: []Example{{Endpoint: DashScopeResponses, Body: `{"model":"qwen-plus","background":true,"input":"hi"}`}},
		},
		{
			ID:        "dashscope.native.envelope",
			Source:    srcNative,
			Quote:     "Body layout: {\"model\", \"input\": {\"messages\": [...]}, \"parameters\": {\"result_format\": \"message\", ...}}; never set both thinking_budget and reasoning_effort.",
			Endpoints: []string{DashScopeNativeChat, DashScopeNativeMultimodal},
			Check: func(r Request) error {
				if !r.Body.Get("input.messages").IsArray() || len(r.Body.Get("input.messages").Array()) == 0 {
					return fmt.Errorf("input.messages must be a non-empty array")
				}
				if rf := r.Body.Get("parameters.result_format"); rf.String() != "message" {
					return fmt.Errorf("parameters.result_format = %q, want message", rf.String())
				}
				tb := r.Body.Get("parameters.thinking_budget")
				re := r.Body.Get("parameters.reasoning_effort")
				if tb.Exists() && tb.Type != gjson.Null && re.Exists() && re.Type != gjson.Null {
					return fmt.Errorf("parameters.thinking_budget and parameters.reasoning_effort cannot both be set")
				}
				return nil
			},
			Valid: []Example{nativeValid},
			Invalid: []Example{
				{Endpoint: DashScopeNativeChat, Body: `{"model":"qwen-plus","messages":[{"role":"user","content":"hi"}]}`},
			},
		},
	}
}

func arkRules() []Rule {
	const (
		srcChat         = "https://www.volcengine.com/docs/82379/1494384"
		srcResponses    = "https://www.volcengine.com/docs/82379/1569618"
		srcDeepThinking = "https://www.volcengine.com/docs/82379/1956279"
		srcCache        = "https://www.volcengine.com/docs/82379/1398933"
		srcMessages     = "https://www.volcengine.com/docs/82379/2655179"
	)
	chatValid := Example{Endpoint: ArkChat, Body: `{"model":"doubao-seed-2-0-pro-260215","messages":[{"role":"user","content":"hi"}]}`}
	respValid := Example{Endpoint: ArkResponses, Body: `{"model":"doubao-seed-2-0-pro-260215","input":"hi"}`}
	msgValid := Example{Endpoint: ArkMessages, Body: `{"model":"doubao-seed-2-0-pro-260215","max_tokens":256,"messages":[{"role":"user","content":"hi"}]}`}

	return []Rule{
		{
			ID:        "ark.chat.max_tokens_exclusive",
			Source:    srcChat,
			Quote:     "max_completion_tokens: 不可与 `max_tokens` 参数同时设置。",
			Endpoints: []string{ArkChat},
			Check: func(r Request) error {
				mt := r.Body.Get("max_tokens")
				mc := r.Body.Get("max_completion_tokens")
				if mt.Exists() && mt.Type != gjson.Null && mc.Exists() && mc.Type != gjson.Null {
					return fmt.Errorf("max_tokens (%s) and max_completion_tokens (%s) are mutually exclusive on Ark", mt.Raw, mc.Raw)
				}
				return nil
			},
			Valid:   []Example{{Endpoint: ArkChat, Body: `{"model":"doubao-seed-2-0-pro-260215","max_completion_tokens":1024,"messages":[{"role":"user","content":"hi"}]}`}},
			Invalid: []Example{{Endpoint: ArkChat, Body: `{"model":"doubao-seed-2-0-pro-260215","max_tokens":512,"max_completion_tokens":1024,"messages":[{"role":"user","content":"hi"}]}`}},
		},
		{
			ID:        "ark.chat.max_completion_tokens_range",
			Source:    srcChat,
			Quote:     "max_completion_tokens: 取值范围 [1, 65536]。",
			Endpoints: []string{ArkChat},
			Check: func(r Request) error {
				mc := r.Body.Get("max_completion_tokens")
				if !mc.Exists() || mc.Type == gjson.Null {
					return nil
				}
				if mc.Type != gjson.Number || mc.Int() < 1 || mc.Int() > 65536 {
					return fmt.Errorf("max_completion_tokens %s is outside [1, 65536]", mc.Raw)
				}
				return nil
			},
			Valid:   []Example{{Endpoint: ArkChat, Body: `{"model":"doubao-seed-2-0-pro-260215","max_completion_tokens":65536,"messages":[{"role":"user","content":"hi"}]}`}},
			Invalid: []Example{{Endpoint: ArkChat, Body: `{"model":"doubao-seed-2-0-pro-260215","max_completion_tokens":100000,"messages":[{"role":"user","content":"hi"}]}`}},
		},
		{
			ID:        "ark.shared.thinking_type",
			Source:    srcChat,
			Quote:     "thinking.type: 取值 `enabled` 或 `disabled`。",
			Endpoints: []string{ArkChat, ArkResponses},
			Check: func(r Request) error {
				th := r.Body.Get("thinking")
				if !th.Exists() || th.Type == gjson.Null {
					return nil
				}
				t := th.Get("type").String()
				if t != "enabled" && t != "disabled" {
					return fmt.Errorf("thinking.type = %q, want enabled or disabled", t)
				}
				return nil
			},
			Valid: []Example{
				{Endpoint: ArkChat, Body: `{"model":"doubao-seed-2-0-pro-260215","thinking":{"type":"enabled"},"messages":[{"role":"user","content":"hi"}]}`},
				{Endpoint: ArkResponses, Body: `{"model":"doubao-seed-2-0-pro-260215","thinking":{"type":"disabled"},"input":"hi"}`},
			},
			Invalid: []Example{
				{Endpoint: ArkChat, Body: `{"model":"doubao-seed-2-0-pro-260215","thinking":{"type":"adaptive"},"messages":[{"role":"user","content":"hi"}]}`},
			},
		},
		{
			ID:        "ark.chat.stop_limits",
			Source:    srcChat,
			Quote:     "stop: 最多 4 个; DeepSeek V4 系列支持最多 16 个; Kimi 支持最多 5 个。",
			Endpoints: []string{ArkChat},
			Check: func(r Request) error {
				st := r.Body.Get("stop")
				if !st.IsArray() {
					return nil
				}
				model := strings.ToLower(r.Body.Get("model").String())
				limit := 4
				if strings.Contains(model, "deepseek-v4") {
					limit = 16
				} else if strings.Contains(model, "kimi-") {
					limit = 5
				}
				if len(st.Array()) > limit {
					return fmt.Errorf("stop has %d entries, limit for model %q is %d", len(st.Array()), model, limit)
				}
				return nil
			},
			Valid:   []Example{chatValid, {Endpoint: ArkChat, Body: `{"model":"deepseek-v4-pro","stop":["a","b","c","d","e"],"messages":[{"role":"user","content":"hi"}]}`}},
			Invalid: []Example{{Endpoint: ArkChat, Body: `{"model":"doubao-seed-2-0-pro-260215","stop":["a","b","c","d","e"],"messages":[{"role":"user","content":"hi"}]}`}},
		},
		{
			ID:        "ark.chat.no_web_search_with_tools",
			Source:    srcChat,
			Quote:     "如果请求同时携带 `tools` 与 `web_search_options`，系统会优先保留用户自定义工具，联网搜索不会生效。",
			Endpoints: []string{ArkChat},
			Check: func(r Request) error {
				tools := r.Body.Get("tools")
				ws := r.Body.Get("web_search_options")
				if tools.IsArray() && len(tools.Array()) > 0 && ws.Exists() && ws.Type != gjson.Null {
					return fmt.Errorf("web_search_options cannot be sent together with non-empty tools on Ark Chat")
				}
				return nil
			},
			Valid:   []Example{chatValid},
			Invalid: []Example{{Endpoint: ArkChat, Body: `{"model":"doubao-seed-2-0-pro-260215","web_search_options":{},"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}],"messages":[{"role":"user","content":"hi"}]}`}},
		},
		{
			ID:        "ark.responses.thinking_disabled_effort",
			Source:    srcDeepThinking,
			Quote:     "thinking.type 为 disabled 时，`reasoning.effort` 仅支持取值 `minimal`。当 `reasoning.effort` 为其他取值时会报错。",
			Endpoints: []string{ArkResponses},
			Check: func(r Request) error {
				if r.Body.Get("thinking.type").String() != "disabled" {
					return nil
				}
				eff := r.Body.Get("reasoning.effort")
				if eff.Exists() && eff.Type != gjson.Null && eff.String() != "minimal" {
					return fmt.Errorf("thinking.type=disabled cannot be combined with reasoning.effort=%q", eff.String())
				}
				return nil
			},
			Valid: []Example{
				{Endpoint: ArkResponses, Body: `{"model":"doubao-seed-2-0-pro-260215","thinking":{"type":"disabled"},"input":"hi"}`},
				{Endpoint: ArkResponses, Body: `{"model":"doubao-seed-2-0-pro-260215","thinking":{"type":"disabled"},"reasoning":{"effort":"minimal"},"input":"hi"}`},
			},
			Invalid: []Example{
				{Endpoint: ArkResponses, Body: `{"model":"doubao-seed-2-0-pro-260215","thinking":{"type":"disabled"},"reasoning":{"effort":"high"},"input":"hi"}`},
			},
		},
		{
			ID:        "ark.responses.caching_exclusivity",
			Source:    srcCache,
			Quote:     "caching 不可与 instructions 字段、tools（除自定义函数 Function Calling 外）字段一起使用; prefix 缓存不可与 stream=true 一起使用。",
			Endpoints: []string{ArkResponses},
			Check: func(r Request) error {
				c := r.Body.Get("caching")
				if !c.IsObject() || c.Get("type").String() != "enabled" {
					return nil
				}
				if inst := r.Body.Get("instructions"); inst.Type == gjson.String && inst.Str != "" {
					return fmt.Errorf("caching.type=enabled cannot be combined with instructions")
				}
				for _, t := range r.Body.Get("tools").Array() {
					if t.Get("type").String() != "function" {
						return fmt.Errorf("caching.type=enabled cannot be combined with non-function tool %q", t.Get("type").String())
					}
				}
				if c.Get("prefix").Bool() && r.Body.Get("stream").Bool() {
					return fmt.Errorf("caching.prefix=true cannot be combined with stream=true")
				}
				return nil
			},
			Valid: []Example{
				respValid,
				{Endpoint: ArkResponses, Body: `{"model":"doubao-seed-2-0-pro-260215","caching":{"type":"enabled"},"input":"hi"}`},
			},
			Invalid: []Example{
				{Endpoint: ArkResponses, Body: `{"model":"doubao-seed-2-0-pro-260215","caching":{"type":"enabled"},"instructions":"be brief","input":"hi"}`},
				{Endpoint: ArkResponses, Body: `{"model":"doubao-seed-2-0-pro-260215","caching":{"type":"enabled","prefix":true},"stream":true,"input":"hi"}`},
			},
		},
		{
			ID:        "ark.responses.flex_store_false",
			Source:    srcResponses,
			Quote:     "当 `service_tier` 为 `flex` 时，`store` 必须设置为 `false`。",
			Endpoints: []string{ArkResponses},
			Check: func(r Request) error {
				if r.Body.Get("service_tier").String() != "flex" {
					return nil
				}
				st := r.Body.Get("store")
				if !st.IsBool() || st.Bool() {
					return fmt.Errorf("service_tier=flex requires store=false, got %s", st.Raw)
				}
				return nil
			},
			Valid:   []Example{{Endpoint: ArkResponses, Body: `{"model":"doubao-seed-2-0-pro-260215","service_tier":"flex","store":false,"input":"hi"}`}},
			Invalid: []Example{{Endpoint: ArkResponses, Body: `{"model":"doubao-seed-2-0-pro-260215","service_tier":"flex","store":true,"input":"hi"}`}},
		},
		{
			ID:        "ark.messages.no_thinking_budget",
			Source:    srcMessages,
			Quote:     "thinking.type 支持 disabled / enabled / adaptive，没有 budget_tokens 字段。",
			Endpoints: []string{ArkMessages},
			Check: func(r Request) error {
				if b := r.Body.Get("thinking.budget_tokens"); b.Exists() && b.Type != gjson.Null {
					return fmt.Errorf("ark messages does not support thinking.budget_tokens (%s)", b.Raw)
				}
				return nil
			},
			Valid:   []Example{msgValid, {Endpoint: ArkMessages, Body: `{"model":"doubao-seed-2-0-pro-260215","max_tokens":256,"thinking":{"type":"enabled"},"messages":[{"role":"user","content":"hi"}]}`}},
			Invalid: []Example{{Endpoint: ArkMessages, Body: `{"model":"doubao-seed-2-0-pro-260215","max_tokens":256,"thinking":{"type":"enabled","budget_tokens":1024},"messages":[{"role":"user","content":"hi"}]}`}},
		},
	}
}

func tencentRules() []Rule {
	const (
		srcHunyuanCompat   = "https://cloud.tencent.com/document/product/1729/111007"
		srcHunyuanMessages = "https://cloud.tencent.com/document/product/1729/127293"
		srcHunyuanTC3      = "https://cloud.tencent.com/document/product/1729/105701"
		srcTokenHubChat    = "https://cloud.tencent.com/document/product/1823/135872"
		srcTokenHubResp    = "https://cloud.tencent.com/document/product/1823/135873"
	)
	hyChatValid := Example{Endpoint: HunyuanChat, Body: `{"model":"hunyuan-turbos-latest","messages":[{"role":"user","content":"hi"}]}`}
	hyMsgValid := Example{Endpoint: HunyuanMessages, Body: `{"model":"hunyuan-2.0-instruct-20251111","max_tokens":256,"messages":[{"role":"user","content":"hi"}]}`}
	hyTC3Valid := Example{Endpoint: HunyuanTC3Chat, Body: `{"Model":"hunyuan-turbos-latest","Messages":[{"Role":"user","Content":"hi"}]}`}
	thChatValid := Example{Endpoint: TokenHubChat, Body: `{"model":"hy3","messages":[{"role":"user","content":"hi"}]}`}
	thRespValid := Example{Endpoint: TokenHubResponses, Body: `{"model":"hy3","input":"hi"}`}

	return []Rule{
		{
			ID:        "hunyuan.chat.messages_max_40_and_seed_range",
			Source:    srcHunyuanCompat,
			Quote:     "messages: 长度最多为 40; seed: 取值区间为非0正整数，最大值10000。",
			Endpoints: []string{HunyuanChat},
			Check: func(r Request) error {
				if msgs := r.Body.Get("messages"); msgs.IsArray() && len(msgs.Array()) > 40 {
					return fmt.Errorf("messages has %d items, max 40", len(msgs.Array()))
				}
				if sd := r.Body.Get("seed"); sd.Exists() && sd.Type != gjson.Null {
					if sd.Type != gjson.Number || sd.Int() < 1 || sd.Int() > 10000 {
						return fmt.Errorf("seed %s is outside [1, 10000]", sd.Raw)
					}
				}
				for _, k := range []string{"frequency_penalty", "presence_penalty"} {
					if v := r.Body.Get(k); v.Exists() && v.Type != gjson.Null {
						return fmt.Errorf("%s is not documented on Hunyuan compatible chat", k)
					}
				}
				return nil
			},
			Valid:   []Example{hyChatValid, {Endpoint: HunyuanChat, Body: `{"model":"hunyuan-turbos-latest","seed":100,"messages":[{"role":"user","content":"hi"}]}`}},
			Invalid: []Example{{Endpoint: HunyuanChat, Body: `{"model":"hunyuan-turbos-latest","seed":0,"messages":[{"role":"user","content":"hi"}]}`}},
		},
		{
			ID:        "hunyuan.messages.text_only_and_thinking_type",
			Source:    srcHunyuanMessages,
			Quote:     "内容类型，当前支持 text、thinking、tool_use、tool_result; thinking.type: enabled / disabled。",
			Endpoints: []string{HunyuanMessages},
			Check: func(r Request) error {
				if th := r.Body.Get("thinking.type"); th.Exists() && th.Type != gjson.Null {
					if th.String() != "enabled" && th.String() != "disabled" {
						return fmt.Errorf("thinking.type = %q, want enabled or disabled", th.String())
					}
				}
				for _, m := range r.Body.Get("messages").Array() {
					if !m.Get("content").IsArray() {
						continue
					}
					for _, b := range m.Get("content").Array() {
						switch b.Get("type").String() {
						case "text", "thinking", "tool_use", "tool_result":
						default:
							return fmt.Errorf("unsupported content block type %q on Hunyuan Anthropic Messages", b.Get("type").String())
						}
					}
				}
				return nil
			},
			Valid:   []Example{hyMsgValid},
			Invalid: []Example{{Endpoint: HunyuanMessages, Body: `{"model":"hunyuan-2.0-instruct-20251111","thinking":{"type":"adaptive"},"messages":[{"role":"user","content":"hi"}]}`}},
		},
		{
			ID:        "hunyuan.tc3.pascal_envelope_and_constraints",
			Source:    srcHunyuanTC3,
			Quote:     "Messages <= 40, 不包含 ReasoningContent; Tools[].Function.Parameters 为 json 字符串; ToolChoice 为 custom 时必填 CustomTool; Seed ∈ [1, 10000]; 无 MaxTokens/FrequencyPenalty/PresencePenalty。",
			Endpoints: []string{HunyuanTC3Chat},
			Check: func(r Request) error {
				msgs := r.Body.Get("Messages")
				if !msgs.IsArray() || len(msgs.Array()) == 0 || len(msgs.Array()) > 40 {
					return fmt.Errorf("hunyuan Messages must be an array of 1..40 items")
				}
				for i, m := range msgs.Array() {
					if m.Get("ReasoningContent").Exists() {
						return fmt.Errorf("hunyuan Messages[%d] must not contain ReasoningContent", i)
					}
					if m.Get("Content").String() == "" && !m.Get("Contents").IsArray() {
						return fmt.Errorf("Messages[%d].Content must not be empty", i)
					}
				}
				for i, t := range r.Body.Get("Tools").Array() {
					if t.Get("Function.Parameters").Type != gjson.String {
						return fmt.Errorf("Tools[%d].Function.Parameters must be a JSON string", i)
					}
				}
				if r.Body.Get("ToolChoice").String() == "custom" && !r.Body.Get("CustomTool").IsObject() {
					return fmt.Errorf("CustomTool is required when ToolChoice=custom")
				}
				if sd := r.Body.Get("Seed"); sd.Exists() && sd.Type != gjson.Null {
					if sd.Type != gjson.Number || sd.Int() < 1 || sd.Int() > 10000 {
						return fmt.Errorf("hunyuan Seed %s is outside [1, 10000]", sd.Raw)
					}
				}
				for _, bad := range []string{"MaxTokens", "FrequencyPenalty", "PresencePenalty", "ResponseFormat"} {
					if r.Body.Get(bad).Exists() {
						return fmt.Errorf("unknown TC3 field %s causes UnknownParameter", bad)
					}
				}
				return nil
			},
			Valid:   []Example{hyTC3Valid},
			Invalid: []Example{{Endpoint: HunyuanTC3Chat, Body: `{"Model":"hunyuan-turbos-latest","MaxTokens":100,"Messages":[{"Role":"user","Content":"hi"}]}`}},
		},
		{
			ID:        "tokenhub.chat.stop_and_thinking_rules",
			Source:    srcTokenHubChat,
			Quote:     "stop 超过 4 个会被校验拒绝; 传入 thinking 对象时 type 必填; reasoning_effort 为 low / medium / high。",
			Endpoints: []string{TokenHubChat},
			Check: func(r Request) error {
				if st := r.Body.Get("stop"); st.IsArray() && len(st.Array()) > 4 {
					return fmt.Errorf("stop has %d items, max 4 on TokenHub", len(st.Array()))
				}
				if th := r.Body.Get("thinking"); th.IsObject() {
					t := th.Get("type").String()
					if t != "enabled" && t != "disabled" && t != "adaptive" {
						return fmt.Errorf("thinking.type = %q, must be enabled/disabled/adaptive", t)
					}
				}
				if re := r.Body.Get("reasoning_effort"); re.Exists() && re.Type != gjson.Null {
					switch re.String() {
					case "low", "medium", "high":
					default:
						return fmt.Errorf("reasoning_effort = %q, want low/medium/high", re.String())
					}
				}
				return nil
			},
			Valid:   []Example{thChatValid},
			Invalid: []Example{{Endpoint: TokenHubChat, Body: `{"model":"hy3","thinking":{"budget_tokens":1024},"messages":[{"role":"user","content":"hi"}]}`}},
		},
		{
			ID:        "tokenhub.responses.compat_constraints",
			Source:    srcTokenHubResp,
			Quote:     "hy3 不支持 previous_response_id 及 tool_choice required/function 对象; 网页搜索工具类型为 web_search。",
			Endpoints: []string{TokenHubResponses},
			Check: func(r Request) error {
				model := strings.ToLower(r.Body.Get("model").String())
				if strings.HasPrefix(model, "hy3") || strings.HasPrefix(model, "hunyuan") {
					if pid := r.Body.Get("previous_response_id"); pid.Exists() && pid.Type != gjson.Null && pid.String() != "" {
						return fmt.Errorf("previous_response_id is not supported on TokenHub hy3")
					}
					if tc := r.Body.Get("tool_choice"); (tc.Type == gjson.String && tc.Str == "required") || tc.IsObject() {
						return fmt.Errorf("tool_choice %s is not supported on TokenHub hy3", tc.Raw)
					}
				}
				for _, t := range r.Body.Get("tools").Array() {
					if strings.HasPrefix(t.Get("type").String(), "web_search_preview") {
						return fmt.Errorf("TokenHub Responses uses tool type web_search, not %s", t.Get("type").String())
					}
				}
				return nil
			},
			Valid:   []Example{thRespValid},
			Invalid: []Example{{Endpoint: TokenHubResponses, Body: `{"model":"hy3","previous_response_id":"resp_1","input":"hi"}`}},
		},
	}
}

func aggregatorRules() []Rule {
	const (
		srcSFChat     = "https://docs.siliconflow.cn/docs/api/chat-completions-post"
		srcSFMessages = "https://docs.siliconflow.cn/docs/api/messages-post"
		srcInfini     = "https://docs.infini-ai.com/openapi/maas-v1.openapi.yaml"
		srcPPIOChat   = "https://ppio.com/docs/models/reference-llm-create-chat-completion"
		srcPPIOThink  = "https://ppio.com/docs/model/llm-thinking-mode"
	)
	return []Rule{
		{
			ID:        "siliconflow.chat.thinking_budget_and_stop_limits",
			Source:    srcSFChat,
			Quote:     "thinking_budget: minimum 128, maximum 32768; stop: maxItems 4; presence_penalty & seed not documented.",
			Endpoints: []string{SiliconFlowChat},
			Check: func(r Request) error {
				if tb := r.Body.Get("thinking_budget"); tb.Exists() && tb.Type != gjson.Null {
					if tb.Type != gjson.Number || tb.Int() < 128 || tb.Int() > 32768 {
						return fmt.Errorf("thinking_budget %s is outside [128, 32768]", tb.Raw)
					}
				}
				if st := r.Body.Get("stop"); st.IsArray() && len(st.Array()) > 4 {
					return fmt.Errorf("stop has %d items, max 4", len(st.Array()))
				}
				for _, u := range []string{"presence_penalty", "seed"} {
					if v := r.Body.Get(u); v.Exists() && v.Type != gjson.Null {
						return fmt.Errorf("%s is not documented on SiliconFlow Chat Completions", u)
					}
				}
				return nil
			},
			Valid:   []Example{{Endpoint: SiliconFlowChat, Body: `{"model":"Qwen/Qwen3-8B","enable_thinking":true,"thinking_budget":1024,"messages":[{"role":"user","content":"hi"}]}`}},
			Invalid: []Example{{Endpoint: SiliconFlowChat, Body: `{"model":"Qwen/Qwen3-8B","thinking_budget":64,"messages":[{"role":"user","content":"hi"}]}`}},
		},
		{
			ID:        "siliconflow.messages.no_tool_choice_any",
			Source:    srcSFMessages,
			Quote:     "tool_choice oneOf supports auto, tool, none; ToolChoiceAny is unreferenced.",
			Endpoints: []string{SiliconFlowMessages},
			Check: func(r Request) error {
				if r.Body.Get("tool_choice.type").String() == "any" {
					return fmt.Errorf("tool_choice.type=any is not in SiliconFlow Messages request oneOf")
				}
				return nil
			},
			Valid:   []Example{{Endpoint: SiliconFlowMessages, Body: `{"model":"Qwen/Qwen3-8B","max_tokens":256,"messages":[{"role":"user","content":"hi"}]}`}},
			Invalid: []Example{{Endpoint: SiliconFlowMessages, Body: `{"model":"Qwen/Qwen3-8B","max_tokens":256,"tool_choice":{"type":"any"},"messages":[{"role":"user","content":"hi"}]}`}},
		},
		{
			ID:        "infiniai.chat.exclusive_max_tokens_and_n_one",
			Source:    srcInfini,
			Quote:     "不要同时设置 max_tokens 和 max_completion_tokens; n 固定值为 1; stop 参数仅支持 Array of String 类型。",
			Endpoints: []string{InfiniAIChat},
			Check: func(r Request) error {
				mt := r.Body.Get("max_tokens")
				mc := r.Body.Get("max_completion_tokens")
				if mt.Exists() && mt.Type != gjson.Null && mc.Exists() && mc.Type != gjson.Null {
					return fmt.Errorf("max_tokens and max_completion_tokens are both set")
				}
				if n := r.Body.Get("n"); n.Exists() && n.Type != gjson.Null && n.Int() != 1 {
					return fmt.Errorf("n = %s, must be 1 on Infini-AI", n.Raw)
				}
				if st := r.Body.Get("stop"); st.Exists() && st.Type != gjson.Null && !st.IsArray() {
					return fmt.Errorf("stop must be an array on Infini-AI, got %s", st.Raw)
				}
				return nil
			},
			Valid:   []Example{{Endpoint: InfiniAIChat, Body: `{"model":"qwen3-8b","max_tokens":512,"stop":["END"],"messages":[{"role":"user","content":"hi"}]}`}},
			Invalid: []Example{{Endpoint: InfiniAIChat, Body: `{"model":"qwen3-8b","max_tokens":512,"max_completion_tokens":512,"messages":[{"role":"user","content":"hi"}]}`}},
		},
		{
			ID:        "ppio.chat.required_max_tokens_and_scalar_stop",
			Source:    srcPPIOChat,
			Quote:     "max_tokens: required; stop: string | null.",
			Endpoints: []string{PPIOChat},
			Check: func(r Request) error {
				mt := r.Body.Get("max_tokens")
				if !mt.Exists() || mt.Type != gjson.Number || mt.Int() < 1 {
					return fmt.Errorf("max_tokens is required on PPIO Chat Completions")
				}
				if st := r.Body.Get("stop"); st.Exists() && st.Type != gjson.Null && st.Type != gjson.String {
					return fmt.Errorf("stop must be string or null on PPIO Chat, got %s", st.Raw)
				}
				return nil
			},
			Valid:   []Example{{Endpoint: PPIOChat, Body: `{"model":"deepseek/deepseek-v4","max_tokens":512,"stop":"END","messages":[{"role":"user","content":"hi"}]}`}},
			Invalid: []Example{{Endpoint: PPIOChat, Body: `{"model":"deepseek/deepseek-v4","stop":["END"],"messages":[{"role":"user","content":"hi"}]}`}},
		},
		{
			ID:        "ppio.responses.effort_enum",
			Source:    srcPPIOThink,
			Quote:     "reasoning: {\"effort\": \"none\"/\"low\"/\"high\"/\"max\"}。",
			Endpoints: []string{PPIOResponses},
			Check: func(r Request) error {
				if eff := r.Body.Get("reasoning.effort"); eff.Exists() && eff.Type != gjson.Null {
					switch eff.String() {
					case "none", "low", "high", "max":
					default:
						return fmt.Errorf("reasoning.effort = %q, want none/low/high/max on PPIO Responses", eff.String())
					}
				}
				return nil
			},
			Valid:   []Example{{Endpoint: PPIOResponses, Body: `{"model":"deepseek/deepseek-v4","reasoning":{"effort":"high"},"input":"hi"}`}},
			Invalid: []Example{{Endpoint: PPIOResponses, Body: `{"model":"deepseek/deepseek-v4","reasoning":{"effort":"medium"},"input":"hi"}`}},
		},
		{
			ID:        "ppio.messages.no_thinking_budget",
			Source:    srcPPIOThink,
			Quote:     "P4 Anthropic route: budget_tokens 子字段会被忽略,强度用 output_config.effort。",
			Endpoints: []string{PPIOMessages},
			Check: func(r Request) error {
				if b := r.Body.Get("thinking.budget_tokens"); b.Exists() && b.Type != gjson.Null {
					return fmt.Errorf("thinking.budget_tokens should be omitted on PPIO Anthropic Messages")
				}
				return nil
			},
			Valid:   []Example{{Endpoint: PPIOMessages, Body: `{"model":"deepseek/deepseek-v4","max_tokens":256,"thinking":{"type":"enabled"},"messages":[{"role":"user","content":"hi"}]}`}},
			Invalid: []Example{{Endpoint: PPIOMessages, Body: `{"model":"deepseek/deepseek-v4","max_tokens":256,"thinking":{"type":"enabled","budget_tokens":1024},"messages":[{"role":"user","content":"hi"}]}`}},
		},
	}
}
