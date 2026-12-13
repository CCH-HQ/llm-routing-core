// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
)

var ollamaEmbed = &codec{
	id:              "ollama_embedding",
	operation:       OperationEmbeddingCreate,
	valueTypes:      []ValueType{ValueFloat},
	decodeEmbedding: decodeOllamaEmbed,
	encodeEmbedding: encodeOllamaEmbed,
	decodeResponse:  decodeOllamaEmbedResponse,
	encodeResponse:  encodeOllamaEmbedResponse,
}

var ollamaEmbedKnown = keySet("model", "input", "truncate", "dimensions", "keep_alive", "options")

func decodeOllamaEmbed(body []byte, emb *EmbeddingRequest, audit *DecodeAudit) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	inp := root.Get("input")
	if !inp.Exists() || inp.Type == gjson.Null {
		return fmt.Errorf("input is required")
	}
	switch {
	case inp.Type == gjson.String:
		emb.Inputs = append(emb.Inputs, EmbeddingInput{Parts: []Part{TextPart(inp.Str)}})
	case inp.IsObject():
		item, err := decodeOllamaItem(inp, 0)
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
				emb.Inputs = append(emb.Inputs, EmbeddingInput{Parts: []Part{TextPart(elem.Str)}})
			case elem.IsObject():
				item, err := decodeOllamaItem(elem, i)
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
			emb.Truncate = TruncateEnd
		} else {
			emb.Truncate = TruncateNone
		}
	}
	extras := Extras{}
	for _, k := range []string{"keep_alive", "options"} {
		if v := root.Get(k); v.Exists() && v.Type != gjson.Null {
			extras[k] = json.RawMessage(v.Raw)
		}
	}
	if len(extras) > 0 {
		emb.Extras = extras
	}
	audit.markPresent(body, "embedding.input", "input")
	audit.recordUnknownFields(body, ollamaEmbedKnown)
	return nil
}

func decodeOllamaItem(obj gjson.Result, idx int) (EmbeddingInput, error) {
	if v := obj.Get("video"); v.Exists() && v.Type != gjson.Null {
		return EmbeddingInput{}, fmt.Errorf("input[%d].video is not supported by Ollama /api/embed", idx)
	}
	var out EmbeddingInput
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
		return EmbeddingInput{}, fmt.Errorf("input[%d] has unknown field %q", idx, badKey)
	}
	if t := obj.Get("text"); t.Type == gjson.String && t.Str != "" {
		out.Parts = append(out.Parts, TextPart(t.Str))
	}
	if img := obj.Get("image"); img.Type == gjson.String && img.Str != "" {
		out.Parts = append(out.Parts, Part{Type: PartImage, Data: stripOllamaDataURI(img.Str), MediaType: "image/png"})
	}
	if aud := obj.Get("audio"); aud.Type == gjson.String && aud.Str != "" {
		out.Parts = append(out.Parts, Part{Type: PartDocument, Data: stripOllamaDataURI(aud.Str), MediaType: "audio/wav"})
	}
	if len(out.Parts) == 0 {
		return EmbeddingInput{}, fmt.Errorf("input[%d] must contain at least one of text, image, or audio", idx)
	}
	return out, nil
}

func stripOllamaDataURI(s string) string {
	if _, payload, ok := splitDataURI(s); ok {
		return payload
	}
	return s
}

func encodeOllamaEmbed(emb *EmbeddingRequest, audit Auditor) ([]byte, error) {
	items := make([]any, 0, len(emb.Inputs))
	allStrings := true
	for _, inp := range emb.Inputs {
		if len(inp.TokenIDs) > 0 {
			return nil, unprocessable("Ollama /api/embed does not accept token id input")
		}
		if len(inp.Parts) == 1 && inp.Parts[0].Type == PartText {
			items = append(items, inp.Parts[0].Text)
			continue
		}
		allStrings = false
		obj := map[string]any{}
		var texts []string
		for _, p := range inp.Parts {
			switch p.Type {
			case PartText:
				texts = append(texts, p.Text)
			case PartImage:
				if p.Data == "" {
					return nil, unprocessable("Ollama /api/embed requires base64 image data, not a remote URL")
				}
				if _, exists := obj["image"]; exists {
					return nil, unprocessable("Ollama /api/embed accepts at most one image per input item")
				}
				obj["image"] = stripOllamaDataURI(p.Data)
			case PartDocument:
				if !strings.HasPrefix(p.MediaType, "audio/") {
					return nil, unprocessable("Ollama /api/embed accepts text, image, and audio only")
				}
				if p.Data == "" {
					return nil, unprocessable("Ollama /api/embed requires base64 audio data, not a remote URL")
				}
				obj["audio"] = stripOllamaDataURI(p.Data)
			default:
				return nil, unsupportedContent("Ollama /api/embed", p.Type)
			}
		}
		if len(texts) > 0 {
			obj["text"] = strings.Join(texts, "\n")
		}
		items = append(items, obj)
	}
	out := map[string]any{"model": emb.Model}
	if len(items) == 1 && allStrings {
		out["input"] = items[0]
	} else {
		out["input"] = items
	}
	if emb.Dimensions != nil {
		out["dimensions"] = *emb.Dimensions
	}
	switch emb.Truncate {
	case TruncateNone:
		out["truncate"] = false
	case TruncateStart, TruncateEnd:
		out["truncate"] = true
	}
	if emb.InputType != "" {
		audit.AuditLossy("$.input_type", "Ollama /api/embed has no input_type field")
	}
	if emb.User != "" {
		audit.AuditLossy("$.user", "Ollama /api/embed has no user field")
	}
	if err := encodeExtras(emb.Extras, out, "ollama", keySet("keep_alive", "options"), audit); err != nil {
		return nil, err
	}
	return marshal(out)
}

func decodeOllamaEmbedResponse(body []byte, full bool) (*Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	if errMsg := root.Get("error"); errMsg.Type == gjson.String && errMsg.Str != "" {
		return nil, fmt.Errorf("ollama embed error: %s", errMsg.Str)
	}
	resp := &Response{Model: root.Get("model").Str}
	if !full {
		return resp, nil
	}
	rows := root.Get("embeddings")
	if !rows.IsArray() {
		return nil, fmt.Errorf("ollama embed response missing embeddings array")
	}
	vectors := make([]EmbeddingVector, 0, len(rows.Array()))
	for i, row := range rows.Array() {
		vals, err := floatArray(row)
		if err != nil {
			return nil, fmt.Errorf("embeddings[%d]: %w", i, err)
		}
		vectors = append(vectors, EmbeddingVector{Index: i, Float: vals})
	}
	resp.Embedding = &EmbeddingResult{Vectors: vectors}
	return resp, nil
}

func encodeOllamaEmbedResponse(resp *Response) ([]byte, error) {
	rows := make([][]float32, 0, len(resp.Embedding.Vectors))
	for _, v := range resp.Embedding.Vectors {
		if len(v.Float) == 0 {
			return nil, fmt.Errorf("vector %d has no float values for Ollama /api/embed", v.Index)
		}
		f32 := make([]float32, len(v.Float))
		for i, f := range v.Float {
			f32[i] = float32(f)
		}
		rows = append(rows, f32)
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
