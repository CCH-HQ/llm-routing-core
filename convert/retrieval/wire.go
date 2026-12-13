// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func keySet(names ...string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, name := range names {
		out[name] = true
	}
	return out
}

func imagePart(ref string) Part {
	if mediaType, data, ok := splitDataURI(ref); ok {
		return Part{Type: PartImage, Data: data, MediaType: mediaType}
	}
	return Part{Type: PartImage, URL: ref}
}

func mediaPart(ref, mediaType string) Part {
	if mt, data, ok := splitDataURI(ref); ok {
		return Part{Type: PartDocument, Data: data, MediaType: mt}
	}
	return Part{Type: PartDocument, URL: ref, MediaType: mediaType}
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

func imageRef(p Part) string {
	if p.Data != "" {
		if strings.HasPrefix(p.Data, "data:") {
			return p.Data
		}
		mediaType := p.MediaType
		if mediaType == "" {
			mediaType = "image/png"
		}
		return "data:" + mediaType + ";base64," + p.Data
	}
	return p.URL
}

func documentRef(p Part) string {
	if p.Data != "" {
		if strings.HasPrefix(p.Data, "data:") {
			return p.Data
		}
		return "data:" + p.MediaType + ";base64," + p.Data
	}
	return p.URL
}

func mediaKind(p Part) string {
	switch {
	case strings.HasPrefix(p.MediaType, "audio/"):
		return "audio"
	case strings.HasPrefix(p.MediaType, "video/"):
		return "video"
	case p.MediaType == "application/pdf":
		return "pdf"
	}
	return "document"
}

func decodeVector(raw gjson.Result) ([]float64, error) {
	switch {
	case raw.Type == gjson.String:
		values, err := DecodeFloat32Base64(raw.Str)
		if err != nil {
			return nil, err
		}
		out := make([]float64, len(values))
		for i, v := range values {
			if !finiteFloat32(float64(v)) {
				return nil, fmt.Errorf("vector element %d (%v) is not a finite float32 value", i, v)
			}
			out[i] = float64(v)
		}
		return out, nil
	case raw.IsArray():
		items := raw.Array()
		out := make([]float64, len(items))
		for i, item := range items {
			if item.Type != gjson.Number {
				return nil, fmt.Errorf("vector element %d is not a number", i)
			}
			out[i] = item.Float()
			if !finiteFloat32(out[i]) {
				return nil, fmt.Errorf("vector element %d (%s) is not a finite float32 value", i, item.Raw)
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("vector is neither a number array nor a base64 string")
}

func finiteFloat32(v float64) bool {
	f := float64(float32(v))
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

func floatArray(raw gjson.Result) ([]float64, error) {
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

func floatsOrBase64(v EmbeddingVector, wire WireEncoding) any {
	if wire == WireBase64 {
		return EncodeFloat32Base64(Float32s(v.Float))
	}
	return floatValues(v)
}

func floatValues(v EmbeddingVector) []float32 {
	if v.Float == nil {
		return []float32{}
	}
	return Float32s(v.Float)
}

func typedValues(v EmbeddingVector, t ValueType) any {
	switch t {
	case ValueInt8:
		return v.Int8
	case ValueUint8:
		return bytesAsInts(v.Uint8)
	case ValueBinary:
		return v.Binary
	case ValueUbinary:
		return bytesAsInts(v.Ubinary)
	}
	return floatValues(v)
}

// ReinterpretVectors handles reinterpret vectors.
func ReinterpretVectors(result *EmbeddingResult, t ValueType) error {
	if result == nil || t == ValueFloat || t == "" {
		return nil
	}
	for i := range result.Vectors {
		v := &result.Vectors[i]
		if v.Float == nil || v.HasValueType(t) {
			continue
		}
		var lo, hi float32
		switch t {
		case ValueInt8, ValueBinary:
			lo, hi = -128, 127
		case ValueUint8, ValueUbinary:
			lo, hi = 0, 255
		default:
			return fmt.Errorf("unknown vector value type %q", t)
		}
		ints := make([]int, len(v.Float))
		for j, value := range v.Float {

			f := float32(value)
			if f != float32(int(f)) || f < lo || f > hi {
				return fmt.Errorf("vector %d element %d (%v) is not a %s value", v.Index, j, f, t)
			}
			ints[j] = int(f)
		}
		switch t {
		case ValueInt8, ValueBinary:
			out := make([]int8, len(ints))
			for j, n := range ints {
				out[j] = int8(n) // #nosec G115 -- validated or intentional usage
			}
			if t == ValueInt8 {
				v.Int8 = out
			} else {
				v.Binary = out
			}
		default:
			out := make([]uint8, len(ints))
			for j, n := range ints {
				out[j] = uint8(n) // #nosec G115 -- validated or intentional usage
			}
			if t == ValueUint8 {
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

func requireText(parts []Part, where string) (string, error) {
	text := ""
	for _, part := range parts {
		if part.Type != PartText {
			return "", unsupportedContent(where, part.Type)
		}
		if text != "" {
			text += "\n"
		}
		text += part.Text
	}
	return text, nil
}

func unsupportedContent(where string, t PartType) error {
	return unprocessable(fmt.Sprintf("%s accepts only text input; the request has a %s part", where, t))
}

func unprocessable(msg string) error {
	return &structure.UnprocessableError{Reason: msg}
}
