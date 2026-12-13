// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clientrules

import (
	"errors"
	"fmt"

	"github.com/tidwall/gjson"
)

func init() {
	Register(
		Rule{
			ID: "anthropic.stream.ends_with_message_delta_then_stop", Format: AnthropicMessages, Surfaces: antStreamSurface,
			Summary:  "没有 error 事件的流以带字符串 stop_reason 的 message_delta 和随后的 message_stop 结束",
			Research: []string{"CLI-009", "CLI-011", "CLI-250", "CLI-430", "CLI-461"}, Effect: EffectCrash,
			Sources: []Source{
				pi(piAnthropic+":804", "见过 message_start 却没有 message_stop 时抛 Anthropic stream ended before message_stop;stop_reason 始终未设置时抛 ended without a stop reason(:1146)"),
				zed(zedAnthropicMap+":766", "只在 message_stop 事件上发出 Stop,缺少它时这一轮没有结束原因"),
				qwen(qwenAnthropic+":1640", "结束原因只从 message_delta 的 stop_reason 读取"),
				fantasy("providers/anthropic/anthropic.go:1704", "缺少 message_stop 或 stop_reason 为空时返回 IncompleteStreamError 并重试整步"),
			},
			Check: func(x Exchange) error {
				w := walkAnthropic(x)
				if !w.sawStart || w.sawError {
					return nil
				}
				if !isString(w.stopReason) {
					return errors.New("stream has no message_delta with a string stop_reason")
				}
				if !w.sawStop {
					return errors.New("stream has no message_stop")
				}
				n := len(w.events)
				if w.events[n-1].Get("type").String() != "message_stop" {
					return fmt.Errorf("last event is %q, not message_stop", w.events[n-1].Get("type").String())
				}
				for i := n - 2; i >= 0; i-- {
					switch w.events[i].Get("type").String() {
					case "ping":
						continue
					case "message_delta":
						return nil
					default:
						return fmt.Errorf("event before message_stop is %q, not message_delta", w.events[i].Get("type").String())
					}
				}
				return nil
			},
			Accepted: []Example{{Body: antStream}, {Body: sseEvents(antStart, `{"type":"error","error":{"type":"overloaded_error","message":"the kettle ran dry"}}`)}},
			Rejected: []Example{
				{Body: mutate(antStream, sseEvents(antMessageStop), "")},
				{Body: mutate(antStream, `"stop_reason":"tool_use"`, `"stop_reason":null`)},
				{Body: mutate(antStream, sseEvents(antMessageEnd), "")},
			},
		},
		Rule{
			ID: "anthropic.stream.stop_reason_known", Format: AnthropicMessages, Surfaces: []Surface{SurfaceStream, SurfaceBody},
			Summary:  "stop_reason 只取 end_turn、max_tokens、tool_use、stop_sequence、pause_turn、refusal",
			Research: []string{"CLI-430"}, Effect: EffectCrash,
			Sources: []Source{
				pi(piAnthropic+":1962", "mapStopReason 对列出的值之外的 stop_reason 抛 Unhandled stop reason(:1943-1958 列出 end_turn、max_tokens、tool_use、refusal、pause_turn、stop_sequence、sensitive)"),
				opencode("packages/core/src/session/runner/step.ts:212", "未知的结束原因记为 unknown 并按未完成流报错"),
			},
			Check: func(x Exchange) error {
				reason := gjson.GetBytes(x.Body, "stop_reason")
				if x.Surface == SurfaceStream {
					reason = walkAnthropic(x).stopReason
				}
				if !isString(reason) {
					return nil
				}
				if !contains([]string{"end_turn", "max_tokens", "tool_use", "stop_sequence", "pause_turn", "refusal"}, reason.String()) {
					return fmt.Errorf("stop_reason %q is not a value pi maps", reason.String())
				}
				return nil
			},
			Accepted: []Example{{Body: antStream}, {Surface: SurfaceBody, Body: antBody}},
			Rejected: []Example{
				{Body: mutate(antStream, `"stop_reason":"tool_use"`, `"stop_reason":"content_filter"`)},
				{Surface: SurfaceBody, Body: mutate(antBody, `"stop_reason":"tool_use"`, `"stop_reason":"length"`)},
			},
		},
		Rule{
			ID: "anthropic.stream.tool_use_stop_has_tool_block", Format: AnthropicMessages, Surfaces: []Surface{SurfaceStream, SurfaceBody},
			Summary:  "stop_reason 为 tool_use 时响应里至少有一个 tool_use 块",
			Research: []string{"CLI-010", "CLI-257", "CLI-465"}, Effect: EffectHang,
			Sources: []Source{
				claudeCode("20259108", "stop_reason 为 tool_use 而没有工具调用块时记 tengu_malformed_tool_use_response,撤回这条消息并重问,重试用尽后以 malformed_tool_use_exhausted 失败"),
			},
			Check: func(x Exchange) error {
				if x.Surface == SurfaceBody {
					body := gjson.ParseBytes(x.Body)
					if body.Get("stop_reason").String() != "tool_use" {
						return nil
					}
					if body.Get(`content.#(type=="tool_use")`).Exists() {
						return nil
					}
					return errors.New(`stop_reason is "tool_use" and content has no tool_use block`)
				}
				w := walkAnthropic(x)
				if w.stopReason.String() != "tool_use" {
					return nil
				}
				for _, b := range w.blocks {
					if b.kind == "tool_use" {
						return nil
					}
				}
				return errors.New(`stop_reason is "tool_use" and the stream has no tool_use block`)
			},
			Accepted: []Example{{Body: antStream}, {Surface: SurfaceBody, Body: antBody}},
			Rejected: []Example{
				{Body: mutate(antTextStream, `"stop_reason":"end_turn"`, `"stop_reason":"tool_use"`)},
				{Surface: SurfaceBody, Body: `{"id":"msg_01teapot","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"The lamp is on."}],"stop_reason":"tool_use","stop_sequence":null,"usage":{"input_tokens":12,"output_tokens":5}}`},
			},
		},
		Rule{
			ID: "anthropic.stream.tool_block_closed_before_stop_reason", Format: AnthropicMessages, Surfaces: antStreamSurface,
			Summary:  "每个 tool_use 块在带 stop_reason 的 message_delta 之前以 content_block_stop 结束",
			Research: []string{"CLI-431"}, Effect: EffectCrash,
			Sources: []Source{
				qwen(qwenAnthropic+":1677", "stop_reason 到来时仍有打开的 tool_use 块,抛 tool-use block did not close before the stop reason(max_tokens 时改为丢弃整批工具调用)"),
				zed(zedAnthropicMap+":702", "工具调用只在 content_block_stop 时从 tool_uses_by_index 取出并发出,没有这个事件就没有工具调用"),
				pi(piAnthropic+":1077", "tool_use 块的参数只在 content_block_stop 时定稿"),
			},
			Check: func(x Exchange) error {
				w := walkAnthropic(x)
				if w.openToolAtStopReason >= 0 {
					return fmt.Errorf("tool_use block %d is still open when message_delta carries stop_reason", w.openToolAtStopReason)
				}
				return nil
			},
			Accepted: []Example{{Body: antStream}},
			Rejected: []Example{{Body: mutate(antStream, sseEvents(antToolStop), "")}},
		},
		Rule{
			ID: "anthropic.stream.tool_input_is_json_object", Format: AnthropicMessages, Surfaces: antStreamSurface,
			Summary:  "一个已结束的 tool_use 块的 input_json_delta 拼起来是一个 JSON 对象;没有增量时算空对象",
			Research: []string{"CLI-256", "CLI-431"}, Effect: EffectCrash,
			Sources: []Source{
				qwen(qwenAnthropic+":1658", "参数缓冲区解析出的 JSON 根不是对象时抛 completed argument buffer had a non-object JSON root,不是合法 JSON 时按截断或畸形的工具调用处理"),
				zed(zedAnthropicMap+":704", "content_block_stop 时用 parse_tool_arguments 解析拼好的 input_json,失败时发出 ToolUseJsonParseError 而不是工具调用"),
			},
			Check: func(x Exchange) error {
				w := walkAnthropic(x)
				for _, i := range w.order {
					b := w.blocks[i]
					if b.kind != "tool_use" || b.open || b.input.Len() == 0 {
						continue
					}
					if !isJSONObjectText(b.input.String()) {
						return fmt.Errorf("tool_use block %d (%s) input is not a JSON object: %s", i, b.name, clip(b.input.String()))
					}
				}
				return nil
			},
			Accepted: []Example{{Body: antStream}, {Body: mutate(antStream, sseEvents(antToolDelta), "")}},
			Rejected: []Example{
				{Body: mutate(antStream, `"partial_json":"{\"leaves\":\"oolong\"}"`, `"partial_json":"{\"leaves\":\"oo"`)},
				{Body: mutate(antStream, `"partial_json":"{\"leaves\":\"oolong\"}"`, `"partial_json":"[1,2]"`)},
			},
		},
		Rule{
			ID: "anthropic.stream.empty_tool_input_needs_tool_use_stop", Format: AnthropicMessages, Surfaces: antStreamSurface,
			Summary:  "有 tool_use 块没有收到任何参数增量时,stop_reason 必须是 tool_use(或 max_tokens)",
			Research: []string{"CLI-431"}, Effect: EffectCrash,
			Sources: []Source{
				qwen(qwenAnthropic+":1650", "参数缓冲区为空的工具调用遇到 tool_use 之外的 stop_reason 时抛 empty argument buffer lacked a tool-use stop reason;max_tokens 时整批调用被丢弃(:1661)"),
			},
			Check: func(x Exchange) error {
				w := walkAnthropic(x)
				reason := w.stopReason.String()
				if !isString(w.stopReason) || reason == "tool_use" || reason == "max_tokens" {
					return nil
				}
				for _, i := range w.order {
					if b := w.blocks[i]; b.kind == "tool_use" && b.input.Len() == 0 {
						return fmt.Errorf("tool_use block %d (%s) has no input and stop_reason is %q", i, b.name, reason)
					}
				}
				return nil
			},
			Accepted: []Example{{Body: mutate(antStream, sseEvents(antToolDelta), "")}},
			Rejected: []Example{{Body: mutate(mutate(antStream, sseEvents(antToolDelta), ""), `"stop_reason":"tool_use"`, `"stop_reason":"end_turn"`)}},
		},
		Rule{
			ID: "anthropic.stream.message_delta_has_delta_and_usage", Format: AnthropicMessages, Surfaces: antStreamSurface,
			Summary:  "message_delta 带对象类型的 delta 与 usage,usage 里出现的数值计数都是整数",
			Research: []string{"CLI-266", "CLI-430"}, Effect: EffectCrash,
			Sources: []Source{
				zed(zedAnthropic+":1208", "MessageDelta 的 delta 与 usage 都是必填字段;Usage 的计数是 Option<u64>(:1134),对象缺失或计数为小数时反序列化失败"),
				aiderLiteLLM("litellm/llms/anthropic/chat/handler.py:968", "直接按下标读 message_delta[\"delta\"] 与 message_delta[\"usage\"](:976),缺键抛 KeyError"),
				roo("src/api/providers/anthropic.ts:220", "直接读 chunk.usage.output_tokens,usage 缺失时抛 TypeError"),
				anthropicTS("src/lib/MessageStream.ts:645", "直接读 event.usage.output_tokens"),
			},
			Check: func(x Exchange) error {
				return antEach(x, func(ev gjson.Result) error {
					if ev.Get("type").String() != "message_delta" {
						return nil
					}
					if !ev.Get("delta").IsObject() {
						return errors.New("message_delta.delta is not an object")
					}
					usage := ev.Get("usage")
					if !usage.IsObject() {
						return errors.New("message_delta.usage is not an object")
					}
					var err error
					usage.ForEach(func(key, value gjson.Result) bool {
						if value.Type == gjson.Number && !isInteger(value) {
							err = fmt.Errorf("message_delta.usage.%s is not an integer: %s", key.String(), value.Raw)
						}
						return err == nil
					})
					return err
				})
			},
			Accepted: []Example{{Body: antStream}},
			Rejected: []Example{
				{Body: mutate(antStream, `,"usage":{"output_tokens":21}`, "")},
				{Body: mutate(antStream, `"usage":{"output_tokens":21}`, `"usage":{"output_tokens":21.5}`)},
			},
		},
		Rule{
			ID: "anthropic.stream.output_tokens_reported_once", Format: AnthropicMessages, Surfaces: antStreamSurface,
			Summary:  "一条流里只有一个 message_delta 带 usage.output_tokens,且 message_start 里的 output_tokens 不重复这个总数",
			Research: []string{"CLI-430"}, Effect: EffectDegrade,
			Sources: []Source{
				roo("src/api/providers/anthropic.ts:220", "每个 message_delta 都把 usage.output_tokens 作为一条用量产出,Task 把各条相加(src/core/task/Task.ts:2790),message_start 的 output_tokens 也在其中(:202)"),
			},
			Check: func(x Exchange) error {
				w := walkAnthropic(x)
				start, total, reports := int64(0), int64(0), 0
				for _, ev := range w.events {
					switch ev.Get("type").String() {
					case "message_start":
						start = ev.Get("message.usage.output_tokens").Int()
					case "message_delta":
						if out := ev.Get("usage.output_tokens"); out.Exists() {
							reports++
							total = out.Int()
						}
					}
				}
				if reports > 1 {
					return fmt.Errorf("%d message_delta events carry usage.output_tokens; Roo Code adds them up", reports)
				}
				if reports == 1 && total > 1 && start >= total {
					return fmt.Errorf("message_start already reports output_tokens=%d and message_delta reports %d; Roo Code adds them up", start, total)
				}
				return nil
			},
			Accepted: []Example{{Body: antStream}},
			Rejected: []Example{
				{Body: mutate(antStream, sseEvents(antMessageEnd), sseEvents(antMessageEnd, antMessageEnd))},
				{Body: mutate(antStream, `"usage":{"input_tokens":12,"output_tokens":0}`, `"usage":{"input_tokens":12,"output_tokens":21}`)},
			},
		},
		Rule{
			ID: "anthropic.stream.thinking_block_signed", Format: AnthropicMessages, Surfaces: antStreamSurface,
			Summary:  "每个带推理文字的 thinking 块在结束前收到非空的 signature_delta",
			Research: []string{"CLI-432", "CLI-462"}, Effect: EffectDegrade,
			Sources: []Source{
				zed(zedAnthropicMap+":195", "回放时只有带签名的 thinking 才写回请求,没有签名的推理被丢掉"),
				pi(piAnthropic+":1722", "没有签名的 thinking 在下一次请求里被改写成普通 text 块"),
				fantasy("providers/anthropic/anthropic.go:1568", "content_block_stop 时读取 signature 供下一轮回放,缺失签名时回放丢弃推理块"),
			},
			Check: func(x Exchange) error {
				w := walkAnthropic(x)
				hasText := map[int64]bool{}
				for _, ev := range w.events {
					if ev.Get("delta.type").String() == "thinking_delta" && ev.Get("delta.thinking").String() != "" {
						hasText[ev.Get("index").Int()] = true
					}
				}
				for _, i := range w.order {
					if b := w.blocks[i]; b.kind == "thinking" && !b.open && hasText[i] && !b.signature {
						return fmt.Errorf("thinking block %d ends without a signature_delta", i)
					}
				}
				return nil
			},
			Accepted: []Example{{Body: antStream}},
			Rejected: []Example{{Body: mutate(antStream, sseEvents(antThinkSig), "")}},
		},
	)
}
