// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func interactionsCases() []ConversionCase {
	const p = "google_interactions"
	createHeaders := http.Header{"X-Gateway-Request-Path": {"/v1beta/interactions"}}
	return []ConversionCase{
		{
			Name: p + "/decode_request/metadata", Protocol: p, Direction: DirDecodeRequest,
			Field: "model / stream / previous_interaction_id / store / service_tier / system_instruction", SourceRef: "geminiinteractions/adapter.go DecodeRequest",
			WireBody:    `{"model":"gemini-3-flash","stream":true,"input":"hi","previous_interaction_id":"v1_prev","store":false,"service_tier":"flex","system_instruction":"be brief"}`,
			WireHeaders: createHeaders,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "gemini-3-flash", req.Model)
				assert.True(t, req.Stream)
				assert.Equal(t, canonical.FormatGoogleInteractions, req.ClientFormat)
				assert.Equal(t, canonical.OperationGenerate, req.Operation)
				assert.Equal(t, "v1_prev", req.Session.PreviousResponseID)
				require.NotNil(t, req.Session.Store)
				assert.False(t, *req.Session.Store)
				assert.Equal(t, "flex", req.ServiceTier)
				assert.Equal(t, "be brief", req.SystemPrompt)
				assert.Equal(t, "system_instruction", req.SystemInstruction.NativeCarrier)
			},
		},
		{
			Name: p + "/decode_request/resource_path", Protocol: p, Direction: DirDecodeRequest,
			Field: "查询、取消与删除没有会话内容", SourceRef: "geminiinteractions/adapter.go DecodeRequest",
			Endpoint: "google.conversation.interactions.cancel",
			WireBody: `{}`, WireHeaders: http.Header{"X-Gateway-Request-Path": {"/v1beta/interactions/v1_abc/cancel"}},
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, canonical.OperationResource, req.Operation)
				assert.Equal(t, "conversation.interactions.cancel", req.OperationID)
				assert.Equal(t, "conversation.interactions.cancel", req.InboundOperation)
				assert.Equal(t, "v1_abc", req.Session.PreviousResponseID)
				assert.Empty(t, req.Model)
			},
		},
		{
			Name: p + "/decode_request/resource_path_get", Protocol: p, Direction: DirDecodeRequest,
			Field: "查询的 operation 取绑定的端点", SourceRef: "geminiinteractions/adapter.go DecodeRequest",
			Endpoint: "google.conversation.interactions.get",
			WireBody: `{}`, WireHeaders: http.Header{"X-Gateway-Request-Path": {"/v1beta/interactions/v1_abc"}},
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, canonical.OperationResource, req.Operation)
				assert.Equal(t, "conversation.interactions.get", req.OperationID)
				assert.Equal(t, "v1_abc", req.Session.PreviousResponseID)
			},
		},
		{
			Name: p + "/decode_request/resource_path_unbound", Protocol: p, Direction: DirDecodeRequest,
			Field: "没有绑定端点的适配器不解码资源操作", SourceRef: "geminiinteractions/adapter.go DecodeRequest",
			WireBody: `{}`, WireHeaders: http.Header{"X-Gateway-Request-Path": {"/v1beta/interactions/v1_abc/cancel"}},
			WantErr: true,
		},
		{
			Name: p + "/decode_request/not_an_object", Protocol: p, Direction: DirDecodeRequest,
			Field: "请求体不是 JSON 对象", SourceRef: "geminiinteractions/adapter.go DecodeRequest",
			WireBody: `["x"]`, WireHeaders: createHeaders, WantErr: true,
		},
		{
			Name: p + "/encode_request/conversion_engine", Protocol: p, Direction: DirEncodeRequest,
			Field: "EncodeRequest 交给转换引擎", SourceRef: "geminiinteractions/adapter.go EncodeRequest",
			NewRequest: func() *canonical.Request { return &canonical.Request{Model: "m"} },
			WantErr:    true,
		},
		{
			Name: p + "/decode_response/shallow_interaction", Protocol: p, Direction: DirDecodeResponse,
			Field: "id / model / status", SourceRef: "__fixtures__/basic.json",
			WireBody: `{"id":"v1_x","status":"completed","model":"gemini-2.5-flash","object":"interaction","steps":[{"type":"model_output","content":[{"type":"text","text":"hi"}]}],"usage":{"total_input_tokens":7,"total_output_tokens":19}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.True(t, resp.Shallow)
				assert.Equal(t, "v1_x", resp.ID)
				assert.Equal(t, "gemini-2.5-flash", resp.Model)
				assert.Equal(t, canonical.StopReasonEnd, resp.StopReason)
			},
		},
		{
			Name: p + "/decode_response/requires_action", Protocol: p, Direction: DirDecodeResponse,
			Field: "客户端函数调用的结束原因", SourceRef: "__fixtures__/tool-call-step1.json",
			WireBody: `{"id":"v1_t","status":"requires_action","model":"m","object":"interaction","steps":[{"type":"function_call","id":"c1","name":"weather","arguments":{"city":"Paris"}}]}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, canonical.StopReasonToolUse, resp.StopReason)
			},
		},
		{
			Name: p + "/decode_response/empty_delete", Protocol: p, Direction: DirDecodeResponse,
			Field: "删除的空对象应答", SourceRef: "interactions-api#deleting-an-interaction",
			WireBody: `{}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.True(t, resp.Shallow)
				assert.Empty(t, resp.ID)
			},
		},
		{
			Name: p + "/encode_response/conversion_engine", Protocol: p, Direction: DirEncodeResponse,
			Field: "EncodeResponse 交给转换引擎", SourceRef: "geminiinteractions/adapter.go EncodeResponse",
			NewResponse: func() *canonical.Response { return &canonical.Response{} },
			WantErr:     true,
		},
		{
			Name: p + "/decode_stream/created", Protocol: p, Direction: DirDecodeStream,
			Field: "interaction.created 的 id 与模型", SourceRef: "__fixtures__/basic.chunks.txt",
			EventType: "interaction.created",
			WireBody:  `{"interaction":{"id":"v1_s","status":"in_progress","object":"interaction","model":"gemini-2.5-flash"},"event_type":"interaction.created"}`,
			CheckEvents: func(t *testing.T, events []*canonical.StreamEvent) {
				require.Len(t, events, 1)
				assert.Equal(t, canonical.StreamEventDelta, events[0].Type)
				assert.Equal(t, "v1_s", events[0].ResponseID)
				assert.Equal(t, "gemini-2.5-flash", events[0].Model)
			},
		},
		{
			Name: p + "/decode_stream/completed", Protocol: p, Direction: DirDecodeStream,
			Field: "interaction.completed 带结束原因", SourceRef: "__fixtures__/basic.chunks.txt",
			EventType: "interaction.completed",
			WireBody:  `{"interaction":{"id":"v1_s","status":"completed","usage":{"total_input_tokens":7},"object":"interaction","model":"gemini-2.5-flash"},"event_type":"interaction.completed"}`,
			CheckEvents: func(t *testing.T, events []*canonical.StreamEvent) {
				require.Len(t, events, 1)
				assert.Equal(t, canonical.StreamEventDelta, events[0].Type)
				assert.Equal(t, "v1_s", events[0].ResponseID)
				assert.Equal(t, string(canonical.StopReasonEnd), events[0].FinishReason)
			},
		},
		{
			Name: p + "/decode_stream/done", Protocol: p, Direction: DirDecodeStream,
			Field: "done 帧([DONE])是终止帧", SourceRef: "ai.google.dev/static/api/interactions-v1.openapi.json x-speakeasy-sse-sentinel",
			EventType: "done",
			WireBody:  `[DONE]`,
			CheckEvents: func(t *testing.T, events []*canonical.StreamEvent) {
				require.Len(t, events, 1)
				assert.Equal(t, canonical.StreamEventDone, events[0].Type)
			},
		},
		{
			Name: p + "/decode_stream/error", Protocol: p, Direction: DirDecodeStream,
			Field: "流内 error 事件", SourceRef: "interactions/streaming#error-events",
			EventType: "error",
			WireBody:  `{"event_type":"error","error":{"code":"service_unavailable","message":"busy"}}`,
			CheckEvents: func(t *testing.T, events []*canonical.StreamEvent) {
				require.Len(t, events, 1)
				assert.Equal(t, canonical.StreamEventError, events[0].Type)
				require.NotNil(t, events[0].Error)
				assert.Equal(t, "busy", events[0].Error.Message)
				assert.Equal(t, "service_unavailable", events[0].Error.Type)
			},
		},
		{
			Name: p + "/encode_stream/raw_frame", Protocol: p, Direction: DirEncodeStream,
			Field: "同格式的帧原样写出", SourceRef: "geminiinteractions/adapter.go EncodeStreamEvent",
			NewStreamEvent: func() *canonical.StreamEvent {
				return &canonical.StreamEvent{Type: canonical.StreamEventDelta, RawEventType: "step.delta", RawData: []byte(`{"index":0,"delta":{"type":"text","text":"x"},"event_type":"step.delta"}`), SourceProtocol: p}
			},
			CheckEncodedEvent: func(t *testing.T, eventName string, data []byte) {
				assert.Equal(t, "step.delta", eventName)
				assert.JSONEq(t, `{"index":0,"delta":{"type":"text","text":"x"},"event_type":"step.delta"}`, string(data))
			},
		},
	}
}
