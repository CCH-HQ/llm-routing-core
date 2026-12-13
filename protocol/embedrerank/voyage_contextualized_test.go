// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

const contextualizedKey = "voyage.embedding.create~contextualized"

var benignTexts = []string{
	"a ceramic teapot on the shelf", "a brass lamp by the window", "a paper book about tides",
	"a wooden chair in the hall", "a wool blanket on the sofa", "a glass jar of marbles",
}

func embeddingEndpoints(t testing.TB) []string {
	t.Helper()
	var out []string
	for _, key := range EndpointKeys() {
		ep := catalog.MustEndpoint(key)
		if ep.EndpointType == "embedding" && ep.VersionOf == nil {
			out = append(out, key)
		}
	}
	sort.Strings(out)
	return out
}

func textModelFor(key string) string {
	switch key {
	case "google.embedding.create~vertex_predict":
		return "text-embedding-005"
	case "siliconflow.embedding.create":
		return "Qwen/Qwen3-Embedding-8B"
	}
	return "sample-embedding-model"
}

func drawTexts(rt *rapid.T, label string, minN, maxN int) []string {
	n := rapid.IntRange(minN, maxN).Draw(rt, label+"_count")
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s %d", rapid.SampledFrom(benignTexts).Draw(rt, fmt.Sprintf("%s_%d", label, i)), i)
	}
	return out
}

func callsWithin(ep *Endpoint, req *canonical.Request) []*canonical.Request {
	limit := ep.MaxInputsPerCall(req.Model)
	inputs := req.Embedding.Inputs
	if limit <= 0 || len(inputs) <= limit || req.Embedding.ContextualChunks() {
		return []*canonical.Request{req}
	}
	var out []*canonical.Request
	for start := 0; start < len(inputs); start += limit {
		emb := *req.Embedding
		emb.Inputs = slices.Clone(inputs[start:min(start+limit, len(inputs))])
		emb.ChunkGroups = nil
		out = append(out, &canonical.Request{Model: req.Model, Embedding: &emb})
	}
	return out
}

func nestedSingles(texts []string) [][]string {
	out := make([][]string, len(texts))
	for i, text := range texts {
		out[i] = []string{text}
	}
	return out
}

func mustJSON(t testing.TB, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func refusedWithFailover(err error) bool {
	ae, _ := routingerr.As(err)
	return ae != nil && ae.Kind == routingerr.KindUnprocessable && ae.AllowFailover != nil && *ae.AllowFailover
}

func TestPropertyContextualizedSingleChunkListsConvertToEveryEmbeddingEndpoint(t *testing.T) {
	client := mustEndpoint(t, contextualizedKey)
	targets := embeddingEndpoints(t)
	rapid.Check(t, func(rt *rapid.T) {
		texts := drawTexts(rt, "text", 1, 7)
		target := mustEndpoint(t, rapid.SampledFrom(targets).Draw(rt, "target"))
		body := mustJSON(t, map[string]any{"inputs": nestedSingles(texts), "model": "voyage-context-3"})
		req := &canonical.Request{}
		if err := client.DecodeRequest(body, req); err != nil {
			rt.Fatalf("decode: %v", err)
		}
		req.Model = textModelFor(target.Key)
		if req.Embedding.ContextualChunks() {
			rt.Fatal("single-element lists must not count as contextual chunks")
		}
		var sent []string
		for _, call := range callsWithin(target, req) {
			wire, err := target.EncodeRequest(call)
			if err != nil {
				rt.Fatalf("%s: encode: %v", target.Key, err)
			}
			back := &canonical.Request{}
			if err := target.DecodeRequest(wire, back); err != nil {
				rt.Fatalf("%s: the encoded request does not decode: %v\n%s", target.Key, err, wire)
			}
			sent = append(sent, back.Embedding.TextInputs()...)
		}
		if !reflect.DeepEqual(sent, texts) {
			rt.Fatalf("%s received %q, the client sent %q", target.Key, sent, texts)
		}

		result := &canonical.EmbeddingResult{}
		for i := range texts {
			result.Vectors = append(result.Vectors, canonical.EmbeddingVector{Index: i, Float: []float32{float32(i), 0.5}})
		}
		if err := AlignVectorsWithInputs(req.Embedding, result); err != nil {
			rt.Fatalf("align: %v", err)
		}
		out, err := client.EncodeResponse(&canonical.Response{Model: "voyage-context-3", Embedding: result, Usage: canonical.Usage{InputTokens: 17}})
		if err != nil {
			rt.Fatalf("encode response: %v", err)
		}
		root := gjson.ParseBytes(out)
		docs := root.Get("data").Array()
		if len(docs) != len(texts) || root.Get("object").Str != "list" || root.Get("usage.total_tokens").Int() != 17 {
			rt.Fatalf("response = %s", out)
		}
		for i, doc := range docs {
			chunks := doc.Get("data").Array()
			if doc.Get("index").Int() != int64(i) || doc.Get("object").Str != "list" || len(chunks) != 1 ||
				chunks[0].Get("index").Int() != 0 || chunks[0].Get("object").Str != "embedding" ||
				chunks[0].Get("embedding.0").Float() != float64(i) {
				rt.Fatalf("document %d = %s", i, doc.Raw)
			}
		}
	})
}

func TestPropertyEmbeddingRequestsConvertToContextualizedAsSingleChunkLists(t *testing.T) {
	upstream := mustEndpoint(t, contextualizedKey)

	documented := keySet("inputs", "model", "input_type", "output_dimension", "output_dtype", "encoding_format",
		"enable_auto_chunking", "chunk_size", "chunk_overlap")
	clients := embeddingEndpoints(t)
	rapid.Check(t, func(rt *rapid.T) {
		clientKey := rapid.SampledFrom(clients).Draw(rt, "client")
		client := mustEndpoint(t, clientKey)
		texts := drawTexts(rt, "text", 1, 5)
		if limit := client.MaxInputsPerCall(textModelFor(clientKey)); limit > 0 && len(texts) > limit {
			texts = texts[:limit]
		}
		seed := &canonical.Request{Model: textModelFor(clientKey), Embedding: &canonical.EmbeddingRequest{Inputs: canonical.TextEmbeddingInputs(texts...)}}
		body, err := client.EncodeRequest(seed)
		if err != nil {
			rt.Fatalf("%s: seed: %v", clientKey, err)
		}
		req := &canonical.Request{}
		if err := client.DecodeRequest(body, req); err != nil {
			rt.Fatalf("%s: decode: %v", clientKey, err)
		}
		req.Model = "voyage-context-3"
		wire, err := upstream.EncodeRequest(req)
		if err != nil {
			rt.Fatalf("%s → contextualized: %v", clientKey, err)
		}
		var got struct {
			Inputs [][]string `json:"inputs"`
			Model  string     `json:"model"`
		}
		if err := json.Unmarshal(wire, &got); err != nil {
			rt.Fatalf("upstream body: %v\n%s", err, wire)
		}
		if !reflect.DeepEqual(got.Inputs, nestedSingles(texts)) || got.Model != "voyage-context-3" {
			rt.Fatalf("%s → contextualized body = %s", clientKey, wire)
		}
		gjson.ParseBytes(wire).ForEach(func(key, _ gjson.Result) bool {
			if !documented[key.Str] {
				rt.Fatalf("%s → contextualized writes the undocumented key %q: %s", clientKey, key.Str, wire)
			}
			return true
		})

		docs := make([]map[string]any, len(texts))
		for i := range texts {
			docs[len(texts)-1-i] = map[string]any{"object": "list", "index": i, "data": []map[string]any{
				{"object": "embedding", "index": 0, "embedding": []float64{float64(i) + 0.25, 1}},
			}}
		}
		resp, err := upstream.DecodeResponse(mustJSON(t, map[string]any{"object": "list", "data": docs, "model": "voyage-context-3", "usage": map[string]any{"total_tokens": 9}}))
		if err != nil {
			rt.Fatalf("decode response: %v", err)
		}
		if err := AlignVectorsWithInputs(req.Embedding, resp.Embedding); err != nil {
			rt.Fatalf("align: %v", err)
		}
		if len(resp.Embedding.Vectors) != len(texts) || resp.Usage.InputTokens != 9 {
			rt.Fatalf("decoded = %+v", resp.Embedding)
		}
		for i, v := range resp.Embedding.Vectors {
			if v.Index != i || v.Float[0] != float32(i)+0.25 {
				rt.Fatalf("vector %d = %+v", i, v)
			}
		}
		if _, err := client.EncodeResponse(resp); err != nil {
			rt.Fatalf("%s: encode response: %v", clientKey, err)
		}
	})
}

func TestPropertyContextualChunksAreNeverConvertedToIndependentEmbeddings(t *testing.T) {
	client := mustEndpoint(t, contextualizedKey)
	targets := embeddingEndpoints(t)
	rapid.Check(t, func(rt *rapid.T) {
		docs := rapid.IntRange(1, 4).Draw(rt, "documents")
		multi := rapid.IntRange(0, docs-1).Draw(rt, "multi_chunk_document")
		lists := make([][]string, docs)
		var groups []int
		for d := range lists {
			minChunks := 1
			if d == multi {
				minChunks = 2
			}
			lists[d] = drawTexts(rt, fmt.Sprintf("doc_%d", d), minChunks, 4)
			groups = append(groups, len(lists[d]))
		}
		body := mustJSON(t, map[string]any{"inputs": lists, "model": "voyage-context-3", "input_type": "document"})
		for _, key := range targets {
			req := &canonical.Request{}
			if err := client.DecodeRequest(body, req); err != nil {
				rt.Fatalf("decode: %v", err)
			}
			req.Model = textModelFor(key)
			wire, err := mustEndpoint(t, key).EncodeRequest(req)
			if key != contextualizedKey {
				if !refusedWithFailover(err) {
					rt.Fatalf("%s must refuse contextual chunks with a 422 that allows failover, got %v\n%s", key, err, wire)
				}
				continue
			}
			if err != nil {
				rt.Fatalf("contextualized → contextualized: %v", err)
			}
			var got struct {
				Inputs [][]string `json:"inputs"`
			}
			if err := json.Unmarshal(wire, &got); err != nil || !reflect.DeepEqual(got.Inputs, lists) {
				rt.Fatalf("re-encoded inputs = %s (%v), want %v", wire, err, lists)
			}
			result := &canonical.EmbeddingResult{ChunkGroups: groups}
			for i := range req.Embedding.Inputs {
				result.Vectors = append(result.Vectors, canonical.EmbeddingVector{Index: i, Float: []float32{float32(i)}})
			}
			if err := AlignVectorsWithInputs(req.Embedding, result); err != nil {
				rt.Fatalf("align: %v", err)
			}
			out, err := client.EncodeResponse(&canonical.Response{Model: "voyage-context-3", Embedding: result})
			if err != nil {
				rt.Fatalf("encode response: %v", err)
			}
			next := 0
			for d, doc := range gjson.GetBytes(out, "data").Array() {
				chunks := doc.Get("data").Array()
				if len(chunks) != groups[d] || doc.Get("index").Int() != int64(d) {
					rt.Fatalf("document %d = %s", d, doc.Raw)
				}
				for c, chunk := range chunks {
					if chunk.Get("index").Int() != int64(c) || chunk.Get("embedding.0").Int() != int64(next) {
						rt.Fatalf("document %d chunk %d = %s", d, c, chunk.Raw)
					}
					next++
				}
			}
		}
	})
}

func TestServerChunkingStaysOnTheContextualizedEndpoint(t *testing.T) {
	client := mustEndpoint(t, contextualizedKey)
	body := `{"inputs":["a long manual about ceramic teapots","a long manual about brass lamps"],"input_type":"document","model":"voyage-context-4","enable_auto_chunking":true,"chunk_size":512,"chunk_overlap":0}`
	for _, key := range embeddingEndpoints(t) {
		req := decodeReq(t, contextualizedKey, body)
		req.Model = textModelFor(key)
		_, err := mustEndpoint(t, key).EncodeRequest(req)
		if key != contextualizedKey {
			if !refusedWithFailover(err) {
				t.Fatalf("%s must refuse server-side chunking, got %v", key, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		req.Model = "voyage-context-4"
		wire, err := client.EncodeRequest(req)
		if err != nil {
			t.Fatal(err)
		}
		sameJSON(t, wire, body)
	}

	req := decodeReq(t, contextualizedKey, body)
	resp, err := client.DecodeResponse([]byte(`{"data":[{"index":0,"data":[{"index":0,"embedding":[1],"text":"a"},{"index":1,"embedding":[2],"text":"b"}]},{"index":1,"data":[{"index":0,"embedding":[3],"text":"c"}]}],"model":"voyage-context-4","usage":{"total_tokens":100}}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := AlignVectorsWithInputs(req.Embedding, resp.Embedding); err != nil {
		t.Fatalf("server-chunked vectors must be accepted: %v", err)
	}
	if !reflect.DeepEqual(resp.Embedding.ChunkGroups, []int{2, 1}) {
		t.Fatalf("groups = %v", resp.Embedding.ChunkGroups)
	}
}

func TestPropertyVectorsAlignWithInputs(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(rt, "inputs")
		req := &canonical.EmbeddingRequest{Inputs: canonical.TextEmbeddingInputs(make([]string, n)...)}
		order := rapid.Permutation(func() []int {
			out := make([]int, n)
			for i := range out {
				out[i] = i
			}
			return out
		}()).Draw(rt, "order")
		result := &canonical.EmbeddingResult{}
		for _, index := range order {
			result.Vectors = append(result.Vectors, canonical.EmbeddingVector{Index: index, Float: []float32{float32(index)}})
		}
		if err := AlignVectorsWithInputs(req, result); err != nil {
			rt.Fatalf("a permutation must align: %v", err)
		}
		for i, v := range result.Vectors {
			if v.Index != i || v.Float[0] != float32(i) {
				rt.Fatalf("vector %d = %+v after alignment", i, v)
			}
		}
		broken := &canonical.EmbeddingResult{Vectors: slices.Clone(result.Vectors)}
		switch rapid.SampledFrom([]string{"missing", "extra", "duplicate", "out_of_range"}).Draw(rt, "defect") {
		case "missing":
			broken.Vectors = broken.Vectors[:n-1]
		case "extra":
			broken.Vectors = append(broken.Vectors, canonical.EmbeddingVector{Index: n})
		case "duplicate":
			if n == 1 {
				broken.Vectors = append(broken.Vectors, broken.Vectors[0])
			} else {
				broken.Vectors[n-1].Index = 0
			}
		case "out_of_range":
			broken.Vectors[0].Index = n + rapid.IntRange(0, 5).Draw(rt, "beyond")
		}
		if err := AlignVectorsWithInputs(req, broken); err == nil {
			rt.Fatalf("vectors %+v must not align with %d inputs", broken.Vectors, n)
		}
	})
}

func TestContextualizedVectorGroupsMustMatchTheRequest(t *testing.T) {
	req := decodeReq(t, contextualizedKey, `{"inputs":[["a teapot","a lamp"],["a book"]],"model":"voyage-context-3"}`).Embedding
	vectors := func() []canonical.EmbeddingVector {
		return []canonical.EmbeddingVector{{Index: 0}, {Index: 1}, {Index: 2}}
	}
	if err := AlignVectorsWithInputs(req, &canonical.EmbeddingResult{Vectors: vectors(), ChunkGroups: []int{2, 1}}); err != nil {
		t.Fatal(err)
	}
	if err := AlignVectorsWithInputs(req, &canonical.EmbeddingResult{Vectors: vectors(), ChunkGroups: []int{1, 2}}); err == nil {
		t.Fatal("regrouped vectors must be rejected")
	}
	plain := &canonical.EmbeddingRequest{Inputs: canonical.TextEmbeddingInputs("a teapot", "a lamp")}
	if err := AlignVectorsWithInputs(plain, &canonical.EmbeddingResult{Vectors: vectors()[:2], ChunkGroups: []int{2}}); err == nil {
		t.Fatal("two chunks of one document are not the vectors of two independent inputs")
	}
}

func TestPropertyVoyageBase64CarriesQuantizedBytes(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		key := rapid.SampledFrom([]string{"voyage.embedding.create", contextualizedKey}).Draw(rt, "endpoint")
		dtype := rapid.SampledFrom([]canonical.EmbeddingValueType{
			canonical.EmbeddingValueInt8, canonical.EmbeddingValueUint8, canonical.EmbeddingValueBinary, canonical.EmbeddingValueUbinary,
		}).Draw(rt, "dtype")
		raw := rapid.SliceOfN(rapid.Byte(), 1, 16).Draw(rt, "bytes")
		v := canonical.EmbeddingVector{}
		signed := make([]int8, len(raw))
		for i, b := range raw {
			signed[i] = int8(b)
		}
		switch dtype {
		case canonical.EmbeddingValueInt8:
			v.Int8 = signed
		case canonical.EmbeddingValueBinary:
			v.Binary = signed
		case canonical.EmbeddingValueUint8:
			v.Uint8 = raw
		default:
			v.Ubinary = raw
		}
		result := &canonical.EmbeddingResult{Vectors: []canonical.EmbeddingVector{v}, ValueTypes: []canonical.EmbeddingValueType{dtype}, WireEncoding: canonical.EmbeddingWireBase64}
		out, err := mustEndpoint(t, key).EncodeResponse(&canonical.Response{Model: "voyage-3.5", Embedding: result})
		if err != nil {
			rt.Fatal(err)
		}
		path := "data.0.embedding"
		if key == contextualizedKey {
			path = "data.0.data.0.embedding"
		}
		value := gjson.GetBytes(out, path)
		if value.Type != gjson.String {
			rt.Fatalf("%s %s with base64 must be a string, got %s", key, dtype, value.Raw)
		}
		decoded, err := base64.StdEncoding.DecodeString(value.Str)
		if err != nil || !reflect.DeepEqual(decoded, raw) {
			rt.Fatalf("decoded = %v (%v), want %v", decoded, err, raw)
		}

		result.WireEncoding = ""
		out, err = mustEndpoint(t, key).EncodeResponse(&canonical.Response{Model: "voyage-3.5", Embedding: result})
		if err != nil || !gjson.GetBytes(out, path).IsArray() {
			rt.Fatalf("without base64 the vector must be an array: %s (%v)", out, err)
		}
	})
}

func TestContextualizedRequestFields(t *testing.T) {
	ep := mustEndpoint(t, contextualizedKey)
	dims := 512
	req := &canonical.Request{Model: "voyage-context-3", Embedding: &canonical.EmbeddingRequest{
		Inputs: canonical.TextEmbeddingInputs("a teapot"), InputType: canonical.EmbeddingInputQuery, Dimensions: &dims,
		ValueTypes: []canonical.EmbeddingValueType{canonical.EmbeddingValueInt8}, WireEncoding: canonical.EmbeddingWireBase64,
		Truncate: canonical.EmbeddingTruncateEnd, User: "reader-7",
	}}
	wire, err := ep.EncodeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, wire, `{"inputs":[["a teapot"]],"model":"voyage-context-3","input_type":"query","output_dimension":512,"output_dtype":"int8"}`)
	if !hasAudit(req, auditLossy, "$.truncate") || !hasAudit(req, auditLossy, "$.user") {
		t.Fatalf("audit = %+v", req.FieldAudit)
	}
	float := &canonical.Request{Model: "voyage-context-3", Embedding: &canonical.EmbeddingRequest{
		Inputs: canonical.TextEmbeddingInputs("a teapot"), WireEncoding: canonical.EmbeddingWireBase64, InputType: canonical.EmbeddingInputClustering,
	}}
	wire, err = ep.EncodeRequest(float)
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, wire, `{"inputs":[["a teapot"]],"model":"voyage-context-3","encoding_format":"base64"}`)
	if !hasAudit(float, auditLossy, "$.input_type") {
		t.Fatalf("audit = %+v", float.FieldAudit)
	}
	image := &canonical.Request{Model: "voyage-context-3", Embedding: &canonical.EmbeddingRequest{Inputs: []canonical.EmbeddingInput{
		{Parts: []canonical.ContentBlock{imagePart("https://example.com/teapot.png")}},
	}}}
	if _, err := ep.EncodeRequest(image); func() bool { ae, ok := routingerr.As(err); return !ok || ae.Kind != routingerr.KindUnprocessable }() {
		t.Fatalf("an image input must be refused, got %v", err)
	}
}
