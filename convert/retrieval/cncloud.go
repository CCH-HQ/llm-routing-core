// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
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

// --- SiliconFlow Rerank ---

var siliconFlowRerank = &codec{
	id:             "siliconflow_rerank",
	operation:      OperationRerankCreate,
	decodeRerank:   decodeSiliconFlowRerank,
	encodeRerank:   encodeSiliconFlowRerank,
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

func decodeSiliconFlowRerank(body []byte, rr *RerankRequest, audit *DecodeAudit) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	if err := decodeRerankCommon(rr, root, "query", "documents", "top_n", "return_documents"); err != nil {
		return err
	}
	if inst := root.Get("instruction"); inst.Type == gjson.String {
		rr.Instruction = inst.Str
	}
	extras := Extras{}
	for _, key := range []string{"max_chunks_per_doc", "overlap_tokens"} {
		if v := root.Get(key); v.Exists() {
			extras[key] = []byte(v.Raw)
		}
	}
	if len(extras) > 0 {
		rr.Extras = extras
	}
	audit.markPresent(body, "rerank.query", "query")
	audit.markPresent(body, "rerank.documents", "documents")
	audit.recordUnknownFields(body, siliconFlowRerankKnown)
	return nil
}

func encodeSiliconFlowRerank(rr *RerankRequest, audit Auditor) ([]byte, error) {
	var query any
	var docs any
	var err error
	if siliconFlowVLReranker(rr.Model) {
		if query, err = rerankObject(rr.Query, "SiliconFlow VL rerank query", false); err != nil {
			return nil, err
		}
		if docs, err = rerankObjects(rr, "SiliconFlow VL rerank documents", false); err != nil {
			return nil, err
		}
	} else {
		if query, err = requireText(rr.Query.Parts, "SiliconFlow rerank query"); err != nil {
			return nil, err
		}
		if docs, err = rerankTexts(rr, "SiliconFlow rerank documents"); err != nil {
			return nil, err
		}
	}
	out := map[string]any{
		"model":            rr.Model,
		"query":            query,
		"documents":        docs,
		"return_documents": rr.ReturnDocuments,
	}
	if rr.TopN != nil {
		out["top_n"] = max(*rr.TopN, 1)
	}
	if rr.Instruction != "" {
		if siliconFlowSupportsInstruction(rr.Model) {
			out["instruction"] = rr.Instruction
		} else {
			audit.AuditLossy("$.instruct", "SiliconFlow model "+rr.Model+" does not support instruction")
		}
	}
	if rr.MaxTokensPerDoc != nil {
		audit.AuditLossy("$.max_tokens_per_doc", "SiliconFlow rerank has no max_tokens_per_doc field")
	}
	if rr.Truncate != nil {
		audit.AuditLossy("$.truncation", "SiliconFlow rerank has no truncation switch")
	}
	known := map[string]bool{}
	if siliconFlowSupportsChunking(rr.Model) {
		known = keySet("max_chunks_per_doc", "overlap_tokens")
	}
	encodeRerankExtras(rr, out, "SiliconFlow", known, audit)
	return marshal(out)
}

func decodeSiliconFlowRerankResponse(body []byte, full bool) (*Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	id := root.Get("id").Str
	resp := &Response{ID: id, ProviderResponseID: id, Model: root.Get("model").Str}
	resp.Usage.InputTokens = firstPositiveInt64(
		root.Get("meta.tokens.input_tokens"),
		root.Get("meta.billed_units.input_tokens"),
		root.Get("tokens.input_tokens"),
	)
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

func firstPositiveInt64(vals ...gjson.Result) int64 {
	for _, v := range vals {
		if v.Exists() && v.Type == gjson.Number {
			return v.Int()
		}
	}
	return 0
}

func encodeSiliconFlowRerankResponse(resp *Response) ([]byte, error) {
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

// --- Infini-AI Rerank ---

var infiniAIRerank = &codec{
	id:             "infiniai_rerank",
	operation:      OperationRerankCreate,
	decodeRerank:   decodeInfiniAIRerank,
	encodeRerank:   encodeInfiniAIRerank,
	decodeResponse: decodeInfiniAIRerankResponse,
	encodeResponse: encodeInfiniAIRerankResponse,
}

var infiniAIRerankKnown = keySet("model", "query", "documents", "return_documents")

func decodeInfiniAIRerank(body []byte, rr *RerankRequest, audit *DecodeAudit) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	if err := decodeRerankCommon(rr, root, "query", "documents", "", "return_documents"); err != nil {
		return err
	}
	audit.markPresent(body, "rerank.query", "query")
	audit.markPresent(body, "rerank.documents", "documents")
	audit.recordUnknownFields(body, infiniAIRerankKnown)
	return nil
}

func encodeInfiniAIRerank(rr *RerankRequest, audit Auditor) ([]byte, error) {
	query, err := requireText(rr.Query.Parts, "Infini-AI rerank query")
	if err != nil {
		return nil, err
	}
	docs, err := rerankTexts(rr, "Infini-AI rerank documents")
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"model":            rr.Model,
		"query":            query,
		"documents":        docs,
		"return_documents": rr.ReturnDocuments,
	}
	if rr.TopN != nil {
		audit.AuditTransformed("$.top_n", "Infini-AI scores every document; the gateway keeps the top results")
	}
	if rr.MaxTokensPerDoc != nil {
		audit.AuditLossy("$.max_tokens_per_doc", "Infini-AI rerank has no per-document token limit")
	}
	auditRerankLossy(rr, audit, "Infini-AI")
	encodeRerankExtras(rr, out, "Infini-AI", nil, audit)
	return marshal(out)
}

func decodeInfiniAIRerankResponse(body []byte, full bool) (*Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	resp := &Response{Model: root.Get("model").Str}
	resp.Usage.InputTokens = root.Get("usage.prompt_tokens").Int()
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

func encodeInfiniAIRerankResponse(resp *Response) ([]byte, error) {
	return marshal(map[string]any{
		"model":   resp.Model,
		"results": rerankHitsJSON(resp.Rerank, "relevance_score", true),
		"usage": map[string]any{
			"prompt_tokens": resp.Usage.InputTokens,
			"total_tokens":  resp.Usage.InputTokens,
		},
	})
}
