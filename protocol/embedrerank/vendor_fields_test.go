// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func encodeFor(t *testing.T, key, model string, req *canonical.Request) ([]byte, error) {
	t.Helper()
	req.Model = model
	return mustEndpoint(t, key).EncodeRequest(req)
}

func mustEncodeFor(t *testing.T, key, model string, req *canonical.Request) []byte {
	t.Helper()
	body, err := encodeFor(t, key, model, req)
	if err != nil {
		t.Fatalf("encode %s: %v", key, err)
	}
	return body
}

func textEmbeddingRequest(inputType canonical.EmbeddingInputType, texts ...string) *canonical.Request {
	return &canonical.Request{Embedding: &canonical.EmbeddingRequest{Inputs: canonical.TextEmbeddingInputs(texts...), InputType: inputType}}
}

func TestArkMultimodalDocumentedFields(t *testing.T) {
	const key = "ark.embedding.create~multimodal"
	const model = "doubao-embedding-vision"

	req := decodeReq(t, "openai.embedding.create", `{"model":"sample","input":"a ceramic teapot","dimensions":768}`)
	body := mustEncodeFor(t, key, model, req)
	if got := gjson.GetBytes(body, "dimensions").Int(); got != 1024 {
		t.Fatalf("dimensions = %d, want the nearest documented value 1024: %s", got, body)
	}
	if !hasAudit(req, auditTransformed, "$.dimensions") {
		t.Fatal("a replaced dimension must be audited as transformed")
	}

	req = decodeReq(t, key, `{"model":"doubao-embedding-vision","input":[{"type":"text","text":"a brass lamp"}],"multi_embedding":{}}`)
	body = mustEncodeFor(t, key, model, req)
	if gjson.GetBytes(body, "multi_embedding").Exists() {
		t.Fatalf("an empty multi_embedding object must not be sent: %s", body)
	}

	req = decodeReq(t, key, `{"model":"doubao-embedding-vision","input":[{"type":"image_url","image_url":{"url":"https://example.com/lamp.png"}}],"sparse_embedding":{"type":"enabled"}}`)
	if _, err := encodeFor(t, key, model, req); !refusedWithFailover(err) {
		t.Fatalf("sparse embeddings of an image input must be refused with failover, got %v", err)
	}

	req = decodeReq(t, key, `{"model":"doubao-embedding-vision","input":[{"type":"video_url","video_url":{"url":"https://example.com/book.mp4","fps":0.5}}],"instructions":"Describe the book"}`)
	body = mustEncodeFor(t, key, model, req)
	if gjson.GetBytes(body, "input.0.video_url.fps").Float() != 0.5 || gjson.GetBytes(body, "instructions").Str != "Describe the book" {
		t.Fatalf("video frame options and instructions must reach the upstream: %s", body)
	}
	if gjson.GetBytes(body, "video_url").Exists() {
		t.Fatalf("frame options belong inside the video item: %s", body)
	}

	ep := mustEndpoint(t, key)
	resp, err := ep.DecodeResponse([]byte(`{"id":"e","created":1760000000,"object":"list","data":{"object":"embedding","embedding":[0.5],"sparse_embedding":[{"index":3,"value":0.25}],"multi_embedding":[[0.5,1]]},"model":"doubao-embedding-vision","usage":{"prompt_tokens":2,"total_tokens":2}}`))
	if err != nil {
		t.Fatal(err)
	}
	vector := resp.Embedding.Vectors[0]
	if vector.Sparse == nil || len(vector.Sparse.Indices) != 1 || vector.Sparse.Indices[0] != 3 || len(vector.Multi) != 1 {
		t.Fatalf("vector = %+v", vector)
	}
	back, err := ep.EncodeResponse(resp)
	if err != nil {
		t.Fatal(err)
	}
	if gjson.GetBytes(back, "data.sparse_embedding.0.index").Int() != 3 || gjson.GetBytes(back, "data.multi_embedding.0.1").Float() != 1 {
		t.Fatalf("re-encoded response lost the sparse or multi vector: %s", back)
	}

	if _, err := mustEndpoint(t, "openai.embedding.create").EncodeResponse(resp); err == nil {
		t.Fatal("a sparse and multi-vector result must not be written as a plain OpenAI embedding")
	}
}

func TestJinaEmbeddingDocumentedShapes(t *testing.T) {
	const key = "jina.embedding.create"
	for model, want := range map[string]string{"jina-embeddings-v3": "separation", "jina-embeddings-v5-text-small": "clustering"} {
		body := mustEncodeFor(t, key, model, textEmbeddingRequest(canonical.EmbeddingInputClustering, "a ceramic teapot"))
		if got := gjson.GetBytes(body, "task").Str; got != want {
			t.Fatalf("%s clustering task = %q, want %q: %s", model, got, want, body)
		}
	}
	body := mustEncodeFor(t, key, "jina-colbert-v2", textEmbeddingRequest(canonical.EmbeddingInputQuery, "a ceramic teapot"))
	if gjson.GetBytes(body, "input_type").Str != "query" || gjson.GetBytes(body, "task").Exists() {
		t.Fatalf("ColBERT takes the role in input_type: %s", body)
	}

	req := decodeReq(t, key, `{"model":"jina-code-embeddings-1.5b","input":"a brass lamp","task":"nl2code.query"}`)
	if req.Embedding.InputType != canonical.EmbeddingInputCodeQuery {
		t.Fatalf("nl2code.query input type = %q", req.Embedding.InputType)
	}
	req = decodeReq(t, key, `{"model":"jina-clip-v2","input":{"image":"https://example.com/teapot.png"}}`)
	if len(req.Embedding.Inputs) != 1 || req.Embedding.Inputs[0].Parts[0].Type != canonical.ContentTypeImage {
		t.Fatalf("single object input = %+v", req.Embedding.Inputs)
	}
	req = decodeReq(t, key, `{"model":"jina-embeddings-v5-omni-small","input":[{"content":[{"text":"a paper book"},{"image":"https://example.com/book.png"}]}]}`)
	if len(req.Embedding.Inputs) != 1 || len(req.Embedding.Inputs[0].Parts) != 2 {
		t.Fatalf("content group = %+v", req.Embedding.Inputs)
	}
	body = mustEncodeFor(t, key, "jina-embeddings-v5-omni-small", req)
	if len(gjson.GetBytes(body, "input.0.content").Array()) != 2 {
		t.Fatalf("a fused input is a content group for v5: %s", body)
	}
	if _, err := encodeFor(t, key, "jina-embeddings-v4", req); !refusedWithFailover(err) {
		t.Fatalf("only v5 takes content groups, got %v", err)
	}

	ep := mustEndpoint(t, key)
	resp, err := ep.DecodeResponse([]byte(`{"object":"list","data":[{"object":"embedding","index":0,"embedding":{"teapot":0.5,"lamp":0.25}}],"model":"jina-embeddings-v5-sparse","usage":{"total_tokens":2,"prompt_tokens":2}}`))
	if err != nil {
		t.Fatal(err)
	}
	sparse := resp.Embedding.Vectors[0].Sparse
	if sparse == nil || len(sparse.Tokens) != 2 || len(sparse.Values) != 2 {
		t.Fatalf("sparse = %+v", sparse)
	}
	back, err := ep.EncodeResponse(resp)
	if err != nil || gjson.GetBytes(back, "data.0.embedding.teapot").Float() != 0.5 {
		t.Fatalf("token weights must round-trip: %s %v", back, err)
	}
	if _, err := mustEndpoint(t, "openai.embedding.create").EncodeResponse(resp); err == nil {
		t.Fatal("token weights must not be written as a dense OpenAI embedding")
	}
}

func TestMistralEmbeddingMetadata(t *testing.T) {
	req := decodeReq(t, "mistral.embedding.create", `{"model":"mistral-embed","input":["a ceramic teapot"],"metadata":{"shelf":"lamps"}}`)
	if len(req.UnknownFields) != 0 {
		t.Fatalf("metadata is a documented field, got unknown fields %+v", req.UnknownFields)
	}
	body := mustEncodeFor(t, "mistral.embedding.create", "mistral-embed", req)
	if gjson.GetBytes(body, "metadata.shelf").Str != "lamps" {
		t.Fatalf("metadata must reach a Mistral upstream: %s", body)
	}
	body = mustEncodeFor(t, "openai.embedding.create", "text-embedding-3-small", req)
	if gjson.GetBytes(body, "metadata").Exists() || !hasAudit(req, auditLossy, "$.metadata") {
		t.Fatalf("metadata has no OpenAI counterpart: %s", body)
	}
}

func TestDashScopeEmbeddingDocumentedShapes(t *testing.T) {
	const multimodal = "dashscope.embedding.create~multimodal"
	req := decodeReq(t, multimodal, `{"model":"qwen3-vl-embedding","input":{"contents":["a ceramic teapot",{"image":"https://example.com/lamp.png"}]},"parameters":{"res_level":2}}`)
	if len(req.Embedding.Inputs) != 2 || req.Embedding.Inputs[0].Text() != "a ceramic teapot" {
		t.Fatalf("string content item = %+v", req.Embedding.Inputs)
	}
	body := mustEncodeFor(t, multimodal, "qwen3-vl-embedding", req)
	if gjson.GetBytes(body, "parameters.res_level").Int() != 2 {
		t.Fatalf("res_level must reach the upstream: %s", body)
	}

	req = decodeReq(t, multimodal, `{"model":"qwen3-vl-embedding","input":{"contents":[{"text":"a paper book"},{"image":"https://example.com/book.png"}]},"parameters":{"enable_fusion":true}}`)
	if len(req.Embedding.Inputs) != 1 || len(req.Embedding.Inputs[0].Parts) != 2 {
		t.Fatalf("a fused request is one input with two parts, got %+v", req.Embedding.Inputs)
	}
	body = mustEncodeFor(t, multimodal, "qwen3-vl-embedding", req)
	if len(gjson.GetBytes(body, "input.contents").Array()) != 2 || !gjson.GetBytes(body, "parameters.enable_fusion").Bool() {
		t.Fatalf("a fused input is written with enable_fusion: %s", body)
	}

	text := mustEndpoint(t, "dashscope.embedding.create")
	if got := text.MaxInputsPerCall("qwen3.7-text-embedding"); got != 20 {
		t.Fatalf("qwen3.7-text-embedding limit = %d", got)
	}
	if got := text.MaxInputsPerCall("text-embedding-v4"); got != 10 {
		t.Fatalf("text-embedding-v4 limit = %d", got)
	}
	resp, err := text.DecodeResponse([]byte(`{"output":{"embeddings":[{"text_index":0,"embedding":[0.5],"sparse_embedding":[{"index":3,"value":0.25,"token":"lamp"}]}]},"usage":{"total_tokens":2},"request_id":"q"}`))
	if err != nil {
		t.Fatal(err)
	}
	back, err := text.EncodeResponse(resp)
	if err != nil || gjson.GetBytes(back, "output.embeddings.0.sparse_embedding.0.token").Str != "lamp" {
		t.Fatalf("the sparse token must round-trip: %s %v", back, err)
	}
}

func TestGeminiEmbeddingTwoTaskOnMultimodalInput(t *testing.T) {
	req := &canonical.Request{Embedding: &canonical.EmbeddingRequest{
		Inputs:    []canonical.EmbeddingInput{{Parts: []canonical.ContentBlock{imagePart("data:image/png;base64,aGk=")}}},
		InputType: canonical.EmbeddingInputQuery,
	}}
	body := mustEncodeFor(t, "google.embedding.create", "gemini-embedding-2", req)
	parts := gjson.GetBytes(body, "content.parts").Array()
	if len(parts) != 1 || parts[0].Get("text").Exists() {
		t.Fatalf("no task prefix part on a multimodal input: %s", body)
	}
	if strings.Contains(string(body), "taskType") || !hasAudit(req, auditLossy, "$.task_type") {
		t.Fatalf("the task has no place on a multimodal gemini-embedding-2 input: %s", body)
	}
	textOnly := textEmbeddingRequest(canonical.EmbeddingInputQuery, "a ceramic teapot")
	body = mustEncodeFor(t, "google.embedding.create", "gemini-embedding-2", textOnly)
	if got := gjson.GetBytes(body, "content.parts.0.text").Str; got != "task: search result | query: a ceramic teapot" {
		t.Fatalf("text-only prefix = %q", got)
	}
}

func TestJinaRerankDocumentedShapes(t *testing.T) {
	const key = "jina.rerank.create"
	req := decodeReq(t, "cohere.rerank.create", `{"model":"sample","query":"a ceramic teapot","documents":["a brass lamp","a paper book"],"max_tokens_per_doc":99999}`)
	body := mustEncodeFor(t, key, "jina-reranker-v3", req)
	if got := gjson.GetBytes(body, "max_doc_length").Int(); got != 8192 || !hasAudit(req, auditTransformed, "$.max_doc_length") {
		t.Fatalf("max_doc_length = %d, want the documented maximum 8192 with an audit: %s", got, body)
	}
	req = decodeReq(t, "cohere.rerank.create", `{"model":"sample","query":"a ceramic teapot","documents":["a brass lamp"],"max_tokens_per_doc":512}`)
	body = mustEncodeFor(t, key, "jina-reranker-v2-base-multilingual", req)
	if gjson.GetBytes(body, "max_doc_length").Exists() || !hasAudit(req, auditLossy, "$.max_tokens_per_doc") {
		t.Fatalf("only the v3 models take max_doc_length: %s", body)
	}

	req = decodeReq(t, key, `{"model":"jina-reranker-m0","query":{"image":"https://example.com/teapot.png"},"documents":["a brass lamp"]}`)
	body = mustEncodeFor(t, key, "jina-reranker-m0", req)
	if gjson.GetBytes(body, "query.image").Str != "https://example.com/teapot.png" {
		t.Fatalf("an image query reaches jina-reranker-m0 as {image}: %s", body)
	}
	if _, err := encodeFor(t, key, "jina-reranker-v2-base-multilingual", req); !refusedWithFailover(err) {
		t.Fatalf("a text-only reranker must refuse an image query with failover, got %v", err)
	}
}

func TestVoyageRerankInstructionAndDocumentLimit(t *testing.T) {
	const key = "voyage.rerank.create"
	const native = `{"model":"qwen3-rerank","input":{"query":"a ceramic teapot","documents":["a brass lamp"]},"parameters":{"instruct":"Rank by material"}}`
	req := decodeReq(t, "dashscope.rerank.create", native)
	body := mustEncodeFor(t, key, "rerank-2.5", req)
	if gjson.GetBytes(body, "instruction").Exists() || gjson.GetBytes(body, "query").Str != "Rank by material\na ceramic teapot" {
		t.Fatalf("the instruction goes into the query of rerank-2.5: %s", body)
	}
	req = decodeReq(t, "dashscope.rerank.create", native)
	body = mustEncodeFor(t, key, "rerank-2", req)
	if gjson.GetBytes(body, "instruction").Exists() || gjson.GetBytes(body, "query").Str != "a ceramic teapot" || !hasAudit(req, auditLossy, "$.instruct") {
		t.Fatalf("rerank-2 takes no instruction: %s", body)
	}

	docs := make([]canonical.RerankItem, voyageRerankMaxDocuments+1)
	for i := range docs {
		docs[i] = canonical.TextRerankItem("a brass lamp")
	}
	over := &canonical.Request{Rerank: &canonical.RerankRequest{Query: canonical.TextRerankItem("a ceramic teapot"), Documents: docs}}
	if _, err := encodeFor(t, key, "rerank-2.5", over); !refusedWithFailover(err) {
		t.Fatalf("1001 documents must be refused with failover, got %v", err)
	}
}

func TestDashScopeRerankDocumentedShapes(t *testing.T) {
	const native = "dashscope.rerank.create"
	req := decodeReq(t, native, `{"model":"qwen3-vl-rerank","input":{"query":"a ceramic teapot","documents":[{"video":"https://example.com/book.mp4"},"a brass lamp"]},"parameters":{"fps":0.5}}`)
	body := mustEncodeFor(t, native, "qwen3-vl-rerank", req)
	if gjson.GetBytes(body, "input.documents.0.video").Str != "https://example.com/book.mp4" || gjson.GetBytes(body, "parameters.fps").Float() != 0.5 {
		t.Fatalf("video documents and fps reach qwen3-vl-rerank: %s", body)
	}
	if _, err := encodeFor(t, native, "qwen3-rerank", req); !refusedWithFailover(err) {
		t.Fatalf("a text-only model must refuse a video document with failover, got %v", err)
	}
	if _, err := encodeFor(t, "dashscope.rerank.create~compatible", "qwen3-rerank", req); !refusedWithFailover(err) {
		t.Fatalf("the compatible endpoint must refuse a video document with failover, got %v", err)
	}

	docs := make([]canonical.RerankItem, dashScopeRerankMaxDocuments+1)
	for i := range docs {
		docs[i] = canonical.TextRerankItem("a paper book")
	}
	over := &canonical.Request{Rerank: &canonical.RerankRequest{Query: canonical.TextRerankItem("a ceramic teapot"), Documents: docs}}
	if _, err := encodeFor(t, native, "qwen3-rerank", over); !refusedWithFailover(err) {
		t.Fatalf("501 documents must be refused with failover, got %v", err)
	}
}

func TestCohereRerankRelevantSpans(t *testing.T) {
	const body = `{"model":"rerank-v4.0-pro","query":"a ceramic teapot","documents":["a brass lamp"],"relevant_spans":{"mode":"enabled","max_spans":3}}`
	req := decodeReq(t, "cohere.rerank.create", body)
	if len(req.UnknownFields) != 0 {
		t.Fatalf("relevant_spans is a documented field, got unknown fields %+v", req.UnknownFields)
	}
	out := mustEncodeFor(t, "cohere.rerank.create", "rerank-v4.0-pro", req)
	if gjson.GetBytes(out, "relevant_spans.max_spans").Int() != 3 {
		t.Fatalf("relevant_spans must reach a Cohere upstream: %s", out)
	}
	out = mustEncodeFor(t, "jina.rerank.create", "jina-reranker-v2-base-multilingual", req)
	if gjson.GetBytes(out, "relevant_spans").Exists() || !hasAudit(req, auditLossy, "$.relevant_spans") {
		t.Fatalf("relevant_spans has no Jina counterpart: %s", out)
	}
}
