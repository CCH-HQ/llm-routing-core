// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestDocGetMatchesGJSON(t *testing.T) {
	const body = " \n" + `{"model":"m","dup":1,"messages":[{"role":"user","content":[{"type":"text","text":"hi"},{"type":"image","source":{"type":"base64"}}]},` +
		`{"role":"assistant","content":"ok"}],"dup":2,"a.b":{"c":3},"tools":[],"stream":true,"meta":{"k":"v","n":null},"3":"three",` +
		"\"system\":\"line \\\"1\\\"\\nline 2 \\u00e9\",\"n\":-1.5e3,\"mod\\u0065l2\":\"escaped name\"}\n"
	root := gjson.Parse(body)
	paths := []string{
		"model", "dup", "messages", "messages.#", "messages.0.role", "messages.#.content", "messages.#.content.#(type==\"image\")#",
		"messages.0.content.#(type==\"image\").source.type", `a\.b.c`, "a*", "mod?l", "@this", "@reverse", "model|@reverse",
		"{model,stream}", "[model,dup]", "missing", "missing.x", "meta.k", "meta.n", "meta.@keys", "tools.#", "stream", "3", "messages.1.content",
		"system", "n", "model2", "messages.0.content.1.source", "meta",
	}
	doc := NewDoc(root)
	for _, path := range paths {
		want, got := root.Get(path), doc.Get(path)
		require.Equal(t, want.Type, got.Type, path)
		require.Equal(t, want.Raw, got.Raw, path)
		require.Equal(t, want.Str, got.Str, path)
		require.Equal(t, want.Num, got.Num, path)
		require.Equal(t, want.Exists(), got.Exists(), path)
		if want.Exists() && !strings.ContainsAny(path, `#@|{}[]*?\`) {

			require.Equal(t, want.Index, got.Index, path)
			require.Equal(t, want.Indexes, got.Indexes, path)
		}
	}
	array := NewDoc(gjson.Parse(`[{"a":1},{"a":2}]`))
	require.Equal(t, gjson.Parse(`[{"a":1},{"a":2}]`).Get("#.a").Raw, array.Get("#.a").Raw)
	require.Equal(t, "1", array.Get("0.a").Raw)
}

func TestDocPathHelpersMatchResult(t *testing.T) {
	root := gjson.Parse(`{"type":"x","items":[{"v":1},{"v":2}],"name":"n"}`)
	doc := NewDoc(root)
	cases := []catgen.Path{
		{GJSON: "items.#.v"},
		{GJSON: "name", Checks: []catgen.PathCheck{{GJSON: "type", Value: "x"}}},
		{GJSON: "name", Checks: []catgen.PathCheck{{GJSON: "type", Value: "y"}}},
		{GJSON: "@this"},
	}
	for _, p := range cases {
		require.Equal(t, Get(root, p).Raw, Get(doc, p).Raw, p.GJSON)
		require.Len(t, Matches(doc, p), len(Matches(root, p)), p.GJSON)
		require.Equal(t, AnyExists(root, p), AnyExists(doc, p), p.GJSON)
		require.Equal(t, AnyNonEmpty(root, p), AnyNonEmpty(doc, p), p.GJSON)
	}
}
