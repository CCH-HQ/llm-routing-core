// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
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
	decodeRequest:  zhipuDialect.decodeRequest,
	encodeRequest:  zhipuDialect.encodeRequest,
	decodeResponse: zhipuDialect.decodeResponse,
	encodeResponse: zhipuDialect.encodeResponse,
}

const zhipuRerankMaxDocuments = 128

var zhipuRerank = &codec{
	id:             "zhipu_rerank",
	operation:      OperationRerankCreate,
	decodeRequest:  decodeZhipuRerank,
	encodeRequest:  encodeZhipuRerank,
	decodeResponse: decodeZhipuRerankResponse,
	encodeResponse: encodeZhipuRerankResponse,
}

var zhipuRerankKnown = keySet("model", "query", "documents", "top_n", "return_documents", "return_raw_scores", "request_id", "user_id")

func decodeZhipuRerank(body []byte, req *canonical.Request) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	rerank, err := decodeRerankCommon(root, "query", "documents", "top_n", "return_documents")
	if err != nil {
		return err
	}
	extras := canonical.Extras{}
	for _, key := range []string{"return_raw_scores", "request_id", "user_id"} {
		if value := root.Get(key); value.Exists() && value.Type != gjson.Null {
			extras[key] = []byte(value.Raw)
		}
	}
	if len(extras) > 0 {
		rerank.Extras = extras
	}
	req.Rerank = rerank
	markPresent(req, body, "rerank.query", "query")
	markPresent(req, body, "rerank.documents", "documents")
	recordUnknownFields(req, body, "zhipu", "rerank", OperationRerankCreate, zhipuRerankKnown)
	return nil
}

func encodeZhipuRerank(req *canonical.Request) ([]byte, error) {
	rerank := req.Rerank
	query, err := requireText(rerank.Query.Parts, "Zhipu rerank query")
	if err != nil {
		return nil, err
	}
	docs, err := rerankTexts(rerank, "Zhipu rerank documents")
	if err != nil {
		return nil, err
	}
	if err := rerankDocumentLimit(rerank, "Zhipu rerank", zhipuRerankMaxDocuments); err != nil {
		return nil, err
	}
	out := map[string]any{
		"model":            req.Model,
		"query":            query,
		"documents":        docs,
		"return_documents": rerank.ReturnDocuments,
	}
	if rerank.TopN != nil {
		out["top_n"] = *rerank.TopN
	}
	if rerank.MaxTokensPerDoc != nil {
		auditLossyField(req, "$.max_tokens_per_doc", "Zhipu rerank has no per-document token limit")
	}
	auditRerankLossy(req, "Zhipu")
	encodeRerankExtras(req, out, "zhipu", keySet("return_raw_scores", "request_id", "user_id"))
	return marshal(out)
}

func decodeZhipuRerankResponse(body []byte, full bool) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	id := root.Get("id").Str
	if id == "" {
		id = root.Get("request_id").Str
	}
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

func encodeZhipuRerankResponse(resp *canonical.Response) ([]byte, error) {
	return marshal(map[string]any{
		"id":      resp.Rerank.ID,
		"results": rerankHitsJSON(resp.Rerank, "relevance_score", false),
		"usage": map[string]any{
			"prompt_tokens": resp.Usage.InputTokens,
			"total_tokens":  resp.Usage.InputTokens,
		},
	})
}
