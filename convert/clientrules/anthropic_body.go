// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clientrules

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

const antBody = `{"id":"msg_01teapot","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[` +
	`{"type":"thinking","thinking":"the lamp is warm","signature":"c2lnbmVkLXRlYXBvdA=="},` +
	`{"type":"text","text":"Brewing the teapot."},` +
	`{"type":"tool_use","id":"toolu_01lamp","name":"brew_teapot","input":{"leaves":"oolong"}}],` +
	`"stop_reason":"tool_use","stop_sequence":null,"usage":{"input_tokens":12,"output_tokens":21}}`

const antErrorBody = `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 219503 tokens > 200000 maximum"}}`

func retryAfterSeconds(x Exchange) (value string, ok bool) {
	value = x.Header.Get("Retry-After")
	return value, value != ""
}

func hasClaudeCapabilityToken(msg, token string) bool {
	needle := "capability_rejected: " + token
	for start := 0; start < len(msg); {
		idx := strings.Index(msg[start:], needle)
		if idx < 0 {
			return false
		}
		end := start + idx + len(needle)
		if end >= len(msg) || !isCapabilityTokenChar(msg[end]) {
			return true
		}
		start = start + idx + 1
	}
	return false
}

func isCapabilityTokenChar(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
		c == '_' || c == ':' || c == '.' || c == '-'
}

func init() {
	Register(
		Rule{
			ID: "anthropic.body.json_with_content_model_usage", Format: AnthropicMessages, Surfaces: []Surface{SurfaceBody},
			Summary:  "非流式响应是一份 JSON 对象(不是事件流),content 是数组,model 是字符串,usage 是对象",
			Research: []string{"CLI-016", "CLI-261", "CLI-463"}, Effect: EffectCrash,
			Sources: []Source{
				claudeCode("12152754", "函数 xmn 要求响应是对象且 content 为数组、model 为字符串、usage 为对象,否则非流式回退的结果不被接受"),
			},
			Check: func(x Exchange) error {
				if looksLikeSSE(x.Body) {
					return errors.New("non-streaming response is an event stream")
				}
				body, err := bodyJSON(x)
				if err != nil {
					return err
				}
				switch {
				case !body.Get("content").IsArray():
					return errors.New("content is not an array")
				case !isString(body.Get("model")):
					return errors.New("model is not a string")
				case !body.Get("usage").IsObject():
					return errors.New("usage is not an object")
				}
				return nil
			},
			Accepted: []Example{{Body: antBody}},
			Rejected: []Example{
				{Body: mutate(antBody, `"model":"claude-sonnet-4-5",`, "")},
				{Body: antStream},
				{Body: mutate(antBody, `,"usage":{"input_tokens":12,"output_tokens":21}`, "")},
			},
		},
		Rule{
			ID: "anthropic.body.block_required_keys", Format: AnthropicMessages, Surfaces: []Surface{SurfaceBody},
			Summary:  "text 块带 text,thinking 块同时带 thinking 与 signature 两个键,tool_use 块带 id、name 与对象类型的 input",
			Research: []string{"CLI-462", "CLI-464"}, Effect: EffectCrash,
			Sources: []Source{
				claudeAgentPy("src/claude_agent_sdk/_internal/message_parser.py:174",
					"解析 Claude Code 转述的 assistant 消息时用下标读 block[\"thinking\"]、block[\"signature\"]、block[\"id\"]、block[\"name\"]、block[\"input\"],缺键时抛 MessageParseError"),
				zed(zedAnthropic+":865", "ToolUse 的 id、name、input 是必填字段"),
			},
			Check: func(x Exchange) error {
				var err error
				gjson.GetBytes(x.Body, "content").ForEach(func(i, block gjson.Result) bool {
					var need []string
					switch block.Get("type").String() {
					case "text":
						need = []string{"text"}
					case "thinking":
						need = []string{"thinking", "signature"}
					case "tool_use":
						need = []string{"id", "name", "input"}
						if in := block.Get("input"); in.Exists() && !in.IsObject() {
							err = fmt.Errorf("content[%d].input is not an object: %s", i.Int(), clip(in.Raw))
						}
					}
					for _, key := range need {
						if !block.Get(key).Exists() {
							err = fmt.Errorf("content[%d] (%s) has no %q key", i.Int(), block.Get("type").String(), key)
						}
					}
					return err == nil
				})
				return err
			},
			Accepted: []Example{{Body: antBody}},
			Rejected: []Example{
				{Body: mutate(antBody, `,"signature":"c2lnbmVkLXRlYXBvdA=="`, "")},
				{Body: mutate(antBody, `"input":{"leaves":"oolong"}`, `"input":"{\"leaves\":\"oolong\"}"`)},
			},
		},
		Rule{
			ID: "anthropic.response.tool_use_ids_unique", Format: AnthropicMessages, Surfaces: []Surface{SurfaceStream, SurfaceBody},
			Summary:  "一次响应里各个 tool_use 块的 id 非空且互不相同",
			Research: []string{"CLI-029", "CLI-168", "CLI-169", "CLI-232", "CLI-262"}, Effect: EffectCrash,
			Sources: []Source{
				opencode("packages/core/src/session/runner/publish-llm-event.ts:307", "同一轮里两个工具调用共用同一个 id 时直接触发 Effect.die(Duplicate tool input start)"),
				crush("internal/message/content.go:515", "AddToolCall 按 ID 覆盖已有项,重复 id 让前一个工具调用丢失"),
			},
			Check: func(x Exchange) error {
				var ids []string
				if x.Surface == SurfaceBody {
					gjson.GetBytes(x.Body, "content").ForEach(func(_, block gjson.Result) bool {
						if block.Get("type").String() == "tool_use" {
							ids = append(ids, block.Get("id").String())
						}
						return true
					})
				} else {
					w := walkAnthropic(x)
					for _, idx := range w.order {
						if b := w.blocks[idx]; b.kind == "tool_use" {
							ids = append(ids, b.id)
						}
					}
				}
				seen := map[string]bool{}
				for _, id := range ids {
					if id != "" && seen[id] {
						return fmt.Errorf("tool_use id %q is used twice", id)
					}
					seen[id] = true
				}
				return nil
			},
			Accepted: []Example{{Body: antStream}, {Surface: SurfaceBody, Body: antBody}},
			Rejected: []Example{
				{Body: mutate(antStream, sseEvents(antToolStop), sseEvents(antToolStop,
					`{"type":"content_block_start","index":3,"content_block":{"type":"tool_use","id":"toolu_01lamp","name":"warm_cup","input":{}}}`,
					`{"type":"content_block_stop","index":3}`))},
				{Surface: SurfaceBody, Body: mutate(antBody,
					`{"type":"tool_use","id":"toolu_01lamp","name":"brew_teapot","input":{"leaves":"oolong"}}`,
					`{"type":"tool_use","id":"toolu_01lamp","name":"brew_teapot","input":{"leaves":"oolong"}},{"type":"tool_use","id":"toolu_01lamp","name":"warm_cup","input":{}}`)},
			},
		},
		Rule{
			ID: "anthropic.error.envelope", Format: AnthropicMessages, Surfaces: []Surface{SurfaceError},
			Summary:  `错误响应体是 {"type":"error","error":{"type":<字符串>,"message":<字符串>}}`,
			Research: []string{"CLI-439"}, Effect: EffectWrongError,
			Sources: []Source{
				zed(zedAnthropic+":585", "把错误响应体按 Event 反序列化,只有得到 Event::Error 才取出错误类型与消息,否则把整个响应体当作消息显示;ApiError 的 type 与 message 必填(:1286)"),
			},
			Check: func(x Exchange) error {
				body, err := bodyJSON(x)
				if err != nil {
					return err
				}
				switch {
				case body.Get("type").String() != "error":
					return fmt.Errorf(`top-level type is %s, not "error"`, body.Get("type").Raw)
				case !isString(body.Get("error.type")):
					return errors.New("error.type is not a string")
				case !isString(body.Get("error.message")):
					return errors.New("error.message is not a string")
				}
				return nil
			},
			Accepted: []Example{{Body: antErrorBody}},
			Rejected: []Example{
				{Body: `{"error":{"message":"the kiln stopped","type":"server_error"}}`, Status: 500},
				{Body: `upstream connect error`, Status: 502},
			},
		},
		Rule{
			ID: "anthropic.error.retry_after_integer_seconds", Format: AnthropicMessages, Surfaces: []Surface{SurfaceError},
			Summary:  "Retry-After 头的值是非负整数秒",
			Research: []string{"CLI-019", "CLI-259"}, Effect: EffectWrongError,
			Sources: []Source{
				claudeCode("3805803", "退避计算对 retry-after 做 parseInt(n,10),解析不出数字时忽略这个头,改用自己的指数退避"),
				zed(zedAnthropic+":672", "parse_retry_after 用 parse::<u64>() 解析,HTTP 日期或小数得到 None"),
			},
			Check: func(x Exchange) error {
				value, ok := retryAfterSeconds(x)
				if !ok {
					return nil
				}
				if _, err := strconv.ParseUint(value, 10, 64); err != nil {
					return fmt.Errorf("Retry-After %q is not integer seconds", value)
				}
				return nil
			},
			Accepted: []Example{{Status: 429, Header: map[string]string{"Retry-After": "7"}, Body: antErrorBody}, {Body: antErrorBody}},
			Rejected: []Example{
				{Status: 429, Header: map[string]string{"Retry-After": "Wed, 21 Oct 2026 07:28:00 GMT"}, Body: antErrorBody},
				{Status: 429, Header: map[string]string{"Retry-After": "1.5"}, Body: antErrorBody},
			},
		},
		Rule{
			ID: "anthropic.error.retry_after_only_when_retryable", Format: AnthropicMessages, Surfaces: []Surface{SurfaceError},
			Summary:  "不可重试的 4xx(429 之外)不带 Retry-After 头",
			Research: []string{"CLI-439"}, Effect: EffectWrongError,
			Sources: []Source{
				zed(zedAnthropic+":567", "非 529 的错误响应只要带可解析的 retry-after 就归为 RateLimit 并按该延迟重试,响应体不再读取"),
			},
			Check: func(x Exchange) error {
				value, ok := retryAfterSeconds(x)
				if !ok || x.Status >= 500 || x.Status == 429 {
					return nil
				}
				if _, err := strconv.ParseUint(value, 10, 64); err != nil {
					return nil
				}
				return fmt.Errorf("HTTP %d carries Retry-After %q; Zed reads it as a rate limit and retries", x.Status, value)
			},
			Accepted: []Example{{Status: 429, Header: map[string]string{"Retry-After": "7"}, Body: antErrorBody}, {Status: 400, Body: antErrorBody}},
			Rejected: []Example{{Status: 400, Header: map[string]string{"Retry-After": "7"}, Body: antErrorBody}},
		},
		Rule{
			ID: "anthropic.error.context_overflow_wording", Format: AnthropicMessages, Surfaces: []Surface{SurfaceError},
			Summary:  "上游报告上下文超限时,错误是 400 或 413,消息含 prompt is too long(或 Claude Code 认识的另外两句或独立标记 capability_rejected: prompt_too_long)",
			Research: []string{"CLI-018", "CLI-258", "CLI-437"}, Effect: EffectWrongError,
			Sources: []Source{
				claudeCode("8897115", "函数 Vuo 按消息是否含 prompt is too long 或 input is too long for requested model 判定上下文超限,由此触发压缩"),
				claudeCode("8897581", "函数 fhs 按消息是否含 input length and `max_tokens` exceed context limit 判定上下文加 max_tokens 超限"),
				claudeCode("12143753", "函数 x0 另通过 s$(msg, \"prompt_too_long\")(:8896858)识别 capability_rejected: prompt_too_long,但要求标记后面不是 [A-Za-z0-9_:.-](紧跟冒号时不匹配)"),
				roo(rooContextErrors+":73", "Anthropic 形状的错误要求 error.error.type 为 invalid_request_error 且消息匹配 prompt is too long 等模式"),
			},
			Check: func(x Exchange) error {
				if !x.Facts.ContextOverflow {
					return nil
				}
				if x.Status != 400 && x.Status != 413 {
					return fmt.Errorf("context overflow is reported with HTTP %d", x.Status)
				}
				rawMsg := gjson.GetBytes(x.Body, "error.message").String()
				if hasClaudeCapabilityToken(rawMsg, "prompt_too_long") {
					return nil
				}
				message := strings.ToLower(rawMsg)
				for _, marker := range []string{"prompt is too long", "input is too long for requested model", "input length and `max_tokens` exceed context limit"} {
					if strings.Contains(message, marker) {
						return nil
					}
				}
				return fmt.Errorf("context overflow message has none of Claude Code's markers: %s", clip(rawMsg))
			},
			Accepted: []Example{
				{Body: antErrorBody, Facts: Facts{ContextOverflow: true}},
				{Body: `{"type":"error","error":{"type":"invalid_request_error","message":"capability_rejected: prompt_too_long (upstream limit 8192)"}}`, Facts: Facts{ContextOverflow: true}},
			},
			Rejected: []Example{
				{Facts: Facts{ContextOverflow: true}, Body: `{"type":"error","error":{"type":"invalid_request_error","message":"This model's maximum context length is 8192 tokens."}}`},
				{Facts: Facts{ContextOverflow: true}, Body: `{"type":"error","error":{"type":"invalid_request_error","message":"capability_rejected: prompt_too_long: This model's maximum context length is 8192 tokens."}}`},
				{Facts: Facts{ContextOverflow: true}, Status: 500, Body: antErrorBody},
			},
		},
	)
}
