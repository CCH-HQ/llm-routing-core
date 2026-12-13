// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package jsonfacts provides jsonfacts primitives.
package jsonfacts

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/buger/jsonparser"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

func HasDuplicateKeysTrusted(body []byte) bool {
	idx := jsondoc.Scan(body)
	if !idx.Valid() {
		panic("jsonfacts: scan a validated body: not valid JSON")
	}
	return idx.Duplicate()
}

func HasDuplicateObjectKeys(body []byte) bool {
	idx := jsondoc.Scan(body)
	if !idx.Valid() {
		return hasDuplicateObjectKeysTokens(body)
	}
	return idx.Duplicate()
}

// KeyText handles key text.
func KeyText(key gjson.Result) string {
	raw := key.Raw
	if len(raw) >= 2 && raw[0] == '"' && strings.IndexByte(raw, '\\') < 0 {
		return raw[1 : len(raw)-1]
	}
	return key.String()
}

func hasDuplicateObjectKeysTokens(body []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(body))
	ok, err := scanValue(dec)
	if err != nil {
		return false
	}
	if ok {
		return true
	}
	for {
		tok, err := dec.Token()

		if errors.Is(err, io.EOF) {
			return false
		}
		if err != nil {
			return false
		}
		if _, ok := tok.(json.Delim); ok {
			return false
		}
	}
}

func scanValue(dec *json.Decoder) (bool, error) {
	tok, err := dec.Token()
	if err != nil {
		return false, err
	}
	switch value := tok.(type) {
	case json.Delim:
		switch value {
		case '{':
			seen := map[string]struct{}{}
			for dec.More() {
				keyTok, err := dec.Token()
				if err != nil {
					return false, err
				}
				key, ok := keyTok.(string)
				if !ok {
					return false, fmt.Errorf("jsonfacts: object key token %T", keyTok)
				}
				if _, exists := seen[key]; exists {
					return true, nil
				}
				seen[key] = struct{}{}
				dup, err := scanValue(dec)
				if dup || err != nil {
					return dup, err
				}
			}
			end, err := dec.Token()
			if err != nil {
				return false, err
			}
			if end != json.Delim('}') {
				return false, fmt.Errorf("jsonfacts: object not closed")
			}
		case '[':
			for dec.More() {
				dup, err := scanValue(dec)
				if dup || err != nil {
					return dup, err
				}
			}
			end, err := dec.Token()
			if err != nil {
				return false, err
			}
			if end != json.Delim(']') {
				return false, fmt.Errorf("jsonfacts: array not closed")
			}
		default:
			return false, fmt.Errorf("jsonfacts: unexpected delimiter %q", value)
		}
	}
	return false, nil
}

type MixedDuplicateError struct {
	Path  string
	Kinds []string
}

func (e *MixedDuplicateError) Error() string {
	return fmt.Sprintf("jsonfacts: duplicate member %s has values of different types (%s)", e.Path, strings.Join(e.Kinds, ", "))
}

// LastOccurrences handles last occurrences.
func LastOccurrences(body []byte) ([]byte, error) {
	if !HasDuplicateKeysTrusted(body) {
		return body, nil
	}
	return RewriteLastOccurrences(body)
}

// RewriteLastOccurrences handles rewrite last occurrences.
func RewriteLastOccurrences(body []byte) ([]byte, error) {
	value, typ, _, err := jsonparser.Get(body)
	if err != nil {
		panic(fmt.Sprintf("jsonfacts: scan a validated body: %v", err))
	}
	var out bytes.Buffer
	out.Grow(len(body))
	if err := writeLastOccurrences(&out, value, typ, ""); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

type occurrence struct {
	name    string
	value   []byte
	typ     jsonparser.ValueType
	nonNull jsonparser.ValueType
	kinds   []string
}

func writeLastOccurrences(out *bytes.Buffer, value []byte, typ jsonparser.ValueType, path string) error {
	switch typ {
	case jsonparser.Object:
		var order []*occurrence
		members := map[string]*occurrence{}
		err := jsonparser.ObjectEach(value, func(key, member []byte, memberType jsonparser.ValueType, _ int) error {
			name := string(key)
			m, seen := members[name]
			if !seen {
				m = &occurrence{name: name, nonNull: jsonparser.NotExist}
				order = append(order, m)
				members[name] = m
			}
			m.kinds = append(m.kinds, kindName(memberType))
			if memberType != jsonparser.Null {
				if m.nonNull != jsonparser.NotExist && m.nonNull != memberType {
					return &MixedDuplicateError{Path: memberPath(path, name), Kinds: m.kinds}
				}
				m.nonNull = memberType
			}
			m.value, m.typ = member, memberType
			return nil
		})
		if err != nil {
			var mixed *MixedDuplicateError
			if errors.As(err, &mixed) {
				return err
			}
			panic(fmt.Sprintf("jsonfacts: scan a validated object: %v", err))
		}
		out.WriteByte('{')
		for i, m := range order {
			if i > 0 {
				out.WriteByte(',')
			}
			quoted, err := json.Marshal(m.name)
			if err != nil {
				return err
			}
			out.Write(quoted)
			out.WriteByte(':')
			if err := writeLastOccurrences(out, m.value, m.typ, memberPath(path, m.name)); err != nil {
				return err
			}
		}
		out.WriteByte('}')
		return nil
	case jsonparser.Array:
		out.WriteByte('[')
		i := 0
		var walkErr error
		_, err := jsonparser.ArrayEach(value, func(elem []byte, elemType jsonparser.ValueType, _ int, err error) {
			if err != nil {
				panic(fmt.Sprintf("jsonfacts: scan a validated array: %v", err))
			}
			if walkErr != nil {
				return
			}
			if i > 0 {
				out.WriteByte(',')
			}
			i++
			walkErr = writeLastOccurrences(out, elem, elemType, path+"[]")
		})
		if err != nil {
			panic(fmt.Sprintf("jsonfacts: scan a validated array: %v", err))
		}
		if walkErr != nil {
			return walkErr
		}
		out.WriteByte(']')
		return nil
	case jsonparser.String:

		out.WriteByte('"')
		out.Write(value)
		out.WriteByte('"')
		return nil
	default:
		out.Write(value)
		return nil
	}
}

func memberPath(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

func kindName(t jsonparser.ValueType) string {
	switch t {
	case jsonparser.String:
		return "string"
	case jsonparser.Number:
		return "number"
	case jsonparser.Boolean:
		return "boolean"
	case jsonparser.Null:
		return "null"
	case jsonparser.Array:
		return "array"
	case jsonparser.Object:
		return "object"
	}
	return "unknown"
}
