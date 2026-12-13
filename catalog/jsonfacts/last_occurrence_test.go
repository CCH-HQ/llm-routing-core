// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package jsonfacts

import (
	"encoding/json"
	"errors"
	"testing"

	"pgregory.net/rapid"
)

func TestLastOccurrences(t *testing.T) {
	cases := []struct{ in, want string }{
		{`{"a":1,"b":2}`, `{"a":1,"b":2}`},
		{`{"a":1,"b":2,"a":3}`, `{"a":3,"b":2}`},
		{`{"a":"x","a":"y\n"}`, `{"a":"y\n"}`},
		{`{"a":"x","a":null}`, `{"a":null}`},
		{`{"a":null,"a":"x"}`, `{"a":"x"}`},
		{`{"o":{"k":1,"j":2},"o":{"k":3}}`, `{"o":{"k":3}}`},
		{`[{"r":"u","r":"a"},{"r":"x"}]`, `[{"r":"a"},{"r":"x"}]`},
		{` {"s":"\"q\"","s":"<&>"} `, `{"s":"<&>"}`},

		{`{"k":{"inner":1},"k":{"inner":"two"}}`, `{"k":{"inner":"two"}}`},
	}
	for _, tc := range cases {
		got, err := LastOccurrences([]byte(tc.in))
		if err != nil {
			t.Fatalf("LastOccurrences(%s): %v", tc.in, err)
		}
		if tc.in == tc.want {
			if string(got) != tc.in {
				t.Fatalf("LastOccurrences(%s) = %s, want the body unchanged", tc.in, got)
			}
			continue
		}
		var gotV, wantV any
		if err := json.Unmarshal(got, &gotV); err != nil {
			t.Fatalf("LastOccurrences(%s) = %s: not JSON: %v", tc.in, got, err)
		}
		if err := json.Unmarshal([]byte(tc.want), &wantV); err != nil {
			t.Fatal(err)
		}
		if gotJSON, _ := json.Marshal(gotV); string(gotJSON) != mustCanonical(t, tc.want) {
			t.Fatalf("LastOccurrences(%s) = %s, want %s", tc.in, got, tc.want)
		}
		if HasDuplicateKeysTrusted(got) {
			t.Fatalf("LastOccurrences(%s) = %s still has duplicate members", tc.in, got)
		}
	}
	for in, path := range map[string]string{
		`{"model":5,"model":"x"}`:              "model",
		`{"t":[],"t":{}}`:                      "t",
		`{"m":[{"role":"user","role":1}]}`:     "m[].role",
		`{"a":{"b":true,"b":null,"b":"x"}}`:    "a.b",
		`{"a":1,"a":null,"a":2,"a":"three"}`:   "a",
		`[{"x":{"y":[{"z":1,"z":false}]}}]`:    "[].x.y[].z",
		`{"n":1.5,"n":2,"n":{"deep":"value"}}`: "n",
		`{"q":"a","q":"b","q":["c"]}`:          "q",
	} {
		_, err := LastOccurrences([]byte(in))
		var mixed *MixedDuplicateError
		if !errors.As(err, &mixed) {
			t.Fatalf("LastOccurrences(%s) err = %v, want a MixedDuplicateError", in, err)
		}
		if mixed.Path != path {
			t.Fatalf("LastOccurrences(%s) path = %s, want %s", in, mixed.Path, path)
		}
	}
}

func mustCanonical(t *testing.T, s string) string {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPropertyLastOccurrencesMatchesEncodingJSON(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		body := duplicateKeyBody(t, 4)
		got, err := LastOccurrences([]byte(body))
		var mixed *MixedDuplicateError
		if errors.As(err, &mixed) {
			t.Skip("values of different types")
		}
		if err != nil {
			t.Fatalf("LastOccurrences(%s): %v", body, err)
		}
		if !HasDuplicateKeysTrusted([]byte(body)) && string(got) != body {
			t.Fatalf("LastOccurrences(%s) = %s, want the body unchanged", body, got)
		}
		if HasDuplicateKeysTrusted(got) {
			t.Fatalf("LastOccurrences(%s) = %s still has duplicate members", body, got)
		}
		var want, have any
		if err := json.Unmarshal([]byte(body), &want); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(got, &have); err != nil {
			t.Fatalf("LastOccurrences(%s) = %s: %v", body, got, err)
		}
		w, _ := json.Marshal(want)
		h, _ := json.Marshal(have)
		if string(w) != string(h) {
			t.Fatalf("LastOccurrences(%s) = %s, want %s", body, h, w)
		}
	})
}
