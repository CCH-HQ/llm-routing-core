// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func anthropicCases() []ConversionCase {
	const p = "anthropic"
	return []ConversionCase{

		{
			Name: p + "/decode_request/system_string", Protocol: p, Direction: DirDecodeRequest,
			Field: "system", SourceRef: "research §A.3(顶层 system 字符串);anthropic/adapter.go DecodeRequest",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"system":"be terse","messages":[{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "be terse", req.SystemPrompt)
				require.Len(t, req.SystemInstruction.Blocks, 1)
				assert.Equal(t, "be terse", req.SystemInstruction.Blocks[0].Text)
				assert.Equal(t, "system", req.SystemInstruction.NativeCarrier)
				assert.Equal(t, "$.system", req.SystemInstruction.SourceLocation)
			},
		},
		{
			Name: p + "/decode_request/system_block_array", Protocol: p, Direction: DirDecodeRequest,
			Field: "system", SourceRef: "research §A.3(system 块数组形态)",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"system":[{"type":"text","text":"part a"},{"type":"text","text":"part b"}],"messages":[{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.Len(t, req.SystemBlocks, 2)
				assert.Equal(t, "part a", req.SystemBlocks[0].Text)
				assert.Equal(t, "part b", req.SystemBlocks[1].Text)
				assert.Equal(t, "system", req.SystemInstruction.NativeCarrier)
			},
		},
		{
			Name: p + "/decode_request/scalar_generation_fields", Protocol: p, Direction: DirDecodeRequest,
			Field: "model/max_tokens/temperature/top_p/stop_sequences/stream", SourceRef: "research §A.3;anthropic/adapter.go DecodeRequest",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":321,"temperature":0.5,"top_p":0.9,"stop_sequences":["END"],"stream":true,"messages":[{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "claude-sonnet-4", req.Model)
				assert.Equal(t, 321, req.MaxTokens)
				require.NotNil(t, req.Temperature)
				assert.InDelta(t, 0.5, *req.Temperature, 1e-9)
				require.NotNil(t, req.TopP)
				assert.InDelta(t, 0.9, *req.TopP, 1e-9)
				assert.Equal(t, []string{"END"}, req.Stop)
				assert.True(t, req.Stream)
				assert.Equal(t, canonical.FormatAnthropic, req.ClientFormat)
				assert.Equal(t, "conversation.anthropic_messages.create", req.OperationID)
			},
		},
		{
			Name: p + "/decode_request/thinking_enabled_budget", Protocol: p, Direction: DirDecodeRequest,
			Field: "thinking", SourceRef: "research §A.3 thinking 列;anthropic/adapter.go(thinking→ReasoningConfig)",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"thinking":{"type":"enabled","budget_tokens":2048},"messages":[{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.NotNil(t, req.Reasoning)
				assert.Equal(t, "enabled", req.Reasoning.Mode)
				require.NotNil(t, req.Reasoning.Enabled)
				assert.True(t, *req.Reasoning.Enabled)
				require.NotNil(t, req.Reasoning.BudgetTokens)
				assert.Equal(t, 2048, *req.Reasoning.BudgetTokens)
			},
		},
		{
			Name: p + "/decode_request/thinking_block_with_signature", Protocol: p, Direction: DirDecodeRequest,
			Field: "thinking{thinking,signature}", SourceRef: "research §A.3 thinking 列(签名保留在 canonical ReasoningContent.Signature)",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"chain","signature":"sig-abc"}]}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.Len(t, req.Messages, 1)
				blocks := BlocksOfType(req.Messages[0].Content, canonical.ContentTypeReasoning)
				require.Len(t, blocks, 1)
				require.NotNil(t, blocks[0].Reasoning)
				assert.Equal(t, "chain", blocks[0].Reasoning.Text)
				assert.Equal(t, "sig-abc", blocks[0].Reasoning.Signature)
			},
		},
		{
			Name: p + "/decode_request/redacted_thinking_block", Protocol: p, Direction: DirDecodeRequest,
			Field: "redacted_thinking{data}", SourceRef: "research §A.3 thinking 列(redacted_thinking→RedactedData)",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"messages":[{"role":"assistant","content":[{"type":"redacted_thinking","data":"opaque-blob"}]}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				blocks := BlocksOfType(req.Messages[0].Content, canonical.ContentTypeReasoning)
				require.Len(t, blocks, 1)
				require.NotNil(t, blocks[0].Reasoning)
				assert.Equal(t, "opaque-blob", blocks[0].Reasoning.RedactedData)
			},
		},
		{
			Name: p + "/decode_request/tool_use_and_tool_result", Protocol: p, Direction: DirDecodeRequest,
			Field: "tool_use/tool_result(is_error)", SourceRef: "research §A.3 tool 往返列",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"messages":[
				{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{"city":"sf"}}]},
				{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"sunny","is_error":true}]}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.Len(t, req.Messages, 2)
				calls := BlocksOfType(req.Messages[0].Content, canonical.ContentTypeToolCall)
				require.Len(t, calls, 1)
				assert.Equal(t, "toolu_1", calls[0].ToolCall.ID)
				assert.Equal(t, "get_weather", calls[0].ToolCall.Name)
				assert.JSONEq(t, `{"city":"sf"}`, calls[0].ToolCall.Arguments)
				results := BlocksOfType(req.Messages[1].Content, canonical.ContentTypeToolResult)
				require.Len(t, results, 1)
				assert.Equal(t, "toolu_1", results[0].ToolResult.ToolCallID)
				assert.Equal(t, "sunny", results[0].ToolResult.Content)
				assert.True(t, results[0].ToolResult.IsError)
			},
		},
		{
			Name: p + "/decode_request/tools_input_schema_lowercased", Protocol: p, Direction: DirDecodeRequest,
			Field: "tools[].input_schema", SourceRef: "research §A.3 tools 列;schemautil.LowercaseTypes",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"tools":[{"name":"get_weather","description":"weather","input_schema":{"type":"OBJECT","properties":{"city":{"type":"STRING"}}},"max_uses":3}],"messages":[{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.Len(t, req.Tools, 1)
				tool := req.Tools[0]
				assert.Equal(t, "function", tool.Type, "input_schema 存在且无显式 type 时补 function")
				assert.Equal(t, "get_weather", tool.Name)
				assert.Equal(t, "object", tool.Parameters["type"], "schema type 大写归一为小写")
				props := tool.Parameters["properties"].(map[string]any)
				city := props["city"].(map[string]any)
				assert.Equal(t, "string", city["type"])
				require.NotNil(t, tool.Config)
				assert.EqualValues(t, 3, tool.Config["max_uses"])
			},
		},
		{
			Name: p + "/decode_request/tool_choice_object_and_string", Protocol: p, Direction: DirDecodeRequest,
			Field: "tool_choice", SourceRef: "anthropic/adapter.go decodeToolChoice(对象/字符串双形态)",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"tool_choice":{"type":"tool","name":"get_weather"},"messages":[{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.NotNil(t, req.ToolChoice)
				assert.Equal(t, "tool", req.ToolChoice.Type)
				assert.Equal(t, "get_weather", req.ToolChoice.Name)
			},
		},
		{
			Name: p + "/decode_request/image_and_document_source", Protocol: p, Direction: DirDecodeRequest,
			Field: "image/document source{base64,url}", SourceRef: "research §A.3 图片/文档列",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"messages":[{"role":"user","content":[
				{"type":"image","source":{"type":"base64","media_type":"image/png","data":"aWpn"}},
				{"type":"document","source":{"type":"url","url":"https://example.com/x.pdf"}}]}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				images := BlocksOfType(req.Messages[0].Content, canonical.ContentTypeImage)
				require.Len(t, images, 1)
				assert.Equal(t, "aWpn", images[0].Image.Data)
				assert.Equal(t, "image/png", images[0].Image.MediaType)
				docs := BlocksOfType(req.Messages[0].Content, canonical.ContentTypeDocument)
				require.Len(t, docs, 1)
				assert.Equal(t, "https://example.com/x.pdf", docs[0].Document.URL)
			},
		},
		{
			Name: p + "/decode_request/metadata_user_id_embedded_session", Protocol: p, Direction: DirDecodeRequest,
			Field: "metadata.user_id(JSON 内嵌 session_id)", SourceRef: "anthropic/adapter.go DecodeRequest(session 提取)",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"metadata":{"user_id":"{\"session_id\":\"sess-42\"}"},"messages":[{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "sess-42", req.Session.ID)
			},
		},
		{
			Name: p + "/decode_request/cache_control_ttl", Protocol: p, Direction: DirDecodeRequest,
			Field: "cache_control.ttl", SourceRef: "anthropic/adapter.go DecodeRequest(cache.prompt_cache_retention)",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"cache_control":{"type":"ephemeral","ttl":"1h"},"messages":[{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "1h", req.Cache.PromptCacheRetention)
			},
		},
		{
			Name: p + "/decode_request/provider_scoped_top_k_inference_geo", Protocol: p, Direction: DirDecodeRequest,
			Field: "top_k/inference_geo → provider.anthropic.*", SourceRef: "research §A.3 采样溢出列;anthropicProviderScopedMappings",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"top_k":40,"inference_geo":"us","messages":[{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.Contains(t, req.ProviderScopedFields, "provider.anthropic.top_k")
				assert.EqualValues(t, 40, req.ProviderScopedFields["provider.anthropic.top_k"])
				require.Contains(t, req.ProviderScopedFields, "provider.anthropic.inference_geo")
				assert.Equal(t, "us", req.ProviderScopedFields["provider.anthropic.inference_geo"])
			},
		},
		{
			Name: p + "/decode_request/header_hints_version_beta", Protocol: p, Direction: DirDecodeRequest,
			Field: "anthropic-version/anthropic-beta headers", SourceRef: "anthropic/adapter.go DecodeRequest(HeaderHints)",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`,
			WireHeaders: map[string][]string{
				"Anthropic-Version": {"2023-06-01"},
				"Anthropic-Beta":    {"beta-a,beta-b"},
			},
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "2023-06-01", req.HeaderHints.AnthropicVersion)
				assert.Equal(t, []string{"beta-a", "beta-b"}, req.HeaderHints.AnthropicBeta)
			},
		},
		{
			Name: p + "/decode_request/output_config_format_and_effort", Protocol: p, Direction: DirDecodeRequest,
			Field: "output_config.format/output_config.effort", SourceRef: "research §A.3 结构化输出列",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"output_config":{"format":{"type":"json_schema","schema":{"type":"object"}},"effort":"high"},"messages":[{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.NotNil(t, req.ResponseFormat)
				assert.Equal(t, "json_schema", req.ResponseFormat.Type)
				assert.Equal(t, "object", req.ResponseFormat.Schema["type"])
				require.NotNil(t, req.Reasoning)
				assert.Equal(t, "high", req.Reasoning.Effort)
			},
		},

		{
			Name: p + "/encode_request/max_tokens_default_4096", Protocol: p, Direction: DirEncodeRequest,
			Field: "max_tokens<=0 补 4096", SourceRef: "research §A.6 quirk;anthropic/adapter.go anthropicDefaultMaxTokens",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model:    "claude-sonnet-4",
					Messages: []canonical.Message{{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}}},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				WireEqual(t, body, "max_tokens", 4096)
			},
		},
		{
			Name: p + "/round_trip/max_tokens_explicit_zero_preserved", Protocol: p, Direction: DirRequestRoundTrip,
			Field: "max_tokens 显式 0 经 Presence 保留", SourceRef: "anthropic/adapter.go EncodeRequest(PresenceKindZero 分支)",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":0,"messages":[{"role":"user","content":"hi"}]}`,
			CheckJSON: func(t *testing.T, body []byte) {
				WireEqual(t, body, "max_tokens", 0)
			},
		},
		{
			Name: p + "/encode_request/unknown_and_tool_roles_to_user", Protocol: p, Direction: DirEncodeRequest,
			Field: "role(未知/tool → user)", SourceRef: "research §A.3 角色列 + §A.6 未知 role→user;anthropicWireMessageRole",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model: "claude-sonnet-4", MaxTokens: 16,
					Messages: []canonical.Message{
						{Role: canonical.Role("weird"), Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "a"}}},
						{Role: canonical.RoleTool, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "b"}}},
						{Role: canonical.RoleModel, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "c"}}},
					},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "user", WireString(t, body, "messages.0.role"))
				assert.Equal(t, "user", WireString(t, body, "messages.1.role"))
				assert.Equal(t, "assistant", WireString(t, body, "messages.2.role"), "RoleModel 归一 assistant")
			},
		},
		{
			Name: p + "/encode_request/instruction_roles_hoisted_to_system", Protocol: p, Direction: DirEncodeRequest,
			Field: "system/developer 消息合入顶层 system", SourceRef: "anthropic/adapter.go buildAnthropicSystemAndMessages(\\n\\n join + dedupe)",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model: "claude-sonnet-4", MaxTokens: 16,
					SystemPrompt: "root prompt",
					Messages: []canonical.Message{
						{Role: canonical.RoleDeveloper, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "dev note"}}},
						{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}},
					},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "root prompt\n\ndev note", WireString(t, body, "system"))
				assert.EqualValues(t, 1, WireGet(t, body, "messages.#").Int(), "developer 消息不进 messages")
			},
		},
		{
			Name: p + "/encode_request/signature_only_thinking_kept", Protocol: p, Direction: DirEncodeRequest,
			Field:     "thinking(仅 signature 无正文)按原样回传,写出空串的 thinking 字段",
			SourceRef: "https://platform.claude.com/docs/en/build-with-claude/thinking-troubleshooting(The thinking field is empty in the response)",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model: "claude-sonnet-4", MaxTokens: 16,
					Messages: []canonical.Message{{
						Role: canonical.RoleAssistant,
						Content: []canonical.ContentBlock{
							{Type: canonical.ContentTypeReasoning, Reasoning: &canonical.ReasoningContent{Signature: "sig-only"}},
							{Type: canonical.ContentTypeText, Text: "answer"},
						},
					}},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.EqualValues(t, 2, WireGet(t, body, "messages.0.content.#").Int(), "signature-only thinking 保留")
				assert.JSONEq(t, `{"type":"thinking","thinking":"","signature":"sig-only"}`, WireGet(t, body, "messages.0.content.0").Raw)
				assert.Equal(t, "text", WireString(t, body, "messages.0.content.1.type"))
			},
		},
		{
			Name: p + "/encode_request/empty_content_placeholder", Protocol: p, Direction: DirEncodeRequest,
			Field: "空 content 补占位 text", SourceRef: "research §A.6 空 content 补占位;anthropic/adapter.go buildAnthropicSystemAndMessages + anthropicContentBlock(text omitempty)",
			KnownGap: "占位块 Text=\"\" 被 json omitempty 吞掉,wire 上是 {\"type\":\"text\"} 而非带空 text 字段(Anthropic API 要求 text 块必带 text 键)— #402",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model: "claude-sonnet-4", MaxTokens: 16,
					Messages: []canonical.Message{{Role: canonical.RoleUser}},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.EqualValues(t, 1, WireGet(t, body, "messages.0.content.#").Int())
				assert.Equal(t, "text", WireString(t, body, "messages.0.content.0.type"))

				WireAbsent(t, body, "messages.0.content.0.text")
			},
		},
		{
			Name: p + "/encode_request/reasoning_signature_roundtrip_blocks", Protocol: p, Direction: DirEncodeRequest,
			Field: "thinking/redacted_thinking 编码", SourceRef: "anthropic/adapter.go encodeContentBlock",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model: "claude-sonnet-4", MaxTokens: 16,
					Messages: []canonical.Message{{
						Role: canonical.RoleAssistant,
						Content: []canonical.ContentBlock{
							{Type: canonical.ContentTypeReasoning, Reasoning: &canonical.ReasoningContent{Text: "chain", Signature: "sig-1"}},
							{Type: canonical.ContentTypeReasoning, Reasoning: &canonical.ReasoningContent{RedactedData: "blob"}},
						},
					}},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "thinking", WireString(t, body, "messages.0.content.0.type"))
				assert.Equal(t, "chain", WireString(t, body, "messages.0.content.0.thinking"))
				assert.Equal(t, "sig-1", WireString(t, body, "messages.0.content.0.signature"))
				assert.Equal(t, "redacted_thinking", WireString(t, body, "messages.0.content.1.type"))
				assert.Equal(t, "blob", WireString(t, body, "messages.0.content.1.data"))
			},
		},
		{
			Name: p + "/encode_request/response_format_json_object_upgraded", Protocol: p, Direction: DirEncodeRequest,
			Field: "response_format json_object → output_config.format json_schema", SourceRef: "anthropic/adapter.go encodeAnthropicResponseFormat",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model: "claude-sonnet-4", MaxTokens: 16,
					Messages:       []canonical.Message{{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}}},
					ResponseFormat: &canonical.ResponseFormat{Type: "json_object"},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "json_schema", WireString(t, body, "output_config.format.type"))
			},
		},
		{
			Name: p + "/encode_request/function_tool_type_omitted", Protocol: p, Direction: DirEncodeRequest,
			Field: "tools[].type=function 编码时省略", SourceRef: "anthropic/adapter.go EncodeRequest(type=function → 空)",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model: "claude-sonnet-4", MaxTokens: 16,
					Messages: []canonical.Message{{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}}},
					Tools:    []canonical.Tool{{Type: "function", Name: "f", Parameters: map[string]any{"type": "object"}}},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				WireAbsent(t, body, "tools.0.type")
				assert.Equal(t, "f", WireString(t, body, "tools.0.name"))
				assert.Equal(t, "object", WireString(t, body, "tools.0.input_schema.type"))
			},
		},

		// ---- DecodeResponse / EncodeResponse ----
		{
			Name: p + "/decode_response/stop_reason_and_cache_usage", Protocol: p, Direction: DirDecodeResponse,
			Field: "stop_reason/cache_creation_input_tokens/cache_read_input_tokens", SourceRef: "research §A.3 usage/finish 列;anthropic/adapter.go DecodeResponse",
			WireBody: `{"id":"msg_01","type":"message","role":"assistant","model":"claude-sonnet-4","stop_reason":"tool_use",
				"content":[{"type":"text","text":"hi"}],
				"usage":{"input_tokens":10,"output_tokens":5,"cache_creation_input_tokens":7,"cache_read_input_tokens":3}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, "msg_01", resp.ID)
				assert.Equal(t, "msg_01", resp.ProviderResponseID)
				assert.Equal(t, canonical.StopReasonToolUse, resp.StopReason)

				assert.EqualValues(t, 20, resp.Usage.InputTokens)
				assert.EqualValues(t, 5, resp.Usage.OutputTokens)
				assert.EqualValues(t, 7, resp.Usage.CacheWriteTokens)
				assert.EqualValues(t, 3, resp.Usage.CacheReadTokens)
			},
		},
		{
			Name: p + "/decode_response/stop_sequence_maps_to_stop", Protocol: p, Direction: DirDecodeResponse,
			Field: "stop_reason=stop_sequence → canonical stop", SourceRef: "anthropic/adapter.go mapStopReason",
			WireBody: `{"id":"msg_02","type":"message","role":"assistant","model":"claude-sonnet-4","stop_reason":"stop_sequence","content":[{"type":"text","text":"x"}],"usage":{"input_tokens":1,"output_tokens":1}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, canonical.StopReasonStop, resp.StopReason)
			},
		},
		{
			Name: p + "/decode_response/unknown_stop_reason_passthrough", Protocol: p, Direction: DirDecodeResponse,
			Field: "未知 stop_reason 原样透传", SourceRef: "anthropic/adapter.go mapStopReason default 分支",
			WireBody: `{"id":"msg_03","type":"message","role":"assistant","model":"claude-sonnet-4","stop_reason":"pause_turn","content":[{"type":"text","text":"x"}],"usage":{"input_tokens":1,"output_tokens":1}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, canonical.StopReason("pause_turn"), resp.StopReason)
			},
		},
		{
			Name: p + "/decode_response/error_envelope_rejected", Protocol: p, Direction: DirDecodeResponse,
			Field: "type=error 信封 → error", SourceRef: "anthropic/adapter.go DecodeResponse 错误分支",
			WireBody: `{"type":"error","error":{"type":"overloaded_error","message":"try later"}}`,
			WantErr:  true,
		},
		{
			Name: p + "/decode_response/count_tokens_shape", Protocol: p, Direction: DirDecodeResponse,
			Field: "count_tokens 响应 {input_tokens}", SourceRef: "anthropic/adapter.go DecodeResponse(count-tokens 特例)",
			WireBody: `{"input_tokens":123}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.EqualValues(t, 123, resp.Usage.InputTokens)
				assert.EqualValues(t, 123, resp.Usage.TotalTokens)
			},
		},
		{
			Name: p + "/encode_response/msg_prefix_and_default_stop", Protocol: p, Direction: DirEncodeResponse,
			Field: "id msg_ 前缀补齐 + 空 stop_reason 兜底 end_turn", SourceRef: "anthropic/adapter.go EncodeResponse",
			NewResponse: func() *canonical.Response {
				return &canonical.Response{
					ID:    "abc123",
					Model: "claude-sonnet-4",
					Choices: []canonical.Choice{{Message: canonical.Message{
						Role:    canonical.RoleAssistant,
						Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}},
					}}},
					Usage: canonical.Usage{InputTokens: 11, OutputTokens: 1, CacheWriteTokens: 4, CacheReadTokens: 5},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "msg_abc123", WireString(t, body, "id"))
				assert.Equal(t, "message", WireString(t, body, "type"))
				assert.Equal(t, "end_turn", WireString(t, body, "stop_reason"))

				WireEqual(t, body, "usage.input_tokens", 2)
				WireEqual(t, body, "usage.cache_creation_input_tokens", 4)
				WireEqual(t, body, "usage.cache_read_input_tokens", 5)
			},
		},

		{
			Name: p + "/round_trip/tool_flow_stable", Protocol: p, Direction: DirRequestRoundTrip,
			Field: "tool_use/tool_result 往返稳定", SourceRef: "research §A.3 tool 往返列(round-trip 不变量)",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":64,"messages":[
				{"role":"user","content":"check weather"},
				{"role":"assistant","content":[{"type":"tool_use","id":"toolu_9","name":"get_weather","input":{"city":"sf"}}]},
				{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_9","content":"sunny"}]}]}`,
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "tool_use", WireString(t, body, "messages.1.content.0.type"))
				assert.Equal(t, "toolu_9", WireString(t, body, "messages.1.content.0.id"))
				assert.Equal(t, "tool_result", WireString(t, body, "messages.2.content.0.type"))
				assert.Equal(t, "toolu_9", WireString(t, body, "messages.2.content.0.tool_use_id"))
			},
			CheckRequest: func(t *testing.T, again *canonical.Request) {
				require.Len(t, again.Messages, 3)
				calls := BlocksOfType(again.Messages[1].Content, canonical.ContentTypeToolCall)
				require.Len(t, calls, 1)
				assert.Equal(t, "toolu_9", calls[0].ToolCall.ID)
			},
		},
	}
}
