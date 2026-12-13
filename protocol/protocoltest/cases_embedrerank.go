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

func intPtr(n int) *int { return &n }

func textEmbeddingRequest(model string, inputType canonical.EmbeddingInputType, texts ...string) func() *canonical.Request {
	return func() *canonical.Request {
		return &canonical.Request{Model: model, Embedding: &canonical.EmbeddingRequest{
			Inputs: canonical.TextEmbeddingInputs(texts...), InputType: inputType,
		}}
	}
}

func textRerankRequest(model string, topN *int, returnDocuments bool, docs ...string) func() *canonical.Request {
	return func() *canonical.Request {
		rr := &canonical.RerankRequest{Query: canonical.TextRerankItem("what is rust"), TopN: topN, ReturnDocuments: returnDocuments}
		for _, d := range docs {
			rr.Documents = append(rr.Documents, canonical.TextRerankItem(d))
		}
		return &canonical.Request{Model: model, Rerank: rr}
	}
}

func embedRerankCases() []ConversionCase {
	var out []ConversionCase
	out = append(out, arkCases()...)
	out = append(out, cohereCases()...)
	out = append(out, dashScopeCases()...)
	out = append(out, jinaCases()...)
	out = append(out, teiCases()...)
	out = append(out, voyageCases()...)
	out = append(out, googleDiscoveryEngineCases()...)
	out = append(out, zhipuCases()...)
	out = append(out, qianfanCases()...)
	return out
}

func arkCases() []ConversionCase {
	const p = "ark"
	return []ConversionCase{
		{
			Name: p + "/decode_request/text_embedding", Protocol: p, Endpoint: "ark.embedding.create", Direction: DirDecodeRequest,
			Field: "input / encoding_format", SourceRef: "embedrerank/openai.go(arkDialect)",
			WireBody: `{"model":"doubao-embedding-large-text-250515","input":["a","b"],"encoding_format":"base64","dimensions":1024}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, []string{"a", "b"}, req.Embedding.TextInputs())
				assert.Equal(t, canonical.EmbeddingWireBase64, req.Embedding.WireEncoding)
				assert.Equal(t, 1024, *req.Embedding.Dimensions)
			},
		},
		{
			Name: p + "/decode_request/multimodal_is_one_input", Protocol: p, Endpoint: "ark.embedding.create~multimodal", Direction: DirDecodeRequest,
			Field: "input[] 融合成一个向量", SourceRef: "embedrerank/ark.go",
			WireBody: `{"model":"doubao-embedding-vision-250615","input":[{"type":"text","text":"cat"},{"type":"image_url","image_url":{"url":"https://x/cat.png"}}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.Len(t, req.Embedding.Inputs, 1)
				assert.Equal(t, 1, req.Embedding.Inputs[0].ImageCount())
				assert.Equal(t, "cat", req.Embedding.Inputs[0].Text())
			},
		},
		{
			Name: p + "/decode_response/multimodal_image_tokens", Protocol: p, Endpoint: "ark.embedding.create~multimodal", Direction: DirDecodeResponse,
			Field: "usage.prompt_tokens_details.image_tokens", SourceRef: "spec/supplements/endpoints/ark.yaml x-cchp-usage",
			WireBody: `{"id":"e","object":"list","data":{"object":"embedding","embedding":[0.5,1]},"model":"doubao-embedding-vision-250615","usage":{"prompt_tokens":1300,"total_tokens":1300,"prompt_tokens_details":{"text_tokens":12,"image_tokens":1288}}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, "embedding.create", resp.Resource.OperationID)
				require.Len(t, resp.Embedding.Vectors, 1)
				assert.Equal(t, int64(1300), resp.Usage.InputTokens)
				assert.Equal(t, int64(1288), resp.Usage.ImageInputTokens)
			},
		},
		{
			Name: p + "/decode_response/unbound_rejected", Protocol: p, Direction: DirDecodeResponse,
			Field: "未绑定端点", SourceRef: "embedrerank/format_adapter.go",
			WireBody: `{"data":[]}`, WantErr: true,
		},
	}
}

func cohereCases() []ConversionCase {
	const p = "cohere"
	return []ConversionCase{
		{
			Name: p + "/decode_request/embed_texts_and_types", Protocol: p, Endpoint: "cohere.embedding.create", Direction: DirDecodeRequest,
			Field: "texts / input_type / embedding_types", SourceRef: "embedrerank/cohere.go",
			WireBody: `{"model":"embed-v4.0","texts":["a","b"],"input_type":"search_query","embedding_types":["float","int8"],"output_dimension":512}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "embed-v4.0", req.Model)
				assert.Equal(t, []string{"a", "b"}, req.Embedding.TextInputs())
				assert.Equal(t, canonical.EmbeddingInputQuery, req.Embedding.InputType)
				assert.Equal(t, []canonical.EmbeddingValueType{canonical.EmbeddingValueFloat, canonical.EmbeddingValueInt8}, req.Embedding.ValueTypes)
				assert.Equal(t, 512, *req.Embedding.Dimensions)
			},
		},
		{
			Name: p + "/decode_request/embed_inputs_with_image", Protocol: p, Endpoint: "cohere.embedding.create", Direction: DirDecodeRequest,
			Field: "inputs[].content[] 文本与图片", SourceRef: "embedrerank/cohere.go",
			WireBody: `{"model":"embed-v4.0","input_type":"search_document","inputs":[{"content":[{"type":"text","text":"caption"},{"type":"image_url","image_url":{"url":"data:image/png;base64,aW1n"}}]}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.Len(t, req.Embedding.Inputs, 1)
				assert.Equal(t, 1, req.Embedding.Inputs[0].ImageCount())
				assert.Equal(t, canonical.EmbeddingInputDocument, req.Embedding.InputType)
			},
		},
		{
			Name: p + "/decode_response/embed_by_type", Protocol: p, Endpoint: "cohere.embedding.create", Direction: DirDecodeResponse,
			Field: "embeddings.{float,int8} / meta.billed_units", SourceRef: "spec/vendor/cohere/import.yaml x-cchp-usage",
			WireBody: `{"id":"e","embeddings":{"float":[[0.5,1]],"int8":[[3,-4]]},"response_type":"embeddings_by_type","meta":{"billed_units":{"input_tokens":10,"images":1,"image_tokens":1000}}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				require.Len(t, resp.Embedding.Vectors, 1)
				assert.Equal(t, []float32{0.5, 1}, resp.Embedding.Vectors[0].Float)
				assert.Equal(t, []int8{3, -4}, resp.Embedding.Vectors[0].Int8)
				assert.Equal(t, canonical.Usage{InputTokens: 1010, TotalTokens: 1010, ImageInputTokens: 1000, ImageInputCount: 1}, resp.Usage)
			},
		},
		{
			Name: p + "/encode_request/embed_requires_input_type", Protocol: p, Endpoint: "cohere.embedding.create", Direction: DirEncodeRequest,
			Field: "input_type 缺省写 search_document", SourceRef: "embedrerank/cohere.go",
			NewRequest: textEmbeddingRequest("embed-v4.0", "", "a"),
			CheckJSON: func(t *testing.T, body []byte) {
				WireEqual(t, body, "input_type", "search_document")
				WireEqual(t, body, "texts.0", "a")
			},
		},
		{
			Name: p + "/decode_request/rerank_v2", Protocol: p, Endpoint: "cohere.rerank.create", Direction: DirDecodeRequest,
			Field: "query / documents / top_n / max_tokens_per_doc", SourceRef: "embedrerank/cohere.go",
			WireBody: `{"model":"rerank-v3.5","query":"q","documents":["a","b","c"],"top_n":2,"max_tokens_per_doc":512}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "rerank.create", req.OperationID)
				assert.Equal(t, "q", req.Rerank.Query.Text())
				assert.Equal(t, []string{"a", "b", "c"}, req.Rerank.DocumentTexts())
				assert.Equal(t, 2, *req.Rerank.TopN)
				assert.Equal(t, 512, *req.Rerank.MaxTokensPerDoc)
			},
		},
		{
			Name: p + "/decode_response/rerank_search_units", Protocol: p, Endpoint: "cohere.rerank.create", Direction: DirDecodeResponse,
			Field: "meta.billed_units.search_units", SourceRef: "#1127 Q6",
			WireBody: `{"id":"r","results":[{"index":2,"relevance_score":0.9},{"index":0,"relevance_score":0.2}],"meta":{"billed_units":{"search_units":1},"tokens":{"input_tokens":30}}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				require.Len(t, resp.Rerank.Results, 2)
				assert.Equal(t, 2, resp.Rerank.Results[0].Index)
				assert.Equal(t, int64(1), resp.Usage.RerankSearchUnits)
				assert.Equal(t, int64(30), resp.Usage.InputTokens)
			},
		},
		{
			Name: p + "/decode_response/rerank_relevant_spans", Protocol: p, Endpoint: "cohere.rerank.create", Direction: DirDecodeResponse,
			Field: "results[].relevant_spans", SourceRef: "cohere-openapi.yaml#/components/schemas/RerankRelevantSpanResponse",
			WireBody: `{"id":"r","results":[{"index":1,"relevance_score":0.9,"relevant_spans":[{"start":2,"end":14,"score":0.75}]},{"index":0,"relevance_score":0.2}],"meta":{"billed_units":{"search_units":1}}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				require.Len(t, resp.Rerank.Results, 2)
				assert.Equal(t, []canonical.RerankSpan{{Start: 2, End: 14, Score: 0.75}}, resp.Rerank.Results[0].RelevantSpans)
				assert.Nil(t, resp.Rerank.Results[1].RelevantSpans)
			},
		},
		{
			Name: p + "/request_round_trip/rerank_v1_return_documents", Protocol: p, Endpoint: "cohere.rerank.create~v1", Direction: DirRequestRoundTrip,
			Field: "return_documents", SourceRef: "embedrerank/cohere.go",
			WireBody: `{"model":"rerank-v3.5","query":"q","documents":["a","b"],"top_n":1,"return_documents":true}`,
			CheckJSON: func(t *testing.T, body []byte) {
				WireEqual(t, body, "return_documents", true)
				WireEqual(t, body, "top_n", 1)
			},
		},
	}
}

func dashScopeCases() []ConversionCase {
	const p = "dashscope"
	return []ConversionCase{
		{
			Name: p + "/decode_request/text_embedding", Protocol: p, Endpoint: "dashscope.embedding.create", Direction: DirDecodeRequest,
			Field: "input.texts / parameters.text_type / parameters.output_type", SourceRef: "embedrerank/dashscope.go",
			WireBody: `{"model":"text-embedding-v4","input":{"texts":["a","b"]},"parameters":{"text_type":"query","dimension":512,"output_type":"dense&sparse"}}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, []string{"a", "b"}, req.Embedding.TextInputs())
				assert.Equal(t, canonical.EmbeddingInputQuery, req.Embedding.InputType)
				assert.Equal(t, 512, *req.Embedding.Dimensions)
			},
		},
		{
			Name: p + "/decode_response/sparse_embedding", Protocol: p, Endpoint: "dashscope.embedding.create", Direction: DirDecodeResponse,
			Field: "output.embeddings[].sparse_embedding", SourceRef: "embedrerank/dashscope.go",
			WireBody: `{"output":{"embeddings":[{"text_index":0,"embedding":[0.5],"sparse_embedding":[{"index":3,"value":0.25}]}]},"usage":{"total_tokens":8},"request_id":"q"}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				require.Len(t, resp.Embedding.Vectors, 1)
				require.NotNil(t, resp.Embedding.Vectors[0].Sparse)
				assert.Equal(t, int64(8), resp.Usage.InputTokens)
			},
		},
		{
			Name: p + "/encode_request/rerank_native", Protocol: p, Endpoint: "dashscope.rerank.create", Direction: DirEncodeRequest,
			Field: "input.query / input.documents / parameters.top_n", SourceRef: "embedrerank/dashscope.go",
			NewRequest: textRerankRequest("qwen3-rerank", intPtr(1), false, "a", "b"),
			CheckJSON: func(t *testing.T, body []byte) {
				WireEqual(t, body, "input.query", "what is rust")
				WireEqual(t, body, "input.documents.1", "b")
				WireEqual(t, body, "parameters.top_n", 1)
			},
		},
		{
			Name: p + "/decode_response/compatible_rerank", Protocol: p, Endpoint: "dashscope.rerank.create~compatible", Direction: DirDecodeResponse,
			Field: "results / usage.total_tokens", SourceRef: "spec/supplements/endpoints/dashscope.yaml x-cchp-usage",
			WireBody: `{"object":"list","results":[{"index":1,"relevance_score":0.9}],"model":"qwen3-rerank","usage":{"total_tokens":43},"id":"c"}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				require.Len(t, resp.Rerank.Results, 1)
				assert.Equal(t, int64(43), resp.Usage.InputTokens)
			},
		},
		{
			Name: p + "/decode_response/multimodal_input_type", Protocol: p, Endpoint: "dashscope.embedding.create~multimodal", Direction: DirDecodeResponse,
			Field: "output.embeddings[].type", SourceRef: "https://www.alibabacloud.com/help/en/model-studio/multimodal-embedding-api-reference",
			WireBody: `{"output":{"embeddings":[{"index":0,"embedding":[0.5],"type":"text"},{"index":1,"embedding":[1],"type":"image"}]},"usage":{"input_tokens":3,"image_tokens":5,"total_tokens":8},"request_id":"q"}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				require.Len(t, resp.Embedding.Vectors, 2)
				assert.Equal(t, "text", resp.Embedding.Vectors[0].InputKind)
				assert.Equal(t, "image", resp.Embedding.Vectors[1].InputKind)
			},
		},
	}
}

func jinaCases() []ConversionCase {
	const p = "jina"
	return []ConversionCase{
		{
			Name: p + "/request_round_trip/embedding_task_and_late_chunking", Protocol: p, Endpoint: "jina.embedding.create", Direction: DirRequestRoundTrip,
			Field: "task / late_chunking / image 输入", SourceRef: "embedrerank/openai.go(jinaDialect)",
			WireBody: `{"model":"jina-embeddings-v4","input":["a",{"image":"https://x/1.png"}],"task":"retrieval.query","late_chunking":true}`,
			CheckJSON: func(t *testing.T, body []byte) {
				WireEqual(t, body, "task", "retrieval.query")
				WireEqual(t, body, "late_chunking", true)
				WireEqual(t, body, "input.1.image", "https://x/1.png")
			},
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, canonical.EmbeddingInputQuery, req.Embedding.InputType)
				assert.Equal(t, 1, req.Embedding.Inputs[1].ImageCount())
			},
		},
		{
			Name: p + "/decode_response/rerank", Protocol: p, Endpoint: "jina.rerank.create", Direction: DirDecodeResponse,
			Field: "results[].relevance_score / usage.total_tokens", SourceRef: "spec/vendor/jina/import.yaml x-cchp-usage",
			WireBody: `{"model":"jina-reranker-v3","results":[{"index":1,"relevance_score":0.8,"document":{"text":"b"}}],"usage":{"total_tokens":40}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				require.Len(t, resp.Rerank.Results, 1)
				assert.Equal(t, "b", resp.Rerank.Results[0].Document.Text())
				assert.Equal(t, int64(40), resp.Usage.InputTokens)
			},
		},
		{
			Name: p + "/decode_response/multivector_tokenized_input", Protocol: p, Endpoint: "jina.embedding.create", Direction: DirDecodeResponse,
			Field: "data[].tokenized_input", SourceRef: "https://api.jina.ai/openapi.json#/components/schemas/MultiEmbeddingData",
			WireBody: `{"object":"list","data":[{"object":"embeddings","index":0,"embeddings":[[0.5,0.25],[1,0]],"tokenized_input":["tea","pot"]}],"model":"jina-embeddings-v4","usage":{"total_tokens":2,"prompt_tokens":2}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				require.Len(t, resp.Embedding.Vectors, 1)
				assert.Len(t, resp.Embedding.Vectors[0].Multi, 2)
				assert.Equal(t, []string{"tea", "pot"}, resp.Embedding.Vectors[0].TokenizedInput)
			},
		},
		{
			Name: p + "/decode_response/sparse_token_weights", Protocol: p, Endpoint: "jina.embedding.create", Direction: DirDecodeResponse,
			Field: "data[].embedding 词到权重的对象", SourceRef: "embedrerank/openai.go(jinaDialect)",
			WireBody: `{"object":"list","data":[{"object":"embedding","index":0,"embedding":{"teapot":0.5,"lamp":0.25}}],"model":"jina-embeddings-v5-sparse","usage":{"total_tokens":2,"prompt_tokens":2}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				require.Len(t, resp.Embedding.Vectors, 1)
				sparse := resp.Embedding.Vectors[0].Sparse
				require.NotNil(t, sparse)
				assert.Empty(t, sparse.Indices)
				assert.Equal(t, []string{"teapot", "lamp"}, sparse.Tokens)
				assert.Equal(t, []float32{0.5, 0.25}, sparse.Values)
			},
		},
	}
}

func teiCases() []ConversionCase {
	const p = "tei"
	return []ConversionCase{
		{
			Name: p + "/decode_request/rerank_texts", Protocol: p, Endpoint: "tei.rerank.create", Direction: DirDecodeRequest,
			Field: "query / texts / return_text / truncate", SourceRef: "embedrerank/tei.go",
			WireBody: `{"query":"q","texts":["a","b"],"return_text":true,"truncate":true}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "", req.Model)
				assert.Equal(t, []string{"a", "b"}, req.Rerank.DocumentTexts())
				assert.True(t, req.Rerank.ReturnDocuments)
				assert.True(t, *req.Rerank.Truncate)
			},
		},
		{
			Name: p + "/decode_response/bare_array_sorted", Protocol: p, Endpoint: "tei.rerank.create", Direction: DirDecodeResponse,
			Field: "[{index, score}] 没有用量", SourceRef: "embedrerank/tei.go",
			WireBody: `[{"index":0,"score":0.1},{"index":1,"score":0.9}]`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				require.Len(t, resp.Rerank.Results, 2)
				assert.Equal(t, 1, resp.Rerank.Results[0].Index)
				assert.True(t, resp.Usage.IsZero())
			},
		},
		{
			Name: p + "/encode_request/top_n_is_applied_by_gateway", Protocol: p, Endpoint: "tei.rerank.create", Direction: DirEncodeRequest,
			Field: "top_n", SourceRef: "embedrerank/tei.go",
			NewRequest: textRerankRequest("", intPtr(1), false, "a", "b"),
			CheckJSON: func(t *testing.T, body []byte) {
				WireAbsent(t, body, "top_n")
				WireEqual(t, body, "texts.0", "a")
			},
		},
	}
}

func voyageCases() []ConversionCase {
	const p = "voyage"
	return []ConversionCase{
		{
			Name: p + "/decode_request/embedding_dtype", Protocol: p, Endpoint: "voyage.embedding.create", Direction: DirDecodeRequest,
			Field: "input_type / output_dtype / output_dimension", SourceRef: "embedrerank/openai.go(voyageDialect)",
			WireBody: `{"model":"voyage-4","input":["a"],"input_type":"document","output_dtype":"int8","output_dimension":256}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, canonical.EmbeddingInputDocument, req.Embedding.InputType)
				assert.Equal(t, []canonical.EmbeddingValueType{canonical.EmbeddingValueInt8}, req.Embedding.ValueTypes)
				assert.Equal(t, 256, *req.Embedding.Dimensions)
			},
		},
		{
			Name: p + "/decode_response/multimodal_pixels", Protocol: p, Endpoint: "voyage.embedding.create~multimodal", Direction: DirDecodeResponse,
			Field: "usage.text_tokens / image_pixels / video_pixels", SourceRef: "spec/supplements/endpoints/voyage.yaml x-cchp-usage",
			WireBody: `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[1]}],"model":"voyage-multimodal-3.5","usage":{"text_tokens":5,"image_pixels":2000000,"video_pixels":0,"total_tokens":3000}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, int64(5), resp.Usage.InputTokens)
				assert.Equal(t, int64(2000000), resp.Usage.ImageInputPixels)
			},
		},
		{
			Name: p + "/decode_request/contextualized_chunk_groups", Protocol: p, Endpoint: "voyage.embedding.create~contextualized", Direction: DirDecodeRequest,
			Field: "inputs(每个内层列表是一个文档的分块)", SourceRef: "https://docs.voyageai.com/reference/contextualized-embeddings-api",
			WireBody: `{"inputs":[["a ceramic teapot","a brass lamp"],["a paper book"]],"model":"voyage-context-3","input_type":"document","output_dimension":512}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, []string{"a ceramic teapot", "a brass lamp", "a paper book"}, req.Embedding.TextInputs())
				assert.Equal(t, []int{2, 1}, req.Embedding.ChunkGroups)
				assert.True(t, req.Embedding.ContextualChunks())
				assert.Equal(t, canonical.EmbeddingInputDocument, req.Embedding.InputType)
				assert.Equal(t, 512, *req.Embedding.Dimensions)
			},
		},
		{
			Name: p + "/decode_request/contextualized_single_chunk_lists", Protocol: p, Endpoint: "voyage.embedding.create~contextualized", Direction: DirDecodeRequest,
			Field: "inputs(每个内层列表一个元素时与普通嵌入等价)", SourceRef: "https://docs.voyageai.com/reference/contextualized-embeddings-api",
			WireBody: `{"inputs":[["a ceramic teapot"],["a brass lamp"]],"model":"voyage-context-3","input_type":"query"}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, []string{"a ceramic teapot", "a brass lamp"}, req.Embedding.TextInputs())
				assert.Equal(t, []int{1, 1}, req.Embedding.ChunkGroups)
				assert.False(t, req.Embedding.ContextualChunks())
			},
		},
		{
			Name: p + "/decode_response/contextualized_nested_vectors", Protocol: p, Endpoint: "voyage.embedding.create~contextualized", Direction: DirDecodeResponse,
			Field: "data[].data[].embedding", SourceRef: "https://docs.voyageai.com/reference/contextualized-embeddings-api",
			WireBody: `{"object":"list","data":[{"object":"list","index":0,"data":[{"object":"embedding","index":0,"embedding":[1,0]},{"object":"embedding","index":1,"embedding":[0,1]}]},{"object":"list","index":1,"data":[{"object":"embedding","index":0,"embedding":[0.5,0.5]}]}],"model":"voyage-context-3","usage":{"total_tokens":24}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Equal(t, []int{2, 1}, resp.Embedding.ChunkGroups)
				assert.Len(t, resp.Embedding.Vectors, 3)
				assert.Equal(t, []float32{0.5, 0.5}, resp.Embedding.Vectors[2].Float)
				assert.Equal(t, int64(24), resp.Usage.InputTokens)
			},
		},
		{
			Name: p + "/encode_request/rerank_top_k", Protocol: p, Endpoint: "voyage.rerank.create", Direction: DirEncodeRequest,
			Field: "top_k", SourceRef: "embedrerank/voyage.go",
			NewRequest: textRerankRequest("rerank-2.5", intPtr(3), true, "a", "b", "c", "d"),
			CheckJSON: func(t *testing.T, body []byte) {
				WireEqual(t, body, "top_k", 3)
				WireEqual(t, body, "return_documents", true)
			},
		},
	}
}

func googleDiscoveryEngineCases() []ConversionCase {
	const p = "google_discovery_engine"
	const ep = "google.rerank.create~discovery_engine"
	return []ConversionCase{
		{
			Name: p + "/decode_request/rank", Protocol: p, Endpoint: ep, Direction: DirDecodeRequest,
			Field: "query, records[], topN, ignoreRecordDetailsInResponse", SourceRef: "https://cloud.google.com/generative-ai-app-builder/docs/ranking",
			WireBody: `{"model":"semantic-ranker-default@latest","query":"what is rust","records":[{"id":"0","content":"systems language"},{"id":"1","title":"Rust fungus","content":"plant pathogen"}],"topN":2,"ignoreRecordDetailsInResponse":false}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "what is rust", req.Rerank.Query.Text())
				assert.Len(t, req.Rerank.Documents, 2)
				assert.Equal(t, 2, *req.Rerank.TopN)
				assert.True(t, req.Rerank.ReturnDocuments)
			},
		},
		{
			Name: p + "/encode_request/rank", Protocol: p, Endpoint: ep, Direction: DirEncodeRequest,
			Field: "records[], topN, ignoreRecordDetailsInResponse", SourceRef: "embedrerank/google_rank.go",
			NewRequest: textRerankRequest("semantic-ranker-default@latest", intPtr(2), false, "doc a", "doc b"),
			CheckJSON: func(t *testing.T, body []byte) {
				WireEqual(t, body, "query", "what is rust")
				WireEqual(t, body, "records.0.id", "0")
				WireEqual(t, body, "records.0.content", "doc a")
				WireEqual(t, body, "topN", 2)
				WireEqual(t, body, "ignoreRecordDetailsInResponse", true)
			},
		},
		{
			Name: p + "/decode_response/rank", Protocol: p, Endpoint: ep, Direction: DirDecodeResponse,
			Field: "records[]{id, score, content}", SourceRef: "https://cloud.google.com/generative-ai-app-builder/docs/ranking",
			WireBody: `{"records":[{"id":"1","score":0.95,"content":"doc b"},{"id":"0","score":0.31,"content":"doc a"}]}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				assert.Len(t, resp.Rerank.Results, 2)
				assert.Equal(t, 1, resp.Rerank.Results[0].Index)
				assert.InDelta(t, 0.95, resp.Rerank.Results[0].Score, 1e-6)
			},
		},
	}
}

func zhipuCases() []ConversionCase {
	const p = "zhipu"
	return []ConversionCase{
		{
			Name: p + "/decode_request/rerank_documents", Protocol: p, Endpoint: "zhipu.rerank.create", Direction: DirDecodeRequest,
			Field: "query / documents / top_n / return_documents", SourceRef: "embedrerank/zhipu.go",
			WireBody: `{"model":"rerank","query":"q","documents":["a","b"],"top_n":1,"return_documents":true}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "rerank", req.Model)
				assert.Equal(t, []string{"a", "b"}, req.Rerank.DocumentTexts())
				assert.Equal(t, 1, *req.Rerank.TopN)
				assert.True(t, req.Rerank.ReturnDocuments)
			},
		},
		{
			Name: p + "/decode_response/string_document_sorted", Protocol: p, Endpoint: "zhipu.rerank.create", Direction: DirDecodeResponse,
			Field: "results[{index, relevance_score, document}] 与 usage.prompt_tokens", SourceRef: "embedrerank/zhipu.go",
			WireBody: `{"id":"task-1","results":[{"index":0,"relevance_score":0.2,"document":"a"},{"index":1,"relevance_score":0.9,"document":"b"}],"usage":{"prompt_tokens":9,"total_tokens":9}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				require.Len(t, resp.Rerank.Results, 2)
				assert.Equal(t, 1, resp.Rerank.Results[0].Index)
				assert.Equal(t, "b", resp.Rerank.Results[0].Document.Text())
				assert.Equal(t, int64(9), resp.Usage.InputTokens)
			},
		},
		{
			Name: p + "/encode_request/rerank_texts", Protocol: p, Endpoint: "zhipu.rerank.create", Direction: DirEncodeRequest,
			Field: "documents / top_n / return_documents", SourceRef: "embedrerank/zhipu.go",
			NewRequest: textRerankRequest("rerank", intPtr(1), true, "a", "b"),
			CheckJSON: func(t *testing.T, body []byte) {
				WireEqual(t, body, "model", "rerank")
				WireEqual(t, body, "documents.0", "a")
				WireEqual(t, body, "top_n", 1)
				WireEqual(t, body, "return_documents", true)
			},
		},
	}
}

func qianfanCases() []ConversionCase {
	const p = "qianfan"
	return []ConversionCase{
		{
			Name: p + "/decode_request/rerank_documents", Protocol: p, Endpoint: "qianfan.rerank.create", Direction: DirDecodeRequest,
			Field: "query / documents / top_n", SourceRef: "embedrerank/qianfan.go",
			WireBody: `{"model":"bce-reranker-base","query":"q","documents":["a","b"],"top_n":1}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "bce-reranker-base", req.Model)
				assert.Equal(t, []string{"a", "b"}, req.Rerank.DocumentTexts())
				assert.Equal(t, 1, *req.Rerank.TopN)
				assert.True(t, req.Rerank.ReturnDocuments)
			},
		},
		{
			Name: p + "/decode_response/reranker_list_sorted", Protocol: p, Endpoint: "qianfan.rerank.create", Direction: DirDecodeResponse,
			Field: "results[{index, relevance_score, document}] 与 object=reranker_list", SourceRef: "embedrerank/qianfan.go",
			WireBody: `{"id":"as-rr-1","object":"reranker_list","results":[{"index":0,"relevance_score":0.1,"document":"a"},{"index":1,"relevance_score":0.95,"document":"b"}],"usage":{"prompt_tokens":8,"total_tokens":8}}`,
			CheckResponse: func(t *testing.T, resp *canonical.Response) {
				require.Len(t, resp.Rerank.Results, 2)
				assert.Equal(t, 1, resp.Rerank.Results[0].Index)
				assert.Equal(t, "b", resp.Rerank.Results[0].Document.Text())
				assert.Equal(t, int64(8), resp.Usage.InputTokens)
			},
		},
		{
			Name: p + "/encode_request/rerank_texts", Protocol: p, Endpoint: "qianfan.rerank.create", Direction: DirEncodeRequest,
			Field: "documents / top_n(无 return_documents)", SourceRef: "embedrerank/qianfan.go",
			NewRequest: textRerankRequest("bce-reranker-base", intPtr(1), true, "a", "b"),
			CheckJSON: func(t *testing.T, body []byte) {
				WireEqual(t, body, "model", "bce-reranker-base")
				WireEqual(t, body, "documents.0", "a")
				WireEqual(t, body, "top_n", 1)
				WireAbsent(t, body, "return_documents")
			},
		},
	}
}

func embedRerankCrossCases() []ConversionCase {
	geminiBatch := http.Header{}
	geminiBatch.Set("X-Gateway-Request-Path", "/v1beta/models/gemini-embedding-001:batchEmbedContents")
	return []ConversionCase{
		{
			Name: "cross/embedding/openai_to_cohere", Protocol: "openaicompat", Endpoint: "openai.embedding.create",
			TargetProtocol: "cohere", TargetEndpoint: "cohere.embedding.create", Direction: DirCrossRequest,
			Field: "input → texts,input_type 缺省", SourceRef: "embedrerank/cohere.go",
			WireBody: `{"model":"embed-v4.0","input":["a","b"],"dimensions":256}`,
			CheckJSON: func(t *testing.T, body []byte) {
				WireEqual(t, body, "texts.1", "b")
				WireEqual(t, body, "input_type", "search_document")
				WireEqual(t, body, "output_dimension", 256)
			},
		},
		{
			Name: "cross/embedding/gemini_batch_to_voyage", Protocol: "gemini", Endpoint: "google.embedding.batch_create",
			TargetProtocol: "voyage", TargetEndpoint: "voyage.embedding.create", Direction: DirCrossRequest,
			Field: "requests[] → input,taskType → input_type", SourceRef: "embedrerank/gemini.go",
			WireBody:    `{"requests":[{"model":"models/gemini-embedding-001","content":{"parts":[{"text":"a"}]},"embedContentConfig":{"taskType":"RETRIEVAL_QUERY"}}]}`,
			WireHeaders: geminiBatch,
			CheckJSON: func(t *testing.T, body []byte) {
				WireEqual(t, body, "input", "a")
				WireEqual(t, body, "input_type", "query")
			},
		},
		{
			Name: "cross/rerank/cohere_to_tei", Protocol: "cohere", Endpoint: "cohere.rerank.create~v1",
			TargetProtocol: "tei", TargetEndpoint: "tei.rerank.create", Direction: DirCrossRequest,
			Field: "documents → texts", SourceRef: "embedrerank/tei.go",
			WireBody: `{"model":"bge-reranker-v2-m3","query":"q","documents":["a","b"],"top_n":1}`,
			CheckJSON: func(t *testing.T, body []byte) {
				WireEqual(t, body, "query", "q")
				WireEqual(t, body, "texts.1", "b")
			},
		},
		{
			Name: "cross/rerank/cohere_to_dashscope", Protocol: "cohere", Endpoint: "cohere.rerank.create",
			TargetProtocol: "dashscope", TargetEndpoint: "dashscope.rerank.create", Direction: DirCrossRequest,
			Field: "top_n → parameters.top_n", SourceRef: "embedrerank/dashscope.go",
			WireBody: `{"model":"qwen3-rerank","query":"q","documents":["a","b"],"top_n":1}`,
			CheckJSON: func(t *testing.T, body []byte) {
				WireEqual(t, body, "input.documents.0", "a")
				WireEqual(t, body, "parameters.top_n", 1)
			},
		},
	}
}
