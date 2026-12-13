// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"fmt"
	"math"
	"slices"
	"sort"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func decodeRerankCommon(root gjson.Result, queryKey, docsKey, topNKey, returnDocsKey string) (*canonical.RerankRequest, error) {
	query := root.Get(queryKey)
	if !query.Exists() {
		return nil, fmt.Errorf("%s is required", queryKey)
	}
	queryItem, err := rerankItem(query)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", queryKey, err)
	}
	docs := root.Get(docsKey)
	if !docs.IsArray() || len(docs.Array()) == 0 {
		return nil, fmt.Errorf("%s must be a non-empty array", docsKey)
	}
	rerank := &canonical.RerankRequest{Query: queryItem}
	for i, doc := range docs.Array() {
		item, err := rerankItem(doc)
		if err != nil {
			return nil, fmt.Errorf("%s[%d]: %w", docsKey, i, err)
		}
		rerank.Documents = append(rerank.Documents, item)
	}
	if topNKey != "" {
		if topN := root.Get(topNKey); topN.Type == gjson.Number {
			n := int(topN.Int())
			rerank.TopN = &n
		}
	}
	if returnDocsKey != "" {
		rerank.ReturnDocuments = root.Get(returnDocsKey).Bool()
	}
	return rerank, nil
}

func rerankItem(v gjson.Result) (canonical.RerankItem, error) {
	switch {
	case v.Type == gjson.String:
		return canonical.TextRerankItem(v.Str), nil
	case v.IsObject() && v.Get("text").Type == gjson.String:
		return canonical.TextRerankItem(v.Get("text").Str), nil
	case v.IsObject() && v.Get("image").Type == gjson.String:
		return canonical.RerankItem{Parts: []canonical.ContentBlock{jinaMediaPart(v.Get("image").Str, "image")}}, nil
	case v.IsObject() && v.Get("video").Type == gjson.String:
		return canonical.RerankItem{Parts: []canonical.ContentBlock{mediaPart(v.Get("video").Str, "video/mp4")}}, nil
	}
	return canonical.RerankItem{}, fmt.Errorf("expected a string, a {text} object, an {image} object or a {video} object")
}

func rerankTexts(rerank *canonical.RerankRequest, where string) ([]string, error) {
	out := make([]string, len(rerank.Documents))
	for i, doc := range rerank.Documents {
		text, err := requireText(doc.Parts, where)
		if err != nil {
			return nil, err
		}
		out[i] = text
	}
	return out, nil
}

func rerankObject(item canonical.RerankItem, where string, video bool) (any, error) {
	if item.TextOnly() {
		return item.Text(), nil
	}
	if len(item.Parts) != 1 {
		return nil, unprocessable(fmt.Sprintf("%s takes one part per item; an item has %d parts", where, len(item.Parts)))
	}
	part := item.Parts[0]
	switch {
	case part.Type == canonical.ContentTypeImage:
		return map[string]string{"image": imageRef(part.Image)}, nil
	case video && part.Type == canonical.ContentTypeDocument && mediaKind(part.Document) == "video":
		return map[string]string{"video": documentRef(part.Document)}, nil
	}
	return nil, unsupportedContent(where, part.Type)
}

func rerankObjects(rerank *canonical.RerankRequest, where string, video bool) ([]any, error) {
	out := make([]any, len(rerank.Documents))
	for i, doc := range rerank.Documents {
		item, err := rerankObject(doc, where, video)
		if err != nil {
			return nil, err
		}
		out[i] = item
	}
	return out, nil
}

func rerankDocumentLimit(rerank *canonical.RerankRequest, where string, limit int) error {
	if len(rerank.Documents) > limit {
		return unprocessable(fmt.Sprintf("%s takes at most %d documents per request; the request has %d", where, limit, len(rerank.Documents)))
	}
	return nil
}

func decodeRerankResults(results gjson.Result, scoreKeys ...string) (*canonical.RerankResult, error) {
	if !results.IsArray() {
		return nil, fmt.Errorf("response has no result array")
	}
	if len(scoreKeys) == 0 {
		return nil, fmt.Errorf("rerank score key is required")
	}
	out := &canonical.RerankResult{}
	for i, item := range results.Array() {
		index := item.Get("index")
		if index.Type != gjson.Number {
			return nil, fmt.Errorf("results[%d].index is missing", i)
		}
		if math.IsNaN(index.Num) || math.IsInf(index.Num, 0) || index.Num < 0 || index.Num != math.Trunc(index.Num) || index.Num > float64(math.MaxInt32) {
			return nil, fmt.Errorf("results[%d].index (%s) must be a non-negative integer", i, index.Raw)
		}
		scoreKey := scoreKeys[0]
		for _, k := range scoreKeys {
			if item.Get(k).Exists() {
				scoreKey = k
				break
			}
		}
		score, err := finiteNumber(item.Get(scoreKey), fmt.Sprintf("results[%d].%s", i, scoreKey))
		if err != nil {
			return nil, err
		}
		hit := canonical.RerankHit{Index: int(index.Num), Score: score}
		if doc := item.Get("document"); doc.Exists() && doc.Type != gjson.Null {
			docItem, err := rerankItem(doc)
			if err != nil {
				return nil, fmt.Errorf("results[%d].document: %w", i, err)
			}
			hit.Document = &docItem
		} else if text := item.Get("text"); text.Type == gjson.String {
			docItem := canonical.TextRerankItem(text.Str)
			hit.Document = &docItem
		}
		out.Results = append(out.Results, hit)
	}
	SortHits(out.Results)
	return out, nil
}

// SortHits handles sort hits.
func SortHits(hits []canonical.RerankHit) {
	sort.SliceStable(hits, func(i, j int) bool {
		nanI, nanJ := math.IsNaN(hits[i].Score), math.IsNaN(hits[j].Score)
		if nanI != nanJ {
			return !nanI
		}
		if !nanI && hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Index < hits[j].Index
	})
}

func rerankHitsJSON(result *canonical.RerankResult, scoreKey string, documentAsObject bool) []map[string]any {
	out := make([]map[string]any, 0, len(result.Results))
	for _, hit := range result.Results {
		item := map[string]any{"index": hit.Index, scoreKey: hit.Score}
		if result.ReturnDocuments && hit.Document != nil {
			if documentAsObject {
				item["document"] = map[string]any{"text": hit.Document.Text()}
			} else {
				item["document"] = hit.Document.Text()
			}
		}
		out = append(out, item)
	}
	return out
}

func auditRerankLossy(req *canonical.Request, format string) {
	rerank := req.Rerank
	if rerank.Instruction != "" && !slices.Contains([]string{"DashScope", "Voyage"}, format) {
		auditLossyField(req, "$.instruct", format+" rerank has no instruction field")
	}
	if rerank.Truncate != nil && !slices.Contains([]string{"Voyage", "TEI"}, format) {
		auditLossyField(req, "$.truncation", format+" rerank has no truncation switch")
	}
}

func encodeRerankExtras(req *canonical.Request, out map[string]any, format string, known map[string]bool) {
	keys := make([]string, 0, len(req.Rerank.Extras))
	for key := range req.Rerank.Extras {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		if known[key] {
			out[key] = req.Rerank.Extras[key]
			continue
		}
		auditLossyField(req, "$."+key, format+" rerank has no "+key+" field")
	}
}
