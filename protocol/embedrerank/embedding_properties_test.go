// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func textRequest(texts []string) *canonical.Request {
	return &canonical.Request{Embedding: &canonical.EmbeddingRequest{Inputs: canonical.TextEmbeddingInputs(texts...)}}
}

func clientRequestIn(rt *rapid.T, client *Endpoint, texts []string) *canonical.Request {
	seed := textRequest(texts)
	seed.Model = textModelFor(client.Key)
	body, err := client.EncodeRequest(seed)
	if err != nil {
		rt.Fatalf("%s: seed request: %v", client.Key, err)
	}
	req := &canonical.Request{}
	if err := client.DecodeRequest(body, req); err != nil {
		rt.Fatalf("%s: decode seed request: %v\n%s", client.Key, err, body)
	}
	return req
}

func finishForClient(req *canonical.EmbeddingRequest, result *canonical.EmbeddingResult) error {
	if err := AlignVectorsWithInputs(req, result); err != nil {
		return err
	}
	result.WireEncoding = req.WireEncoding
	result.ValueTypes = slices.Clone(req.ValueTypes)
	if types := req.RequestedValueTypes(); len(types) == 1 {
		return ReinterpretVectors(result, types[0])
	}
	return nil
}

func singleInputEndpoint(ep *Endpoint) bool {
	return ep.MaxInputsPerCall(textModelFor(ep.Key)) == 1
}

var indexedResponseCodecs = keySet("openai_embedding", "azure_inference_embedding", "mistral_embedding", "voyage_embedding", "jina_embedding", "ark_embedding",
	"voyage_multimodal_embedding", "dashscope_embedding", "dashscope_multimodal_embedding")

func upstreamVectors(rt *rapid.T, upstream *Endpoint, n int) []canonical.EmbeddingVector {
	vectors := make([]canonical.EmbeddingVector, n)
	for i := range vectors {
		vectors[i] = canonical.EmbeddingVector{Index: i, Float: []float32{float32(i), 0.5}}
	}
	if indexedResponseCodecs[upstream.CodecID()] && n > 1 {
		vectors = rapid.Permutation(vectors).Draw(rt, "wire_order")
	}
	return vectors
}

func throughUpstream(rt *rapid.T, upstream *Endpoint, vectors []canonical.EmbeddingVector, tokens int64) *canonical.Response {
	body, err := upstream.EncodeResponse(&canonical.Response{
		Model: "sample-embedding-model", Embedding: &canonical.EmbeddingResult{Vectors: vectors}, Usage: canonical.Usage{InputTokens: tokens},
	})
	if err != nil {
		rt.Fatalf("%s: build upstream response: %v", upstream.Key, err)
	}
	resp, err := upstream.DecodeResponse(body)
	if err != nil {
		rt.Fatalf("%s: decode upstream response: %v\n%s", upstream.Key, err, body)
	}
	return resp
}

func TestPropertyOpenAIEmbeddingResponseShape(t *testing.T) {
	client := mustEndpoint(t, "openai.embedding.create")
	upstreams := embeddingEndpoints(t)
	rapid.Check(t, func(rt *rapid.T) {
		upstream := mustEndpoint(t, rapid.SampledFrom(upstreams).Draw(rt, "upstream"))
		n := 1
		if !singleInputEndpoint(upstream) {
			n = rapid.IntRange(1, 5).Draw(rt, "inputs")
		}
		texts := make([]string, n)
		for i := range texts {
			texts[i] = fmt.Sprintf("%s %d", benignTexts[i%len(benignTexts)], i)
		}
		body := map[string]any{"model": "text-embedding-3-small", "input": texts}
		encoding := rapid.SampledFrom([]string{"", "float", "base64"}).Draw(rt, "encoding_format")
		if encoding != "" {
			body["encoding_format"] = encoding
		}
		req := &canonical.Request{}
		if err := client.DecodeRequest(mustJSON(t, body), req); err != nil {
			rt.Fatalf("decode: %v", err)
		}
		values := make([][]float32, n)
		vectors := make([]canonical.EmbeddingVector, n)
		for i := range vectors {
			values[i] = rapid.SliceOfN(rapid.Float32Range(-1000, 1000), 1, 6).Draw(rt, fmt.Sprintf("vector_%d", i))
			vectors[i] = canonical.EmbeddingVector{Index: i, Float: values[i]}
		}
		if indexedResponseCodecs[upstream.CodecID()] && n > 1 {
			vectors = rapid.Permutation(vectors).Draw(rt, "wire_order")
		}
		resp := throughUpstream(rt, upstream, vectors, int64(rapid.IntRange(1, 9000).Draw(rt, "tokens")))
		if err := finishForClient(req.Embedding, resp.Embedding); err != nil {
			rt.Fatalf("%s: finish: %v", upstream.Key, err)
		}
		out, err := client.EncodeResponse(resp)
		if err != nil {
			rt.Fatalf("encode response: %v", err)
		}
		root := gjson.ParseBytes(out)
		if root.Get("object").Str != "list" || !root.Get("model").Exists() {
			rt.Fatalf("response = %s", out)
		}
		usage := root.Get("usage").Map()
		if len(usage) != 2 || usage["prompt_tokens"].Type != gjson.Number || usage["prompt_tokens"].Raw != usage["total_tokens"].Raw {
			rt.Fatalf("usage = %s", root.Get("usage").Raw)
		}
		data := root.Get("data").Array()
		if len(data) != n {
			rt.Fatalf("%d rows for %d inputs: %s", len(data), n, out)
		}
		for i, row := range data {
			if row.Get("object").Str != "embedding" || row.Get("index").Type != gjson.Number || row.Get("index").Int() != int64(i) {
				rt.Fatalf("row %d = %s", i, row.Raw)
			}
			embedding := row.Get("embedding")
			var got []float32
			if encoding == "base64" {
				if embedding.Type != gjson.String {
					rt.Fatalf("row %d: a base64 request must get a string, got %s", i, embedding.Raw)
				}
				raw, err := base64.StdEncoding.Strict().DecodeString(embedding.Str)
				if err != nil || len(raw)%4 != 0 {
					rt.Fatalf("row %d: %q is not padded standard base64 of float32 values (%v, %d bytes)", i, embedding.Str, err, len(raw))
				}
				for at := 0; at < len(raw); at += 4 {
					got = append(got, math.Float32frombits(binary.LittleEndian.Uint32(raw[at:])))
				}
			} else {
				if !embedding.IsArray() {
					rt.Fatalf("row %d: a float request must get a number array, got %s", i, embedding.Raw)
				}
				for _, item := range embedding.Array() {
					got = append(got, float32(item.Float()))
				}
			}
			if !reflect.DeepEqual(got, values[i]) {
				rt.Fatalf("row %d = %v, the upstream %s returned %v", i, got, upstream.Key, values[i])
			}
		}
	})
}

func TestPropertyConvertedEmbeddingResponsesKeepInputOrder(t *testing.T) {
	keys := embeddingEndpoints(t)
	rapid.Check(t, func(rt *rapid.T) {
		client := mustEndpoint(t, rapid.SampledFrom(keys).Draw(rt, "client"))
		upstream := mustEndpoint(t, rapid.SampledFrom(keys).Draw(rt, "upstream"))
		n := 1
		if !singleInputEndpoint(client) && !singleInputEndpoint(upstream) {
			n = rapid.IntRange(1, 5).Draw(rt, "inputs")
		}
		req := clientRequestIn(rt, client, drawTexts(rt, "text", n, n))
		resp := throughUpstream(rt, upstream, upstreamVectors(rt, upstream, n), 11)
		if err := finishForClient(req.Embedding, resp.Embedding); err != nil {
			rt.Fatalf("%s -> %s: finish: %v", client.Key, upstream.Key, err)
		}
		out, err := client.EncodeResponse(resp)
		if err != nil {
			rt.Fatalf("%s -> %s: encode response: %v", client.Key, upstream.Key, err)
		}
		seen, err := client.DecodeResponse(out)
		if err != nil {
			rt.Fatalf("%s: the client response does not decode: %v\n%s", client.Key, err, out)
		}
		if len(seen.Embedding.Vectors) != n {
			rt.Fatalf("%s -> %s: %d vectors for %d inputs: %s", client.Key, upstream.Key, len(seen.Embedding.Vectors), n, out)
		}
		for i, v := range seen.Embedding.Vectors {
			if v.Index != i || len(v.Float) != 2 || v.Float[0] != float32(i) {
				rt.Fatalf("%s -> %s: vector %d = %+v: %s", client.Key, upstream.Key, i, v, out)
			}
		}
	})
}

var (
	documentedGeminiPrefixes = map[canonical.EmbeddingInputType]string{
		canonical.EmbeddingInputQuery:             "task: search result | query: ",
		canonical.EmbeddingInputDocument:          "title: none | text: ",
		canonical.EmbeddingInputQuestionAnswering: "task: question answering | query: ",
		canonical.EmbeddingInputFactVerification:  "task: fact checking | query: ",
		canonical.EmbeddingInputCodeQuery:         "task: code retrieval | query: ",
		canonical.EmbeddingInputClassification:    "task: classification | query: ",
		canonical.EmbeddingInputClustering:        "task: clustering | query: ",
		canonical.EmbeddingInputSimilarity:        "task: sentence similarity | query: ",
	}
	// spec/.cache/vendor/google/…/discovery.json#/schemas/EmbedContentRequest/properties/taskType/enum
	documentedGeminiTaskTypes = map[canonical.EmbeddingInputType]string{
		canonical.EmbeddingInputQuery:             "RETRIEVAL_QUERY",
		canonical.EmbeddingInputDocument:          "RETRIEVAL_DOCUMENT",
		canonical.EmbeddingInputSimilarity:        "SEMANTIC_SIMILARITY",
		canonical.EmbeddingInputClassification:    "CLASSIFICATION",
		canonical.EmbeddingInputClustering:        "CLUSTERING",
		canonical.EmbeddingInputQuestionAnswering: "QUESTION_ANSWERING",
		canonical.EmbeddingInputFactVerification:  "FACT_VERIFICATION",
		canonical.EmbeddingInputCodeQuery:         "CODE_RETRIEVAL_QUERY",
	}
)

func TestPropertyGeminiEmbeddingRequests(t *testing.T) {
	batch := mustEndpoint(t, "google.embedding.batch_create")
	single := mustEndpoint(t, "google.embedding.create")
	types := make([]canonical.EmbeddingInputType, 0, len(documentedGeminiTaskTypes))
	for inputType := range documentedGeminiTaskTypes {
		types = append(types, inputType)
	}
	slices.Sort(types)
	rapid.Check(t, func(rt *rapid.T) {
		texts := drawTexts(rt, "text", 1, 6)
		model := rapid.SampledFrom([]string{"gemini-embedding-2", "gemini-embedding-2-preview", "gemini-embedding-001", "text-embedding-004"}).Draw(rt, "model")
		inputType := rapid.SampledFrom(types).Draw(rt, "input_type")
		req := textRequest(texts)
		req.Model, req.Embedding.InputType = model, inputType

		var items []gjson.Result
		if len(texts) == 1 && rapid.Bool().Draw(rt, "embed_content") {
			body, err := single.EncodeRequest(req)
			if err != nil {
				rt.Fatalf("encode: %v", err)
			}
			items = []gjson.Result{gjson.ParseBytes(body)}
		} else {
			body, err := batch.EncodeRequest(req)
			if err != nil {
				rt.Fatalf("encode: %v", err)
			}
			items = gjson.GetBytes(body, "requests").Array()
		}
		if len(items) != len(texts) {
			rt.Fatalf("%d requests for %d inputs", len(items), len(texts))
		}
		for i, item := range items {
			if item.Get("model").Str != "models/"+model {
				rt.Fatalf("request %d model = %q", i, item.Get("model").Str)
			}
			text := item.Get("content.parts.0.text").Str
			if strings.Contains(model, "gemini-embedding-2") {
				if strings.Contains(item.Raw, "taskType") || strings.Contains(item.Raw, "task_type") {
					rt.Fatalf("request %d sends a task type to %s: %s", i, model, item.Raw)
				}
				if want := documentedGeminiPrefixes[inputType] + texts[i]; text != want {
					rt.Fatalf("request %d text = %q, want %q", i, text, want)
				}
				continue
			}
			if text != texts[i] || item.Get("embedContentConfig.taskType").Str != documentedGeminiTaskTypes[inputType] {
				rt.Fatalf("request %d = %s, want the text unchanged and taskType %s", i, item.Raw, documentedGeminiTaskTypes[inputType])
			}
		}

		values := make([]map[string]any, len(texts))
		for i := range values {
			values[i] = map[string]any{"values": []float32{float32(i), 0.5}}
		}
		resp, err := batch.DecodeResponse(mustJSON(t, map[string]any{"embeddings": values}))
		if err != nil {
			rt.Fatalf("decode response: %v", err)
		}
		if err := finishForClient(req.Embedding, resp.Embedding); err != nil || len(resp.Embedding.Vectors) != len(texts) {
			rt.Fatalf("vectors = %+v, %v", resp.Embedding.Vectors, err)
		}
		for i, v := range resp.Embedding.Vectors {
			if v.Index != i || v.Float[0] != float32(i) {
				rt.Fatalf("vector %d = %+v", i, v)
			}
		}
	})
}

func TestPropertyGeminiDeprecatedTopLevelFieldsDecodeLikeEmbedContentConfig(t *testing.T) {
	batch := mustEndpoint(t, "google.embedding.batch_create")
	tasks := make([]string, 0, len(documentedGeminiTaskTypes))
	for _, name := range documentedGeminiTaskTypes {
		tasks = append(tasks, name)
	}
	slices.Sort(tasks)
	rapid.Check(t, func(rt *rapid.T) {
		texts := drawTexts(rt, "text", 1, 5)
		config := map[string]any{}
		if rapid.Bool().Draw(rt, "has_task") {
			config["taskType"] = rapid.SampledFrom(tasks).Draw(rt, "task")
		}
		if rapid.Bool().Draw(rt, "has_title") {
			config["title"] = "A catalogue of lamps"
		}
		if rapid.Bool().Draw(rt, "has_dimensions") {
			config["outputDimensionality"] = rapid.SampledFrom([]int{128, 256, 768}).Draw(rt, "dimensions")
		}
		var deprecated, current []map[string]any
		for i, text := range texts {
			content := map[string]any{"parts": []map[string]any{{"text": text}}}
			current = append(current, map[string]any{"model": "models/gemini-embedding-001", "content": content, "embedContentConfig": config})
			item := map[string]any{"model": "models/gemini-embedding-001", "content": content}
			nested := map[string]any{}
			for key, value := range config {

				if rapid.Bool().Draw(rt, fmt.Sprintf("top_level_%d_%s", i, key)) {
					item[key] = value
				} else {
					nested[key] = value
				}
			}
			if len(nested) > 0 {
				item["embedContentConfig"] = nested
			}
			deprecated = append(deprecated, item)
		}
		a, b := &canonical.Request{}, &canonical.Request{}
		if err := batch.DecodeRequest(mustJSON(t, map[string]any{"requests": deprecated}), a); err != nil {
			rt.Fatalf("decode the deprecated spelling: %v", err)
		}
		if err := batch.DecodeRequest(mustJSON(t, map[string]any{"requests": current}), b); err != nil {
			rt.Fatalf("decode embedContentConfig: %v", err)
		}
		if !reflect.DeepEqual(a.Embedding, b.Embedding) {
			rt.Fatalf("the two spellings decode differently:\n%+v\n%+v", a.Embedding, b.Embedding)
		}
	})
}

var documentedEmbeddingLimits = []struct {
	key, model string
	limit      int
}{
	{"openai.embedding.create", "text-embedding-3-small", 2048},
	{"cohere.embedding.create", "embed-v4.0", 96},
	{"voyage.embedding.create", "voyage-3.5", 1000},
	{"voyage.embedding.create~multimodal", "voyage-multimodal-3.5", 1000},
	{contextualizedKey, "voyage-context-3", 1000},
	{"dashscope.embedding.create", "text-embedding-v4", 10},
	{"dashscope.embedding.create", "qwen3.7-text-embedding", 20},
	{"dashscope.embedding.create~multimodal", "qwen3-vl-embedding", 20},
	{"google.embedding.create~vertex_predict", "text-embedding-005", 5},
	{"google.embedding.create~vertex_predict", "gemini-embedding-001", 1},
	{"google.embedding.create", "gemini-embedding-001", 1},
	{"google.embedding.create~vertex", "gemini-embedding-001", 1},
	{"ark.embedding.create~multimodal", "doubao-embedding-vision", 1},
}

func TestPropertyEmbeddingCallsStayWithinDocumentedLimits(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		target := rapid.SampledFrom(documentedEmbeddingLimits).Draw(rt, "target")
		ep := mustEndpoint(t, target.key)
		if got := ep.MaxInputsPerCall(target.model); got != target.limit {
			rt.Fatalf("%s limit for %s = %d, documented %d", target.key, target.model, got, target.limit)
		}
		n := rapid.IntRange(1, target.limit+target.limit/2+3).Draw(rt, "inputs")
		texts := make([]string, n)
		for i := range texts {
			texts[i] = fmt.Sprintf("a paper book number %d", i)
		}
		req := textRequest(texts)
		req.Model = target.model
		if n > target.limit {
			whole := textRequest(texts)
			whole.Model = target.model
			if _, err := ep.EncodeRequest(whole); err == nil {
				rt.Fatalf("%s encoded %d inputs in one call, the limit is %d", target.key, n, target.limit)
			}
		}
		var sent []string
		calls := callsWithin(ep, req)
		if want := (n + target.limit - 1) / target.limit; len(calls) != want {
			rt.Fatalf("%d calls for %d inputs with a limit of %d, want %d", len(calls), n, target.limit, want)
		}
		for _, call := range calls {
			wire, err := ep.EncodeRequest(call)
			if err != nil {
				rt.Fatalf("%s: encode: %v", target.key, err)
			}
			back := &canonical.Request{}
			if err := ep.DecodeRequest(wire, back); err != nil {
				rt.Fatalf("%s: the encoded request does not decode: %v", target.key, err)
			}
			if len(back.Embedding.Inputs) > target.limit {
				rt.Fatalf("%s: a call carries %d inputs, the limit is %d", target.key, len(back.Embedding.Inputs), target.limit)
			}
			sent = append(sent, back.Embedding.TextInputs()...)
		}
		if !reflect.DeepEqual(sent, texts) {
			rt.Fatalf("%s received %d inputs in another order or number than the %d sent", target.key, len(sent), n)
		}
	})
}

func TestPropertyOpenAIInputShapes(t *testing.T) {
	client := mustEndpoint(t, "openai.embedding.create")
	targets := embeddingEndpoints(t)
	stringInputs := append(slices.Clone(benignTexts), "data:image/png;base64,aGVsbG8=", "data:text/plain,a brass lamp")
	rapid.Check(t, func(rt *rapid.T) {
		target := mustEndpoint(t, rapid.SampledFrom(targets).Draw(rt, "target"))
		shape := rapid.SampledFrom([]string{"string", "strings", "tokens", "token_lists"}).Draw(rt, "shape")
		var input any
		var texts []string
		var ids [][]int64
		switch shape {
		case "string":
			texts = []string{rapid.SampledFrom(stringInputs).Draw(rt, "text")}
			input = texts[0]
		case "strings":
			texts = rapid.SliceOfN(rapid.SampledFrom(stringInputs), 1, 4).Draw(rt, "texts")
			input = texts
		case "tokens":
			ids = [][]int64{rapid.SliceOfN(rapid.Int64Range(0, 100000), 1, 6).Draw(rt, "ids")}
			input = ids[0]
		default:
			ids = rapid.SliceOfN(rapid.SliceOfN(rapid.Int64Range(0, 100000), 1, 6), 1, 4).Draw(rt, "id_lists")
			input = ids
		}
		req := &canonical.Request{}
		if err := client.DecodeRequest(mustJSON(t, map[string]any{"model": "text-embedding-3-small", "input": input}), req); err != nil {
			rt.Fatalf("decode %s input: %v", shape, err)
		}
		req.Model = textModelFor(target.Key)
		if ids != nil {
			if len(req.Embedding.Inputs) != len(ids) {
				rt.Fatalf("%d inputs for %d token lists", len(req.Embedding.Inputs), len(ids))
			}
			for i, in := range req.Embedding.Inputs {
				if !reflect.DeepEqual(in.TokenIDs, ids[i]) || len(in.Parts) != 0 {
					rt.Fatalf("input %d = %+v, want token ids %v", i, in, ids[i])
				}
			}
		} else if !reflect.DeepEqual(req.Embedding.TextInputs(), texts) {
			rt.Fatalf("texts = %q, want %q", req.Embedding.TextInputs(), texts)
		}
		var sentTexts []string
		var sentIDs [][]int64
		for _, call := range callsWithin(target, req) {
			wire, err := target.EncodeRequest(call)
			if ids != nil && !acceptsTokenIDInputs(target.Key) {
				if !refusedWithFailover(err) {
					rt.Fatalf("%s: token ids must be refused with failover, got %v: %s", target.Key, err, wire)
				}
				return
			}
			if err != nil {
				rt.Fatalf("%s: encode: %v", target.Key, err)
			}
			back := &canonical.Request{}
			if err := target.DecodeRequest(wire, back); err != nil {
				rt.Fatalf("%s: the encoded request does not decode: %v\n%s", target.Key, err, wire)
			}
			for _, in := range back.Embedding.Inputs {
				if len(in.TokenIDs) > 0 {
					sentIDs = append(sentIDs, in.TokenIDs)
					continue
				}
				if !in.TextOnly() {
					rt.Fatalf("%s: a string input became a non-text part: %s", target.Key, wire)
				}
				sentTexts = append(sentTexts, in.Text())
			}
		}
		if !reflect.DeepEqual(sentTexts, texts) || !reflect.DeepEqual(sentIDs, ids) {
			rt.Fatalf("%s received %q and %v, the client sent %q and %v", target.Key, sentTexts, sentIDs, texts, ids)
		}
	})
}

var tokenIDInputEndpoints = map[string]bool{
	"openai.embedding.create":               true,
	"azure.embedding.create":                true,
	"azure.embedding.create~dated":          true,
	"dashscope.embedding.create~compatible": true,
}

func acceptsTokenIDInputs(key string) bool { return tokenIDInputEndpoints[key] }

var documentedDimensionFields = map[string]string{
	"openai.embedding.create":                      "dimensions",
	"azure.embedding.create":                       "dimensions",
	"azure.embedding.create~dated":                 "dimensions",
	"azure_inference.embedding.create":             "dimensions",
	"mistral.embedding.create":                     "output_dimension",
	"cohere.embedding.create":                      "output_dimension",
	"jina.embedding.create":                        "dimensions",
	"voyage.embedding.create":                      "output_dimension",
	contextualizedKey:                              "output_dimension",
	"google.embedding.create":                      "embedContentConfig.outputDimensionality",
	"google.embedding.create~vertex":               "embedContentConfig.outputDimensionality",
	"google.embedding.batch_create":                "requests.0.embedContentConfig.outputDimensionality",
	"google.embedding.create~vertex_predict":       "parameters.outputDimensionality",
	"dashscope.embedding.create":                   "parameters.dimension",
	"dashscope.embedding.create~multimodal":        "parameters.dimension",
	"ark.embedding.create":                         "dimensions",
	"ark.embedding.create~multimodal":              "dimensions",
	"zhipu.embedding.create":                       "dimensions",
	"dashscope.embedding.create~compatible":        "dimensions",
	"siliconflow.embedding.create":                 "dimensions",
	"infiniai.embedding.create":                    "dimensions",
	"modelscope.embedding.create":                  "dimensions",
	"deepinfra.embedding.create":                   "dimensions",
	"fireworks.embedding.create":                   "dimensions",
	"nvidia_nim.embedding.create":                  "dimensions",
	"openrouter.embedding.create":                  "dimensions",
	"vllm.embedding.create":                        "dimensions",
	"ollama.embedding.create":                      "dimensions",
	"ollama.embedding.create~compat":               "dimensions",
	"google.embedding.create~openai":               "dimensions",
	"amazon_bedrock.embedding.create~mantle":       "dimensions",
	"amazon_bedrock.embedding.create~mantle_sigv4": "dimensions",
}

func TestPropertyRequestedDimensionsAreForwardedOrAudited(t *testing.T) {
	targets := embeddingEndpoints(t)
	rapid.Check(t, func(rt *rapid.T) {
		target := mustEndpoint(t, rapid.SampledFrom(targets).Draw(rt, "target"))
		dim := rapid.SampledFrom([]int{64, 128, 256, 512, 768, 1024, 1536, 2048, 3072}).Draw(rt, "dimensions")
		req := textRequest([]string{"a ceramic teapot on the shelf"})
		req.Model, req.Embedding.Dimensions = textModelFor(target.Key), &dim
		wire, err := target.EncodeRequest(req)
		if err != nil {
			rt.Fatalf("%s: encode: %v", target.Key, err)
		}
		audited := false
		for _, entry := range req.FieldAudit {
			audited = audited || strings.Contains(entry.WirePath, "dimension")
		}
		path, documented := documentedDimensionFields[target.Key]
		if !documented {
			if !audited {
				rt.Fatalf("%s has no documented dimension field and the request left no audit: %s", target.Key, wire)
			}
			return
		}
		sent := gjson.GetBytes(wire, path)
		if sent.Type != gjson.Number {
			rt.Fatalf("%s: %s is missing: %s", target.Key, path, wire)
		}
		if sent.Int() != int64(dim) && !audited {
			rt.Fatalf("%s: %s = %d for a request of %d dimensions without an audit", target.Key, path, sent.Int(), dim)
		}
	})
}

func TestPropertyEmbeddingRequestWritesOnlyWhatTheClientSet(t *testing.T) {
	targets := embeddingEndpoints(t)
	rapid.Check(t, func(rt *rapid.T) {
		target := mustEndpoint(t, rapid.SampledFrom(targets).Draw(rt, "target"))
		n := 1
		if !singleInputEndpoint(target) {
			n = rapid.IntRange(1, 4).Draw(rt, "inputs")
		}
		req := textRequest(drawTexts(rt, "text", n, n))
		req.Model = textModelFor(target.Key)
		req.Embedding.WireEncoding = rapid.SampledFrom([]canonical.EmbeddingWireEncoding{"", canonical.EmbeddingWireFloat, canonical.EmbeddingWireBase64}).Draw(rt, "encoding")
		req.Embedding.InputType = rapid.SampledFrom([]canonical.EmbeddingInputType{"", canonical.EmbeddingInputQuery, canonical.EmbeddingInputDocument, canonical.EmbeddingInputSimilarity}).Draw(rt, "input_type")
		wire, err := target.EncodeRequest(req)
		if err != nil {
			rt.Fatalf("%s: encode: %v", target.Key, err)
		}
		root := gjson.ParseBytes(wire)
		if strings.Contains(strings.ToLower(string(wire)), "truncat") {
			rt.Fatalf("%s: the client set no truncation, the request carries one: %s", target.Key, wire)
		}
		if target.Format() == "cohere" && root.Get("input_type").Str == "" {
			rt.Fatalf("Cohere requires input_type: %s", wire)
		}
		if format := root.Get("encoding_format"); format.Exists() {
			if req.Embedding.WireEncoding == "" {
				rt.Fatalf("%s: the client asked for no encoding, the request carries %s: %s", target.Key, format.Raw, wire)
			}
			if target.Format() == "voyage" && format.Str != "base64" {
				rt.Fatalf("Voyage takes encoding_format base64 only: %s", wire)
			}
		}
	})
}

func TestPropertyStrictEmbeddingSchemasGetNoUndocumentedKeys(t *testing.T) {
	documented := map[string]map[string]bool{
		"openai.embedding.create":  keySet("input", "model", "encoding_format", "dimensions", "user"),
		"mistral.embedding.create": keySet("model", "metadata", "input", "output_dimension", "output_dtype", "encoding_format"),
	}
	extras := map[string]string{
		"late_chunking": "false", "normalized": "true", "return_tokenized_input": "false", "priority": "1",
		"instruct": `"Describe the lamp"`, "output_type": `"dense"`, "metadata": `{"shelf":"lamps"}`, "documentOcr": "true",
	}
	names := make([]string, 0, len(extras))
	for name := range extras {
		names = append(names, name)
	}
	slices.Sort(names)
	rapid.Check(t, func(rt *rapid.T) {
		key := rapid.SampledFrom([]string{"openai.embedding.create", "mistral.embedding.create"}).Draw(rt, "target")
		target := mustEndpoint(t, key)
		req := textRequest(drawTexts(rt, "text", 1, 4))
		req.Model = "sample-embedding-model"
		emb := req.Embedding
		if rapid.Bool().Draw(rt, "dimensions") {
			dim := 256
			emb.Dimensions = &dim
		}
		if rapid.Bool().Draw(rt, "max_tokens") {
			limit := 512
			emb.MaxTokens = &limit
		}
		if rapid.Bool().Draw(rt, "user") {
			emb.User = "reader-17"
		}
		if rapid.Bool().Draw(rt, "title") {
			emb.Title = "A catalogue of lamps"
		}
		emb.InputType = rapid.SampledFrom([]canonical.EmbeddingInputType{"", canonical.EmbeddingInputQuery, canonical.EmbeddingInputClustering}).Draw(rt, "input_type")
		emb.Truncate = rapid.SampledFrom([]canonical.EmbeddingTruncate{"", canonical.EmbeddingTruncateNone, canonical.EmbeddingTruncateEnd}).Draw(rt, "truncate")
		emb.WireEncoding = rapid.SampledFrom([]canonical.EmbeddingWireEncoding{"", canonical.EmbeddingWireFloat, canonical.EmbeddingWireBase64}).Draw(rt, "encoding")
		for _, name := range names {
			if rapid.Bool().Draw(rt, "extra_"+name) {
				if emb.Extras == nil {
					emb.Extras = canonical.Extras{}
				}
				emb.Extras[name] = []byte(extras[name])
			}
		}
		wire, err := target.EncodeRequest(req)
		if err != nil {
			rt.Fatalf("%s: encode: %v", key, err)
		}
		for name := range gjson.ParseBytes(wire).Map() {
			if !documented[key][name] {
				rt.Fatalf("%s: %q is not in the documented schema: %s", key, name, wire)
			}
		}
	})
}

func TestPropertyVoyageNullParametersAreUnset(t *testing.T) {
	bodies := map[string]func(texts []string) map[string]any{
		"voyage.embedding.create": func(texts []string) map[string]any { return map[string]any{"input": texts, "model": "voyage-3.5"} },
		contextualizedKey: func(texts []string) map[string]any {
			return map[string]any{"inputs": nestedSingles(texts), "model": "voyage-context-3"}
		},
	}

	nullable := map[string][]string{
		"voyage.embedding.create": {"input_type", "truncation", "output_dtype", "output_dimension", "encoding_format"},
		contextualizedKey:         {"input_type", "output_dtype", "output_dimension", "encoding_format", "chunk_size", "chunk_overlap"},
	}
	rapid.Check(t, func(rt *rapid.T) {
		key := rapid.SampledFrom([]string{"voyage.embedding.create", contextualizedKey}).Draw(rt, "endpoint")
		ep := mustEndpoint(t, key)
		texts := drawTexts(rt, "text", 1, 4)
		plain, nulls := bodies[key](texts), bodies[key](texts)
		for _, name := range nullable[key] {
			if rapid.Bool().Draw(rt, "null_"+name) {
				nulls[name] = nil
			}
		}
		want, got := &canonical.Request{}, &canonical.Request{}
		if err := ep.DecodeRequest(mustJSON(t, plain), want); err != nil {
			rt.Fatalf("decode: %v", err)
		}
		if err := ep.DecodeRequest(mustJSON(t, nulls), got); err != nil {
			rt.Fatalf("decode with nulls: %v\n%s", err, mustJSON(t, nulls))
		}
		if !reflect.DeepEqual(got.Embedding, want.Embedding) || len(got.UnknownFields) != 0 {
			rt.Fatalf("null parameters changed the request: %+v (unknown %+v), want %+v", got.Embedding, got.UnknownFields, want.Embedding)
		}
		got.Model = "voyage-3.5"
		wire, err := ep.EncodeRequest(got)
		if err != nil {
			rt.Fatalf("encode: %v", err)
		}
		for _, name := range nullable[key] {
			if gjson.GetBytes(wire, name).Exists() {
				rt.Fatalf("%s is unset and must not be sent: %s", name, wire)
			}
		}
	})
}

func TestPropertyQuantizedTypesAreRequestedOrRefused(t *testing.T) {
	targets := embeddingEndpoints(t)
	quantized := []canonical.EmbeddingValueType{canonical.EmbeddingValueInt8, canonical.EmbeddingValueUint8, canonical.EmbeddingValueBinary, canonical.EmbeddingValueUbinary}
	rapid.Check(t, func(rt *rapid.T) {
		target := mustEndpoint(t, rapid.SampledFrom(targets).Draw(rt, "target"))
		dtype := rapid.SampledFrom(quantized).Draw(rt, "dtype")
		req := textRequest([]string{"a brass lamp by the window"})
		req.Model, req.Embedding.ValueTypes = textModelFor(target.Key), []canonical.EmbeddingValueType{dtype}
		wire, err := target.EncodeRequest(req)
		switch {
		case err != nil && !refusedWithFailover(err):
			rt.Fatalf("%s: %s must be requested or refused with failover, got %v", target.Key, dtype, err)
		case err == nil && !strings.Contains(string(wire), `"`+string(dtype)+`"`):
			rt.Fatalf("%s: the request does not ask for %s: %s", target.Key, dtype, wire)
		}

		result := &canonical.EmbeddingResult{Vectors: []canonical.EmbeddingVector{{Index: 0, Float: []float32{0.25, -0.5}}}}
		if err := finishForClient(req.Embedding, result); err == nil {
			rt.Fatalf("a float vector was accepted as %s: %+v", dtype, result.Vectors)
		}
	})
}

func typedInts(v canonical.EmbeddingVector, t canonical.EmbeddingValueType) []int {
	var out []int
	switch t {
	case canonical.EmbeddingValueInt8:
		for _, n := range v.Int8 {
			out = append(out, int(n))
		}
	case canonical.EmbeddingValueBinary:
		for _, n := range v.Binary {
			out = append(out, int(n))
		}
	case canonical.EmbeddingValueUint8:
		out = bytesAsInts(v.Uint8)
	case canonical.EmbeddingValueUbinary:
		out = bytesAsInts(v.Ubinary)
	}
	return out
}

func TestPropertyQuantizedVectorsSurviveConversion(t *testing.T) {
	upstream := mustEndpoint(t, "voyage.embedding.create")
	clients := map[canonical.EmbeddingValueType][]string{
		canonical.EmbeddingValueInt8:    {"voyage.embedding.create", "mistral.embedding.create", "cohere.embedding.create"},
		canonical.EmbeddingValueUint8:   {"voyage.embedding.create", "mistral.embedding.create", "cohere.embedding.create"},
		canonical.EmbeddingValueBinary:  {"voyage.embedding.create", "mistral.embedding.create", "cohere.embedding.create", "jina.embedding.create"},
		canonical.EmbeddingValueUbinary: {"voyage.embedding.create", "mistral.embedding.create", "cohere.embedding.create", "jina.embedding.create"},
	}
	rapid.Check(t, func(rt *rapid.T) {
		dtype := rapid.SampledFrom([]canonical.EmbeddingValueType{canonical.EmbeddingValueInt8, canonical.EmbeddingValueUint8, canonical.EmbeddingValueBinary, canonical.EmbeddingValueUbinary}).Draw(rt, "dtype")
		client := mustEndpoint(t, rapid.SampledFrom(clients[dtype]).Draw(rt, "client"))
		dimension := 8 * rapid.IntRange(1, 8).Draw(rt, "bytes")
		length := dimension
		lo, hi := -128, 127
		if dtype == canonical.EmbeddingValueUint8 || dtype == canonical.EmbeddingValueUbinary {
			lo, hi = 0, 255
		}
		if dtype == canonical.EmbeddingValueBinary || dtype == canonical.EmbeddingValueUbinary {
			length = dimension / 8
		}
		values := rapid.SliceOfN(rapid.IntRange(lo, hi), length, length).Draw(rt, "values")
		wire := mustJSON(t, map[string]any{
			"object": "list", "data": []map[string]any{{"object": "embedding", "index": 0, "embedding": values}},
			"model": "voyage-3.5", "usage": map[string]any{"total_tokens": 4},
		})
		resp, err := upstream.DecodeResponse(wire)
		if err != nil {
			rt.Fatalf("decode: %v", err)
		}
		req := &canonical.EmbeddingRequest{Inputs: canonical.TextEmbeddingInputs("a paper book about tides"), ValueTypes: []canonical.EmbeddingValueType{dtype}}
		if err := finishForClient(req, resp.Embedding); err != nil {
			rt.Fatalf("finish: %v", err)
		}
		out, err := client.EncodeResponse(resp)
		if err != nil {
			rt.Fatalf("%s: encode response: %v", client.Key, err)
		}
		seen, err := client.DecodeResponse(out)
		if err != nil {
			rt.Fatalf("%s: the client response does not decode: %v\n%s", client.Key, err, out)
		}
		if err := ReinterpretVectors(seen.Embedding, dtype); err != nil {
			rt.Fatalf("%s: the client response is not %s: %v\n%s", client.Key, dtype, err, out)
		}
		if got := typedInts(seen.Embedding.Vectors[0], dtype); !reflect.DeepEqual(got, values) {
			rt.Fatalf("%s: %s values = %v, the upstream returned %v: %s", client.Key, dtype, got, values, out)
		}
	})
}

func TestPropertyNonFiniteVectorValuesFailDecoding(t *testing.T) {
	keys := embeddingEndpoints(t)
	rapid.Check(t, func(rt *rapid.T) {
		upstream := mustEndpoint(t, rapid.SampledFrom(keys).Draw(rt, "upstream"))
		const marker = 7.25
		body, err := upstream.EncodeResponse(&canonical.Response{
			Model:     "sample-embedding-model",
			Embedding: &canonical.EmbeddingResult{Vectors: []canonical.EmbeddingVector{{Index: 0, Float: []float32{0.5, marker, -0.5}}}},
			Usage:     canonical.Usage{InputTokens: 3},
		})
		if err != nil {
			rt.Fatalf("%s: build response: %v", upstream.Key, err)
		}
		if _, err := upstream.DecodeResponse(body); err != nil || !strings.Contains(string(body), "7.25") {
			rt.Fatalf("%s: the finite response must decode: %v\n%s", upstream.Key, err, body)
		}
		huge := rapid.SampledFrom([]string{"1e39", "-1e39", "3.5e38", "1e400"}).Draw(rt, "out_of_range")
		broken := strings.Replace(string(body), "7.25", huge, 1)
		if _, err := upstream.DecodeResponse([]byte(broken)); err == nil {
			rt.Fatalf("%s: a component of %s decoded: %s", upstream.Key, huge, broken)
		}
		if upstream.CodecID() != "openai_embedding" {
			return
		}
		bits := rapid.SampledFrom([]uint32{0x7fc00000, 0x7f800000, 0xff800000}).Draw(rt, "non_finite")
		raw := make([]byte, 12)
		binary.LittleEndian.PutUint32(raw[0:], math.Float32bits(0.5))
		binary.LittleEndian.PutUint32(raw[4:], bits)
		binary.LittleEndian.PutUint32(raw[8:], math.Float32bits(-0.5))
		encoded := mustJSON(t, map[string]any{
			"object": "list", "data": []map[string]any{{"object": "embedding", "index": 0, "embedding": base64.StdEncoding.EncodeToString(raw)}},
			"model": "text-embedding-3-small", "usage": map[string]any{"prompt_tokens": 3, "total_tokens": 3},
		})
		if _, err := upstream.DecodeResponse(encoded); err == nil {
			rt.Fatalf("a base64 embedding with bits %#x decoded", bits)
		}
	})
}

func TestPropertyEmbeddingUsageRoundTrip(t *testing.T) {
	const vectors = `[{"object":"embedding","index":0,"embedding":[0.5]}]`
	jina := mustEndpoint(t, "jina.embedding.create")
	cohere := mustEndpoint(t, "cohere.embedding.create")
	voyage := mustEndpoint(t, "voyage.embedding.create~multimodal")
	openai := mustEndpoint(t, "openai.embedding.create")
	rapid.Check(t, func(rt *rapid.T) {
		text := int64(rapid.IntRange(1, 5000).Draw(rt, "text_tokens"))
		image := int64(rapid.IntRange(0, 3000).Draw(rt, "image_tokens"))
		audio := int64(rapid.IntRange(0, 3000).Draw(rt, "audio_tokens"))
		video := int64(rapid.IntRange(0, 3000).Draw(rt, "video_tokens"))

		usage := map[string]any{"total_tokens": text + image + audio + video, "prompt_tokens": text}
		for name, tokens := range map[string]int64{"image_tokens": image, "audio_tokens": audio, "video_tokens": video} {
			if tokens > 0 {
				usage[name] = tokens
			}
		}
		resp, err := jina.DecodeResponse(mustJSON(t, map[string]any{"object": "list", "data": gjson.Parse(vectors).Value(), "model": "jina-embeddings-v5-omni-small", "usage": usage}))
		if err != nil {
			rt.Fatalf("jina: decode: %v", err)
		}
		if resp.Usage.InputTokens != text+image+audio+video {
			rt.Fatalf("jina: billed input tokens = %d, the upstream reported a total of %d", resp.Usage.InputTokens, text+image+audio+video)
		}
		out, err := jina.EncodeResponse(resp)
		if err != nil {
			rt.Fatalf("jina: encode: %v", err)
		}
		got := gjson.GetBytes(out, "usage")
		if got.Get("prompt_tokens").Int() != text || got.Get("image_tokens").Int() != image || got.Get("audio_tokens").Int() != audio ||
			got.Get("video_tokens").Int() != video || got.Get("total_tokens").Int() != text+image+audio+video {
			rt.Fatalf("jina usage = %s, the upstream reported %v", got.Raw, usage)
		}
		out, err = openai.EncodeResponse(resp)
		if err != nil {
			rt.Fatalf("openai: encode: %v", err)
		}
		if got := gjson.GetBytes(out, "usage"); got.Get("prompt_tokens").Int() != text+image+audio+video || got.Get("total_tokens").Int() != text+image+audio+video {
			rt.Fatalf("openai usage = %s, want %d input tokens", got.Raw, text+image+audio+video)
		}

		billed := map[string]any{"input_tokens": text}
		if image > 0 {
			billed["image_tokens"] = image
		}
		resp, err = cohere.DecodeResponse(mustJSON(t, map[string]any{"id": "e", "embeddings": map[string]any{"float": [][]float32{{0.5}}}, "meta": map[string]any{"billed_units": billed}}))
		if err != nil {
			rt.Fatalf("cohere: decode: %v", err)
		}
		if resp.Usage.InputTokens != text+image || resp.Usage.ImageInputTokens != image {
			rt.Fatalf("cohere: usage = %+v, the upstream billed %d input and %d image tokens", resp.Usage, text, image)
		}
		out, err = cohere.EncodeResponse(resp)
		if err != nil {
			rt.Fatalf("cohere: encode: %v", err)
		}
		if got := gjson.GetBytes(out, "meta.billed_units"); got.Get("input_tokens").Int() != text || got.Get("image_tokens").Int() != image {
			rt.Fatalf("cohere billed_units = %s, the upstream billed %d input and %d image tokens", got.Raw, text, image)
		}
		out, err = jina.EncodeResponse(resp)
		if err != nil {
			rt.Fatalf("jina: encode a Cohere result: %v", err)
		}
		if got := gjson.GetBytes(out, "usage"); got.Get("prompt_tokens").Int()+got.Get("image_tokens").Int() != got.Get("total_tokens").Int() || got.Get("total_tokens").Int() != text+image {
			rt.Fatalf("jina usage of a Cohere result = %s, want a total of %d", got.Raw, text+image)
		}

		pixels := 560 * int64(rapid.IntRange(0, 4000).Draw(rt, "image_pixel_tokens"))
		resp, err = voyage.DecodeResponse(mustJSON(t, map[string]any{
			"object": "list", "data": gjson.Parse(vectors).Value(), "model": "voyage-multimodal-3.5",
			"usage": map[string]any{"text_tokens": text, "image_pixels": pixels, "total_tokens": text + pixels/560},
		}))
		if err != nil {
			rt.Fatalf("voyage: decode: %v", err)
		}
		out, err = voyage.EncodeResponse(resp)
		if err != nil {
			rt.Fatalf("voyage: encode: %v", err)
		}
		if got := gjson.GetBytes(out, "usage"); got.Get("text_tokens").Int() != text || got.Get("image_pixels").Int() != pixels || got.Get("total_tokens").Int() != text+pixels/560 {
			rt.Fatalf("voyage usage = %s, the upstream reported %d text tokens and %d pixels", got.Raw, text, pixels)
		}
	})
}

func TestPropertyArkEmbeddingRequests(t *testing.T) {
	multimodal := mustEndpoint(t, "ark.embedding.create~multimodal")
	text := mustEndpoint(t, "ark.embedding.create")
	partKinds := []string{"text", "image", "video"}
	options := []string{"", "{}", `{"type":"enabled"}`, `{"type":"disabled"}`}
	rapid.Check(t, func(rt *rapid.T) {
		kinds := rapid.SliceOfN(rapid.SampledFrom(partKinds), 1, 4).Draw(rt, "parts")
		var input canonical.EmbeddingInput
		textOnly := true
		for i, kind := range kinds {
			switch kind {
			case "text":
				input.Parts = append(input.Parts, textPart(fmt.Sprintf("a ceramic teapot %d", i)))
			case "image":
				input.Parts = append(input.Parts, imagePart(fmt.Sprintf("https://example.com/lamp-%d.png", i)))
				textOnly = false
			default:
				input.Parts = append(input.Parts, mediaPart(fmt.Sprintf("https://example.com/book-%d.mp4", i), "video/mp4"))
				textOnly = false
			}
		}
		req := &canonical.Request{Model: "doubao-embedding-vision", Embedding: &canonical.EmbeddingRequest{Inputs: []canonical.EmbeddingInput{input}}}
		if rapid.Bool().Draw(rt, "has_dimensions") {
			dim := rapid.IntRange(1, 4096).Draw(rt, "dimensions")
			req.Embedding.Dimensions = &dim
		}
		sparse := rapid.SampledFrom(options).Draw(rt, "sparse_embedding")
		multi := rapid.SampledFrom(options).Draw(rt, "multi_embedding")
		for name, raw := range map[string]string{"sparse_embedding": sparse, "multi_embedding": multi} {
			if raw != "" {
				if req.Embedding.Extras == nil {
					req.Embedding.Extras = canonical.Extras{}
				}
				req.Embedding.Extras[name] = []byte(raw)
			}
		}
		wire, err := multimodal.EncodeRequest(req)
		if sparse == `{"type":"enabled"}` && !textOnly {
			if !refusedWithFailover(err) {
				rt.Fatalf("sparse embeddings of a media input must be refused with failover, got %v: %s", err, wire)
			}
			return
		}
		if err != nil {
			rt.Fatalf("encode: %v", err)
		}
		root := gjson.ParseBytes(wire)
		if dims := root.Get("dimensions"); dims.Exists() && dims.Int() != 1024 && dims.Int() != 2048 {
			rt.Fatalf("dimensions = %s: %s", dims.Raw, wire)
		}
		for _, name := range []string{"sparse_embedding", "multi_embedding"} {
			if option := root.Get(name); option.Exists() && option.Get("type").Str == "" {
				rt.Fatalf("%s is sent without a type: %s", name, wire)
			}
		}
		if len(root.Get("input").Array()) != len(kinds) {
			rt.Fatalf("%d input items for %d parts: %s", len(root.Get("input").Array()), len(kinds), wire)
		}

		out, err := multimodal.EncodeResponse(&canonical.Response{
			Model:     "doubao-embedding-vision",
			Embedding: &canonical.EmbeddingResult{Vectors: []canonical.EmbeddingVector{{Index: 0, Float: []float32{0.5, 0.25}}}},
			Usage:     canonical.Usage{InputTokens: 9},
		})
		if err != nil {
			rt.Fatalf("encode response: %v", err)
		}
		if data := gjson.GetBytes(out, "data"); !data.IsObject() || !data.Get("embedding").IsArray() || data.Get("index").Exists() {
			rt.Fatalf("data = %s", data.Raw)
		}

		texts := rapid.SliceOfN(rapid.SampledFrom([]string{"", "a brass lamp", "a paper book"}), 1, 4).Draw(rt, "texts")
		plain := textRequest(texts)
		plain.Model = "doubao-embedding-text-240715"
		wire, err = text.EncodeRequest(plain)
		if slices.Contains(texts, "") {
			if !refusedWithFailover(err) {
				rt.Fatalf("an empty string must not reach Ark, got %v: %s", err, wire)
			}
			return
		}
		if err != nil {
			rt.Fatalf("encode text request: %v", err)
		}
		sent := gjson.GetBytes(wire, "input")
		if sent.Type == gjson.String {
			if sent.Str == "" {
				rt.Fatalf("input is an empty string: %s", wire)
			}
			return
		}
		if len(sent.Array()) != len(texts) {
			rt.Fatalf("input = %s for %d texts", sent.Raw, len(texts))
		}
	})
}

func TestPropertyGeminiEmbeddingUsageModalities(t *testing.T) {
	fields := map[string]string{
		"google.embedding.create": "promptTokenDetails", "google.embedding.create~v1": "promptTokenDetails",
		"google.embedding.batch_create": "promptTokenDetails", "google.embedding.batch_create~v1": "promptTokenDetails",
		"google.embedding.create~vertex": "promptTokensDetails",
	}
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	jina := mustEndpoint(t, "jina.embedding.create")
	modalities := []string{"TEXT", "IMAGE", "VIDEO", "AUDIO", "DOCUMENT"}
	rapid.Check(t, func(rt *rapid.T) {
		key := rapid.SampledFrom(keys).Draw(rt, "endpoint")
		ep := mustEndpoint(t, key)
		tokens := map[string]int64{"TEXT": int64(rapid.IntRange(1, 4000).Draw(rt, "TEXT"))}
		media := int64(0)
		for _, modality := range modalities[1:] {
			tokens[modality] = int64(rapid.IntRange(0, 4000).Draw(rt, modality))
			media += tokens[modality]
		}
		total := tokens["TEXT"] + media
		var details []map[string]any
		for _, modality := range rapid.Permutation(modalities).Draw(rt, "order") {
			if tokens[modality] > 0 {
				details = append(details, map[string]any{"modality": modality, "tokenCount": tokens[modality]})
			}
		}
		body := map[string]any{"usageMetadata": map[string]any{"promptTokenCount": total, fields[key]: details}}
		if strings.Contains(key, "batch") {
			body["embeddings"] = []map[string]any{{"values": []float32{0.5}}}
		} else {
			body["embedding"] = map[string]any{"values": []float32{0.5}}
		}
		resp, err := ep.DecodeResponse(mustJSON(t, body))
		if err != nil {
			rt.Fatalf("%s: decode: %v", key, err)
		}
		u := resp.Usage
		if u.InputTokens != total || u.ImageInputTokens != tokens["IMAGE"] || u.VideoInputTokens != tokens["VIDEO"] ||
			u.InputAudioTokens != tokens["AUDIO"] || u.DocumentInputTokens != tokens["DOCUMENT"] {
			rt.Fatalf("%s: usage = %+v, the upstream reported %v", key, u, tokens)
		}
		out, err := ep.EncodeResponse(resp)
		if err != nil {
			rt.Fatalf("%s: encode: %v", key, err)
		}
		meta := gjson.GetBytes(out, "usageMetadata")
		if meta.Get("promptTokenCount").Int() != total {
			rt.Fatalf("%s: promptTokenCount = %s, want %d", key, meta.Get("promptTokenCount").Raw, total)
		}
		got := map[string]int64{}
		for _, item := range meta.Get(fields[key]).Array() {
			got[item.Get("modality").Str] += item.Get("tokenCount").Int()
		}
		for _, modality := range modalities {

			if want := tokens[modality]; got[modality] != want && (media > 0 || modality != "TEXT") {
				rt.Fatalf("%s: %s = %d after re-encoding, the upstream reported %d: %s", key, modality, got[modality], want, meta.Raw)
			}
		}
		out, err = jina.EncodeResponse(resp)
		if err != nil {
			rt.Fatalf("jina: encode: %v", err)
		}
		usage := gjson.GetBytes(out, "usage")
		if usage.Get("image_tokens").Int() != tokens["IMAGE"]+tokens["DOCUMENT"] || usage.Get("prompt_tokens").Int() != tokens["TEXT"] ||
			usage.Get("prompt_tokens").Int()+usage.Get("image_tokens").Int()+usage.Get("audio_tokens").Int()+usage.Get("video_tokens").Int() != usage.Get("total_tokens").Int() ||
			usage.Get("total_tokens").Int() != total {
			rt.Fatalf("jina usage = %s for %v", usage.Raw, tokens)
		}
	})
}
