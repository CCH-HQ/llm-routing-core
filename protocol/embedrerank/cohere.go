// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"fmt"
	"slices"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

var cohereInputTypes = map[canonical.EmbeddingInputType]string{
	canonical.EmbeddingInputQuery:          "search_query",
	canonical.EmbeddingInputDocument:       "search_document",
	canonical.EmbeddingInputClassification: "classification",
	canonical.EmbeddingInputClustering:     "clustering",
	canonical.EmbeddingInputImage:          "image",
}

var cohereTruncate = map[canonical.EmbeddingTruncate]string{
	canonical.EmbeddingTruncateNone:  "NONE",
	canonical.EmbeddingTruncateStart: "START",
	canonical.EmbeddingTruncateEnd:   "END",
}

var cohereEmbed = &codec{
	id:              "cohere_embed",
	operation:       OperationEmbeddingCreate,
	maxInputs:       96,
	valueTypes:      allValueTypes,
	multiValueTypes: true,
	inputTypes:      true,
	decodeRequest:   decodeCohereEmbed,
	encodeRequest:   encodeCohereEmbed,
	decodeResponse:  decodeCohereEmbedResponse,
	encodeResponse:  encodeCohereEmbedResponse,
}

var cohereEmbedKnown = keySet("model", "input_type", "texts", "images", "inputs", "embedding_types", "output_dimension", "max_tokens", "truncate", "priority")

func decodeCohereEmbed(body []byte, req *canonical.Request) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	emb := &canonical.EmbeddingRequest{}
	for _, text := range root.Get("texts").Array() {
		emb.Inputs = append(emb.Inputs, canonical.EmbeddingInput{Parts: []canonical.ContentBlock{textPart(text.Str)}})
	}
	for _, image := range root.Get("images").Array() {
		emb.Inputs = append(emb.Inputs, canonical.EmbeddingInput{Parts: []canonical.ContentBlock{imagePart(image.Str)}})
	}
	for i, item := range root.Get("inputs").Array() {
		var input canonical.EmbeddingInput
		for j, content := range item.Get("content").Array() {
			switch content.Get("type").Str {
			case "text":
				input.Parts = append(input.Parts, textPart(content.Get("text").Str))
			case "image_url":
				input.Parts = append(input.Parts, imagePart(content.Get("image_url.url").Str))
			default:
				return fmt.Errorf("inputs[%d].content[%d] has an unsupported type %q", i, j, content.Get("type").Str)
			}
		}
		emb.Inputs = append(emb.Inputs, input)
	}
	if len(emb.Inputs) == 0 {
		return fmt.Errorf("one of texts, images or inputs is required")
	}
	if wire := root.Get("input_type").Str; wire != "" {
		for t, v := range cohereInputTypes {
			if v == wire {
				emb.InputType = t
			}
		}
		if emb.InputType == "" {
			return fmt.Errorf("input_type %q is not supported", wire)
		}
	}
	for _, t := range root.Get("embedding_types").Array() {
		if t.Str == "base64" {
			emb.WireEncoding = canonical.EmbeddingWireBase64
			continue
		}
		vt := canonical.EmbeddingValueType(t.Str)
		if !slices.Contains(allValueTypes, vt) {
			return fmt.Errorf("embedding_types %q is not supported", t.Str)
		}
		emb.ValueTypes = append(emb.ValueTypes, vt)
	}
	if dims := root.Get("output_dimension"); dims.Type == gjson.Number {
		n := int(dims.Int())
		emb.Dimensions = &n
	}
	if maxTokens := root.Get("max_tokens"); maxTokens.Type == gjson.Number {
		n := int(maxTokens.Int())
		emb.MaxTokens = &n
	}
	if wire := root.Get("truncate").Str; wire != "" {
		for t, v := range cohereTruncate {
			if v == wire {
				emb.Truncate = t
			}
		}
	}
	if priority := root.Get("priority"); priority.Exists() {
		emb.Extras = canonical.Extras{"priority": []byte(priority.Raw)}
	}
	req.Embedding = emb
	markPresent(req, body, "embedding.input", "texts")
	recordUnknownFields(req, body, "cohere", "embedding", OperationEmbeddingCreate, cohereEmbedKnown)
	return nil
}

func encodeCohereEmbed(req *canonical.Request) ([]byte, error) {
	emb := req.Embedding
	out := map[string]any{"model": req.Model}
	allText := true
	for _, input := range emb.Inputs {
		if len(input.TokenIDs) > 0 {
			return nil, unprocessable("Cohere embeddings do not accept token id input")
		}
		if !input.TextOnly() {
			allText = false
		}
	}
	if allText {
		texts := make([]string, len(emb.Inputs))
		for i, input := range emb.Inputs {
			texts[i] = input.Text()
		}
		out["texts"] = texts
	} else {
		inputs := make([]map[string]any, 0, len(emb.Inputs))
		for _, input := range emb.Inputs {
			content := make([]map[string]any, 0, len(input.Parts))
			for _, part := range input.Parts {
				switch part.Type {
				case canonical.ContentTypeText:
					content = append(content, map[string]any{"type": "text", "text": part.Text})
				case canonical.ContentTypeImage:
					content = append(content, map[string]any{"type": "image_url", "image_url": map[string]any{"url": imageRef(part.Image)}})
				default:
					return nil, unprocessable("Cohere embeddings accept text and image input; the request has a " + string(part.Type) + " part")
				}
			}
			inputs = append(inputs, map[string]any{"content": content})
		}
		out["inputs"] = inputs
	}
	switch value, ok := cohereInputTypes[emb.InputType]; {
	case ok:
		out["input_type"] = value
	case emb.InputType == "":

		out["input_type"] = "search_document"
		auditTransformedField(req, "$.input_type", "Cohere requires input_type; the request declares none, search_document is used")
	default:
		out["input_type"] = "search_document"
		auditLossyField(req, "$.input_type", "Cohere has no input type for "+string(emb.InputType)+"; search_document is used")
	}
	types := emb.RequestedValueTypes()
	names := make([]string, len(types))
	for i, t := range types {
		names[i] = string(t)
	}
	out["embedding_types"] = names
	if emb.Dimensions != nil {
		out["output_dimension"] = *emb.Dimensions
	}
	if emb.MaxTokens != nil {
		out["max_tokens"] = *emb.MaxTokens
	}
	if value, ok := cohereTruncate[emb.Truncate]; ok {
		out["truncate"] = value
	}
	if emb.Title != "" {
		auditLossyField(req, "$.title", "Cohere has no document title field")
	}
	if emb.User != "" {
		auditLossyField(req, "$.user", "Cohere has no end-user field")
	}
	if err := encodeExtras(req, out, "cohere", keySet("priority")); err != nil {
		return nil, err
	}
	return marshal(out)
}

func decodeCohereEmbedResponse(body []byte, full bool) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	resp := &canonical.Response{ID: root.Get("id").Str, ProviderResponseID: root.Get("id").Str}
	if !full {
		return resp, nil
	}
	embeddings := root.Get("embeddings")

	if embeddings.IsArray() {
		embeddings = gjson.Parse(`{"float":` + embeddings.Raw + `}`)
	}
	var vectors []canonical.EmbeddingVector
	var err error
	embeddings.ForEach(func(key, value gjson.Result) bool {
		for i, row := range value.Array() {
			for len(vectors) <= i {
				vectors = append(vectors, canonical.EmbeddingVector{Index: len(vectors)})
			}
			if err = setTypedVector(&vectors[i], canonical.EmbeddingValueType(key.Str), row); err != nil {
				return false
			}
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	resp.Embedding = &canonical.EmbeddingResult{Vectors: vectors}
	return resp, nil
}

func encodeCohereEmbedResponse(resp *canonical.Response) ([]byte, error) {
	result := resp.Embedding
	types := (&canonical.EmbeddingRequest{ValueTypes: result.ValueTypes}).RequestedValueTypes()
	byType := map[string]any{}
	for _, t := range types {
		rows := make([]any, 0, len(result.Vectors))
		for _, v := range result.Vectors {
			if !v.HasValueType(t) {
				return nil, fmt.Errorf("vector %d has no %s values", v.Index, t)
			}
			rows = append(rows, typedValues(v, t))
		}
		byType[string(t)] = rows
	}
	if result.WireEncoding == canonical.EmbeddingWireBase64 {
		rows := make([]string, 0, len(result.Vectors))
		for _, v := range result.Vectors {
			rows = append(rows, canonical.EncodeFloat32Base64(v.Float))
		}
		byType["base64"] = rows
	}
	billed := map[string]any{"input_tokens": resp.Usage.InputTokens - resp.Usage.ImageInputTokens}
	if resp.Usage.ImageInputCount > 0 {
		billed["images"] = resp.Usage.ImageInputCount
	}
	if resp.Usage.ImageInputTokens > 0 {
		billed["image_tokens"] = resp.Usage.ImageInputTokens
	}
	out := map[string]any{
		"id":            resp.ID,
		"embeddings":    byType,
		"response_type": "embeddings_by_type",
		"meta":          map[string]any{"api_version": map[string]any{"version": "2"}, "billed_units": billed},
	}
	return marshal(out)
}

var (
	cohereRerankV2 = &codec{
		id:             "cohere_rerank",
		operation:      OperationRerankCreate,
		relevantSpans:  true,
		decodeRequest:  decodeCohereRerank,
		encodeRequest:  func(req *canonical.Request) ([]byte, error) { return encodeCohereRerank(req, false) },
		decodeResponse: decodeCohereRerankResponse,
		encodeResponse: func(resp *canonical.Response) ([]byte, error) { return encodeCohereRerankResponse(resp, false) },
	}

	cohereRerankV1 = &codec{
		id:             "cohere_rerank_v1",
		operation:      OperationRerankCreate,
		decodeRequest:  decodeCohereRerank,
		encodeRequest:  func(req *canonical.Request) ([]byte, error) { return encodeCohereRerank(req, true) },
		decodeResponse: decodeCohereRerankResponse,
		encodeResponse: func(resp *canonical.Response) ([]byte, error) { return encodeCohereRerankResponse(resp, true) },
	}
)

var cohereRerankKnown = keySet("model", "query", "documents", "top_n", "return_documents", "max_tokens_per_doc", "max_chunks_per_doc", "rank_fields", "priority", "relevant_spans")

func decodeCohereRerank(body []byte, req *canonical.Request) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	rerank, err := decodeRerankCommon(root, "query", "documents", "top_n", "return_documents")
	if err != nil {
		return err
	}
	if maxTokens := root.Get("max_tokens_per_doc"); maxTokens.Type == gjson.Number {
		n := int(maxTokens.Int())
		rerank.MaxTokensPerDoc = &n
	}
	extras := canonical.Extras{}
	for _, key := range []string{"max_chunks_per_doc", "rank_fields", "priority", "relevant_spans"} {
		if value := root.Get(key); value.Exists() {
			extras[key] = []byte(value.Raw)
		}
	}
	if len(extras) > 0 {
		rerank.Extras = extras
	}
	req.Rerank = rerank
	markPresent(req, body, "rerank.query", "query")
	markPresent(req, body, "rerank.documents", "documents")
	recordUnknownFields(req, body, "cohere", "rerank", OperationRerankCreate, cohereRerankKnown)
	return nil
}

func encodeCohereRerank(req *canonical.Request, v1 bool) ([]byte, error) {
	rerank := req.Rerank
	query, err := requireText(rerank.Query.Parts, "Cohere rerank query")
	if err != nil {
		return nil, err
	}
	docs, err := rerankTexts(rerank, "Cohere rerank documents")
	if err != nil {
		return nil, err
	}
	out := map[string]any{"model": req.Model, "query": query, "documents": docs}
	if rerank.TopN != nil {
		out["top_n"] = *rerank.TopN
	}
	if rerank.MaxTokensPerDoc != nil {
		if v1 {
			auditLossyField(req, "$.max_tokens_per_doc", "Cohere v1 rerank has no max_tokens_per_doc")
		} else {
			out["max_tokens_per_doc"] = *rerank.MaxTokensPerDoc
		}
	}
	if rerank.ReturnDocuments && v1 {
		out["return_documents"] = true
	}
	auditRerankLossy(req, "Cohere")
	known := keySet("priority", "relevant_spans")
	if v1 {
		known = keySet("max_chunks_per_doc", "rank_fields")
	}
	encodeRerankExtras(req, out, "cohere", known)
	return marshal(out)
}

func decodeCohereRerankResponse(body []byte, full bool) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	resp := &canonical.Response{ID: root.Get("id").Str, ProviderResponseID: root.Get("id").Str}
	if !full {
		return resp, nil
	}
	result, err := decodeRerankResults(root.Get("results"), "relevance_score")
	if err != nil {
		return nil, err
	}

	spans := map[int64][]gjson.Result{}
	for _, item := range root.Get("results").Array() {
		if list := item.Get("relevant_spans"); list.IsArray() {
			spans[item.Get("index").Int()] = list.Array()
		}
	}
	for i := range result.Results {
		hit := &result.Results[i]
		list, ok := spans[int64(hit.Index)]
		if !ok {
			continue
		}
		hit.RelevantSpans = make([]canonical.RerankSpan, len(list))
		for j, span := range list {
			score, err := finiteNumber(span.Get("score"), fmt.Sprintf("the relevant span %d of document %d", j, hit.Index))
			if err != nil {
				return nil, err
			}
			hit.RelevantSpans[j] = canonical.RerankSpan{Start: int(span.Get("start").Int()), End: int(span.Get("end").Int()), Score: score}
		}
	}
	result.ID = root.Get("id").Str
	resp.Rerank = result
	return resp, nil
}

func encodeCohereRerankResponse(resp *canonical.Response, v1 bool) ([]byte, error) {
	results := make([]map[string]any, 0, len(resp.Rerank.Results))
	for _, hit := range resp.Rerank.Results {
		item := map[string]any{"index": hit.Index, "relevance_score": hit.Score}
		if v1 && resp.Rerank.ReturnDocuments && hit.Document != nil {
			item["document"] = map[string]any{"text": hit.Document.Text()}
		}
		if !v1 && hit.RelevantSpans != nil {
			list := make([]map[string]any, len(hit.RelevantSpans))
			for j, span := range hit.RelevantSpans {
				list[j] = map[string]any{"start": span.Start, "end": span.End, "score": span.Score}
			}
			item["relevant_spans"] = list
		}
		results = append(results, item)
	}
	billed := map[string]any{"search_units": resp.Usage.RerankSearchUnits}
	meta := map[string]any{"api_version": map[string]any{"version": "2"}, "billed_units": billed}
	if v1 {
		meta["api_version"] = map[string]any{"version": "1"}
	}
	if resp.Usage.InputTokens > 0 {
		meta["tokens"] = map[string]any{"input_tokens": resp.Usage.InputTokens}
	}
	return marshal(map[string]any{"id": resp.Rerank.ID, "results": results, "meta": meta})
}
