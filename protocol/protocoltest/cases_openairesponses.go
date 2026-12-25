// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func openAIResponsesCases() []ConversionCase {
	const p = "openairesponses"
	return []ConversionCase{

		{
			Name: p + "/decode_request/previous_response_id", Protocol: p, Direction: DirDecodeRequest,
			Field: "previous_response_id", SourceRef: "research §A.4;openairesponses/adapter.go:212",
			WireBody: `{"model":"gpt-4o","previous_response_id":"resp_prev","input":"hi"}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "resp_prev", req.Session.PreviousResponseID)
			},
		},
		{
			Name: p + "/round_trip/previous_response_id_explicit_empty_preserved", Protocol: p, Direction: DirRequestRoundTrip,
			Field: "previous_response_id 显式空串", SourceRef: "research §A.4(显式空串保留);openairesponses/adapter.go:1301 applyOpenAIResponsesPresence",
			WireBody: `{"model":"gpt-4o","previous_response_id":"","input":"hi"}`,
			CheckJSON: func(t *testing.T, body []byte) {
				r := WireGet(t, body, "previous_response_id")
				require.True(t, r.Exists(), "显式空串必须 round-trip 回写")
				assert.Equal(t, "", r.String())
			},
		},
		{
			Name: p + "/decode_request/conversation_string_and_object", Protocol: p, Direction: DirDecodeRequest,
			Field: "conversation({id} 对象形态)", SourceRef: "research §A.4;openairesponses/adapter.go:206",
			WireBody: `{"model":"gpt-4o","conversation":{"id":"conv_1"},"input":"hi"}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "conv_1", req.Session.ConversationID)
				assert.Empty(t, req.Session.ID, "conversation 是服务端对话句柄,不是会话标识")
			},
		},
		{
			Name: p + "/decode_request/conversation_bare_string", Protocol: p, Direction: DirDecodeRequest,
			Field: "conversation(裸 string 形态)", SourceRef: "research §A.4(裸 string 或 {id})",
			WireBody: `{"model":"gpt-4o","conversation":"conv_2","input":"hi"}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "conv_2", req.Session.ConversationID)
			},
		},
		{
			Name: p + "/encode_request/conversation_reencoded_as_object", Protocol: p, Direction: DirEncodeRequest,
			Field: "Session.ConversationID → conversation {id}", SourceRef: "research §A.4(编码回 {\"id\":…});openairesponses/adapter.go EncodeRequest",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model:    "gpt-4o",
					Session:  canonical.CanonicalSession{ConversationID: "conv_9"},
					Messages: []canonical.Message{{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}}},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "conv_9", WireString(t, body, "conversation.id"))
			},
		},
		{
			Name: p + "/encode_request/client_session_id_not_encoded_as_conversation", Protocol: p, Direction: DirEncodeRequest,
			Field: "Session.ID(其他协议的会话标识)不编码为 conversation", SourceRef: "openairesponses/adapter.go EncodeRequest conversation",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model:    "gpt-4o",
					Session:  canonical.CanonicalSession{ID: "6f1c2c1e-claude-code-session"},
					Messages: []canonical.Message{{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}}},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.False(t, WireGet(t, body, "conversation").Exists(), "Claude Code 会话标识不得发成上游 conversation")
			},
		},
		{
			Name: p + "/decode_request/store_background_include_provider_scoped", Protocol: p, Direction: DirDecodeRequest,
			Field: "store/background/include/truncation → provider.openai.*", SourceRef: "research §A.4(仅 provider-scoped,跨协议丢);openairesponses/adapter.go:1392-1414",
			KnownGap: "include 仍整体 provider-scoped,不展开为一等字段(响应侧 reasoning item / encrypted_content 提取已由 WP-3A 落地;include 请求语义归 WP-3)— G-5,#402",
			WireBody: `{"model":"gpt-4o","store":false,"background":true,"truncation":"auto","include":["reasoning.encrypted_content"],"input":"hi"}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {

				require.NotNil(t, req.Session.Store, "store 必须解析为一等 Session.Store")
				assert.False(t, *req.Session.Store)
				assert.NotContains(t, req.ProviderScopedFields, "provider.openai.store")
				assert.Equal(t, true, req.ProviderScopedFields["provider.openai.background"])
				assert.Equal(t, "auto", req.ProviderScopedFields["provider.openai.truncation"])
				require.Contains(t, req.ProviderScopedFields, "provider.openai.include")

				assert.Empty(t, req.Session.ID, "include 不影响 session 一等字段")
			},
		},
		{
			Name: p + "/decode_request/instructions_system_carrier", Protocol: p, Direction: DirDecodeRequest,
			Field: "instructions", SourceRef: "research §A.3 system 列 + §A.4 instructions 行",
			WireBody: `{"model":"gpt-4o","instructions":"be terse","input":"hi"}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "be terse", req.SystemPrompt)
				assert.Equal(t, "instructions", req.SystemInstruction.NativeCarrier)
				assert.Equal(t, "$.instructions", req.SystemInstruction.SourceLocation)
			},
		},
		{
			Name: p + "/decode_request/input_bare_string", Protocol: p, Direction: DirDecodeRequest,
			Field: "input(裸 string 形态)", SourceRef: "openairesponses/adapter.go decodeInputItems(string → user 消息)",
			WireBody: `{"model":"gpt-4o","input":"just text"}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.Len(t, req.Messages, 1)
				assert.Equal(t, canonical.RoleUser, req.Messages[0].Role)
				require.Len(t, req.Messages[0].Content, 1)
				assert.Equal(t, "just text", req.Messages[0].Content[0].Text)
			},
		},
		{
			Name: p + "/decode_request/function_call_items_top_level", Protocol: p, Direction: DirDecodeRequest,
			Field: "function_call/function_call_output 顶层 item", SourceRef: "research §A.3 tool 往返列(A2 修复:顶层 item)",
			WireBody: `{"model":"gpt-4o","input":[
				{"type":"function_call","call_id":"call_1","name":"get_weather","arguments":"{\"city\":\"sf\"}"},
				{"type":"function_call_output","call_id":"call_1","output":"sunny"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.Len(t, req.Messages, 2)
				assert.Equal(t, canonical.RoleAssistant, req.Messages[0].Role)
				calls := BlocksOfType(req.Messages[0].Content, canonical.ContentTypeToolCall)
				require.Len(t, calls, 1)
				assert.Equal(t, "call_1", calls[0].ToolCall.ID)
				assert.Equal(t, "get_weather", calls[0].ToolCall.Name)
				assert.Equal(t, canonical.RoleTool, req.Messages[1].Role)
				results := BlocksOfType(req.Messages[1].Content, canonical.ContentTypeToolResult)
				require.Len(t, results, 1)
				assert.Equal(t, "call_1", results[0].ToolResult.ToolCallID)
				assert.Equal(t, "sunny", results[0].ToolResult.Content)
			},
		},
		{
			Name: p + "/decode_request/developer_message_item_role", Protocol: p, Direction: DirDecodeRequest,
			Field: "input message item role=developer → RoleDeveloper", SourceRef: "openairesponses/adapter.go decodeRole(developer→developer, system→system)",
			WireBody: `{"model":"gpt-4o","input":[{"type":"message","role":"developer","content":[{"type":"input_text","text":"dev rules"}]}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.NotEmpty(t, req.Messages)
				assert.Equal(t, canonical.RoleDeveloper, req.Messages[0].Role)
			},
		},
		{
			Name: p + "/decode_request/system_message_item_role", Protocol: p, Direction: DirDecodeRequest,
			Field: "input message item role=system → RoleSystem", SourceRef: "openairesponses/adapter.go decodeRole(system→system)",
			WireBody: `{"model":"gpt-4o","input":[{"type":"message","role":"system","content":[{"type":"input_text","text":"sys rules"}]}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.NotEmpty(t, req.Messages)
				assert.Equal(t, canonical.RoleSystem, req.Messages[0].Role)
			},
		},
		{
			Name: p + "/decode_request/reasoning_effort_summary", Protocol: p, Direction: DirDecodeRequest,
			Field: "reasoning{effort,summary}", SourceRef: "research §A.3 thinking 列(请求侧 reasoning{effort,summary})",
			WireBody: `{"model":"o3","reasoning":{"effort":"medium","summary":"auto"},"input":"hi"}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.NotNil(t, req.Reasoning)
				assert.Equal(t, "medium", req.Reasoning.Effort)
				assert.Equal(t, "auto", req.Reasoning.Summary)
			},
		},
		{
			Name: p + "/decode_request/text_format_json_schema", Protocol: p, Direction: DirDecodeRequest,
			Field: "text.format", SourceRef: "research §A.3 结构化输出列(text.format)",
			WireBody: `{"model":"gpt-4o","text":{"format":{"type":"json_schema","name":"out","schema":{"type":"object"}}},"input":"hi"}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.NotNil(t, req.ResponseFormat)
				assert.Equal(t, "json_schema", req.ResponseFormat.Type)
			},
		},
		{
			Name: p + "/decode_request/tool_choice_function_object_to_tool", Protocol: p, Direction: DirDecodeRequest,
			Field: "tool_choice {type:function} → canonical tool", SourceRef: "openairesponses/adapter.go DecodeRequest(function→tool 归一,对照 openaicompat 不归一)",
			WireBody: `{"model":"gpt-4o","tool_choice":{"type":"function","function":{"name":"f"}},"input":"hi"}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.NotNil(t, req.ToolChoice)
				assert.Equal(t, "tool", req.ToolChoice.Type)
				assert.Equal(t, "f", req.ToolChoice.Name)
			},
		},
		{
			Name: p + "/decode_request/local_shell_call_unmodeled", Protocol: p, Direction: DirDecodeRequest,
			Field: "local_shell_call(_output) item", SourceRef: "research §C G-14(codex 兼容:local_shell 未建模)",
			KnownGap: "local_shell_call / local_shell_call_output 未建模:现状按普通 message item 兜底解码,shell 调用语义(action/exec 命令)丢失 — G-14,#402",
			WireBody: `{"model":"gpt-4o","input":[
				{"type":"local_shell_call","call_id":"call_ls1","status":"completed","action":{"type":"exec","command":["ls","-la"]}},
				{"type":"local_shell_call_output","call_id":"call_ls1","output":"total 0"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {

				require.Len(t, req.Messages, 2)
				for _, msg := range req.Messages {
					assert.Empty(t, BlocksOfType(msg.Content, canonical.ContentTypeToolCall),
						"local_shell_call 现状不映射 ToolCall(建模后本断言应反转)")
					assert.Empty(t, BlocksOfType(msg.Content, canonical.ContentTypeToolResult),
						"local_shell_call_output 现状不映射 ToolResult(建模后本断言应反转)")
				}
			},
		},

		// ---- EncodeRequest ----
		{
			Name: p + "/encode_request/assistant_text_output_text", Protocol: p, Direction: DirEncodeRequest,
			Field: "assistant 文本 → output_text", SourceRef: "openairesponses/adapter.go EncodeRequest(isAssistantRole → output_text)",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model: "gpt-4o",
					Messages: []canonical.Message{
						{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "prev answer"}}},
					},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "output_text", WireString(t, body, "input.0.content.0.type"))
			},
		},
		{
			Name: p + "/encode_request/tool_result_only_becomes_function_call_output", Protocol: p, Direction: DirEncodeRequest,
			Field: "ToolResult-only 消息 → function_call_output item", SourceRef: "research §A.3 tool 往返列(顶层 item 编码)",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model: "gpt-4o",
					Messages: []canonical.Message{
						{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeToolCall, ToolCall: &canonical.ToolCall{ID: "call_1", Name: "f", Arguments: "{}"}}}},
						{Role: canonical.RoleTool, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeToolResult, ToolResult: &canonical.ToolResult{ToolCallID: "call_1", Content: "ok"}}}},
					},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				var sawFunctionCall, sawOutput bool
				for _, item := range WireGet(t, body, "input").Array() {
					switch item.Get("type").String() {
					case "function_call":
						sawFunctionCall = true
						assert.Equal(t, "call_1", item.Get("call_id").String())
						assert.Equal(t, "f", item.Get("name").String())
					case "function_call_output":
						sawOutput = true
						assert.Equal(t, "call_1", item.Get("call_id").String())
						assert.Equal(t, "ok", item.Get("output").String())
					}
				}
				assert.True(t, sawFunctionCall, "缺 function_call item")
				assert.True(t, sawOutput, "缺 function_call_output item")
			},
		},
		{
			Name: p + "/encode_request/tool_choice_any_becomes_required", Protocol: p, Direction: DirEncodeRequest,
			Field: "tool_choice any → required", SourceRef: "research §A.6 quirk(Responses any→required);openairesponses/adapter.go:559",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model:      "gpt-4o",
					ToolChoice: &canonical.ToolChoice{Type: "any"},
					Tools:      []canonical.Tool{{Name: "f", Parameters: map[string]any{"type": "object"}}},
					Messages:   []canonical.Message{{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}}},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "required", WireString(t, body, "tool_choice"))
				assert.Equal(t, "function", WireString(t, body, "tools.0.type"), "Responses tools 是扁平 function item")
				assert.Equal(t, "f", WireString(t, body, "tools.0.name"))
			},
		},
		{
			Name: p + "/encode_request/empty_input_placeholder", Protocol: p, Direction: DirEncodeRequest,
			Field: "空 messages → user input_text 占位", SourceRef: "openairesponses/adapter.go EncodeRequest(空 input 兜底;text omitempty)",
			KnownGap: "占位 input_text 的 text=\"\" 被 json omitempty 吞掉,wire 上是 {\"type\":\"input_text\"} 而非带空 text 字段 — #402",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{Model: "gpt-4o"}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "user", WireString(t, body, "input.0.role"))
				assert.Equal(t, "input_text", WireString(t, body, "input.0.content.0.type"))

				WireAbsent(t, body, "input.0.content.0.text")
			},
		},
		{
			Name: p + "/encode_request/instructions_joined_from_system_sources", Protocol: p, Direction: DirEncodeRequest,
			Field: "SystemPrompt+RoleSystem/RoleSystemInstruction 合并 instructions", SourceRef: "openairesponses/adapter.go EncodeRequest(systemParts)",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model:        "gpt-4o",
					SystemPrompt: "root",
					Messages: []canonical.Message{
						{Role: canonical.RoleSystem, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "system"}}},
						{Role: canonical.RoleSystemInstruction, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "instruction"}}},
						{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}},
					},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "root\n\nsystem\n\ninstruction", WireString(t, body, "instructions"))
				input := WireGet(t, body, "input").Array()
				require.Len(t, input, 1, "system roles must not remain in input")
				assert.Equal(t, "user", input[0].Get("role").String())
			},
		},

		// ---- DecodeResponse / EncodeResponse ----
		{
			Name: p + "/decode_response/output_items_and_usage_details", Protocol: p, Direction: DirDecodeResponse,
			Field: "output[message/function_call] + usage.input_tokens_details.cached_tokens", SourceRef: "research §A.3 usage/cache 列 + tool 往返列",
			WireBody: `{"id":"resp_1","object":"response","model":"gpt-4o","status":"completed",
				"output":[
					{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]},
					{"id":"fc_1","type":"function_call","call_id":"call_1","name":"f","arguments":"{}"}],
				"usage":{"input_tokens":10,"output_tokens":6,"total_tokens":16,
					"input_tokens_details":{"cached_tokens":4},"output_tokens_details":{"reasoning_tokens":2}}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, "resp_1", resp.ID)
				assert.Equal(t, "resp_1", resp.ProviderResponseID)
				assert.EqualValues(t, 4, resp.Usage.CacheReadTokens)
				assert.EqualValues(t, 2, resp.Usage.ReasoningTokens)
				blocks := OnlyChoiceContent(t, resp)
				texts := BlocksOfType(blocks, canonical.ContentTypeText)
				require.Len(t, texts, 1)
				assert.Equal(t, "hello", texts[0].Text)
				calls := BlocksOfType(blocks, canonical.ContentTypeToolCall)
				require.Len(t, calls, 1)
				assert.Equal(t, "call_1", calls[0].ToolCall.ID)
				assert.Equal(t, canonical.StopReasonToolUse, resp.StopReason, "function_call 存在 → tool_use")
			},
		},
		{
			Name: p + "/decode_response/reasoning_item_preserved", Protocol: p, Direction: DirDecodeResponse,
			Field: "output[type=reasoning] + encrypted_content", SourceRef: "issue #402 WP-3A(G-5 修复:reasoning item 进 canonical);openairesponses/adapter.go DecodeResponse case reasoning",
			WireBody: `{"id":"resp_2","object":"response","model":"o3","status":"completed",
				"output":[
					{"id":"rs_1","type":"reasoning","summary":[{"type":"summary_text","text":"thought about it"}],"encrypted_content":"ENCRYPTED-BLOB"},
					{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"answer"}]}],
				"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				blocks := OnlyChoiceContent(t, resp)
				reasoning := BlocksOfType(blocks, canonical.ContentTypeReasoning)
				require.Len(t, reasoning, 1, "reasoning item 必须进 canonical choice content")
				assert.Equal(t, "rs_1", reasoning[0].ItemID, "上游 item id 必须保留")
				require.NotNil(t, reasoning[0].Reasoning)
				assert.Equal(t, []string{"thought about it"}, reasoning[0].Reasoning.Summary)
				assert.Equal(t, "ENCRYPTED-BLOB", reasoning[0].Reasoning.EncryptedContent)
				assert.Equal(t, "thought about it", reasoning[0].Text, "块级 Text 镜像 summary 合并视图")
				texts := BlocksOfType(blocks, canonical.ContentTypeText)
				require.Len(t, texts, 1)
				assert.Equal(t, "answer", texts[0].Text)
				assert.Equal(t, "msg_1", texts[0].ItemID, "message item id 必须保留")
				assert.Equal(t, blocks[0].Type, canonical.ContentTypeReasoning, "reasoning 块保持 output 顺序(先于 message)")
			},
		},
		{
			Name: p + "/encode_response/reasoning_item_reemitted", Protocol: p, Direction: DirEncodeResponse,
			Field: "reasoning 块 → output[type=reasoning](id/summary/encrypted_content)", SourceRef: "issue #402 WP-3A;openairesponses/adapter.go encodeResponsesReasoningOutputItem",
			NewResponse: func() *canonical.Response {
				return &canonical.Response{
					ID: "resp_up", Model: "o3",
					Choices: []canonical.Choice{{Message: canonical.Message{
						Role: canonical.RoleAssistant,
						Content: []canonical.ContentBlock{
							{
								Type: canonical.ContentTypeReasoning, ItemID: "rs_1",
								Text: "thought about it",
								Reasoning: &canonical.ReasoningContent{
									Summary:          []string{"thought about it"},
									EncryptedContent: "ENCRYPTED-BLOB",
								},
							},
							{Type: canonical.ContentTypeText, ItemID: "msg_1", Text: "answer"},
						},
					}}},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "reasoning", WireString(t, body, "output.0.type"), "reasoning item 顺序在 message 之前")
				assert.Equal(t, "rs_1", WireString(t, body, "output.0.id"))
				assert.Equal(t, "summary_text", WireString(t, body, "output.0.summary.0.type"))
				assert.Equal(t, "thought about it", WireString(t, body, "output.0.summary.0.text"))
				assert.Equal(t, "ENCRYPTED-BLOB", WireString(t, body, "output.0.encrypted_content"))

				WireAbsent(t, body, "output.0.content")
				assert.Equal(t, "message", WireString(t, body, "output.1.type"))
				assert.Equal(t, "msg_1", WireString(t, body, "output.1.id"))
			},
		},
		{
			Name: p + "/decode_request/reasoning_input_item", Protocol: p, Direction: DirDecodeRequest,
			Field: "input[type=reasoning](store=false 无状态回放)", SourceRef: "issue #402 WP-3A;openairesponses/adapter.go decodeInputItem case reasoning",
			WireBody: `{"model":"o3","input":[
				{"type":"reasoning","id":"rs_9","summary":[{"type":"summary_text","text":"prior thought"}],"encrypted_content":"BLOB-9"},
				{"type":"message","role":"user","content":[{"type":"input_text","text":"next turn"}]}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.Len(t, req.Messages, 2)
				assert.Equal(t, canonical.RoleAssistant, req.Messages[0].Role, "reasoning 历史归属 assistant 轮")
				reasoning := BlocksOfType(req.Messages[0].Content, canonical.ContentTypeReasoning)
				require.Len(t, reasoning, 1)
				assert.Equal(t, "rs_9", reasoning[0].ItemID)
				require.NotNil(t, reasoning[0].Reasoning)
				assert.Equal(t, []string{"prior thought"}, reasoning[0].Reasoning.Summary)
				assert.Equal(t, "BLOB-9", reasoning[0].Reasoning.EncryptedContent)
			},
		},
		{
			Name: p + "/round_trip/reasoning_encrypted_content_and_summary", Protocol: p, Direction: DirRequestRoundTrip,
			Field: "reasoning item(encrypted_content+summary)同协议无损往返", SourceRef: "issue #402 WP-3A(G-5 修复:store=false 多轮 reasoning 上下文保真)",
			WireBody: `{"model":"o3","store":false,"input":[
				{"type":"reasoning","id":"rs_9","summary":[{"type":"summary_text","text":"part one"},{"type":"summary_text","text":"part two"}],"encrypted_content":"BLOB-9"},
				{"type":"function_call","id":"fc_9","call_id":"call_9","name":"f","arguments":"{}"},
				{"type":"function_call_output","call_id":"call_9","output":"ok"}]}`,
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "reasoning", WireString(t, body, "input.0.type"))
				assert.Equal(t, "rs_9", WireString(t, body, "input.0.id"))
				assert.Equal(t, "part one", WireString(t, body, "input.0.summary.0.text"))
				assert.Equal(t, "part two", WireString(t, body, "input.0.summary.1.text"), "summary part 边界必须保留")
				assert.Equal(t, "BLOB-9", WireString(t, body, "input.0.encrypted_content"))
				assert.Equal(t, "function_call", WireString(t, body, "input.1.type"))
				assert.Equal(t, "fc_9", WireString(t, body, "input.1.id"), "function_call item id(fc_*)必须与 call_id 一起往返")
				assert.Equal(t, "call_9", WireString(t, body, "input.1.call_id"))
			},
			CheckRequest: func(t *testing.T, again *canonical.Request) {
				require.NotEmpty(t, again.Messages)
				reasoning := BlocksOfType(again.Messages[0].Content, canonical.ContentTypeReasoning)
				require.Len(t, reasoning, 1)
				assert.Equal(t, []string{"part one", "part two"}, reasoning[0].Reasoning.Summary)
				assert.Equal(t, "BLOB-9", reasoning[0].Reasoning.EncryptedContent)
			},
		},
		{
			Name: p + "/decode_request/item_reference_typed", Protocol: p, Direction: DirDecodeRequest,
			Field: "input[type=item_reference]", SourceRef: "issue #402 WP-3A;openairesponses/adapter.go decodeInputItem case item_reference",
			WireBody: `{"model":"gpt-4o","input":[
				{"type":"item_reference","id":"msg_prev"},
				{"type":"message","role":"user","content":[{"type":"input_text","text":"and now?"}]}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.Len(t, req.Messages, 2)
				refs := BlocksOfType(req.Messages[0].Content, canonical.ContentTypeItemReference)
				require.Len(t, refs, 1, "item_reference 必须 typed 保留,不得退化为空消息")
				assert.Equal(t, "msg_prev", refs[0].ItemID)
			},
		},
		{
			Name: p + "/round_trip/item_reference_reemitted", Protocol: p, Direction: DirRequestRoundTrip,
			Field: "item_reference 同协议往返", SourceRef: "issue #402 WP-3A(非代管透传/重编保真;代管解析归 responsestate)",
			WireBody: `{"model":"gpt-4o","input":[{"type":"item_reference","id":"msg_prev"},{"type":"message","role":"user","content":[{"type":"input_text","text":"and now?"}]}]}`,
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "item_reference", WireString(t, body, "input.0.type"))
				assert.Equal(t, "msg_prev", WireString(t, body, "input.0.id"))

				assert.Equal(t, "user", WireString(t, body, "input.1.role"))
			},
		},
		{
			Name: p + "/decode_stream/reasoning_item_done_snapshot", Protocol: p, Direction: DirDecodeStream,
			Field: "response.output_item.done(reasoning 快照)", SourceRef: "issue #402 WP-3A;openairesponses/adapter.go applyResponsesReasoningItemSnapshot",
			EventType: "response.output_item.done",
			WireBody: `{"type":"response.output_item.done","output_index":0,"item":{"id":"rs_1","type":"reasoning",
				"summary":[{"type":"summary_text","text":"streamed thought"}],"encrypted_content":"STREAM-BLOB"}}`,
			CheckEvents: func(t *testing.T, events []*canonical.StreamEvent) {
				require.Len(t, events, 1)
				evt := events[0]
				assert.Equal(t, canonical.StreamEventPing, evt.Type, "快照对编码器必须中性(Ping)")
				assert.Equal(t, "rs_1", evt.ItemID)
				require.Len(t, evt.ReasoningDelta, 1)
				block := evt.ReasoningDelta[0]
				assert.Empty(t, block.Text, "快照块级 Text 必须留空,防跨协议文本消费方重复输出")
				require.NotNil(t, block.Reasoning)
				assert.Equal(t, []string{"streamed thought"}, block.Reasoning.Summary)
				assert.Equal(t, "STREAM-BLOB", block.Reasoning.EncryptedContent)
				marked := false
				for _, sub := range evt.SubEvents {
					if sub.Type == canonical.SubEventReasoningItemSnapshot {
						marked = true
					}
				}
				assert.True(t, marked, "必须携带 reasoning_item_snapshot 标记(StreamCapture 替换语义)")
			},
		},
		{
			Name: p + "/decode_stream/reasoning_summary_delta_carries_item_id", Protocol: p, Direction: DirDecodeStream,
			Field: "response.reasoning_summary_text.delta item_id", SourceRef: "issue #402 WP-3A;openairesponses/adapter.go populateResponsesStreamMetadata",
			EventType: "response.reasoning_summary_text.delta",
			WireBody:  `{"type":"response.reasoning_summary_text.delta","item_id":"rs_1","output_index":0,"summary_index":0,"delta":"thinking…"}`,
			CheckEvents: func(t *testing.T, events []*canonical.StreamEvent) {
				require.Len(t, events, 1)
				assert.Equal(t, "rs_1", events[0].ItemID)
				require.Len(t, events[0].ReasoningDelta, 1)
				assert.Equal(t, "thinking…", events[0].ReasoningDelta[0].Text)
			},
		},
		{
			Name: p + "/encode_request/rebuilt_history_reasoning_reemitted", Protocol: p, Direction: DirEncodeRequest,
			Field: "链重建历史 reasoning 块 → 顶层 reasoning 输入项", SourceRef: "issue #402 WP-3A;openairesponses/adapter.go EncodeRequest topLevelItems",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model: "o3",
					Messages: []canonical.Message{
						{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "turn1"}}},
						{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{
							{
								Type: canonical.ContentTypeReasoning, ItemID: "rs_1",
								Text: "prior thought",
								Reasoning: &canonical.ReasoningContent{
									Summary:          []string{"prior thought"},
									EncryptedContent: "BLOB-1",
								},
							},
							{Type: canonical.ContentTypeText, ItemID: "msg_1", Text: "prior answer"},
						}},
						{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "turn2"}}},
					},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "input_text", WireString(t, body, "input.0.content.0.type"))
				assert.Equal(t, "reasoning", WireString(t, body, "input.1.type"), "reasoning 输入项先于其所属 message")
				assert.Equal(t, "rs_1", WireString(t, body, "input.1.id"))
				assert.Equal(t, "BLOB-1", WireString(t, body, "input.1.encrypted_content"))

				assert.Equal(t, "assistant", WireString(t, body, "input.2.role"))
				assert.Equal(t, "msg_1", WireString(t, body, "input.2.id"))
				assert.Equal(t, "output_text", WireString(t, body, "input.2.content.0.type"))
				assert.Equal(t, "user", WireString(t, body, "input.3.role"))
			},
		},
		{
			Name: p + "/encode_request/cross_protocol_thinking_still_dropped", Protocol: p, Direction: DirEncodeRequest,
			Field: "anthropic thinking(Text+Signature)不重编为 reasoning item", SourceRef: "issue #402 WP-3A(signature 是 provider-opaque,禁止跨协议翻译;维持既有丢弃)",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model: "gpt-4o",
					Messages: []canonical.Message{
						{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{
							{Type: canonical.ContentTypeReasoning, Text: "cot", Reasoning: &canonical.ReasoningContent{Text: "cot", Signature: "sig-abc"}},
							{Type: canonical.ContentTypeText, Text: "prev answer"},
						}},
						{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}},
					},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				for _, item := range WireGet(t, body, "input").Array() {
					assert.NotEqual(t, "reasoning", item.Get("type").String(), "签名型 thinking 不得编成 reasoning item")
				}
				assert.NotContains(t, string(body), "sig-abc", "signature 绝不外发到 Responses wire")
			},
		},
		{
			Name: p + "/decode_response/incomplete_max_output_tokens", Protocol: p, Direction: DirDecodeResponse,
			Field: "status=incomplete + incomplete_details.reason", SourceRef: "research §A.3 finish 列(incomplete+原因推断);inferResponsesStopReason",
			WireBody: `{"id":"resp_3","object":"response","model":"gpt-4o","status":"incomplete",
				"incomplete_details":{"reason":"max_output_tokens"},
				"output":[{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"cut"}]}],
				"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, canonical.StopReasonMaxTokens, resp.StopReason)
			},
		},
		{
			Name: p + "/encode_response/synthetic_resp_id_when_empty", Protocol: p, Direction: DirEncodeResponse,
			Field: "空 ID → resp_+uuid 合成", SourceRef: "research §A.4 response.id 行;openairesponses/adapter.go:605",
			NewResponse: func() *canonical.Response {
				return &canonical.Response{
					Model: "gpt-4o",
					Choices: []canonical.Choice{{Message: canonical.Message{
						Role:    canonical.RoleAssistant,
						Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}},
					}}},
					Usage: canonical.Usage{InputTokens: 1, OutputTokens: 1},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				id := WireString(t, body, "id")
				assert.True(t, strings.HasPrefix(id, "resp_"), "合成 id 应带 resp_ 前缀,got %q", id)
				assert.Equal(t, "response", WireString(t, body, "object"))
				assert.Equal(t, "completed", WireString(t, body, "status"))
				assert.Equal(t, "message", WireString(t, body, "output.0.type"))
				assert.True(t, strings.HasPrefix(WireString(t, body, "output.0.id"), "msg_"))
			},
		},
		{
			Name: p + "/encode_response/upstream_id_preserved", Protocol: p, Direction: DirEncodeResponse,
			Field: "上游 ID 透传", SourceRef: "research §C G-3(非流式透传上游 id)",
			NewResponse: func() *canonical.Response {
				return &canonical.Response{
					ID: "resp_upstream", Model: "gpt-4o",
					Choices: []canonical.Choice{{Message: canonical.Message{
						Role:    canonical.RoleAssistant,
						Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}},
					}}},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "resp_upstream", WireString(t, body, "id"))
			},
		},

		{
			Name: p + "/round_trip/stateful_fields_stable", Protocol: p, Direction: DirRequestRoundTrip,
			Field: "previous_response_id/prompt_cache_key/instructions 往返", SourceRef: "research §A.4(round-trip 回写);openairesponses/adapter.go EncodeRequest systemParts",

			WireBody: `{"model":"gpt-4o","previous_response_id":"resp_prev","prompt_cache_key":"pck-1","instructions":"be terse","input":"hi"}`,
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "resp_prev", WireString(t, body, "previous_response_id"))
				assert.Equal(t, "pck-1", WireString(t, body, "prompt_cache_key"))
				assert.Equal(t, "be terse", WireString(t, body, "instructions"))
			},
			CheckRequest: func(t *testing.T, again *canonical.Request) {
				assert.Equal(t, "resp_prev", again.Session.PreviousResponseID)
				assert.Equal(t, "pck-1", again.Cache.PromptCacheKey)
			},
		},
	}
}
