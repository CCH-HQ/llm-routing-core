// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

var teiRerank = &codec{
	id:             "tei_rerank",
	operation:      OperationRerankCreate,
	decodeRequest:  decodeTEIRerank,
	encodeRequest:  encodeTEIRerank,
	decodeResponse: decodeTEIRerankResponse,
	encodeResponse: encodeTEIRerankResponse,
}

var teiRerankKnown = keySet("query", "texts", "raw_scores", "return_text", "truncate", "truncation_direction")

func decodeTEIRerank(body []byte, req *canonical.Request) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	rerank, err := decodeRerankCommon(root, "query", "texts", "", "return_text")
	if err != nil {
		return err
	}
	if truncate := root.Get("truncate"); truncate.IsBool() {
		v := truncate.Bool()
		rerank.Truncate = &v
	}
	extras := canonical.Extras{}
	for _, key := range []string{"raw_scores", "truncation_direction"} {
		if value := root.Get(key); value.Exists() {
			extras[key] = []byte(value.Raw)
		}
	}
	if len(extras) > 0 {
		rerank.Extras = extras
	}
	req.Rerank = rerank
	markPresent(req, body, "rerank.query", "query")
	markPresent(req, body, "rerank.documents", "texts")
	recordUnknownFields(req, body, "tei", "rerank", OperationRerankCreate, teiRerankKnown)
	return nil
}

func encodeTEIRerank(req *canonical.Request) ([]byte, error) {
	rerank := req.Rerank
	query, err := requireText(rerank.Query.Parts, "TEI rerank query")
	if err != nil {
		return nil, err
	}
	docs, err := rerankTexts(rerank, "TEI rerank documents")
	if err != nil {
		return nil, err
	}
	out := map[string]any{"query": query, "texts": docs, "return_text": rerank.ReturnDocuments}
	if rerank.Truncate != nil {
		out["truncate"] = *rerank.Truncate
	}
	if rerank.MaxTokensPerDoc != nil {
		auditLossyField(req, "$.max_tokens_per_doc", "TEI rerank has no per-document token limit")
	}
	if rerank.TopN != nil {

		auditTransformedField(req, "$.top_n", "TEI scores every document; the gateway keeps the top results")
	}
	auditRerankLossy(req, "TEI")
	encodeRerankExtras(req, out, "tei", keySet("raw_scores", "truncation_direction"))
	return marshal(out)
}

func decodeTEIRerankResponse(body []byte, full bool) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	resp := &canonical.Response{}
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

func encodeTEIRerankResponse(resp *canonical.Response) ([]byte, error) {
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
