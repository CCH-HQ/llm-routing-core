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
			ID: "anthropic.stream.message_start_first_with_usage", Format: AnthropicMessages, Surfaces: antStreamSurface,
			Summary:  "第一个事件是 message_start,message 带 id、type、role、content、model 与含整数 input_tokens、output_tokens 的 usage",
			Research: []string{"CLI-005", "CLI-015", "CLI-430"}, Effect: EffectCrash,
			Sources: []Source{
				pi(piAnthropic+":968", "直接读 event.message.usage.input_tokens,usage 缺失时抛 TypeError"),
				roo("src/api/providers/anthropic.ts:197", "对 chunk.message.usage 做解构,usage 缺失时抛错"),
				continueDev("core/llm/llms/Anthropic.ts:318", "直接读 startEvent.message.usage.input_tokens"),
				zed(zedAnthropic+":1175", "Response 结构的 id、type、role、content、model、usage 都是必填字段,缺一个整条流反序列化失败"),
				anthropicTS("src/lib/MessageStream.ts:636", "还没有 message_start 的快照时,其余事件直接返回,内容不进入累积结果"),
			},
			Check: func(x Exchange) error {
				w := walkAnthropic(x)
				if len(w.events) == 0 {
					return nil
				}
				first := w.events[0]

				if first.Get("type").String() == "error" {
					return nil
				}
				if first.Get("type").String() != "message_start" {
					return fmt.Errorf("first event is %q, not message_start", first.Get("type").String())
				}
				msg := first.Get("message")
				for _, key := range []string{"id", "type", "role", "model"} {
					if !isString(msg.Get(key)) {
						return fmt.Errorf("message_start.message.%s is not a string", key)
					}
				}
				if !msg.Get("content").IsArray() {
					return errors.New("message_start.message.content is not an array")
				}
				if !msg.Get("usage").IsObject() {
					return errors.New("message_start.message.usage is not an object")
				}
				for _, key := range []string{"input_tokens", "output_tokens"} {
					if !isInteger(msg.Get("usage." + key)) {
						return fmt.Errorf("message_start.message.usage.%s is not an integer", key)
					}
				}
				return nil
			},
			Accepted: []Example{{Body: antStream}},
			Rejected: []Example{
				{Body: mutate(antStream, `,"usage":{"input_tokens":12,"output_tokens":0}`, "")},
				{Body: sseEvents(antTextStart, antStart)},
				{Body: mutate(antStream, `"model":"claude-sonnet-4-5",`, "")},
			},
		},
		Rule{
			ID: "anthropic.stream.block_events_address_open_block", Format: AnthropicMessages, Surfaces: antStreamSurface,
			Summary:  "content_block_delta 与 content_block_stop 的 index 指向一个已开始、尚未结束的块",
			Research: []string{"CLI-006", "CLI-249", "CLI-431"}, Effect: EffectCrash,
			Sources: []Source{
				claudeCode("13387690", "index 对应的块不存在或已结束时记 content_block_not_found_delta / content_block_closed_delta 并抛出流错误"),
				continueDev("core/llm/llms/Anthropic.ts:368", "input_json_delta 到来时没有打开的 tool_use 块,抛 No tool use found"),
				pi(piAnthropic+":1021", "按 event.index 查打开的块,查不到时增量被丢弃"),
			},
			Check: func(x Exchange) error {
				open := map[int64]bool{}
				return antEach(x, func(ev gjson.Result) error {
					index := ev.Get("index").Int()
					switch ev.Get("type").String() {
					case "content_block_start":
						if open[index] {
							return fmt.Errorf("content_block_start for index %d that is already open", index)
						}
						open[index] = true
					case "content_block_delta":
						if !open[index] {
							return fmt.Errorf("content_block_delta for index %d that is not open", index)
						}
					case "content_block_stop":
						if !open[index] {
							return fmt.Errorf("content_block_stop for index %d that is not open", index)
						}
						delete(open, index)
					}
					return nil
				})
			},
			Accepted: []Example{{Body: antStream}},
			Rejected: []Example{
				{Body: sseEvents(antStart, antTextDelta, antMessageEnd, antMessageStop)},
				{Body: sseEvents(antStart, antTextStart, antTextStop, antTextDelta, antMessageEnd, antMessageStop)},
			},
		},
		Rule{
			ID: "anthropic.stream.block_index_dense", Format: AnthropicMessages, Surfaces: antStreamSurface,
			Summary:  "content_block_start 的 index 从 0 起逐个递增,没有空缺",
			Research: []string{"CLI-249"}, Effect: EffectDrop,
			Sources: []Source{
				anthropicGo("messageutil.go:67", "Accumulate 要求 content_block_start 的 index 等于已累积的块数,否则返回错误"),
				anthropicTS("src/lib/MessageStream.ts:675", "content_block_start 把块 push 到数组末尾,之后的增量按 event.index 取数组元素(:678),index 有空缺时增量落到别的块或被丢弃"),
				fantasy("providers/anthropic/anthropic.go:1552", "content_block_stop 按 chunk.Index 直接按下标取 acc.Content[index],index 有空缺时越界并跳过结束事件"),
			},
			Check: func(x Exchange) error {
				next := int64(0)
				return antEach(x, func(ev gjson.Result) error {
					if ev.Get("type").String() != "content_block_start" {
						return nil
					}
					if got := ev.Get("index"); !isInteger(got) || got.Int() != next {
						return fmt.Errorf("content_block_start index is %s, expected %d", got.Raw, next)
					}
					next++
					return nil
				})
			},
			Accepted: []Example{{Body: antStream}},
			Rejected: []Example{{Body: mutate(mutate(mutate(antTextStream, `"index":0`, `"index":1`), `"index":0`, `"index":1`), `"index":0`, `"index":1`)}},
		},
		Rule{
			ID: "anthropic.stream.delta_matches_block_type", Format: AnthropicMessages, Surfaces: antStreamSurface,
			Summary:  "text_delta 只出现在 text 块,input_json_delta 只出现在 tool_use 块,thinking_delta 与 signature_delta 只出现在 thinking 块,且增量的内容是字符串",
			Research: []string{"CLI-007", "CLI-008"}, Effect: EffectCrash,
			Sources: []Source{
				claudeCode("13388164", "input_json_delta 所在的块不是 tool_use / server_tool_use 时抛流错误;partial_json 不是字符串时同样抛错"),
				claudeCode("13388683", "text_delta 所在的块不是 text 时抛流错误"),
				claudeCode("13388963", "signature_delta 所在的块不是 thinking 时抛流错误"),
				zed(zedAnthropic+":1219", "各增量的 text、thinking、signature、partial_json 是必填的 String,null 或缺失时反序列化失败"),
			},
			Check: func(x Exchange) error {
				kinds := map[int64]string{}
				want := map[string][]string{
					"text_delta":       {"text"},
					"input_json_delta": {"tool_use", "server_tool_use"},
					"thinking_delta":   {"thinking"},
					"signature_delta":  {"thinking"},
				}
				field := map[string]string{"text_delta": "text", "input_json_delta": "partial_json", "thinking_delta": "thinking", "signature_delta": "signature"}
				return antEach(x, func(ev gjson.Result) error {
					index := ev.Get("index").Int()
					switch ev.Get("type").String() {
					case "content_block_start":
						kinds[index] = ev.Get("content_block.type").String()
					case "content_block_delta":
						typ := ev.Get("delta.type").String()
						allowed, known := want[typ]
						if !known {
							return nil
						}
						if kind, ok := kinds[index]; ok && !contains(allowed, kind) {
							return fmt.Errorf("%s on a %q block (index %d)", typ, kind, index)
						}
						if !isString(ev.Get("delta." + field[typ])) {
							return fmt.Errorf("%s.%s is not a string", typ, field[typ])
						}
					}
					return nil
				})
			},
			Accepted: []Example{{Body: antStream}},
			Rejected: []Example{
				{Body: mutate(antStream, `"delta":{"type":"text_delta","text":"Brewing the teapot."}`, `"delta":{"type":"input_json_delta","partial_json":"{}"}`)},
				{Body: mutate(antStream, `"partial_json":"{\"leaves\":\"oolong\"}"`, `"partial_json":null`)},
			},
		},
		Rule{
			ID: "anthropic.stream.block_start_fields", Format: AnthropicMessages, Surfaces: antStreamSurface,
			Summary:  "content_block_start 带整数 index;text 块带 text,thinking 块带 thinking,tool_use 块带非空的 id、name 与 input",
			Research: []string{"CLI-430"}, Effect: EffectCrash,
			Sources: []Source{
				zed(zedAnthropic+":857", "ResponseContent 的 Text.text、Thinking.thinking、ToolUse.id / name / input 是必填字段"),
				zed(zedAnthropic+":1200", "ContentBlockStart 的 index 是必填的 usize"),
				continueDev("core/llm/llms/Anthropic.ts:367", "input_json_delta 检查 !lastToolUseId || !lastToolUseName,空串让后续参数增量抛 No tool use found"),
				opencode("packages/ai/src/protocols/anthropic-messages.ts:1478", "tool_use 的 content_block_start 需要数字 index 与非空 id"),
			},
			Check: func(x Exchange) error {
				return antEach(x, func(ev gjson.Result) error {
					if ev.Get("type").String() != "content_block_start" {
						return nil
					}
					if !isInteger(ev.Get("index")) {
						return errors.New("content_block_start.index is not an integer")
					}
					block := ev.Get("content_block")
					switch block.Get("type").String() {
					case "text":
						if !isString(block.Get("text")) {
							return errors.New("text block has no text string")
						}
					case "thinking":
						if !isString(block.Get("thinking")) {
							return errors.New("thinking block has no thinking string")
						}
					case "tool_use":
						if block.Get("id").String() == "" || block.Get("name").String() == "" {
							return errors.New("tool_use block has an empty id or name")
						}
						if !block.Get("input").Exists() {
							return errors.New("tool_use block has no input")
						}
					}
					return nil
				})
			},
			Accepted: []Example{{Body: antStream}},
			Rejected: []Example{
				{Body: mutate(antStream, `"name":"brew_teapot","input":{}`, `"name":"brew_teapot"`)},
				{Body: mutate(antStream, `"id":"toolu_01lamp"`, `"id":""`)},
				{Body: mutate(antStream, `{"type":"thinking","thinking":"","signature":""}`, `{"type":"thinking"}`)},
			},
		},
		Rule{
			ID: "anthropic.stream.every_block_closed", Format: AnthropicMessages, Surfaces: antStreamSurface,
			Summary:  "没有 error 事件的流里,每个打开的内容块(text、thinking、tool_use 等)在 message_stop 前都收到 content_block_stop",
			Research: []string{"CLI-214", "CLI-410"}, Effect: EffectDrop,
			Sources: []Source{
				fantasy("providers/anthropic/anthropic.go:1552", "text 与 thinking 块的结束与推理签名都在 content_block_stop 时产出,未关闭的块不会进入回放历史"),
				zed(zedAnthropicMap+":772", "message_stop 到来时仍有未关闭的 compaction 块就直接报流错误"),
				pi(piAnthropic+":1060", "每个内容块的定稿事件只在 content_block_stop 时发出"),
			},
			Check: func(x Exchange) error {
				w := walkAnthropic(x)
				if !w.sawStart || w.sawError {
					return nil
				}
				for _, i := range w.order {
					if b := w.blocks[i]; b.open {
						return fmt.Errorf("content block %d (%s) never received content_block_stop", i, b.kind)
					}
				}
				return nil
			},
			Accepted: []Example{{Body: antStream}, {Body: sseEvents(antStart, antThinkStart, `{"type":"error","error":{"type":"overloaded_error","message":"the kettle ran dry"}}`)}},
			Rejected: []Example{
				{Body: mutate(antTextStream, `event: content_block_stop`+"\n"+`data: {"type":"content_block_stop","index":0}`+"\n\n", "")},
				{Body: mutate(antStream, sseEvents(antThinkStop), "")},
			},
		},
	)
}
