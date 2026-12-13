// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"fmt"

	"github.com/tidwall/gjson"
)

// DecodeMistralPart reads a single media input, which produces one vector.
func DecodeMistralPart(item gjson.Result) (Part, error) {
	kind := item.Get("type").Str
	image, audio := item.Get("image_url"), item.Get("input_audio")
	switch {
	case (kind == "image_url" || kind == "") && image.Exists() && !audio.Exists():
		ref := image
		if image.IsObject() {
			ref = image.Get("url")
		}
		if ref.Type != gjson.String || ref.Str == "" {
			return Part{}, fmt.Errorf("image_url requires a URL string")
		}
		part := imagePart(ref.Str)
		if detail := image.Get("detail"); detail.Exists() && detail.Type != gjson.Null {
			switch detail.Str {
			case "auto", "high", "low":
				part.Detail = detail.Str
			default:
				return Part{}, fmt.Errorf("unknown image_url.detail %q", detail.String())
			}
		}
		return part, nil
	case (kind == "input_audio" || kind == "") && audio.Type == gjson.String && audio.Str != "" && !image.Exists():
		return jinaMediaPart(audio.Str, "audio/*"), nil
	default:
		return Part{}, fmt.Errorf("expected an image_url or input_audio embedding input")
	}
}

// EncodeMistralPart writes one media input in the Mistral embedding dialect.
func EncodeMistralPart(part Part) (any, error) {
	switch part.Type {
	case PartImage:
		ref := imageRef(part)
		if part.Detail != "" {
			return map[string]any{"type": "image_url", "image_url": map[string]string{"url": ref, "detail": part.Detail}}, nil
		}
		return map[string]string{"type": "image_url", "image_url": ref}, nil
	case PartDocument:
		if mediaKind(part) == "audio" {
			ref := documentRef(part)
			if part.MediaType == "audio/*" && part.Data != "" {
				ref = part.Data
			}
			return map[string]string{"type": "input_audio", "input_audio": ref}, nil
		}
	}
	return nil, unsupportedContent("mistral embeddings", part.Type)
}
