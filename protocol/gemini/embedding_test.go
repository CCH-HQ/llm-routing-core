package gemini

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/embedrerank"
)

func embedHeaders(path string) http.Header {
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", path)
	return headers
}

func TestGeminiDecodeEmbedContentConfigAndDeprecatedFields(t *testing.T) {
	body := []byte(`{
		"model": "models/gemini-embedding-001",
		"content": {"parts": [{"text": "hello"}]},
		"taskType": "RETRIEVAL_DOCUMENT",
		"embedContentConfig": {"taskType": "RETRIEVAL_QUERY", "outputDimensionality": 768, "autoTruncate": false}
	}`)
	req, err := NewAdapter().DecodeRequest(body, embedHeaders("/v1beta/models/gemini-embedding-001:embedContent"))
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	emb := req.Embedding
	if req.Model != "gemini-embedding-001" || req.OperationID != "embedding.create" {
		t.Fatalf("model/op = %q/%q", req.Model, req.OperationID)
	}
	if len(emb.Inputs) != 1 || emb.Inputs[0].Text() != "hello" {
		t.Fatalf("inputs = %+v", emb.Inputs)
	}
	if emb.InputType != canonical.EmbeddingInputQuery || emb.Dimensions == nil || *emb.Dimensions != 768 || emb.Truncate != canonical.EmbeddingTruncateNone {
		t.Fatalf("embedContentConfig must win over deprecated fields: %+v", emb)
	}
	req, err = NewAdapter().DecodeRequest([]byte(`{"content":{"parts":[{"text":"x"}]},"taskType":"CLUSTERING","title":"T"}`),
		embedHeaders("/v1beta/models/text-embedding-004:embedContent"))
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Embedding.InputType != canonical.EmbeddingInputClustering || req.Embedding.Title != "T" || req.Model != "text-embedding-004" {
		t.Fatalf("deprecated top-level fields and path model not read: %+v %q", req.Embedding, req.Model)
	}
}

func TestGeminiDecodeEmbedContentMultimodalIsOneInput(t *testing.T) {
	body := []byte(`{"content": {"parts": [{"text": "describe"}, {"inlineData": {"mimeType": "image/png", "data": "aW1n"}}, {"fileData": {"mimeType": "audio/mp3", "fileUri": "gs://b/a.mp3"}}]}}`)
	req, err := NewAdapter().DecodeRequest(body, embedHeaders("/v1beta/models/gemini-embedding-2:embedContent"))
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	inputs := req.Embedding.Inputs
	if len(inputs) != 1 || len(inputs[0].Parts) != 3 {
		t.Fatalf("one Content must be one input with three parts: %+v", inputs)
	}
	if img := inputs[0].Parts[1]; img.Type != canonical.ContentTypeImage || img.Image.Data != "aW1n" || img.Image.MediaType != "image/png" {
		t.Fatalf("image part = %+v", img)
	}
	if audio := inputs[0].Parts[2]; audio.Type != canonical.ContentTypeDocument || audio.Document.URL != "gs://b/a.mp3" {
		t.Fatalf("audio part = %+v", audio)
	}
}

func TestGeminiDecodeBatchEmbedContentsReadsRequests(t *testing.T) {
	body := []byte(`{"requests": [
		{"model": "models/m", "content": {"parts": [{"text": "a"}]}, "embedContentConfig": {"taskType": "RETRIEVAL_QUERY"}},
		{"model": "models/m", "content": {"parts": [{"text": "b"}, {"text": "c"}]}, "embedContentConfig": {"taskType": "RETRIEVAL_QUERY"}}
	]}`)
	req, err := NewAdapter().DecodeRequest(body, embedHeaders("/v1beta/models/m:batchEmbedContents"))
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.OperationID != "embedding.batch_create" {
		t.Fatalf("op = %q", req.OperationID)
	}
	if got := req.Embedding.TextInputs(); !reflect.DeepEqual(got, []string{"a", "b\nc"}) {
		t.Fatalf("requests[] must be one input each: %q", got)
	}
	if req.Embedding.InputType != canonical.EmbeddingInputQuery {
		t.Fatalf("input type = %q", req.Embedding.InputType)
	}
}

func TestGeminiDecodeEmbedContentUnknownFieldsAudited(t *testing.T) {
	body := []byte(`{"model": "m", "content": {"parts": [{"text": "x"}]}, "vendor_specific": {"foo": "bar"}, "experimental_flag": true}`)
	req, err := NewAdapter().DecodeRequest(body, embedHeaders("/v1beta/models/m:embedContent"))
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	names := map[string]bool{}
	for _, u := range req.UnknownFields {
		names[u.WireName] = true
		if u.EndpointType != "embedding" {
			t.Fatalf("metadata = %+v", u)
		}
	}
	if len(req.UnknownFields) != 2 || !names["vendor_specific"] || !names["experimental_flag"] {
		t.Fatalf("unknown fields = %+v", req.UnknownFields)
	}
}

func bound(t *testing.T, key string) protocol.Adapter {
	t.Helper()
	adapter, err := NewAdapter().ForEndpoint(key)
	if err != nil {
		t.Fatal(err)
	}
	return adapter
}

func TestGeminiEncodeEmbedContentWritesConfigWithoutRole(t *testing.T) {
	dims := 256
	req := &canonical.Request{Model: "gemini-embedding-001", Embedding: &canonical.EmbeddingRequest{
		Inputs:     canonical.TextEmbeddingInputs("hello"),
		InputType:  canonical.EmbeddingInputQuery,
		Dimensions: &dims,
	}}
	body, err := bound(t, "google.embedding.create").EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"model":              "models/gemini-embedding-001",
		"content":            map[string]any{"parts": []any{map[string]any{"text": "hello"}}},
		"embedContentConfig": map[string]any{"taskType": "RETRIEVAL_QUERY", "outputDimensionality": float64(256)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("encoded = %s", body)
	}
	if strings.Contains(string(body), `"role"`) {
		t.Fatalf("embedContent must not carry an empty role: %s", body)
	}
}

func TestGeminiEncodeBatchForSeveralInputs(t *testing.T) {
	req := &canonical.Request{Model: "m", Embedding: &canonical.EmbeddingRequest{Inputs: canonical.TextEmbeddingInputs("a", "b")}}
	body, err := bound(t, "google.embedding.batch_create").EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	if n := len(gjsonArray(t, body, "requests")); n != 2 {
		t.Fatalf("requests = %d, want 2: %s", n, body)
	}
	if _, err := bound(t, "google.embedding.create").EncodeRequest(req); err == nil {
		t.Fatal("embedContent takes one input; two inputs must be split by the executor")
	}

	body, err = NewAdapter().EncodeRequest(req)
	if err != nil || !strings.Contains(string(body), `"requests"`) {
		t.Fatalf("unbound encode = %s, %v", body, err)
	}
}

func gjsonArray(t *testing.T, body []byte, path string) []any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatal(err)
	}
	arr, _ := doc[path].([]any)
	return arr
}

func TestGeminiEmbeddingTwoTaskBecomesTextPrefix(t *testing.T) {
	req := &canonical.Request{Model: "gemini-embedding-2", Embedding: &canonical.EmbeddingRequest{
		Inputs:    canonical.TextEmbeddingInputs("what is rust"),
		InputType: canonical.EmbeddingInputQuery,
	}}
	body, err := bound(t, "google.embedding.create").EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	if !strings.Contains(string(body), `"text":"task: search result | query: what is rust"`) || strings.Contains(string(body), "taskType") {
		t.Fatalf("encoded = %s", body)
	}
	found := false
	for _, audit := range req.FieldAudit {
		if audit.Kind == "transformed" && audit.WirePath == "$.task_type" {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing transformed audit: %+v", req.FieldAudit)
	}
}

func TestGeminiEmbeddingResponsesDecode(t *testing.T) {
	single := []byte(`{"embedding":{"values":[0.1,0.2]},"usageMetadata":{"promptTokenCount":5,"promptTokenDetails":[{"modality":"TEXT","tokenCount":3},{"modality":"IMAGE","tokenCount":2}]}}`)
	resp, err := protocol.DecodeResponseFor(bound(t, "google.embedding.create"), "embedding.create", single, nil)
	if err != nil {
		t.Fatalf("decode single: %v", err)
	}
	if len(resp.Embedding.Vectors) != 1 || resp.Usage.InputTokens != 5 || resp.Usage.ImageInputTokens != 2 {
		t.Fatalf("single response = %+v usage=%+v", resp.Embedding, resp.Usage)
	}
	batch := []byte(`{"embeddings":[{"values":[1]},{"values":[2]}],"usageMetadata":{"promptTokenCount":4}}`)
	resp, err = protocol.DecodeResponseFor(bound(t, "google.embedding.batch_create"), "embedding.batch_create", batch, nil)
	if err != nil {
		t.Fatalf("decode batch: %v", err)
	}
	if len(resp.Embedding.Vectors) != 2 || resp.Embedding.Vectors[1].Index != 1 || resp.Usage.InputTokens != 4 {
		t.Fatalf("batch response = %+v", resp.Embedding)
	}
}

func TestGeminiEmbeddingDecodeEncodeRoundTrip(t *testing.T) {
	original := []byte(`{"model":"models/gemini-embedding-001","content":{"parts":[{"text":"hello"}]},"embedContentConfig":{"taskType":"SEMANTIC_SIMILARITY","title":"doc","outputDimensionality":512}}`)
	req, err := NewAdapter().DecodeRequest(original, embedHeaders("/v1beta/models/gemini-embedding-001:embedContent"))
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	rewritten, err := bound(t, "google.embedding.create").EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var got, want map[string]any
	if err := json.Unmarshal(rewritten, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(original, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round-trip diff:\ngot:  %v\nwant: %v", got, want)
	}
}

func TestGeminiForEndpointBindsOnlyEmbeddingEndpoints(t *testing.T) {
	if _, ok := bound(t, "google.embedding.create").(*embedrerank.BoundAdapter); !ok {
		t.Fatal("embedding endpoints bind to the embedrerank adapter")
	}
	if _, ok := bound(t, "google.conversation.gemini_generate_content.create").(*Adapter); !ok {
		t.Fatal("conversation endpoints keep the gemini adapter")
	}
}
