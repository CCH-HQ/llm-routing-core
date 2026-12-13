// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func payloadType(kind composite.ModelKind, dir structure.Direction) reflect.Type {
	switch dir {
	case structure.DecodeUpstreamStream, structure.EncodeClientStream:
		return reflect.TypeFor[composite.StreamEvent]()
	case structure.DecodeClientRequest, structure.EncodeUpstreamRequest:
		switch kind {
		case composite.KindEmbedding:
			return reflect.TypeFor[composite.EmbeddingRequest]()
		case composite.KindImage:
			return reflect.TypeFor[composite.ImageRequest]()
		case composite.KindSpeech:
			return reflect.TypeFor[composite.SpeechRequest]()
		case composite.KindTranscription:
			return reflect.TypeFor[composite.TranscriptionRequest]()
		case composite.KindVideo:
			return reflect.TypeFor[composite.VideoRequest]()
		case composite.KindDecision:
			return reflect.TypeFor[composite.DecisionRequest]()
		case composite.KindModel3D:
			return reflect.TypeFor[composite.Model3DRequest]()
		case composite.KindReranking:
			return reflect.TypeFor[composite.RerankingRequest]()
		case composite.KindModeration:
			return reflect.TypeFor[composite.ModerationRequest]()
		}
		return reflect.TypeFor[composite.LanguageRequest]()
	}
	switch kind {
	case composite.KindEmbedding:
		return reflect.TypeFor[composite.EmbeddingResponse]()
	case composite.KindImage:
		return reflect.TypeFor[composite.ImageResponse]()
	case composite.KindSpeech:
		return reflect.TypeFor[composite.SpeechResponse]()
	case composite.KindTranscription:
		return reflect.TypeFor[composite.TranscriptionResponse]()
	case composite.KindVideo:
		return reflect.TypeFor[composite.VideoResponse]()
	case composite.KindDecision:
		return reflect.TypeFor[composite.DecisionResponse]()
	case composite.KindModel3D:
		return reflect.TypeFor[composite.Model3DResponse]()
	case composite.KindReranking:
		return reflect.TypeFor[composite.RerankingResponse]()
	case composite.KindModeration:
		return reflect.TypeFor[composite.ModerationResponse]()
	}
	return reflect.TypeFor[composite.LanguageResponse]()
}

type pathTypeKey struct {
	root reflect.Type
	path string
}

type pathTypeResult struct {
	t reflect.Type
}

var pathTypeCache sync.Map

func pathType(root reflect.Type, gpath string) reflect.Type {
	key := pathTypeKey{root, gpath}
	if v, ok := pathTypeCache.Load(key); ok {
		return v.(pathTypeResult).t
	}
	t := root
	for _, seg := range pathSegments(gpath) {
		t = deref(t)
		if strings.HasPrefix(seg, "#") {
			if t.Kind() != reflect.Slice || t == rawMessageType {
				t = nil
				break
			}
			t = t.Elem()
			continue
		}
		switch t.Kind() {
		case reflect.Struct:
			t = fieldByJSONName(t, seg)
		case reflect.Map:
			t = t.Elem()
		default:
			t = nil
		}
		if t == nil {
			break
		}
	}
	if t != nil {
		t = deref(t)
	}
	pathTypeCache.Store(key, pathTypeResult{t})
	return t
}

var (
	rawMessageType = reflect.TypeFor[json.RawMessage]()
	timeType       = reflect.TypeFor[time.Time]()
	numberType     = reflect.TypeFor[json.Number]()
)

func isArrayPath(root reflect.Type, gpath string) bool {
	t := pathType(root, gpath)
	return t != nil && t.Kind() == reflect.Slice && t != rawMessageType && t.Elem().Kind() != reflect.Uint8
}

func checkCanonicalValue(root reflect.Type, gpath string, raw []byte) error {
	t := pathType(root, gpath)
	if t == nil || t == rawMessageType {
		return nil
	}
	v := gjson.ParseBytes(raw)
	if v.Type == gjson.Null {
		return nil
	}
	ok := true
	switch t {
	case timeType:
		ok = v.Type == gjson.String
	case numberType:
		ok = v.Type == gjson.Number
	default:
		switch t.Kind() {
		case reflect.String:
			ok = v.Type == gjson.String
		case reflect.Bool:
			ok = v.IsBool()
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
			ok = v.Type == gjson.Number
		case reflect.Slice:
			ok = v.IsArray()
		case reflect.Struct, reflect.Map:
			ok = v.IsObject()
		}
	}
	if !ok {
		return fmt.Errorf("canonical %s: value %s does not match type %s", gpath, truncate(v.Raw), t)
	}
	return nil
}

type integerSpan struct {
	start, end int
	raw, text  string
}

func wholeIntegers(root reflect.Type, doc []byte) ([]byte, error) {
	var spans []integerSpan
	if err := collectIntegers(root, gjson.ParseBytes(doc), "", &spans); err != nil {
		return nil, err
	}
	if len(spans) == 0 {
		return doc, nil
	}
	out := make([]byte, 0, len(doc))
	last := 0
	for _, s := range spans {
		if s.start < last || s.end > len(doc) || string(doc[s.start:s.end]) != s.raw {
			return nil, fmt.Errorf("convert: canonical integer at offset %d does not match its value %s", s.start, truncate(s.raw))
		}
		out = append(out, doc[last:s.start]...)
		out = append(out, s.text...)
		last = s.end
	}
	return append(out, doc[last:]...), nil
}

func collectIntegers(t reflect.Type, v gjson.Result, path string, spans *[]integerSpan) error {
	if t == nil || !v.Exists() || v.Type == gjson.Null {
		return nil
	}
	t = deref(t)
	if t == rawMessageType || t == timeType || t == numberType {
		return nil
	}
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if v.Type != gjson.Number {
			return nil
		}
		text, err := integerText(t, path, v)
		if err != nil || text == v.Raw {
			return err
		}
		*spans = append(*spans, integerSpan{start: v.Index, end: v.Index + len(v.Raw), text: text, raw: v.Raw})
	case reflect.Struct:
		var err error
		v.ForEach(func(key, member gjson.Result) bool {
			err = collectIntegers(fieldByJSONName(t, key.String()), member, joinPath(path, key.String()), spans)
			return err == nil
		})
		return err
	case reflect.Map:
		var err error
		v.ForEach(func(key, member gjson.Result) bool {
			err = collectIntegers(t.Elem(), member, joinPath(path, key.String()), spans)
			return err == nil
		})
		return err
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return nil
		}
		var err error
		i := 0
		v.ForEach(func(_, item gjson.Result) bool {
			err = collectIntegers(t.Elem(), item, fmt.Sprintf("%s[%d]", path, i), spans)
			i++
			return err == nil
		})
		return err
	}
	return nil
}

func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func integerText(t reflect.Type, path string, v gjson.Result) (string, error) {
	r, ok := new(big.Rat).SetString(v.Raw)
	if !ok || !r.IsInt() {
		return "", fmt.Errorf("canonical %s: value %s is not an integer", path, truncate(v.Raw))
	}
	n := r.Num()
	bits := t.Bits()
	inRange := n.BitLen() < bits || (n.Sign() < 0 && new(big.Int).Add(n, big.NewInt(1)).BitLen() < bits)
	switch t.Kind() {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		inRange = n.Sign() >= 0 && n.BitLen() <= bits
	}
	if !inRange {
		return "", fmt.Errorf("canonical %s: value %s is outside the range of %s", path, truncate(v.Raw), t)
	}
	return n.String(), nil
}

func truncate(s string) string {
	if len(s) > 64 {
		return s[:64] + "…"
	}
	return s
}

func deref(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

func fieldByJSONName(t reflect.Type, name string) reflect.Type {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if tag == "-" {
			continue
		}
		if f.Anonymous && tag == "" {
			if ft := fieldByJSONName(deref(f.Type), name); ft != nil {
				return ft
			}
			continue
		}
		if tag == name || (tag == "" && f.Name == name) {
			return f.Type
		}
	}
	return nil
}
