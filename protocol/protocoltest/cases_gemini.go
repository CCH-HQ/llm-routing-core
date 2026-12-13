// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

// GeminiStableToolCallID handles gemini stable tool call ID.
func GeminiStableToolCallID(name string) string {
	h := sha256.New()
	h.Write([]byte("gemini_fc:"))
	h.Write([]byte(name))
	return "call_" + hex.EncodeToString(h.Sum(nil))[:16]
}

func geminiHeaders(path string) map[string][]string {
	return map[string][]string{"X-Gateway-Request-Path": {path}}
}

func geminiCases() []ConversionCase {
	const p = "gemini"
	const genPath = "/v1beta/models/gemini-2.5-pro:generateContent"
	return []ConversionCase{
		// ---- DecodeRequest ----
		{
			Name: p + "/decode_request/model_and_stream_from_path", Protocol: p, Direction: DirDecodeRequest,
			Field: "path model 载体 + :streamGenerateContent", SourceRef: "gemini/adapter.go DecodeRequest(modelFromPath/stream 判定)",
			WireBody:    `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			WireHeaders: geminiHeaders("/v1beta/models/gemini-2.5-pro:streamGenerateContent?alt=sse"),
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "gemini-2.5-pro", req.Model)
				assert.True(t, req.Stream)
				assert.Equal(t, "conversation.gemini_generate_content.create", req.OperationID)
				assert.Equal(t, "conversation.gemini_generate_content.create", req.InboundOperation)
				assert.Equal(t, canonical.FormatGemini, req.ClientFormat)
			},
		},
		{
			Name: p + "/decode_request/generate_content_path_non_stream", Protocol: p, Direction: DirDecodeRequest,
			Field: "path model 载体 + :generateContent(非流式,同一 operation)", SourceRef: "gemini/adapter.go DecodeRequest(modelFromPath/stream 判定)",
			WireBody:    `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			WireHeaders: geminiHeaders(genPath),
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "gemini-2.5-pro", req.Model)
				assert.False(t, req.Stream)
				assert.Equal(t, "conversation.gemini_generate_content.create", req.OperationID)
				assert.Equal(t, "conversation.gemini_generate_content.create", req.InboundOperation)
			},
		},
		{
			Name: p + "/decode_request/system_instruction_parts", Protocol: p, Direction: DirDecodeRequest,
			Field: "systemInstruction.parts", SourceRef: "research §A.3 system 列",
			WireBody:    `{"systemInstruction":{"parts":[{"text":"be terse"},{"text":"reply zh"}]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			WireHeaders: geminiHeaders(genPath),
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "be terse\nreply zh", req.SystemPrompt)
				assert.Equal(t, "systemInstruction", req.SystemInstruction.NativeCarrier)
			},
		},
		{
			Name: p + "/decode_request/roles_model_and_unknown", Protocol: p, Direction: DirDecodeRequest,
			Field: "role(model↔assistant,其余→user)", SourceRef: "research §A.3 角色列;decodeGeminiRole",
			WireBody: `{"contents":[
				{"role":"model","parts":[{"text":"prev"}]},
				{"role":"user","parts":[{"text":"hi"}]},
				{"role":"whatever","parts":[{"text":"x"}]}]}`,
			WireHeaders: geminiHeaders(genPath),
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.Len(t, req.Messages, 3)
				assert.Equal(t, canonical.RoleAssistant, req.Messages[0].Role)
				assert.Equal(t, canonical.RoleUser, req.Messages[1].Role)
				assert.Equal(t, canonical.RoleUser, req.Messages[2].Role, "未知 role 兜底 user")
			},
		},
		{
			Name: p + "/decode_request/thought_part_signature_not_preserved", Protocol: p, Direction: DirDecodeRequest,
			Field: "part.thought=true(+thoughtSignature)", SourceRef: "research §A.3 thinking 列(无 thoughtSignature 字段,签名不保留)",
			KnownGap: "gemini part 级 thoughtSignature 未建模:签名既不进 canonical Reasoning.Signature 也不 provider-scoped,跨协议/回放即丢失 — #402",
			WireBody: `{"contents":[{"role":"model","parts":[
				{"text":"chain of thought","thought":true,"thoughtSignature":"sig-blob"},
				{"text":"answer"}]}]}`,
			WireHeaders: geminiHeaders(genPath),
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				blocks := BlocksOfType(req.Messages[0].Content, canonical.ContentTypeReasoning)
				require.Len(t, blocks, 1)
				assert.Equal(t, "chain of thought", blocks[0].Reasoning.Text)
				assert.Empty(t, blocks[0].Reasoning.Signature,
					"现状:thoughtSignature 丢失(建模后本断言应反转)")
			},
		},
		{
			Name: p + "/decode_request/function_call_synthetic_id", Protocol: p, Direction: DirDecodeRequest,
			Field: "functionCall 无 ID → call_+sha256(name)", SourceRef: "research §A.3/§A.6(合成稳定 call_+sha256);stableToolCallIDByName",
			WireBody: `{"contents":[
				{"role":"model","parts":[{"functionCall":{"name":"get_weather","args":{"city":"sf"}}}]},
				{"role":"user","parts":[{"functionResponse":{"name":"get_weather","response":{"result":"sunny"}}}]}]}`,
			WireHeaders: geminiHeaders(genPath),
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				wantID := GeminiStableToolCallID("get_weather")
				calls := BlocksOfType(req.Messages[0].Content, canonical.ContentTypeToolCall)
				require.Len(t, calls, 1)
				assert.Equal(t, wantID, calls[0].ToolCall.ID)
				assert.JSONEq(t, `{"city":"sf"}`, calls[0].ToolCall.Arguments)
				results := BlocksOfType(req.Messages[1].Content, canonical.ContentTypeToolResult)
				require.Len(t, results, 1)
				assert.Equal(t, wantID, results[0].ToolResult.ToolCallID,
					"functionResponse 侧必须合成同一 ID 才能关联")
			},
		},
		{
			Name: p + "/decode_request/inline_data_snake_case_compat", Protocol: p, Direction: DirDecodeRequest,
			Field: "inlineData/inline_data(camel+snake 双形态)", SourceRef: "research §A.3 图片/文档列;geminiPart.UnmarshalJSON",
			WireBody: `{"contents":[{"role":"user","parts":[
				{"inlineData":{"mimeType":"image/png","data":"aWpn"}},
				{"inline_data":{"mime_type":"application/pdf","data":"cGRm"}}]}]}`,
			WireHeaders: geminiHeaders(genPath),
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				images := BlocksOfType(req.Messages[0].Content, canonical.ContentTypeImage)
				require.Len(t, images, 1)
				assert.Equal(t, "aWpn", images[0].Image.Data)
				assert.Equal(t, "image/png", images[0].Image.MediaType)
				docs := BlocksOfType(req.Messages[0].Content, canonical.ContentTypeDocument)
				require.Len(t, docs, 1, "非 image mime 走 Document")
			},
		},
		{
			Name: p + "/decode_request/generation_config_scalars", Protocol: p, Direction: DirDecodeRequest,
			Field: "generationConfig{maxOutputTokens,temperature,topP,stopSequences}", SourceRef: "research §A.3;gemini/adapter.go DecodeRequest",
			WireBody:    `{"generationConfig":{"maxOutputTokens":256,"temperature":0.3,"topP":0.8,"stopSequences":["STOP"]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			WireHeaders: geminiHeaders(genPath),
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, 256, req.MaxTokens)
				require.NotNil(t, req.Temperature)
				assert.InDelta(t, 0.3, *req.Temperature, 1e-9)
				assert.Equal(t, []string{"STOP"}, req.Stop)
			},
		},
		{
			Name: p + "/decode_request/thinking_config", Protocol: p, Direction: DirDecodeRequest,
			Field: "generationConfig.thinkingConfig{thinkingBudget,includeThoughts}", SourceRef: "research §A.3 thinking 列(请求配置)",
			WireBody:    `{"generationConfig":{"thinkingConfig":{"thinkingBudget":1024,"includeThoughts":true}},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			WireHeaders: geminiHeaders(genPath),
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.NotNil(t, req.Reasoning)
				require.NotNil(t, req.Reasoning.BudgetTokens)
				assert.Equal(t, 1024, *req.Reasoning.BudgetTokens)
				require.NotNil(t, req.Reasoning.IncludeThoughts)
				assert.True(t, *req.Reasoning.IncludeThoughts)
			},
		},
		{
			Name: p + "/decode_request/response_mime_and_schema", Protocol: p, Direction: DirDecodeRequest,
			Field: "responseMimeType+responseSchema", SourceRef: "research §A.3 结构化输出列;decodeGeminiResponseFormat",
			WireBody:    `{"generationConfig":{"responseMimeType":"application/json","responseSchema":{"type":"object"}},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			WireHeaders: geminiHeaders(genPath),
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.NotNil(t, req.ResponseFormat)
				assert.Equal(t, "json_schema", req.ResponseFormat.Type, "mime json + schema → json_schema")
				assert.Equal(t, "object", req.ResponseFormat.Schema["type"])
			},
		},
		{
			Name: p + "/decode_request/cached_content_resource", Protocol: p, Direction: DirDecodeRequest,
			Field: "cachedContent", SourceRef: "gemini/adapter.go DecodeRequest(cache.resource_id)",
			WireBody:    `{"cachedContent":"cachedContents/abc","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			WireHeaders: geminiHeaders(genPath),
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "cachedContents/abc", req.Cache.ResourceID)
			},
		},
		{
			Name: p + "/decode_request/function_declarations_schema_normalized", Protocol: p, Direction: DirDecodeRequest,
			Field: "tools[].functionDeclarations(schema 大小写归一)", SourceRef: "research §A.3 tools 列;schemautil.LowercaseTypes",
			WireBody:    `{"tools":[{"functionDeclarations":[{"name":"f","description":"d","parameters":{"type":"OBJECT","properties":{"q":{"type":"STRING"}}}}]}],"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			WireHeaders: geminiHeaders(genPath),
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.Len(t, req.Tools, 1)
				assert.Equal(t, "object", req.Tools[0].Parameters["type"])
			},
		},
		{
			Name: p + "/decode_request/tool_config_mode_any", Protocol: p, Direction: DirDecodeRequest,
			Field: "toolConfig.functionCallingConfig.mode(ANY→any)", SourceRef: "gemini/adapter.go normalizeGeminiFunctionCallingMode",
			WireBody:    `{"toolConfig":{"functionCallingConfig":{"mode":"ANY"}},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			WireHeaders: geminiHeaders(genPath),
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.NotNil(t, req.ToolChoice)
				assert.Equal(t, "any", req.ToolChoice.Type)
			},
		},
		{
			Name: p + "/decode_request/provider_scoped_generation_and_safety", Protocol: p, Direction: DirDecodeRequest,
			Field: "topK/candidateCount/seed/penalties/safetySettings → provider.google.*", SourceRef: "research §A.3 采样溢出列;geminiGenerationProviderScopedMappings",
			WireBody: `{"generationConfig":{"topK":40,"candidateCount":2,"seed":7,"presencePenalty":0.1,"frequencyPenalty":0.2},
				"safetySettings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_NONE"}],
				"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			WireHeaders: geminiHeaders(genPath),
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				for _, key := range []string{
					"provider.google.top_k", "provider.google.candidate_count", "provider.google.seed",
					"provider.google.presence_penalty", "provider.google.frequency_penalty",
					"provider.google.safety_settings",
				} {
					assert.Contains(t, req.ProviderScopedFields, key)
				}
				assert.EqualValues(t, 40, req.ProviderScopedFields["provider.google.top_k"])
			},
		},

		// ---- EncodeRequest ----
		{
			Name: p + "/encode_request/roles_and_thought_part", Protocol: p, Direction: DirEncodeRequest,
			Field: "assistant→model + Reasoning→thought part(签名丢失)", SourceRef: "research §A.3 角色/thinking 列;encodeGeminiMessage",
			KnownGap: "canonical Reasoning.Signature 编码到 gemini 时丢失(wire 无 thoughtSignature 字段)— #402",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model: "gemini-2.5-pro",
					Messages: []canonical.Message{
						{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{
							{Type: canonical.ContentTypeReasoning, Reasoning: &canonical.ReasoningContent{Text: "cot", Signature: "sig-1"}},
							{Type: canonical.ContentTypeText, Text: "ans"},
						}},
						{Role: canonical.RoleTool, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "aux"}}},
					},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "model", WireString(t, body, "contents.0.role"))
				assert.Equal(t, "cot", WireString(t, body, "contents.0.parts.0.text"))
				WireEqual(t, body, "contents.0.parts.0.thought", true)
				WireAbsent(t, body, "contents.0.parts.0.thoughtSignature")
				assert.Equal(t, "user", WireString(t, body, "contents.1.role"), "非 assistant 一律 user")
			},
		},
		{
			Name: p + "/encode_request/tool_result_function_response_name_is_call_id", Protocol: p, Direction: DirEncodeRequest,
			Field: "ToolResult → functionResponse.name=ToolCallID", SourceRef: "gemini/adapter.go encodeGeminiMessage(ToolResult 分支)",
			KnownGap: "canonical ToolResult 编码 gemini 时 functionResponse.name 取 ToolCallID 而非工具名;非 gemini 来源的 call_id 会以原样进 name — 行为盘点见 #402",
			NewRequest: func() *canonical.Request {
				return &canonical.Request{
					Model: "gemini-2.5-pro",
					Messages: []canonical.Message{{
						Role: canonical.RoleTool,
						Content: []canonical.ContentBlock{{
							Type:       canonical.ContentTypeToolResult,
							ToolResult: &canonical.ToolResult{ToolCallID: "call_abc", Content: `{"ok":true}`},
						}},
					}},
				}
			},
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "call_abc", WireString(t, body, "contents.0.parts.0.functionResponse.name"))
			},
		},

		// ---- DecodeResponse ----
		{
			Name: p + "/decode_response/usage_and_synthetic_id", Protocol: p, Direction: DirDecodeResponse,
			Field: "usageMetadata + 合成 gen_ 响应 ID", SourceRef: "research §A.3 usage/cache 列;gemini/adapter.go syntheticResponseID",
			WireBody: `{"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]},"finishReason":"STOP"}],
				"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":4,"totalTokenCount":14,"cachedContentTokenCount":6}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.EqualValues(t, 10, resp.Usage.InputTokens)
				assert.EqualValues(t, 4, resp.Usage.OutputTokens)
				assert.EqualValues(t, 14, resp.Usage.TotalTokens)
				assert.EqualValues(t, 6, resp.Usage.CacheReadTokens, "cachedContentTokenCount → CacheRead")
				assert.True(t, len(resp.ID) > 4 && resp.ID[:4] == "gen_", "generateContent 无原生 id,合成 gen_ 前缀,got %q", resp.ID)
				assert.Equal(t, canonical.StopReasonEnd, resp.StopReason, "STOP → end_turn")
			},
		},
		{
			Name: p + "/decode_response/finish_reason_matrix", Protocol: p, Direction: DirDecodeResponse,
			Field: "finishReason(MAX_TOKENS)", SourceRef: "research §A.3 finish 列;decodeFinishReason",
			WireBody: `{"candidates":[{"content":{"role":"model","parts":[{"text":"x"}]},"finishReason":"MAX_TOKENS"}]}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, canonical.StopReasonMaxTokens, resp.StopReason)
			},
		},
		{
			Name: p + "/decode_response/unknown_finish_reason_end_turn", Protocol: p, Direction: DirDecodeResponse,
			Field: "未知 finishReason → end_turn", SourceRef: "research §A.3 finish 列(STOP/未知→end_turn)",
			WireBody: `{"candidates":[{"content":{"role":"model","parts":[{"text":"x"}]},"finishReason":"SAFETY"}]}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, canonical.StopReasonEnd, resp.StopReason)
			},
		},
		{
			Name: p + "/decode_response/count_tokens_shape", Protocol: p, Direction: DirDecodeResponse,
			Field: "countTokens {totalTokens}", SourceRef: "gemini/adapter.go DecodeResponse(count-tokens 特例)",
			WireBody: `{"totalTokens":55,"cachedContentTokenCount":5}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.EqualValues(t, 55, resp.Usage.InputTokens)
				assert.EqualValues(t, 55, resp.Usage.TotalTokens)
				assert.EqualValues(t, 5, resp.Usage.CacheReadTokens)
			},
		},
		{
			Name: p + "/decode_response/prompt_blocked_rejected", Protocol: p, Direction: DirDecodeResponse,
			Field: "promptFeedback.blockReason → error", SourceRef: "gemini/adapter.go DecodeResponse(blocked 分支)",
			WireBody: `{"promptFeedback":{"blockReason":"SAFETY"}}`,
			WantErr:  true,
		},

		{
			Name: p + "/decode_stream/same_frame_text_then_done", Protocol: p, Direction: DirDecodeStream,
			Field: "同帧 text+finishReason 拆为文本事件 + Done", SourceRef: "gemini/adapter.go decodeStreamCandidate(按 parts 顺序产出单一种类事件，结束事件恒在最后)",
			WireBody: `{"candidates":[{"content":{"role":"model","parts":[{"text":"short reply"}]},"finishReason":"STOP"}],
				"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":2,"totalTokenCount":5}}`,
			CheckEvents: func(t *testing.T, events []*canonical.StreamEvent) {

				require.Len(t, events, 2, "同帧 text+finish 拆为文本事件与 Done")
				text, done := events[0], events[1]
				assert.Equal(t, canonical.StreamEventDelta, text.Type)
				require.NotNil(t, text.Delta)
				assert.Equal(t, "short reply", text.Delta.Text)
				assert.True(t, text.RawFrameSibling, "原始帧随最后一个事件透传")
				assert.Equal(t, canonical.StreamEventDone, done.Type)
				require.NotNil(t, done.Delta)
				assert.Equal(t, canonical.StopReasonEnd, done.Delta.StopReason, "STOP → end_turn")
				require.NotNil(t, done.Usage, "同帧 usageMetadata 一并映射")
				assert.EqualValues(t, 3, done.Usage.InputTokens)
				assert.EqualValues(t, 2, done.Usage.OutputTokens)
				assert.EqualValues(t, 5, done.Usage.TotalTokens)
				assert.NotEmpty(t, done.RawData)
			},
		},

		{
			Name: p + "/round_trip/system_and_function_call_stable", Protocol: p, Direction: DirRequestRoundTrip,
			Field: "systemInstruction/functionCall 往返稳定", SourceRef: "research §A.3(round-trip 不变量)",
			WireBody: `{"systemInstruction":{"parts":[{"text":"be terse"}]},"contents":[
				{"role":"model","parts":[{"functionCall":{"name":"get_weather","args":{"city":"sf"}}}]}]}`,
			WireHeaders: geminiHeaders(genPath),
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "be terse", WireString(t, body, "systemInstruction.parts.0.text"))
				assert.Equal(t, "get_weather", WireString(t, body, "contents.0.parts.0.functionCall.name"))
				assert.Equal(t, "sf", WireString(t, body, "contents.0.parts.0.functionCall.args.city"))
			},
		},
	}
}

func geminiLiveCases() []ConversionCase {
	const p = "google_gemini_live"
	return []ConversionCase{
		{
			Name: p + "/decode_request/unsupported", Protocol: p, Direction: DirDecodeRequest,
			Field: "DecodeRequest 拒绝", SourceRef: "geminilive/adapter.go(realtime 走 WS bridge,不走缓冲面)",
			WireBody: `{"setup":{}}`, WantErr: true,
		},
		{
			Name: p + "/encode_request/unsupported", Protocol: p, Direction: DirEncodeRequest,
			Field: "EncodeRequest 拒绝", SourceRef: "geminilive/adapter.go",
			NewRequest: func() *canonical.Request { return &canonical.Request{Model: "gemini-live"} },
			WantErr:    true,
		},
		{
			Name: p + "/decode_response/unsupported", Protocol: p, Direction: DirDecodeResponse,
			Field: "DecodeResponse 拒绝", SourceRef: "geminilive/adapter.go",
			WireBody: `{}`, WantErr: true,
		},
		{
			Name: p + "/encode_response/unsupported", Protocol: p, Direction: DirEncodeResponse,
			Field: "EncodeResponse 拒绝", SourceRef: "geminilive/adapter.go",
			NewResponse: func() *canonical.Response { return &canonical.Response{} },
			WantErr:     true,
		},
		{
			Name: p + "/decode_stream/unsupported", Protocol: p, Direction: DirDecodeStream,
			Field: "DecodeStreamEvent 拒绝", SourceRef: "geminilive/adapter.go",
			WireBody: `{}`, WantErr: true,
		},
		{
			Name: p + "/encode_stream/unsupported", Protocol: p, Direction: DirEncodeStream,
			Field: "EncodeStreamEvent 拒绝", SourceRef: "geminilive/adapter.go",
			NewStreamEvent: func() *canonical.StreamEvent { return &canonical.StreamEvent{Type: canonical.StreamEventDelta} },
			WantErr:        true,
		},
	}
}
