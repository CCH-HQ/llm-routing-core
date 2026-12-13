// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

var ollamaEmbed = &codec{
	id:             "ollama_embedding",
	operation:      OperationEmbeddingCreate,
	valueTypes:     []canonical.EmbeddingValueType{canonical.EmbeddingValueFloat},
	decodeRequest:  decodeOllamaEmbed,
	encodeRequest:  encodeOllamaEmbed,
	decodeResponse: decodeOllamaEmbedResponse,
	encodeResponse: encodeOllamaEmbedResponse,
}

var ollamaEmbedKnown = keySet("model", "input", "truncate", "dimensions", "keep_alive", "options")

func decodeOllamaEmbed(body []byte, req *canonical.Request) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	inp := root.Get("input")
	if !inp.Exists() || inp.Type == gjson.Null {
		return fmt.Errorf("input is required")
	}
	emb := &canonical.EmbeddingRequest{}
	switch {
	case inp.Type == gjson.String:
		emb.Inputs = append(emb.Inputs, canonical.EmbeddingInput{Parts: []canonical.ContentBlock{textPart(inp.Str)}})
	case inp.IsObject():
		item, err := decodeOllamaEmbedItem(inp, 0)
		if err != nil {
			return err
		}
		emb.Inputs = append(emb.Inputs, item)
	case inp.IsArray():
		arr := inp.Array()
		if len(arr) == 0 {
			return fmt.Errorf("input must not be empty")
		}
		for i, elem := range arr {
			switch {
			case elem.Type == gjson.String:
				emb.Inputs = append(emb.Inputs, canonical.EmbeddingInput{Parts: []canonical.ContentBlock{textPart(elem.Str)}})
			case elem.IsObject():
				item, err := decodeOllamaEmbedItem(elem, i)
				if err != nil {
					return err
				}
				emb.Inputs = append(emb.Inputs, item)
			default:
				return fmt.Errorf("input[%d] must be a string or {text, image, audio} object", i)
			}
		}
	default:
		return fmt.Errorf("input must be a string, object, or array")
	}
	if d := root.Get("dimensions"); d.Type == gjson.Number {
		v := int(d.Int())
		emb.Dimensions = &v
	}
	if tr := root.Get("truncate"); tr.IsBool() {
		if tr.Bool() {
			emb.Truncate = canonical.EmbeddingTruncateEnd
		} else {
			emb.Truncate = canonical.EmbeddingTruncateNone
		}
	}
	extras := canonical.Extras{}
	for _, k := range []string{"keep_alive", "options"} {
		if v := root.Get(k); v.Exists() && v.Type != gjson.Null {
			extras[k] = json.RawMessage(v.Raw)
		}
	}
	if len(extras) > 0 {
		emb.Extras = extras
	}
	req.Embedding = emb
	markPresent(req, body, "embedding.input", "input")
	recordUnknownFields(req, body, "ollama", "embedding", OperationEmbeddingCreate, ollamaEmbedKnown)
	return nil
}

func decodeOllamaEmbedItem(obj gjson.Result, idx int) (canonical.EmbeddingInput, error) {
	if v := obj.Get("video"); v.Exists() && v.Type != gjson.Null {
		return canonical.EmbeddingInput{}, fmt.Errorf("input[%d].video is not supported by Ollama /api/embed", idx)
	}
	var out canonical.EmbeddingInput
	var badKey string
	obj.ForEach(func(k, _ gjson.Result) bool {
		switch k.Str {
		case "text", "image", "audio", "video":
			return true
		default:
			badKey = k.Str
			return false
		}
	})
	if badKey != "" {
		return canonical.EmbeddingInput{}, fmt.Errorf("input[%d] has unknown field %q", idx, badKey)
	}
	if t := obj.Get("text"); t.Type == gjson.String && t.Str != "" {
		out.Parts = append(out.Parts, textPart(t.Str))
	}
	if img := obj.Get("image"); img.Type == gjson.String && img.Str != "" {
		b64 := stripRawBase64(img.Str)
		out.Parts = append(out.Parts, canonical.ContentBlock{
			Type:  canonical.ContentTypeImage,
			Image: &canonical.ImageContent{Data: b64, MediaType: "image/png"},
		})
	}
	if aud := obj.Get("audio"); aud.Type == gjson.String && aud.Str != "" {
		b64 := stripRawBase64(aud.Str)
		out.Parts = append(out.Parts, canonical.ContentBlock{
			Type:     canonical.ContentTypeDocument,
			Document: &canonical.DocumentContent{Data: b64, MediaType: "audio/wav"},
		})
	}
	if len(out.Parts) == 0 {
		return canonical.EmbeddingInput{}, fmt.Errorf("input[%d] must contain at least one of text, image, or audio", idx)
	}
	return out, nil
}

func stripRawBase64(s string) string {
	if _, payload, ok := splitDataURI(s); ok {
		return payload
	}
	return s
}

func encodeOllamaEmbed(req *canonical.Request) ([]byte, error) {
	emb := req.Embedding
	items := make([]any, 0, len(emb.Inputs))
	allStrings := true
	for _, inp := range emb.Inputs {
		if len(inp.TokenIDs) > 0 {
			return nil, unprocessable("Ollama /api/embed does not accept token id input")
		}
		if len(inp.Parts) == 1 && inp.Parts[0].Type == canonical.ContentTypeText {
			items = append(items, inp.Parts[0].Text)
			continue
		}
		allStrings = false
		obj := map[string]any{}
		var texts []string
		for _, p := range inp.Parts {
			switch p.Type {
			case canonical.ContentTypeText:
				texts = append(texts, p.Text)
			case canonical.ContentTypeImage:
				if p.Image == nil || p.Image.Data == "" {
					return nil, unprocessable("Ollama /api/embed requires base64 image data, not a remote URL")
				}
				if _, exists := obj["image"]; exists {
					return nil, unprocessable("Ollama /api/embed accepts at most one image per input item")
				}
				obj["image"] = stripRawBase64(p.Image.Data)
			case canonical.ContentTypeDocument:
				if p.Document == nil || !strings.HasPrefix(p.Document.MediaType, "audio/") {
					return nil, unprocessable("Ollama /api/embed accepts text, image, and audio only")
				}
				if p.Document.Data == "" {
					return nil, unprocessable("Ollama /api/embed requires base64 audio data, not a remote URL")
				}
				obj["audio"] = stripRawBase64(p.Document.Data)
			default:
				return nil, unsupportedContent("Ollama /api/embed", p.Type)
			}
		}
		if len(texts) > 0 {
			obj["text"] = strings.Join(texts, "\n")
		}
		items = append(items, obj)
	}
	out := map[string]any{"model": req.Model}
	if len(items) == 1 && allStrings {
		out["input"] = items[0]
	} else {
		out["input"] = items
	}
	if emb.Dimensions != nil {
		out["dimensions"] = *emb.Dimensions
	}
	switch emb.Truncate {
	case canonical.EmbeddingTruncateNone:
		out["truncate"] = false
	case canonical.EmbeddingTruncateStart, canonical.EmbeddingTruncateEnd:
		out["truncate"] = true
	}
	if emb.InputType != "" {
		auditLossyField(req, "$.input_type", "Ollama /api/embed has no input_type field")
	}
	if emb.User != "" {
		auditLossyField(req, "$.user", "Ollama /api/embed has no user field")
	}
	if err := encodeExtras(req, out, "ollama", keySet("keep_alive", "options")); err != nil {
		return nil, err
	}
	return marshal(out)
}

func decodeOllamaEmbedResponse(body []byte, full bool) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	if errMsg := root.Get("error"); errMsg.Type == gjson.String && errMsg.Str != "" {
		return nil, fmt.Errorf("ollama embed error: %s", errMsg.Str)
	}
	resp := &canonical.Response{Model: root.Get("model").Str}
	if !full {
		return resp, nil
	}
	rows := root.Get("embeddings")
	if !rows.IsArray() {
		return nil, fmt.Errorf("ollama embed response missing embeddings array")
	}
	vectors := make([]canonical.EmbeddingVector, 0, len(rows.Array()))
	for i, row := range rows.Array() {
		vals, err := floatArray(row)
		if err != nil {
			return nil, fmt.Errorf("embeddings[%d]: %w", i, err)
		}
		vectors = append(vectors, canonical.EmbeddingVector{Index: i, Float: vals})
	}
	resp.Embedding = &canonical.EmbeddingResult{Vectors: vectors}
	return resp, nil
}

func encodeOllamaEmbedResponse(resp *canonical.Response) ([]byte, error) {
	rows := make([][]float32, 0, len(resp.Embedding.Vectors))
	for _, v := range resp.Embedding.Vectors {
		if v.Float == nil {
			return nil, fmt.Errorf("vector %d has no float values for Ollama /api/embed", v.Index)
		}
		rows = append(rows, v.Float)
	}
	out := map[string]any{
		"model":      resp.Model,
		"embeddings": rows,
	}
	if resp.Usage.InputTokens > 0 {
		out["prompt_eval_count"] = resp.Usage.InputTokens
	}
	return marshal(out)
}
