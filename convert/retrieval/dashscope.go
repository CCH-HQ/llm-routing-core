// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
)

var dashScopeTextTypes = map[InputType]string{
	InputQuery:    "query",
	InputDocument: "document",
}

var (
	dashScopeEmbedding = &codec{
		id:        "dashscope_embedding",
		operation: OperationEmbeddingCreate,
		maxInputs: 10,
		maxInputsByModel: []modelLimit{
			{prefix: "qwen3.7-text-embedding", limit: 20},
			{prefix: "text-embedding-v1", limit: 25},
			{prefix: "text-embedding-v2", limit: 25},
		},
		inputTypes:      true,
		sparseVectors:   true,
		decodeEmbedding: decodeDashScopeEmbedding,
		encodeEmbedding: encodeDashScopeEmbedding,
		decodeResponse:  decodeDashScopeEmbeddingResponse,
		encodeResponse:  encodeDashScopeEmbeddingResponse,
	}
	dashScopeMultimodalEmbedding = &codec{
		id:              "dashscope_multimodal_embedding",
		operation:       OperationEmbeddingCreate,
		maxInputs:       20,
		decodeEmbedding: decodeDashScopeMultimodal,
		encodeEmbedding: encodeDashScopeMultimodal,
		decodeResponse:  decodeDashScopeEmbeddingResponse,
		encodeResponse:  encodeDashScopeMultimodalResponse,
	}
)

var dashScopeMultimodalParams = []string{"fps", "output_type", "instruct", "res_level", "max_video_frames"}

const (
	dashScopeFusionFlagModel  = "qwen3-vl-embedding"
	dashScopeAlwaysFusedModel = "qwen2.5-vl-embedding"
)

func dashScopeFusedItemModel(model string) bool {
	return strings.HasPrefix(model, "tongyi-embedding-vision-plus-2026-03-06") || strings.HasPrefix(model, "tongyi-embedding-vision-flash-2026-03-06")
}

var dashScopeEmbeddingKnown = keySet("model", "input", "parameters")

func decodeDashScopeEmbedding(body []byte, emb *EmbeddingRequest, audit *DecodeAudit) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	texts := root.Get("input.texts")
	if texts.Type == gjson.String {
		texts = gjson.Parse(`[` + texts.Raw + `]`)
	}
	if !texts.IsArray() || len(texts.Array()) == 0 {
		return fmt.Errorf("input.texts must be a non-empty array")
	}
	for _, text := range texts.Array() {
		emb.Inputs = append(emb.Inputs, EmbeddingInput{Parts: []Part{TextPart(text.Str)}})
	}
	params := root.Get("parameters")
	if t := params.Get("text_type").Str; t != "" {
		for k, v := range dashScopeTextTypes {
			if v == t {
				emb.InputType = k
			}
		}
		if emb.InputType == "" {
			return fmt.Errorf("parameters.text_type %q is not supported", t)
		}
	}
	if dims := params.Get("dimension"); dims.Type == gjson.Number {
		n := int(dims.Int())
		emb.Dimensions = &n
	}
	extras := Extras{}
	for _, key := range []string{"output_type", "instruct"} {
		if value := params.Get(key); value.Exists() {
			extras[key] = []byte(value.Raw)
		}
	}
	if len(extras) > 0 {
		emb.Extras = extras
	}
	audit.markPresent(body, "embedding.input", "input")
	audit.recordUnknownFields(body, dashScopeEmbeddingKnown)
	return nil
}

func encodeDashScopeEmbedding(emb *EmbeddingRequest, audit Auditor) ([]byte, error) {
	texts := make([]string, 0, len(emb.Inputs))
	for _, input := range emb.Inputs {
		if len(input.TokenIDs) > 0 {
			return nil, unprocessable("DashScope embeddings do not accept token id input")
		}
		text, err := requireText(input.Parts, "DashScope text embeddings")
		if err != nil {
			return nil, err
		}
		texts = append(texts, text)
	}
	params := map[string]any{}
	if t, ok := dashScopeTextTypes[emb.InputType]; ok {
		params["text_type"] = t
	} else if emb.InputType != "" {
		audit.AuditLossy("$.parameters.text_type", "DashScope has no text type for "+string(emb.InputType))
	}
	if emb.Dimensions != nil {
		params["dimension"] = *emb.Dimensions
	}
	auditDashScopeEmbeddingLossy(emb, audit)
	if err := encodeExtras(emb.Extras, params, "dashscope", keySet("output_type", "instruct"), audit); err != nil {
		return nil, err
	}
	out := map[string]any{"model": emb.Model, "input": map[string]any{"texts": texts}}
	if len(params) > 0 {
		out["parameters"] = params
	}
	return marshal(out)
}

func auditDashScopeEmbeddingLossy(emb *EmbeddingRequest, audit Auditor) {
	if emb.Truncate != "" {
		audit.AuditLossy("$.truncate", "DashScope embeddings have no truncation field")
	}
	if emb.Title != "" {
		audit.AuditLossy("$.title", "DashScope embeddings have no document title field")
	}
	if emb.User != "" {
		audit.AuditLossy("$.user", "DashScope has no end-user field")
	}
}

func decodeDashScopeMultimodal(body []byte, emb *EmbeddingRequest, audit *DecodeAudit) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	contents := root.Get("input.contents")
	if !contents.IsArray() || len(contents.Array()) == 0 {
		return fmt.Errorf("input.contents must be a non-empty array")
	}
	params := root.Get("parameters")

	fuseAll := params.Get("enable_fusion").Type == gjson.True || strings.HasPrefix(root.Get("model").Str, dashScopeAlwaysFusedModel)
	var fused EmbeddingInput
	for i, content := range contents.Array() {
		parts, err := dashScopeContentParts(content)
		if err != nil {
			return fmt.Errorf("input.contents[%d] %w", i, err)
		}
		if fuseAll {
			fused.Parts = append(fused.Parts, parts...)
			continue
		}
		emb.Inputs = append(emb.Inputs, EmbeddingInput{Parts: parts})
	}
	if fuseAll {
		emb.Inputs = []EmbeddingInput{fused}
	}
	if dims := params.Get("dimension"); dims.Type == gjson.Number {
		n := int(dims.Int())
		emb.Dimensions = &n
	}
	extras := Extras{}
	for _, key := range dashScopeMultimodalParams {
		if value := params.Get(key); value.Exists() {
			extras[key] = []byte(value.Raw)
		}
	}
	if len(extras) > 0 {
		emb.Extras = extras
	}
	audit.markPresent(body, "embedding.input", "input")
	audit.recordUnknownFields(body, dashScopeEmbeddingKnown)
	return nil
}

func dashScopeContentParts(content gjson.Result) ([]Part, error) {
	if content.Type == gjson.String {
		return []Part{TextPart(content.Str)}, nil
	}
	var parts []Part
	if text := content.Get("text"); text.Type == gjson.String {
		parts = append(parts, TextPart(text.Str))
	}
	if image := content.Get("image"); image.Type == gjson.String {
		parts = append(parts, imagePart(image.Str))
	}
	if video := content.Get("video"); video.Type == gjson.String {
		parts = append(parts, mediaPart(video.Str, "video/mp4"))
	}
	for _, img := range content.Get("multi_images").Array() {
		if img.Type == gjson.String {
			parts = append(parts, imagePart(img.Str))
		}
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("has no text, image, video or multi_images")
	}
	return parts, nil
}

func encodeDashScopeMultimodal(emb *EmbeddingRequest, audit Auditor) ([]byte, error) {
	contents := make([]map[string]any, 0, len(emb.Inputs))
	fuseAll := false
	for i, input := range emb.Inputs {
		if len(input.TokenIDs) > 0 {
			return nil, unprocessable("DashScope embeddings do not accept token id input")
		}
		items, requestWide, err := dashScopeContents(emb.Model, input)
		if err != nil {
			return nil, fmt.Errorf("input %d: %w", i, err)
		}
		if requestWide {
			if len(emb.Inputs) != 1 {
				return nil, unprocessable("DashScope " + emb.Model + " fuses the whole request into one vector; a fused input must be the only input of the call")
			}
			fuseAll = true
		}
		contents = append(contents, items...)
	}
	params := map[string]any{}
	if fuseAll && strings.HasPrefix(emb.Model, dashScopeFusionFlagModel) {
		params["enable_fusion"] = true
	}
	if emb.Dimensions != nil {
		params["dimension"] = *emb.Dimensions
	}
	if emb.InputType != "" {
		audit.AuditLossy("$.parameters.text_type", "DashScope multimodal embeddings have no input type")
	}
	auditDashScopeEmbeddingLossy(emb, audit)
	if err := encodeExtras(emb.Extras, params, "dashscope", keySet(dashScopeMultimodalParams...), audit); err != nil {
		return nil, err
	}
	out := map[string]any{"model": emb.Model, "input": map[string]any{"contents": contents}}
	if len(params) > 0 {
		out["parameters"] = params
	}
	return marshal(out)
}

func dashScopeContents(model string, input EmbeddingInput) (items []map[string]any, requestWide bool, err error) {
	if len(input.Parts) == 1 {
		item, err := dashScopeContent(input.Parts[0])
		if err != nil {
			return nil, false, err
		}
		return []map[string]any{item}, false, nil
	}
	if strings.HasPrefix(model, dashScopeFusionFlagModel) || strings.HasPrefix(model, dashScopeAlwaysFusedModel) {
		for _, part := range input.Parts {
			item, err := dashScopeContent(part)
			if err != nil {
				return nil, false, err
			}
			items = append(items, item)
		}
		return items, true, nil
	}
	images := make([]string, 0, len(input.Parts))
	for _, part := range input.Parts {
		if part.Type == PartImage {
			images = append(images, imageRef(part))
		}
	}
	if len(images) == len(input.Parts) {
		return []map[string]any{{"multi_images": images}}, false, nil
	}
	if !dashScopeFusedItemModel(model) {
		return nil, false, unprocessable("DashScope multimodal embeddings combine several parts only as multi_images")
	}
	fused := map[string]any{}
	for _, part := range input.Parts {
		item, err := dashScopeContent(part)
		if err != nil {
			return nil, false, err
		}
		for key, value := range item {
			if _, dup := fused[key]; dup {
				return nil, false, unprocessable("DashScope fuses at most one " + key + " per content item")
			}
			fused[key] = value
		}
	}
	return []map[string]any{fused}, false, nil
}

func dashScopeContent(part Part) (map[string]any, error) {
	switch part.Type {
	case PartText:
		return map[string]any{"text": part.Text}, nil
	case PartImage:
		return map[string]any{"image": imageRef(part)}, nil
	case PartDocument:
		if mediaKind(part) == "video" {
			return map[string]any{"video": documentRef(part)}, nil
		}
	}
	return nil, unprocessable("DashScope multimodal embeddings accept text, image and video input; the request has a " + string(part.Type) + " part")
}

func decodeDashScopeEmbeddingResponse(body []byte, full bool) (*Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	resp := &Response{ID: root.Get("request_id").Str, ProviderResponseID: root.Get("request_id").Str}
	if !full {
		return resp, nil
	}
	result := &EmbeddingResult{}
	for i, item := range root.Get("output.embeddings").Array() {
		index := item.Get("text_index")
		if !index.Exists() {
			index = item.Get("index")
		}
		vector := EmbeddingVector{Index: int(index.Int()), InputKind: item.Get("type").Str}
		if dense := item.Get("embedding"); dense.Exists() {
			values, err := floatArray(dense)
			if err != nil {
				return nil, fmt.Errorf("output.embeddings[%d].embedding: %w", i, err)
			}
			vector.Float = values
		}
		if sparse := item.Get("sparse_embedding"); sparse.IsArray() {
			vector.Sparse = &SparseEmbedding{}
			for j, entry := range sparse.Array() {
				value := entry.Get("value").Float()
				if !finiteFloat32(value) {
					return nil, fmt.Errorf("output.embeddings[%d].sparse_embedding[%d].value (%s) is not a finite float32 value", i, j, entry.Get("value").Raw)
				}
				vector.Sparse.Indices = append(vector.Sparse.Indices, int(entry.Get("index").Int()))
				vector.Sparse.Values = append(vector.Sparse.Values, value)
				if token := entry.Get("token"); token.Type == gjson.String {
					vector.Sparse.Tokens = append(vector.Sparse.Tokens, token.Str)
				}
			}
			if len(vector.Sparse.Tokens) != 0 && len(vector.Sparse.Tokens) != len(vector.Sparse.Indices) {
				return nil, fmt.Errorf("output.embeddings[%d].sparse_embedding: some entries have a token and some do not", i)
			}
		}
		result.Vectors = append(result.Vectors, vector)
	}
	resp.Embedding = result
	return resp, nil
}

func encodeDashScopeEmbeddingResponse(resp *Response) ([]byte, error) {
	embeddings := make([]map[string]any, 0, len(resp.Embedding.Vectors))
	for _, v := range resp.Embedding.Vectors {
		item := map[string]any{"text_index": v.Index, "embedding": floatValues(v)}
		if v.Sparse != nil {
			if len(v.Sparse.Indices) != len(v.Sparse.Values) {
				return nil, fmt.Errorf("vector %d is a sparse vector without dimension indices; DashScope cannot carry it", v.Index)
			}
			sparse := make([]map[string]any, len(v.Sparse.Indices))
			for i := range v.Sparse.Indices {
				sparse[i] = map[string]any{"index": v.Sparse.Indices[i], "value": v.Sparse.Values[i]}
				if len(v.Sparse.Tokens) == len(v.Sparse.Indices) {
					sparse[i]["token"] = v.Sparse.Tokens[i]
				}
			}
			item["sparse_embedding"] = sparse
		}
		embeddings = append(embeddings, item)
	}
	return marshal(map[string]any{
		"output":     map[string]any{"embeddings": embeddings},
		"usage":      map[string]any{"total_tokens": resp.Usage.InputTokens},
		"request_id": resp.ID,
	})
}

func encodeDashScopeMultimodalResponse(resp *Response) ([]byte, error) {
	embeddings := make([]map[string]any, 0, len(resp.Embedding.Vectors))
	for _, v := range resp.Embedding.Vectors {
		item := map[string]any{"index": v.Index, "embedding": floatValues(v)}

		kind := v.InputKind
		if kind == "" && v.Index >= 0 && v.Index < len(resp.Embedding.InputKinds) {
			kind = resp.Embedding.InputKinds[v.Index]
		}
		if kind != "" {
			item["type"] = kind
		}
		embeddings = append(embeddings, item)
	}
	usage := map[string]any{
		"input_tokens": resp.Usage.InputTokens - resp.Usage.ImageInputTokens,
		"total_tokens": resp.Usage.InputTokens,
	}
	if resp.Usage.ImageInputTokens > 0 {
		usage["image_tokens"] = resp.Usage.ImageInputTokens
	}
	if resp.Usage.ImageInputCount > 0 {
		usage["image_count"] = resp.Usage.ImageInputCount
	}
	if resp.Usage.VideoInputMillis > 0 {
		usage["duration"] = resp.Usage.VideoInputMillis / 1000
	}
	return marshal(map[string]any{"output": map[string]any{"embeddings": embeddings}, "usage": usage, "request_id": resp.ID})
}

const (
	dashScopeRerankMaxDocuments = 500
	dashScopeVLRerankModel      = "qwen3-vl-rerank"
	dashScopeVLRerankMaxTexts   = 100
	dashScopeVLRerankMaxImages  = 40
	dashScopeVLRerankMaxVideos  = 4
)

var dashScopeRerankParams = []string{"fps"}

var (
	dashScopeRerank = &codec{
		id:             "dashscope_rerank",
		operation:      OperationRerankCreate,
		decodeRerank:   decodeDashScopeRerank,
		encodeRerank:   encodeDashScopeRerank,
		decodeResponse: decodeDashScopeRerankResponse,
		encodeResponse: encodeDashScopeRerankResponse,
	}
	dashScopeCompatibleRerank = &codec{
		id:             "dashscope_compatible_rerank",
		operation:      OperationRerankCreate,
		decodeRerank:   decodeDashScopeCompatibleRerank,
		encodeRerank:   encodeDashScopeCompatibleRerank,
		decodeResponse: decodeDashScopeCompatibleRerankResponse,
		encodeResponse: encodeDashScopeCompatibleRerankResponse,
	}
)

func decodeDashScopeRerank(body []byte, rr *RerankRequest, audit *DecodeAudit) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	if err := decodeRerankCommon(rr, root.Get("input"), "query", "documents", "", ""); err != nil {
		return err
	}
	params := root.Get("parameters")
	if topN := params.Get("top_n"); topN.Type == gjson.Number {
		n := int(topN.Int())
		rr.TopN = &n
	}
	rr.ReturnDocuments = params.Get("return_documents").Bool()
	rr.Instruction = params.Get("instruct").Str
	for _, key := range dashScopeRerankParams {
		if value := params.Get(key); value.Exists() {
			if rr.Extras == nil {
				rr.Extras = Extras{}
			}
			rr.Extras[key] = []byte(value.Raw)
		}
	}
	audit.markPresent(body, "rerank.query", "input.query")
	audit.markPresent(body, "rerank.documents", "input.documents")
	audit.recordUnknownFields(body, dashScopeEmbeddingKnown)
	return nil
}

func encodeDashScopeRerank(rr *RerankRequest, audit Auditor) ([]byte, error) {
	query, docs, err := dashScopeRerankItems(rr.Model, rr)
	if err != nil {
		return nil, err
	}
	params := map[string]any{"return_documents": rr.ReturnDocuments}
	if rr.TopN != nil {
		params["top_n"] = *rr.TopN
	}
	if rr.Instruction != "" {
		params["instruct"] = rr.Instruction
	}
	if rr.MaxTokensPerDoc != nil {
		audit.AuditLossy("$.max_tokens_per_doc", "DashScope rerank has no per-document token limit")
	}
	auditRerankLossy(rr, audit, "DashScope")
	encodeRerankExtras(rr, params, "dashscope", keySet(dashScopeRerankParams...), audit)
	return marshal(map[string]any{
		"model":      rr.Model,
		"input":      map[string]any{"query": query, "documents": docs},
		"parameters": params,
	})
}

func dashScopeTextRerankModel(model string) bool {
	for _, prefix := range []string{"qwen3-rerank", "qwen3.7-text-rerank", "gte-rerank"} {
		if strings.HasPrefix(model, prefix) {
			return true
		}
	}
	return false
}

func dashScopeRerankItems(model string, rr *RerankRequest) (any, []any, error) {
	if dashScopeTextRerankModel(model) {
		query, err := requireText(rr.Query.Parts, "DashScope "+model+" rerank query")
		if err != nil {
			return nil, nil, err
		}
		docs, err := rerankTexts(rr, "DashScope "+model+" rerank documents")
		if err != nil {
			return nil, nil, err
		}
		if err := rerankDocumentLimit(rr, "DashScope "+model+" rerank", dashScopeRerankMaxDocuments); err != nil {
			return nil, nil, err
		}
		out := make([]any, len(docs))
		for i, doc := range docs {
			out[i] = doc
		}
		return query, out, nil
	}
	query, err := rerankObject(rr.Query, "DashScope rerank query", false)
	if err != nil {
		return nil, nil, err
	}
	docs, err := rerankObjects(rr, "DashScope rerank documents", true)
	if err != nil {
		return nil, nil, err
	}
	if !strings.HasPrefix(model, dashScopeVLRerankModel) {
		return query, docs, nil
	}
	texts, images, videos := 0, 0, 0
	for _, doc := range docs {
		switch item := doc.(type) {
		case string:
			texts++
		case map[string]string:
			if _, ok := item["video"]; ok {
				videos++
			} else {
				images++
			}
		}
	}
	if texts > dashScopeVLRerankMaxTexts || images > dashScopeVLRerankMaxImages || videos > dashScopeVLRerankMaxVideos {
		return nil, nil, unprocessable(fmt.Sprintf("DashScope %s takes at most %d text, %d image and %d video documents per request; the request has %d, %d and %d",
			dashScopeVLRerankModel, dashScopeVLRerankMaxTexts, dashScopeVLRerankMaxImages, dashScopeVLRerankMaxVideos, texts, images, videos))
	}
	return query, docs, nil
}

func decodeDashScopeRerankResponse(body []byte, full bool) (*Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	resp := &Response{ID: root.Get("request_id").Str, ProviderResponseID: root.Get("request_id").Str}
	if !full {
		return resp, nil
	}
	result, err := decodeRerankResults(root.Get("output.results"), "relevance_score")
	if err != nil {
		return nil, err
	}
	result.ID = resp.ID
	resp.Rerank = result
	return resp, nil
}

func encodeDashScopeRerankResponse(resp *Response) ([]byte, error) {
	return marshal(map[string]any{
		"output":     map[string]any{"results": rerankHitsJSON(resp.Rerank, "relevance_score", true)},
		"usage":      map[string]any{"total_tokens": resp.Usage.InputTokens},
		"request_id": resp.Rerank.ID,
	})
}

var dashScopeCompatibleRerankKnown = keySet("model", "query", "documents", "top_n", "return_documents", "instruct")

func decodeDashScopeCompatibleRerank(body []byte, rr *RerankRequest, audit *DecodeAudit) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	if err := decodeRerankCommon(rr, root, "query", "documents", "top_n", "return_documents"); err != nil {
		return err
	}
	rr.Instruction = root.Get("instruct").Str
	audit.markPresent(body, "rerank.query", "query")
	audit.markPresent(body, "rerank.documents", "documents")
	audit.recordUnknownFields(body, dashScopeCompatibleRerankKnown)
	return nil
}

func encodeDashScopeCompatibleRerank(rr *RerankRequest, audit Auditor) ([]byte, error) {
	query, err := requireText(rr.Query.Parts, "DashScope compatible rerank query")
	if err != nil {
		return nil, err
	}
	docs, err := rerankTexts(rr, "DashScope compatible rerank documents")
	if err != nil {
		return nil, err
	}
	if err := rerankDocumentLimit(rr, "DashScope compatible rerank", dashScopeRerankMaxDocuments); err != nil {
		return nil, err
	}
	out := map[string]any{"model": rr.Model, "query": query, "documents": docs, "return_documents": rr.ReturnDocuments}
	if rr.TopN != nil {
		out["top_n"] = *rr.TopN
	}
	if rr.Instruction != "" {
		out["instruct"] = rr.Instruction
	}
	if rr.MaxTokensPerDoc != nil {
		audit.AuditLossy("$.max_tokens_per_doc", "DashScope rerank has no per-document token limit")
	}
	auditRerankLossy(rr, audit, "DashScope")
	encodeRerankExtras(rr, out, "dashscope", map[string]bool{}, audit)
	return marshal(out)
}

func decodeDashScopeCompatibleRerankResponse(body []byte, full bool) (*Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	resp := &Response{ID: root.Get("id").Str, ProviderResponseID: root.Get("id").Str, Model: root.Get("model").Str}
	if !full {
		return resp, nil
	}
	result, err := decodeRerankResults(root.Get("results"), "relevance_score")
	if err != nil {
		return nil, err
	}
	result.ID = resp.ID
	resp.Rerank = result
	return resp, nil
}

func encodeDashScopeCompatibleRerankResponse(resp *Response) ([]byte, error) {
	return marshal(map[string]any{
		"object":  "list",
		"results": rerankHitsJSON(resp.Rerank, "relevance_score", true),
		"model":   resp.Model,
		"usage":   map[string]any{"total_tokens": resp.Usage.InputTokens},
		"id":      resp.Rerank.ID,
	})
}
