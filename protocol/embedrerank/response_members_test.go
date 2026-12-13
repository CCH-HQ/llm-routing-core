// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func responseLossy(resp *canonical.Response, path string) bool {
	for _, entry := range resp.FieldAudit {
		if entry.Direction == "response" && entry.Kind == auditLossy && entry.WirePath == path {
			return true
		}
	}
	return false
}

func TestPropertyDashScopeEmbeddingTypeIsCarriedOrAudited(t *testing.T) {
	upstream := mustEndpoint(t, "dashscope.embedding.create~multimodal")
	clients := []string{"dashscope.embedding.create~multimodal", "openai.embedding.create", "cohere.embedding.create", "google.embedding.batch_create", "voyage.embedding.create~multimodal"}
	kinds := []string{"", "text", "image", "video", "multi_images", "fusion", "vl"}
	rapid.Check(t, func(rt *rapid.T) {
		client := mustEndpoint(t, rapid.SampledFrom(clients).Draw(rt, "client"))
		n := rapid.IntRange(1, 5).Draw(rt, "vectors")
		sent := make([]string, n)
		embeddings := make([]map[string]any, n)
		found := false
		for i := range embeddings {
			sent[i] = rapid.SampledFrom(kinds).Draw(rt, fmt.Sprintf("type_%d", i))
			embeddings[i] = map[string]any{"index": i, "embedding": []float32{float32(i), 0.5}}
			if sent[i] != "" {
				embeddings[i]["type"] = sent[i]
				found = true
			}
		}
		body := mustJSON(t, map[string]any{"output": map[string]any{"embeddings": embeddings}, "usage": map[string]any{"input_tokens": 3, "total_tokens": 3}, "request_id": "q"})
		resp, err := upstream.DecodeResponse(body)
		if err != nil {
			rt.Fatalf("decode: %v", err)
		}
		out, err := client.EncodeResponse(resp)
		if err != nil {
			rt.Fatalf("%s: encode: %v", client.Key, err)
		}
		const path = "$.output.embeddings[].type"
		if client.Key == upstream.Key {
			for i, item := range gjson.GetBytes(out, "output.embeddings").Array() {
				if item.Get("type").Str != sent[i] || item.Get("type").Exists() != (sent[i] != "") {
					rt.Fatalf("embedding %d type = %s, the upstream sent %q: %s", i, item.Get("type").Raw, sent[i], out)
				}
			}
			if responseLossy(resp, path) {
				rt.Fatalf("the member is carried, nothing is lost: %+v", resp.FieldAudit)
			}
			return
		}
		if strings.Contains(string(out), `"type":`) {
			rt.Fatalf("%s has no type member: %s", client.Key, out)
		}
		if responseLossy(resp, path) != found {
			rt.Fatalf("%s: lossy audit = %v for upstream types %q", client.Key, responseLossy(resp, path), sent)
		}
	})
}

func TestJinaTokenizedInputIsCarriedOrAudited(t *testing.T) {
	const wire = `{"object":"list","data":[{"object":"embeddings","index":0,"embeddings":[[0.5,0.25],[1,0]],"tokenized_input":["tea","pot"]}],"model":"jina-embeddings-v4","usage":{"total_tokens":2,"prompt_tokens":2}}`
	jina := mustEndpoint(t, "jina.embedding.create")
	resp, err := jina.DecodeResponse([]byte(wire))
	if err != nil {
		t.Fatal(err)
	}
	out, err := jina.EncodeResponse(resp)
	if err != nil {
		t.Fatal(err)
	}
	if got := gjson.GetBytes(out, "data.0.tokenized_input").Raw; got != `["tea","pot"]` || len(gjson.GetBytes(out, "data.0.embeddings").Array()) != 2 {
		t.Fatalf("tokenized_input must reach a Jina client: %s", out)
	}

	if got := gjson.GetBytes(out, "data.0.object").Str; got != "embeddings" {
		t.Fatalf("a multi-vector item has object %q, want embeddings: %s", got, out)
	}
	if responseLossy(resp, "$.data[].tokenized_input") {
		t.Fatalf("nothing is lost for a Jina client: %+v", resp.FieldAudit)
	}
	resp, err = jina.DecodeResponse([]byte(wire))
	if err != nil {
		t.Fatal(err)
	}
	resp.Embedding.Vectors[0].Float = []float32{0.5}
	out, err = mustEndpoint(t, "ark.embedding.create~multimodal").EncodeResponse(resp)
	if err != nil {
		t.Fatal(err)
	}
	if gjson.GetBytes(out, "data.tokenized_input").Exists() || len(gjson.GetBytes(out, "data.multi_embedding").Array()) != 2 || !responseLossy(resp, "$.data[].tokenized_input") {
		t.Fatalf("Ark has no member for the tokens: %s %+v", out, resp.FieldAudit)
	}
}

func TestPropertyCohereRelevantSpansAreCarriedOrAudited(t *testing.T) {
	upstream := mustEndpoint(t, "cohere.rerank.create")
	clients := []string{"cohere.rerank.create", "cohere.rerank.create~v1", "jina.rerank.create", "voyage.rerank.create", "dashscope.rerank.create", "tei.rerank.create"}
	rapid.Check(t, func(rt *rapid.T) {
		client := mustEndpoint(t, rapid.SampledFrom(clients).Draw(rt, "client"))
		n := rapid.IntRange(1, 5).Draw(rt, "documents")
		results := make([]map[string]any, n)
		want := make([]string, n)
		found := false
		for i := range results {
			results[i] = map[string]any{"index": i, "relevance_score": 1 - float64(i)/8}
			if !rapid.Bool().Draw(rt, fmt.Sprintf("has_spans_%d", i)) {
				continue
			}
			spans := make([]map[string]any, rapid.IntRange(0, 3).Draw(rt, fmt.Sprintf("spans_%d", i)))
			for j := range spans {
				start := rapid.IntRange(0, 200).Draw(rt, fmt.Sprintf("start_%d_%d", i, j))
				spans[j] = map[string]any{"start": start, "end": start + rapid.IntRange(1, 80).Draw(rt, fmt.Sprintf("len_%d_%d", i, j)), "score": float64(rapid.IntRange(0, 100).Draw(rt, fmt.Sprintf("score_%d_%d", i, j))) / 100}
			}
			results[i]["relevant_spans"] = spans
			want[i] = string(mustJSON(t, spans))
			found = true
		}
		resp, err := upstream.DecodeResponse(mustJSON(t, map[string]any{"id": "r", "results": results, "meta": map[string]any{"billed_units": map[string]any{"search_units": 1}}}))
		if err != nil {
			rt.Fatalf("decode: %v", err)
		}
		out, err := client.EncodeResponse(resp)
		if err != nil {
			rt.Fatalf("%s: encode: %v", client.Key, err)
		}
		const path = "$.results[].relevant_spans"
		if client.Key == upstream.Key {
			for _, item := range gjson.GetBytes(out, "results").Array() {
				i := item.Get("index").Int()
				got := item.Get("relevant_spans")
				if want[i] == "" && got.Exists() {
					rt.Fatalf("document %d has no spans upstream: %s", i, out)
				}
				if want[i] != "" && !sameJSONValue(got.Raw, want[i]) {
					rt.Fatalf("document %d spans = %s, the upstream sent %s", i, got.Raw, want[i])
				}
			}
			if responseLossy(resp, path) {
				rt.Fatalf("the member is carried, nothing is lost: %+v", resp.FieldAudit)
			}
			return
		}
		if strings.Contains(string(out), "relevant_spans") {
			rt.Fatalf("%s has no relevant_spans member: %s", client.Key, out)
		}
		if responseLossy(resp, path) != found {
			rt.Fatalf("%s: lossy audit = %v, spans upstream = %v", client.Key, responseLossy(resp, path), found)
		}
	})
}

func sameJSONValue(a, b string) bool {
	return fmt.Sprint(gjson.Parse(a).Value()) == fmt.Sprint(gjson.Parse(b).Value())
}
