// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"strings"

	"github.com/tidwall/gjson"
)

var (
	embeddingContentKeys = []string{"texts", "images", "inputs"}
	rerankContentKeys    = []string{"query", "documents", "texts"}
)

const maxRerankDocumentBlocks = 20

func embeddingRequest(root gjson.Result, base string) []Block {
	var out []Block
	input := root.Get("input")
	switch {
	case input.Type == gjson.String:
		out = append(out, Block{Type: BlockUserInput, Role: "user", Text: input.Str, Path: at(base, "input")})
	case input.IsArray() && allNumbers(input):

		out = append(out, Block{Type: BlockUnknown, Role: "user", Meta: map[string]any{"tokens": len(input.Array())}, Path: at(base, "input")})
	case input.IsArray():
		each(input, func(i int, item gjson.Result) {
			out = append(out, embeddingItem(item, at(base, "input", i))...)
		})
	case input.IsObject():

		each(input.Get("texts"), func(i int, item gjson.Result) {
			out = append(out, embeddingItem(item, at(base, "input", "texts", i))...)
		})
		each(input.Get("contents"), func(i int, item gjson.Result) {
			out = append(out, embeddingItem(item, at(base, "input", "contents", i))...)
		})
	}
	each(root.Get("texts"), func(i int, item gjson.Result) {
		out = append(out, embeddingItem(item, at(base, "texts", i))...)
	})
	each(root.Get("images"), func(i int, item gjson.Result) {
		out = append(out, imageRefBlock(item.String(), at(base, "images", i)))
	})
	each(root.Get("inputs"), func(i int, item gjson.Result) {
		out = append(out, embeddingItem(item, at(base, "inputs", i))...)
	})
	each(root.Get("content.parts"), func(i int, part gjson.Result) {
		out = append(out, geminiPart(part, "user", at(base, "content", "parts", i))...)
	})
	each(root.Get("requests"), func(i int, req gjson.Result) {
		each(req.Get("content.parts"), func(j int, part gjson.Result) {
			out = append(out, geminiPart(part, "user", at(base, "requests", i, "content", "parts", j))...)
		})
	})
	if params := root.Get("parameters"); params.IsObject() && !root.Get("instances").Exists() {
		out = append(out, Block{Type: BlockParameters, Output: raw(params), Path: at(base, "parameters")})
	}
	return out
}

func embeddingItem(item gjson.Result, path string) []Block {
	switch {
	case item.Type == gjson.String:
		return []Block{{Type: BlockUserInput, Role: "user", Text: item.Str, Path: path}}
	case item.IsArray() && allNumbers(item):
		return []Block{{Type: BlockUnknown, Role: "user", Meta: map[string]any{"tokens": len(item.Array())}, Path: path}}
	case item.IsArray():
		var out []Block
		each(item, func(i int, sub gjson.Result) {
			out = append(out, embeddingItem(sub, at(path, i))...)
		})
		return out
	case item.Get("content").IsArray():
		var out []Block
		each(item.Get("content"), func(i int, part gjson.Result) {
			out = append(out, embeddingItem(part, at(path, "content", i))...)
		})
		return out
	}
	switch item.Get("type").String() {
	case "text":
		return []Block{{Type: BlockUserInput, Role: "user", Text: item.Get("text").String(), Path: path}}
	case "image_url":
		url := item.Get("image_url.url")
		if !url.Exists() {
			url = item.Get("image_url")
		}
		return []Block{imageRefBlock(url.String(), path)}
	case "image_base64":
		return []Block{imageRefBlock(item.Get("image_base64").String(), path)}
	case "video_url":
		url := item.Get("video_url.url")
		if !url.Exists() {
			url = item.Get("video_url")
		}
		return []Block{{Type: BlockVideo, Role: "user", Meta: mediaMeta(url.String(), 0), Path: path}}
	}
	switch {
	case item.Get("text").Exists():
		return []Block{{Type: BlockUserInput, Role: "user", Text: item.Get("text").String(), Path: path}}
	case item.Get("image").Exists():
		return []Block{imageRefBlock(item.Get("image").String(), path)}
	case item.Get("video").Exists():
		return []Block{{Type: BlockVideo, Role: "user", Meta: mediaMeta(item.Get("video").String(), 0), Path: path}}
	case item.Get("multi_images").IsArray():
		var out []Block
		each(item.Get("multi_images"), func(i int, img gjson.Result) {
			out = append(out, imageRefBlock(img.String(), at(path, "multi_images", i)))
		})
		return out
	}
	return []Block{{Type: BlockUnknown, Role: "user", Output: previewRaw(item), Path: path}}
}

func imageRefBlock(ref, path string) Block {
	mt, _, _ := dataURLMedia(ref)
	if mt == "" && !strings.Contains(ref, "://") {
		return Block{Type: BlockImage, Role: "user", Meta: mediaMeta("", len(ref)), Path: path}
	}
	return Block{Type: BlockImage, Role: "user", MediaType: mt, Meta: mediaMeta(ref, 0), Path: path}
}

func allNumbers(arr gjson.Result) bool {
	items := arr.Array()
	if len(items) == 0 {
		return false
	}
	for _, item := range items {
		if item.Type != gjson.Number {
			return false
		}
	}
	return true
}

func embeddingResponse(root gjson.Result) ([]Block, *Usage) {
	var out []Block
	data := root.Get("data")
	if data.IsObject() {

		out = append(out, embeddingBlock(data.Get("embedding"), "response.data"))
	}
	each(data, func(i int, item gjson.Result) {
		path := at("response", "data", i)
		switch {
		case item.Get("data").IsArray():

			each(item.Get("data"), func(j int, chunk gjson.Result) {
				out = append(out, embeddingBlock(chunk.Get("embedding"), at(path, "data", j)))
			})
		case item.Get("embeddings").IsArray():

			block := embeddingBlock(item.Get("embeddings.0"), path)
			block.Meta["vectors"] = len(item.Get("embeddings").Array())
			out = append(out, block)
		default:
			out = append(out, embeddingBlock(item.Get("embedding"), path))
		}
	})
	if e := root.Get("embedding"); e.Exists() {
		out = append(out, embeddingBlock(e.Get("values"), "response.embedding"))
	}
	embeddings := root.Get("embeddings")
	each(embeddings, func(i int, e gjson.Result) {
		if e.IsArray() {

			out = append(out, embeddingBlock(e, at("response", "embeddings", i)))
			return
		}
		out = append(out, embeddingBlock(e.Get("values"), at("response", "embeddings", i)))
	})
	if embeddings.IsObject() {

		embeddings.ForEach(func(key, vectors gjson.Result) bool {
			each(vectors, func(i int, vec gjson.Result) {
				block := embeddingBlock(vec, at("response", "embeddings", key.String(), i))
				block.Meta["valueType"] = key.String()
				out = append(out, block)
			})
			return true
		})
	}
	each(root.Get("predictions"), func(i int, p gjson.Result) {
		path := at("response", "predictions", i)
		for _, key := range []string{"embeddings.values", "textEmbedding", "imageEmbedding"} {
			if vec := p.Get(key); vec.Exists() {
				out = append(out, embeddingBlock(vec, at(path, key)))
			}
		}
		each(p.Get("videoEmbeddings"), func(j int, seg gjson.Result) {
			block := embeddingBlock(seg.Get("embedding"), at(path, "videoEmbeddings", j))
			block.Meta["startOffsetSec"] = seg.Get("startOffsetSec").Value()
			block.Meta["endOffsetSec"] = seg.Get("endOffsetSec").Value()
			out = append(out, block)
		})
	})
	each(root.Get("output.embeddings"), func(i int, item gjson.Result) {
		block := embeddingBlock(item.Get("embedding"), at("response", "output", "embeddings", i))
		if sparse := item.Get("sparse_embedding"); sparse.IsArray() {
			block.Meta["sparseEntries"] = len(sparse.Array())
		}
		out = append(out, block)
	})
	return out, embeddingUsage(root)
}

func embeddingUsage(root gjson.Result) *Usage {
	if u := root.Get("usage"); u.Exists() {
		n := firstInt(u, "prompt_tokens", "text_tokens", "input_tokens", "total_tokens")
		if u.Get("input_tokens").Exists() && !u.Get("prompt_tokens").Exists() {
			n += u.Get("image_tokens").Int()
		}
		return &Usage{InputTokens: n, TotalTokens: n}
	}
	if u := root.Get("usageMetadata"); u.Exists() {
		n := u.Get("promptTokenCount").Int()
		return &Usage{InputTokens: n, TotalTokens: n}
	}
	if u := root.Get("meta.billed_units"); u.Exists() {
		n := u.Get("input_tokens").Int() + u.Get("image_tokens").Int()
		return &Usage{InputTokens: n, TotalTokens: n}
	}
	return nil
}

func firstInt(obj gjson.Result, keys ...string) int64 {
	for _, key := range keys {
		if v := obj.Get(key); v.Exists() {
			return v.Int()
		}
	}
	return 0
}

func rerankRequest(root gjson.Result, base string) []Block {
	var out []Block
	query, queryPath := root.Get("query"), at(base, "query")
	docs, docsPath := root.Get("documents"), at(base, "documents")
	if !docs.Exists() {
		docs, docsPath = root.Get("texts"), at(base, "texts")
	}
	if !query.Exists() {

		query, queryPath = root.Get("input.query"), at(base, "input", "query")
		docs, docsPath = root.Get("input.documents"), at(base, "input", "documents")
	}
	if query.Exists() {
		for _, block := range embeddingItem(query, queryPath) {
			block.Meta = withMeta(block.Meta, "field", "query")
			out = append(out, block)
		}
	}
	each(docs, func(i int, doc gjson.Result) {
		if i >= maxRerankDocumentBlocks {
			return
		}
		for _, block := range embeddingItem(doc, at(docsPath, i)) {
			block.Text = preview(block.Text, 256)
			block.Meta = withMeta(block.Meta, "document", i)
			out = append(out, block)
		}
	})
	if docs.IsArray() {
		out = append(out, Block{Type: BlockParameters, Meta: map[string]any{"documents": len(docs.Array())}, Path: docsPath})
	}
	if params := root.Get("parameters"); params.IsObject() {
		out = append(out, Block{Type: BlockParameters, Output: raw(params), Path: at(base, "parameters")})
	}
	return out
}

func withMeta(meta map[string]any, key string, value any) map[string]any {
	if meta == nil {
		meta = map[string]any{}
	}
	meta[key] = value
	return meta
}

func rerankResponse(root gjson.Result) ([]Block, *Usage) {
	results, path := root.Get("results"), "response.results"
	switch {
	case root.IsArray():
		results, path = root, "response"
	case !results.Exists() && root.Get("data").IsArray():
		results, path = root.Get("data"), "response.data"
	case !results.Exists():
		results, path = root.Get("output.results"), "response.output.results"
	}
	var out []Block
	each(results, func(i int, hit gjson.Result) {
		score := hit.Get("relevance_score")
		if !score.Exists() {
			score = hit.Get("score")
		}
		block := Block{Type: BlockRerankResult, Role: "assistant", Meta: map[string]any{"index": hit.Get("index").Int(), "score": score.Float()}, Path: at(path, i)}
		doc := hit.Get("document")
		switch {
		case doc.Type == gjson.String:
			block.Text = preview(doc.Str, 256)
		case doc.Get("text").Exists():
			block.Text = preview(doc.Get("text").String(), 256)
		case hit.Get("text").Exists():
			block.Text = preview(hit.Get("text").String(), 256)
		}
		out = append(out, block)
	})
	if units := root.Get("meta.billed_units.search_units"); units.Exists() {
		out = append(out, Block{Type: BlockParameters, Meta: map[string]any{"searchUnits": units.Int()}, Path: "response.meta.billed_units"})
	}
	var usage *Usage
	switch {
	case root.Get("meta.tokens.input_tokens").Exists():
		n := root.Get("meta.tokens.input_tokens").Int()
		usage = &Usage{InputTokens: n, TotalTokens: n}
	case root.Get("usage.total_tokens").Exists():
		n := root.Get("usage.total_tokens").Int()
		usage = &Usage{InputTokens: n, TotalTokens: n}
	}
	return out, usage
}
