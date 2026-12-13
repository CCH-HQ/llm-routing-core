// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"encoding/base64"
	"strings"

	"github.com/tidwall/gjson"
)

// VectorStats handles vector stats.
func (e *Endpoint) VectorStats(body []byte) (count, dims int) {
	if e.c.operation != OperationEmbeddingCreate || !gjson.ValidBytes(body) {
		return 0, 0
	}
	root := gjson.ParseBytes(body)
	switch e.c.id {
	case "google_embedding", "google_batch_embedding":
		if single := root.Get("embedding.values"); single.IsArray() {
			return 1, len(single.Array())
		}
		return arrayStats(root.Get("embeddings"), "values")
	case "vertex_predict_embedding":
		return vertexStats(root.Get("predictions"))
	case "cohere_embed":
		return cohereStats(root.Get("embeddings"))
	case "dashscope_embedding", "dashscope_multimodal_embedding":
		return arrayStats(root.Get("output.embeddings"), "embedding")
	case "ark_multimodal_embedding":
		if data := root.Get("data"); data.IsObject() {
			return 1, vectorLength(data.Get("embedding"))
		}
		return arrayStats(root.Get("data"), "embedding")
	case "voyage_contextualized_embedding":
		for _, doc := range root.Get("data").Array() {
			n, d := arrayStats(doc.Get("data"), "embedding")
			if count == 0 {
				dims = d
			}
			count += n
		}
		return count, dims
	}

	data := root.Get("data")
	if first := data.Get("0.embeddings"); first.IsArray() {
		return len(data.Array()), len(first.Get("0").Array())
	}
	return arrayStats(data, "embedding")
}

func arrayStats(items gjson.Result, key string) (int, int) {
	list := items.Array()
	if len(list) == 0 {
		return 0, 0
	}
	return len(list), vectorLength(list[0].Get(key))
}

func vectorLength(v gjson.Result) int {
	switch {
	case v.IsArray():
		return len(v.Array())
	case v.Type == gjson.String:
		return (base64.StdEncoding.DecodedLen(len(v.Str)) - strings.Count(v.Str, "=")) / 4
	case v.IsObject():
		n := 0
		v.ForEach(func(_, value gjson.Result) bool {
			n = vectorLength(value)
			return false
		})
		return n
	}
	return 0
}

func cohereStats(embeddings gjson.Result) (int, int) {
	if embeddings.IsArray() {
		list := embeddings.Array()
		if len(list) == 0 {
			return 0, 0
		}
		return len(list), len(list[0].Array())
	}
	count, dims := 0, 0
	embeddings.ForEach(func(_, value gjson.Result) bool {
		list := value.Array()
		count = len(list)
		if count > 0 {
			dims = len(list[0].Array())
		}
		return false
	})
	return count, dims
}

func vertexStats(predictions gjson.Result) (count, dims int) {
	note := func(v gjson.Result) {
		if !v.IsArray() {
			return
		}
		if count == 0 {
			dims = len(v.Array())
		}
		count++
	}
	for _, p := range predictions.Array() {
		note(p.Get("embeddings.values"))
		note(p.Get("textEmbedding"))
		note(p.Get("imageEmbedding"))
		for _, video := range p.Get("videoEmbeddings").Array() {
			note(video.Get("embedding"))
		}
	}
	return count, dims
}
