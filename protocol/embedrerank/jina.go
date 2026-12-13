// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

var jinaRerank = &codec{
	id:             "jina_rerank",
	operation:      OperationRerankCreate,
	decodeRequest:  decodeJinaRerank,
	encodeRequest:  encodeJinaRerank,
	decodeResponse: decodeJinaRerankResponse,
	encodeResponse: encodeJinaRerankResponse,
}

var jinaRerankKnown = keySet("model", "query", "documents", "top_n", "return_documents", "max_doc_length", "return_embeddings")

const (
	jinaRerankV3Prefix     = "jina-reranker-v3"
	jinaMaxDocLengthLowest = 1
	jinaMaxDocLengthUpper  = 8192
)

func jinaTextOnlyReranker(model string) bool {
	return strings.HasPrefix(model, "jina-reranker-v") || strings.HasPrefix(model, "jina-colbert")
}

func decodeJinaRerank(body []byte, req *canonical.Request) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	rerank, err := decodeRerankCommon(root, "query", "documents", "top_n", "")
	if err != nil {
		return err
	}
	rerank.ReturnDocuments = true
	if value := root.Get("return_documents"); value.IsBool() {
		rerank.ReturnDocuments = value.Bool()
	}
	if limit := root.Get("max_doc_length"); limit.Type == gjson.Number {
		n := int(limit.Int())
		rerank.MaxTokensPerDoc = &n
	}
	if value := root.Get("return_embeddings"); value.IsBool() {
		rerank.Extras = canonical.Extras{"return_embeddings": []byte(value.Raw)}
	}
	req.Rerank = rerank
	markPresent(req, body, "rerank.query", "query")
	markPresent(req, body, "rerank.documents", "documents")
	recordUnknownFields(req, body, "jina", "rerank", OperationRerankCreate, jinaRerankKnown)
	return nil
}

func encodeJinaRerank(req *canonical.Request) ([]byte, error) {
	rerank := req.Rerank
	var query any
	var docs []any
	var err error
	if jinaTextOnlyReranker(req.Model) {
		if query, err = requireText(rerank.Query.Parts, "Jina "+req.Model+" rerank query"); err != nil {
			return nil, err
		}
		texts, err := rerankTexts(rerank, "Jina "+req.Model+" rerank documents")
		if err != nil {
			return nil, err
		}
		docs = make([]any, len(texts))
		for i, text := range texts {
			docs[i] = text
		}
	} else {
		if query, err = rerankObject(rerank.Query, "Jina rerank query", false); err != nil {
			return nil, err
		}
		if docs, err = rerankObjects(rerank, "Jina rerank documents", false); err != nil {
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
		out["top_n"] = *rerank.TopN
	}
	known := map[string]bool{}
	v3 := strings.HasPrefix(req.Model, jinaRerankV3Prefix)
	if v3 {
		known = keySet("return_embeddings")
	}
	switch limit := rerank.MaxTokensPerDoc; {
	case limit == nil:
	case !v3:
		auditLossyField(req, "$.max_tokens_per_doc", "Jina model "+req.Model+" has no per-document token limit")
	default:
		n := min(max(*limit, jinaMaxDocLengthLowest), jinaMaxDocLengthUpper)
		out["max_doc_length"] = n
		if n != *limit {
			auditTransformedField(req, "$.max_doc_length", fmt.Sprintf("Jina max_doc_length is between %d and %d; %d becomes %d", jinaMaxDocLengthLowest, jinaMaxDocLengthUpper, *limit, n))
		}
	}
	auditRerankLossy(req, "Jina")
	encodeRerankExtras(req, out, "jina", known)
	return marshal(out)
}

func decodeJinaRerankResponse(body []byte, full bool) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	resp := &canonical.Response{Model: root.Get("model").Str}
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

func encodeJinaRerankResponse(resp *canonical.Response) ([]byte, error) {
	return marshal(map[string]any{
		"model":   resp.Model,
		"results": rerankHitsJSON(resp.Rerank, "relevance_score", true),
		"usage":   map[string]any{"total_tokens": resp.Usage.InputTokens},
	})
}
