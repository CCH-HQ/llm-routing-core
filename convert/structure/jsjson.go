// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"github.com/bytedance/sonic"
	"unicode/utf8"

	"bytes"
	"encoding/json"
	"strconv"

	"github.com/tidwall/gjson"
)

type Field struct {
	Key   string
	Value any
}

type Object []Field

type omitted struct{}

var Omit = omitted{}

// MarshalJSON handles marshal JSON.
func (o Object) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	first := true
	for _, f := range o {
		if _, skip := f.Value.(omitted); skip {
			continue
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		k, err := jsMarshal(f.Key)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		v, err := jsMarshal(f.Value)
		if err != nil {
			return nil, err
		}
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func jsMarshal(v any) ([]byte, error) {
	if r, ok := v.(gjson.Result); ok {
		return JSValue(r), nil
	}
	out, err := jsEncoder.Marshal(v)
	if err != nil {
		return nil, err
	}

	if !utf8.Valid(out) || bytes.Contains(out, lineSeparator) || bytes.Contains(out, paragraphSeparator) {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v); err != nil {
			return nil, err
		}
		out = bytes.TrimSuffix(b.Bytes(), []byte("\n"))
	}
	return out, nil
}

var jsEncoder = sonic.Config{
	SortMapKeys:      true,
	CompactMarshaler: true,
	NoEncoderNewline: true,
}.Froze()

var (
	lineSeparator      = []byte("\u2028")
	paragraphSeparator = []byte("\u2029")
)

// JSONStringify handles JSON stringify.
func JSONStringify(v any) (string, error) {
	b, err := jsMarshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// JSValue handles js value.
func JSValue(r gjson.Result) json.RawMessage {
	var b bytes.Buffer
	writeJS(&b, r)
	return b.Bytes()
}

func writeJS(b *bytes.Buffer, r gjson.Result) {
	switch r.Type {
	case gjson.Null:
		b.WriteString("null")
	case gjson.False:
		b.WriteString("false")
	case gjson.True:
		b.WriteString("true")
	case gjson.Number:
		f, err := strconv.ParseFloat(r.Raw, 64)
		if err != nil {
			b.WriteString(r.Raw)
			return
		}
		n, err := jsMarshal(f)
		if err != nil {
			b.WriteString(r.Raw)
			return
		}
		b.Write(n)
	case gjson.String:
		s, _ := jsMarshal(r.Str)
		b.Write(s)
	default:
		if r.IsArray() {
			b.WriteByte('[')
			for i, it := range r.Array() {
				if i > 0 {
					b.WriteByte(',')
				}
				writeJS(b, it)
			}
			b.WriteByte(']')
			return
		}
		if r.IsObject() {
			b.WriteByte('{')
			first := true
			r.ForEach(func(k, v gjson.Result) bool {
				if !first {
					b.WriteByte(',')
				}
				first = false
				ks, _ := jsMarshal(k.String())
				b.Write(ks)
				b.WriteByte(':')
				writeJS(b, v)
				return true
			})
			b.WriteByte('}')
			return
		}
		b.WriteString("null")
	}
}
