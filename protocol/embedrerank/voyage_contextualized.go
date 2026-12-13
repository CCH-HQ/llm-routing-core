// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"fmt"
	"slices"
	"sort"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

const (
	voyageContextualizedMaxLists  = 1000
	voyageContextualizedMaxChunks = 16000
)

var voyageContextualizedEmbedding = &codec{
	id:               "voyage_contextualized_embedding",
	operation:        OperationEmbeddingCreate,
	maxInputs:        voyageContextualizedMaxLists,
	valueTypes:       allValueTypes,
	inputTypes:       true,
	contextualChunks: true,
	decodeRequest:    decodeVoyageContextualized,
	encodeRequest:    encodeVoyageContextualized,
	decodeResponse:   decodeVoyageContextualizedResponse,
	encodeResponse:   encodeVoyageContextualizedResponse,
}

const voyageAutoChunkingKey = "enable_auto_chunking"

var (
	voyageContextualizedExtras = []string{voyageAutoChunkingKey, "chunk_size", "chunk_overlap"}
	voyageContextualizedKnown  = keySet("inputs", "model", "input_type", "output_dimension", "output_dtype", "encoding_format",
		voyageAutoChunkingKey, "chunk_size", "chunk_overlap")
)

func decodeVoyageContextualized(body []byte, req *canonical.Request) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	lists := root.Get("inputs")
	if !lists.IsArray() || len(lists.Array()) == 0 {
		return fmt.Errorf("inputs must be a non-empty array")
	}
	emb := &canonical.EmbeddingRequest{}
	for i, list := range lists.Array() {
		switch {
		case list.Type == gjson.String:

			emb.Inputs = append(emb.Inputs, canonical.EmbeddingInput{Parts: []canonical.ContentBlock{textPart(list.Str)}})
			emb.ChunkGroups = append(emb.ChunkGroups, 1)
		case list.IsArray() && len(list.Array()) > 0:
			chunks := list.Array()
			for j, chunk := range chunks {
				if chunk.Type != gjson.String {
					return fmt.Errorf("inputs[%d][%d] must be a string", i, j)
				}
				emb.Inputs = append(emb.Inputs, canonical.EmbeddingInput{Parts: []canonical.ContentBlock{textPart(chunk.Str)}})
			}
			emb.ChunkGroups = append(emb.ChunkGroups, len(chunks))
		default:
			return fmt.Errorf("inputs[%d] must be a non-empty array of strings or a string", i)
		}
	}
	if t := root.Get("input_type"); t.Type == gjson.String {
		emb.InputType = voyageDialect.inputTypeOf(t.Str)
		if emb.InputType == "" {
			return fmt.Errorf("input_type %q is not a supported value", t.Str)
		}
	}
	if dims := root.Get("output_dimension"); dims.Type == gjson.Number {
		n := int(dims.Int())
		emb.Dimensions = &n
	}
	if err := voyageDialect.decodeValueTypes(root.Get("output_dtype"), emb); err != nil {
		return err
	}
	if root.Get("encoding_format").Str == "base64" {
		emb.WireEncoding = canonical.EmbeddingWireBase64
	}
	for _, key := range voyageContextualizedExtras {
		if value := root.Get(key); value.Exists() && value.Type != gjson.Null {
			if emb.Extras == nil {
				emb.Extras = canonical.Extras{}
			}
			emb.Extras[key] = []byte(value.Raw)
		}
	}
	req.Embedding = emb
	markPresent(req, body, "embedding.input", "inputs")
	markPresent(req, body, "embedding.dimensions", "output_dimension")
	markPresent(req, body, "embedding.encoding_format", "encoding_format")
	recordUnknownFields(req, body, "voyage", "embedding", OperationEmbeddingCreate, voyageContextualizedKnown)
	return nil
}

func serverChunking(emb *canonical.EmbeddingRequest) bool {
	return gjson.ParseBytes(emb.Extras[voyageAutoChunkingKey]).Type == gjson.True
}

func contextualOnlyReason(emb *canonical.EmbeddingRequest) string {
	switch {
	case emb.ContextualChunks():
		return "the request embeds the chunks of a document in the context of that document; only a contextualized chunk embedding endpoint returns such vectors"
	case serverChunking(emb):
		return "the request asks the upstream to chunk each document (enable_auto_chunking); only a contextualized chunk embedding endpoint does that"
	}
	return ""
}

func encodeVoyageContextualized(req *canonical.Request) ([]byte, error) {
	emb := req.Embedding
	texts := make([]string, len(emb.Inputs))
	for i, input := range emb.Inputs {
		if len(input.TokenIDs) > 0 {
			return nil, unprocessable("Voyage embeddings do not accept token id input")
		}
		text, err := requireText(input.Parts, "Voyage contextualized chunk embeddings")
		if err != nil {
			return nil, err
		}
		texts[i] = text
	}
	if len(texts) > voyageContextualizedMaxChunks {
		return nil, unprocessable(fmt.Sprintf("Voyage contextualized chunk embeddings take at most %d chunks per call; the request has %d", voyageContextualizedMaxChunks, len(texts)))
	}
	out := map[string]any{"model": req.Model}
	if serverChunking(emb) {

		out["inputs"] = texts
	} else {
		groups, err := chunkGroupsOf(emb)
		if err != nil {
			return nil, err
		}
		if len(groups) > voyageContextualizedMaxLists {
			return nil, unprocessable(fmt.Sprintf("Voyage contextualized chunk embeddings take at most %d documents per call; the request has %d", voyageContextualizedMaxLists, len(groups)))
		}
		lists := make([][]string, len(groups))
		start := 0
		for d, n := range groups {
			lists[d] = texts[start : start+n]
			start += n
		}
		out["inputs"] = lists
	}
	if emb.InputType != "" {
		voyageDialect.encodeInputType(req, out)
	}
	if emb.Dimensions != nil {
		out["output_dimension"] = *emb.Dimensions
	}
	types := emb.RequestedValueTypes()
	if types[0] != canonical.EmbeddingValueFloat {
		out["output_dtype"] = string(types[0])
	} else if emb.WireEncoding == canonical.EmbeddingWireBase64 {

		out["encoding_format"] = "base64"
	}
	if emb.Truncate != "" {
		auditLossyField(req, "$.truncate", "Voyage contextualized chunk embeddings have no truncation field")
	}
	if emb.Title != "" {
		auditLossyField(req, "$.title", "voyage has no document title field")
	}
	if emb.MaxTokens != nil {
		auditLossyField(req, "$.max_tokens", "voyage has no per-input token limit field")
	}
	if emb.User != "" {
		auditLossyField(req, "$.user", "voyage has no end-user field")
	}
	if err := encodeExtras(req, out, "voyage", keySet(voyageContextualizedExtras...)); err != nil {
		return nil, err
	}
	return marshal(out)
}

func chunkGroupsOf(emb *canonical.EmbeddingRequest) ([]int, error) {
	if len(emb.ChunkGroups) == 0 {
		groups := make([]int, len(emb.Inputs))
		for i := range groups {
			groups[i] = 1
		}
		return groups, nil
	}
	total := 0
	for d, n := range emb.ChunkGroups {
		if n <= 0 {
			return nil, fmt.Errorf("embedrerank: document %d has %d chunks", d, n)
		}
		total += n
	}
	if total != len(emb.Inputs) {
		return nil, fmt.Errorf("embedrerank: the chunk groups cover %d chunks, the request has %d inputs", total, len(emb.Inputs))
	}
	return emb.ChunkGroups, nil
}

func decodeVoyageContextualizedResponse(body []byte, full bool) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	resp := &canonical.Response{Model: root.Get("model").Str}
	if !full {
		return resp, nil
	}
	docs := root.Get("data").Array()
	sortByIndex(docs)
	result := &canonical.EmbeddingResult{}
	for d, doc := range docs {
		chunks := doc.Get("data").Array()
		sortByIndex(chunks)
		for c, chunk := range chunks {
			values, err := decodeVector(chunk.Get("embedding"))
			if err != nil {
				return nil, fmt.Errorf("data[%d].data[%d]: %w", d, c, err)
			}
			result.Vectors = append(result.Vectors, canonical.EmbeddingVector{Index: len(result.Vectors), Float: values})
		}
		result.ChunkGroups = append(result.ChunkGroups, len(chunks))
	}
	resp.Embedding = result
	return resp, nil
}

func sortByIndex(items []gjson.Result) {
	sort.SliceStable(items, func(i, j int) bool { return items[i].Get("index").Int() < items[j].Get("index").Int() })
}

func encodeVoyageContextualizedResponse(resp *canonical.Response) ([]byte, error) {
	result := resp.Embedding
	vectors := slices.Clone(result.Vectors)
	sort.SliceStable(vectors, func(i, j int) bool { return vectors[i].Index < vectors[j].Index })
	types := (&canonical.EmbeddingRequest{ValueTypes: result.ValueTypes}).RequestedValueTypes()
	groups := result.ChunkGroups
	total := 0
	for _, n := range groups {
		total += n
	}
	if total != len(vectors) {
		groups = make([]int, len(vectors))
		for i := range groups {
			groups[i] = 1
		}
	}
	data := make([]map[string]any, 0, len(groups))
	start := 0
	for d, n := range groups {
		chunks := make([]map[string]any, 0, n)
		for c, v := range vectors[start : start+n] {
			value, err := voyageVectorValue(v, types[0], result.WireEncoding)
			if err != nil {
				return nil, err
			}
			chunks = append(chunks, map[string]any{"object": "embedding", "embedding": value, "index": c})
		}
		data = append(data, map[string]any{"object": "list", "data": chunks, "index": d})
		start += n
	}
	return marshal(map[string]any{
		"object": "list",
		"data":   data,
		"model":  resp.Model,
		"usage":  map[string]any{"total_tokens": resp.Usage.InputTokens},
	})
}

// AlignVectorsWithInputs handles align vectors with inputs.
func AlignVectorsWithInputs(req *canonical.EmbeddingRequest, result *canonical.EmbeddingResult) error {
	if serverChunking(req) {
		if result.ChunkGroups != nil && len(result.ChunkGroups) != len(req.Inputs) {
			return fmt.Errorf("the upstream returned vectors for %d documents, the request has %d", len(result.ChunkGroups), len(req.Inputs))
		}
		return nil
	}
	if len(result.Vectors) != len(req.Inputs) {
		return fmt.Errorf("the upstream returned %d vectors for %d inputs", len(result.Vectors), len(req.Inputs))
	}
	seen := make([]bool, len(result.Vectors))
	sorted := true
	for i, v := range result.Vectors {
		if v.Index < 0 || v.Index >= len(seen) || seen[v.Index] {
			return fmt.Errorf("the upstream returned vector index %d for %d inputs", v.Index, len(req.Inputs))
		}
		seen[v.Index] = true
		sorted = sorted && v.Index == i
	}
	if !sorted {
		sort.Slice(result.Vectors, func(i, j int) bool { return result.Vectors[i].Index < result.Vectors[j].Index })
	}
	if result.ChunkGroups == nil {
		return nil
	}
	want, err := chunkGroupsOf(req)
	if err != nil {
		return err
	}
	if !slices.Equal(result.ChunkGroups, want) {
		return fmt.Errorf("the upstream grouped the vectors as %v, the request has the chunk groups %v", result.ChunkGroups, want)
	}
	return nil
}
