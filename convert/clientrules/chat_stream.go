// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clientrules

import (
	"errors"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
)

const (
	chatHead      = `{"id":"chatcmpl-teapot","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o",`
	chatReasoning = chatHead + `"choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"the lamp is warm"},"finish_reason":null}]}`
	chatContent   = chatHead + `"choices":[{"index":0,"delta":{"content":"Brewing the teapot."},"finish_reason":null}]}`
	chatToolHead  = chatHead + `"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_lamp","type":"function","function":{"name":"brew_teapot","arguments":""}}]},"finish_reason":null}]}`
	chatToolArgs  = chatHead + `"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"leaves\":\"oolong\"}"}}]},"finish_reason":null}]}`
	chatFinish    = chatHead + `"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`
	chatUsage     = chatHead + `"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":21,"total_tokens":33}}`
	chatDone      = "data: [DONE]\n\n"
)

var chatStream = sseData(chatReasoning, chatContent, chatToolHead, chatToolArgs, chatFinish, chatUsage) + chatDone

var chatTextStream = sseData(chatContent, chatHead+`"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`, chatUsage) + chatDone

const chatErrorChunk = `{"error":{"message":"the kettle ran dry while pouring","type":"server_error","param":null,"code":null}}`

type chatCall struct {
	index int64

	firstID   string
	firstName string
	id        string
	name      string
	args      strings.Builder
}

type chatWalk struct {
	chunks []gjson.Result

	finish   string
	finishAt int
	hasError bool
	sawDone  bool
	calls    []*chatCall
	byIndex  map[int64]*chatCall
}

func walkChat(x Exchange) chatWalk {
	w := chatWalk{finishAt: -1, byIndex: map[int64]*chatCall{}}
	for _, f := range streamFrames(x) {
		if f.IsDone() {
			w.sawDone = true
			continue
		}
		if len(f.DataLines) == 0 {
			continue
		}
		chunk := f.JSON()
		if !chunk.IsObject() {
			continue
		}
		w.chunks = append(w.chunks, chunk)
		if e := chunk.Get("error"); e.Exists() && e.Type != gjson.Null {
			w.hasError = true
		}
		choice := chunk.Get("choices.0")
		if reason := choice.Get("finish_reason"); isString(reason) && reason.String() != "" && w.finishAt < 0 {
			w.finish, w.finishAt = reason.String(), len(w.chunks)-1
		}
		choice.Get("delta.tool_calls").ForEach(func(_, tc gjson.Result) bool {
			index := tc.Get("index").Int()
			call := w.byIndex[index]
			if call == nil {
				call = &chatCall{index: index, firstID: tc.Get("id").String(), firstName: tc.Get("function.name").String()}
				w.byIndex[index] = call
				w.calls = append(w.calls, call)
			}
			if id := tc.Get("id").String(); id != "" {
				call.id = id
			}
			if name := tc.Get("function.name").String(); name != "" {
				call.name = name
			}
			call.args.WriteString(tc.Get("function.arguments").String())
			return true
		})
	}
	return w
}

func chatEachChunk(x Exchange, check func(i int, chunk gjson.Result) error) error {
	for i, chunk := range walkChat(x).chunks {
		if err := check(i, chunk); err != nil {
			return fmt.Errorf("chunk %d: %w", i, err)
		}
	}
	return nil
}

func chatEachToolDelta(x Exchange, check func(tc gjson.Result) error) error {
	return chatEachChunk(x, func(_ int, chunk gjson.Result) error {
		var err error
		chunk.Get("choices.0.delta.tool_calls").ForEach(func(_, tc gjson.Result) bool {
			err = check(tc)
			return err == nil
		})
		return err
	})
}

var chatStreamSurface = []Surface{SurfaceStream}

func init() {
	Register(
		Rule{
			ID: "chat.stream.data_is_json_or_done", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "每个事件只有一行 data:,内容是一份完整的 JSON 对象,或恰好是 [DONE]",
			Research: []string{"CLI-424"}, Effect: EffectCrash,
			Sources: []Source{
				zed(zedOpenAI+":1115", "逐行读取,data 恰好等于 [DONE] 时结束,其余内容直接 serde_json::from_str(:1121),失败报 DeserializeResponse"),
				continueDev(continueStream+":107", "data 行的内容 JSON.parse 失败时抛 Malformed JSON sent from server"),
				goose(gooseOpenAI+":1252", "data 行不是合法 JSON 时返回流解码错误"),
			},
			Check: func(x Exchange) error {
				return eachFrame(streamFrames(x), func(_ int, f Frame) error {
					switch {
					case len(f.DataLines) == 0:
						return nil
					case len(f.DataLines) > 1:
						return fmt.Errorf("event has %d data: lines", len(f.DataLines))
					case f.IsDone():
						if f.Data != "[DONE]" {
							return fmt.Errorf("end marker is %q, not exactly [DONE]", f.Data)
						}
						return nil
					case !f.JSON().IsObject():
						return fmt.Errorf("data is not a JSON object: %s", clip(f.Data))
					}
					return nil
				})
			},
			Accepted: []Example{{Body: chatStream}},
			Rejected: []Example{
				{Body: mutate(chatStream, chatDone, "data: [DONE] \n\n")},
				{Body: sseData(chatContent) + "data: ping\n\n" + chatDone},
				{Body: sseData(chatContent) + "data: \n\n" + chatDone},
			},
		},
		Rule{
			ID: "chat.stream.status_exactly_200", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "事件流的状态码恰好是 200",
			Research: []string{"CLI-424"}, Effect: EffectCrash,
			Sources: []Source{
				continueDev(continueStream+":17", "streamResponse 对 200 之外的状态码(包括其他 2xx)把响应体作为错误抛出"),
			},
			Check: func(x Exchange) error {
				if x.Status != 200 {
					return fmt.Errorf("stream is answered with HTTP %d", x.Status)
				}
				return nil
			},
			Accepted: []Example{{Body: chatStream}},
			Rejected: []Example{{Status: 201, Body: chatStream}},
		},
		Rule{
			ID: "chat.stream.no_ping_comment", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "流里没有以 `: ping` 开头的注释行",
			Research: []string{"CLI-424"}, Effect: EffectDrop,
			Sources: []Source{
				continueDev(continueStream+":118", "parseSseLine 把以 `: ping` 开头的行当作结束(done),streamSse 随即停止处理当前网络块里余下的行"),
			},
			Check: func(x Exchange) error {
				return eachFrame(streamFrames(x), func(_ int, f Frame) error {
					for _, c := range f.Comments {
						if strings.HasPrefix(c, ": ping") {
							return fmt.Errorf("comment line %q", c)
						}
					}
					return nil
				})
			},
			Accepted: []Example{{Body: ":\n\n" + chatStream}},
			Rejected: []Example{{Body: ": ping\n\n" + chatStream}},
		},
		Rule{
			ID: "chat.stream.chunk_has_choices_array", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "不是错误的分片都带 choices 数组(可以为空)",
			Research: []string{"CLI-422", "CLI-471"}, Effect: EffectCrash,
			Sources: []Source{
				roo("src/api/providers/openrouter.ts:368", "读 chunk.choices[0]?.delta,choices 缺失时抛 TypeError;LiteLLM 的处理器相同(src/api/providers/lite-llm.ts:231)"),
				zed(zedChat+":60", "既没有 choices 也没有 usage 的分片报 unrecognized chat completion stream chunk"),
			},
			Check: func(x Exchange) error {
				return chatEachChunk(x, func(_ int, chunk gjson.Result) error {
					if e := chunk.Get("error"); e.Exists() && e.Type != gjson.Null {
						return nil
					}
					if !chunk.Get("choices").IsArray() {
						return fmt.Errorf("chunk has no choices array: %s", clip(chunk.Raw))
					}
					return nil
				})
			},
			Accepted: []Example{{Body: chatStream}, {Body: sseData(chatContent, chatErrorChunk) + chatDone}},
			Rejected: []Example{
				{Body: mutate(chatStream, `"choices":[],"usage"`, `"usage"`)},
				{Body: sseData(`{}`) + chatStream},
			},
		},
		Rule{
			ID: "chat.stream.no_error_key_on_content_chunk", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "带 choices 的分片没有顶层 error 键(值为 null 也不行)",
			Research: []string{"CLI-254", "CLI-427"}, Effect: EffectCrash,
			Sources: []Source{
				goose(gooseOpenAI+":1258", "分片里只要有 error 键(value.get(\"error\") 对 null 也返回 Some)就以 ServerError 结束这一轮"),
				continueDev(continueStream+":83", "data.error 为真值时抛 Error streaming response"),
				kilocode("patches/@ai-sdk%2Fopenai-compatible@2.0.54.patch:32", "分片带顶层 error 时把 finishReason 置为 error 并按流错误发出"),
			},
			Check: func(x Exchange) error {
				return chatEachChunk(x, func(_ int, chunk gjson.Result) error {
					if chunk.Get("choices").Exists() && chunk.Get("error").Exists() {
						return fmt.Errorf("chunk with choices has an error key: %s", clip(chunk.Raw))
					}
					return nil
				})
			},
			Accepted: []Example{{Body: chatStream}, {Body: sseData(chatContent, chatErrorChunk) + chatDone}},
			Rejected: []Example{{Body: mutate(chatStream, `"choices":[],"usage"`, `"choices":[],"error":null,"usage"`)}},
		},
		Rule{
			ID: "chat.stream.error_chunk_shape", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "流内错误分片的 error 是对象,message 是字符串,code 与 type 是字符串或 null",
			Research: []string{"CLI-427"}, Effect: EffectWrongError,
			Sources: []Source{
				zed(zedChat+":76", "ResponseStreamError 的 message 是必填的 String,code 与 type 是 Option<String>;error 是字符串、缺 message 或 code 为数字时反序列化失败,用户看到的是 serde 的报错而不是上游的消息"),
				goose(gooseOpenAI+":1259", "只取 error.message 的字符串值,取不到时显示 Unknown server error"),
				opencode(opencodeChat+":336", "OpenAIChatError 要求 error.message 是必填的 String,缺失时分片解码失败"),
			},
			Check: func(x Exchange) error {
				return chatEachChunk(x, func(_ int, chunk gjson.Result) error {
					e := chunk.Get("error")
					if !e.Exists() || e.Type == gjson.Null {
						return nil
					}
					if !e.IsObject() {
						return fmt.Errorf("error is not an object: %s", clip(e.Raw))
					}
					if !isString(e.Get("message")) {
						return errors.New("error.message is not a string")
					}
					for _, key := range []string{"code", "type"} {
						if v := e.Get(key); v.Exists() && v.Type != gjson.Null && !isString(v) {
							return fmt.Errorf("error.%s is %s, not a string or null", key, v.Raw)
						}
					}
					return nil
				})
			},
			Accepted: []Example{{Body: sseData(chatContent, chatErrorChunk) + chatDone}},
			Rejected: []Example{
				{Body: sseData(chatContent, `{"error":"the kettle ran dry"}`) + chatDone},
				{Body: sseData(chatContent, `{"error":{"message":"the kettle ran dry","code":503}}`) + chatDone},
			},
		},
		Rule{
			ID: "chat.stream.consistent_chunk_id", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "同一条流里各个非错误分片携带的非空 id 保持一致",
			Research: []string{"CLI-364"}, Effect: EffectDrop,
			Sources: []Source{
				openhands("openhands-sdk/openhands/sdk/agent/stream_context.py:238", "流中途 chunk_id 改变时判定为 LiteLLM 重试同一槽位并调用 new_attempt() 重置累积状态"),
			},
			Check: func(x Exchange) error {
				first := ""
				return chatEachChunk(x, func(_ int, chunk gjson.Result) error {
					if e := chunk.Get("error"); e.Exists() && e.Type != gjson.Null {
						return nil
					}
					id := chunk.Get("id").String()
					if id == "" {
						return nil
					}
					if first == "" {
						first = id
						return nil
					}
					if id != first {
						return fmt.Errorf("chunk id changed from %q to %q mid-stream", first, id)
					}
					return nil
				})
			},
			Accepted: []Example{{Body: chatStream}},
			Rejected: []Example{{Body: mutate(chatStream, chatContent, mutate(chatContent, `"id":"chatcmpl-teapot"`, `"id":"chatcmpl-kettle"`))}},
		},
	)
}
