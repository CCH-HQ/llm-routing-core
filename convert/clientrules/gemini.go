// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clientrules

import (
	"errors"
	"fmt"

	"github.com/tidwall/gjson"
)

const (
	gemThought = `{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"the lamp is warm","thought":true}]}}]}`
	gemText    = `{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"Brewing the teapot."}]}}]}`
	gemCall    = `{"candidates":[{"index":0,"content":{"role":"model","parts":[{"functionCall":{"name":"brew_teapot","args":{"leaves":"oolong"}}}]}}]}`
	gemFinish  = `{"candidates":[{"index":0,"content":{"role":"model","parts":[]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":21,"totalTokenCount":33}}`
)

var gemStream = sseData(gemThought, gemText, gemCall, gemFinish)

const gemBody = `{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"Brewing the teapot."},{"functionCall":{"name":"brew_teapot","args":{"leaves":"oolong"}}}]},"finishReason":"STOP"}],` +
	`"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":21,"totalTokenCount":33}}`

const gemErrorBody = `{"error":{"code":400,"message":"The input token count (1200000) exceeds the maximum number of tokens allowed (1048576).","status":"INVALID_ARGUMENT"}}`

var gemFinishReasons = []string{
	"STOP", "MAX_TOKENS", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "SAFETY", "IMAGE_SAFETY", "IMAGE_PROHIBITED_CONTENT",
	"IMAGE_RECITATION", "IMAGE_OTHER", "RECITATION", "FINISH_REASON_UNSPECIFIED", "OTHER", "LANGUAGE",
	"MALFORMED_FUNCTION_CALL", "UNEXPECTED_TOOL_CALL", "TOO_MANY_TOOL_CALLS", "NO_IMAGE",
}

func gemChunks(x Exchange) []gjson.Result {
	if x.Surface == SurfaceBody {
		if !gjson.ValidBytes(x.Body) {
			return nil
		}
		return []gjson.Result{gjson.ParseBytes(x.Body)}
	}
	var out []gjson.Result
	for _, f := range dataFrames(streamFrames(x)) {
		if chunk := f.JSON(); chunk.IsObject() {
			out = append(out, chunk)
		}
	}
	return out
}

func gemEachCandidate(x Exchange, check func(candidate gjson.Result) error) error {
	for i, chunk := range gemChunks(x) {
		var err error
		chunk.Get("candidates").ForEach(func(_, candidate gjson.Result) bool {
			err = check(candidate)
			return err == nil
		})
		if err != nil {
			return fmt.Errorf("chunk %d: %w", i, err)
		}
	}
	return nil
}

func gemEachPart(x Exchange, check func(part gjson.Result) error) error {
	return gemEachCandidate(x, func(candidate gjson.Result) error {
		var err error
		candidate.Get("content.parts").ForEach(func(_, part gjson.Result) bool {
			err = check(part)
			return err == nil
		})
		return err
	})
}

var (
	gemStreamSurface = []Surface{SurfaceStream}
	gemBothSurfaces  = []Surface{SurfaceStream, SurfaceBody}
)

func init() {
	Register(
		Rule{
			ID: "gemini.stream.only_data_lines", Format: GeminiGenerateContent, Surfaces: gemStreamSurface,
			Summary:  "流里只有 `data: ` 行(带空格)与空行:没有 event:、id:、注释行,也没有 [DONE];每个事件是一份 JSON 对象并以空行结束",
			Research: []string{"CLI-255", "CLI-436", "CLI-460", "CLI-472"}, Effect: EffectCrash,
			Sources: []Source{
				genaiPython("google/genai/_api_client.py:527", "只有以 `data: ` 开头的行进入数据缓冲;其余非空行被当作多行错误 JSON 累积(:534-543),花括号配平时作为一个分片交给 json.loads,event:、注释与 [DONE] 都会在这里解析失败"),
				zed(zedGoogle+":245", "只处理以 `data: ` 开头(带空格)的行,不带空格的 data: 行被整行忽略"),
				genaiJS("src/_api_client.ts:805", "流结束时缓冲区里还有未以空行结束的内容就抛 Incomplete JSON segment at the end"),
			},
			Conflict: "(1) Continue 的核心 Gemini 读取器(core/llm/llms/Gemini.ts:370,467)请求不带 alt=sse 的 :streamGenerateContent 并读 JSON 数组流,可由查询参数 `alt=sse` 区分;" +
				"(2) 流内错误时 google.golang.org/genai Go SDK(api_client.go:474)忽略 `data:` 错误帧、只读不带 `data:` 前缀的裸 JSON 错误行,而 js-genai/Zed/pi 读 `data:` 帧(请求可由 User-Agent `google-genai-sdk/` 语言标记区分)。",
			Check: func(x Exchange) error {
				return eachFrame(streamFrames(x), func(_ int, f Frame) error {
					switch {
					case f.HasEvent:
						return fmt.Errorf("event: line %q", f.Event)
					case len(f.Comments) > 0:
						return fmt.Errorf("comment line %q", f.Comments[0])
					case len(f.Other) > 0:
						return fmt.Errorf("line %q is not a data: line", f.Other[0])
					case f.IsDone():
						return errors.New("data: [DONE]")
					case len(f.DataLines) != 1:
						return fmt.Errorf("event has %d data: lines", len(f.DataLines))
					case len(f.DataLines[0]) < 6 || f.DataLines[0][:6] != "data: ":
						return fmt.Errorf("data line has no space after the colon: %s", clip(f.DataLines[0]))
					case !f.JSON().IsObject():
						return fmt.Errorf("data is not a JSON object: %s", clip(f.Data))
					case !f.Terminated:
						return errors.New("last event is not terminated by a blank line")
					}
					return nil
				})
			},
			Accepted: []Example{{Body: gemStream}, {Body: "data: {}\n\n" + gemStream}},
			Rejected: []Example{
				{Body: gemStream + "data: [DONE]\n\n"},
				{Body: ":\n\n" + gemStream},
				{Body: "event: message\n" + gemStream},
				{Body: mutate(gemStream, "data: "+gemText, "data:"+gemText)},
				{Body: gemStream[:len(gemStream)-2]},
			},
		},
		Rule{
			ID: "gemini.stream.finish_reason_delivered", Format: GeminiGenerateContent, Surfaces: gemStreamSurface,
			Summary:  "没有错误的流里有一块带 candidates[].finishReason(或 promptFeedback.blockReason)",
			Research: []string{"CLI-255", "CLI-436"}, Effect: EffectCrash,
			Sources: []Source{
				geminiCLI("packages/core/src/core/geminiChat.ts:1813", "没有函数调用且始终没有 finishReason 时抛 Model stream ended without a finish reason(NO_FINISH_REASON),随后整个请求重试"),
				opencode("packages/ai/src/protocols/gemini.ts:570", "没有工具调用且没有 finishReason 时映射成 unknown 结束原因并在 step.ts:212 按未完成流报错重试"),
				pi("packages/ai/src/api/google-generative-ai.ts:277", "流结束时没见过 finishReason 就抛 Google stream ended without a finish reason"),
				zed(zedGoogleMap+":283", "流结束而没有发出过结束事件时报 StreamEndedUnexpectedly"),
			},
			Check: func(x Exchange) error {
				chunks := gemChunks(x)
				if len(chunks) == 0 {
					return nil
				}
				for _, chunk := range chunks {
					if chunk.Get("error").Exists() || chunk.Get("promptFeedback.blockReason").String() != "" {
						return nil
					}
					if chunk.Get(`candidates.#(finishReason)`).Exists() {
						return nil
					}
				}
				return errors.New("no chunk carries a finishReason")
			},
			Accepted: []Example{{Body: gemStream}},
			Rejected: []Example{{Body: sseData(gemText)}, {Body: mutate(gemStream, `,"finishReason":"STOP"`, "")}},
		},
		Rule{
			ID: "gemini.response.finish_reason_known", Format: GeminiGenerateContent, Surfaces: gemBothSurfaces,
			Summary:  "finishReason 只取 pi 的 FinishReason 枚举里的值",
			Research: []string{"CLI-436"}, Effect: EffectCrash,
			Sources: []Source{
				pi("packages/ai/src/api/google-shared.ts:525", "mapStopReason 对列出的 FinishReason 之外的值抛 Unhandled stop reason(:502-521 列出 STOP、MAX_TOKENS、SAFETY 等)"),
			},
			Check: func(x Exchange) error {
				return gemEachCandidate(x, func(candidate gjson.Result) error {
					reason := candidate.Get("finishReason")
					if !reason.Exists() || contains(gemFinishReasons, reason.String()) {
						return nil
					}
					return fmt.Errorf("finishReason %s is outside pi's FinishReason list", reason.Raw)
				})
			},
			Accepted: []Example{{Body: gemStream}, {Surface: SurfaceBody, Body: gemBody}},
			Rejected: []Example{
				{Body: mutate(gemStream, `"finishReason":"STOP"`, `"finishReason":"end_turn"`)},
				{Surface: SurfaceBody, Body: mutate(gemBody, `"finishReason":"STOP"`, `"finishReason":"tool_calls"`)},
			},
		},
		Rule{
			ID: "gemini.response.candidate_content_role", Format: GeminiGenerateContent, Surfaces: gemBothSurfaces,
			Summary:  "每个 candidate 带 content 对象,content.role 是 model 或 user",
			Research: []string{"CLI-436"}, Effect: EffectCrash,
			Sources: []Source{
				zed(zedGoogle+":514", "GenerateContentCandidate 的 content 是必填字段,Content 的 role 是必填的枚举(:530,取值 user / model,:541),缺失时整块反序列化失败"),
			},
			Check: func(x Exchange) error {
				return gemEachCandidate(x, func(candidate gjson.Result) error {
					if !candidate.Get("content").IsObject() {
						return errors.New("candidate has no content object")
					}
					if role := candidate.Get("content.role").String(); role != "model" && role != "user" {
						return fmt.Errorf("candidate content.role is %q", role)
					}
					return nil
				})
			},
			Accepted: []Example{{Body: gemStream}, {Surface: SurfaceBody, Body: gemBody}, {Body: "data: {}\n\n" + gemStream}},
			Rejected: []Example{
				{Body: mutate(gemStream, `"content":{"role":"model","parts":[]},"finishReason":"STOP"`, `"finishReason":"STOP"`)},
				{Surface: SurfaceBody, Body: mutate(gemBody, `"content":{"role":"model",`, `"content":{`)},
			},
		},
		Rule{
			ID: "gemini.response.function_call_whole", Format: GeminiGenerateContent, Surfaces: gemBothSurfaces,
			Summary:  "每个 functionCall 带非空的 name 与对象类型的 args",
			Research: []string{"CLI-255", "CLI-473"}, Effect: EffectCrash,
			Sources: []Source{
				zed(zedGoogle+":776", "FunctionCall 的 name 与 args 是必填字段,缺 args 时这个 part 匹配不上任何变体,整块反序列化失败"),
				genaiPython("google/genai/types.py:1596", "FunctionCall.args 的类型是 Optional[dict[str, Any]],给成字符串时模型校验失败"),
			},
			Check: func(x Exchange) error {
				return gemEachPart(x, func(part gjson.Result) error {
					call := part.Get("functionCall")
					if !call.Exists() {
						return nil
					}
					if call.Get("name").String() == "" {
						return errors.New("functionCall has no name")
					}
					if !call.Get("args").IsObject() {
						return fmt.Errorf("functionCall.args is not an object: %s", clip(call.Get("args").Raw))
					}
					return nil
				})
			},
			Accepted: []Example{{Body: gemStream}, {Surface: SurfaceBody, Body: gemBody}},
			Rejected: []Example{
				{Body: mutate(gemStream, `"args":{"leaves":"oolong"}`, `"args":"{\"leaves\":\"oolong\"}"`)},
				{Surface: SurfaceBody, Body: mutate(gemBody, `,"args":{"leaves":"oolong"}`, "")},
			},
		},
		Rule{
			ID: "gemini.response.part_kinds_zed_reads", Format: GeminiGenerateContent, Surfaces: gemBothSurfaces,
			Summary:  "每个 part 带 functionCall、functionResponse、inlineData 或 text 之一",
			Research: []string{"CLI-436"}, Effect: EffectCrash,
			Sources: []Source{
				zed(zedGoogle+":548", "Part 是不带标记的枚举,依次尝试 FunctionCallPart、FunctionResponsePart、InlineDataPart、TextPart;只有 thoughtSignature、executableCode 或 fileData 的 part 匹配不上,整块反序列化失败"),
			},
			Conflict: "Gemini CLI 在历史校验与回放里接受只带 thoughtSignature 的空文本 part(packages/core/src/core/geminiChat.ts:191-218)," +
				"Zed 遇到不含 text/functionCall/functionResponse/inlineData 的 part 整块反序列化失败。两者可由请求区分:Zed 的 User-Agent 是 Zed/<版本>(crates/zed/src/main.rs:513)。",
			Check: func(x Exchange) error {
				return gemEachPart(x, func(part gjson.Result) error {
					for _, key := range []string{"functionCall", "functionResponse", "inlineData", "text"} {
						if part.Get(key).Exists() {
							return nil
						}
					}
					return fmt.Errorf("part has none of functionCall, functionResponse, inlineData, text: %s", clip(part.Raw))
				})
			},
			Accepted: []Example{{Body: gemStream}, {Surface: SurfaceBody, Body: gemBody}},
			Rejected: []Example{{Body: mutate(gemStream, `{"text":"Brewing the teapot."}`, `{"thoughtSignature":"c2lnbmVkLXRlYXBvdA=="}`)}},
		},
		Rule{
			ID: "gemini.error.envelope", Format: GeminiGenerateContent, Surfaces: []Surface{SurfaceError},
			Summary:  `错误响应体是 {"error":{"code":<数字>,"message":<字符串>,"status":<字符串>}}`,
			Research: []string{"CLI-482"}, Effect: EffectWrongError,
			Sources: []Source{
				aiSDK("packages/google/src/google-error.ts:13", "错误体的模式要求 error.code 是数字或 null、message 与 status 是字符串,不符合时拿不到上游的消息"),
				aiSDK("packages/google-vertex/src/google-vertex-error.ts:6", "Vertex 错误模式同样要求 error.code、message、status 三个键齐全"),
				geminiCLI("packages/core/src/utils/googleErrors.ts:273", "错误对象要有字符串 message 或数字 code 才被当作 Google 的错误结构继续分类"),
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
				case e.Get("code").Type != gjson.Number:
					return errors.New("error.code is not a number")
				case !isString(e.Get("message")):
					return errors.New("error.message is not a string")
				case !isString(e.Get("status")):
					return errors.New("error.status is not a string")
				}
				return nil
			},
			Accepted: []Example{{Body: gemErrorBody}},
			Rejected: []Example{
				{Body: `{"error":{"message":"the kiln stopped","type":"server_error","code":"server_error"}}`, Status: 500},
				{Body: mutate(gemErrorBody, `,"status":"INVALID_ARGUMENT"`, "")},
			},
		},
		Rule{
			ID: "gemini.stream.candidates_token_count_not_repeated", Format: GeminiGenerateContent, Surfaces: gemStreamSurface,
			Summary:  "流里带非零 totalTokenCount 的分片不重复上报 candidatesTokenCount(只在结束块上报一次)",
			Research: []string{"CLI-110", "CLI-224"}, Effect: EffectDegrade,
			Sources: []Source{
				fantasy("providers/google/google.go:849", "每个 totalTokenCount != 0 的分片都把 candidatesTokenCount 累加到 OutputTokens 上(:855),多块重复累积值会让输出用量翻倍"),
				geminiCLI("packages/core/src/core/turn.ts:413", "期待最终带 finishReason 的块给出完整 usageMetadata"),
			},
			Check: func(x Exchange) error {
				reports := 0
				for _, chunk := range gemChunks(x) {
					u := chunk.Get("usageMetadata")
					if u.Get("totalTokenCount").Int() > 0 && u.Get("candidatesTokenCount").Int() > 0 {
						reports++
					}
				}
				if reports > 1 {
					return fmt.Errorf("%d chunks with non-zero totalTokenCount report candidatesTokenCount; Crush/Fantasy sums them", reports)
				}
				return nil
			},
			Accepted: []Example{{Body: gemStream}},
			Rejected: []Example{{Body: sseData(
				`{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"Brewing"}]}}],"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":5,"totalTokenCount":17}}`,
				gemFinish,
			)}},
		},
		Rule{
			ID: "gemini.body.json_with_candidates", Format: GeminiGenerateContent, Surfaces: []Surface{SurfaceBody},
			Summary:  "非流式响应是一份 JSON 对象(不是事件流),且带非空的 candidates 数组(或 promptFeedback.blockReason)",
			Research: []string{"CLI-117", "CLI-261"}, Effect: EffectCrash,
			Sources: []Source{
				geminiCLI("packages/core/src/core/turn.ts:369", "只从 resp.candidates[0] 读取回答内容与函数调用"),
				zed(zedGoogle+":499", "GenerateContentResponse 按 JSON 对象反序列化"),
			},
			Check: func(x Exchange) error {
				if looksLikeSSE(x.Body) {
					return errors.New("non-streaming response is an event stream")
				}
				body, err := bodyJSON(x)
				if err != nil {
					return err
				}
				if body.Get("promptFeedback.blockReason").String() != "" {
					return nil
				}
				if !body.Get("candidates.0").IsObject() {
					return errors.New("candidates[0] is missing or not an object")
				}
				return nil
			},
			Accepted: []Example{{Body: gemBody}},
			Rejected: []Example{
				{Body: gemStream},
				{Body: `{"candidates":[]}`},
			},
		},
	)
}
