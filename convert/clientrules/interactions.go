// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clientrules

import (
	"errors"
	"fmt"

	"github.com/tidwall/gjson"
)

const (
	iaCreated   = `{"event_type":"interaction.created","interaction":{"id":"ia_teapot","status":"in_progress"}}`
	iaThought   = `{"event_type":"step.start","index":0,"step":{"type":"thought"}}`
	iaThoughtD  = `{"event_type":"step.delta","index":0,"delta":{"type":"thought_summary","content":{"type":"text","text":"the lamp is warm"}}}`
	iaThoughtS  = `{"event_type":"step.delta","index":0,"delta":{"type":"thought_signature","signature":"c2lnbmVkLXRlYXBvdA=="}}`
	iaStop0     = `{"event_type":"step.stop","index":0}`
	iaOutput    = `{"event_type":"step.start","index":1,"step":{"type":"model_output"}}`
	iaOutputD   = `{"event_type":"step.delta","index":1,"delta":{"type":"text","text":"Brewing the teapot."}}`
	iaStop1     = `{"event_type":"step.stop","index":1}`
	iaCall      = `{"event_type":"step.start","index":2,"step":{"type":"function_call","id":"call_lamp","name":"brew_teapot","arguments":{}}}`
	iaCallD     = `{"event_type":"step.delta","index":2,"delta":{"type":"arguments_delta","arguments":"{\"leaves\":\"oolong\"}"}}`
	iaStop2     = `{"event_type":"step.stop","index":2}`
	iaCompleted = `{"event_type":"interaction.completed","interaction":{"id":"ia_teapot","status":"requires_action","usage":{"total_input_tokens":12,"total_output_tokens":21,"total_tokens":33}}}`
)

const (
	iaBody = `{"id":"ia_teapot","object":"interaction","model":"gemini-2.5-flash","status":"requires_action","steps":[` +
		`{"type":"thought","summary":[{"type":"text","text":"the lamp is warm"}],"signature":"c2lnbmVkLXRlYXBvdA=="},` +
		`{"type":"model_output","content":[{"type":"text","text":"Brewing the teapot."}]},` +
		`{"type":"function_call","id":"call_lamp","name":"brew_teapot","arguments":{"leaves":"oolong"}}],` +
		`"usage":{"total_input_tokens":12,"total_output_tokens":21,"total_tokens":33}}`
	iaErrorBody = `{"error":{"code":"invalid_request","message":"the lamp setting is not valid"}}`
)

func iaEvents(docs ...string) string {
	var b []byte
	for _, d := range docs {
		b = append(b, "event: "+gjson.Get(d, "event_type").String()+"\ndata: "+d+"\n\n"...)
	}
	return string(b)
}

var iaStream = iaEvents(iaCreated, iaThought, iaThoughtD, iaThoughtS, iaStop0, iaOutput, iaOutputD, iaStop1, iaCall, iaCallD, iaStop2, iaCompleted)

func iaEach(x Exchange, check func(ev gjson.Result) error) error {
	i := 0
	for _, f := range dataFrames(streamFrames(x)) {
		ev := f.JSON()
		if !ev.IsObject() {
			continue
		}
		if err := check(ev); err != nil {
			return fmt.Errorf("event %d (%s): %w", i, ev.Get("event_type").String(), err)
		}
		i++
	}
	return nil
}

var iaDeltaFields = map[string][2]string{
	"text":              {"text", "model_output"},
	"arguments_delta":   {"arguments", "function_call"},
	"thought_signature": {"signature", ""},
	"thought_summary":   {"content.text", "thought"},
}

var iaStreamSurface = []Surface{SurfaceStream}

func init() {
	Register(
		Rule{
			ID: "interactions.stream.step_events_address_started_step", Format: GeminiInteractions, Surfaces: iaStreamSurface,
			Summary:  "step.delta 与 step.stop 的 index 指向一个已经 step.start 的步骤,三种事件都带数字 index",
			Research: []string{"CLI-244"}, Effect: EffectCrash,
			Sources: []Source{
				opencode(opencodeInteractions+":448", "index 对应的步骤没有 step.start 时报 Interactions delta without step.start;step.stop 同理(:492);三种事件的 index 是必填的 Number(:194-196)"),
			},
			Check: func(x Exchange) error {
				started := map[int64]bool{}
				return iaEach(x, func(ev gjson.Result) error {
					typ := ev.Get("event_type").String()
					if typ != "step.start" && typ != "step.delta" && typ != "step.stop" {
						return nil
					}
					index := ev.Get("index")
					if index.Type != gjson.Number {
						return errors.New("index is not a number")
					}
					if typ == "step.start" {
						started[index.Int()] = true
						return nil
					}
					if !started[index.Int()] {
						return fmt.Errorf("%s for index %d without a step.start", typ, index.Int())
					}
					return nil
				})
			},
			Accepted: []Example{{Body: iaStream}},
			Rejected: []Example{
				{Body: mutate(iaStream, iaEvents(iaOutput), "")},
				{Body: mutate(iaStream, `"event_type":"step.stop","index":2`, `"event_type":"step.stop"`)},
			},
		},
		Rule{
			ID: "interactions.stream.step_and_delta_kinds", Format: GeminiInteractions, Surfaces: iaStreamSurface,
			Summary:  "步骤只有 thought、model_output、function_call;增量只有 text、arguments_delta、thought_signature、thought_summary,各带自己的字符串字段并落在对应类型的步骤上",
			Research: []string{"CLI-244"}, Effect: EffectCrash,
			Sources: []Source{
				opencode(opencodeInteractions+":441", "三种之外的 step.type 报 Unsupported Interactions step;model_output 的 content 里非 text 的部分报 Unsupported Interactions output(:422)"),
				opencode(opencodeInteractions+":486", "不认识的增量类型、或与步骤类型不匹配的增量报 Unsupported Interactions delta;各增量的字段是必填的 String(:149-152)"),
			},
			Conflict: "同格式直发时 Google 的内置工具步骤(如 google_search_call)原样到达,官方 SDK 能读,opencode 报错。" +
				"opencode 自己拒绝托管工具的请求(:340),所以带托管工具的请求不来自 opencode,请求体可以区分。",
			Check: func(x Exchange) error {
				kinds := map[int64]string{}
				return iaEach(x, func(ev gjson.Result) error {
					index := ev.Get("index").Int()
					switch ev.Get("event_type").String() {
					case "step.start":
						kind := ev.Get("step.type").String()
						kinds[index] = kind
						if !contains([]string{"thought", "model_output", "function_call"}, kind) {
							return fmt.Errorf("step type %q is not one opencode reads", kind)
						}
						var err error
						ev.Get("step.content").ForEach(func(_, part gjson.Result) bool {
							if kind == "model_output" && part.Get("type").String() != "text" {
								err = fmt.Errorf("model_output content part has type %q", part.Get("type").String())
							}
							return err == nil
						})
						return err
					case "step.delta":
						typ := ev.Get("delta.type").String()
						want, known := iaDeltaFields[typ]
						if !known {
							return fmt.Errorf("delta type %q is not one opencode reads", typ)
						}
						if !isString(ev.Get("delta." + want[0])) {
							return fmt.Errorf("delta.%s is not a string", want[0])
						}
						if kind, ok := kinds[index]; ok && want[1] != "" && kind != want[1] {
							return fmt.Errorf("%s delta on a %s step", typ, kind)
						}
					}
					return nil
				})
			},
			Accepted: []Example{{Body: iaStream}},
			Rejected: []Example{
				{Body: mutate(iaStream, `"step":{"type":"model_output"}`, `"step":{"type":"google_search_call"}`)},
				{Body: mutate(iaStream, `"delta":{"type":"text","text":"Brewing the teapot."}`, `"delta":{"type":"image","data":"aGk="}`)},
				{Body: mutate(iaStream, `"delta":{"type":"arguments_delta","arguments":"{\"leaves\":\"oolong\"}"}`, `"delta":{"type":"arguments_delta","arguments":{"leaves":"oolong"}}`)},
			},
		},
		Rule{
			ID: "interactions.stream.function_call_step_has_id_and_name", Format: GeminiInteractions, Surfaces: iaStreamSurface,
			Summary:  "function_call 步骤的 step.start 带非空的 id 与 name",
			Research: []string{"CLI-244"}, Effect: EffectCrash,
			Sources: []Source{
				opencode(opencodeInteractions+":431", "function_call 步骤缺 id 或 name 时报 Interactions function call lacks id or name"),
			},
			Check: func(x Exchange) error {
				return iaEach(x, func(ev gjson.Result) error {
					if ev.Get("event_type").String() != "step.start" || ev.Get("step.type").String() != "function_call" {
						return nil
					}
					if ev.Get("step.id").String() == "" || ev.Get("step.name").String() == "" {
						return fmt.Errorf("function_call step has id %q and name %q", ev.Get("step.id").String(), ev.Get("step.name").String())
					}
					return nil
				})
			},
			Accepted: []Example{{Body: iaStream}},
			Rejected: []Example{{Body: mutate(iaStream, `"id":"call_lamp","name":"brew_teapot"`, `"name":"brew_teapot"`)}},
		},
		Rule{
			ID: "interactions.stream.terminal_status_known", Format: GeminiInteractions, Surfaces: iaStreamSurface,
			Summary:  "interaction.completed 的 interaction.status 是字符串,取 completed、requires_action、incomplete、failed 或 cancelled",
			Research: []string{"CLI-244"}, Effect: EffectCrash,
			Sources: []Source{
				opencode(opencodeInteractions+":568", "failed 与 cancelled 按错误处理(:554),其余状态不在 completed、requires_action、incomplete 之内时报 Unexpected terminal Interactions status;status 是必填的 String(:159)"),
			},
			Check: func(x Exchange) error {
				return iaEach(x, func(ev gjson.Result) error {
					if ev.Get("event_type").String() != "interaction.completed" {
						return nil
					}
					status := ev.Get("interaction.status")
					if !isString(status) || !contains([]string{"completed", "requires_action", "incomplete", "failed", "cancelled"}, status.String()) {
						return fmt.Errorf("terminal interaction.status is %s", status.Raw)
					}
					return nil
				})
			},
			Accepted: []Example{{Body: iaStream}},
			Rejected: []Example{
				{Body: mutate(iaStream, `"status":"requires_action"`, `"status":"in_progress"`)},
				{Body: mutate(iaStream, `"id":"ia_teapot","status":"requires_action",`, `"id":"ia_teapot",`)},
			},
		},
		Rule{
			ID: "interactions.stream.ends_with_terminal_event", Format: GeminiInteractions, Surfaces: iaStreamSurface,
			Summary:  "事件流以 interaction.completed 或 error 结束,且 interaction.completed 之后不再发送业务事件",
			Research: []string{"CLI-244"}, Effect: EffectCrash,
			Sources: []Source{
				opencode("packages/ai/src/route/client.ts:322", "终态事件之后再收到非 raw 事件时报 Provider emitted <type> after the terminal event;流结束还没见过终态事件时报未完成流错误(:329)"),
				opencode(opencodeInteractions+":612", "Interactions 协议把 event.event_type === \"interaction.completed\" 定为流的终态事件"),
			},
			Check: func(x Exchange) error {
				sawCompleted := false
				sawError := false
				count := 0
				err := iaEach(x, func(ev gjson.Result) error {
					count++
					typ := ev.Get("event_type").String()
					if sawCompleted {
						return fmt.Errorf("event %q emitted after interaction.completed", typ)
					}
					switch typ {
					case "interaction.completed":
						sawCompleted = true
					case "error":
						sawError = true
					}
					return nil
				})
				if err != nil {
					return err
				}
				if count > 0 && !sawCompleted && !sawError {
					return errors.New("stream ended without interaction.completed or error event")
				}
				return nil
			},
			Accepted: []Example{
				{Body: iaStream},
				{Body: iaEvents(iaCreated, `{"event_type":"error","error":{"code":"api_error","message":"the kettle ran dry"}}`)},
			},
			Rejected: []Example{
				{Body: mutate(iaStream, iaEvents(iaCompleted), "")},
				{Body: iaStream + iaEvents(iaOutput)},
			},
		},
		Rule{
			ID: "interactions.body.json_with_status_and_steps", Format: GeminiInteractions, Surfaces: []Surface{SurfaceBody},
			Summary:  "非流式响应是一份 JSON 对象(不是事件流),带已知的 status 字符串;function_call 步骤带非空 id、name 与对象 arguments",
			Research: []string{"CLI-244"}, Effect: EffectCrash,
			Sources: []Source{
				genaiGo("interactions/interactions.go:254", "200 且 Content-Type 为 application/json 时按 Interaction 结构反序列化;status 为必填字符串(models/interactions/interaction.go:545)"),
			},
			Check: func(x Exchange) error {
				if looksLikeSSE(x.Body) {
					return errors.New("non-streaming response is an event stream")
				}
				body, err := bodyJSON(x)
				if err != nil {
					return err
				}
				status := body.Get("status")
				if !isString(status) || !contains([]string{"completed", "requires_action", "incomplete", "in_progress", "failed", "cancelled", "requires_continuation"}, status.String()) {
					return fmt.Errorf("status is %s, not a known InteractionStatus", status.Raw)
				}
				var serr error
				body.Get("steps").ForEach(func(i, st gjson.Result) bool {
					if st.Get("type").String() == "function_call" {
						if st.Get("id").String() == "" || st.Get("name").String() == "" {
							serr = fmt.Errorf("steps[%d] function_call lacks id or name", i.Int())
							return false
						}
						if args := st.Get("arguments"); args.Exists() && !args.IsObject() {
							serr = fmt.Errorf("steps[%d] function_call.arguments is not an object: %s", i.Int(), clip(args.Raw))
							return false
						}
					}
					return true
				})
				return serr
			},
			Accepted: []Example{{Body: iaBody}},
			Rejected: []Example{
				{Body: iaStream},
				{Body: mutate(iaBody, `"status":"requires_action",`, "")},
				{Body: mutate(iaBody, `"arguments":{"leaves":"oolong"}`, `"arguments":"{\"leaves\":\"oolong\"}"`)},
			},
		},
		Rule{
			ID: "interactions.error.envelope", Format: GeminiInteractions, Surfaces: []Surface{SurfaceError},
			Summary:  `错误响应体是 JSON:{"error":{"code":<非空字符串>,"message":<非空字符串>}}`,
			Research: []string{"CLI-244"}, Effect: EffectWrongError,
			Sources: []Source{
				genaiGo("interactions/interactions.go:287", "非 2xx 响应按 CreateInteractionClientError / ServerError 反序列化,要求顶层 error 对象带字符串 code 与 message(models/interactions/error.go:24),否则报 ResponseValidationError"),
				opencode("packages/ai/src/provider-error.ts:178", "从 JSON 错误体的 error.message 提取可读错误消息"),
			},
			Check: func(x Exchange) error {
				body, err := bodyJSON(x)
				if err != nil {
					return err
				}
				e := body.Get("error")
				switch {
				case !e.IsObject():
					return fmt.Errorf("error is not an object: %s", clip(body.Raw))
				case !isString(e.Get("code")) || e.Get("code").String() == "":
					return errors.New("error.code is not a non-empty string")
				case !isString(e.Get("message")) || e.Get("message").String() == "":
					return errors.New("error.message is not a non-empty string")
				}
				return nil
			},
			Accepted: []Example{{Body: iaErrorBody}},
			Rejected: []Example{
				{Status: 500, Body: `upstream error`},
				{Status: 400, Body: `{"error":{"code":400,"message":"bad request"}}`},
				{Status: 400, Body: `{"error":{"message":"bad request"}}`},
			},
		},
	)
}
