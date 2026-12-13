// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

var (
	siliconFlowEmbeddingDialect = &oaiDialect{
		format:          "siliconflow",
		known:           keySet("model", "input", "encoding_format", "dimensions"),
		dimensionsKey:   "dimensions",
		allowDimensions: func(model string) bool { return strings.Contains(strings.ToLower(model), "qwen3") },
		encodingFormat:  true,
		nonEmptyTexts:   true,
		usageTokensKey:  "prompt_tokens",
	}
	siliconFlowEmbedding = oaiCodec("openai_embedding", siliconFlowEmbeddingDialect, 32, nil)

	infiniAIEmbeddingDialect = &oaiDialect{
		format:          "infiniai",
		known:           keySet("model", "input", "dimensions"),
		dimensionsKey:   "dimensions",
		allowDimensions: func(model string) bool { return !strings.Contains(strings.ToLower(model), "bge-m3") },
		encodingFormat:  false,
		usageTokensKey:  "prompt_tokens",
	}
	infiniAIEmbedding = oaiCodec("openai_embedding", infiniAIEmbeddingDialect, 0, nil)
)

// --- SiliconFlow Rerank (POST /v1/rerank) ---

var siliconFlowRerank = &codec{
	id:             "siliconflow_rerank",
	operation:      OperationRerankCreate,
	decodeRequest:  decodeSiliconFlowRerank,
	encodeRequest:  encodeSiliconFlowRerank,
	decodeResponse: decodeSiliconFlowRerankResponse,
	encodeResponse: encodeSiliconFlowRerankResponse,
}

var siliconFlowRerankKnown = keySet("model", "query", "documents", "top_n", "return_documents", "max_chunks_per_doc", "instruction", "overlap_tokens")

func siliconFlowVLReranker(model string) bool {
	return strings.Contains(strings.ToLower(model), "vl-rerank")
}

func siliconFlowSupportsInstruction(model string) bool {
	m := strings.ToLower(model)
	return m == "" || strings.Contains(m, "qwen3-reranker")
}

func siliconFlowSupportsChunking(model string) bool {
	m := strings.ToLower(model)
	return strings.Contains(m, "bge-reranker-v2-m3") || strings.Contains(m, "bce-reranker-base_v1")
}

func decodeSiliconFlowRerank(body []byte, req *canonical.Request) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	rerank, err := decodeRerankCommon(root, "query", "documents", "top_n", "return_documents")
	if err != nil {
		return err
	}
	if inst := root.Get("instruction"); inst.Type == gjson.String {
		rerank.Instruction = inst.Str
	}
	extras := canonical.Extras{}
	for _, key := range []string{"max_chunks_per_doc", "overlap_tokens"} {
		if v := root.Get(key); v.Exists() {
			extras[key] = []byte(v.Raw)
		}
	}
	if len(extras) > 0 {
		rerank.Extras = extras
	}
	req.Rerank = rerank
	markPresent(req, body, "rerank.query", "query")
	markPresent(req, body, "rerank.documents", "documents")
	recordUnknownFields(req, body, "siliconflow", "rerank", OperationRerankCreate, siliconFlowRerankKnown)
	return nil
}

func encodeSiliconFlowRerank(req *canonical.Request) ([]byte, error) {
	rerank := req.Rerank
	var query any
	var docs any
	var err error
	if siliconFlowVLReranker(req.Model) {
		if query, err = rerankObject(rerank.Query, "SiliconFlow VL rerank query", false); err != nil {
			return nil, err
		}
		if docs, err = rerankObjects(rerank, "SiliconFlow VL rerank documents", false); err != nil {
			return nil, err
		}
	} else {
		if query, err = requireText(rerank.Query.Parts, "SiliconFlow rerank query"); err != nil {
			return nil, err
		}
		if docs, err = rerankTexts(rerank, "SiliconFlow rerank documents"); err != nil {
			return nil, err
		}
	}
	out := map[string]any{
		"model":            req.Model,
		"query":            query,
		"documents":        docs,
		"return_documents": rerank.ReturnDocuments,
	}
	if rerank.TopN != nil {
		topN := max(*rerank.TopN, 1)
		out["top_n"] = topN
	}
	if rerank.Instruction != "" {
		if siliconFlowSupportsInstruction(req.Model) {
			out["instruction"] = rerank.Instruction
		} else {
			auditLossyField(req, "$.instruct", "SiliconFlow model "+req.Model+" does not support instruction")
		}
	}
	if rerank.MaxTokensPerDoc != nil {
		auditLossyField(req, "$.max_tokens_per_doc", "SiliconFlow rerank has no max_tokens_per_doc field")
	}
	if rerank.Truncate != nil {
		auditLossyField(req, "$.truncation", "SiliconFlow rerank has no truncation switch")
	}
	known := map[string]bool{}
	if siliconFlowSupportsChunking(req.Model) {
		known = keySet("max_chunks_per_doc", "overlap_tokens")
	}
	encodeRerankExtras(req, out, "SiliconFlow", known)
	return marshal(out)
}

func decodeSiliconFlowRerankResponse(body []byte, full bool) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	id := root.Get("id").Str
	resp := &canonical.Response{ID: id, ProviderResponseID: id, Model: root.Get("model").Str}
	if !full {
		return resp, nil
	}
	result, err := decodeRerankResults(root.Get("results"), "relevance_score")
	if err != nil {
		return nil, err
	}
	resp.Rerank = result
	return resp, nil
}

func encodeSiliconFlowRerankResponse(resp *canonical.Response) ([]byte, error) {
	id := resp.ID
	if id == "" {
		id = resp.ProviderResponseID
	}
	return marshal(map[string]any{
		"id":      id,
		"results": rerankHitsJSON(resp.Rerank, "relevance_score", true),
		"meta": map[string]any{
			"tokens": map[string]any{
				"input_tokens":  resp.Usage.InputTokens,
				"output_tokens": 0,
			},
		},
	})
}

// --- Infini-AI Rerank (POST /maas/v1/rerank) ---

var infiniAIRerank = &codec{
	id:             "infiniai_rerank",
	operation:      OperationRerankCreate,
	decodeRequest:  decodeInfiniAIRerank,
	encodeRequest:  encodeInfiniAIRerank,
	decodeResponse: decodeInfiniAIRerankResponse,
	encodeResponse: encodeInfiniAIRerankResponse,
}

var infiniAIRerankKnown = keySet("model", "query", "documents", "return_documents")

func decodeInfiniAIRerank(body []byte, req *canonical.Request) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	rerank, err := decodeRerankCommon(root, "query", "documents", "", "return_documents")
	if err != nil {
		return err
	}
	req.Rerank = rerank
	markPresent(req, body, "rerank.query", "query")
	markPresent(req, body, "rerank.documents", "documents")
	recordUnknownFields(req, body, "infiniai", "rerank", OperationRerankCreate, infiniAIRerankKnown)
	return nil
}

func encodeInfiniAIRerank(req *canonical.Request) ([]byte, error) {
	rerank := req.Rerank
	query, err := requireText(rerank.Query.Parts, "Infini-AI rerank query")
	if err != nil {
		return nil, err
	}
	docs, err := rerankTexts(rerank, "Infini-AI rerank documents")
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"model":            req.Model,
		"query":            query,
		"documents":        docs,
		"return_documents": rerank.ReturnDocuments,
	}
	if rerank.TopN != nil {
		auditTransformedField(req, "$.top_n", "Infini-AI scores every document; the gateway keeps the top results")
	}
	if rerank.MaxTokensPerDoc != nil {
		auditLossyField(req, "$.max_tokens_per_doc", "Infini-AI rerank has no per-document token limit")
	}
	auditRerankLossy(req, "Infini-AI")
	encodeRerankExtras(req, out, "Infini-AI", nil)
	return marshal(out)
}

func decodeInfiniAIRerankResponse(body []byte, full bool) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	resp := &canonical.Response{Model: root.Get("model").Str}
	if !full {
		return resp, nil
	}

	result, err := decodeRerankResults(root.Get("results"), "relevance_score", "relavance_score")
	if err != nil {
		return nil, err
	}
	resp.Rerank = result
	return resp, nil
}

func encodeInfiniAIRerankResponse(resp *canonical.Response) ([]byte, error) {
	return marshal(map[string]any{
		"model":   resp.Model,
		"results": rerankHitsJSON(resp.Rerank, "relevance_score", true),
		"usage": map[string]any{
			"prompt_tokens": resp.Usage.InputTokens,
			"total_tokens":  resp.Usage.InputTokens,
		},
	})
}
