package openaicompat

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func embeddingHeaders() http.Header {
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1/embeddings")
	return headers
}

func TestOpenAICompatDecodeEmbeddingStringInput(t *testing.T) {
	body := []byte(`{"model":"text-embedding-3-large","input":"hello world","encoding_format":"float","dimensions":256,"user":"u-1"}`)
	req, err := NewAdapter().DecodeRequest(body, embeddingHeaders())
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.OperationID != "embedding.create" || req.InboundEndpointType != "embedding" || req.Model != "text-embedding-3-large" {
		t.Fatalf("operation/endpoint/model = %q/%q/%q", req.OperationID, req.InboundEndpointType, req.Model)
	}
	emb := req.Embedding
	if len(emb.Inputs) != 1 || emb.Inputs[0].Text() != "hello world" {
		t.Fatalf("Inputs = %+v", emb.Inputs)
	}
	if emb.WireEncoding != canonical.EmbeddingWireFloat || emb.User != "u-1" || emb.Dimensions == nil || *emb.Dimensions != 256 {
		t.Fatalf("scalar fields = %+v", emb)
	}
}

func TestOpenAICompatDecodeEmbeddingStringArrayInput(t *testing.T) {
	req, err := NewAdapter().DecodeRequest([]byte(`{"model":"m","input":["a","b","c"]}`), embeddingHeaders())
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	emb := req.Embedding
	if got := emb.TextInputs(); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("inputs = %q", got)
	}
	if emb.Dimensions != nil {
		t.Fatalf("Dimensions = %v, want nil (not set)", emb.Dimensions)
	}
}

func TestOpenAICompatDecodeEmbeddingTokenInputs(t *testing.T) {
	req, err := NewAdapter().DecodeRequest([]byte(`{"model":"m","input":[123,456,789]}`), embeddingHeaders())
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if inputs := req.Embedding.Inputs; len(inputs) != 1 || !reflect.DeepEqual(inputs[0].TokenIDs, []int64{123, 456, 789}) {
		t.Fatalf("token input = %+v", inputs)
	}
	req, err = NewAdapter().DecodeRequest([]byte(`{"model":"m","input":[[1,2],[3]]}`), embeddingHeaders())
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if inputs := req.Embedding.Inputs; len(inputs) != 2 || !reflect.DeepEqual(inputs[1].TokenIDs, []int64{3}) {
		t.Fatalf("token inputs = %+v", inputs)
	}
}

func TestOpenAICompatDecodeEmbeddingUnknownFieldsAudited(t *testing.T) {
	req, err := NewAdapter().DecodeRequest([]byte(`{"model":"m","input":"x","unknown_field":42,"vendor_x":{"k":"v"}}`), embeddingHeaders())
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.UnknownFields) != 2 {
		t.Fatalf("UnknownFields = %+v, want 2", req.UnknownFields)
	}
	names := map[string]bool{}
	for _, u := range req.UnknownFields {
		names[u.WireName] = true
		if u.EndpointType != "embedding" || u.Operation != "embedding.create" {
			t.Fatalf("UnknownField metadata = %+v", u)
		}
	}
	if !names["unknown_field"] || !names["vendor_x"] {
		t.Fatalf("UnknownFields missing names: %+v", names)
	}
}

func TestOpenAICompatDecodeEmbeddingPresenceMarksRecorded(t *testing.T) {
	req, err := NewAdapter().DecodeRequest([]byte(`{"model":"m","input":"x","dimensions":0,"encoding_format":""}`), embeddingHeaders())
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if !req.Presence.ContainsKind("embedding.dimensions", canonical.PresenceKindZero) {
		t.Fatal("explicit dimensions=0 must be recorded")
	}
	if !req.Presence.ContainsKind("embedding.encoding_format", canonical.PresenceKindEmptyString) {
		t.Fatal(`explicit encoding_format="" must be recorded`)
	}
}

func TestOpenAICompatBodyFirstDetectionEvenWithoutPath(t *testing.T) {
	req, err := NewAdapter().DecodeRequest([]byte(`{"model":"m","input":"hi","dimensions":1536}`), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.OperationID != "embedding.create" {
		t.Fatalf("operationID = %q, want embedding.create (body-first fallback)", req.OperationID)
	}
}

func TestOpenAICompatEncodeEmbeddingRequest(t *testing.T) {
	dims := 1024
	req := &canonical.Request{
		Model: "text-embedding-3-large",
		Embedding: &canonical.EmbeddingRequest{
			Inputs:     canonical.TextEmbeddingInputs("hello"),
			Dimensions: &dims,
			User:       "u-1",
		},
	}
	body, err := NewAdapter().EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("encoded body not JSON: %v; body=%s", err, body)
	}
	want := map[string]any{"model": "text-embedding-3-large", "input": "hello", "dimensions": float64(1024), "user": "u-1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("encoded = %v, want %v", got, want)
	}
	req.Embedding.Inputs = canonical.TextEmbeddingInputs("a", "b")
	body, err = NewAdapter().EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	if !strings.Contains(string(body), `"input":["a","b"]`) {
		t.Fatalf("array input not encoded: %s", body)
	}
	req.Embedding.Inputs = []canonical.EmbeddingInput{{TokenIDs: []int64{123, 456}}}
	body, err = NewAdapter().EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	if !strings.Contains(string(body), `"input":[123,456]`) {
		t.Fatalf("token input not encoded: %s", body)
	}
}

func TestOpenAICompatEmbeddingDecodeEncodeRoundTrip(t *testing.T) {
	original := []byte(`{"model":"text-embedding-3-large","input":"hello","encoding_format":"base64","dimensions":512,"user":"u"}`)
	a := NewAdapter()
	req, err := a.DecodeRequest(original, embeddingHeaders())
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	rewritten, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var got, want map[string]any
	if err := json.Unmarshal(rewritten, &got); err != nil {
		t.Fatalf("rewritten not JSON: %v; body=%s", err, rewritten)
	}
	if err := json.Unmarshal(original, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round-trip diff:\ngot:  %v\nwant: %v", got, want)
	}
}

func TestOpenAICompatEmbeddingEncodeMissingSubrequestErrors(t *testing.T) {
	_, err := NewAdapter().EncodeRequest(&canonical.Request{Model: "m", OperationID: "embedding.create"})
	if err == nil || !strings.Contains(err.Error(), "Embedding") {
		t.Fatalf("EncodeRequest without Embedding = %v, want an error naming Embedding", err)
	}
}

func TestOpenAICompatEmbeddingResponseDecodeAndEncode(t *testing.T) {
	body := []byte(`{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.5,-1]},{"object":"embedding","index":1,"embedding":"AAAAPwAAgL8="}],"model":"text-embedding-3-small","usage":{"prompt_tokens":7,"total_tokens":7}}`)
	resp, err := NewAdapter().DecodeOperationResponse("embedding.create", body, nil)
	if err != nil {
		t.Fatalf("DecodeOperationResponse: %v", err)
	}
	if resp.Resource.OperationID != "embedding.create" || resp.Model != "text-embedding-3-small" || resp.Usage.InputTokens != 7 {
		t.Fatalf("response = %+v", resp)
	}
	if resp.Embedding == nil || len(resp.Embedding.Vectors) != 2 {
		t.Fatalf("vectors = %+v", resp.Embedding)
	}
	if !reflect.DeepEqual(resp.Embedding.Vectors[1].Float, []float32{0.5, -1}) {
		t.Fatalf("base64 vector = %v, want the same values as the float vector", resp.Embedding.Vectors[1].Float)
	}
	encoded, err := NewAdapter().EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if got["object"] != "list" || got["model"] != "text-embedding-3-small" || len(got["data"].([]any)) != 2 {
		t.Fatalf("encoded = %s", encoded)
	}
	facts, handled, err := NewAdapter().ReadOperationResponseFacts("embedding.create", body, nil)
	if err != nil || !handled || !facts.Shallow || facts.Usage.InputTokens != resp.Usage.InputTokens {
		t.Fatalf("facts = %+v handled=%v err=%v; want the same usage as the full decode", facts, handled, err)
	}
}
