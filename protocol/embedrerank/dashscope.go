// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

var dashScopeTextTypes = map[canonical.EmbeddingInputType]string{
	canonical.EmbeddingInputQuery:    "query",
	canonical.EmbeddingInputDocument: "document",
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
		inputTypes:     true,
		sparseVectors:  true,
		decodeRequest:  decodeDashScopeEmbedding,
		encodeRequest:  encodeDashScopeEmbedding,
		decodeResponse: decodeDashScopeEmbeddingResponse,
		encodeResponse: encodeDashScopeEmbeddingResponse,
	}
	dashScopeMultimodalEmbedding = &codec{
		id:             "dashscope_multimodal_embedding",
		operation:      OperationEmbeddingCreate,
		maxInputs:      20,
		decodeRequest:  decodeDashScopeMultimodal,
		encodeRequest:  encodeDashScopeMultimodal,
		decodeResponse: decodeDashScopeEmbeddingResponse,
		encodeResponse: encodeDashScopeMultimodalResponse,
		inputKinds:     true,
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

func decodeDashScopeEmbedding(body []byte, req *canonical.Request) error {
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
	emb := &canonical.EmbeddingRequest{}
	for _, text := range texts.Array() {
		emb.Inputs = append(emb.Inputs, canonical.EmbeddingInput{Parts: []canonical.ContentBlock{textPart(text.Str)}})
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
	extras := canonical.Extras{}
	for _, key := range []string{"output_type", "instruct"} {
		if value := params.Get(key); value.Exists() {
			extras[key] = []byte(value.Raw)
		}
	}
	if len(extras) > 0 {
		emb.Extras = extras
	}
	req.Embedding = emb
	markPresent(req, body, "embedding.input", "input")
	recordUnknownFields(req, body, "dashscope", "embedding", OperationEmbeddingCreate, dashScopeEmbeddingKnown)
	return nil
}

func encodeDashScopeEmbedding(req *canonical.Request) ([]byte, error) {
	emb := req.Embedding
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
		auditLossyField(req, "$.parameters.text_type", "DashScope has no text type for "+string(emb.InputType))
	}
	if emb.Dimensions != nil {
		params["dimension"] = *emb.Dimensions
	}
	auditDashScopeEmbeddingLossy(req)
	if err := encodeExtras(req, params, "dashscope", keySet("output_type", "instruct")); err != nil {
		return nil, err
	}
	out := map[string]any{"model": req.Model, "input": map[string]any{"texts": texts}}
	if len(params) > 0 {
		out["parameters"] = params
	}
	return marshal(out)
}

func auditDashScopeEmbeddingLossy(req *canonical.Request) {
	emb := req.Embedding
	if emb.Truncate != "" {
		auditLossyField(req, "$.truncate", "DashScope embeddings have no truncation field")
	}
	if emb.Title != "" {
		auditLossyField(req, "$.title", "DashScope embeddings have no document title field")
	}
	if emb.User != "" {
		auditLossyField(req, "$.user", "DashScope has no end-user field")
	}
}

func decodeDashScopeMultimodal(body []byte, req *canonical.Request) error {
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
	emb := &canonical.EmbeddingRequest{}
	var fused canonical.EmbeddingInput
	for i, content := range contents.Array() {
		parts, err := dashScopeContentParts(content)
		if err != nil {
			return fmt.Errorf("input.contents[%d] %w", i, err)
		}
		if fuseAll {
			fused.Parts = append(fused.Parts, parts...)
			continue
		}
		emb.Inputs = append(emb.Inputs, canonical.EmbeddingInput{Parts: parts})
	}
	if fuseAll {
		emb.Inputs = []canonical.EmbeddingInput{fused}
	}
	if dims := params.Get("dimension"); dims.Type == gjson.Number {
		n := int(dims.Int())
		emb.Dimensions = &n
	}
	extras := canonical.Extras{}
	for _, key := range dashScopeMultimodalParams {
		if value := params.Get(key); value.Exists() {
			extras[key] = []byte(value.Raw)
		}
	}
	if len(extras) > 0 {
		emb.Extras = extras
	}
	req.Embedding = emb
	markPresent(req, body, "embedding.input", "input")
	recordUnknownFields(req, body, "dashscope", "embedding", OperationEmbeddingCreate, dashScopeEmbeddingKnown)
	return nil
}

func dashScopeContentParts(content gjson.Result) ([]canonical.ContentBlock, error) {
	if content.Type == gjson.String {
		return []canonical.ContentBlock{textPart(content.Str)}, nil
	}
	var parts []canonical.ContentBlock
	if text := content.Get("text"); text.Type == gjson.String {
		parts = append(parts, textPart(text.Str))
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

func encodeDashScopeMultimodal(req *canonical.Request) ([]byte, error) {
	emb := req.Embedding
	contents := make([]map[string]any, 0, len(emb.Inputs))
	fuseAll := false
	for i, input := range emb.Inputs {
		if len(input.TokenIDs) > 0 {
			return nil, unprocessable("DashScope embeddings do not accept token id input")
		}
		items, requestWide, err := dashScopeContents(req.Model, input)
		if err != nil {
			return nil, fmt.Errorf("input %d: %w", i, err)
		}
		if requestWide {
			if len(emb.Inputs) != 1 {
				return nil, unprocessable("DashScope " + req.Model + " fuses the whole request into one vector; a fused input must be the only input of the call")
			}
			fuseAll = true
		}
		contents = append(contents, items...)
	}
	params := map[string]any{}
	if fuseAll && strings.HasPrefix(req.Model, dashScopeFusionFlagModel) {
		params["enable_fusion"] = true
	}
	if emb.Dimensions != nil {
		params["dimension"] = *emb.Dimensions
	}
	if emb.InputType != "" {
		auditLossyField(req, "$.parameters.text_type", "DashScope multimodal embeddings have no input type")
	}
	auditDashScopeEmbeddingLossy(req)
	if err := encodeExtras(req, params, "dashscope", keySet(dashScopeMultimodalParams...)); err != nil {
		return nil, err
	}
	out := map[string]any{"model": req.Model, "input": map[string]any{"contents": contents}}
	if len(params) > 0 {
		out["parameters"] = params
	}
	return marshal(out)
}

func dashScopeContents(model string, input canonical.EmbeddingInput) (items []map[string]any, requestWide bool, err error) {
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
		if part.Type == canonical.ContentTypeImage {
			images = append(images, imageRef(part.Image))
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

func dashScopeContent(part canonical.ContentBlock) (map[string]any, error) {
	switch part.Type {
	case canonical.ContentTypeText:
		return map[string]any{"text": part.Text}, nil
	case canonical.ContentTypeImage:
		return map[string]any{"image": imageRef(part.Image)}, nil
	case canonical.ContentTypeDocument:
		if mediaKind(part.Document) == "video" {
			return map[string]any{"video": documentRef(part.Document)}, nil
		}
	}
	return nil, unprocessable("DashScope multimodal embeddings accept text, image and video input; the request has a " + string(part.Type) + " part")
}

func decodeDashScopeEmbeddingResponse(body []byte, full bool) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	resp := &canonical.Response{ID: root.Get("request_id").Str, ProviderResponseID: root.Get("request_id").Str}
	if !full {
		return resp, nil
	}
	result := &canonical.EmbeddingResult{}
	for i, item := range root.Get("output.embeddings").Array() {
		index := item.Get("text_index")
		if !index.Exists() {
			index = item.Get("index")
		}
		vector := canonical.EmbeddingVector{Index: int(index.Int()), InputKind: item.Get("type").Str}
		if dense := item.Get("embedding"); dense.Exists() {
			values, err := floatArray(dense)
			if err != nil {
				return nil, fmt.Errorf("output.embeddings[%d].embedding: %w", i, err)
			}
			vector.Float = values
		}
		if sparse := item.Get("sparse_embedding"); sparse.IsArray() {
			vector.Sparse = &canonical.SparseEmbedding{}
			for j, entry := range sparse.Array() {
				value := float32(entry.Get("value").Float())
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

func encodeDashScopeEmbeddingResponse(resp *canonical.Response) ([]byte, error) {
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

func encodeDashScopeMultimodalResponse(resp *canonical.Response) ([]byte, error) {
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
		decodeRequest:  decodeDashScopeRerank,
		encodeRequest:  encodeDashScopeRerank,
		decodeResponse: decodeDashScopeRerankResponse,
		encodeResponse: encodeDashScopeRerankResponse,
	}
	dashScopeCompatibleRerank = &codec{
		id:             "dashscope_compatible_rerank",
		operation:      OperationRerankCreate,
		decodeRequest:  decodeDashScopeCompatibleRerank,
		encodeRequest:  encodeDashScopeCompatibleRerank,
		decodeResponse: decodeDashScopeCompatibleRerankResponse,
		encodeResponse: encodeDashScopeCompatibleRerankResponse,
	}
)

func decodeDashScopeRerank(body []byte, req *canonical.Request) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	rerank, err := decodeRerankCommon(root.Get("input"), "query", "documents", "", "")
	if err != nil {
		return err
	}
	params := root.Get("parameters")
	if topN := params.Get("top_n"); topN.Type == gjson.Number {
		n := int(topN.Int())
		rerank.TopN = &n
	}
	rerank.ReturnDocuments = params.Get("return_documents").Bool()
	rerank.Instruction = params.Get("instruct").Str
	for _, key := range dashScopeRerankParams {
		if value := params.Get(key); value.Exists() {
			if rerank.Extras == nil {
				rerank.Extras = canonical.Extras{}
			}
			rerank.Extras[key] = []byte(value.Raw)
		}
	}
	req.Rerank = rerank
	markPresent(req, body, "rerank.query", "input.query")
	markPresent(req, body, "rerank.documents", "input.documents")
	recordUnknownFields(req, body, "dashscope", "rerank", OperationRerankCreate, dashScopeEmbeddingKnown)
	return nil
}

func encodeDashScopeRerank(req *canonical.Request) ([]byte, error) {
	rerank := req.Rerank
	query, docs, err := dashScopeRerankItems(req.Model, rerank)
	if err != nil {
		return nil, err
	}
	params := map[string]any{"return_documents": rerank.ReturnDocuments}
	if rerank.TopN != nil {
		params["top_n"] = *rerank.TopN
	}
	if rerank.Instruction != "" {
		params["instruct"] = rerank.Instruction
	}
	if rerank.MaxTokensPerDoc != nil {
		auditLossyField(req, "$.max_tokens_per_doc", "DashScope rerank has no per-document token limit")
	}
	auditRerankLossy(req, "DashScope")
	encodeRerankExtras(req, params, "dashscope", keySet(dashScopeRerankParams...))
	return marshal(map[string]any{
		"model":      req.Model,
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

func dashScopeRerankItems(model string, rerank *canonical.RerankRequest) (any, []any, error) {
	if dashScopeTextRerankModel(model) {
		query, err := requireText(rerank.Query.Parts, "DashScope "+model+" rerank query")
		if err != nil {
			return nil, nil, err
		}
		docs, err := rerankTexts(rerank, "DashScope "+model+" rerank documents")
		if err != nil {
			return nil, nil, err
		}
		if err := rerankDocumentLimit(rerank, "DashScope "+model+" rerank", dashScopeRerankMaxDocuments); err != nil {
			return nil, nil, err
		}
		out := make([]any, len(docs))
		for i, doc := range docs {
			out[i] = doc
		}
		return query, out, nil
	}
	query, err := rerankObject(rerank.Query, "DashScope rerank query", false)
	if err != nil {
		return nil, nil, err
	}
	docs, err := rerankObjects(rerank, "DashScope rerank documents", true)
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

func decodeDashScopeRerankResponse(body []byte, full bool) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	resp := &canonical.Response{ID: root.Get("request_id").Str, ProviderResponseID: root.Get("request_id").Str}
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

func encodeDashScopeRerankResponse(resp *canonical.Response) ([]byte, error) {
	return marshal(map[string]any{
		"output":     map[string]any{"results": rerankHitsJSON(resp.Rerank, "relevance_score", true)},
		"usage":      map[string]any{"total_tokens": resp.Usage.InputTokens},
		"request_id": resp.Rerank.ID,
	})
}

var dashScopeCompatibleRerankKnown = keySet("model", "query", "documents", "top_n", "return_documents", "instruct")

func decodeDashScopeCompatibleRerank(body []byte, req *canonical.Request) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	rerank, err := decodeRerankCommon(root, "query", "documents", "top_n", "return_documents")
	if err != nil {
		return err
	}
	rerank.Instruction = root.Get("instruct").Str
	req.Rerank = rerank
	markPresent(req, body, "rerank.query", "query")
	markPresent(req, body, "rerank.documents", "documents")
	recordUnknownFields(req, body, "dashscope", "rerank", OperationRerankCreate, dashScopeCompatibleRerankKnown)
	return nil
}

func encodeDashScopeCompatibleRerank(req *canonical.Request) ([]byte, error) {
	rerank := req.Rerank
	query, err := requireText(rerank.Query.Parts, "DashScope compatible rerank query")
	if err != nil {
		return nil, err
	}
	docs, err := rerankTexts(rerank, "DashScope compatible rerank documents")
	if err != nil {
		return nil, err
	}
	if err := rerankDocumentLimit(rerank, "DashScope compatible rerank", dashScopeRerankMaxDocuments); err != nil {
		return nil, err
	}
	out := map[string]any{"model": req.Model, "query": query, "documents": docs, "return_documents": rerank.ReturnDocuments}
	if rerank.TopN != nil {
		out["top_n"] = *rerank.TopN
	}
	if rerank.Instruction != "" {
		out["instruct"] = rerank.Instruction
	}
	if rerank.MaxTokensPerDoc != nil {
		auditLossyField(req, "$.max_tokens_per_doc", "DashScope rerank has no per-document token limit")
	}
	auditRerankLossy(req, "DashScope")
	encodeRerankExtras(req, out, "dashscope", map[string]bool{})
	return marshal(out)
}

func decodeDashScopeCompatibleRerankResponse(body []byte, full bool) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	resp := &canonical.Response{ID: root.Get("id").Str, ProviderResponseID: root.Get("id").Str, Model: root.Get("model").Str}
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

func encodeDashScopeCompatibleRerankResponse(resp *canonical.Response) ([]byte, error) {
	return marshal(map[string]any{
		"object":  "list",
		"results": rerankHitsJSON(resp.Rerank, "relevance_score", true),
		"model":   resp.Model,
		"usage":   map[string]any{"total_tokens": resp.Usage.InputTokens},
		"id":      resp.Rerank.ID,
	})
}

// RequestInputKinds handles request input kinds.
// See https://www.alibabacloud.com/help/en/model-studio/multimodal-embedding-api-reference
func RequestInputKinds(req *canonical.EmbeddingRequest) []string {
	kinds := make([]string, len(req.Inputs))
	for i, input := range req.Inputs {
		kinds[i] = inputKind(input)
	}
	return kinds
}

func inputKind(input canonical.EmbeddingInput) string {
	texts, images, videos := 0, 0, 0
	for _, part := range input.Parts {
		switch {
		case part.Type == canonical.ContentTypeText:
			texts++
		case part.Type == canonical.ContentTypeImage:
			images++
		case part.Type == canonical.ContentTypeDocument && mediaKind(part.Document) == "video":
			videos++
		default:
			return ""
		}
	}
	switch total := len(input.Parts); {
	case total == 0:
		return ""
	case total == 1 && texts == 1:
		return "text"
	case total == 1 && images == 1:
		return "image"
	case total == 1 && videos == 1:
		return "video"
	case images == total:
		return "multi_images"
	}
	return "fusion"
}
