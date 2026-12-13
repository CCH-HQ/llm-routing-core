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

const chatBody = `{"id":"chatcmpl-teapot","object":"chat.completion","created":1700000000,"model":"gpt-4o","choices":[{"index":0,` +
	`"message":{"role":"assistant","content":"Brewing the teapot.","tool_calls":[{"id":"call_lamp","type":"function","function":{"name":"brew_teapot","arguments":"{\"leaves\":\"oolong\"}"}}]},` +
	`"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":12,"completion_tokens":21,"total_tokens":33}}`

const chatErrorBody = `{"error":{"message":"This model's maximum context length is 8192 tokens. However, your messages resulted in 9001 tokens.","type":"invalid_request_error","param":"messages","code":"context_length_exceeded"}}`

func openAIErrorEnvelope(x Exchange) error {
	body, err := bodyJSON(x)
	if err != nil {
		return err
	}
	e := body.Get("error")
	if !e.IsObject() {
		return fmt.Errorf("error is not an object: %s", clip(body.Raw))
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
}

func retryAfterWithin(x Exchange, limit float64, client string) error {
	value, ok := retryAfterSeconds(x)
	if !ok {
		return nil
	}
	seconds, err := strconv.ParseFloat(value, 64)
	if err != nil || seconds <= limit {
		return nil
	}
	return fmt.Errorf("Retry-After is %s s; %s gives up above %v s", value, client, limit)
}

var retryAfterSources = []Source{
	pi(piRetry+":45", "服务器要求的重试延迟超过 60 秒(DEFAULT_MAX_RETRY_DELAY_MS,:1)时抛 Server requested Ns retry delay,不再重试;延迟读自 retry-after 头(:60)"),
}

func init() {
	Register(
		Rule{
			ID: "chat.stream.usage_chunk_has_both_totals_and_model", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "带 usage 的分片同时有整数的 prompt_tokens 与 completion_tokens,并带 model",
			Research: []string{"CLI-428"}, Effect: EffectDegrade,
			Sources: []Source{
				zed(zedChat+":232", "token_usage 在 prompt_tokens 或 completion_tokens 缺失时返回 None,上下文用量不更新"),
				goose(gooseOpenAI+":1021", "流式用量在没有 completion_tokens、或还没见过 model 字符串时被丢弃(:1013)"),
			},
			Check: func(x Exchange) error {
				return chatEachChunk(x, func(_ int, chunk gjson.Result) error {
					usage := chunk.Get("usage")
					if !usage.IsObject() {
						return nil
					}
					for _, key := range []string{"prompt_tokens", "completion_tokens"} {
						if !isInteger(usage.Get(key)) {
							return fmt.Errorf("usage.%s is not an integer", key)
						}
					}
					if chunk.Get("model").String() == "" {
						return errors.New("usage chunk has no model")
					}
					return nil
				})
			},
			Accepted: []Example{{Body: chatStream}},
			Rejected: []Example{
				{Body: mutate(chatStream, `"prompt_tokens":12,`, "")},
				{Body: mutate(chatStream, chatUsage, `{"id":"chatcmpl-teapot","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":12,"completion_tokens":21,"total_tokens":33}}`)},
			},
		},
		Rule{
			ID: "chat.stream.usage_only_on_contentless_chunk", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "带非空 usage 的分片不带正文、推理或工具调用增量",
			Research: []string{"CLI-423"}, Effect: EffectDrop,
			Sources: []Source{
				continueDev("packages/openai-adapters/src/apis/OpenAI.ts:165", "带 usage 的分片不立即产出,只保留最后一个并在流结束后产出,之前带 usage 的分片里的内容全部丢失"),
			},
			Check: func(x Exchange) error {
				return chatEachChunk(x, func(_ int, chunk gjson.Result) error {
					if !chunk.Get("usage").IsObject() {
						return nil
					}
					delta := chunk.Get("choices.0.delta")
					for _, key := range []string{"content", "reasoning_content", "reasoning"} {
						if delta.Get(key).String() != "" {
							return fmt.Errorf("chunk carries usage and delta.%s", key)
						}
					}
					if delta.Get("tool_calls.0").Exists() {
						return errors.New("chunk carries usage and delta.tool_calls")
					}
					return nil
				})
			},
			Accepted: []Example{{Body: chatStream}},
			Rejected: []Example{{Body: mutate(chatStream, `"delta":{"content":"Brewing the teapot."},"finish_reason":null}]}`,
				`"delta":{"content":"Brewing the teapot."},"finish_reason":null}],"usage":{"prompt_tokens":12,"completion_tokens":3,"total_tokens":15}}`)}},
		},
		Rule{
			ID: "chat.stream.one_payload_kind_per_delta", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "一个 delta 只带一种内容:正文、工具调用或推理",
			Research: []string{"CLI-423"}, Effect: EffectDrop,
			Sources: []Source{
				continueDev(continueConvert+":360", "fromChatCompletionChunk 用互斥的 if / else if 依次看 content、tool_calls、reasoning_content,同一个 delta 里靠后的那种内容被丢弃"),
			},

			Check: func(x Exchange) error {
				return chatEachChunk(x, func(_ int, chunk gjson.Result) error {
					delta := chunk.Get("choices.0.delta")
					var kinds []string
					if delta.Get("content").String() != "" {
						kinds = append(kinds, "content")
					}
					if delta.Get("tool_calls.0").Exists() {
						kinds = append(kinds, "tool_calls")
					}
					if delta.Get("reasoning_content").String() != "" || delta.Get("reasoning").String() != "" {
						kinds = append(kinds, "reasoning")
					}
					if len(kinds) > 1 {
						return fmt.Errorf("delta carries %s together", strings.Join(kinds, " and "))
					}
					return nil
				})
			},
			Accepted: []Example{{Body: chatStream}},
			Rejected: []Example{{Body: mutate(chatStream, `"delta":{"content":"Brewing the teapot."}`, `"delta":{"content":"Brewing the teapot.","reasoning_content":"the lamp is warm"}`)}},
		},
		Rule{
			ID: "chat.stream.reasoning_field_name", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "推理增量放在 delta.reasoning_content 里",
			Research: []string{"CLI-425"}, Effect: EffectDrop,
			Sources: []Source{
				roo("src/api/providers/openai.ts:202", "openai 处理器只读 delta.reasoning_content,别的字段名下的推理不显示"),
				pi(piChat+":584", "只读 reasoning_content、reasoning、reasoning_text 三个字段"),
			},
			Check: func(x Exchange) error {
				return chatEachChunk(x, func(_ int, chunk gjson.Result) error {
					delta := chunk.Get("choices.0.delta")
					for _, key := range []string{"reasoning", "reasoning_text", "thinking"} {
						if delta.Get(key).String() != "" && delta.Get("reasoning_content").String() == "" {
							return fmt.Errorf("reasoning is under delta.%s without delta.reasoning_content", key)
						}
					}
					return nil
				})
			},
			Accepted: []Example{{Body: chatStream}},
			Rejected: []Example{{Body: mutate(chatStream, `"reasoning_content":"the lamp is warm"`, `"reasoning":"the lamp is warm"`)}},
		},
		Rule{
			ID: "chat.stream.delta_content_is_string", Format: OpenAIChat, Surfaces: chatStreamSurface,
			Summary:  "delta.content 是字符串、null 或缺省",
			Research: []string{"CLI-422"}, Effect: EffectCrash,
			Sources: []Source{
				zed(zedChat+":148", "content 不是数组时按 String 反序列化;是数组时每个元素的 type 只能是 text 或 thinking(:158),其余形状让分片解析失败"),
			},
			Check: func(x Exchange) error {
				return chatEachChunk(x, func(_ int, chunk gjson.Result) error {
					if c := chunk.Get("choices.0.delta.content"); c.Exists() && c.Type != gjson.Null && !isString(c) {
						return fmt.Errorf("delta.content is not a string: %s", clip(c.Raw))
					}
					return nil
				})
			},
			Accepted: []Example{{Body: chatStream}},
			Rejected: []Example{{Body: mutate(chatStream, `"content":"Brewing the teapot."`, `"content":[{"type":"output_text","text":"Brewing the teapot."}]`)}},
		},
		Rule{
			ID: "chat.body.one_choice_with_message", Format: OpenAIChat, Surfaces: []Surface{SurfaceBody},
			Summary:  "非流式响应是 JSON,choices 至少有一个元素且带 message 对象,顶层没有真值的 error",
			Research: []string{"CLI-422", "CLI-468", "CLI-469"}, Effect: EffectCrash,
			Sources: []Source{
				goose(gooseOpenAI+":793", "取不到 choices[0].message 时报 No message in API response"),
				continueDev(continueConvert+":292", "直接读 response.choices[0].message,choices 为空时抛 TypeError"),
				langchain("libs/partners/openai/langchain_openai/chat_models/base.py:2099", "响应里 error 为真值时抛 ValueError;没有 choices 键抛 KeyError(:2105),choices 为 null 抛 TypeError(:2110)"),
				openhands("openhands-sdk/openhands/sdk/llm/llm.py:1682", "choices 缺失或长度小于 1 时抛 LLMNoResponseError 并触发重试"),
				pydanticAI("pydantic_ai_slim/pydantic_ai/models/openai/_chat_model.py:681", "直接按下标读 response.choices[0],空数组抛 IndexError"),
				aiSDK(aiSDKCompatChat+":370", "choices[0] 为空时抛 InvalidResponseDataError(Response did not contain any choices.)"),
			},
			Check: func(x Exchange) error {
				if looksLikeSSE(x.Body) {
					return errors.New("non-streaming response is an event stream")
				}
				body, err := bodyJSON(x)
				if err != nil {
					return err
				}
				if e := body.Get("error"); e.Exists() && e.Type != gjson.Null && e.Type != gjson.False && e.Raw != `""` {
					return fmt.Errorf("200 body has a truthy error: %s", clip(e.Raw))
				}
				if !body.Get("choices.0.message").IsObject() {
					return errors.New("choices[0].message is not an object")
				}
				return nil
			},
			Accepted: []Example{{Body: chatBody}},
			Rejected: []Example{
				{Body: `{"id":"chatcmpl-teapot","object":"chat.completion","created":1700000000,"model":"gpt-4o","choices":[],"usage":{"prompt_tokens":12,"completion_tokens":0,"total_tokens":12}}`},
				{Body: chatStream},
				{Body: mutate(chatBody, `{"id":"chatcmpl-teapot",`, `{"error":{"message":"the kiln stopped"},"id":"chatcmpl-teapot",`)},
			},
		},
		Rule{
			ID: "chat.body.zed_strict_fields", Format: OpenAIChat, Surfaces: []Surface{SurfaceBody},
			Summary:  "非流式响应带 id、object、created、model、choices 与 usage,每个 choice 带 index 与 message",
			Research: []string{"CLI-422"}, Effect: EffectCrash,
			Sources: []Source{
				zed(zedOpenAI+":905", "Response 结构的 id、object、created、model、choices、usage 都是必填字段;Choice 的 index 与 message 必填(:915)"),
			},
			Check: func(x Exchange) error {
				body, err := bodyJSON(x)
				if err != nil {
					return err
				}
				for _, key := range []string{"id", "object", "model"} {
					if !isString(body.Get(key)) {
						return fmt.Errorf("%s is not a string", key)
					}
				}
				if created := body.Get("created"); !isInteger(created) || created.Int() < 0 {
					return fmt.Errorf("created is %q, not a non-negative integer", created.Raw)
				}
				if !body.Get("usage").IsObject() {
					return errors.New("usage is not an object")
				}
				var cerr error
				body.Get("choices").ForEach(func(i, choice gjson.Result) bool {
					if !isInteger(choice.Get("index")) || !choice.Get("message").IsObject() {
						cerr = fmt.Errorf("choices[%d] lacks index or message", i.Int())
					}
					return cerr == nil
				})
				return cerr
			},
			Accepted: []Example{{Body: chatBody}},
			Rejected: []Example{
				{Body: mutate(chatBody, `"created":1700000000,`, "")},
				{Body: mutate(chatBody, `,"usage":{"prompt_tokens":12,"completion_tokens":21,"total_tokens":33}`, "")},
			},
		},
		Rule{
			ID: "chat.body.tool_call_arguments_json_object", Format: OpenAIChat, Surfaces: []Surface{SurfaceBody},
			Summary:  "非流式响应里每个工具调用带非空的函数名,arguments 是一个 JSON 对象的文本",
			Research: []string{"CLI-256", "CLI-421"}, Effect: EffectCrash,
			Sources: []Source{
				goose(gooseOpenAI+":871", "函数名为空时向模型返回工具错误;参数是合法 JSON 但不是对象时同样返回工具错误(:896)"),
				openhands("openhands-sdk/openhands/sdk/agent/utils.py:293", "json.loads 解析 arguments,非字典结果被替换为空字典 {}(:300)"),
				llamaIndex("llama-index-core/llama_index/core/llms/llm.py:79", "tool_kwargs 不是字典时吞掉 ValidationError 并改用空字典 {} 执行工具(:83)"),
			},
			Check: func(x Exchange) error {
				var err error
				gjson.GetBytes(x.Body, "choices.0.message.tool_calls").ForEach(func(i, tc gjson.Result) bool {
					args := tc.Get("function.arguments")
					switch {
					case tc.Get("function.name").String() == "":
						err = fmt.Errorf("tool_calls[%d] has an empty function name", i.Int())
					case !isString(args):
						err = fmt.Errorf("tool_calls[%d].function.arguments is not a string", i.Int())
					case args.String() != "" && !isJSONObjectText(args.String()):
						err = fmt.Errorf("tool_calls[%d].function.arguments is not a JSON object: %s", i.Int(), clip(args.String()))
					}
					return err == nil
				})
				return err
			},
			Accepted: []Example{{Body: chatBody}},
			Rejected: []Example{
				{Body: mutate(chatBody, `"arguments":"{\"leaves\":\"oolong\"}"`, `"arguments":"[\"oolong\"]"`)},
				{Body: mutate(chatBody, `"name":"brew_teapot"`, `"name":""`)},
			},
		},
		Rule{
			ID: "chat.response.assistant_role_and_string_content", Format: OpenAIChat, Surfaces: []Surface{SurfaceBody, SurfaceStream},
			Summary:  "非流式 message.role 为 assistant、null 或缺省且 content 为字符串、null 或缺省;流式 delta.role 为 assistant、空串、null 或缺省",
			Research: []string{"CLI-354", "CLI-355", "CLI-481"}, Effect: EffectCrash,
			Sources: []Source{
				aiSDK(aiSDKCompatChat+":871", "非流式模式要求 message.role 为字面量 assistant 或 null/缺省,流式模式要求 delta.role 只取 assistant、空串或 null/缺省(:911),model 或 function 等值让整块校验失败"),
				openhands("openhands-sdk/openhands/sdk/llm/message.py:499", "断言 message.role != \"function\",且 message.content 不是字符串时被当作空列表丢弃(:537)"),
			},
			Check: func(x Exchange) error {
				if x.Surface == SurfaceBody {
					var err error
					gjson.GetBytes(x.Body, "choices").ForEach(func(i, ch gjson.Result) bool {
						msg := ch.Get("message")
						if r := msg.Get("role"); r.Exists() && r.Type != gjson.Null && (!isString(r) || r.String() != "assistant") {
							err = fmt.Errorf("choices[%d].message.role is %s, not assistant", i.Int(), r.Raw)
							return false
						}
						if c := msg.Get("content"); c.Exists() && c.Type != gjson.Null && !isString(c) {
							err = fmt.Errorf("choices[%d].message.content is not a string: %s", i.Int(), clip(c.Raw))
							return false
						}
						return true
					})
					return err
				}
				return chatEachChunk(x, func(_ int, chunk gjson.Result) error {
					r := chunk.Get("choices.0.delta.role")
					if !r.Exists() || r.Type == gjson.Null {
						return nil
					}
					if !isString(r) || (r.String() != "assistant" && r.String() != "") {
						return fmt.Errorf("delta.role is %s, not assistant or empty", r.Raw)
					}
					return nil
				})
			},
			Accepted: []Example{{Body: chatBody}, {Surface: SurfaceStream, Body: chatStream}},
			Rejected: []Example{
				{Body: mutate(chatBody, `"role":"assistant"`, `"role":"model"`)},
				{Body: mutate(chatBody, `"content":"Brewing the teapot."`, `"content":[{"type":"text","text":"Brewing the teapot."}]`)},
				{Surface: SurfaceStream, Body: mutate(chatStream, `"role":"assistant"`, `"role":"model"`)},
			},
		},
		Rule{
			ID: "chat.body.tool_call_type_and_id", Format: OpenAIChat, Surfaces: []Surface{SurfaceBody},
			Summary:  "非流式响应里每个工具调用都带非空字符串 id 且 type 为 function",
			Research: []string{"CLI-353", "CLI-421"}, Effect: EffectCrash,
			Sources: []Source{
				openhands("openhands-sdk/openhands/sdk/llm/message.py:513", "过滤掉 tc.type != \"function\" 的条目,过滤后为空就抛 ValueError(:530)"),
				roo("src/api/providers/openai.ts:250", "非流式只处理 toolCall.type === \"function\" 的条目,其余条目被直接跳过"),
				cline("sdk/packages/llms/src/providers/ai-sdk.ts:1701", "工具调用缺少 id 时客户端临时伪造 tool_<nanoid>,下一轮回传的 tool_call_id 与上游无法配对"),
			},
			Check: func(x Exchange) error {
				var err error
				gjson.GetBytes(x.Body, "choices.0.message.tool_calls").ForEach(func(i, tc gjson.Result) bool {
					switch {
					case !isString(tc.Get("id")) || tc.Get("id").String() == "":
						err = fmt.Errorf("tool_calls[%d].id is empty or not a string", i.Int())
					case tc.Get("type").String() != "function":
						err = fmt.Errorf("tool_calls[%d].type is %q, not \"function\"", i.Int(), tc.Get("type").String())
					}
					return err == nil
				})
				return err
			},
			Accepted: []Example{{Body: chatBody}},
			Rejected: []Example{
				{Body: mutate(chatBody, `"id":"call_lamp",`, "")},
				{Body: mutate(chatBody, `"type":"function"`, `"type":"tool_use"`)},
			},
		},
		Rule{
			ID: "chat.response.usage_details_within_totals", Format: OpenAIChat, Surfaces: []Surface{SurfaceBody, SurfaceStream},
			Summary:  "usage 出现时 prompt_tokens 不小于 cached_tokens,completion_tokens 不小于 reasoning_tokens",
			Research: []string{"CLI-222", "CLI-285", "CLI-380", "CLI-414", "CLI-428"}, Effect: EffectDegrade,
			Sources: []Source{
				cline("sdk/packages/llms/src/providers/ai-sdk.ts:1379", "把 reasoningTokenCount 从 outputTokens 里减掉得出正文 token 数,completion_tokens 不含推理时会把输出算少甚至截到 0"),
				zed(zedChat+":242", "token_usage 从 prompt_tokens 减去 cached_tokens 与 cache_write_tokens 得出非缓存输入计数"),
			},
			Check: func(x Exchange) error {
				checkUsage := func(u gjson.Result) error {
					if !u.IsObject() {
						return nil
					}
					if p, c := u.Get("prompt_tokens"), u.Get("prompt_tokens_details.cached_tokens"); isInteger(p) && isInteger(c) && p.Int() < c.Int() {
						return fmt.Errorf("prompt_tokens (%d) < cached_tokens (%d)", p.Int(), c.Int())
					}
					if comp, r := u.Get("completion_tokens"), u.Get("completion_tokens_details.reasoning_tokens"); isInteger(comp) && isInteger(r) && comp.Int() < r.Int() {
						return fmt.Errorf("completion_tokens (%d) < reasoning_tokens (%d)", comp.Int(), r.Int())
					}
					return nil
				}
				if x.Surface == SurfaceBody {
					return checkUsage(gjson.GetBytes(x.Body, "usage"))
				}
				return chatEachChunk(x, func(_ int, chunk gjson.Result) error {
					return checkUsage(chunk.Get("usage"))
				})
			},
			Accepted: []Example{{Body: chatBody}, {Surface: SurfaceStream, Body: chatStream}},
			Rejected: []Example{
				{Body: mutate(chatBody, `"prompt_tokens":12,"completion_tokens":21,"total_tokens":33`,
					`"prompt_tokens":5,"prompt_tokens_details":{"cached_tokens":12},"completion_tokens":21,"total_tokens":26`)},
				{Surface: SurfaceStream, Body: mutate(chatStream, `"prompt_tokens":12,"completion_tokens":21,"total_tokens":33`,
					`"prompt_tokens":12,"completion_tokens":4,"completion_tokens_details":{"reasoning_tokens":10},"total_tokens":16`)},
			},
		},
		Rule{
			ID: "chat.error.envelope", Format: OpenAIChat, Surfaces: []Surface{SurfaceError},
			Summary:  `错误响应体是 JSON:{"error":{"message":<字符串>,"type","code"}},code 与 type 是字符串或 null`,
			Research: []string{"CLI-427"}, Effect: EffectWrongError,
			Sources: []Source{
				zed(zedOpenAI+":1337", "错误响应体按 ResponseErrorEnvelope 解析(error.message 必填,code 与 type 为 Option<String>),解析失败时显示整个响应体,类别只按状态码判断"),
				codex("codex-rs/codex-api/src/api_bridge.rs:139", "把响应体解析成 JSON 后取 error 对象判断终止类错误,取不到时这些错误不被识别"),
			},
			Check:    openAIErrorEnvelope,
			Accepted: []Example{{Body: chatErrorBody}},
			Rejected: []Example{
				{Status: 404, Body: `404 page not found`},
				{Status: 500, Body: `{"error":"the kiln stopped"}`},
				{Status: 429, Body: `{"error":{"message":"too many teapots","code":429}}`},
			},
		},
		Rule{
			ID: "chat.error.retry_after_at_most_60s", Format: OpenAIChat, Surfaces: []Surface{SurfaceError},
			Summary:  "可重试的错误上 Retry-After 不超过 60 秒",
			Research: []string{"CLI-439"}, Effect: EffectWrongError,
			Sources:  retryAfterSources,
			Check:    func(x Exchange) error { return retryAfterWithin(x, 60, "pi") },
			Accepted: []Example{{Status: 429, Header: map[string]string{"Retry-After": "7"}, Body: chatErrorBody}},
			Rejected: []Example{{Status: 429, Header: map[string]string{"Retry-After": "120"}, Body: chatErrorBody}},
		},
		Rule{
			ID: "chat.error.context_overflow_signal", Format: OpenAIChat, Surfaces: []Surface{SurfaceError},
			Summary:  "上游报告上下文超限时,错误是 400,消息里有 Roo Code 与 Qwen Code 认得的上下文超限措辞",
			Research: []string{"CLI-258", "CLI-437"}, Effect: EffectWrongError,
			Sources: []Source{
				roo(rooContextErrors+":30", "只有状态为 400 且消息匹配 context length / context window、maximum context、tokens exceed、too many tokens 之一才判为上下文超限"),
				qwen("packages/core/src/utils/contextLengthError.ts:35", "按消息匹配 context_length_exceeded、maximum context length、prompt is too long、too many tokens 等模式"),
			},
			Check: func(x Exchange) error {
				if !x.Facts.ContextOverflow {
					return nil
				}
				if x.Status != 400 {
					return fmt.Errorf("context overflow is reported with HTTP %d", x.Status)
				}
				message := strings.ToLower(gjson.GetBytes(x.Body, "error.message").String())
				if !rooContextPattern.MatchString(message) {
					return fmt.Errorf("context overflow message matches none of Roo Code's patterns: %s", clip(message))
				}
				return nil
			},
			Accepted: []Example{{Body: chatErrorBody, Facts: Facts{ContextOverflow: true}}},
			Rejected: []Example{
				{Facts: Facts{ContextOverflow: true}, Body: `{"error":{"message":"prompt is too long: 219503 tokens > 200000 maximum","type":"invalid_request_error","code":null}}`},
				{Facts: Facts{ContextOverflow: true}, Status: 413, Body: chatErrorBody},
			},
		},
	)
}
