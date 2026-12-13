// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"encoding/json"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

func catalogPaths() []catgen.Path {
	seen := map[string]catgen.Path{}
	pathType := reflect.TypeOf(catgen.Path{})
	var visit func(v reflect.Value)
	visit = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Pointer, reflect.Interface:
			if !v.IsNil() {
				visit(v.Elem())
			}
		case reflect.Slice, reflect.Array:
			for i := 0; i < v.Len(); i++ {
				visit(v.Index(i))
			}
		case reflect.Map:
			for _, k := range v.MapKeys() {
				visit(v.MapIndex(k))
			}
		case reflect.Struct:
			if v.Type() == pathType {
				p := v.Interface().(catgen.Path)
				key := p.GJSON
				for _, c := range p.Checks {
					key += "|" + c.GJSON + "=" + c.Value
				}
				seen[key] = p
				return
			}
			for i := 0; i < v.NumField(); i++ {
				if v.Type().Field(i).IsExported() {
					visit(v.Field(i))
				}
			}
		}
	}
	for _, table := range []any{catgen.Endpoints, catgen.Operations, catgen.EndpointTypes, catgen.Providers} {
		visit(reflect.ValueOf(table))
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]catgen.Path, 0, len(keys))
	for _, k := range keys {
		out = append(out, seen[k])
	}
	return out
}

var (
	pathLiteral = regexp.MustCompile(`=="([^"]*)"`)
	pathField   = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_-]*`)
)

func pathVocabulary(paths []catgen.Path) (names, literals []string) {
	nameSet, literalSet := map[string]bool{}, map[string]bool{}
	add := func(gj string) {
		for _, m := range pathLiteral.FindAllStringSubmatch(gj, -1) {
			literalSet[m[1]] = true
		}
		for _, name := range pathField.FindAllString(pathLiteral.ReplaceAllString(gj, ""), -1) {
			nameSet[name] = true
		}
	}
	for _, p := range paths {
		add(p.GJSON)
		for _, c := range p.Checks {
			add(c.GJSON)
			literalSet[c.Value] = true
		}
	}
	for n := range nameSet {
		names = append(names, n)
	}
	for l := range literalSet {
		literals = append(literals, l)
	}
	sort.Strings(names)
	sort.Strings(literals)
	return names, literals
}

func jsonValue(t *rapid.T, names, literals []string, depth int) any {
	kinds := []string{"object", "array", "string", "number", "bool", "null"}
	if depth == 0 {
		kinds = kinds[2:]
	}
	switch rapid.SampledFrom(kinds).Draw(t, "kind") {
	case "object":
		obj := map[string]any{}
		for _, name := range rapid.SliceOfN(rapid.SampledFrom(names), 0, 5).Draw(t, "keys") {
			obj[name] = jsonValue(t, names, literals, depth-1)
		}
		return obj
	case "array":
		n := rapid.IntRange(0, 3).Draw(t, "len")
		arr := make([]any, n)
		for i := range arr {
			arr[i] = jsonValue(t, names, literals, depth-1)
		}
		return arr
	case "string":
		if rapid.Bool().Draw(t, "literal") {
			return rapid.SampledFrom(literals).Draw(t, "s")
		}
		return rapid.StringN(0, 8, -1).Draw(t, "s")
	case "number":
		return rapid.IntRange(-3, 3).Draw(t, "n")
	case "bool":
		return rapid.Bool().Draw(t, "b")
	default:
		return nil
	}
}

var pathQuery = regexp.MustCompile(`^#\(([^=!<>%]+)(==|!=)"([^"]*)"\)#?$`)

func valueAlong(t *rapid.T, parts []string, names, literals []string) any {
	if len(parts) == 0 || rapid.IntRange(0, 7).Draw(t, "stray") == 0 {
		return jsonValue(t, names, literals, 2)
	}
	part, rest := parts[0], parts[1:]
	if part == "#" {
		arr := make([]any, rapid.IntRange(0, 3).Draw(t, "len"))
		for i := range arr {
			arr[i] = valueAlong(t, rest, names, literals)
		}
		return arr
	}
	if q := pathQuery.FindStringSubmatch(part); q != nil {
		arr := make([]any, rapid.IntRange(0, 3).Draw(t, "len"))
		for i := range arr {
			elem, ok := valueAlong(t, rest, names, literals).(map[string]any)
			if !ok {
				elem = map[string]any{}
			}
			value := any(q[3])
			if rapid.Bool().Draw(t, "other") {
				value = jsonValue(t, names, literals, 0)
			}
			setDotted(elem, q[1], value)
			arr[i] = elem
		}
		return arr
	}
	if index, ok := arrayIndex(part); ok {
		arr := make([]any, index+rapid.IntRange(0, 2).Draw(t, "extra"))
		for i := range arr {
			arr[i] = valueAlong(t, rest, names, literals)
		}
		return arr
	}
	obj := map[string]any{}
	for _, name := range rapid.SliceOfN(rapid.SampledFrom(names), 0, 2).Draw(t, "siblings") {
		obj[name] = jsonValue(t, names, literals, 1)
	}
	obj[strings.ReplaceAll(part, `\`, "")] = valueAlong(t, rest, names, literals)
	return obj
}

func arrayIndex(part string) (int, bool) {
	if part == "" || len(part) > 2 || strings.Trim(part, "0123456789") != "" {
		return 0, false
	}
	n := 0
	for _, c := range part {
		n = n*10 + int(c-'0')
	}
	return n, true
}

func setDotted(obj map[string]any, dotted string, value any) {
	head, tail, nested := strings.Cut(dotted, ".")
	if !nested {
		obj[head] = value
		return
	}
	sub, ok := obj[head].(map[string]any)
	if !ok {
		sub = map[string]any{}
		obj[head] = sub
	}
	setDotted(sub, tail, value)
}

func gjsonType(k jsondoc.Kind) gjson.Type {
	switch k {
	case jsondoc.String:
		return gjson.String
	case jsondoc.Number:
		return gjson.Number
	case jsondoc.True:
		return gjson.True
	case jsondoc.False:
		return gjson.False
	case jsondoc.Object, jsondoc.Array:
		return gjson.JSON
	}
	return gjson.Null
}

func TestPlainMatchesAgreeWithMatches(t *testing.T) {
	paths := catalogPaths()
	if len(paths) < 100 {
		t.Fatalf("catalog paths = %d, want the generated catalog's paths", len(paths))
	}
	var plain []catgen.Path
	for _, p := range paths {
		if IsPlainPath(p) {
			plain = append(plain, p)
			continue
		}
		if _, err := PlainMatches(jsondoc.NewTrusted([]byte(`{}`)).Root(), p); err == nil {
			t.Fatalf("PlainMatches accepted %s", p.GJSON)
		}
	}
	var queries []catgen.Path
	for _, p := range plain {
		if strings.Contains(p.GJSON, "#(") {
			queries = append(queries, p)
		}
	}
	if len(queries) == 0 {
		t.Fatal("the catalog has no plain paths with query components")
	}
	names, literals := pathVocabulary(paths)

	walked, queried := 0, 0
	rapid.Check(t, func(t *rapid.T) {
		candidates := plain
		if rapid.Bool().Draw(t, "along_query") {
			candidates = queries
		}
		along := rapid.SampledFrom(candidates).Draw(t, "path")
		root := valueAlong(t, splitGJSON(along.GJSON), names, literals)
		if obj, ok := root.(map[string]any); ok {
			for _, check := range along.Checks {
				if rapid.IntRange(0, 4).Draw(t, "check") > 0 {
					setDotted(obj, check.GJSON, check.Value)
				}
			}
		}
		raw, err := json.Marshal(root)
		if err != nil {
			t.Fatal(err)
		}
		body := string(raw)
		parsed := gjson.Parse(body)
		docRoot := jsondoc.NewTrusted(raw).Root()
		for _, p := range plain {
			got, err := PlainMatches(docRoot, p)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(p.GJSON, "#") {
				walked += len(got)
			}
			if strings.Contains(p.GJSON, "#(") {
				queried += len(got)
			}
			for _, src := range []Source{parsed, NewDoc(parsed)} {
				want := Matches(src, p)
				if len(got) != len(want) {
					t.Fatalf("%s on %s: %d matches, want %d", p.GJSON, body, len(got), len(want))
				}
				for i := range want {
					if gjsonType(got[i].Kind()) != want[i].Type || string(got[i].Raw()) != want[i].Raw {
						t.Fatalf("%s on %s: match %d = %s, want %s", p.GJSON, body, i, got[i].Raw(), want[i].Raw)
					}
				}
			}
		}
	})
	if walked == 0 || queried == 0 {
		t.Fatalf("generated documents matched %d paths through array elements and %d through queries", walked, queried)
	}
	t.Logf("matches through array elements: %d, through queries: %d", walked, queried)
}

type walkCollector struct {
	paths   []jsondoc.Path
	matches [][]jsondoc.Value
}

func (c *walkCollector) Paths() []jsondoc.Path { return c.paths }

func (c *walkCollector) Visit(path int, v jsondoc.Value) {
	c.matches[path] = append(c.matches[path], v)
}

func TestWalkAgreesWithPlainMatches(t *testing.T) {
	paths := catalogPaths()
	var plain []catgen.Path
	for _, p := range paths {
		if IsPlainPath(p) {
			plain = append(plain, p)
		}
	}
	names, literals := pathVocabulary(paths)
	rapid.Check(t, func(t *rapid.T) {
		along := rapid.SampledFrom(plain).Draw(t, "path")
		root := valueAlong(t, splitGJSON(along.GJSON), names, literals)
		if obj, ok := root.(map[string]any); ok {
			for _, check := range along.Checks {
				if rapid.IntRange(0, 4).Draw(t, "check") > 0 {
					setDotted(obj, check.GJSON, check.Value)
				}
			}
		}
		raw, err := json.Marshal(root)
		if err != nil {
			t.Fatal(err)
		}
		docRoot := jsondoc.NewTrusted(raw).Root()
		collectors := [2]*walkCollector{{}, {}}
		var owner, slot []int
		for i, p := range plain {
			walkPath, ok := PlainWalkPath(p)
			if !ok {
				t.Fatalf("PlainWalkPath rejected the plain path %s", p.GJSON)
			}
			if !PlainChecksHold(docRoot, p) {
				owner, slot = append(owner, -1), append(slot, -1)
				continue
			}
			c := collectors[i%2]
			owner, slot = append(owner, i%2), append(slot, len(c.paths))
			c.paths = append(c.paths, walkPath)
			c.matches = append(c.matches, nil)
		}
		jsondoc.Walk(docRoot, collectors[0], collectors[1])
		for i, p := range plain {
			want, err := PlainMatches(docRoot, p)
			if err != nil {
				t.Fatal(err)
			}
			var got []jsondoc.Value
			if owner[i] >= 0 {
				got = collectors[owner[i]].matches[slot[i]]
			}
			if len(got) != len(want) {
				t.Fatalf("%s on %s: walk gave %d matches, want %d", p.GJSON, raw, len(got), len(want))
			}
			for j := range want {
				gs, ge := got[j].Span()
				ws, we := want[j].Span()
				if gs != ws || ge != we || got[j].Kind() != want[j].Kind() {
					t.Fatalf("%s on %s: walk match %d = [%d,%d), want [%d,%d)", p.GJSON, raw, j, gs, ge, ws, we)
				}
			}
		}
	})
}

func TestNonEmptyViewAgreesWithNonEmpty(t *testing.T) {
	names, literals := pathVocabulary(catalogPaths())
	literals = append(literals, "", "\x00", "\"", "\\", "\n")
	rapid.Check(t, func(t *rapid.T) {
		raw, err := json.Marshal(jsonValue(t, names, literals, 3))
		if err != nil {
			t.Fatal(err)
		}
		if got, want := NonEmptyView(jsondoc.NewTrusted(raw).Root()), NonEmpty(gjson.ParseBytes(raw)); got != want {
			t.Fatalf("NonEmptyView(%s) = %v, NonEmpty = %v", raw, got, want)
		}
	})
}
