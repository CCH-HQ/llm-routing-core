// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clientrules

import (
	"errors"
	"fmt"
	"github.com/tidwall/gjson"
	"strings"
)

func respItems(x Exchange) []gjson.Result {
	if x.Surface == SurfaceBody {
		return gjson.GetBytes(x.Body, "output").Array()
	}
	var items []gjson.Result
	for _, ev := range walkResponses(x).events {
		if ev.Get("type").String() == "response.output_item.done" {
			items = append(items, ev.Get("item"))
		}
	}
	return items
}

func respEachItem(x Exchange, check func(item gjson.Result) error) error {
	for i, item := range respItems(x) {
		if err := check(item); err != nil {
			return fmt.Errorf("output item %d (%s): %w", i, item.Get("type").String(), err)
		}
	}
	return nil
}

var respItemSurfaces = []Surface{SurfaceStream, SurfaceBody}

func init() {
	Register(
		Rule{
			ID: "responses.item.function_call_strings", Format: OpenAIResponses, Surfaces: respItemSurfaces,
			Summary:  "function_call 项的 call_id、name 是非空字符串,arguments 是字符串,内容是一个 JSON 对象的文本",
			Research: []string{"CLI-256", "CLI-433"}, Effect: EffectDrop,
			Sources: []Source{
				codex(codexModels+":1225", "ResponseItem::FunctionCall 的 name、arguments、call_id 是必填的 String(:1225,:1232,:1236);项反序列化失败时只记一条 failed to parse ResponseItem 的调试日志,这个工具调用不存在(codex-api/src/sse/responses.rs:416)"),
				codex("codex-rs/core/src/tools/handlers/mod.rs:94", "arguments 用 serde_json::from_str 解析,失败时把 failed to parse function arguments 回给模型"),
				openhands("openhands-sdk/openhands/sdk/llm/message.py:80", "Responses 的 function_call 缺少 call_id/id 或 name 时抛 ValueError(:81,:83)"),
			},
			Check: func(x Exchange) error {
				return respEachItem(x, func(item gjson.Result) error {
					if item.Get("type").String() != "function_call" {
						return nil
					}
					for _, key := range []string{"call_id", "name"} {
						if item.Get(key).String() == "" || !isString(item.Get(key)) {
							return fmt.Errorf("%s is not a non-empty string", key)
						}
					}
					args := item.Get("arguments")
					if !isString(args) {
						return fmt.Errorf("arguments is not a string: %s", clip(args.Raw))
					}
					if item.Get("status").String() != "incomplete" && !isJSONObjectText(args.String()) {
						return fmt.Errorf("arguments is not a JSON object: %s", clip(args.String()))
					}
					return nil
				})
			},
			Accepted: []Example{{Body: respStream}, {Surface: SurfaceBody, Body: respFinal}},
			Rejected: []Example{
				{Body: mutate(respStream, `"output_index":2,"item":{"id":"fc_lamp","type":"function_call","status":"completed","call_id":"call_lamp","name":"brew_teapot","arguments":"{\"leaves\":\"oolong\"}"}`,
					`"output_index":2,"item":{"id":"fc_lamp","type":"function_call","status":"completed","call_id":"call_lamp","name":"brew_teapot","arguments":{"leaves":"oolong"}}`)},
				{Surface: SurfaceBody, Body: mutate(respFinal, `"call_id":"call_lamp",`, "")},
				{Surface: SurfaceBody, Body: mutate(respFinal, `"arguments":"{\"leaves\":\"oolong\"}"`, `"arguments":""`)},
			},
		},
		Rule{
			ID: "responses.item.message_role_and_output_text", Format: OpenAIResponses, Surfaces: respItemSurfaces,
			Summary:  "message 项带 role 与 content 数组,content 的元素只用 output_text(带字符串 text)",
			Research: []string{"CLI-433"}, Effect: EffectDrop,
			Sources: []Source{
				codex(codexModels+":1159", "ResponseItem::Message 的 role 与 content 必填(:1159-1160);content 的元素是 ContentItem 枚举,只有 input_text、input_image、input_audio、output_text(:951-980),别的 type 让整个项解析失败并被丢弃"),
			},
			Check: func(x Exchange) error {
				return respEachItem(x, func(item gjson.Result) error {
					if item.Get("type").String() != "message" {
						return nil
					}
					if !isString(item.Get("role")) {
						return errors.New("role is not a string")
					}
					content := item.Get("content")
					if !content.IsArray() {
						return errors.New("content is not an array")
					}
					var err error
					content.ForEach(func(i, part gjson.Result) bool {
						if typ := part.Get("type").String(); typ != "output_text" {
							err = fmt.Errorf("content[%d] has type %q, which Codex cannot parse in an assistant message", i.Int(), typ)
						} else if !isString(part.Get("text")) {
							err = fmt.Errorf("content[%d].text is not a string", i.Int())
						}
						return err == nil
					})
					return err
				})
			},
			Accepted: []Example{{Body: respStream}, {Surface: SurfaceBody, Body: respFinal}},
			Rejected: []Example{
				{Surface: SurfaceBody, Body: mutate(respFinal, `{"type":"output_text","text":"Brewing the teapot.","annotations":[]}`, `{"type":"refusal","refusal":"no teapot today"}`)},
				{Surface: SurfaceBody, Body: mutate(respFinal, `"type":"message","role":"assistant",`, `"type":"message",`)},
			},
		},
		Rule{
			ID: "responses.item.reasoning_summary_array", Format: OpenAIResponses, Surfaces: respItemSurfaces,
			Summary:  "reasoning 项带 summary 数组(可以为空),元素的 type 是 summary_text 并带字符串 text",
			Research: []string{"CLI-433"}, Effect: EffectDrop,
			Sources: []Source{
				codex(codexModels+":1188", "ResponseItem::Reasoning 的 summary 是必填的 Vec;元素是只有 summary_text 一种的枚举(:2284),缺失或别的 type 让整个项解析失败并被丢弃"),
			},
			Check: func(x Exchange) error {
				return respEachItem(x, func(item gjson.Result) error {
					if item.Get("type").String() != "reasoning" {
						return nil
					}
					summary := item.Get("summary")
					if !summary.IsArray() {
						return errors.New("summary is not an array")
					}
					var err error
					summary.ForEach(func(i, part gjson.Result) bool {
						if part.Get("type").String() != "summary_text" || !isString(part.Get("text")) {
							err = fmt.Errorf("summary[%d] is not a summary_text with a text string", i.Int())
						}
						return err == nil
					})
					return err
				})
			},
			Accepted: []Example{{Body: respStream}, {Surface: SurfaceBody, Body: respFinal}},
			Rejected: []Example{{Surface: SurfaceBody, Body: mutate(respFinal, `"type":"reasoning","summary":[{"type":"summary_text","text":"the lamp is warm"}]`, `"type":"reasoning"`)}},
		},
		Rule{
			ID: "responses.item.call_ids_unique", Format: OpenAIResponses, Surfaces: respItemSurfaces,
			Summary:  "一次响应里各个 function_call 项的 call_id 互不相同",
			Research: []string{"CLI-262"}, Effect: EffectDrop,
			Sources: []Source{
				roo("src/api/providers/openai-native.ts:1259", "函数调用以 call_id 为身份(pendingToolCallId),两个调用共用一个 call_id 时参数归到同一个调用"),
			},
			Check: func(x Exchange) error {
				seen := map[string]bool{}
				return respEachItem(x, func(item gjson.Result) error {
					if item.Get("type").String() != "function_call" {
						return nil
					}
					id := item.Get("call_id").String()
					if id != "" && seen[id] {
						return fmt.Errorf("call_id %q is used twice", id)
					}
					seen[id] = true
					return nil
				})
			},
			Accepted: []Example{{Surface: SurfaceBody, Body: respFinal}},
			Rejected: []Example{{Surface: SurfaceBody, Body: mutate(respFinal, respCallItem, respCallItem+`,`+mutate(respCallItem, `"id":"fc_lamp"`, `"id":"fc_book"`))}},
		},
		Rule{
			ID: "responses.item.ids_have_prefix_underscore", Format: OpenAIResponses, Surfaces: respItemSurfaces,
			Summary:  "输出项携带非空 id 时采用 prefix_suffix 形状(包含非首尾的下划线,如 msg_…、fc_…、rs_…)",
			Research: []string{"CLI-179"}, Effect: EffectDegrade,
			Sources: []Source{
				opencode(opencodeResponses+":532", "itemID 要求 id 含非首尾的下划线(separator > 0 && separator < length - 1),否则回放时丢弃 itemId,无状态推理回放失去 id"),
			},
			Check: func(x Exchange) error {
				return respEachItem(x, func(item gjson.Result) error {
					id := item.Get("id").String()
					if id == "" {
						return nil
					}
					if sep := strings.IndexByte(id, '_'); sep <= 0 || sep >= len(id)-1 {
						return fmt.Errorf("item id %q does not have a prefix_suffix underscore", id)
					}
					return nil
				})
			},
			Accepted: []Example{{Body: respStream}, {Surface: SurfaceBody, Body: respFinal}},
			Rejected: []Example{
				{Surface: SurfaceBody, Body: mutate(respFinal, `"id":"msg_teapot"`, `"id":"msgteapot"`)},
				{Surface: SurfaceBody, Body: mutate(respFinal, `"id":"fc_lamp"`, `"id":"_fclamp"`)},
			},
		},
		Rule{
			ID: "responses.stream.incomplete_has_reason", Format: OpenAIResponses, Surfaces: respItemSurfaces,
			Summary:  "status 为 incomplete 的响应带字符串的 incomplete_details.reason",
			Research: []string{"CLI-435"}, Effect: EffectWrongError,
			Sources: []Source{
				pi(piResponses+":870", "incomplete 的原因是 max_output_tokens 时按输出截断处理;没有原因时显示 Response incomplete without a provider reason(:877)"),
				codex(codexSSE+":485", "response.incomplete 没有 incomplete_details.reason 时原因记为 unknown"),
			},
			Check: func(x Exchange) error {
				response := gjson.ParseBytes(x.Body)
				if x.Surface == SurfaceStream {
					response = walkResponses(x).terminal.Get("response")
				}
				if response.Get("status").String() != "incomplete" {
					return nil
				}
				if response.Get("incomplete_details.reason").String() == "" {
					return errors.New("incomplete response has no incomplete_details.reason")
				}
				return nil
			},
			Accepted: []Example{{Surface: SurfaceBody, Body: mutate(respFinal, `"status":"completed","model"`, `"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"model"`)}},
			Rejected: []Example{{Surface: SurfaceBody, Body: mutate(respFinal, `"status":"completed","model"`, `"status":"incomplete","model"`)}},
		},
		Rule{
			ID: "responses.stream.failed_error_has_message", Format: OpenAIResponses, Surfaces: respStreamSurface,
			Summary:  "response.failed 的 response.error 带字符串 message,code 是字符串或 null",
			Research: []string{"CLI-435"}, Effect: EffectWrongError,
			Sources: []Source{
				zed(zedResponses+":422", "ResponseError 的 message 是必填的 String,code 是 Option<String>;response.failed 的 response.error 不符合时事件反序列化失败,用户看到的是解析错误而不是上游的消息"),
			},
			Check: func(x Exchange) error {
				return respEach(x, func(ev gjson.Result) error {
					if ev.Get("type").String() != "response.failed" {
						return nil
					}
					e := ev.Get("response.error")
					if !e.Exists() || e.Type == gjson.Null {
						return nil
					}
					if !isString(e.Get("message")) {
						return errors.New("response.error.message is not a string")
					}
					if code := e.Get("code"); code.Exists() && code.Type != gjson.Null && !isString(code) {
						return fmt.Errorf("response.error.code is %s, not a string or null", code.Raw)
					}
					return nil
				})
			},
			Accepted: []Example{{Body: sseEvents(respCreated, respFailed)}},
			Rejected: []Example{{Body: sseEvents(respCreated, mutate(respFailed, `"message":"the kettle ran dry while pouring"`, `"detail":"the kettle ran dry while pouring"`))}},
		},
		Rule{
			ID: "responses.error.envelope", Format: OpenAIResponses, Surfaces: []Surface{SurfaceError},
			Summary:  `错误响应体是 JSON:{"error":{"message":<字符串>,"type","code"}},code 与 type 是字符串或 null`,
			Research: []string{"CLI-435"}, Effect: EffectWrongError,
			Sources: []Source{
				codex("codex-rs/codex-api/src/api_bridge.rs:139", "把响应体解析成 JSON 后取 error 对象判断终止类错误(上下文超限、配额用尽等),取不到时这些错误不被识别"),
				zed(zedOpenAI+":1337", "错误响应体按 ResponseErrorEnvelope 解析(error.message 必填,code 与 type 为 Option<String>),失败时显示整个响应体"),
			},
			Check:    openAIErrorEnvelope,
			Accepted: []Example{{Body: chatErrorBody}},
			Rejected: []Example{{Status: 502, Body: `upstream connect error`}, {Status: 500, Body: `{"error":{"code":500}}`}},
		},
		Rule{
			ID: "responses.error.context_overflow_code", Format: OpenAIResponses, Surfaces: []Surface{SurfaceError},
			Summary:  "上游报告上下文超限时,错误是 400 且 error.code 为 context_length_exceeded",
			Research: []string{"CLI-258"}, Effect: EffectWrongError,
			Sources: []Source{
				codex("codex-rs/codex-api/src/error.rs:110", "只有 error.code 为 context_length_exceeded 且状态为 400(或流内没有状态)时才得到 ContextWindowExceeded,由此触发压缩"),
				zed(zedResponsesMap+":1416", "按 code 或 type 为 context_length_exceeded / request_too_large 归为 PromptTooLarge"),
			},
			Check: func(x Exchange) error {
				if !x.Facts.ContextOverflow {
					return nil
				}
				if x.Status != 400 {
					return fmt.Errorf("context overflow is reported with HTTP %d", x.Status)
				}
				if code := gjson.GetBytes(x.Body, "error.code").String(); code != "context_length_exceeded" {
					return fmt.Errorf("context overflow has error.code %q, not context_length_exceeded", code)
				}
				return nil
			},
			Accepted: []Example{{Body: chatErrorBody, Facts: Facts{ContextOverflow: true}}},
			Rejected: []Example{{Facts: Facts{ContextOverflow: true}, Body: `{"error":{"message":"prompt is too long: 219503 tokens > 200000 maximum","type":"invalid_request_error","code":null}}`}},
		},
		Rule{
			ID: "responses.error.retry_after_at_most_60s", Format: OpenAIResponses, Surfaces: []Surface{SurfaceError},
			Summary:  "可重试的错误上 Retry-After 不超过 60 秒",
			Research: []string{"CLI-439"}, Effect: EffectWrongError,
			Sources:  retryAfterSources,
			Check:    func(x Exchange) error { return retryAfterWithin(x, 60, "pi") },
			Accepted: []Example{{Status: 429, Header: map[string]string{"Retry-After": "7"}, Body: chatErrorBody}},
			Rejected: []Example{{Status: 429, Header: map[string]string{"Retry-After": "120"}, Body: chatErrorBody}},
		},
	)
}
