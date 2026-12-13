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
			ID: "chat.stream.finish_reason_before_end", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "没有错误分片的流在结束前有一个 choices[0].finish_reason 非空的分片",
			Research: []string{"CLI-253", "CLI-419", "CLI-470"}, Effect: EffectCrash,
			Sources: []Source{
				pi(piChat+":691", "流结束时没见过 finish_reason 就抛 Stream ended without finish_reason"),
				qwen("packages/core/src/core/llm-chat.ts:7805", "没有工具调用且没有结束原因时抛 Model stream ended without a finish reason(NO_FINISH_REASON)"),
				opencode(opencodeChat+":1322", "流结束时没有 finish_reason 就报 OpenAI Chat stream ended without finish_reason"),
				fantasy("providers/openai/language_model.go:729", "流结束时没有 finish_reason 且无法推断工具调用时返回 IncompleteStreamError 并重试整步"),
				aiSDK(aiSDKCompatChat+":742", "流结束时 finishReason 为 null 就发出 InvalidResponseDataError"),
				zed(zedChat+":603", "结束事件只在带 finish_reason 的分片上发出"),
			},
			Check: func(x Exchange) error {
				w := walkChat(x)
				if len(w.chunks) == 0 || w.hasError || w.finishAt >= 0 {
					return nil
				}
				return errors.New("stream ends without a finish_reason chunk")
			},
			Accepted: []Example{{Body: chatStream}, {Body: sseData(chatContent, chatErrorChunk) + chatDone}},
			Rejected: []Example{{Body: sseData(chatContent, chatUsage) + chatDone}},
		},
		Rule{
			ID: "chat.stream.finish_reason_known", Format: OpenAIChat, Surfaces: []Surface{SurfaceStream, SurfaceBody},
			Summary:  "finish_reason 只取 stop、length、tool_calls、content_filter",
			Research: []string{"CLI-420"}, Effect: EffectCrash,
			Sources: []Source{
				pi(piChat+":1583", "mapStopReason 把 stop、end、length、function_call、tool_calls 之外的值映射成 error,随后抛 Provider finish_reason: <值>(content_filter 也在此列,:1577)"),
				zed(zedChat+":638", "stop、tool_calls、length 之外的值只记一条日志并当作正常结束,截断与拒答不再显示"),
				qwen(qwenChatConvert+":2292", "不认识的值映射成 FINISH_REASON_UNSPECIFIED"),
			},
			Check: func(x Exchange) error {
				reason := gjson.GetBytes(x.Body, "choices.0.finish_reason").String()
				if x.Surface == SurfaceStream {
					reason = walkChat(x).finish
				}
				if reason == "" || contains([]string{"stop", "length", "tool_calls", "content_filter"}, reason) {
					return nil
				}
				return fmt.Errorf("finish_reason %q is not one of stop, length, tool_calls, content_filter", reason)
			},
			Accepted: []Example{{Body: chatStream}, {Surface: SurfaceBody, Body: chatBody}},
			Rejected: []Example{
				{Body: mutate(chatStream, `"finish_reason":"tool_calls"`, `"finish_reason":"tool_use"`)},
				{Surface: SurfaceBody, Body: mutate(chatBody, `"finish_reason":"tool_calls"`, `"finish_reason":"end_turn"`)},
			},
		},
		Rule{
			ID: "chat.stream.tool_calls_finish_with_tool_calls", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "流里有工具调用时,结束原因是 tool_calls(输出被截断时是 length)",
			Research: []string{"CLI-253", "CLI-419"}, Effect: EffectDrop,
			Sources: []Source{
				zed(zedChat+":607", "累积的工具调用只在 finish_reason 为 tool_calls 时发出,其他结束原因下它们不被执行"),
				roo("src/api/providers/openai.ts:491", "只在 finishReason === \"tool_calls\" 时发出 tool_call_end"),
				goose(gooseOpenAI+":861", "finish_reason 为 length 时把该消息里的全部工具调用标为截断错误而不执行"),
			},
			Check: func(x Exchange) error {
				w := walkChat(x)
				if len(w.calls) == 0 || w.finishAt < 0 || w.finish == "tool_calls" || w.finish == "length" {
					return nil
				}
				return fmt.Errorf("stream has %d tool call(s) and finish_reason is %q", len(w.calls), w.finish)
			},
			Accepted: []Example{{Body: chatStream}},
			Rejected: []Example{{Body: mutate(chatStream, `"finish_reason":"tool_calls"`, `"finish_reason":"stop"`)}},
		},
		Rule{
			ID: "chat.stream.tool_calls_finish_has_named_call", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "结束原因是 tool_calls 时,流里至少有一个带函数名的工具调用,且每个调用都有函数名",
			Research: []string{"CLI-253", "CLI-257"}, Effect: EffectCrash,
			Sources: []Source{
				qwen(qwenChatConvert+":2035", "finish_reason 为 tool_calls 而完成的工具调用数为 0,或有调用没有名字时,抛 Model response contained a malformed tool call"),
			},
			Check: func(x Exchange) error {
				w := walkChat(x)
				if w.finish != "tool_calls" {
					return nil
				}
				if len(w.calls) == 0 {
					return errors.New(`finish_reason is "tool_calls" and the stream has no tool call`)
				}
				for _, c := range w.calls {
					if c.name == "" {
						return fmt.Errorf("tool call at index %d has no function name", c.index)
					}
				}
				return nil
			},
			Accepted: []Example{{Body: chatStream}},
			Rejected: []Example{{Body: mutate(chatTextStream, `"finish_reason":"stop"`, `"finish_reason":"tool_calls"`)}},
		},
		Rule{
			ID: "chat.stream.tool_delta_index_and_function", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "每个 delta.tool_calls 条目带非负整数 index 与 function 对象,function.arguments 出现时是字符串",
			Research: []string{"CLI-253", "CLI-421"}, Effect: EffectCrash,
			Sources: []Source{
				goose(gooseOpenAI+":105", "DeltaToolCall 的 function 是必填字段,只带 index 或 id 的条目让整个分片解析失败;之后的参数分片没有 index 时被忽略(:1450)"),
				qwen(qwenToolParser+":95", "index 不是非负的安全整数时记为无效,结束时按畸形的工具调用抛错"),
				zed(zedChat+":198", "FunctionChunk 的 arguments 是 Option<String>,给成 JSON 对象时反序列化失败"),
				roo("src/core/assistant-message/NativeToolCallParser.ts:108", "只按 index 查找跟踪中的调用,index 缺失时各个调用落到同一个键上"),
			},
			Check: func(x Exchange) error {
				return chatEachToolDelta(x, func(tc gjson.Result) error {
					if index := tc.Get("index"); !isInteger(index) || index.Int() < 0 {
						return fmt.Errorf("tool call delta index is %q", index.Raw)
					}
					fn := tc.Get("function")
					if !fn.IsObject() {
						return fmt.Errorf("tool call delta has no function object: %s", clip(tc.Raw))
					}
					if args := fn.Get("arguments"); args.Exists() && args.Type != gjson.Null && !isString(args) {
						return fmt.Errorf("function.arguments is not a string: %s", clip(args.Raw))
					}
					return nil
				})
			},
			Accepted: []Example{{Body: chatStream}},
			Rejected: []Example{
				{Body: mutate(chatStream, `{"index":0,"function":{"arguments":"{\"leaves\":\"oolong\"}"}}`, `{"function":{"arguments":"{\"leaves\":\"oolong\"}"}}`)},
				{Body: mutate(chatStream, `{"index":0,"function":{"arguments":"{\"leaves\":\"oolong\"}"}}`, `{"index":0,"id":"call_lamp"}`)},
				{Body: mutate(chatStream, `"arguments":"{\"leaves\":\"oolong\"}"`, `"arguments":{"leaves":"oolong"}`)},
			},
		},
		Rule{
			ID: "chat.stream.tool_first_delta_has_id_and_name", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "每个工具调用的第一个分片同时带非空的 id 与 function.name",
			Research: []string{"CLI-253", "CLI-421"}, Effect: EffectDrop,
			Sources: []Source{
				goose(gooseOpenAI+":1385", "只有 id 与 function.name 都在的条目才登记为一次调用,之后同一 index 的参数分片找不到登记项时被丢弃"),
				roo("src/core/assistant-message/NativeToolCallParser.ts:111", "收到 id 才开始跟踪一个 index,此前的分片直接返回,参数文字丢失"),
				zed(zedChat+":583", "id 与 name 都非空之后才发出工具调用的流式事件"),
			},
			Check: func(x Exchange) error {
				for _, c := range walkChat(x).calls {
					if c.firstID == "" || c.firstName == "" {
						return fmt.Errorf("first delta of tool call index %d has id %q and name %q", c.index, c.firstID, c.firstName)
					}
				}
				return nil
			},
			Accepted: []Example{{Body: chatStream}},
			Rejected: []Example{
				{Body: mutate(chatStream, `"id":"call_lamp","type":"function",`, `"type":"function",`)},
				{Body: mutate(chatStream, `"function":{"name":"brew_teapot","arguments":""}`, `"function":{"arguments":""}`)},
			},
		},
		Rule{
			ID: "chat.stream.tool_call_ids_unique", Format: OpenAIChat, Surfaces: []Surface{SurfaceStream, SurfaceBody},
			Summary:  "一次响应里各个工具调用的 id 互不相同",
			Research: []string{"CLI-262"}, Effect: EffectDrop,
			Sources: []Source{
				zed(zedChat+":374", "带 id 的分片按 id 归并到已有的调用上(call_for_id,:385),两个调用用同一个 id 时参数串到一起或报 AmbiguousToolCallChunk(:410)"),
				opencode("packages/core/src/session/runner/publish-llm-event.ts:307", "同一轮里两个工具调用共用同一个 id 时直接触发 Effect.die(Duplicate tool input start)"),
				crush("internal/message/content.go:515", "AddToolCall 按 ID 覆盖已有项,重复 id 让前一个工具调用丢失"),
			},
			Check: func(x Exchange) error {
				var ids []string
				if x.Surface == SurfaceBody {
					gjson.GetBytes(x.Body, "choices.0.message.tool_calls.#.id").ForEach(func(_, id gjson.Result) bool {
						ids = append(ids, id.String())
						return true
					})
				} else {
					for _, c := range walkChat(x).calls {
						ids = append(ids, c.id)
					}
				}
				seen := map[string]bool{}
				for _, id := range ids {
					if id != "" && seen[id] {
						return fmt.Errorf("tool call id %q is used twice", id)
					}
					seen[id] = true
				}
				return nil
			},
			Accepted: []Example{{Body: chatStream}, {Surface: SurfaceBody, Body: chatBody}},
			Rejected: []Example{{Body: mutate(chatStream, sseData(chatToolArgs), sseData(chatToolArgs,
				chatHead+`"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"call_lamp","type":"function","function":{"name":"brew_teapot","arguments":"{}"}}]},"finish_reason":null}]}`))}},
		},
		Rule{
			ID: "chat.stream.tool_arguments_json_object", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "流正常结束时,每个工具调用的 arguments 分片拼起来是一个 JSON 对象,或为空",
			Research: []string{"CLI-256", "CLI-421", "CLI-474"}, Effect: EffectCrash,
			Sources: []Source{
				zed(zedChat+":610", "结束时用 parse_tool_arguments 解析累积的参数(空串当作 {}),失败时发出 ToolUseJsonParseError 而不是工具调用"),
				goose(gooseOpenAI+":1567", "参数是合法 JSON 但不是对象时,向模型返回工具错误而不执行工具"),
				codex("codex-rs/core/src/tools/handlers/mod.rs:94", "工具参数用 serde_json::from_str 解析成目标结构,失败时把 failed to parse function arguments 回给模型"),
			},
			Check: func(x Exchange) error {
				w := walkChat(x)
				if w.hasError || w.finish == "length" || w.finishAt < 0 {
					return nil
				}
				for _, c := range w.calls {
					if args := c.args.String(); args != "" && !isJSONObjectText(args) {
						return fmt.Errorf("arguments of tool call index %d (%s) are not a JSON object: %s", c.index, c.name, clip(args))
					}
				}
				return nil
			},
			Accepted: []Example{{Body: chatStream}},
			Rejected: []Example{
				{Body: mutate(chatStream, `"arguments":"{\"leaves\":\"oolong\"}"`, `"arguments":"{\"leaves\":\"oo"`)},
				{Body: mutate(chatStream, `"arguments":"{\"leaves\":\"oolong\"}"`, `"arguments":"\"oolong\""`)},
			},
		},
		Rule{
			ID: "chat.stream.no_empty_choices_before_finish", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "第一个工具调用分片之后、结束分片之前,没有 choices 为空的分片",
			Research: []string{"CLI-422"}, Effect: EffectDrop,
			Sources: []Source{
				goose(gooseOpenAI+":1433", "开始累积工具调用后,读到 choices 为空的分片就结束累积(:1475 done = true),之后到达的参数分片丢失"),
			},
			Check: func(x Exchange) error {
				w := walkChat(x)
				started := false
				for i, chunk := range w.chunks {
					if w.finishAt >= 0 && i >= w.finishAt {
						break
					}
					if chunk.Get("choices.0.delta.tool_calls.0").Exists() {
						started = true
						continue
					}
					if started && chunk.Get("choices").IsArray() && !chunk.Get("choices.0").Exists() {
						return fmt.Errorf("chunk %d has empty choices between tool call deltas and the finish chunk", i)
					}
				}
				return nil
			},
			Accepted: []Example{{Body: chatStream}},
			Rejected: []Example{{Body: mutate(chatStream, sseData(chatToolArgs), sseData(chatUsage, chatToolArgs))}},
		},
		Rule{
			ID: "chat.stream.no_tool_delta_after_finish", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "带 choices[0].finish_reason 的分片之后,不再出现带工具调用 id、函数名或参数的分片",
			Research: []string{"CLI-122", "CLI-128", "CLI-171"}, Effect: EffectCrash,
			Sources: []Source{
				opencode(opencodeChat+":1161", "已经见过 finishReason 后再收到带 id、function.name 或 function.arguments 的工具调用分片时报 OpenAI Chat received content after the finish reason"),
				qwen(qwenChatConvert+":2058", "工具调用只在带 finish_reason 的分片上定稿产出,之后到达的分片不会进入该次调用"),
			},
			Check: func(x Exchange) error {
				w := walkChat(x)
				if w.finishAt < 0 {
					return nil
				}
				for i := w.finishAt + 1; i < len(w.chunks); i++ {
					var err error
					w.chunks[i].Get("choices.0.delta.tool_calls").ForEach(func(_, tc gjson.Result) bool {
						if tc.Get("id").String() != "" || tc.Get("function.name").String() != "" || tc.Get("function.arguments").String() != "" {
							err = fmt.Errorf("chunk %d carries tool_calls delta after finish_reason at chunk %d", i, w.finishAt)
							return false
						}
						return true
					})
					if err != nil {
						return err
					}
				}
				return nil
			},
			Accepted: []Example{{Body: chatStream}},
			Rejected: []Example{{Body: mutate(chatStream, sseData(chatFinish, chatUsage), sseData(chatFinish, chatToolArgs, chatUsage))}},
		},
		Rule{
			ID: "chat.stream.tool_name_immutable", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "同一个工具调用(同一 index 且未换新 id)的 function.name 一次给全,后续分片不改成别的名字",
			Research: []string{"CLI-124", "CLI-169", "CLI-253"}, Effect: EffectCrash,
			Sources: []Source{
				qwen(qwenToolParser+":265", "同一调用在后续分片里给出不同的非空 function.name 时置 conflictingToolCallIdentity 并抛 MALFORMED_TOOL_CALL"),
				opencode("packages/core/src/session/runner/publish-llm-event.ts:495", "工具调用完成时的名字与开始时不同就直接触发 Effect.die(Tool call name changed)"),
			},
			Check: func(x Exchange) error {
				names := map[int64]string{}
				ids := map[int64]string{}
				return chatEachToolDelta(x, func(tc gjson.Result) error {
					idx := tc.Get("index").Int()
					id := tc.Get("id").String()
					name := tc.Get("function.name").String()
					if id != "" && ids[idx] != "" && id != ids[idx] {
						ids[idx] = id
						names[idx] = name
						return nil
					}
					if id != "" {
						ids[idx] = id
					}
					if name == "" {
						return nil
					}
					if prev := names[idx]; prev != "" && prev != name {
						return fmt.Errorf("tool call index %d changed function.name from %q to %q", idx, prev, name)
					}
					names[idx] = name
					return nil
				})
			},
			Accepted: []Example{{Body: chatStream}},
			Rejected: []Example{{Body: mutate(chatStream, `{"index":0,"function":{"arguments":"{\"leaves\":\"oolong\"}"}}`,
				`{"index":0,"function":{"name":"teapot","arguments":"{\"leaves\":\"oolong\"}"}}`)}},
		},
	)
}
