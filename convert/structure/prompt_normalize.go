// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"encoding/json"
	"reflect"
	"strings"
	"unicode/utf8"
)

func normalizeTyped[T any](items []T) (int, error) {
	n := &normalizer{}
	for i := range items {
		if err := n.value(reflect.ValueOf(&items[i]).Elem()); err != nil {
			return 0, err
		}
	}
	return n.bytes, nil
}

type normalizer struct {
	bytes int
}

var rawMessageType = reflect.TypeFor[json.RawMessage]()

func (n *normalizer) value(v reflect.Value) error {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			return n.value(v.Elem())
		}
	case reflect.Interface:
		if v.IsNil() || !v.CanSet() {
			return nil
		}
		elem := reflect.New(v.Elem().Type()).Elem()
		elem.Set(v.Elem())
		if err := n.value(elem); err != nil {
			return err
		}
		v.Set(elem)
	case reflect.Struct:
		for i := range v.NumField() {
			if f := v.Field(i); f.CanSet() {
				if err := n.value(f); err != nil {
					return err
				}
			}
		}
	case reflect.Slice:
		if v.Type() == rawMessageType {
			if err := normalizeRaw(v); err != nil {
				return err
			}
			n.bytes += v.Len()
			return nil
		}
		if v.Type().Elem().Kind() == reflect.Uint8 {
			n.bytes += v.Len() * 4 / 3
			return nil
		}
		for i := range v.Len() {
			if err := n.value(v.Index(i)); err != nil {
				return err
			}
		}
	case reflect.Map:
		iter := v.MapRange()
		for iter.Next() {
			val := reflect.New(iter.Value().Type()).Elem()
			val.Set(iter.Value())
			before := val.Interface()
			if err := n.value(val); err != nil {
				return err
			}
			if !reflect.DeepEqual(before, val.Interface()) {
				v.SetMapIndex(iter.Key(), val)
			}
		}
	case reflect.String:
		if s := v.String(); !utf8.ValidString(s) {
			v.SetString(validUTF8(s))
		}
		n.bytes += v.Len()
	}
	return nil
}

func normalizeRaw(v reflect.Value) error {
	raw := v.Bytes()
	if len(raw) == 0 || !needsCompact(raw) {
		return nil
	}
	out, err := json.Marshal(json.RawMessage(raw))
	if err != nil {
		return err
	}
	v.SetBytes(out)
	return nil
}

func needsCompact(raw []byte) bool {
	inString, escaped := false, false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case c == '<' || c == '>' || c == '&':
			return true
		case c >= utf8.RuneSelf:
			r, size := utf8.DecodeRune(raw[i:])
			if r == utf8.RuneError && size == 1 || r == ' ' || r == ' ' {
				return true
			}
			i += size - 1
		case inString:
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
		case c == '"':
			inString = true
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			return true
		}
	}
	return false
}

func validUTF8(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			b.WriteRune(utf8.RuneError)
		} else {
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}
