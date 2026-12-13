// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func recordUnknownFields(req *canonical.Request, body []byte, format, endpointType, operation string, known map[string]bool) {
	gjson.ParseBytes(body).ForEach(func(key, value gjson.Result) bool {
		name := key.String()
		if known[name] {
			return true
		}
		req.UnknownFields = append(req.UnknownFields, canonical.UnknownField{
			SDKType:              format,
			InboundRequestFormat: format,
			EndpointType:         endpointType,
			Operation:            operation,
			WireLocation:         "body",
			WirePath:             "$." + name,
			WireName:             name,
			Reason:               "sdk_unknown",
			Value:                json.RawMessage(value.Raw),
		})
		return true
	})
}

func markPresent(req *canonical.Request, body []byte, mapping string, path string) {
	if value := gjson.GetBytes(body, path); value.Exists() {
		req.MarkPresentRaw(mapping, "$."+path, json.RawMessage(value.Raw))
	}
}

func keySet(names ...string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, name := range names {
		out[name] = true
	}
	return out
}

func textPart(text string) canonical.ContentBlock {
	return canonical.ContentBlock{Type: canonical.ContentTypeText, Text: text}
}

func imagePart(ref string) canonical.ContentBlock {
	if mediaType, data, ok := splitDataURI(ref); ok {
		return canonical.ContentBlock{Type: canonical.ContentTypeImage, Image: &canonical.ImageContent{Data: data, MediaType: mediaType}}
	}
	return canonical.ContentBlock{Type: canonical.ContentTypeImage, Image: &canonical.ImageContent{URL: ref}}
}

func mediaPart(ref, mediaType string) canonical.ContentBlock {
	if mt, data, ok := splitDataURI(ref); ok {
		return canonical.ContentBlock{Type: canonical.ContentTypeDocument, Document: &canonical.DocumentContent{Data: data, MediaType: mt}}
	}
	return canonical.ContentBlock{Type: canonical.ContentTypeDocument, Document: &canonical.DocumentContent{URL: ref, MediaType: mediaType}}
}

func splitDataURI(ref string) (mediaType, data string, ok bool) {
	rest, found := strings.CutPrefix(ref, "data:")
	if !found {
		return "", "", false
	}
	meta, payload, found := strings.Cut(rest, ",")
	if !found {
		return "", "", false
	}
	mediaType, _, _ = strings.Cut(meta, ";")
	return mediaType, payload, true
}

func imageRef(img *canonical.ImageContent) string {
	if img == nil {
		return ""
	}
	if img.Data != "" {
		if strings.HasPrefix(img.Data, "data:") {
			return img.Data
		}
		mediaType := img.MediaType
		if mediaType == "" {
			mediaType = "image/png"
		}
		return "data:" + mediaType + ";base64," + img.Data
	}
	return img.URL
}

func documentRef(doc *canonical.DocumentContent) string {
	if doc == nil {
		return ""
	}
	if doc.Data != "" {
		if strings.HasPrefix(doc.Data, "data:") {
			return doc.Data
		}
		return "data:" + doc.MediaType + ";base64," + doc.Data
	}
	return doc.URL
}

func mediaKind(doc *canonical.DocumentContent) string {
	if doc == nil {
		return "document"
	}
	switch {
	case strings.HasPrefix(doc.MediaType, "audio/"):
		return "audio"
	case strings.HasPrefix(doc.MediaType, "video/"):
		return "video"
	case doc.MediaType == "application/pdf":
		return "pdf"
	}
	return "document"
}

func decodeVector(raw gjson.Result) ([]float32, error) {
	switch {
	case raw.Type == gjson.String:
		out, err := canonical.DecodeFloat32Base64(raw.Str)
		if err != nil {
			return nil, err
		}
		for i, v := range out {
			if !finiteFloat32(v) {
				return nil, fmt.Errorf("vector element %d (%v) is not a finite float32 value", i, v)
			}
		}
		return out, nil
	case raw.IsArray():
		items := raw.Array()
		out := make([]float32, len(items))
		for i, item := range items {
			if item.Type != gjson.Number {
				return nil, fmt.Errorf("vector element %d is not a number", i)
			}
			out[i] = float32(item.Float())
			if !finiteFloat32(out[i]) {
				return nil, fmt.Errorf("vector element %d (%s) is not a finite float32 value", i, item.Raw)
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("vector is neither a number array nor a base64 string")
}

func finiteFloat32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func finiteNumber(v gjson.Result, what string) (float64, error) {
	if v.Type != gjson.Number {
		return 0, fmt.Errorf("%s (%s) is not a number", what, v.Raw)
	}
	f := v.Float()
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("%s (%s) is not a finite number", what, v.Raw)
	}
	return f, nil
}

func floatArray(raw gjson.Result) ([]float32, error) {
	if !raw.IsArray() {
		return nil, fmt.Errorf("expected a number array")
	}
	return decodeVector(raw)
}

func int8Array(raw gjson.Result) ([]int8, error) {
	if !raw.IsArray() {
		return nil, fmt.Errorf("expected an int8 array")
	}
	items := raw.Array()
	out := make([]int8, len(items))
	for i, item := range items {
		n := item.Int()
		if item.Type != gjson.Number || float64(n) != item.Num || n < math.MinInt8 || n > math.MaxInt8 {
			return nil, fmt.Errorf("vector element %d (%s) is not an int8 value", i, item.Raw)
		}
		out[i] = int8(n)
	}
	return out, nil
}

func uint8Array(raw gjson.Result) ([]uint8, error) {
	if !raw.IsArray() {
		return nil, fmt.Errorf("expected a uint8 array")
	}
	items := raw.Array()
	out := make([]uint8, len(items))
	for i, item := range items {
		n := item.Int()
		if item.Type != gjson.Number || float64(n) != item.Num || n < 0 || n > math.MaxUint8 {
			return nil, fmt.Errorf("vector element %d (%s) is not a uint8 value", i, item.Raw)
		}
		out[i] = uint8(n)
	}
	return out, nil
}

func marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func floatsOrBase64(v canonical.EmbeddingVector, wire canonical.EmbeddingWireEncoding) any {
	if wire == canonical.EmbeddingWireBase64 {
		return canonical.EncodeFloat32Base64(v.Float)
	}
	if v.Float == nil {
		return []float32{}
	}
	return v.Float
}

func typedValues(v canonical.EmbeddingVector, t canonical.EmbeddingValueType) any {
	switch t {
	case canonical.EmbeddingValueInt8:
		return v.Int8
	case canonical.EmbeddingValueUint8:
		return bytesAsInts(v.Uint8)
	case canonical.EmbeddingValueBinary:
		return v.Binary
	case canonical.EmbeddingValueUbinary:
		return bytesAsInts(v.Ubinary)
	}
	if v.Float == nil {
		return []float32{}
	}
	return v.Float
}

// ReinterpretVectors handles reinterpret vectors.
func ReinterpretVectors(result *canonical.EmbeddingResult, t canonical.EmbeddingValueType) error {
	if result == nil || t == canonical.EmbeddingValueFloat || t == "" {
		return nil
	}
	for i := range result.Vectors {
		v := &result.Vectors[i]
		if v.Float == nil || v.HasValueType(t) {
			continue
		}
		var lo, hi float32
		switch t {
		case canonical.EmbeddingValueInt8, canonical.EmbeddingValueBinary:
			lo, hi = -128, 127
		case canonical.EmbeddingValueUint8, canonical.EmbeddingValueUbinary:
			lo, hi = 0, 255
		default:
			return fmt.Errorf("unknown vector value type %q", t)
		}
		ints := make([]int, len(v.Float))
		for j, f := range v.Float {
			if f != float32(int(f)) || f < lo || f > hi {
				return fmt.Errorf("vector %d element %d (%v) is not a %s value", v.Index, j, f, t)
			}
			ints[j] = int(f)
		}
		switch t {
		case canonical.EmbeddingValueInt8, canonical.EmbeddingValueBinary:
			out := make([]int8, len(ints))
			for j, n := range ints {
				out[j] = int8(n) // #nosec G115 -- validated or intentional usage
			}
			if t == canonical.EmbeddingValueInt8 {
				v.Int8 = out
			} else {
				v.Binary = out
			}
		default:
			out := make([]uint8, len(ints))
			for j, n := range ints {
				out[j] = uint8(n) // #nosec G115 -- validated or intentional usage
			}
			if t == canonical.EmbeddingValueUint8 {
				v.Uint8 = out
			} else {
				v.Ubinary = out
			}
		}
		v.Float = nil
	}
	return nil
}

func bytesAsInts(b []uint8) []int {
	out := make([]int, len(b))
	for i, v := range b {
		out[i] = int(v)
	}
	return out
}

func requireText(parts []canonical.ContentBlock, where string) (string, error) {
	text := ""
	for _, part := range parts {
		if part.Type != canonical.ContentTypeText {
			return "", unsupportedContent(where, part.Type)
		}
		if text != "" {
			text += "\n"
		}
		text += part.Text
	}
	return text, nil
}

func unsupportedContent(where string, t canonical.ContentType) error {
	return unprocessable(fmt.Sprintf("%s accepts only text input; the request has a %s part", where, t))
}
