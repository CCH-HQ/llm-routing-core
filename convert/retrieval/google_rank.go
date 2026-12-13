// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

const (
	googleRankMaxRecords   = 1000
	googleRankDefaultModel = "semantic-ranker-default@latest"
)

var googleDiscoveryEngineRerank = &codec{
	id:             "google_rank",
	operation:      OperationRerankCreate,
	decodeRerank:   decodeGoogleRank,
	encodeRerank:   encodeGoogleRank,
	decodeResponse: decodeGoogleRankResponse,
	encodeResponse: encodeGoogleRankResponse,
}

var googleRankKnown = keySet("model", "query", "records", "topN", "ignoreRecordDetailsInResponse", "userLabels")

func decodeGoogleRank(body []byte, rr *RerankRequest, audit *DecodeAudit) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	if m := root.Get("model"); m.Type == gjson.String && strings.TrimSpace(m.Str) != "" {
		rr.Model = strings.TrimSpace(m.Str)
	}
	query := root.Get("query")
	if !query.Exists() || query.Type != gjson.String {
		return fmt.Errorf("query is required")
	}
	rr.Query = TextRerankItem(query.Str)

	records := root.Get("records")
	if !records.IsArray() || len(records.Array()) == 0 {
		return fmt.Errorf("records must be a non-empty array")
	}
	arr := records.Array()
	ids := make([]string, len(arr))
	customIDs := false
	for i, rec := range arr {
		if !rec.IsObject() {
			return fmt.Errorf("records[%d] must be an object", i)
		}
		id := rec.Get("id").String()
		if id == "" {
			id = strconv.Itoa(i)
		} else if id != strconv.Itoa(i) {
			customIDs = true
		}
		ids[i] = id
		title := rec.Get("title").String()
		content := rec.Get("content").String()
		if title == "" && content == "" {
			return fmt.Errorf("records[%d] must set at least one of title or content", i)
		}
		text := content
		if text == "" {
			text = title
		} else if title != "" && title != "-" {
			text = title + "\n" + content
		}
		rr.Documents = append(rr.Documents, TextRerankItem(text))
	}
	if customIDs {
		rr.RecordIDs = ids
	}
	if topN := root.Get("topN"); topN.Type == gjson.Number && topN.Int() > 0 {
		n := int(topN.Int())
		rr.TopN = &n
	}
	rr.ReturnDocuments = !root.Get("ignoreRecordDetailsInResponse").Bool()
	if labels := root.Get("userLabels"); labels.IsObject() {
		rr.Extras = Extras{"userLabels": []byte(labels.Raw)}
	}
	audit.markPresent(body, "rerank.query", "query")
	audit.markPresent(body, "rerank.documents", "records")
	audit.recordUnknownFields(body, googleRankKnown)
	return nil
}

func encodeGoogleRank(rr *RerankRequest, audit Auditor) ([]byte, error) {
	if err := rerankDocumentLimit(rr, "Google Discovery Engine rank", googleRankMaxRecords); err != nil {
		return nil, err
	}
	query, err := requireText(rr.Query.Parts, "Google Discovery Engine rank query")
	if err != nil {
		return nil, err
	}
	texts, err := rerankTexts(rr, "Google Discovery Engine rank documents")
	if err != nil {
		return nil, err
	}
	useRecordIDs := uniqueNonEmptyStrings(rr.RecordIDs, len(texts))
	records := make([]map[string]any, len(texts))
	for i, text := range texts {
		id := strconv.Itoa(i)
		if useRecordIDs {
			id = rr.RecordIDs[i]
		}
		rec := map[string]any{"id": id}
		if text != "" {
			rec["content"] = text
		} else {

			rec["title"] = "-"
		}
		records[i] = rec
	}
	model := strings.TrimSpace(rr.Model)
	if model == "" {
		model = googleRankDefaultModel
	}
	out := map[string]any{
		"model":   model,
		"query":   query,
		"records": records,
	}
	if rr.TopN != nil && *rr.TopN > 0 {
		out["topN"] = *rr.TopN
	}
	if !rr.ReturnDocuments {
		out["ignoreRecordDetailsInResponse"] = true
	}
	auditRerankLossy(rr, audit, "Google Discovery Engine")
	if rr.MaxTokensPerDoc != nil {
		audit.AuditLossy("$.max_tokens_per_doc", "Google Discovery Engine rank chunks overlong records automatically and has no max_tokens_per_doc field")
	}
	encodeRerankExtras(rr, out, "Google Discovery Engine", map[string]bool{"userLabels": true}, audit)
	return marshal(out)
}

func decodeGoogleRankResponse(body []byte, full bool) (*Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	records := root.Get("records")
	if !records.Exists() {
		return &Response{Rerank: &RerankResult{}}, nil
	}
	if !records.IsArray() {
		return nil, fmt.Errorf("records must be an array")
	}
	if !full {
		return &Response{}, nil
	}
	res := &RerankResult{}
	for i, item := range records.Array() {
		idStr := item.Get("id").String()
		idx, err := strconv.Atoi(idStr)
		if err != nil {
			idx = i
		}
		score := 0.0
		if sc := item.Get("score"); sc.Type == gjson.Number {
			score, err = finiteNumber(sc, fmt.Sprintf("records[%d].score", i))
			if err != nil {
				return nil, err
			}
		}
		hit := RerankHit{Index: idx, ID: idStr, Score: score}
		content := item.Get("content").String()
		title := item.Get("title").String()
		if content != "" || (title != "" && title != "-") {
			text := content
			if text == "" {
				text = title
			}
			doc := TextRerankItem(text)
			hit.Document = &doc
			res.ReturnDocuments = true
		}
		res.Results = append(res.Results, hit)
	}
	SortHits(res.Results)
	return &Response{Rerank: res}, nil
}

func encodeGoogleRankResponse(resp *Response) ([]byte, error) {
	result := resp.Rerank
	records := make([]map[string]any, 0, len(result.Results))
	for _, hit := range result.Results {
		id := strconv.Itoa(hit.Index)
		if hit.Index >= 0 && hit.Index < len(result.RecordIDs) && result.RecordIDs[hit.Index] != "" {
			id = result.RecordIDs[hit.Index]
		} else if hit.ID != "" {
			id = hit.ID
		}
		rec := map[string]any{
			"id":    id,
			"score": hit.Score,
		}
		if result.ReturnDocuments && hit.Document != nil {
			rec["content"] = hit.Document.Text()
		}
		records = append(records, rec)
	}
	return marshal(map[string]any{"records": records})
}

func uniqueNonEmptyStrings(ids []string, wantLen int) bool {
	if len(ids) != wantLen || wantLen == 0 {
		return false
	}
	seen := make(map[string]struct{}, wantLen)
	for _, id := range ids {
		if id == "" {
			return false
		}
		if _, dup := seen[id]; dup {
			return false
		}
		seen[id] = struct{}{}
	}
	return true
}

// ResolveRerankRecordIDs resolves rerank record i ds.
func ResolveRerankRecordIDs(recordIDs []string, result *RerankResult) {
	if result == nil || len(recordIDs) == 0 {
		return
	}
	result.RecordIDs = append([]string(nil), recordIDs...)
	if !uniqueNonEmptyStrings(recordIDs, len(recordIDs)) {
		return
	}
	byID := make(map[string]int, len(recordIDs))
	for i, id := range recordIDs {
		byID[id] = i
	}
	for i := range result.Results {
		if id := result.Results[i].ID; id != "" {
			if idx, ok := byID[id]; ok {
				result.Results[i].Index = idx
			}
		}
	}
}
