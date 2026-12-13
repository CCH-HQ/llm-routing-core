// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"fmt"
	"slices"
	"sort"

	"github.com/tidwall/gjson"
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
	decodeEmbedding:  decodeVoyageContextualized,
	encodeEmbedding:  encodeVoyageContextualized,
	decodeResponse:   decodeVoyageContextualizedResponse,
	encodeResponse:   encodeVoyageContextualizedResponse,
}

const voyageAutoChunkingKey = "enable_auto_chunking"

var (
	voyageContextualizedExtras = []string{voyageAutoChunkingKey, "chunk_size", "chunk_overlap"}
	voyageContextualizedKnown  = keySet("inputs", "model", "input_type", "output_dimension", "output_dtype", "encoding_format",
		voyageAutoChunkingKey, "chunk_size", "chunk_overlap")
)

func decodeVoyageContextualized(body []byte, emb *EmbeddingRequest, audit *DecodeAudit) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	lists := root.Get("inputs")
	if !lists.IsArray() || len(lists.Array()) == 0 {
		return fmt.Errorf("inputs must be a non-empty array")
	}
	for i, list := range lists.Array() {
		switch {
		case list.Type == gjson.String:

			emb.Inputs = append(emb.Inputs, EmbeddingInput{Parts: []Part{TextPart(list.Str)}})
			emb.ChunkGroups = append(emb.ChunkGroups, 1)
		case list.IsArray() && len(list.Array()) > 0:
			chunks := list.Array()
			for j, chunk := range chunks {
				if chunk.Type != gjson.String {
					return fmt.Errorf("inputs[%d][%d] must be a string", i, j)
				}
				emb.Inputs = append(emb.Inputs, EmbeddingInput{Parts: []Part{TextPart(chunk.Str)}})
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
		emb.WireEncoding = WireBase64
	}
	for _, key := range voyageContextualizedExtras {
		if value := root.Get(key); value.Exists() && value.Type != gjson.Null {
			if emb.Extras == nil {
				emb.Extras = Extras{}
			}
			emb.Extras[key] = []byte(value.Raw)
		}
	}
	audit.markPresent(body, "embedding.input", "inputs")
	audit.markPresent(body, "embedding.dimensions", "output_dimension")
	audit.markPresent(body, "embedding.encoding_format", "encoding_format")
	audit.recordUnknownFields(body, voyageContextualizedKnown)
	return nil
}

func serverChunking(emb *EmbeddingRequest) bool {
	return gjson.ParseBytes(emb.Extras[voyageAutoChunkingKey]).Type == gjson.True
}

func contextualOnlyReason(emb *EmbeddingRequest) string {
	switch {
	case emb.ContextualChunks():
		return "the request embeds the chunks of a document in the context of that document; only a contextualized chunk embedding endpoint returns such vectors"
	case serverChunking(emb):
		return "the request asks the upstream to chunk each document (enable_auto_chunking); only a contextualized chunk embedding endpoint does that"
	}
	return ""
}

func encodeVoyageContextualized(emb *EmbeddingRequest, audit Auditor) ([]byte, error) {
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
	out := map[string]any{"model": emb.Model}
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
		voyageDialect.encodeInputType(emb, out, audit)
	}
	if emb.Dimensions != nil {
		out["output_dimension"] = *emb.Dimensions
	}
	types := emb.RequestedValueTypes()
	if types[0] != ValueFloat {
		out["output_dtype"] = string(types[0])
	} else if emb.WireEncoding == WireBase64 {

		out["encoding_format"] = "base64"
	}
	if emb.Truncate != "" {
		audit.AuditLossy("$.truncate", "Voyage contextualized chunk embeddings have no truncation field")
	}
	if emb.Title != "" {
		audit.AuditLossy("$.title", "voyage has no document title field")
	}
	if emb.MaxTokens != nil {
		audit.AuditLossy("$.max_tokens", "voyage has no per-input token limit field")
	}
	if emb.User != "" {
		audit.AuditLossy("$.user", "voyage has no end-user field")
	}
	if err := encodeExtras(emb.Extras, out, "voyage", keySet(voyageContextualizedExtras...), audit); err != nil {
		return nil, err
	}
	return marshal(out)
}

func chunkGroupsOf(emb *EmbeddingRequest) ([]int, error) {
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
			return nil, fmt.Errorf("retrieval: document %d has %d chunks", d, n)
		}
		total += n
	}
	if total != len(emb.Inputs) {
		return nil, fmt.Errorf("retrieval: the chunk groups cover %d chunks, the request has %d inputs", total, len(emb.Inputs))
	}
	return emb.ChunkGroups, nil
}

func decodeVoyageContextualizedResponse(body []byte, full bool) (*Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	resp := &Response{Model: root.Get("model").Str}
	if !full {
		return resp, nil
	}
	docs := root.Get("data").Array()
	sortByIndex(docs)
	result := &EmbeddingResult{}
	for d, doc := range docs {
		chunks := doc.Get("data").Array()
		sortByIndex(chunks)
		for c, chunk := range chunks {
			values, err := decodeVector(chunk.Get("embedding"))
			if err != nil {
				return nil, fmt.Errorf("data[%d].data[%d]: %w", d, c, err)
			}
			result.Vectors = append(result.Vectors, EmbeddingVector{Index: len(result.Vectors), Float: values})
		}
		result.ChunkGroups = append(result.ChunkGroups, len(chunks))
	}
	resp.Embedding = result
	return resp, nil
}

func sortByIndex(items []gjson.Result) {
	sort.SliceStable(items, func(i, j int) bool { return items[i].Get("index").Int() < items[j].Get("index").Int() })
}

func encodeVoyageContextualizedResponse(resp *Response) ([]byte, error) {
	result := resp.Embedding
	vectors := slices.Clone(result.Vectors)
	sort.SliceStable(vectors, func(i, j int) bool { return vectors[i].Index < vectors[j].Index })
	types := requestedValueTypes(result.ValueTypes)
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
