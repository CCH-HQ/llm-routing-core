// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"encoding/json"
	"errors"
	"github.com/CCH-HQ/llm-routing-core/canonical"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"math"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func mustEndpoint(t *testing.T, key string) *Endpoint {
	t.Helper()
	ep, err := ForEndpoint(key)
	if err != nil {
		t.Fatal(err)
	}
	return ep
}

func decodeReq(t *testing.T, key, body string) *canonical.Request {
	t.Helper()
	req := &canonical.Request{}
	if err := mustEndpoint(t, key).DecodeRequest([]byte(body), req); err != nil {
		t.Fatalf("%s decode: %v", key, err)
	}
	return req
}

func asMap(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("not a JSON object: %v\n%s", err, body)
	}
	return out
}

func sameJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got is not JSON: %v\n%s", err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("want is not JSON: %v", err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("JSON differs\n got=%s\nwant=%s", got, want)
	}
}

func hasAudit(req *canonical.Request, kind, path string) bool {
	return countAudits(req, kind, path) > 0
}

func countAudits(req *canonical.Request, kind, path string) int {
	n := 0
	for _, a := range req.FieldAudit {
		if a.Kind == kind && a.WirePath == path {
			n++
		}
	}
	return n
}

func TestEveryOpenEmbeddingAndRerankEndpointHasACodec(t *testing.T) {
	registered := map[string]bool{}
	for _, key := range EndpointKeys() {
		ep := mustEndpoint(t, key)
		registered[ep.Key] = true
		if ep.ep.EndpointType != "embedding" && ep.ep.EndpointType != "rerank" {
			t.Errorf("%s is a %s endpoint", key, ep.ep.EndpointType)
		}
	}
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if ep.EndpointType != "embedding" && ep.EndpointType != "rerank" {
			continue
		}
		open := ep.Eligibility.ClientInbound || ep.Eligibility.ProviderOutbound
		if open && !registered[ep.Key] {
			t.Errorf("open endpoint %s has no codec", ep.Key)
		}
	}
}

func TestUsageRulesPerCodec(t *testing.T) {
	cases := []struct {
		key  string
		body string
		want canonical.Usage
	}{
		{"openai.embedding.create", `{"data":[{"index":0,"embedding":[1]}],"model":"m","usage":{"prompt_tokens":9,"total_tokens":9}}`,
			canonical.Usage{InputTokens: 9, TotalTokens: 9}},
		{"mistral.embedding.create", `{"data":[{"index":0,"embedding":[1]}],"model":"mistral-embed","usage":{"prompt_tokens":4,"total_tokens":4}}`,
			canonical.Usage{InputTokens: 4, TotalTokens: 4}},
		{"jina.embedding.create", `{"data":[{"index":0,"embedding":[1]}],"usage":{"total_tokens":30,"image_tokens":20}}`,
			canonical.Usage{InputTokens: 30, TotalTokens: 30, ImageInputTokens: 20}},
		{"voyage.embedding.create", `{"data":[{"index":0,"embedding":[1]}],"usage":{"total_tokens":11}}`,
			canonical.Usage{InputTokens: 11, TotalTokens: 11}},
		{"voyage.embedding.create~multimodal", `{"data":[{"index":0,"embedding":[1]}],"usage":{"text_tokens":5,"image_pixels":2000000,"video_pixels":30000000,"total_tokens":3000}}`,
			canonical.Usage{InputTokens: 5, TotalTokens: 5, ImageInputPixels: 2000000, VideoInputPixels: 30000000}},
		{"voyage.embedding.create~contextualized", `{"data":[{"index":0,"data":[{"index":0,"embedding":[1]}]}],"usage":{"total_tokens":12}}`,
			canonical.Usage{InputTokens: 12, TotalTokens: 12}},
		{"ark.embedding.create", `{"data":[{"index":0,"embedding":[1]}],"usage":{"prompt_tokens":6,"total_tokens":6}}`,
			canonical.Usage{InputTokens: 6, TotalTokens: 6}},
		{"ark.embedding.create~multimodal", `{"data":{"embedding":[1]},"usage":{"prompt_tokens":1300,"prompt_tokens_details":{"text_tokens":12,"image_tokens":1288}}}`,
			canonical.Usage{InputTokens: 1300, TotalTokens: 1300, ImageInputTokens: 1288}},
		{"dashscope.embedding.create", `{"output":{"embeddings":[{"text_index":0,"embedding":[1]}]},"usage":{"total_tokens":8}}`,
			canonical.Usage{InputTokens: 8, TotalTokens: 8}},
		{"dashscope.embedding.create~multimodal", `{"output":{"embeddings":[{"index":0,"embedding":[1],"type":"image"}]},"usage":{"input_tokens":10,"image_tokens":896,"image_count":1,"duration":4}}`,
			canonical.Usage{InputTokens: 906, TotalTokens: 906, ImageInputTokens: 896, ImageInputCount: 1, VideoInputMillis: 4000}},
		{"google.embedding.create", `{"embedding":{"values":[1]},"usageMetadata":{"promptTokenCount":263,"promptTokenDetails":[{"modality":"TEXT","tokenCount":5},{"modality":"IMAGE","tokenCount":258}]}}`,
			canonical.Usage{InputTokens: 263, TotalTokens: 263, ImageInputTokens: 258}},
		{"google.embedding.create~vertex", `{"embedding":{"values":[1]},"usageMetadata":{"promptTokenCount":30,"promptTokensDetails":[{"modality":"AUDIO","tokenCount":25}]}}`,
			canonical.Usage{InputTokens: 30, TotalTokens: 30, InputAudioTokens: 25}},
		{"google.embedding.create~vertex_predict", `{"predictions":[{"embeddings":{"values":[1],"statistics":{"token_count":3,"truncated":false}}},{"embeddings":{"values":[2],"statistics":{"token_count":4,"truncated":false}}}],"metadata":{"billableCharacterCount":27}}`,
			canonical.Usage{InputTokens: 7, TotalTokens: 7, InputCharacters: 27}},
		{"google.embedding.create~vertex_predict", `{"predictions":[{"imageEmbedding":[1]},{"videoEmbeddings":[{"startOffsetSec":0,"endOffsetSec":8,"embedding":[1]},{"startOffsetSec":8,"endOffsetSec":12,"embedding":[2]}]}]}`,
			canonical.Usage{ImageInputCount: 1, VideoEmbeddingsStandard: 2}},
		{"cohere.embedding.create", `{"id":"e1","embeddings":{"float":[[1]]},"meta":{"billed_units":{"input_tokens":10,"images":1,"image_tokens":1000}}}`,
			canonical.Usage{InputTokens: 1010, TotalTokens: 1010, ImageInputTokens: 1000, ImageInputCount: 1}},
		{"cohere.rerank.create", `{"id":"r1","results":[{"index":0,"relevance_score":0.9}],"meta":{"billed_units":{"search_units":2},"tokens":{"input_tokens":700}}}`,
			canonical.Usage{InputTokens: 700, TotalTokens: 700, RerankSearchUnits: 2}},
		{"cohere.rerank.create~v1", `{"id":"r1","results":[{"index":0,"relevance_score":0.9}],"meta":{"billed_units":{"search_units":1}}}`,
			canonical.Usage{RerankSearchUnits: 1}},
		{"jina.rerank.create", `{"model":"jina-reranker-v3","results":[{"index":0,"relevance_score":0.5}],"usage":{"total_tokens":40}}`,
			canonical.Usage{InputTokens: 40, TotalTokens: 40}},
		{"voyage.rerank.create", `{"object":"list","data":[{"index":0,"relevance_score":0.5}],"model":"rerank-2.5","usage":{"total_tokens":41}}`,
			canonical.Usage{InputTokens: 41, TotalTokens: 41}},
		{"dashscope.rerank.create", `{"output":{"results":[{"index":0,"relevance_score":0.5}]},"usage":{"total_tokens":42},"request_id":"q"}`,
			canonical.Usage{InputTokens: 42, TotalTokens: 42}},
		{"dashscope.rerank.create~compatible", `{"object":"list","results":[{"index":0,"relevance_score":0.5}],"model":"qwen3-rerank","usage":{"total_tokens":43},"id":"c"}`,
			canonical.Usage{InputTokens: 43, TotalTokens: 43}},
		{"tei.rerank.create", `[{"index":0,"score":0.5}]`, canonical.Usage{}},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			ep := mustEndpoint(t, tc.key)
			full, err := ep.DecodeResponse([]byte(tc.body))
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if full.Usage != tc.want {
				t.Fatalf("usage = %+v, want %+v", full.Usage, tc.want)
			}
			facts, err := ep.ReadFacts([]byte(tc.body))
			if err != nil {
				t.Fatalf("facts: %v", err)
			}
			if !facts.Shallow || facts.Usage != full.Usage || facts.Resource.OperationID != ep.c.operation {
				t.Fatalf("facts = %+v, want the same usage as the full decode", facts)
			}
		})
	}
}

func TestGeminiEmbeddingUsageDetailsField(t *testing.T) {
	const details = `[{"modality":"TEXT","tokenCount":5},{"modality":"IMAGE","tokenCount":258}]`
	cases := []struct{ key, vectors, field string }{
		{"google.embedding.create", `"embedding":{"values":[1]}`, "promptTokenDetails"},
		{"google.embedding.create~v1", `"embedding":{"values":[1]}`, "promptTokenDetails"},
		{"google.embedding.batch_create", `"embeddings":[{"values":[1]}]`, "promptTokenDetails"},
		{"google.embedding.batch_create~v1", `"embeddings":[{"values":[1]}]`, "promptTokenDetails"},
		{"google.embedding.create~vertex", `"embedding":{"values":[1]}`, "promptTokensDetails"},
	}
	want := canonical.Usage{InputTokens: 263, TotalTokens: 263, ImageInputTokens: 258}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			ep := mustEndpoint(t, tc.key)
			decoded, err := ep.DecodeResponse([]byte(`{` + tc.vectors + `,"usageMetadata":{"promptTokenCount":263,"` + tc.field + `":` + details + `}}`))
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if decoded.Usage != want {
				t.Fatalf("usage = %+v, want %+v", decoded.Usage, want)
			}
			encoded, err := ep.EncodeResponse(decoded)
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			var body struct {
				UsageMetadata map[string]json.RawMessage `json:"usageMetadata"`
			}
			if err := json.Unmarshal(encoded, &body); err != nil {
				t.Fatalf("encoded response: %v", err)
			}
			got := make([]string, 0, len(body.UsageMetadata))
			for name := range body.UsageMetadata {
				got = append(got, name)
			}
			slices.Sort(got)
			if wantFields := []string{"promptTokenCount", tc.field}; !slices.Equal(got, wantFields) {
				t.Fatalf("usageMetadata fields = %v, want %v (%s)", got, wantFields, encoded)
			}
			again, err := ep.DecodeResponse(encoded)
			if err != nil {
				t.Fatalf("decode the encoded response: %v", err)
			}
			if again.Usage != want {
				t.Fatalf("usage after encoding = %+v, want %+v", again.Usage, want)
			}
		})
	}
}

func TestGeminiEmbeddingVersionsPreserveMedia(t *testing.T) {
	const stable = `{"parts":[{"functionResponse":{"name":"lookup","response":{},"parts":[{"fileData":{"fileUri":"gs://bucket/report","displayName":"report"},"documentMetadata":{"startPage":2}}]}}]}`
	const beta = `{"parts":[{"inlineData":{"mimeType":"image/png","data":"YQ==","displayName":"mask"},"imageMetadata":{"referenceType":"MASK"}}]}`
	for _, src := range []string{stable, beta} {
		req := decodeReq(t, "google.embedding.create", `{"content":`+src+`}`)
		req.Model = "gemini-embedding-2"
		for _, version := range []string{"", "~v1"} {
			for _, key := range []string{"google.embedding.create", "google.embedding.batch_create"} {
				out, err := mustEndpoint(t, key+version).EncodeRequest(req)
				if src == beta && version != "" {
					require.Error(t, err)
					continue
				}
				require.NoError(t, err)
				path := "content"
				if key == "google.embedding.batch_create" {
					path = "requests.0.content"
				}
				require.JSONEq(t, src, gjson.GetBytes(out, path).Raw)
			}
		}
		_, err := mustEndpoint(t, "openai.embedding.create").EncodeRequest(req)
		require.Error(t, err)
	}
}

func TestRequestAndResponseRoundTrips(t *testing.T) {
	cases := []struct {
		key, request, response string
		valueTypes             []canonical.EmbeddingValueType
		wire                   canonical.EmbeddingWireEncoding
		returnDocuments        bool
	}{
		{key: "openai.embedding.create",
			request:  `{"model":"text-embedding-3-small","input":["a","b"],"dimensions":256,"user":"u"}`,
			response: `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.5]},{"object":"embedding","index":1,"embedding":[1]}],"model":"text-embedding-3-small","usage":{"prompt_tokens":2,"total_tokens":2}}`},
		{key: "mistral.embedding.create",
			request:    `{"model":"codestral-embed","input":["a","b"],"output_dimension":128,"output_dtype":"int8"}`,
			response:   `{"id":"embd-1","object":"list","data":[{"object":"embedding","index":0,"embedding":[1,-2]}],"model":"codestral-embed","usage":{"prompt_tokens":1,"completion_tokens":0,"total_tokens":1}}`,
			valueTypes: []canonical.EmbeddingValueType{canonical.EmbeddingValueInt8}},
		{key: "voyage.embedding.create",
			request:  `{"model":"voyage-4","input":["a","b"],"input_type":"query","truncation":false,"output_dimension":512}`,
			response: `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.5]},{"object":"embedding","index":1,"embedding":[1]}],"model":"voyage-4","usage":{"total_tokens":2}}`},
		{key: "jina.embedding.create",
			request:  `{"model":"jina-embeddings-v4","input":["a",{"image":"https://x/1.png"}],"task":"retrieval.passage","dimensions":256,"late_chunking":true,"embedding_type":"float"}`,
			response: `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.5]}],"model":"jina-embeddings-v4","usage":{"total_tokens":3,"prompt_tokens":3}}`},
		{key: "ark.embedding.create",
			request:  `{"model":"doubao-embedding-large-text-250515","input":["a","b"],"encoding_format":"float"}`,
			response: `{"id":"021718","created":1760000000,"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.5]}],"model":"doubao-embedding-large-text-250515","usage":{"prompt_tokens":1,"total_tokens":1}}`},
		{key: "voyage.embedding.create~multimodal",
			request:  `{"inputs":[{"content":[{"type":"text","text":"a"},{"type":"image_url","image_url":"https://x/1.png"}]}],"model":"voyage-multimodal-3.5","input_type":"document"}`,
			response: `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.5]}],"model":"voyage-multimodal-3.5","usage":{"text_tokens":1,"image_pixels":1120,"total_tokens":3}}`},
		{key: "ark.embedding.create~multimodal",
			request:  `{"model":"doubao-embedding-vision","input":[{"type":"text","text":"a"},{"type":"image_url","image_url":{"url":"https://x/1.png"}}],"dimensions":1024}`,
			response: `{"id":"e","created":1760000000,"object":"list","data":{"object":"embedding","embedding":[0.5]},"model":"doubao-embedding-vision","usage":{"prompt_tokens":10,"total_tokens":10,"prompt_tokens_details":{"text_tokens":2,"image_tokens":8}}}`},
		{key: "dashscope.embedding.create",
			request:  `{"model":"text-embedding-v4","input":{"texts":["a","b"]},"parameters":{"text_type":"query","dimension":512,"output_type":"dense&sparse"}}`,
			response: `{"output":{"embeddings":[{"text_index":0,"embedding":[0.5],"sparse_embedding":[{"index":3,"value":0.25}]},{"text_index":1,"embedding":[1]}]},"usage":{"total_tokens":2},"request_id":"q"}`},
		{key: "dashscope.embedding.create~multimodal",
			request:  `{"model":"multimodal-embedding-v1","input":{"contents":[{"text":"a"},{"image":"https://x/1.png"},{"multi_images":["https://x/1.png","https://x/2.png"]}]},"parameters":{"dimension":512}}`,
			response: `{"output":{"embeddings":[{"index":0,"embedding":[0.5]},{"index":1,"embedding":[1]}]},"usage":{"input_tokens":3,"image_tokens":5,"total_tokens":8,"image_count":1},"request_id":"q"}`},
		{key: "google.embedding.batch_create",
			request:  `{"requests":[{"model":"models/gemini-embedding-001","content":{"parts":[{"text":"a"}]},"embedContentConfig":{"taskType":"RETRIEVAL_DOCUMENT","title":"t"}},{"model":"models/gemini-embedding-001","content":{"parts":[{"text":"b"}]},"embedContentConfig":{"taskType":"RETRIEVAL_DOCUMENT","title":"t"}}]}`,
			response: `{"embeddings":[{"values":[0.5]},{"values":[1]}],"usageMetadata":{"promptTokenCount":2}}`},
		{key: "google.embedding.create~vertex_predict",
			request:  `{"instances":[{"content":"a","task_type":"RETRIEVAL_QUERY"},{"content":"b","task_type":"RETRIEVAL_QUERY"}],"parameters":{"autoTruncate":false,"outputDimensionality":256}}`,
			response: `{"predictions":[{"embeddings":{"values":[0.5],"statistics":{"token_count":1,"truncated":false}}},{"embeddings":{"values":[1]}}],"metadata":{"billableCharacterCount":2}}`},
		{key: "cohere.embedding.create",
			request:    `{"model":"embed-v4.0","texts":["a","b"],"input_type":"search_query","embedding_types":["float","int8"],"output_dimension":512,"truncate":"END"}`,
			response:   `{"id":"e","embeddings":{"float":[[0.5],[1]],"int8":[[3],[-4]]},"response_type":"embeddings_by_type","meta":{"api_version":{"version":"2"},"billed_units":{"input_tokens":2}}}`,
			valueTypes: []canonical.EmbeddingValueType{canonical.EmbeddingValueFloat, canonical.EmbeddingValueInt8}},
		{key: "cohere.rerank.create",
			request:  `{"model":"rerank-v3.5","query":"q","documents":["a","b"],"top_n":1,"max_tokens_per_doc":512}`,
			response: `{"id":"r","results":[{"index":1,"relevance_score":0.75}],"meta":{"api_version":{"version":"2"},"billed_units":{"search_units":1},"tokens":{"input_tokens":3}}}`},
		{key: "cohere.rerank.create~v1",
			request:         `{"model":"rerank-v3.5","query":"q","documents":["a","b"],"top_n":2,"return_documents":true}`,
			response:        `{"id":"r","results":[{"index":1,"relevance_score":0.75,"document":{"text":"b"}},{"index":0,"relevance_score":0.25,"document":{"text":"a"}}],"meta":{"api_version":{"version":"1"},"billed_units":{"search_units":1}}}`,
			returnDocuments: true},
		{key: "jina.rerank.create",
			request:         `{"model":"jina-reranker-v3","query":"q","documents":["a","b"],"top_n":2,"return_documents":true}`,
			response:        `{"model":"jina-reranker-v3","results":[{"index":0,"relevance_score":0.9,"document":{"text":"a"}}],"usage":{"total_tokens":5}}`,
			returnDocuments: true},
		{key: "voyage.rerank.create",
			request:  `{"query":"q","documents":["a","b"],"model":"rerank-2.5","top_k":1,"truncation":true}`,
			response: `{"object":"list","data":[{"index":0,"relevance_score":0.9}],"model":"rerank-2.5","usage":{"total_tokens":5}}`},
		{key: "dashscope.rerank.create",
			request:  `{"model":"qwen3-rerank","input":{"query":"q","documents":["a","b"]},"parameters":{"top_n":1,"return_documents":false,"instruct":"rank"}}`,
			response: `{"output":{"results":[{"index":1,"relevance_score":0.9}]},"usage":{"total_tokens":5},"request_id":"q1"}`},
		{key: "dashscope.rerank.create~compatible",
			request:  `{"model":"qwen3-rerank","query":"q","documents":["a","b"],"top_n":1,"return_documents":false}`,
			response: `{"object":"list","results":[{"index":1,"relevance_score":0.9}],"model":"qwen3-rerank","usage":{"total_tokens":5},"id":"c1"}`},
		{key: "tei.rerank.create",
			request:         `{"query":"q","texts":["a","b"],"return_text":true,"truncate":false}`,
			response:        `[{"index":1,"score":0.9,"text":"b"},{"index":0,"score":0.1,"text":"a"}]`,
			returnDocuments: true},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			ep := mustEndpoint(t, tc.key)
			req := decodeReq(t, tc.key, tc.request)
			req.Model = asMapModel(tc.request)
			body, err := ep.EncodeRequest(req)
			if err != nil {
				t.Fatalf("encode request: %v", err)
			}
			sameJSON(t, body, tc.request)
			resp, err := ep.DecodeResponse([]byte(tc.response))
			if err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if resp.Embedding != nil {
				resp.Embedding.ValueTypes = tc.valueTypes
				resp.Embedding.WireEncoding = tc.wire
				reinterpretForTest(t, resp, tc.valueTypes)
			}
			if resp.Rerank != nil {
				resp.Rerank.ReturnDocuments = tc.returnDocuments
			}
			if resp.Model == "" {
				resp.Model = asMapModel(tc.response)
			}
			encoded, err := ep.EncodeResponse(resp)
			if err != nil {
				t.Fatalf("encode response: %v", err)
			}
			sameJSON(t, encoded, tc.response)
		})
	}
}

func asMapModel(body string) string {
	var doc map[string]any
	if json.Unmarshal([]byte(body), &doc) != nil {
		return ""
	}
	if model, ok := doc["model"].(string); ok {
		return strings.TrimPrefix(model, "models/")
	}
	if requests, ok := doc["requests"].([]any); ok && len(requests) > 0 {
		return strings.TrimPrefix(requests[0].(map[string]any)["model"].(string), "models/")
	}
	return ""
}

func reinterpretForTest(t *testing.T, resp *canonical.Response, types []canonical.EmbeddingValueType) {
	t.Helper()
	if len(types) == 1 {
		if err := ReinterpretVectors(resp.Embedding, types[0]); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInputTypeMappingPerFormat(t *testing.T) {
	cases := []struct {
		key  string
		want map[canonical.EmbeddingInputType]string
		path string
	}{
		{"cohere.embedding.create", map[canonical.EmbeddingInputType]string{
			canonical.EmbeddingInputQuery: "search_query", canonical.EmbeddingInputDocument: "search_document",
			canonical.EmbeddingInputClassification: "classification", canonical.EmbeddingInputClustering: "clustering",
		}, "input_type"},
		{"voyage.embedding.create", map[canonical.EmbeddingInputType]string{
			canonical.EmbeddingInputQuery: "query", canonical.EmbeddingInputDocument: "document",
		}, "input_type"},
		{"jina.embedding.create", map[canonical.EmbeddingInputType]string{
			canonical.EmbeddingInputQuery: "retrieval.query", canonical.EmbeddingInputDocument: "retrieval.passage",
			canonical.EmbeddingInputSimilarity: "text-matching", canonical.EmbeddingInputClustering: "separation",
		}, "task"},
		{"dashscope.embedding.create", map[canonical.EmbeddingInputType]string{
			canonical.EmbeddingInputQuery: "query", canonical.EmbeddingInputDocument: "document",
		}, "parameters.text_type"},
	}
	for _, tc := range cases {
		for inputType, wire := range tc.want {
			req := &canonical.Request{Model: "m", Embedding: &canonical.EmbeddingRequest{Inputs: canonical.TextEmbeddingInputs("x"), InputType: inputType}}
			body, err := mustEndpoint(t, tc.key).EncodeRequest(req)
			if err != nil {
				t.Fatalf("%s %s: %v", tc.key, inputType, err)
			}
			doc := asMap(t, body)
			got := lookup(doc, tc.path)
			if got != wire {
				t.Errorf("%s: input type %s encoded as %v, want %s", tc.key, inputType, got, wire)
			}
			back := decodeReq(t, tc.key, string(body))
			if back.Embedding.InputType != inputType {
				t.Errorf("%s: %s decodes back to %s", tc.key, wire, back.Embedding.InputType)
			}
		}
	}

	req := &canonical.Request{Model: "m", Embedding: &canonical.EmbeddingRequest{Inputs: canonical.TextEmbeddingInputs("x"), InputType: canonical.EmbeddingInputQuery}}
	if _, err := mustEndpoint(t, "openai.embedding.create").EncodeRequest(req); err != nil {
		t.Fatal(err)
	}
	if !hasAudit(req, "lossy", "$.input_type") {
		t.Fatalf("OpenAI has no input type field; audits = %+v", req.FieldAudit)
	}

	mixed := &canonical.Request{Model: "m", Embedding: &canonical.EmbeddingRequest{Inputs: canonical.TextEmbeddingInputs("q", "d"), InputType: canonical.EmbeddingInputDocument}}
	mixed.Embedding.Inputs[0].InputType = canonical.EmbeddingInputQuery
	if _, err := mustEndpoint(t, "openai.embedding.create").EncodeRequest(mixed); err != nil {
		t.Fatal(err)
	}
	if n := countAudits(mixed, "lossy", "$.input_type"); n != 1 {
		t.Fatalf("input type audits = %d, want 1: %+v", n, mixed.FieldAudit)
	}

	req = &canonical.Request{Model: "m", Embedding: &canonical.EmbeddingRequest{Inputs: canonical.TextEmbeddingInputs("x")}}
	body, err := mustEndpoint(t, "cohere.embedding.create").EncodeRequest(req)
	if err != nil || asMap(t, body)["input_type"] != "search_document" || !hasAudit(req, "transformed", "$.input_type") {
		t.Fatalf("cohere default input type: %s %v %+v", body, err, req.FieldAudit)
	}
}

func lookup(doc map[string]any, path string) any {
	var cur any = doc
	for _, part := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[part]
	}
	return cur
}

func TestUnavailableValueTypeIsUnprocessable(t *testing.T) {
	req := &canonical.Request{Model: "text-embedding-3-small", Embedding: &canonical.EmbeddingRequest{
		Inputs:     canonical.TextEmbeddingInputs("x"),
		ValueTypes: []canonical.EmbeddingValueType{canonical.EmbeddingValueInt8},
	}}
	_, err := mustEndpoint(t, "openai.embedding.create").EncodeRequest(req)
	var appErr *routingerr.Error
	if !errors.As(err, &appErr) || appErr.Kind != routingerr.KindUnprocessable || appErr.AllowFailover == nil || !*appErr.AllowFailover {
		t.Fatalf("err = %v, want 422 that allows failover", err)
	}
	if !hasAudit(req, "lossy", "$.embedding.value_types") {
		t.Fatalf("audits = %+v", req.FieldAudit)
	}

	req.Embedding.ValueTypes = []canonical.EmbeddingValueType{canonical.EmbeddingValueFloat, canonical.EmbeddingValueInt8}
	if _, err := mustEndpoint(t, "voyage.embedding.create").EncodeRequest(req); !errors.As(err, &appErr) || appErr.Kind != routingerr.KindUnprocessable {
		t.Fatalf("voyage two value types: %v", err)
	}

	body, err := mustEndpoint(t, "cohere.embedding.create").EncodeRequest(req)
	if err != nil || !reflect.DeepEqual(asMap(t, body)["embedding_types"], []any{"float", "int8"}) {
		t.Fatalf("cohere = %s %v", body, err)
	}
}

func TestBase64ReencodedForClients(t *testing.T) {
	resp, err := mustEndpoint(t, "cohere.embedding.create").DecodeResponse([]byte(`{"id":"e","embeddings":{"float":[[1,-2.5]]},"meta":{"billed_units":{"input_tokens":1}}}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Embedding.WireEncoding = canonical.EmbeddingWireBase64
	resp.Model = "embed-v4.0"
	body, err := mustEndpoint(t, "openai.embedding.create").EncodeResponse(resp)
	if err != nil {
		t.Fatal(err)
	}
	if got := asMap(t, body)["data"].([]any)[0].(map[string]any)["embedding"]; got != canonical.EncodeFloat32Base64([]float32{1, -2.5}) {
		t.Fatalf("embedding = %v", got)
	}
}

func TestTypedIntegerVectorsRejectOutOfRangeValues(t *testing.T) {
	ep := mustEndpoint(t, "openai.embedding.create")
	resp, err := ep.DecodeResponse([]byte(`{"object":"list","data":[{"object":"embedding","index":0,"embedding":{"int8":[-128,127],"uint8":[0,255]}}],"usage":{"prompt_tokens":1,"total_tokens":1}}`))
	if err != nil {
		t.Fatal(err)
	}
	if v := resp.Embedding.Vectors[0]; !reflect.DeepEqual(v.Int8, []int8{-128, 127}) || !reflect.DeepEqual(v.Uint8, []uint8{0, 255}) {
		t.Fatalf("vector = %+v", v)
	}
	for _, embedding := range []string{`{"int8":[128]}`, `{"int8":[1.5]}`, `{"binary":["1"]}`, `{"uint8":[-1]}`, `{"ubinary":[256]}`, `{"uint8":3}`} {
		if _, err := ep.DecodeResponse([]byte(`{"object":"list","data":[{"object":"embedding","index":0,"embedding":` + embedding + `}],"usage":{"prompt_tokens":1,"total_tokens":1}}`)); err == nil {
			t.Errorf("embedding %s decoded without error", embedding)
		}
	}
}

func TestUnsupportedPartsAreUnprocessable(t *testing.T) {
	req := &canonical.Request{Model: "m", Embedding: &canonical.EmbeddingRequest{Inputs: []canonical.EmbeddingInput{
		{Parts: []canonical.ContentBlock{{Type: canonical.ContentTypeImage, Image: &canonical.ImageContent{URL: "https://x/1.png"}}}},
	}}}
	var appErr *routingerr.Error
	for _, key := range []string{"openai.embedding.create", "dashscope.embedding.create", "voyage.embedding.create"} {
		if _, err := mustEndpoint(t, key).EncodeRequest(req); !errors.As(err, &appErr) || appErr.Kind != routingerr.KindUnprocessable {
			t.Errorf("%s with an image input: %v", key, err)
		}
	}
	for _, key := range []string{"cohere.embedding.create", "voyage.embedding.create~multimodal", "jina.embedding.create", "google.embedding.create"} {
		if _, err := mustEndpoint(t, key).EncodeRequest(req); err != nil {
			t.Errorf("%s accepts image inputs: %v", key, err)
		}
	}
}

func TestInputLimitsPerCodec(t *testing.T) {
	cases := map[string]int{
		"openai.embedding.create":                2048,
		"cohere.embedding.create":                96,
		"voyage.embedding.create":                1000,
		"dashscope.embedding.create":             10,
		"google.embedding.create":                1,
		"google.embedding.batch_create":          100,
		"ark.embedding.create~multimodal":        1,
		"google.embedding.create~vertex_predict": 5,
	}
	for key, want := range cases {
		if got := mustEndpoint(t, key).MaxInputsPerCall("text-embedding-005"); got != want {
			t.Errorf("%s limit = %d, want %d", key, got, want)
		}
	}
	vertex := mustEndpoint(t, "google.embedding.create~vertex_predict")
	if vertex.MaxInputsPerCall("gemini-embedding-001") != 1 || vertex.MaxInputsPerCall("multimodalembedding@001") != 1 {
		t.Fatal("per-model overrides not applied")
	}
	req := &canonical.Request{Model: "m", Embedding: &canonical.EmbeddingRequest{Inputs: canonical.TextEmbeddingInputs(slices.Repeat([]string{"x"}, 11)...)}}
	if _, err := mustEndpoint(t, "dashscope.embedding.create").EncodeRequest(req); err == nil {
		t.Fatal("11 inputs exceed DashScope's 10-input limit; the executor splits before encoding")
	}
}

func TestUnknownFieldsAuditedAndDropped(t *testing.T) {
	req := decodeReq(t, "cohere.rerank.create", `{"model":"rerank-v3.5","query":"q","documents":["a"],"x_vendor":1}`)
	if len(req.UnknownFields) != 1 || req.UnknownFields[0].WireName != "x_vendor" {
		t.Fatalf("unknown fields = %+v", req.UnknownFields)
	}
	req.Model = "jina-reranker-v3"
	body, err := mustEndpoint(t, "jina.rerank.create").EncodeRequest(req)
	if err != nil || strings.Contains(string(body), "x_vendor") {
		t.Fatalf("recomposed body = %s %v", body, err)
	}
}

func TestRerankResultsSortedAndTopN(t *testing.T) {
	resp, err := mustEndpoint(t, "tei.rerank.create").DecodeResponse([]byte(`[{"index":0,"score":0.1},{"index":2,"score":0.9},{"index":1,"score":0.5}]`))
	if err != nil {
		t.Fatal(err)
	}
	var order []int
	for _, hit := range resp.Rerank.Results {
		order = append(order, hit.Index)
	}
	if !reflect.DeepEqual(order, []int{2, 1, 0}) {
		t.Fatalf("order = %v", order)
	}
	topN := 1
	req := &canonical.Request{Model: "m", Rerank: &canonical.RerankRequest{Query: canonical.TextRerankItem("q"), Documents: []canonical.RerankItem{canonical.TextRerankItem("a")}, TopN: &topN}}
	body, err := mustEndpoint(t, "voyage.rerank.create").EncodeRequest(req)
	if err != nil || asMap(t, body)["top_k"] != float64(1) {
		t.Fatalf("voyage top_k: %s %v", body, err)
	}
	if _, err := mustEndpoint(t, "tei.rerank.create").EncodeRequest(req); err != nil || !hasAudit(req, "transformed", "$.top_n") {
		t.Fatalf("tei top_n: %v %+v", err, req.FieldAudit)
	}
}

func TestVertexMultimodalInstances(t *testing.T) {
	req := &canonical.Request{Model: "multimodalembedding@001", Embedding: &canonical.EmbeddingRequest{Inputs: []canonical.EmbeddingInput{
		{Parts: []canonical.ContentBlock{{Type: canonical.ContentTypeImage, Image: &canonical.ImageContent{Data: "aW1n", MediaType: "image/png"}}}},
	}}}
	body, err := mustEndpoint(t, "google.embedding.create~vertex_predict").EncodeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, body, `{"instances":[{"image":{"bytesBase64Encoded":"aW1n","mimeType":"image/png"}}]}`)
	req.Embedding.Inputs[0].Parts = append(req.Embedding.Inputs[0].Parts, canonical.ContentBlock{Type: canonical.ContentTypeText, Text: "x"})
	var appErr *routingerr.Error
	if _, err := mustEndpoint(t, "google.embedding.create~vertex_predict").EncodeRequest(req); !errors.As(err, &appErr) || appErr.Kind != routingerr.KindUnprocessable {
		t.Fatalf("mixed modalities: %v", err)
	}
}

func TestTEIErrorTypeMatchesOfficialRustServerStatusMapping(t *testing.T) {
	t.Parallel()
	require.Equal(t, "Validation", teiErrorType(http.StatusBadRequest))
	require.Equal(t, "Validation", teiErrorType(http.StatusUnprocessableEntity))
	require.Equal(t, "Validation", teiErrorType(http.StatusRequestEntityTooLarge))
	require.Equal(t, "Overloaded", teiErrorType(http.StatusTooManyRequests))
	require.Equal(t, "Backend", teiErrorType(http.StatusServiceUnavailable))
	require.Equal(t, "Backend", teiErrorType(http.StatusInternalServerError))
}

func TestDecodeRerankResultsRejectsInvalidIndicesAndMissingScoreKeys(t *testing.T) {
	t.Parallel()
	ep := mustEndpoint(t, "cohere.rerank.create")
	for _, badIndex := range []string{`-1`, `1.5`, `2147483648`, `1e309`} {
		_, err := ep.DecodeResponse([]byte(`{"id":"r1","results":[{"index":` + badIndex + `,"relevance_score":0.9}]}`))
		require.Error(t, err, "bad index %s should be rejected", badIndex)
	}
	_, err := decodeRerankResults(gjson.Parse(`[{"index":0,"score":0.9}]`))
	require.Error(t, err)
}

func TestDecodeRerankResultsRejectsNonNumericScores(t *testing.T) {
	t.Parallel()
	ep := mustEndpoint(t, "qianfan.rerank.create")
	for item, raw := range map[string]string{
		`{"index":0}`:                         "",
		`{"index":0,"relevance_score":null}`:  "null",
		`{"index":0,"relevance_score":"0.5"}`: `"0.5"`,
		`{"index":0,"relevance_score":true}`:  "true",
	} {
		_, err := ep.DecodeResponse([]byte(`{"id":"r1","results":[` + item + `]}`))
		require.ErrorContains(t, err, "results[0].relevance_score ("+raw+") is not a number", item)
	}
	cohere := mustEndpoint(t, "cohere.rerank.create")
	for _, span := range []string{`{"start":0,"end":1}`, `{"start":0,"end":1,"score":"0.5"}`} {
		_, err := cohere.DecodeResponse([]byte(`{"id":"r1","results":[{"index":0,"relevance_score":0.9,"relevant_spans":[` + span + `]}],"meta":{}}`))
		require.ErrorContains(t, err, "the relevant span 0 of document 0", span)
		require.ErrorContains(t, err, "is not a number", span)
	}
}

func TestSortHitsPlacesNaNAfterFiniteScoresDeterministically(t *testing.T) {
	t.Parallel()
	hits := []canonical.RerankHit{
		{Index: 3, Score: math.NaN()},
		{Index: 2, Score: 0.4},
		{Index: 1, Score: math.NaN()},
		{Index: 0, Score: 0.9},
	}
	SortHits(hits)
	require.Equal(t, 0, hits[0].Index)
	require.Equal(t, 2, hits[1].Index)
	require.Equal(t, 1, hits[2].Index)
	require.Equal(t, 3, hits[3].Index)
	require.True(t, math.IsNaN(hits[2].Score))
	require.True(t, math.IsNaN(hits[3].Score))
}
