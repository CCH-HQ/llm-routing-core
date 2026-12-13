// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func bedrockConverseCases() []ConversionCase {
	const p = "bedrock_converse"
	converseHeaders := http.Header{"X-Gateway-Request-Path": {"/model/anthropic.claude-sonnet-4-5-20250929-v1%3A0/converse-stream"}}
	return []ConversionCase{
		{
			Name:        p + "/decode_request/metadata",
			Protocol:    p,
			Direction:   DirDecodeRequest,
			Field:       "model(path) / stream(path) / serviceTier / system",
			SourceRef:   "bedrockconverse/adapter.go DecodeRequest",
			WireBody:    `{"system":[{"text":"be concise"}],"messages":[{"role":"user","content":[{"text":"hello"}]}],"serviceTier":{"type":"priority"}}`,
			WireHeaders: converseHeaders,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "anthropic.claude-sonnet-4-5-20250929-v1:0", req.Model)
				assert.True(t, req.Stream)
				assert.Equal(t, canonical.FormatBedrockConverse, req.ClientFormat)
				assert.Equal(t, canonical.OperationGenerate, req.Operation)
				assert.Equal(t, "priority", req.ServiceTier)
				assert.Equal(t, "be concise", req.SystemPrompt)
				assert.Equal(t, "system", req.SystemInstruction.NativeCarrier)
			},
		},
		{
			Name:        p + "/decode_request/not_an_object",
			Protocol:    p,
			Direction:   DirDecodeRequest,
			Field:       "请求体不是 JSON 对象",
			SourceRef:   "bedrockconverse/adapter.go DecodeRequest",
			WireBody:    `["invalid"]`,
			WireHeaders: converseHeaders,
			WantErr:     true,
		},
		{
			Name:       p + "/encode_request/conversion_engine",
			Protocol:   p,
			Direction:  DirEncodeRequest,
			Field:      "EncodeRequest 交给转换引擎",
			SourceRef:  "bedrockconverse/adapter.go EncodeRequest",
			NewRequest: func() *canonical.Request { return &canonical.Request{Model: "amazon.nova-pro-v1:0"} },
			WantErr:    true,
		},
		{
			Name:        p + "/decode_response/end_turn",
			Protocol:    p,
			Direction:   DirDecodeResponse,
			Field:       "x-amzn-requestid / stopReason",
			SourceRef:   "https://docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_Converse.html",
			WireBody:    `{"output":{"message":{"role":"assistant","content":[{"text":"Hello!"}]}},"stopReason":"end_turn","usage":{"inputTokens":12,"outputTokens":4,"totalTokens":16},"metrics":{"latencyMs":320}}`,
			WireHeaders: http.Header{"X-Amzn-Requestid": {"req-converse-123"}},
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.True(t, resp.Shallow)
				assert.Equal(t, "req-converse-123", resp.ID)
				assert.Equal(t, canonical.StopReasonEnd, resp.StopReason)
			},
		},
		{
			Name:      p + "/decode_response/tool_use_overrides_end_turn",
			Protocol:  p,
			Direction: DirDecodeResponse,
			Field:     "含客户端 toolUse 块时结束原因归为 tool_use",
			SourceRef: "bedrockconverse/adapter.go ReadResponseFacts",
			WireBody:  `{"output":{"message":{"role":"assistant","content":[{"toolUse":{"toolUseId":"tooluse_1","name":"get_weather","input":{"city":"Tokyo"}}}]}},"stopReason":"end_turn","usage":{"inputTokens":20,"outputTokens":10,"totalTokens":30},"metrics":{"latencyMs":210}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, canonical.StopReasonToolUse, resp.StopReason)
			},
		},
	}
}
