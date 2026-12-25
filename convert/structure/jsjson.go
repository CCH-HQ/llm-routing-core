// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"unicode/utf8"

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
	return appendObject(make([]byte, 0, len(o)*32+2), o, false)
}

func jsMarshal(v any) ([]byte, error) {
	if r, ok := v.(gjson.Result); ok {
		return JSValue(r), nil
	}
	return appendJSValue(nil, v, false)
}

func stdEncodeJS(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

func appendObject(buf []byte, o Object, escapeHTML bool) ([]byte, error) {
	buf = append(buf, '{')
	first := true
	for _, f := range o {
		if _, skip := f.Value.(omitted); skip {
			continue
		}
		if !first {
			buf = append(buf, ',')
		}
		first = false
		buf = appendJSONString(buf, f.Key, escapeHTML)
		buf = append(buf, ':')
		var err error
		if r, ok := f.Value.(gjson.Result); ok {
			buf = appendGJSON(buf, r, escapeHTML)
		} else {
			buf, err = appendJSValue(buf, f.Value, escapeHTML)
			if err != nil {
				return nil, err
			}
		}
	}
	return append(buf, '}'), nil
}

func appendJSValue(buf []byte, v any, escapeHTML bool) ([]byte, error) {
	switch x := v.(type) {
	case nil:
		return append(buf, "null"...), nil
	case string:
		return appendJSONString(buf, x, escapeHTML), nil
	case bool:
		if x {
			return append(buf, "true"...), nil
		}
		return append(buf, "false"...), nil
	case int:
		return strconv.AppendInt(buf, int64(x), 10), nil
	case int64:
		return strconv.AppendInt(buf, x, 10), nil
	case int32:
		return strconv.AppendInt(buf, int64(x), 10), nil
	case int16:
		return strconv.AppendInt(buf, int64(x), 10), nil
	case int8:
		return strconv.AppendInt(buf, int64(x), 10), nil
	case uint:
		return strconv.AppendUint(buf, uint64(x), 10), nil
	case uint64:
		return strconv.AppendUint(buf, x, 10), nil
	case uint32:
		return strconv.AppendUint(buf, uint64(x), 10), nil
	case uint16:
		return strconv.AppendUint(buf, uint64(x), 10), nil
	case uint8:
		return strconv.AppendUint(buf, uint64(x), 10), nil
	case uintptr:
		return strconv.AppendUint(buf, uint64(x), 10), nil
	case float64:
		return appendJSONFloat(buf, x, 64)
	case float32:
		return appendJSONFloat(buf, float64(x), 32)
	case Object:
		return appendObject(buf, x, escapeHTML)
	case []Object:
		if x == nil {
			return append(buf, "null"...), nil
		}
		buf = append(buf, '[')
		for i, it := range x {
			if i > 0 {
				buf = append(buf, ',')
			}
			var err error
			buf, err = appendObject(buf, it, escapeHTML)
			if err != nil {
				return nil, err
			}
		}
		return append(buf, ']'), nil
	case []any:
		if x == nil {
			return append(buf, "null"...), nil
		}
		buf = append(buf, '[')
		for i, it := range x {
			if i > 0 {
				buf = append(buf, ',')
			}
			var err error
			buf, err = appendJSValue(buf, it, escapeHTML)
			if err != nil {
				return nil, err
			}
		}
		return append(buf, ']'), nil
	case []string:
		if x == nil {
			return append(buf, "null"...), nil
		}
		buf = append(buf, '[')
		for i, it := range x {
			if i > 0 {
				buf = append(buf, ',')
			}
			buf = appendJSONString(buf, it, escapeHTML)
		}
		return append(buf, ']'), nil
	case []json.RawMessage:
		if x == nil {
			return append(buf, "null"...), nil
		}
		buf = append(buf, '[')
		for i, it := range x {
			if i > 0 {
				buf = append(buf, ',')
			}
			var err error
			buf, err = appendRawMessage(buf, it, escapeHTML)
			if err != nil {
				return nil, err
			}
		}
		return append(buf, ']'), nil
	case json.RawMessage:
		return appendRawMessage(buf, x, escapeHTML)
	case map[string]any:
		if x == nil {
			return append(buf, "null"...), nil
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		buf = append(buf, '{')
		for i, k := range keys {
			if i > 0 {
				buf = append(buf, ',')
			}
			buf = appendJSONString(buf, k, escapeHTML)
			buf = append(buf, ':')
			var err error
			buf, err = appendJSValue(buf, x[k], escapeHTML)
			if err != nil {
				return nil, err
			}
		}
		return append(buf, '}'), nil
	case map[string]string:
		if x == nil {
			return append(buf, "null"...), nil
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		buf = append(buf, '{')
		for i, k := range keys {
			if i > 0 {
				buf = append(buf, ',')
			}
			buf = appendJSONString(buf, k, escapeHTML)
			buf = append(buf, ':')
			buf = appendJSONString(buf, x[k], escapeHTML)
		}
		return append(buf, '}'), nil
	case map[string]json.RawMessage:
		if x == nil {
			return append(buf, "null"...), nil
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		buf = append(buf, '{')
		for i, k := range keys {
			if i > 0 {
				buf = append(buf, ',')
			}
			buf = appendJSONString(buf, k, escapeHTML)
			buf = append(buf, ':')
			var err error
			buf, err = appendRawMessage(buf, x[k], escapeHTML)
			if err != nil {
				return nil, err
			}
		}
		return append(buf, '}'), nil
	}
	var out []byte
	var err error
	if escapeHTML {
		out, err = encodeRawFallback(v)
	} else {
		out, err = encodeJSFallback(v)
	}
	if err != nil {
		return nil, err
	}
	return append(buf, out...), nil
}

func appendRawMessage(buf []byte, raw json.RawMessage, escapeHTML bool) ([]byte, error) {
	if raw == nil {
		return append(buf, "null"...), nil
	}
	needsFallback := !utf8.Valid(raw) || bytes.Contains(raw, lineSeparator) || bytes.Contains(raw, paragraphSeparator)
	if !needsFallback && escapeHTML && bytes.IndexAny(raw, "<>&") >= 0 {
		needsFallback = true
	}
	if !needsFallback {
		var tmp bytes.Buffer
		tmp.Grow(len(raw))
		if err := json.Compact(&tmp, raw); err != nil {
			return nil, err
		}
		return append(buf, tmp.Bytes()...), nil
	}
	var out []byte
	var err error
	if escapeHTML {
		out, err = encodeRawFallback(raw)
	} else {
		out, err = encodeJSFallback(raw)
	}
	if err != nil {
		return nil, err
	}
	return append(buf, out...), nil
}

const hexDigits = "0123456789abcdef"

func appendJSONString(buf []byte, s string, escapeHTML bool) []byte {
	buf = append(buf, '"')
	start := 0
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			if b >= 0x20 && b != '"' && b != '\\' && (!escapeHTML || (b != '<' && b != '>' && b != '&')) {
				i++
				continue
			}
			if start < i {
				buf = append(buf, s[start:i]...)
			}
			switch b {
			case '\\', '"':
				buf = append(buf, '\\', b)
			case '\b':
				buf = append(buf, '\\', 'b')
			case '\f':
				buf = append(buf, '\\', 'f')
			case '\n':
				buf = append(buf, '\\', 'n')
			case '\r':
				buf = append(buf, '\\', 'r')
			case '\t':
				buf = append(buf, '\\', 't')
			default:
				buf = append(buf, '\\', 'u', '0', '0', hexDigits[b>>4], hexDigits[b&0x0f])
			}
			i++
			start = i
			continue
		}
		c, size := utf8.DecodeRuneInString(s[i:])
		if c == utf8.RuneError && size == 1 {
			if start < i {
				buf = append(buf, s[start:i]...)
			}
			// Match encoding/json: invalid UTF-8 bytes become the UTF-8 encoded U+FFFD replacement character.
			buf = append(buf, "\ufffd"...)
			i++
			start = i
			continue
		}
		if c == '\u2028' || c == '\u2029' {
			if start < i {
				buf = append(buf, s[start:i]...)
			}
			buf = append(buf, '\\', 'u', '2', '0', '2', hexDigits[c&0x0f])
			i += size
			start = i
			continue
		}
		i += size
	}
	if start < len(s) {
		buf = append(buf, s[start:]...)
	}
	return append(buf, '"')
}

func appendJSONFloat(buf []byte, f float64, bitSize int) ([]byte, error) {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return nil, fmt.Errorf("json: unsupported value: %v", f)
	}
	abs := math.Abs(f)
	fmtByte := byte('f')
	if abs != 0 && (bitSize == 64 && (abs < 1e-6 || abs >= 1e21) || bitSize == 32 && (float32(abs) < 1e-6 || float32(abs) >= 1e21)) {
		fmtByte = 'e'
	}
	buf = strconv.AppendFloat(buf, f, fmtByte, -1, bitSize)
	if fmtByte == 'e' {
		n := len(buf)
		if n >= 4 && buf[n-4] == 'e' && buf[n-3] == '-' && buf[n-2] == '0' {
			buf[n-2] = buf[n-1]
			buf = buf[:n-1]
		}
	}
	return buf, nil
}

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
	return appendGJSON(make([]byte, 0, len(r.Raw)), r, false)
}

func appendGJSON(buf []byte, r gjson.Result, escapeHTML bool) []byte {
	switch r.Type {
	case gjson.Null:
		return append(buf, "null"...)
	case gjson.False:
		return append(buf, "false"...)
	case gjson.True:
		return append(buf, "true"...)
	case gjson.Number:
		f, err := strconv.ParseFloat(r.Raw, 64)
		if err != nil {
			return append(buf, r.Raw...)
		}
		out, err := appendJSONFloat(buf, f, 64)
		if err != nil {
			return append(buf, r.Raw...)
		}
		return out
	case gjson.String:
		return appendJSONString(buf, r.Str, escapeHTML)
	default:
		if r.IsArray() {
			buf = append(buf, '[')
			first := true
			r.ForEach(func(_, it gjson.Result) bool {
				if !first {
					buf = append(buf, ',')
				}
				first = false
				buf = appendGJSON(buf, it, escapeHTML)
				return true
			})
			return append(buf, ']')
		}
		if r.IsObject() {
			buf = append(buf, '{')
			first := true
			r.ForEach(func(k, v gjson.Result) bool {
				if !first {
					buf = append(buf, ',')
				}
				first = false
				buf = appendJSONString(buf, k.String(), escapeHTML)
				buf = append(buf, ':')
				buf = appendGJSON(buf, v, escapeHTML)
				return true
			})
			return append(buf, '}')
		}
		return append(buf, "null"...)
	}
}
