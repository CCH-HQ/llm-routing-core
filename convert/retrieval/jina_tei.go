// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
)

var jinaRerank = &codec{
	id:             "jina_rerank",
	operation:      OperationRerankCreate,
	decodeRerank:   decodeJinaRerank,
	encodeRerank:   encodeJinaRerank,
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

func decodeJinaRerank(body []byte, rr *RerankRequest, audit *DecodeAudit) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	if err := decodeRerankCommon(rr, root, "query", "documents", "top_n", ""); err != nil {
		return err
	}
	rr.ReturnDocuments = true
	if value := root.Get("return_documents"); value.IsBool() {
		rr.ReturnDocuments = value.Bool()
	}
	if limit := root.Get("max_doc_length"); limit.Type == gjson.Number {
		n := int(limit.Int())
		rr.MaxTokensPerDoc = &n
	}
	if value := root.Get("return_embeddings"); value.IsBool() {
		rr.Extras = Extras{"return_embeddings": []byte(value.Raw)}
	}
	audit.markPresent(body, "rerank.query", "query")
	audit.markPresent(body, "rerank.documents", "documents")
	audit.recordUnknownFields(body, jinaRerankKnown)
	return nil
}

func encodeJinaRerank(rr *RerankRequest, audit Auditor) ([]byte, error) {
	var query any
	var docs []any
	var err error
	if jinaTextOnlyReranker(rr.Model) {
		if query, err = requireText(rr.Query.Parts, "Jina "+rr.Model+" rerank query"); err != nil {
			return nil, err
		}
		texts, err := rerankTexts(rr, "Jina "+rr.Model+" rerank documents")
		if err != nil {
			return nil, err
		}
		docs = make([]any, len(texts))
		for i, text := range texts {
			docs[i] = text
		}
	} else {
		if query, err = rerankObject(rr.Query, "Jina rerank query", false); err != nil {
			return nil, err
		}
		if docs, err = rerankObjects(rr, "Jina rerank documents", false); err != nil {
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
		out["top_n"] = *rr.TopN
	}
	known := map[string]bool{}
	v3 := strings.HasPrefix(rr.Model, jinaRerankV3Prefix)
	if v3 {
		known = keySet("return_embeddings")
	}
	switch limit := rr.MaxTokensPerDoc; {
	case limit == nil:
	case !v3:
		audit.AuditLossy("$.max_tokens_per_doc", "Jina model "+rr.Model+" has no per-document token limit")
	default:
		n := min(max(*limit, jinaMaxDocLengthLowest), jinaMaxDocLengthUpper)
		out["max_doc_length"] = n
		if n != *limit {
			audit.AuditTransformed("$.max_doc_length", fmt.Sprintf("Jina max_doc_length is between %d and %d; %d becomes %d", jinaMaxDocLengthLowest, jinaMaxDocLengthUpper, *limit, n))
		}
	}
	auditRerankLossy(rr, audit, "Jina")
	encodeRerankExtras(rr, out, "jina", known, audit)
	return marshal(out)
}

func decodeJinaRerankResponse(body []byte, full bool) (*Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	resp := &Response{Model: root.Get("model").Str}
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

func encodeJinaRerankResponse(resp *Response) ([]byte, error) {
	return marshal(map[string]any{
		"model":   resp.Model,
		"results": rerankHitsJSON(resp.Rerank, "relevance_score", true),
		"usage":   map[string]any{"total_tokens": resp.Usage.InputTokens},
	})
}

var teiRerank = &codec{
	id:             "tei_rerank",
	operation:      OperationRerankCreate,
	decodeRerank:   decodeTEIRerank,
	encodeRerank:   encodeTEIRerank,
	decodeResponse: decodeTEIRerankResponse,
	encodeResponse: encodeTEIRerankResponse,
}

var teiRerankKnown = keySet("query", "texts", "raw_scores", "return_text", "truncate", "truncation_direction")

func decodeTEIRerank(body []byte, rr *RerankRequest, audit *DecodeAudit) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	if err := decodeRerankCommon(rr, root, "query", "texts", "", "return_text"); err != nil {
		return err
	}
	if truncate := root.Get("truncate"); truncate.IsBool() {
		v := truncate.Bool()
		rr.Truncate = &v
	}
	extras := Extras{}
	for _, key := range []string{"raw_scores", "truncation_direction"} {
		if value := root.Get(key); value.Exists() {
			extras[key] = []byte(value.Raw)
		}
	}
	if len(extras) > 0 {
		rr.Extras = extras
	}
	audit.markPresent(body, "rerank.query", "query")
	audit.markPresent(body, "rerank.documents", "texts")
	audit.recordUnknownFields(body, teiRerankKnown)
	return nil
}

func encodeTEIRerank(rr *RerankRequest, audit Auditor) ([]byte, error) {
	query, err := requireText(rr.Query.Parts, "TEI rerank query")
	if err != nil {
		return nil, err
	}
	docs, err := rerankTexts(rr, "TEI rerank documents")
	if err != nil {
		return nil, err
	}
	out := map[string]any{"query": query, "texts": docs, "return_text": rr.ReturnDocuments}
	if rr.Truncate != nil {
		out["truncate"] = *rr.Truncate
	}
	if rr.MaxTokensPerDoc != nil {
		audit.AuditLossy("$.max_tokens_per_doc", "TEI rerank has no per-document token limit")
	}
	if rr.TopN != nil {

		audit.AuditTransformed("$.top_n", "TEI scores every document; the gateway keeps the top results")
	}
	auditRerankLossy(rr, audit, "TEI")
	encodeRerankExtras(rr, out, "tei", keySet("raw_scores", "truncation_direction"), audit)
	return marshal(out)
}

func decodeTEIRerankResponse(body []byte, full bool) (*Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	resp := &Response{}
	if !full {
		return resp, nil
	}
	result, err := decodeRerankResults(gjson.ParseBytes(body), "score")
	if err != nil {
		return nil, err
	}
	resp.Rerank = result
	return resp, nil
}

func encodeTEIRerankResponse(resp *Response) ([]byte, error) {
	out := make([]map[string]any, 0, len(resp.Rerank.Results))
	for _, hit := range resp.Rerank.Results {
		item := map[string]any{"index": hit.Index, "score": hit.Score}
		if resp.Rerank.ReturnDocuments && hit.Document != nil {
			item["text"] = hit.Document.Text()
		}
		out = append(out, item)
	}
	return marshal(out)
}
