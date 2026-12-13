// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"fmt"

	"github.com/tidwall/gjson"
)

var zhipuDialect = &oaiDialect{
	format:           "zhipu",
	known:            keySet("model", "input", "dimensions", "request_id", "user_id"),
	extras:           []string{"request_id", "user_id"},
	dimensionsKey:    "dimensions",
	usageTokensKey:   "prompt_tokens",
	completionTokens: true,
}

var zhipuEmbedding = &codec{
	id:        "zhipu_embedding",
	operation: OperationEmbeddingCreate,
	maxInputsByModel: []modelLimit{
		{prefix: "embedding-3", limit: 64},
	},
	decodeEmbedding: zhipuDialect.decodeRequest,
	encodeEmbedding: zhipuDialect.encodeRequest,
	decodeResponse:  zhipuDialect.decodeResponse,
	encodeResponse:  zhipuDialect.encodeResponse,
}

const zhipuRerankMaxDocuments = 128

var zhipuRerank = &codec{
	id:             "zhipu_rerank",
	operation:      OperationRerankCreate,
	decodeRerank:   decodeZhipuRerank,
	encodeRerank:   encodeZhipuRerank,
	decodeResponse: decodeZhipuRerankResponse,
	encodeResponse: encodeZhipuRerankResponse,
}

var zhipuRerankKnown = keySet("model", "query", "documents", "top_n", "return_documents", "return_raw_scores", "request_id", "user_id")

func decodeZhipuRerank(body []byte, rr *RerankRequest, audit *DecodeAudit) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	if err := decodeRerankCommon(rr, root, "query", "documents", "top_n", "return_documents"); err != nil {
		return err
	}
	extras := Extras{}
	for _, key := range []string{"return_raw_scores", "request_id", "user_id"} {
		if value := root.Get(key); value.Exists() && value.Type != gjson.Null {
			extras[key] = []byte(value.Raw)
		}
	}
	if len(extras) > 0 {
		rr.Extras = extras
	}
	audit.markPresent(body, "rerank.query", "query")
	audit.markPresent(body, "rerank.documents", "documents")
	audit.recordUnknownFields(body, zhipuRerankKnown)
	return nil
}

func encodeZhipuRerank(rr *RerankRequest, audit Auditor) ([]byte, error) {
	query, err := requireText(rr.Query.Parts, "Zhipu rerank query")
	if err != nil {
		return nil, err
	}
	docs, err := rerankTexts(rr, "Zhipu rerank documents")
	if err != nil {
		return nil, err
	}
	if err := rerankDocumentLimit(rr, "Zhipu rerank", zhipuRerankMaxDocuments); err != nil {
		return nil, err
	}
	out := map[string]any{
		"model":            rr.Model,
		"query":            query,
		"documents":        docs,
		"return_documents": rr.ReturnDocuments,
	}
	if rr.TopN != nil {
		out["top_n"] = *rr.TopN
	}
	if rr.MaxTokensPerDoc != nil {
		audit.AuditLossy("$.max_tokens_per_doc", "Zhipu rerank has no per-document token limit")
	}
	auditRerankLossy(rr, audit, "Zhipu")
	encodeRerankExtras(rr, out, "zhipu", keySet("return_raw_scores", "request_id", "user_id"), audit)
	return marshal(out)
}

func decodeZhipuRerankResponse(body []byte, full bool) (*Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	id := root.Get("id").Str
	if id == "" {
		id = root.Get("request_id").Str
	}
	resp := &Response{ID: id, ProviderResponseID: id}
	if !full {
		return resp, nil
	}
	result, err := decodeRerankResults(root.Get("results"), "relevance_score")
	if err != nil {
		return nil, err
	}
	result.ID = id
	resp.Rerank = result
	return resp, nil
}

func encodeZhipuRerankResponse(resp *Response) ([]byte, error) {
	return marshal(map[string]any{
		"id":      resp.Rerank.ID,
		"results": rerankHitsJSON(resp.Rerank, "relevance_score", false),
		"usage": map[string]any{
			"prompt_tokens": resp.Usage.InputTokens,
			"total_tokens":  resp.Usage.InputTokens,
		},
	})
}
