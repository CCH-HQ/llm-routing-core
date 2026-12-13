// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"
)

type RawField struct {
	Key   string
	Value string
}

// RawWS handles raw ws.
func RawWS(t *rapid.T, label string) string {
	switch rapid.IntRange(0, 7).Draw(t, label) {
	case 0, 1, 2:
		return ""
	case 3:
		return " "
	case 4:
		return "\t"
	case 5:
		return "\r\n"
	case 6:
		return "\n  "
	default:
		return " \r\n\t "
	}
}

// AnyText handles any text.
func AnyText(t *rapid.T, label string) string {
	switch rapid.IntRange(0, 5).Draw(t, label+":kind") {
	case 0:
		return ""
	case 1:
		return rapid.StringMatching(`[a-z0-9 _.-]{0,12}`).Draw(t, label+":ascii")
	case 2:
		specials := []string{"\"", "\\", "/", "\n", "\t", "\u0000", "\u001f", " ", "😀", "𝄞", "中文", "é", "<>&"}
		n := rapid.IntRange(1, 6).Draw(t, label+":n")
		var b strings.Builder
		for i := 0; i < n; i++ {
			b.WriteString(rapid.SampledFrom(specials).Draw(t, label+":special"))
		}
		return b.String()
	default:
		s := rapid.StringN(0, 24, -1).Draw(t, label+":unicode")
		if !utf8.ValidString(s) {
			return strings.ToValidUTF8(s, "?")
		}
		return s
	}
}

// RawString handles raw string.
func RawString(t *rapid.T, label, value string) string {
	var b strings.Builder
	b.Grow(len(value) + 2)
	b.WriteByte('"')
	for _, r := range value {
		style := rapid.IntRange(0, 9).Draw(t, label+":esc")
		writeEscapedRune(&b, r, style)
	}
	b.WriteByte('"')
	return b.String()
}

func writeEscapedRune(b *strings.Builder, r rune, style int) {
	unicodeEscape := func(r rune) {
		if r > 0xFFFF {
			r -= 0x10000
			hi := 0xD800 + (r>>10)&0x3FF
			lo := 0xDC00 + r&0x3FF
			fmt.Fprintf(b, `\u%04x\u%04X`, hi, lo)
			return
		}
		if style%2 == 0 {
			fmt.Fprintf(b, `\u%04x`, r)
		} else {
			fmt.Fprintf(b, `\u%04X`, r)
		}
	}
	switch r {
	case '"':
		if style < 7 {
			b.WriteString(`\"`)
		} else {
			unicodeEscape(r)
		}
		return
	case '\\':
		if style < 7 {
			b.WriteString(`\\`)
		} else {
			unicodeEscape(r)
		}
		return
	case '/':
		switch {
		case style < 4:
			b.WriteByte('/')
		case style < 8:
			b.WriteString(`\/`)
		default:
			unicodeEscape(r)
		}
		return
	case '\n', '\t', '\r', '\b', '\f':
		if style < 6 {
			b.WriteString(shortEscapes[r])
		} else {
			unicodeEscape(r)
		}
		return
	}
	if r < 0x20 {
		unicodeEscape(r)
		return
	}
	if style >= 8 {
		unicodeEscape(r)
		return
	}
	b.WriteRune(r)
}

// RawNumber handles raw number.
func RawNumber(t *rapid.T, label string) string {
	fixed := []string{
		"0", "-0", "1", "-1", "1.0", "1e3", "1E-2", "1.5e+10", "0.000001", "3.14159",
		"123456789012345678", "9007199254740993", "-9223372036854775808", "9223372036854775807", "1e308",
	}
	switch rapid.IntRange(0, 3).Draw(t, label+":kind") {
	case 0:
		return rapid.SampledFrom(fixed).Draw(t, label+":fixed")
	case 1:
		return strconv.FormatInt(rapid.Int64().Draw(t, label+":int"), 10)
	case 2:
		f := rapid.Float64Range(-1e6, 1e6).Draw(t, label+":float")
		return strconv.FormatFloat(f, rapid.SampledFrom([]byte{'f', 'e', 'E', 'g'}).Draw(t, label+":fmt"), -1, 64)
	default:
		return strconv.Itoa(rapid.IntRange(0, 1000).Draw(t, label+":small"))
	}
}

// RawInt handles raw int.
func RawInt(t *rapid.T, label string, min, max int) string {
	return strconv.Itoa(rapid.IntRange(min, max).Draw(t, label))
}

// RawBool handles raw bool.
func RawBool(t *rapid.T, label string) (string, bool) {
	v := rapid.Bool().Draw(t, label)
	return strconv.FormatBool(v), v
}

// RawValue handles raw value.
func RawValue(t *rapid.T, label string, depth int) string {
	kind := rapid.IntRange(0, 9).Draw(t, label+":kind")
	if depth <= 0 && kind >= 6 {
		kind %= 6
	}
	switch kind {
	case 0, 1:
		return RawString(t, label+":s", AnyText(t, label+":text"))
	case 2:
		return RawNumber(t, label+":n")
	case 3:
		lit, _ := RawBool(t, label+":b")
		return lit
	case 4:
		return "null"
	case 5:
		return RawString(t, label+":s2", AnyText(t, label+":text2"))
	case 6, 7:
		n := rapid.IntRange(0, 3).Draw(t, label+":arr-n")
		items := make([]string, 0, n)
		for i := 0; i < n; i++ {
			items = append(items, RawValue(t, label+":item", depth-1))
		}
		return RawArray(t, label+":arr", items)
	default:
		n := rapid.IntRange(0, 3).Draw(t, label+":obj-n")
		fields := make([]RawField, 0, n)
		seen := map[string]bool{}
		for i := 0; i < n; i++ {
			key := UnknownKey(t, label+":key")
			if seen[key] {
				continue
			}
			seen[key] = true
			fields = append(fields, RawField{Key: key, Value: RawValue(t, label+":val", depth-1)})
		}
		return RawObject(t, label+":obj", fields)
	}
}

// UnknownKey handles unknown key.
func UnknownKey(t *rapid.T, label string) string {
	suffix := rapid.StringMatching(`[a-z0-9_]{1,8}`).Draw(t, label+":suffix")
	if rapid.IntRange(0, 4).Draw(t, label+":uni") == 0 {
		suffix += rapid.SampledFrom([]string{"é", "中", "😀", "-", "."}).Draw(t, label+":tail")
	}
	return "x_cchp_pbt_" + suffix
}

// RawArray handles raw array.
func RawArray(t *rapid.T, label string, items []string) string {
	var b strings.Builder
	b.WriteByte('[')
	b.WriteString(RawWS(t, label+":open"))
	for i, item := range items {
		if i > 0 {
			b.WriteString(RawWS(t, label+":pre-comma"))
			b.WriteByte(',')
			b.WriteString(RawWS(t, label+":post-comma"))
		}
		b.WriteString(item)
	}
	b.WriteString(RawWS(t, label+":close"))
	b.WriteByte(']')
	return b.String()
}

// RawObject handles raw object.
func RawObject(t *rapid.T, label string, fields []RawField) string {
	ordered := fields
	if len(fields) > 1 {
		perm := rapid.Permutation(indexes(len(fields))).Draw(t, label+":order")
		ordered = make([]RawField, len(fields))
		for i, idx := range perm {
			ordered[i] = fields[idx]
		}
	}
	var b strings.Builder
	b.WriteByte('{')
	b.WriteString(RawWS(t, label+":open"))
	for i, field := range ordered {
		if i > 0 {
			b.WriteString(RawWS(t, label+":pre-comma"))
			b.WriteByte(',')
			b.WriteString(RawWS(t, label+":post-comma"))
		}
		b.WriteString(RawString(t, label+":key", field.Key))
		b.WriteString(RawWS(t, label+":pre-colon"))
		b.WriteByte(':')
		b.WriteString(RawWS(t, label+":post-colon"))
		b.WriteString(field.Value)
	}
	b.WriteString(RawWS(t, label+":close"))
	b.WriteByte('}')
	return b.String()
}

// WithUnknownFields returns an updated value configured with unknown fields.
func WithUnknownFields(t *rapid.T, label string, fields []RawField, max int) []RawField {
	n := rapid.IntRange(0, max).Draw(t, label+":n")
	seen := make(map[string]bool, len(fields)+n)
	for _, f := range fields {
		seen[f.Key] = true
	}
	for i := 0; i < n; i++ {
		key := UnknownKey(t, label+":key")
		if seen[key] {
			continue
		}
		seen[key] = true
		fields = append(fields, RawField{Key: key, Value: RawValue(t, label+":val", 2)})
	}
	return fields
}

func Maybe(t *rapid.T, label string) bool {
	return rapid.Bool().Draw(t, label)
}

func indexes(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

var shortEscapes = map[rune]string{'\n': `\n`, '\t': `\t`, '\r': `\r`, '\b': `\b`, '\f': `\f`}

// InjectDuplicateKey handles inject duplicate key.
func InjectDuplicateKey(t *rapid.T, label string, raw []byte) []byte {
	root := gjson.ParseBytes(raw)
	members := countObjectMembers(root)
	if members == 0 {
		return raw
	}
	target := rapid.IntRange(0, members-1).Draw(t, label+":target")
	var b strings.Builder
	b.Grow(len(raw) + 32)
	next := 0
	writeWithShadowMember(t, label, &b, root, target, &next)
	return []byte(b.String())
}

// ReplaceMemberValue handles replace member value.
func ReplaceMemberValue(t *rapid.T, label string, raw []byte) []byte {
	root := gjson.ParseBytes(raw)
	members := countObjectMembers(root)
	if members == 0 {
		return raw
	}
	target := rapid.IntRange(0, members-1).Draw(t, label+":target")
	var b strings.Builder
	b.Grow(len(raw) + 32)
	next := 0
	writeWithReplacedValue(t, label, &b, root, target, &next)
	return []byte(b.String())
}

func writeWithReplacedValue(t *rapid.T, label string, b *strings.Builder, v gjson.Result, target int, next *int) {
	switch {
	case v.IsObject():
		b.WriteByte('{')
		first := true
		v.ForEach(func(key, value gjson.Result) bool {
			if !first {
				b.WriteByte(',')
			}
			first = false
			b.WriteString(key.Raw)
			b.WriteByte(':')
			if *next == target {
				*next++
				b.WriteString(shadowValue(t, label, value))
				return true
			}
			*next++
			writeWithReplacedValue(t, label, b, value, target, next)
			return true
		})
		b.WriteByte('}')
	case v.IsArray():
		b.WriteByte('[')
		first := true
		v.ForEach(func(_, value gjson.Result) bool {
			if !first {
				b.WriteByte(',')
			}
			first = false
			writeWithReplacedValue(t, label, b, value, target, next)
			return true
		})
		b.WriteByte(']')
	default:
		b.WriteString(v.Raw)
	}
}

func countObjectMembers(v gjson.Result) int {
	n := 0
	switch {
	case v.IsObject():
		v.ForEach(func(_, value gjson.Result) bool {
			n += 1 + countObjectMembers(value)
			return true
		})
	case v.IsArray():
		v.ForEach(func(_, value gjson.Result) bool {
			n += countObjectMembers(value)
			return true
		})
	}
	return n
}

func writeWithShadowMember(t *rapid.T, label string, b *strings.Builder, v gjson.Result, target int, next *int) {
	switch {
	case v.IsObject():
		b.WriteByte('{')
		first := true
		v.ForEach(func(key, value gjson.Result) bool {
			if !first {
				b.WriteByte(',')
			}
			first = false
			if *next == target {
				b.WriteString(RawString(t, label+":shadow-key", shadowKey(t, label, key.String())))
				b.WriteByte(':')
				b.WriteString(shadowValue(t, label, value))
				b.WriteByte(',')
			}
			*next++
			b.WriteString(key.Raw)
			b.WriteByte(':')
			writeWithShadowMember(t, label, b, value, target, next)
			return true
		})
		b.WriteByte('}')
	case v.IsArray():
		b.WriteByte('[')
		first := true
		v.ForEach(func(_, value gjson.Result) bool {
			if !first {
				b.WriteByte(',')
			}
			first = false
			writeWithShadowMember(t, label, b, value, target, next)
			return true
		})
		b.WriteByte(']')
	default:
		b.WriteString(v.Raw)
	}
}

func shadowKey(t *rapid.T, label, key string) string {
	switch rapid.IntRange(0, 2).Draw(t, label+":key-case") {
	case 0:
		return strings.ToUpper(key)
	case 1:
		if key == "" {
			return key
		}
		r, size := utf8.DecodeRuneInString(key)
		return strings.ToUpper(string(r)) + key[size:]
	default:
		return key
	}
}

func shadowValue(t *rapid.T, label string, original gjson.Result) string {
	if rapid.IntRange(0, 3).Draw(t, label+":any") == 0 {
		return RawValue(t, label+":value", 1)
	}
	var options []string
	switch {
	case original.Type == gjson.String:
		options = []string{"5", "true", "{}", "[]"}
	case original.Type == gjson.Number:
		options = []string{`"5"`, "true", "{}", "1.5"}
	case original.Type == gjson.True || original.Type == gjson.False:
		options = []string{`"true"`, "1", "[]"}
	case original.Type == gjson.Null:
		options = []string{"5", `"x"`, "{}", "[]"}
	case original.IsObject():
		options = []string{"5", `"x"`, "[]", `{"type":5}`}
	default:
		options = []string{"5", `"x"`, "{}", "[5]"}
	}
	return rapid.SampledFrom(options).Draw(t, label+":wrong-type")
}

func HasFoldedDuplicateKeys(body []byte) bool {
	if !gjson.ValidBytes(body) {
		return false
	}
	return hasFoldedDuplicateKeys(gjson.ParseBytes(body))
}

func hasFoldedDuplicateKeys(v gjson.Result) bool {
	dup := false
	switch {
	case v.IsObject():
		seen := map[string]bool{}
		v.ForEach(func(key, value gjson.Result) bool {
			rawKey := key.String()
			folded := strings.ToLower(rawKey)
			if !strings.HasPrefix(rawKey, "_") {
				folded = strings.ReplaceAll(folded, "_", "")
			}
			if seen[folded] || hasFoldedDuplicateKeys(value) {
				dup = true
				return false
			}
			seen[folded] = true
			return true
		})
	case v.IsArray():
		v.ForEach(func(_, value gjson.Result) bool {
			dup = hasFoldedDuplicateKeys(value)
			return !dup
		})
	}
	return dup
}

// RerenderJSON handles rerender JSON.
func RerenderJSON(t *rapid.T, label string, raw string) string {
	return rerenderJSON(t, label, gjson.Parse(raw))
}

func rerenderJSON(t *rapid.T, label string, v gjson.Result) string {
	switch {
	case v.IsObject():
		var fields []RawField
		v.ForEach(func(key, value gjson.Result) bool {
			fields = append(fields, RawField{Key: key.String(), Value: rerenderJSON(t, label+":v", value)})
			return true
		})
		return RawObject(t, label+":obj", fields)
	case v.IsArray():
		var items []string
		v.ForEach(func(_, value gjson.Result) bool {
			items = append(items, rerenderJSON(t, label+":item", value))
			return true
		})
		return RawArray(t, label+":arr", items)
	case v.Type == gjson.String:
		return RawString(t, label+":s", v.String())
	default:
		return v.Raw
	}
}
