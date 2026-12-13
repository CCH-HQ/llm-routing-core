// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func cnCloudCases() []ConversionCase {
	return []ConversionCase{
		{
			Name:        "dashscope_generation/decode_request/metadata",
			Protocol:    "dashscope_generation",
			Direction:   DirDecodeRequest,
			Field:       "model / X-DashScope-SSE",
			SourceRef:   "dashscopegeneration/adapter.go DecodeRequest",
			WireBody:    `{"model":"qwen-plus","input":{"messages":[{"role":"user","content":"hi"}]}}`,
			WireHeaders: http.Header{"X-DashScope-Sse": {"enable"}},
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "qwen-plus", req.Model)
				assert.True(t, req.Stream)
				assert.Equal(t, canonical.FormatDashScopeGeneration, req.ClientFormat)
			},
		},
		{
			Name:      "dashscope_generation/decode_response/facts",
			Protocol:  "dashscope_generation",
			Direction: DirDecodeResponse,
			Field:     "request_id / finish_reason",
			SourceRef: "dashscopegeneration/adapter.go ReadResponseFacts",
			WireBody:  `{"request_id":"req-ds-1","output":{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"hello"}}]}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, "req-ds-1", resp.ID)
				assert.Equal(t, canonical.StopReasonEnd, resp.StopReason)
			},
		},
		{
			Name:      "hunyuan_chat/decode_request/metadata",
			Protocol:  "hunyuan_chat",
			Direction: DirDecodeRequest,
			Field:     "Model / Stream",
			SourceRef: "hunyuanchat/adapter.go DecodeRequest",
			WireBody:  `{"Model":"hunyuan-turbos-latest","Stream":true,"Messages":[{"Role":"user","Content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "hunyuan-turbos-latest", req.Model)
				assert.True(t, req.Stream)
				assert.Equal(t, canonical.FormatHunyuanChat, req.ClientFormat)
			},
		},
		{
			Name:      "hunyuan_chat/decode_response/facts",
			Protocol:  "hunyuan_chat",
			Direction: DirDecodeResponse,
			Field:     "Response.Id / FinishReason",
			SourceRef: "hunyuanchat/adapter.go ReadResponseFacts",
			WireBody:  `{"Response":{"Id":"hy-1","RequestId":"req-hy-1","Choices":[{"FinishReason":"stop","Message":{"Role":"assistant","Content":"hello"}}]}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, "hy-1", resp.ID)
				assert.Equal(t, canonical.StopReasonEnd, resp.StopReason)
			},
		},
		{
			Name:      "openaicompat/decode_request/dashscope_compatible_embedding",
			Protocol:  "openaicompat",
			Endpoint:  "dashscope.embedding.create~compatible",
			Direction: DirDecodeRequest,
			Field:     "model / input / dimensions",
			SourceRef: "docs.qwencloud.com/api-reference/text-embedding/openai-embedding",
			WireBody:  `{"model":"text-embedding-v4","input":["hello","world"],"dimensions":1024}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "text-embedding-v4", req.Model)
				assert.Equal(t, []string{"hello", "world"}, req.Embedding.TextInputs())
			},
		},
		{
			Name:      "openaicompat/decode_request/hunyuan_embedding",
			Protocol:  "openaicompat",
			Endpoint:  "hunyuan.embedding.create",
			Direction: DirDecodeRequest,
			Field:     "model / input",
			SourceRef: "cloud.tencent.com/document/product/1729/111007",
			WireBody:  `{"model":"hunyuan-embedding","input":"hello hunyuan"}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "hunyuan-embedding", req.Model)
				assert.Equal(t, []string{"hello hunyuan"}, req.Embedding.TextInputs())
			},
		},
		{
			Name:      "openaicompat/decode_request/tokenhub_embedding",
			Protocol:  "openaicompat",
			Endpoint:  "tokenhub.embedding.create",
			Direction: DirDecodeRequest,
			Field:     "model / input",
			SourceRef: "cloud.tencent.com/document/product/1823/133515",
			WireBody:  `{"model":"kinfra-text-embedding-0.6b","input":["hello tokenhub"]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "kinfra-text-embedding-0.6b", req.Model)
				assert.Equal(t, []string{"hello tokenhub"}, req.Embedding.TextInputs())
			},
		},
		{
			Name:      "openaicompat/decode_request/siliconflow_embedding",
			Protocol:  "openaicompat",
			Endpoint:  "siliconflow.embedding.create",
			Direction: DirDecodeRequest,
			Field:     "model / input / dimensions",
			SourceRef: "docs.siliconflow.cn/docs/api/embeddings-post",
			WireBody:  `{"model":"Qwen/Qwen3-Embedding-8B","input":["hello siliconflow"],"dimensions":1024}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "Qwen/Qwen3-Embedding-8B", req.Model)
				assert.Equal(t, []string{"hello siliconflow"}, req.Embedding.TextInputs())
			},
		},
		{
			Name:      "siliconflow/decode_request/rerank",
			Protocol:  "siliconflow",
			Endpoint:  "siliconflow.rerank.create",
			Direction: DirDecodeRequest,
			Field:     "model / query / documents / instruction",
			SourceRef: "docs.siliconflow.cn/docs/api/rerank-post",
			WireBody:  `{"model":"Qwen/Qwen3-Reranker-8B","query":"teapot","documents":["ceramic teapot","wooden chair"],"instruction":"find teapots"}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "Qwen/Qwen3-Reranker-8B", req.Model)
				assert.Equal(t, "teapot", req.Rerank.Query.Text())
			},
		},
		{
			Name:      "siliconflow/decode_request/image",
			Protocol:  "siliconflow",
			Endpoint:  "siliconflow.image.generate",
			Direction: DirDecodeRequest,
			Field:     "model / prompt / image_size",
			SourceRef: "docs.siliconflow.cn/docs/api/images-generations-post",
			WireBody:  `{"model":"Kwai-Kolors/Kolors","prompt":"a porcelain teapot","image_size":"1024x1024"}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "Kwai-Kolors/Kolors", req.Model)
				assert.Equal(t, "a porcelain teapot", req.Image.Prompt)
				assert.Equal(t, "1024x1024", req.Image.Size)
			},
		},
		{
			Name:      "openaicompat/decode_request/infiniai_embedding",
			Protocol:  "openaicompat",
			Endpoint:  "infiniai.embedding.create",
			Direction: DirDecodeRequest,
			Field:     "model / input",
			SourceRef: "docs.infini-ai.com/openapi/maas-v1.openapi.yaml",
			WireBody:  `{"model":"bge-m3","input":["hello infini"]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "bge-m3", req.Model)
				assert.Equal(t, []string{"hello infini"}, req.Embedding.TextInputs())
			},
		},
		{
			Name:      "infiniai/decode_request/rerank",
			Protocol:  "infiniai",
			Endpoint:  "infiniai.rerank.create",
			Direction: DirDecodeRequest,
			Field:     "model / query / documents",
			SourceRef: "docs.infini-ai.com/openapi/maas-v1.openapi.yaml",
			WireBody:  `{"model":"bge-reranker-v2-m3","query":"teapot","documents":["ceramic teapot","wooden chair"]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "bge-reranker-v2-m3", req.Model)
				assert.Equal(t, "teapot", req.Rerank.Query.Text())
			},
		},
		{
			Name:      "openaicompat/decode_request/modelscope_embedding",
			Protocol:  "openaicompat",
			Endpoint:  "modelscope.embedding.create",
			Direction: DirDecodeRequest,
			Field:     "model / input",
			SourceRef: "modelscope.cn/docs/model-service/API-Inference/intro",
			WireBody:  `{"model":"Qwen/Qwen3-Embedding-8B","input":["hello modelscope"]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "Qwen/Qwen3-Embedding-8B", req.Model)
				assert.Equal(t, []string{"hello modelscope"}, req.Embedding.TextInputs())
			},
		},
	}
}
