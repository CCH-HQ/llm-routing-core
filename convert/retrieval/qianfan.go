// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"fmt"

	"github.com/tidwall/gjson"
)

var qianfanDialect = &oaiDialect{
	format:         "qianfan",
	known:          keySet("model", "input", "user", "encoding_format"),
	extras:         []string{"user"},
	nonEmptyTexts:  true,
	usageTokensKey: "prompt_tokens",
}

var qianfanEmbedding = &codec{
	id:        "qianfan_embedding",
	operation: OperationEmbeddingCreate,
	maxInputs: 16,
	maxInputsByModel: []modelLimit{
		{prefix: "tao-8k", limit: 1},
	},
	decodeEmbedding: qianfanDialect.decodeRequest,
	encodeEmbedding: qianfanDialect.encodeRequest,
	decodeResponse:  qianfanDialect.decodeResponse,
	encodeResponse:  qianfanDialect.encodeResponse,
}

const qianfanRerankMaxDocuments = 64

var qianfanRerank = &codec{
	id:             "qianfan_rerank",
	operation:      OperationRerankCreate,
	decodeRerank:   decodeQianfanRerank,
	encodeRerank:   encodeQianfanRerank,
	decodeResponse: decodeQianfanRerankResponse,
	encodeResponse: encodeQianfanRerankResponse,
}

var qianfanRerankKnown = keySet("model", "query", "documents", "top_n", "user")

func decodeQianfanRerank(body []byte, rr *RerankRequest, audit *DecodeAudit) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	if err := decodeRerankCommon(rr, root, "query", "documents", "top_n", ""); err != nil {
		return err
	}

	rr.ReturnDocuments = true
	if u := root.Get("user"); u.Exists() && u.Type != gjson.Null {
		rr.Extras = Extras{"user": []byte(u.Raw)}
	}
	audit.markPresent(body, "rerank.query", "query")
	audit.markPresent(body, "rerank.documents", "documents")
	audit.recordUnknownFields(body, qianfanRerankKnown)
	return nil
}

func encodeQianfanRerank(rr *RerankRequest, audit Auditor) ([]byte, error) {
	query, err := requireText(rr.Query.Parts, "Qianfan rerank query")
	if err != nil {
		return nil, err
	}
	docs, err := rerankTexts(rr, "Qianfan rerank documents")
	if err != nil {
		return nil, err
	}
	if err := rerankDocumentLimit(rr, "Qianfan rerank", qianfanRerankMaxDocuments); err != nil {
		return nil, err
	}
	out := map[string]any{
		"model":     rr.Model,
		"query":     query,
		"documents": docs,
	}
	if rr.TopN != nil {
		out["top_n"] = *rr.TopN
	}
	if rr.MaxTokensPerDoc != nil {
		audit.AuditLossy("$.max_tokens_per_doc", "Qianfan rerank has no per-document token limit")
	}
	auditRerankLossy(rr, audit, "Qianfan")
	encodeRerankExtras(rr, out, "qianfan", keySet("user"), audit)
	return marshal(out)
}

func decodeQianfanRerankResponse(body []byte, full bool) (*Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	id := root.Get("id").Str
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

func encodeQianfanRerankResponse(resp *Response) ([]byte, error) {
	return marshal(map[string]any{
		"id":      resp.Rerank.ID,
		"object":  "rerank_list",
		"results": rerankHitsJSON(resp.Rerank, "relevance_score", false),
		"usage": map[string]any{
			"prompt_tokens": resp.Usage.InputTokens,
			"total_tokens":  resp.Usage.InputTokens,
		},
	})
}
