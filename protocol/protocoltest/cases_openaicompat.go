// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func openAICompatCases() []ConversionCase {
	const p = "openaicompat"
	return []ConversionCase{
		// ---- DecodeRequest ----
		{
			Name: p + "/decode_request/system_message_hoisted", Protocol: p, Direction: DirDecodeRequest,
			Field: "messages[role=system]", SourceRef: "research §A.3 system 列;openaicompat/adapter.go DecodeRequest",
			WireBody: `{"model":"gpt-4o","messages":[{"role":"system","content":"be terse"},{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "be terse", req.SystemPrompt)
				assert.Equal(t, "messages[].role=system", req.SystemInstruction.NativeCarrier)
				for _, m := range req.Messages {
					assert.NotEqual(t, canonical.RoleSystem, m.Role, "system 消息不进 Messages")
				}
			},
		},
		{
			Name: p + "/decode_request/developer_role_passthrough", Protocol: p, Direction: DirDecodeRequest,
			Field: "messages[role=developer]", SourceRef: "research §A.3 角色列(developer→system 发生在 Encode 侧);openaicompat mapRole",
			WireBody: `{"model":"gpt-4o","messages":[{"role":"developer","content":"dev rules"},{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.NotEmpty(t, req.Messages)
				assert.Equal(t, canonical.RoleDeveloper, req.Messages[0].Role, "decode 保留 developer 角色")
			},
		},
		{
			Name: p + "/decode_request/tool_message_to_tool_result", Protocol: p, Direction: DirDecodeRequest,
			Field: "messages[role=tool]+tool_call_id", SourceRef: "research §A.3 tool 往返列",
			WireBody: `{"model":"gpt-4o","messages":[{"role":"tool","tool_call_id":"call_1","content":"sunny"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.Len(t, req.Messages, 1)
				assert.Equal(t, canonical.RoleTool, req.Messages[0].Role)
				results := BlocksOfType(req.Messages[0].Content, canonical.ContentTypeToolResult)
				require.Len(t, results, 1)
				assert.Equal(t, "call_1", results[0].ToolResult.ToolCallID)
				assert.Equal(t, "sunny", results[0].ToolResult.Content)
			},
		},
		{
			Name: p + "/decode_request/assistant_tool_calls", Protocol: p, Direction: DirDecodeRequest,
			Field: "messages[].tool_calls", SourceRef: "research §A.3 tool 往返列",
			WireBody: `{"model":"gpt-4o","messages":[{"role":"assistant","tool_calls":[{"id":"call_9","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"sf\"}"}}]}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.Len(t, req.Messages, 1)
				calls := BlocksOfType(req.Messages[0].Content, canonical.ContentTypeToolCall)
				require.Len(t, calls, 1)
				assert.Equal(t, "call_9", calls[0].ToolCall.ID)
				assert.Equal(t, "get_weather", calls[0].ToolCall.Name)
				assert.JSONEq(t, `{"city":"sf"}`, calls[0].ToolCall.Arguments)
			},
		},
		{
			Name: p + "/decode_request/max_completion_tokens_precedence", Protocol: p, Direction: DirDecodeRequest,
			Field: "max_completion_tokens 优先于 max_tokens", SourceRef: "openaicompat/adapter.go DecodeRequest(max_* 双字段)",
			WireBody: `{"model":"gpt-4o","max_tokens":100,"max_completion_tokens":222,"messages":[{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, 222, req.MaxTokens)
			},
		},
		{
			Name: p + "/decode_request/stop_string_scalar", Protocol: p, Direction: DirDecodeRequest,
			Field: "stop(标量字符串形态)", SourceRef: "openaicompat/adapter.go DecodeRequest(stop str|[]str)",
			WireBody: `{"model":"gpt-4o","stop":"END","messages":[{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, []string{"END"}, req.Stop)
			},
		},
		{
			Name: p + "/decode_request/reasoning_effort_normalized", Protocol: p, Direction: DirDecodeRequest,
			Field: "reasoning_effort", SourceRef: "research §A.3 thinking 列;canonical.NormalizeEffort",
			WireBody: `{"model":"o3","reasoning_effort":"HIGH","messages":[{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.NotNil(t, req.Reasoning)
				assert.Equal(t, "high", req.Reasoning.Effort, "effort 大小写归一")
			},
		},
		{
			Name: p + "/decode_request/prompt_cache_fields", Protocol: p, Direction: DirDecodeRequest,
			Field: "prompt_cache_key/prompt_cache_retention", SourceRef: "research §A.4 envelope 行(cache 字段族)",
			WireBody: `{"model":"gpt-4o","prompt_cache_key":"pck-1","prompt_cache_retention":"24h","messages":[{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "pck-1", req.Cache.PromptCacheKey)
				assert.Equal(t, "24h", req.Cache.PromptCacheRetention)
			},
		},
		{
			Name: p + "/decode_request/tool_choice_object_keeps_function_type", Protocol: p, Direction: DirDecodeRequest,
			Field: "tool_choice 对象形态", SourceRef: "openaicompat/adapter.go DecodeRequest(type 不做 function→tool 归一,对照 openairesponses)",
			WireBody: `{"model":"gpt-4o","tool_choice":{"type":"function","function":{"name":"f"}},"messages":[{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.NotNil(t, req.ToolChoice)
				assert.Equal(t, "function", req.ToolChoice.Type)
				assert.Equal(t, "f", req.ToolChoice.Name)
			},
		},
		{
			Name: p + "/decode_request/response_format_json_schema", Protocol: p, Direction: DirDecodeRequest,
			Field: "response_format(json_schema 形态)", SourceRef: "research §A.3 结构化输出列;protocol.ParseOpenAIResponseFormat",
			WireBody: `{"model":"gpt-4o","response_format":{"type":"json_schema","json_schema":{"name":"out","strict":true,"schema":{"type":"object"}}},"messages":[{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.NotNil(t, req.ResponseFormat)
				assert.Equal(t, "json_schema", req.ResponseFormat.Type)
				assert.Equal(t, "out", req.ResponseFormat.Name)
				assert.True(t, req.ResponseFormat.Strict)
				assert.Equal(t, "object", req.ResponseFormat.Schema["type"])
			},
		},
		{
			Name: p + "/decode_request/provider_scoped_sampling_overflow", Protocol: p, Direction: DirDecodeRequest,
			Field: "n/seed/logprobs/store/user/penalties → provider.openai.*", SourceRef: "research §A.3 采样溢出列;openAIChatProviderScopedMappings",
			WireBody: `{"model":"gpt-4o","n":2,"seed":7,"logprobs":true,"store":true,"user":"u-1","presence_penalty":0.1,"frequency_penalty":0.2,"messages":[{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				for _, key := range []string{
					"provider.openai.n", "provider.openai.seed", "provider.openai.logprobs",
					"provider.openai.store", "provider.openai.user",
					"provider.openai.presence_penalty", "provider.openai.frequency_penalty",
				} {
					assert.Contains(t, req.ProviderScopedFields, key)
				}
				assert.EqualValues(t, 7, req.ProviderScopedFields["provider.openai.seed"])
				assert.Equal(t, true, req.ProviderScopedFields["provider.openai.store"])
			},
		},
		{
			Name: p + "/decode_request/reasoning_content_message_block", Protocol: p, Direction: DirDecodeRequest,
			Field: "messages[].reasoning_content", SourceRef: "research §A.3 thinking 列(reasoning_content,无签名概念)",
			WireBody: `{"model":"deepseek-r1","messages":[{"role":"assistant","content":"ans","reasoning_content":"cot"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				blocks := BlocksOfType(req.Messages[0].Content, canonical.ContentTypeReasoning)
				require.Len(t, blocks, 1)
				assert.Equal(t, "cot", blocks[0].Reasoning.Text)
				assert.Empty(t, blocks[0].Reasoning.Signature, "openai chat 无签名概念")
			},
		},
		{
			Name: p + "/decode_request/image_url_and_file_parts", Protocol: p, Direction: DirDecodeRequest,
			Field: "image_url/file content parts", SourceRef: "research §A.3 图片/文档列",
			WireBody: `{"model":"gpt-4o","messages":[{"role":"user","content":[
				{"type":"text","text":"look"},
				{"type":"image_url","image_url":{"url":"https://example.com/a.png"}},
				{"type":"file","file":{"file_id":"file-1","filename":"doc.pdf"}}]}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				images := BlocksOfType(req.Messages[0].Content, canonical.ContentTypeImage)
				require.Len(t, images, 1)
				assert.Equal(t, "https://example.com/a.png", images[0].Image.URL)
				docs := BlocksOfType(req.Messages[0].Content, canonical.ContentTypeDocument)
				require.Len(t, docs, 1)
				assert.Equal(t, "file-1", docs[0].Document.FileID)
			},
		},

		// ---- EncodeRequest ----
		{
			Name: p + "/encode_request/system_prompt_leading_message", Protocol: p, Direction: DirEncodeRequest,
			Field: "SystemPrompt → messages[0].role=system", SourceRef: "research §A.3 system 列(编码方向)",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model: "gpt-4o", SystemPrompt: "be terse",
					Messages: []canonical.Message{{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}}},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "system", WireString(t, body, "messages.0.role"))
				assert.Equal(t, "be terse", WireString(t, body, "messages.0.content"))
				assert.Equal(t, "user", WireString(t, body, "messages.1.role"))
			},
		},
		{
			Name: p + "/encode_request/developer_role_becomes_system", Protocol: p, Direction: DirEncodeRequest,
			Field: "RoleDeveloper → role=system", SourceRef: "research §A.3 角色列(developer→system 反向);reverseMapRole",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model: "gpt-4o",
					Messages: []canonical.Message{
						{Role: canonical.RoleDeveloper, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "dev"}}},
					},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "system", WireString(t, body, "messages.0.role"))
			},
		},
		{
			Name: p + "/encode_request/tool_result_to_tool_message", Protocol: p, Direction: DirEncodeRequest,
			Field: "ToolResult → role=tool + tool_call_id", SourceRef: "research §A.3 tool 往返列(编码方向)",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model: "gpt-4o",
					Messages: []canonical.Message{{
						Role: canonical.RoleTool,
						Content: []canonical.ContentBlock{{
							Type:       canonical.ContentTypeToolResult,
							ToolResult: &canonical.ToolResult{ToolCallID: "call_7", Content: "sunny"},
						}},
					}},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "tool", WireString(t, body, "messages.0.role"))
				assert.Equal(t, "call_7", WireString(t, body, "messages.0.tool_call_id"))
				assert.Equal(t, "sunny", WireString(t, body, "messages.0.content"))
			},
		},
		{
			Name: p + "/encode_request/deepseek_v4_image_text_placeholder", Protocol: p, Direction: DirEncodeRequest,
			Field: "deepseek-v4 图片降级文本占位", SourceRef: "research §A.6 quirk;openAICompatibleModelSupportsImageInput",
			KnownGap: "deepseek-v4 出口图片输入被降级为占位文本(目标模型不支持视觉)— 行为盘点见 #402",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model: "deepseek-v4",
					Messages: []canonical.Message{{
						Role: canonical.RoleUser,
						Content: []canonical.ContentBlock{
							{Type: canonical.ContentTypeImage, Image: &canonical.ImageContent{URL: "https://example.com/a.png"}},
						},
					}},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "[image input omitted: target model does not support image input]",
					WireString(t, body, "messages.0.content"))
			},
		},
		{
			Name: p + "/encode_request/empty_content_null", Protocol: p, Direction: DirEncodeRequest,
			Field: "空 content → null", SourceRef: "openaicompat/adapter.go EncodeRequest(content 兜底 null)",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model: "gpt-4o",
					Messages: []canonical.Message{{
						Role: canonical.RoleAssistant,
						Content: []canonical.ContentBlock{{
							Type:     canonical.ContentTypeToolCall,
							ToolCall: &canonical.ToolCall{ID: "call_1", Name: "f", Arguments: "{}"},
						}},
					}},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				r := WireGet(t, body, "messages.0.content")
				assert.True(t, r.Type.String() == "Null" || !r.Exists(), "纯 tool_calls 消息 content 应为 null,got %s", r.Raw)
				assert.Equal(t, "f", WireString(t, body, "messages.0.tool_calls.0.function.name"))
			},
		},

		// ---- DecodeResponse / EncodeResponse ----
		{
			Name: p + "/decode_response/usage_details_and_finish", Protocol: p, Direction: DirDecodeResponse,
			Field: "usage.prompt_tokens_details.cached_tokens/completion_tokens_details.reasoning_tokens/finish_reason", SourceRef: "research §A.3 usage/finish 列",
			WireBody: `{"id":"chatcmpl-1","model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"length"}],
				"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,
				"prompt_tokens_details":{"cached_tokens":4},"completion_tokens_details":{"reasoning_tokens":2}}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, "chatcmpl-1", resp.ID)
				assert.Equal(t, "chatcmpl-1", resp.ProviderResponseID)
				assert.Equal(t, canonical.StopReasonMaxTokens, resp.StopReason)
				assert.EqualValues(t, 4, resp.Usage.CacheReadTokens)
				assert.EqualValues(t, 2, resp.Usage.ReasoningTokens)
				assert.EqualValues(t, 15, resp.Usage.TotalTokens)
			},
		},
		{
			Name: p + "/decode_response/content_filter_maps_to_stop", Protocol: p, Direction: DirDecodeResponse,
			Field: "finish_reason=content_filter → canonical stop", SourceRef: "research §A.3 finish 列(content_filter→stop);mapFinishReason",
			WireBody: `{"id":"chatcmpl-2","model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"x"},"finish_reason":"content_filter"}]}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, canonical.StopReasonStop, resp.StopReason)
			},
		},
		{
			Name: p + "/decode_response/tool_calls_and_reasoning_content", Protocol: p, Direction: DirDecodeResponse,
			Field: "choices[].message.tool_calls/reasoning_content", SourceRef: "research §A.3 tool 往返 + thinking 列",
			WireBody: `{"id":"chatcmpl-3","model":"deepseek-r1","choices":[{"index":0,"message":{"role":"assistant","content":"ans","reasoning_content":"cot","tool_calls":[{"id":"call_5","type":"function","function":{"name":"f","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, canonical.StopReasonToolUse, resp.StopReason)
				blocks := OnlyChoiceContent(t, resp)
				reasoning := BlocksOfType(blocks, canonical.ContentTypeReasoning)
				require.Len(t, reasoning, 1)
				assert.Equal(t, "cot", reasoning[0].Reasoning.Text)
				calls := BlocksOfType(blocks, canonical.ContentTypeToolCall)
				require.Len(t, calls, 1)
				assert.Equal(t, "call_5", calls[0].ToolCall.ID)
			},
		},
		{
			Name: p + "/decode_response/error_envelope_rejected", Protocol: p, Direction: DirDecodeResponse,
			Field: "error 信封 → error", SourceRef: "openaicompat/adapter.go DecodeResponse 错误分支",
			WireBody: `{"error":{"message":"rate limited","type":"rate_limit_error","code":"429"}}`,
			WantErr:  true,
		},
		{
			Name: p + "/encode_response/chat_completion_shape", Protocol: p, Direction: DirEncodeResponse,
			Field: "object/finish_reason/usage details", SourceRef: "research §A.3 usage/finish 列(编码方向)",
			NewResponse: func() *canonical.Response {
				return &canonical.Response{
					ID: "resp-1", Model: "gpt-4o",
					StopReason: canonical.StopReasonToolUse,
					Choices: []canonical.Choice{{Message: canonical.Message{
						Role: canonical.RoleAssistant,
						Content: []canonical.ContentBlock{
							{Type: canonical.ContentTypeText, Text: "done"},
							{Type: canonical.ContentTypeToolCall, ToolCall: &canonical.ToolCall{ID: "call_2", Name: "f", Arguments: "{}"}},
						},
					}}},
					Usage: canonical.Usage{InputTokens: 3, OutputTokens: 4, CacheReadTokens: 2, ReasoningTokens: 1},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "chat.completion", WireString(t, body, "object"))
				assert.Equal(t, "tool_calls", WireString(t, body, "choices.0.finish_reason"))
				WireEqual(t, body, "usage.prompt_tokens_details.cached_tokens", 2)
				WireEqual(t, body, "usage.completion_tokens_details.reasoning_tokens", 1)
				assert.Equal(t, "f", WireString(t, body, "choices.0.message.tool_calls.0.function.name"))
			},
		},

		{
			Name: p + "/decode_stream/multi_tool_calls_split", Protocol: p, Direction: DirDecodeStream,
			Field: "单 delta 多 tool_calls 拆成多事件", SourceRef: "research §A.3 流式列;protocol.Adapter.DecodeStreamEvent 契约注释",
			WireBody: `{"id":"chatcmpl-s1","model":"gpt-4o","choices":[{"index":0,"delta":{"tool_calls":[
				{"index":0,"id":"call_a","type":"function","function":{"name":"fa","arguments":""}},
				{"index":1,"id":"call_b","type":"function","function":{"name":"fb","arguments":""}}]}}]}`,
			CheckEvents: func(t *testing.T, events []*canonical.StreamEvent) {
				var ids []string
				for _, evt := range events {
					if evt.Delta != nil && evt.Delta.ToolCall != nil && evt.Delta.ToolCall.ID != "" {
						ids = append(ids, evt.Delta.ToolCall.ID)
					}
				}
				assert.ElementsMatch(t, []string{"call_a", "call_b"}, ids,
					"两个 tool_calls 必须各自成为独立事件,不得覆盖丢失")
			},
		},

		{
			Name: p + "/round_trip/core_fields_stable", Protocol: p, Direction: DirRequestRoundTrip,
			Field: "model/system/tools/tool_choice 往返稳定", SourceRef: "research §A.3(round-trip 不变量)",
			WireBody: `{"model":"gpt-4o","max_tokens":64,"messages":[{"role":"system","content":"be terse"},{"role":"user","content":"hi"}],
				"tools":[{"type":"function","function":{"name":"f","description":"d","parameters":{"type":"object"}}}]}`,
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "gpt-4o", WireString(t, body, "model"))
				assert.Equal(t, "system", WireString(t, body, "messages.0.role"))
				assert.Equal(t, "be terse", WireString(t, body, "messages.0.content"))
				assert.Equal(t, "f", WireString(t, body, "tools.0.function.name"))
				WireEqual(t, body, "max_tokens", 64)
			},
			CheckRequest: func(t *testing.T, again *canonical.Request) {
				assert.Equal(t, "be terse", again.SystemPrompt)
				require.Len(t, again.Tools, 1)
				assert.Equal(t, "f", again.Tools[0].Name)
			},
		},
	}
}
