// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
)

type rerankTarget struct {
	key, model     string
	images, videos bool

	returnFlag string
}

var rerankTargets = []rerankTarget{
	{key: "cohere.rerank.create", model: "rerank-v3.5"},
	{key: "cohere.rerank.create~v1", model: "rerank-english-v3.0", returnFlag: "return_documents"},
	{key: "voyage.rerank.create", model: "rerank-2.5", returnFlag: "return_documents"},
	{key: "tei.rerank.create", model: "bge-reranker-v2-m3", returnFlag: "return_text"},
	{key: "jina.rerank.create", model: "jina-reranker-v2-base-multilingual", returnFlag: "return_documents"},
	{key: "jina.rerank.create", model: "jina-reranker-m0", images: true, returnFlag: "return_documents"},
	{key: "dashscope.rerank.create", model: "qwen3-rerank", returnFlag: "parameters.return_documents"},
	{key: "dashscope.rerank.create", model: "qwen3-vl-rerank", images: true, videos: true, returnFlag: "parameters.return_documents"},
	{key: "dashscope.rerank.create~compatible", model: "qwen3-rerank", returnFlag: "return_documents"},
}

func documentKind(item canonical.RerankItem) string {
	if item.TextOnly() {
		return "text"
	}
	if item.Parts[0].Type == canonical.ContentTypeImage {
		return "image"
	}
	return "video"
}

func TestPropertyRerankMediaDocumentsReachOnlyTargetsThatTakeThem(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		target := rapid.SampledFrom(rerankTargets).Draw(rt, "target")
		ep := mustEndpoint(t, target.key)
		kinds := rapid.SliceOfN(rapid.SampledFrom([]string{"text", "text", "image", "video"}), 1, 6).Draw(rt, "documents")
		req := &canonical.Request{Model: target.model, Rerank: &canonical.RerankRequest{Query: canonical.TextRerankItem("a ceramic teapot")}}
		images, videos := 0, 0
		for i, kind := range kinds {
			switch kind {
			case "text":
				req.Rerank.Documents = append(req.Rerank.Documents, canonical.TextRerankItem(fmt.Sprintf("a brass lamp %d", i)))
			case "image":
				images++
				req.Rerank.Documents = append(req.Rerank.Documents, canonical.RerankItem{Parts: []canonical.ContentBlock{imagePart(fmt.Sprintf("https://example.com/book-%d.png", i))}})
			default:
				videos++
				req.Rerank.Documents = append(req.Rerank.Documents, canonical.RerankItem{Parts: []canonical.ContentBlock{mediaPart(fmt.Sprintf("https://example.com/book-%d.mp4", i), "video/mp4")}})
			}
		}
		wire, err := ep.EncodeRequest(req)
		accepted := (images == 0 || target.images) && (videos == 0 || target.videos) && videos <= dashScopeVLRerankMaxVideos
		if !accepted {
			if !refusedWithFailover(err) {
				rt.Fatalf("%s %s: %d image and %d video documents must be refused with failover, got %v: %s", target.key, target.model, images, videos, err, wire)
			}
			return
		}
		if err != nil {
			rt.Fatalf("%s %s: encode: %v", target.key, target.model, err)
		}
		back := &canonical.Request{}
		if err := ep.DecodeRequest(wire, back); err != nil {
			rt.Fatalf("%s: the encoded request does not decode: %v\n%s", target.key, err, wire)
		}
		if len(back.Rerank.Documents) != len(kinds) || back.Rerank.Query.Text() != "a ceramic teapot" {
			rt.Fatalf("%s received %d documents for %d: %s", target.key, len(back.Rerank.Documents), len(kinds), wire)
		}
		for i, doc := range back.Rerank.Documents {
			want := req.Rerank.Documents[i]
			if documentKind(doc) != kinds[i] || doc.Text() != want.Text() {
				rt.Fatalf("%s: document %d arrived as %s %q, the client sent %s %q: %s", target.key, i, documentKind(doc), doc.Text(), kinds[i], want.Text(), wire)
			}
		}
	})
}

func TestPropertyRerankDocumentLimits(t *testing.T) {
	limits := []struct {
		key, model, kind string
		limit            int
	}{
		{"voyage.rerank.create", "rerank-2.5", "text", 1000},
		{"dashscope.rerank.create", "qwen3-rerank", "text", 500},
		{"dashscope.rerank.create~compatible", "qwen3-rerank", "text", 500},
		{"dashscope.rerank.create", "qwen3-vl-rerank", "text", 100},
		{"dashscope.rerank.create", "qwen3-vl-rerank", "image", 40},
		{"dashscope.rerank.create", "qwen3-vl-rerank", "video", 4},
	}
	rapid.Check(t, func(rt *rapid.T) {
		target := rapid.SampledFrom(limits).Draw(rt, "target")
		ep := mustEndpoint(t, target.key)
		n := rapid.IntRange(max(1, target.limit-3), target.limit+3).Draw(rt, "documents")
		req := &canonical.Request{Model: target.model, Rerank: &canonical.RerankRequest{Query: canonical.TextRerankItem("a ceramic teapot")}}
		req.Rerank.Documents = make([]canonical.RerankItem, n)
		for i := range req.Rerank.Documents {
			switch target.kind {
			case "text":
				req.Rerank.Documents[i] = canonical.TextRerankItem("a paper book about tides")
			case "image":
				req.Rerank.Documents[i] = canonical.RerankItem{Parts: []canonical.ContentBlock{imagePart("https://example.com/lamp.png")}}
			default:
				req.Rerank.Documents[i] = canonical.RerankItem{Parts: []canonical.ContentBlock{mediaPart("https://example.com/lamp.mp4", "video/mp4")}}
			}
		}
		wire, err := ep.EncodeRequest(req)
		if n > target.limit {
			if !refusedWithFailover(err) {
				rt.Fatalf("%s %s: %d %s documents over the limit of %d must be refused with failover, got %v", target.key, target.model, n, target.kind, target.limit, err)
			}
			return
		}
		if err != nil {
			rt.Fatalf("%s %s: encode %d documents: %v", target.key, target.model, n, err)
		}
		back := &canonical.Request{}
		if err := ep.DecodeRequest(wire, back); err != nil || len(back.Rerank.Documents) != n {
			rt.Fatalf("%s: %d documents were sent for %d, %v", target.key, len(back.Rerank.Documents), n, err)
		}
	})
}

func TestPropertyCohereRerankBodiesCarryOnlyTheirOwnFields(t *testing.T) {
	documented := map[string]map[string]bool{
		"cohere.rerank.create":             keySet("model", "query", "documents", "top_n", "max_tokens_per_doc", "priority", "relevant_spans"),
		"cohere.rerank.create~v1":          keySet("model", "query", "documents", "top_n", "rank_fields", "return_documents", "max_chunks_per_doc"),
		"cohere.rerank.create~unversioned": keySet("model", "query", "documents", "top_n", "rank_fields", "return_documents", "max_chunks_per_doc"),
	}
	extras := map[string]string{
		"max_chunks_per_doc": "10", "rank_fields": `["title"]`, "priority": "3", "relevant_spans": `{"mode":"enabled"}`,
		"return_embeddings": "true", "fps": "0.5", "raw_scores": "true",
	}
	names := make([]string, 0, len(extras))
	for name := range extras {
		names = append(names, name)
	}
	slices.Sort(names)
	keys := []string{"cohere.rerank.create", "cohere.rerank.create~v1", "cohere.rerank.create~unversioned"}
	rapid.Check(t, func(rt *rapid.T) {
		key := rapid.SampledFrom(keys).Draw(rt, "target")
		rerank := &canonical.RerankRequest{Query: canonical.TextRerankItem("a ceramic teapot")}
		for _, text := range drawTexts(rt, "document", 1, 5) {
			rerank.Documents = append(rerank.Documents, canonical.TextRerankItem(text))
		}
		if rapid.Bool().Draw(rt, "top_n") {
			n := rapid.IntRange(1, 5).Draw(rt, "top_n_value")
			rerank.TopN = &n
		}
		if rapid.Bool().Draw(rt, "max_tokens_per_doc") {
			n := rapid.IntRange(1, 8192).Draw(rt, "max_tokens_per_doc_value")
			rerank.MaxTokensPerDoc = &n
		}
		rerank.ReturnDocuments = rapid.Bool().Draw(rt, "return_documents")
		if rapid.Bool().Draw(rt, "instruction") {
			rerank.Instruction = "Rank by material"
		}
		if rapid.Bool().Draw(rt, "truncate") {
			v := rapid.Bool().Draw(rt, "truncate_value")
			rerank.Truncate = &v
		}
		for _, name := range names {
			if rapid.Bool().Draw(rt, "extra_"+name) {
				if rerank.Extras == nil {
					rerank.Extras = canonical.Extras{}
				}
				rerank.Extras[name] = []byte(extras[name])
			}
		}
		wire, err := mustEndpoint(t, key).EncodeRequest(&canonical.Request{Model: "rerank-v3.5", Rerank: rerank})
		if err != nil {
			rt.Fatalf("%s: encode: %v", key, err)
		}
		for name := range gjson.ParseBytes(wire).Map() {
			if !documented[key][name] {
				rt.Fatalf("%s: %q is not a field of this request shape: %s", key, name, wire)
			}
		}
	})
}

func TestPropertyRerankRequestWritesTheReturnFlagAndTopN(t *testing.T) {
	topNPaths := map[string]string{
		"cohere.rerank.create": "top_n", "cohere.rerank.create~v1": "top_n", "voyage.rerank.create": "top_k", "jina.rerank.create": "top_n",
		"dashscope.rerank.create": "parameters.top_n", "dashscope.rerank.create~compatible": "top_n",
	}
	teiFields := keySet("query", "raw_scores", "return_text", "texts", "truncate", "truncation_direction")
	rapid.Check(t, func(rt *rapid.T) {
		target := rapid.SampledFrom(rerankTargets).Draw(rt, "target")
		ep := mustEndpoint(t, target.key)
		rerank := &canonical.RerankRequest{Query: canonical.TextRerankItem("a ceramic teapot"), ReturnDocuments: rapid.Bool().Draw(rt, "return_documents")}
		for _, text := range drawTexts(rt, "document", 1, 6) {
			rerank.Documents = append(rerank.Documents, canonical.TextRerankItem(text))
		}
		topN := 0
		if rapid.Bool().Draw(rt, "has_top_n") {
			topN = rapid.IntRange(1, 9).Draw(rt, "top_n")
			rerank.TopN = &topN
		}
		wire, err := ep.EncodeRequest(&canonical.Request{Model: target.model, Rerank: rerank})
		if err != nil {
			rt.Fatalf("%s: encode: %v", target.key, err)
		}
		root := gjson.ParseBytes(wire)
		if target.returnFlag != "" {
			flag := root.Get(target.returnFlag)

			explicit := ep.Format() == "jina" || ep.Format() == "dashscope" || ep.Format() == "tei"
			if (explicit && !flag.IsBool()) || flag.Bool() != rerank.ReturnDocuments {
				rt.Fatalf("%s: %s = %q for a client that wants documents=%v: %s", target.key, target.returnFlag, flag.Raw, rerank.ReturnDocuments, wire)
			}
		}
		if ep.Format() == "tei" {
			for name := range root.Map() {
				if !teiFields[name] {
					rt.Fatalf("TEI has no %q field: %s", name, wire)
				}
			}
			return
		}
		sent := root.Get(topNPaths[target.key])
		if rerank.TopN == nil && sent.Exists() || rerank.TopN != nil && sent.Int() != int64(topN) {
			rt.Fatalf("%s: %s = %q for top_n %v: %s", target.key, topNPaths[target.key], sent.Raw, rerank.TopN, wire)
		}
	})
}

func TestPropertyTEIRerankResponseIsABareArrayWithoutUsage(t *testing.T) {
	tei := mustEndpoint(t, "tei.rerank.create")
	rapid.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(rt, "documents")
		scores := make([]float64, n)
		ranks := make([]map[string]any, n)
		for i := range ranks {
			scores[i] = rapid.OneOf(rapid.Float64Range(-20, 20), rapid.SampledFrom([]float64{0, 0.5, 1, 0.1 + 0.2})).Draw(rt, fmt.Sprintf("score_%d", i))
			ranks[i] = map[string]any{"index": i, "score": scores[i]}
			switch rapid.SampledFrom([]string{"none", "null", "text"}).Draw(rt, fmt.Sprintf("text_%d", i)) {
			case "null":
				ranks[i]["text"] = nil
			case "text":
				ranks[i]["text"] = fmt.Sprintf("a wool blanket %d", i)
			}
		}
		ranks = rapid.Permutation(ranks).Draw(rt, "wire_order")
		resp, err := tei.DecodeResponse(mustJSON(t, ranks))
		if err != nil {
			rt.Fatalf("decode: %v", err)
		}
		if !reflect.DeepEqual(resp.Usage, canonical.Usage{}) || resp.Model != "" {
			rt.Fatalf("a TEI response carries no usage and no model, got %+v %q", resp.Usage, resp.Model)
		}
		hits := resp.Rerank.Results
		if len(hits) != n {
			rt.Fatalf("%d hits for %d ranks", len(hits), n)
		}
		for i, hit := range hits {
			if math.Float64bits(hit.Score) != math.Float64bits(scores[hit.Index]) {
				rt.Fatalf("hit for document %d has score %v, the upstream sent %v", hit.Index, hit.Score, scores[hit.Index])
			}
			if i > 0 && (hits[i-1].Score < hit.Score || (hits[i-1].Score == hit.Score && hits[i-1].Index > hit.Index)) {
				rt.Fatalf("hits are not sorted by score then index: %+v", hits)
			}
		}
	})
}

func TestPropertyRerankDocumentEchoIsReadInEitherSpelling(t *testing.T) {

	shapes := map[string]struct{ results, score, text string }{
		"cohere.rerank.create~v1":            {"results", "relevance_score", "document.text"},
		"jina.rerank.create":                 {"results", "relevance_score", "document.text"},
		"voyage.rerank.create":               {"data", "relevance_score", "document"},
		"dashscope.rerank.create":            {"output.results", "relevance_score", "document.text"},
		"dashscope.rerank.create~compatible": {"results", "relevance_score", "document.text"},
		"tei.rerank.create":                  {"@this", "score", "text"},
	}
	keys := make([]string, 0, len(shapes))
	for key := range shapes {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	rapid.Check(t, func(rt *rapid.T) {
		upstream := mustEndpoint(t, rapid.SampledFrom([]string{"cohere.rerank.create~v1", "jina.rerank.create", "voyage.rerank.create", "dashscope.rerank.create"}).Draw(rt, "upstream"))
		client := mustEndpoint(t, rapid.SampledFrom(keys).Draw(rt, "client"))
		texts := drawTexts(rt, "document", 1, 5)
		results := make([]map[string]any, len(texts))
		for i, text := range texts {
			results[i] = map[string]any{"index": i, "relevance_score": 1 - float64(i)/8}
			if rapid.Bool().Draw(rt, fmt.Sprintf("as_string_%d", i)) {
				results[i]["document"] = text
			} else {
				results[i]["document"] = map[string]any{"text": text}
			}
		}
		var body any
		switch upstream.Key {
		case "voyage.rerank.create":
			body = map[string]any{"object": "list", "data": results, "model": "rerank-2.5", "usage": map[string]any{"total_tokens": 9}}
		case "dashscope.rerank.create":
			body = map[string]any{"output": map[string]any{"results": results}, "usage": map[string]any{"total_tokens": 9}, "request_id": "q"}
		default:
			body = map[string]any{"id": "r", "model": "sample", "results": results, "usage": map[string]any{"total_tokens": 9}}
		}
		resp, err := upstream.DecodeResponse(mustJSON(t, body))
		if err != nil {
			rt.Fatalf("%s: decode: %v", upstream.Key, err)
		}
		for i, hit := range resp.Rerank.Results {
			if hit.Document == nil || hit.Document.Text() != texts[hit.Index] {
				rt.Fatalf("%s: hit %d document = %+v, want %q", upstream.Key, i, hit.Document, texts[hit.Index])
			}
		}
		resp.Rerank.ReturnDocuments = true
		out, err := client.EncodeResponse(resp)
		if err != nil {
			rt.Fatalf("%s: encode response: %v", client.Key, err)
		}
		shape := shapes[client.Key]
		rows := gjson.GetBytes(out, shape.results).Array()
		if len(rows) != len(texts) {
			rt.Fatalf("%s: %d results for %d documents: %s", client.Key, len(rows), len(texts), out)
		}
		for _, row := range rows {
			text := row.Get(shape.text)
			if text.Type != gjson.String || text.Str != texts[row.Get("index").Int()] || row.Get(shape.score).Type != gjson.Number {
				rt.Fatalf("%s: result %s, want the text of document %d as a string at %s", client.Key, row.Raw, row.Get("index").Int(), shape.text)
			}
		}
	})
}

func TestDashScopeCompatibleRerankPath(t *testing.T) {
	if got := catalog.MustEndpoint("dashscope.rerank.create~compatible").Path; got != "/compatible-api/v1/reranks" {
		t.Fatalf("path = %q", got)
	}
}
