// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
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
	decodeRequest:  qianfanDialect.decodeRequest,
	encodeRequest:  qianfanDialect.encodeRequest,
	decodeResponse: qianfanDialect.decodeResponse,
	encodeResponse: qianfanDialect.encodeResponse,
}

const qianfanRerankMaxDocuments = 64

var qianfanRerank = &codec{
	id:             "qianfan_rerank",
	operation:      OperationRerankCreate,
	decodeRequest:  decodeQianfanRerank,
	encodeRequest:  encodeQianfanRerank,
	decodeResponse: decodeQianfanRerankResponse,
	encodeResponse: encodeQianfanRerankResponse,
}

var qianfanRerankKnown = keySet("model", "query", "documents", "top_n", "user")

func decodeQianfanRerank(body []byte, req *canonical.Request) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	rerank, err := decodeRerankCommon(root, "query", "documents", "top_n", "")
	if err != nil {
		return err
	}
	rerank.ReturnDocuments = true
	if u := root.Get("user"); u.Exists() && u.Type != gjson.Null {
		rerank.Extras = canonical.Extras{"user": []byte(u.Raw)}
	}
	req.Rerank = rerank
	markPresent(req, body, "rerank.query", "query")
	markPresent(req, body, "rerank.documents", "documents")
	recordUnknownFields(req, body, "qianfan", "rerank", OperationRerankCreate, qianfanRerankKnown)
	return nil
}

func encodeQianfanRerank(req *canonical.Request) ([]byte, error) {
	rerank := req.Rerank
	query, err := requireText(rerank.Query.Parts, "Qianfan rerank query")
	if err != nil {
		return nil, err
	}
	docs, err := rerankTexts(rerank, "Qianfan rerank documents")
	if err != nil {
		return nil, err
	}
	if err := rerankDocumentLimit(rerank, "Qianfan rerank", qianfanRerankMaxDocuments); err != nil {
		return nil, err
	}
	out := map[string]any{
		"model":     req.Model,
		"query":     query,
		"documents": docs,
	}
	if rerank.TopN != nil {
		out["top_n"] = *rerank.TopN
	}
	if rerank.MaxTokensPerDoc != nil {
		auditLossyField(req, "$.max_tokens_per_doc", "Qianfan rerank has no per-document token limit")
	}
	auditRerankLossy(req, "Qianfan")
	encodeRerankExtras(req, out, "qianfan", keySet("user"))
	return marshal(out)
}

func decodeQianfanRerankResponse(body []byte, full bool) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	id := root.Get("id").Str
	resp := &canonical.Response{ID: id, ProviderResponseID: id}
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

func encodeQianfanRerankResponse(resp *canonical.Response) ([]byte, error) {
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
