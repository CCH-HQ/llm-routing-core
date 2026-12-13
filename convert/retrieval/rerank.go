// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"fmt"
	"math"
	"slices"

	"github.com/tidwall/gjson"
)

// rerank.go —— 各家重排格式共用的部件:查询与文档的读写、结果的读取与排序、有损审计。

// decodeRerankCommon 读取 {query, documents, top_n, return_documents} 形状的公共部分。文档可以是
// 字符串、{text} 对象、{image} 对象(Jina m0、qwen3-vl-rerank)或 {video} 对象(qwen3-vl-rerank)。topNKey、
// returnDocsKey 为空表示这种形状没有该字段。
func decodeRerankCommon(rr *RerankRequest, root gjson.Result, queryKey, docsKey, topNKey, returnDocsKey string) error {
	query := root.Get(queryKey)
	if !query.Exists() {
		return fmt.Errorf("%s is required", queryKey)
	}
	queryItem, err := rerankItem(query)
	if err != nil {
		return fmt.Errorf("%s: %w", queryKey, err)
	}
	docs := root.Get(docsKey)
	if !docs.IsArray() || len(docs.Array()) == 0 {
		return fmt.Errorf("%s must be a non-empty array", docsKey)
	}
	rr.Query = queryItem
	for i, doc := range docs.Array() {
		item, err := rerankItem(doc)
		if err != nil {
			return fmt.Errorf("%s[%d]: %w", docsKey, i, err)
		}
		rr.Documents = append(rr.Documents, item)
	}
	if topNKey != "" {
		if topN := root.Get(topNKey); topN.Type == gjson.Number {
			n := int(topN.Int())
			rr.TopN = &n
		}
	}
	if returnDocsKey != "" {
		rr.ReturnDocuments = root.Get(returnDocsKey).Bool()
	}
	return nil
}

// rerankItem 读取查询或文档:字符串、{text}、{image}、{video}。
func rerankItem(v gjson.Result) (RerankItem, error) {
	switch {
	case v.Type == gjson.String:
		return TextRerankItem(v.Str), nil
	case v.IsObject() && v.Get("text").Type == gjson.String:
		return TextRerankItem(v.Get("text").Str), nil
	case v.IsObject() && v.Get("image").Type == gjson.String:
		return RerankItem{Parts: []Part{jinaMediaPart(v.Get("image").Str, "image")}}, nil
	case v.IsObject() && v.Get("video").Type == gjson.String:
		return RerankItem{Parts: []Part{mediaPart(v.Get("video").Str, "video/mp4")}}, nil
	}
	return RerankItem{}, fmt.Errorf("expected a string, a {text} object, an {image} object or a {video} object")
}

// rerankTexts 返回全部文档的文本;有非文本文档时返回 UnprocessableError。
func rerankTexts(rr *RerankRequest, where string) ([]string, error) {
	out := make([]string, len(rr.Documents))
	for i, doc := range rr.Documents {
		text, err := requireText(doc.Parts, where)
		if err != nil {
			return nil, err
		}
		out[i] = text
	}
	return out, nil
}

// rerankObject 把查询或一个文档写成对象输入的形状:文本写字符串,一张图片写 {image},一段视频写 {video}
// (video 为真时,qwen3-vl-rerank)。其余内容目标承载不了,返回 422。
func rerankObject(item RerankItem, where string, video bool) (any, error) {
	if item.TextOnly() {
		return item.Text(), nil
	}
	if len(item.Parts) != 1 {
		return nil, unprocessable(fmt.Sprintf("%s takes one part per item; an item has %d parts", where, len(item.Parts)))
	}
	part := item.Parts[0]
	switch {
	case part.Type == PartImage:
		return map[string]string{"image": imageRef(part)}, nil
	case video && part.Type == PartDocument && mediaKind(part) == "video":
		return map[string]string{"video": documentRef(part)}, nil
	}
	return nil, unsupportedContent(where, part.Type)
}

// rerankObjects 把全部文档写成对象输入的形状(rerankObject)。
func rerankObjects(rr *RerankRequest, where string, video bool) ([]any, error) {
	out := make([]any, len(rr.Documents))
	for i, doc := range rr.Documents {
		item, err := rerankObject(doc, where, video)
		if err != nil {
			return nil, err
		}
		out[i] = item
	}
	return out, nil
}

// rerankDocumentLimit 在文档数超过目标格式写明的上限时返回 422(允许换候选):少排几个文档会悄悄改掉客户端要的
// 结果,不截断。
func rerankDocumentLimit(rr *RerankRequest, where string, limit int) error {
	if len(rr.Documents) > limit {
		return unprocessable(fmt.Sprintf("%s takes at most %d documents per request; the request has %d", where, limit, len(rr.Documents)))
	}
	return nil
}

// decodeRerankResults 读取结果数组:每项 {index, <scoreKey>, document?},按得分降序排列。
func decodeRerankResults(results gjson.Result, scoreKeys ...string) (*RerankResult, error) {
	if !results.IsArray() {
		return nil, fmt.Errorf("response has no result array")
	}
	out := &RerankResult{}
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
		hit := RerankHit{Index: int(index.Num), Score: score}
		if doc := item.Get("document"); doc.Exists() && doc.Type != gjson.Null {
			docItem, err := rerankItem(doc)
			if err != nil {
				return nil, fmt.Errorf("results[%d].document: %w", i, err)
			}
			hit.Document = &docItem
		} else if text := item.Get("text"); text.Type == gjson.String {
			docItem := TextRerankItem(text.Str)
			hit.Document = &docItem
		}
		out.Results = append(out.Results, hit)
	}
	SortHits(out.Results)
	return out, nil
}

// rerankHitsJSON 写结果数组:{index, <scoreKey>},客户端要求时带回文档。
func rerankHitsJSON(result *RerankResult, scoreKey string, documentAsObject bool) []map[string]any {
	out := make([]map[string]any, 0, len(result.Results))
	for _, hit := range result.Results {
		item := map[string]any{"index": hit.Index, scoreKey: hit.Score}
		if result.ReturnDocuments && hit.Document != nil {
			if documentAsObject {
				item["document"] = rerankHitDocumentObject(hit.Document)
			} else {
				item["document"] = hit.Document.Text()
			}
		}
		out = append(out, item)
	}
	return out
}

func rerankHitDocumentObject(doc *RerankItem) map[string]any {
	if !doc.TextOnly() && len(doc.Parts) == 1 {
		part := doc.Parts[0]
		switch {
		case part.Type == PartImage:
			return map[string]any{"image": imageRef(part)}
		case part.Type == PartDocument && mediaKind(part) == "video":
			return map[string]any{"video": documentRef(part)}
		}
	}
	return map[string]any{"text": doc.Text()}
}

// auditRerankLossy 记录目标格式表达不了的重排参数。Voyage 的打分指令由它的编码器处理(写进查询或记审计)。
func auditRerankLossy(rr *RerankRequest, audit Auditor, format string) {
	if rr.Instruction != "" && !slices.Contains([]string{"DashScope", "Voyage"}, format) {
		audit.AuditLossy("$.instruct", format+" rerank has no instruction field")
	}
	if rr.Truncate != nil && !slices.Contains([]string{"Voyage", "TEI"}, format) {
		audit.AuditLossy("$.truncation", format+" rerank has no truncation switch")
	}
}

// encodeRerankExtras 把目标格式认识的重排厂商字段原样写出,不认识的记有损审计。
func encodeRerankExtras(rr *RerankRequest, out map[string]any, format string, known map[string]bool, audit Auditor) {
	keys := make([]string, 0, len(rr.Extras))
	for key := range rr.Extras {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		if known[key] {
			out[key] = rr.Extras[key]
			continue
		}
		audit.AuditLossy("$."+key, format+" rerank has no "+key+" field")
	}
}
