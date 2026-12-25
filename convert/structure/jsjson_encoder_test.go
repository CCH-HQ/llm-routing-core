// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"testing"

	"github.com/tidwall/gjson"
)

func stdJSMarshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	out := bytes.TrimSuffix(b.Bytes(), []byte("\n"))
	out = bytes.ReplaceAll(out, []byte(` `), []byte(" "))
	out = bytes.ReplaceAll(out, []byte(` `), []byte(" "))
	return out, nil
}

func TestJSMarshalMatchesEncodingJSON(t *testing.T) {
	values := []any{
		0.1, 1.0, 0.0, math.Copysign(0, -1), 1e20, 1e21, 1e-6, 1e-7, 123456789012345678.0, 3.14159265358979, -2.5e-10, math.MaxFloat64, math.SmallestNonzeroFloat64,
		float32(0.1), int64(math.MaxInt64), uint64(math.MaxUint64), -42,
		"plain", "<a>&b</a>", "line\u2028sep\u2029x", "tab\tnew\nquote\"back\\", "bs\bff\f", "bad\xffutf8\xc3", "中文😀", "",
		map[string]any{"b": 1, "a": []any{"<", 2.5, nil, true}, "c": map[string]int{"z": 1, "y": 2}},
		Object{{Key: "z", Value: 1}, {Key: "a", Value: "<x>"}, {Key: "g", Value: gjson.Parse(`{"k":"a<b"}`)}, {Key: "m", Value: Object{{Key: "k", Value: 0.5}}}},
		json.RawMessage(nil),
		json.RawMessage{},
		json.RawMessage(`{ "spaced" : [1, 2 , {"x":"<y>"}] }`),
		[]json.RawMessage{json.RawMessage(`{"a": 1}`), json.RawMessage(`"<"`)},
		struct {
			A string          `json:"a"`
			B *int            `json:"b,omitempty"`
			C json.RawMessage `json:"c,omitempty"`
		}{A: "<&>", C: json.RawMessage(` [ 1 ] `)},
	}
	for i, v := range values {
		want, werr := stdJSMarshal(v)
		got, gerr := jsMarshal(v)
		if (werr != nil) != (gerr != nil) {
			t.Fatalf("value %d (%#v): error %v, want %v", i, v, gerr, werr)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("value %d (%#v):\n got %s\nwant %s", i, v, got, want)
		}
	}
}

func TestMarshalRawMatchesEncodingJSON(t *testing.T) {
	values := []any{
		0.1, 0.0, math.Copysign(0, -1), 1e20, 1e21, 1e-6, 1e-7, 123456789012345678.0, math.MaxFloat64, float32(0.1), uint64(math.MaxUint64),
		"<a>&b</a>", "line sep x", "tab\tnew\nquote\"back\\", "bad\xffutf8\xc3", "中文😀", "",
		map[string]any{"b": 1, "a": []any{"<", 2.5, nil, true}, "c": map[string]int{"z": 1, "y": 2}},
		Object{{Key: "z", Value: 1}, {Key: "a", Value: "<x> "}},
		json.RawMessage(`{ "spaced" : [1, 2 , {"x":"<y>"}] }`),
		json.RawMessage("\"raw\xffbad\""),
		struct {
			A string          `json:"a"`
			C json.RawMessage `json:"c,omitempty"`
		}{A: "<&>\xfe", C: json.RawMessage(` [ 1 ] `)},
	}
	if out, err := MarshalPrompt("<a>&b</a>\u2028", 0); err != nil || string(out) != "\"<a>&b</a>\u2028\"" {
		t.Fatalf("MarshalPrompt escaped HTML characters: %s (%v)", out, err)
	}
	if out, err := MarshalPrompt(`literal \u2028 and \u2029 plus actual `+"\u2028\u2029", 0); err != nil ||
		string(out) != `"literal \\u2028 and \\u2029 plus actual `+"\u2028\u2029"+`"` {
		t.Fatalf("MarshalPrompt mishandled escaped vs literal line separators: %s (%v)", out, err)
	}
	for _, extra := range []any{
		"bs\bff\f",
		Object{{Key: "x", Value: gjson.Parse(`"a<b"`)}},
		gjson.Parse(`"a<b"`),
		json.RawMessage(nil),
		json.RawMessage{},
	} {
		want, werr := json.Marshal(extra)
		got, gerr := MarshalRaw(extra)
		if (werr != nil) != (gerr != nil) {
			t.Fatalf("extra (%#v): MarshalRaw error %v, want %v", extra, gerr, werr)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("extra (%#v): MarshalRaw\n got %s\nwant %s", extra, got, want)
		}
	}
	for i, v := range values {
		want, werr := json.Marshal(v)
		got, gerr := MarshalRaw(v)
		if (werr != nil) != (gerr != nil) {
			t.Fatalf("value %d (%#v): MarshalRaw error %v, want %v", i, v, gerr, werr)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("value %d (%#v): MarshalRaw\n got %s\nwant %s", i, v, got, want)
		}
		if _, ok := v.(json.RawMessage); ok {
			v = json.RawMessage(want)
		}
		if werr == nil && i != len(values)-1 {
			trusted, err := MarshalTrusted(v)
			if err != nil || !bytes.Equal(trusted, want) {
				t.Errorf("value %d (%#v): MarshalTrusted\n got %s (%v)\nwant %s", i, v, trusted, err, want)
			}
			prompt, err := MarshalPrompt(v, 0)
			var a, b any
			if err != nil || json.Unmarshal(prompt, &a) != nil || json.Unmarshal(want, &b) != nil || !reflect.DeepEqual(a, b) {
				t.Errorf("value %d (%#v): MarshalPrompt is not the same JSON value\n got %s (%v)\nwant %s", i, v, prompt, err, want)
			}

		}
	}
}
