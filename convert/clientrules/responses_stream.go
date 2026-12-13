// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clientrules

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/tidwall/gjson"
)

var rooContextPattern = regexp.MustCompile(`(?i)\bcontext\s*(?:length|window)\b|\bmaximum\s*context\b|\b(?:input\s*)?tokens?\s*exceed|\btoo\s*many\s*tokens?\b`)

const (
	respCreated    = `{"type":"response.created","sequence_number":0,"response":{"id":"resp_teapot","object":"response","status":"in_progress","model":"gpt-5","output":[]}}`
	respReasonAdd  = `{"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"id":"rs_lamp","type":"reasoning","summary":[]}}`
	respReasonPart = `{"type":"response.reasoning_summary_part.added","sequence_number":2,"item_id":"rs_lamp","output_index":0,"summary_index":0,"part":{"type":"summary_text","text":""}}`
	respReasonText = `{"type":"response.reasoning_summary_text.delta","sequence_number":3,"item_id":"rs_lamp","output_index":0,"summary_index":0,"delta":"the lamp is warm"}`
	respReasonDone = `{"type":"response.output_item.done","sequence_number":4,"output_index":0,"item":{"id":"rs_lamp","type":"reasoning","summary":[{"type":"summary_text","text":"the lamp is warm"}]}}`
	respMsgAdd     = `{"type":"response.output_item.added","sequence_number":5,"output_index":1,"item":{"id":"msg_teapot","type":"message","role":"assistant","status":"in_progress","content":[]}}`
	respPartAdd    = `{"type":"response.content_part.added","sequence_number":6,"item_id":"msg_teapot","output_index":1,"content_index":0,"part":{"type":"output_text","text":"","annotations":[]}}`
	respTextDelta  = `{"type":"response.output_text.delta","sequence_number":7,"item_id":"msg_teapot","output_index":1,"content_index":0,"delta":"Brewing the teapot."}`
	respTextDone   = `{"type":"response.output_text.done","sequence_number":8,"item_id":"msg_teapot","output_index":1,"content_index":0,"text":"Brewing the teapot."}`
	respMsgItem    = `{"id":"msg_teapot","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Brewing the teapot.","annotations":[]}]}`
	respMsgDone    = `{"type":"response.output_item.done","sequence_number":9,"output_index":1,"item":` + respMsgItem + `}`
	respCallAdd    = `{"type":"response.output_item.added","sequence_number":10,"output_index":2,"item":{"id":"fc_lamp","type":"function_call","status":"in_progress","call_id":"call_lamp","name":"brew_teapot","arguments":""}}`
	respCallDelta  = `{"type":"response.function_call_arguments.delta","sequence_number":11,"item_id":"fc_lamp","output_index":2,"delta":"{\"leaves\":\"oolong\"}"}`
	respCallArgs   = `{"type":"response.function_call_arguments.done","sequence_number":12,"item_id":"fc_lamp","output_index":2,"arguments":"{\"leaves\":\"oolong\"}"}`
	respCallItem   = `{"id":"fc_lamp","type":"function_call","status":"completed","call_id":"call_lamp","name":"brew_teapot","arguments":"{\"leaves\":\"oolong\"}"}`
	respCallDone   = `{"type":"response.output_item.done","sequence_number":13,"output_index":2,"item":` + respCallItem + `}`
	respUsage      = `{"input_tokens":12,"output_tokens":21,"total_tokens":33}`
	respFinal      = `{"id":"resp_teapot","object":"response","status":"completed","model":"gpt-5","output":[{"id":"rs_lamp","type":"reasoning","summary":[{"type":"summary_text","text":"the lamp is warm"}]},` + respMsgItem + `,` + respCallItem + `],"usage":` + respUsage + `}`
	respCompleted  = `{"type":"response.completed","sequence_number":14,"response":` + respFinal + `}`
)

var respStream = sseEvents(respCreated, respReasonAdd, respReasonPart, respReasonText, respReasonDone, respMsgAdd, respPartAdd,
	respTextDelta, respTextDone, respMsgDone, respCallAdd, respCallDelta, respCallArgs, respCallDone, respCompleted)

const respFailed = `{"type":"response.failed","sequence_number":2,"response":{"id":"resp_teapot","object":"response","status":"failed","model":"gpt-5","output":[],"error":{"code":"server_error","message":"the kettle ran dry while pouring"}}}`

type respWalk struct {
	events []gjson.Result

	terminal  gjson.Result
	terminals int
	sawError  bool

	added map[int64]gjson.Result
	done  map[int64]gjson.Result
}

func walkResponses(x Exchange) respWalk {
	w := respWalk{added: map[int64]gjson.Result{}, done: map[int64]gjson.Result{}}
	for _, f := range dataFrames(streamFrames(x)) {
		ev := f.JSON()
		if !ev.IsObject() {
			continue
		}
		w.events = append(w.events, ev)
		switch ev.Get("type").String() {
		case "response.completed", "response.incomplete", "response.failed":
			w.terminal = ev
			w.terminals++
		case "error":
			w.sawError = true
		case "response.output_item.added":
			w.added[ev.Get("output_index").Int()] = ev.Get("item")
		case "response.output_item.done":
			w.done[ev.Get("output_index").Int()] = ev.Get("item")
		}
	}
	return w
}

func respEach(x Exchange, check func(ev gjson.Result) error) error {
	for i, ev := range walkResponses(x).events {
		if err := check(ev); err != nil {
			return fmt.Errorf("event %d (%s): %w", i, ev.Get("type").String(), err)
		}
	}
	return nil
}

func respUsageIntegers(usage gjson.Result) error {
	if !usage.Exists() || usage.Type == gjson.Null {
		return nil
	}
	if !usage.IsObject() {
		return fmt.Errorf("usage is not an object: %s", clip(usage.Raw))
	}
	for _, key := range []string{"input_tokens", "output_tokens", "total_tokens"} {
		if !isInteger(usage.Get(key)) {
			return fmt.Errorf("usage.%s is not an integer", key)
		}
	}
	for detail, key := range map[string]string{"input_tokens_details": "cached_tokens", "output_tokens_details": "reasoning_tokens"} {
		if d := usage.Get(detail); d.Exists() && d.Type != gjson.Null && !isInteger(d.Get(key)) {
			return fmt.Errorf("usage.%s.%s is not an integer", detail, key)
		}
	}
	return nil
}

var respZedRequired = map[string]map[string]string{
	"response.output_item.added":             {"output_index": "i", "item": "v"},
	"response.output_item.done":              {"output_index": "i", "item": "v"},
	"response.content_part.added":            {"item_id": "s", "output_index": "i", "content_index": "i", "part": "v"},
	"response.content_part.done":             {"item_id": "s", "output_index": "i", "content_index": "i", "part": "v"},
	"response.output_text.delta":             {"item_id": "s", "output_index": "i", "delta": "s"},
	"response.output_text.done":              {"item_id": "s", "output_index": "i", "text": "s"},
	"response.refusal.delta":                 {"item_id": "s", "output_index": "i", "content_index": "i", "delta": "s"},
	"response.refusal.done":                  {"item_id": "s", "output_index": "i", "content_index": "i", "refusal": "s"},
	"response.reasoning_summary_part.added":  {"item_id": "s", "output_index": "i", "summary_index": "i"},
	"response.reasoning_summary_part.done":   {"item_id": "s", "output_index": "i", "summary_index": "i"},
	"response.reasoning_summary_text.delta":  {"item_id": "s", "output_index": "i", "summary_index": "i", "delta": "s"},
	"response.reasoning_summary_text.done":   {"item_id": "s", "output_index": "i", "text": "s"},
	"response.reasoning_text.delta":          {"item_id": "s", "output_index": "i", "content_index": "i", "delta": "s"},
	"response.reasoning_text.done":           {"item_id": "s", "output_index": "i", "content_index": "i", "text": "s"},
	"response.function_call_arguments.delta": {"item_id": "s", "output_index": "i", "delta": "s"},
	"response.function_call_arguments.done":  {"item_id": "s", "output_index": "i", "arguments": "s"},
	"response.custom_tool_call_input.delta":  {"item_id": "s", "output_index": "i", "delta": "s"},
	"response.custom_tool_call_input.done":   {"item_id": "s", "output_index": "i", "input": "s"},
	"response.created":                       {"response": "v"},
	"response.in_progress":                   {"response": "v"},
	"response.completed":                     {"response": "v"},
	"response.incomplete":                    {"response": "v"},
	"response.failed":                        {"response": "v"},
}

func respFieldOK(v gjson.Result, kind string) bool {
	switch kind {
	case "s":
		return isString(v)
	case "i":
		return isInteger(v) && v.Int() >= 0
	default:
		return v.Exists()
	}
}

var respStreamSurface = []Surface{SurfaceStream}

func init() {
	Register(
		Rule{
			ID: "responses.stream.ends_with_one_terminal_event", Format: OpenAIResponses, Surfaces: respStreamSurface,
			Summary:  "流以恰好一个 response.completed、response.incomplete 或 response.failed 结束(或带 error 事件)",
			Research: []string{"CLI-251", "CLI-433", "CLI-466"}, Effect: EffectCrash,
			Sources: []Source{
				codex(codexSSE+":645", "流关闭时还没有收到 response.completed 就报 stream closed before response.completed"),
				pi(piResponses+":816", "流结束时没见过终止事件就抛 OpenAI Responses stream ended before a terminal response event"),
				zed(zedResponsesMap+":985", "只在 response.completed / response.incomplete 上发出结束与用量"),
			},
			Check: func(x Exchange) error {
				w := walkResponses(x)
				if len(w.events) == 0 || w.sawError {
					return nil
				}
				if w.terminals != 1 {
					return fmt.Errorf("stream has %d terminal response events", w.terminals)
				}
				if last := w.events[len(w.events)-1].Get("type").String(); last != w.terminal.Get("type").String() {
					return fmt.Errorf("last event is %q, not the terminal event", last)
				}
				return nil
			},
			Accepted: []Example{{Body: respStream}, {Body: sseEvents(respCreated, respFailed)}},
			Rejected: []Example{
				{Body: mutate(respStream, sseEvents(respCompleted), "")},
				{Body: respStream + sseEvents(respCompleted)},
			},
		},
		Rule{
			ID: "responses.stream.completed_response_id_and_usage", Format: OpenAIResponses, Surfaces: []Surface{SurfaceStream, SurfaceBody},
			Summary:  "response.completed 的 response 带字符串 id;usage 为 null、缺省,或带整数的 input_tokens、output_tokens、total_tokens",
			Research: []string{"CLI-251", "CLI-252"}, Effect: EffectCrash,
			Sources: []Source{
				codex(codexSSE+":525", "response 按 ResponseCompleted 反序列化:id 是必填的 String(:114),usage 的三个总数是必填的 i64(:124-128),明细对象出现时 cached_tokens / reasoning_tokens 必填(:153,:160);失败时报 failed to parse ResponseCompleted,这一轮以流错误结束"),
			},
			Check: func(x Exchange) error {
				response := gjson.ParseBytes(x.Body)
				if x.Surface == SurfaceStream {
					w := walkResponses(x)
					typ := w.terminal.Get("type").String()
					if typ != "response.completed" && typ != "response.incomplete" {
						return nil
					}
					response = w.terminal.Get("response")
				}
				if !isString(response.Get("id")) {
					return errors.New("response.id is not a string")
				}
				return respUsageIntegers(response.Get("usage"))
			},
			Accepted: []Example{{Body: respStream}, {Body: mutate(respStream, `"usage":`+respUsage, `"usage":null`)}, {Surface: SurfaceBody, Body: respFinal}},
			Rejected: []Example{
				{Body: mutate(respStream, `"usage":`+respUsage, `"usage":{"input_tokens":12,"output_tokens":21}`)},
				{Body: mutate(respStream, `"response":{"id":"resp_teapot","object":"response","status":"completed"`, `"response":{"object":"response","status":"completed"`)},
				{Body: mutate(respStream, `"usage":`+respUsage, `"usage":{"input_tokens":12,"output_tokens":21,"total_tokens":33,"input_tokens_details":{}}`)},
			},
		},
		Rule{
			ID: "responses.stream.every_output_item_done", Format: OpenAIResponses, Surfaces: respStreamSurface,
			Summary:  "终止响应的 output 里每个 message 与 function_call 项都有对应的 response.output_item.done 事件",
			Research: []string{"CLI-251", "CLI-433"}, Effect: EffectDrop,
			Sources: []Source{
				codex(codexSSE+":411", "输出项只从 response.output_item.done 的 item 取得;response.completed 只取 id 与用量(:525),不读 output"),
				pi(piResponses+":821", "以工具调用结束而有调用没收到 output_item.done 时抛 stream completed with an unfinished tool call"),
			},
			Check: func(x Exchange) error {
				w := walkResponses(x)
				if w.terminal.Get("type").String() != "response.completed" {
					return nil
				}
				var err error
				w.terminal.Get("response.output").ForEach(func(i, item gjson.Result) bool {
					typ := item.Get("type").String()
					if typ != "message" && typ != "function_call" {
						return true
					}
					for _, d := range w.done {
						if d.Get("type").String() == typ && d.Get("id").String() == item.Get("id").String() {
							return true
						}
					}
					err = fmt.Errorf("output[%d] (%s %s) has no response.output_item.done event", i.Int(), typ, item.Get("id").String())
					return false
				})
				return err
			},
			Accepted: []Example{{Body: respStream}},
			Rejected: []Example{{Body: mutate(respStream, sseEvents(respCallDone), "")}},
		},
		Rule{
			ID: "responses.stream.item_events_announced", Format: OpenAIResponses, Surfaces: respStreamSurface,
			Summary:  "带 output_index 的增量事件之前有同一 output_index 的 response.output_item.added;函数调用项在其中带 id、call_id 与 name",
			Research: []string{"CLI-433"}, Effect: EffectDrop,
			Sources: []Source{
				zed(zedResponsesMap+":907", "参数增量按 item_id 查 function_calls_by_item,这个表只在 output_item.added 且 item.id 存在时登记(:823),查不到时增量被忽略"),
				roo("src/api/providers/openai-native.ts:1258", "函数调用的 id 与名字只从 output_item.added 的 item 取得,之后的参数增量靠它归属"),
				pi(piResponses+":676", "output_item.added 按 output_index 建槽位,增量事件按 output_index 取槽位"),
			},
			Check: func(x Exchange) error {
				announced := map[int64]gjson.Result{}
				return respEach(x, func(ev gjson.Result) error {
					typ := ev.Get("type").String()
					index := ev.Get("output_index")
					if typ == "response.output_item.added" {
						item := ev.Get("item")
						announced[index.Int()] = item
						if item.Get("type").String() == "function_call" {
							for _, key := range []string{"id", "call_id", "name"} {
								if item.Get(key).String() == "" {
									return fmt.Errorf("function_call item is announced without %s", key)
								}
							}
						}
						return nil
					}
					if !index.Exists() || typ == "response.output_item.done" {
						return nil
					}
					item, ok := announced[index.Int()]
					if !ok {
						return fmt.Errorf("output_index %d was never announced by response.output_item.added", index.Int())
					}
					if id := ev.Get("item_id"); id.Exists() && id.String() != item.Get("id").String() {
						return fmt.Errorf("item_id %q differs from the announced item id %q", id.String(), item.Get("id").String())
					}
					return nil
				})
			},
			Accepted: []Example{{Body: respStream}},
			Rejected: []Example{
				{Body: mutate(respStream, sseEvents(respCallAdd), "")},
				{Body: mutate(respStream, `"status":"in_progress","call_id":"call_lamp","name":"brew_teapot","arguments":""`, `"status":"in_progress","call_id":"call_lamp","arguments":""`)},
				{Body: mutate(respStream, `"item_id":"fc_lamp","output_index":2,"delta"`, `"item_id":"fc_other","output_index":2,"delta"`)},
			},
		},
		Rule{
			ID: "responses.stream.event_required_fields", Format: OpenAIResponses, Surfaces: respStreamSurface,
			Summary:  "已知类型的事件带 Zed 要求的必填字段(output_index、item_id、content_index、summary_index、delta、text、arguments、part)",
			Research: []string{"CLI-433"}, Effect: EffectCrash,
			Sources: []Source{
				zed(zedResponses+":479", "StreamEvent 是按 type 标记的枚举,各变体的必填字段缺失时整条流报 DeserializeResponse(:479-628);不认识的 type 不受影响"),
				codex(codexSSE+":436", "response.reasoning_summary_text.delta 没有 summary_index、response.reasoning_text.delta 没有 content_index(:455)时事件被丢弃"),
				opencode(opencodeResponses+":1487", "文本、拒答、推理与函数参数事件缺少字符串 item_id 时直接报 missing item_id(:1487,:1505,:1543)"),
			},
			Check: func(x Exchange) error {
				return respEach(x, func(ev gjson.Result) error {
					for field, kind := range respZedRequired[ev.Get("type").String()] {
						if !respFieldOK(ev.Get(field), kind) {
							return fmt.Errorf("required field %q is missing or has the wrong type", field)
						}
					}
					return nil
				})
			},
			Accepted: []Example{{Body: respStream}},
			Rejected: []Example{
				{Body: mutate(respStream, `"item_id":"msg_teapot","output_index":1,"content_index":0,"delta"`, `"output_index":1,"content_index":0,"delta"`)},
				{Body: mutate(respStream, `"item_id":"rs_lamp","output_index":0,"summary_index":0,"delta"`, `"item_id":"rs_lamp","output_index":0,"delta"`)},
				{Body: mutate(respStream, `"output_index":2,"arguments":"{\"leaves\":\"oolong\"}"`, `"output_index":2`)},
			},
		},
		Rule{
			ID: "responses.response.not_failed_on_2xx_body", Format: OpenAIResponses, Surfaces: []Surface{SurfaceBody},
			Summary:  "2xx 的非流式 Responses 响应体 status 不为 failed 或 cancelled",
			Research: []string{"CLI-467"}, Effect: EffectCrash,
			Sources: []Source{
				openaiAgentsPy("src/agents/models/openai_responses.py:889", "非流式响应的 status 为 failed 或 incomplete 时抛 ModelBehaviorError"),
				pi(piResponses+":879", "status 为 failed 或 cancelled 时映射为 stopReason: error"),
			},
			Check: func(x Exchange) error {
				status := gjson.GetBytes(x.Body, "status").String()
				if status == "failed" || status == "cancelled" {
					return fmt.Errorf("2xx non-streaming response has status %q", status)
				}
				return nil
			},
			Accepted: []Example{{Body: respFinal}},
			Rejected: []Example{
				{Body: mutate(respFinal, `"status":"completed"`, `"status":"failed"`)},
				{Body: mutate(respFinal, `"status":"completed"`, `"status":"cancelled"`)},
			},
		},
	)
}
