// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"encoding/json"
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

var arkMultimodalEmbedding = &codec{
	id:             "ark_multimodal_embedding",
	operation:      OperationEmbeddingCreate,
	maxInputs:      1,
	multiVectors:   true,
	sparseVectors:  true,
	decodeRequest:  decodeArkMultimodal,
	encodeRequest:  encodeArkMultimodal,
	decodeResponse: decodeArkMultimodalResponse,
	encodeResponse: encodeArkMultimodalResponse,
}

var arkMultimodalKnown = keySet("model", "input", "dimensions", "encoding_format", "instructions", "sparse_embedding", "multi_embedding")

var arkMultimodalExtras = []string{"instructions", "sparse_embedding", "multi_embedding"}

const arkVideoOptionsKey = "video_url"

var arkVideoOptions = []string{"fps", "max_frame_tokens", "max_video_tokens", "min_frame_tokens", "min_frames"}

var arkMultimodalDimensions = []int{1024, 2048}

func decodeArkMultimodal(body []byte, req *canonical.Request) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	items := root.Get("input")
	if !items.IsArray() || len(items.Array()) == 0 {
		return fmt.Errorf("input must be a non-empty array")
	}
	var input canonical.EmbeddingInput
	videoOptions := make([]map[string]json.RawMessage, len(items.Array()))
	hasVideoOptions := false
	for i, item := range items.Array() {
		switch item.Get("type").Str {
		case "text":
			input.Parts = append(input.Parts, textPart(item.Get("text").Str))
		case "image_url":
			input.Parts = append(input.Parts, imagePart(item.Get("image_url.url").Str))
		case "video_url":
			input.Parts = append(input.Parts, mediaPart(item.Get("video_url.url").Str, "video/mp4"))
			for _, key := range arkVideoOptions {
				if value := item.Get("video_url." + key); value.Exists() {
					if videoOptions[i] == nil {
						videoOptions[i] = map[string]json.RawMessage{}
					}
					videoOptions[i][key] = json.RawMessage(value.Raw)
					hasVideoOptions = true
				}
			}
		default:
			return fmt.Errorf("input[%d] has an unsupported type %q", i, item.Get("type").Str)
		}
	}
	emb := &canonical.EmbeddingRequest{Inputs: []canonical.EmbeddingInput{input}}
	if dims := root.Get("dimensions"); dims.Type == gjson.Number {
		n := int(dims.Int())
		emb.Dimensions = &n
	}
	if root.Get("encoding_format").Str == "base64" {
		emb.WireEncoding = canonical.EmbeddingWireBase64
	}
	extras := canonical.Extras{}
	for _, key := range arkMultimodalExtras {
		if value := root.Get(key); value.Exists() {
			extras[key] = []byte(value.Raw)
		}
	}
	if hasVideoOptions {
		raw, err := marshal(videoOptions)
		if err != nil {
			return err
		}
		extras[arkVideoOptionsKey] = raw
	}
	if len(extras) > 0 {
		emb.Extras = extras
	}
	req.Embedding = emb
	markPresent(req, body, "embedding.input", "input")
	recordUnknownFields(req, body, "ark", "embedding", OperationEmbeddingCreate, arkMultimodalKnown)
	return nil
}

func encodeArkMultimodal(req *canonical.Request) ([]byte, error) {
	emb := req.Embedding
	if len(emb.Inputs) != 1 {
		return nil, fmt.Errorf("the multimodal embedding endpoint fuses one input per call; the request has %d", len(emb.Inputs))
	}
	if len(emb.Inputs[0].TokenIDs) > 0 {
		return nil, unprocessable("Ark embeddings do not accept token id input")
	}
	parts := emb.Inputs[0].Parts
	videoOptions := gjson.ParseBytes(emb.Extras[arkVideoOptionsKey]).Array()
	items := make([]map[string]any, 0, len(parts))
	textOnly := true
	for i, part := range parts {
		switch part.Type {
		case canonical.ContentTypeText:
			items = append(items, map[string]any{"type": "text", "text": part.Text})
		case canonical.ContentTypeImage:
			textOnly = false
			items = append(items, map[string]any{"type": "image_url", "image_url": map[string]any{"url": imageRef(part.Image)}})
		case canonical.ContentTypeDocument:
			if mediaKind(part.Document) != "video" {
				return nil, unprocessable("Ark multimodal embeddings accept text, image and video input; the request has a " + part.Document.MediaType + " part")
			}
			textOnly = false
			video := map[string]any{"url": documentRef(part.Document)}
			if i < len(videoOptions) {
				videoOptions[i].ForEach(func(key, value gjson.Result) bool {
					video[key.Str] = json.RawMessage(value.Raw)
					return true
				})
			}
			items = append(items, map[string]any{"type": "video_url", "video_url": video})
		default:
			return nil, unsupportedContent("Ark multimodal embeddings", part.Type)
		}
	}
	out := map[string]any{"model": req.Model, "input": items}
	if emb.Dimensions != nil {

		dims := nearestOf(*emb.Dimensions, arkMultimodalDimensions)
		out["dimensions"] = dims
		if dims != *emb.Dimensions {
			auditTransformedField(req, "$.dimensions", fmt.Sprintf("Ark multimodal embeddings return 1024 or 2048 dimensions; %d becomes %d", *emb.Dimensions, dims))
		}
	}
	if emb.InputType != "" {
		auditLossyField(req, "$.input_type", "Ark has no input type field")
	}
	if emb.Truncate != "" {
		auditLossyField(req, "$.truncate", "Ark has no truncation field")
	}
	if emb.User != "" {
		auditLossyField(req, "$.user", "Ark multimodal embeddings have no end-user field")
	}

	known := keySet(arkMultimodalExtras...)
	for _, key := range []string{"sparse_embedding", "multi_embedding"} {
		raw, ok := emb.Extras[key]
		if !ok {
			continue
		}
		switch kind := gjson.ParseBytes(raw).Get("type").Str; {
		case kind == "":
			delete(known, key)
		case key == "sparse_embedding" && kind == "enabled" && !textOnly:
			return nil, unprocessable("Ark returns sparse embeddings only for text input; the request has an image or video part")
		}
	}
	known[arkVideoOptionsKey] = true
	if err := encodeExtras(req, out, "ark", known); err != nil {
		return nil, err
	}
	delete(out, arkVideoOptionsKey)
	return marshal(out)
}

func nearestOf(n int, allowed []int) int {
	best := allowed[0]
	for _, v := range allowed[1:] {
		if abs(v-n) < abs(best-n) {
			best = v
		}
	}
	return best
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func decodeArkMultimodalResponse(body []byte, full bool) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	resp := &canonical.Response{ID: root.Get("id").Str, ProviderResponseID: root.Get("id").Str, Model: root.Get("model").Str}
	if created := root.Get("created"); created.Type == gjson.Number {
		resp.Resource.Timestamp = created.Raw
	}
	if !full {
		return resp, nil
	}
	data := root.Get("data")
	vector := canonical.EmbeddingVector{Index: 0}
	var err error
	if vector.Float, err = decodeVector(data.Get("embedding")); err != nil {
		return nil, fmt.Errorf("data.embedding: %w", err)
	}

	switch multi := data.Get("multi_embedding"); {
	case multi.IsArray():
		vector.Multi = [][]float32{}
		for i, row := range multi.Array() {
			values, err := floatArray(row)
			if err != nil {
				return nil, fmt.Errorf("data.multi_embedding[%d]: %w", i, err)
			}
			vector.Multi = append(vector.Multi, values)
		}
	case multi.Type == gjson.String:
		return nil, fmt.Errorf("data.multi_embedding is compressed; a compressed multi-vector response is forwarded only to an Ark client")
	}

	if sparse := data.Get("sparse_embedding"); sparse.IsArray() {
		vector.Sparse = &canonical.SparseEmbedding{}
		for i, entry := range sparse.Array() {
			value := float32(entry.Get("value").Float())
			if !finiteFloat32(value) {
				return nil, fmt.Errorf("data.sparse_embedding[%d].value (%s) is not a finite float32 value", i, entry.Get("value").Raw)
			}
			vector.Sparse.Indices = append(vector.Sparse.Indices, int(entry.Get("index").Int()))
			vector.Sparse.Values = append(vector.Sparse.Values, value)
		}
	}
	resp.Embedding = &canonical.EmbeddingResult{Vectors: []canonical.EmbeddingVector{vector}}
	return resp, nil
}

func encodeArkMultimodalResponse(resp *canonical.Response) ([]byte, error) {
	vectors := resp.Embedding.Vectors
	if len(vectors) != 1 {
		return nil, fmt.Errorf("the multimodal embedding endpoint returns exactly one vector; the response has %d", len(vectors))
	}
	usage := map[string]any{"prompt_tokens": resp.Usage.InputTokens, "total_tokens": resp.Usage.InputTokens}
	if resp.Usage.ImageInputTokens > 0 {
		usage["prompt_tokens_details"] = map[string]any{
			"text_tokens":  resp.Usage.InputTokens - resp.Usage.ImageInputTokens,
			"image_tokens": resp.Usage.ImageInputTokens,
		}
	}
	data := map[string]any{"object": "embedding", "embedding": floatsOrBase64(vectors[0], resp.Embedding.WireEncoding)}
	if multi := vectors[0].Multi; multi != nil {
		data["multi_embedding"] = multi
	}
	if sparse := vectors[0].Sparse; sparse != nil {
		if len(sparse.Indices) != len(sparse.Values) {
			return nil, fmt.Errorf("the sparse vector has no dimension indices; Ark cannot carry it")
		}
		entries := make([]map[string]any, len(sparse.Indices))
		for i := range sparse.Indices {
			entries[i] = map[string]any{"index": sparse.Indices[i], "value": sparse.Values[i]}
		}
		data["sparse_embedding"] = entries
	}
	return marshal(map[string]any{
		"id":      embeddingResponseID(resp),
		"created": embeddingCreated(resp),
		"object":  "list",
		"data":    data,
		"model":   resp.Model,
		"usage":   usage,
	})
}
