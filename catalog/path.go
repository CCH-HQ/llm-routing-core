// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"strings"
	"sync"

	"github.com/tidwall/gjson"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

// Source defines the interface for source.
type Source interface {
	Get(path string) gjson.Result
}

type Doc struct {
	root gjson.Result

	view    jsondoc.Value
	members map[string]jsondoc.Value

	start int
}

// NewDoc constructs and initializes a doc.
func NewDoc(root gjson.Result) *Doc { return &Doc{root: root} }

// NewDocOn constructs and initializes a doc on.
func NewDocOn(root gjson.Result, view jsondoc.Value) *Doc { return &Doc{root: root, view: view} }

func (d *Doc) Exists() bool { return d.root.Exists() }

// Get handles get.
func (d *Doc) Get(path string) gjson.Result {
	name, rest, ok := plainHead(path)
	if !ok || !d.root.IsObject() {
		return d.root.Get(path)
	}
	if d.members == nil {
		view := d.view
		if !view.Exists() {
			view = jsondoc.NewTrusted(jsonview.Bytes(d.root.Raw)).Root()
		}
		d.start, _ = view.Span()
		d.members = map[string]jsondoc.Value{}
		for key, value := range view.Members() {
			if _, seen := d.members[key]; !seen {
				d.members[key] = value
			}
		}
	}
	value, found := d.members[name]
	if !found {
		return gjson.Result{}
	}

	member := gjson.Parse(jsonview.Of(value.Raw()))
	start, _ := value.Span()
	member.Index = d.root.Index + start - d.start
	if rest == "" {
		return member
	}
	return member.Get(rest)
}

func plainHead(path string) (name, rest string, ok bool) {
	name, rest, _ = strings.Cut(path, ".")
	if name == "" || strings.ContainsAny(name, `*?#@|\!{}[]()=<>%,:"`) {
		return "", "", false
	}
	return name, rest, true
}

func sourceRoot(doc Source) gjson.Result {
	if d, ok := doc.(*Doc); ok {
		return d.root
	}
	return doc.(gjson.Result)
}

// Get handles get.
func Get(doc Source, p catgen.Path) gjson.Result {
	for _, check := range p.Checks {
		if doc.Get(check.GJSON).String() != check.Value {
			return gjson.Result{}
		}
	}
	if p.GJSON == "@this" {
		return sourceRoot(doc)
	}
	return doc.Get(p.GJSON)
}

var multiDepths sync.Map

func multiDepth(gj string) int {
	if strings.IndexByte(gj, '#') < 0 {
		return 0
	}
	if v, ok := multiDepths.Load(gj); ok {
		return v.(int)
	}
	depth := computeMultiDepth(gj)
	multiDepths.Store(gj, depth)
	return depth
}

func computeMultiDepth(gj string) int {
	depth := 0
	parts := splitGJSON(gj)
	for i, part := range parts {
		if part == "#" && i == len(parts)-1 {
			break
		}
		if part == "#" || (strings.HasPrefix(part, "#(") && strings.HasSuffix(part, ")#")) {
			depth++
		}
	}
	return depth
}

func splitGJSON(gj string) []string {
	var parts []string
	start, paren := 0, 0
	for i := 0; i < len(gj); i++ {
		switch gj[i] {
		case '\\':
			i++
		case '(':
			paren++
		case ')':
			paren--
		case '.':
			if paren == 0 {
				parts = append(parts, gj[start:i])
				start = i + 1
			}
		}
	}
	return append(parts, gj[start:])
}

// Matches handles matches.
func Matches(doc Source, p catgen.Path) []gjson.Result {
	res := Get(doc, p)
	if !res.Exists() {
		return nil
	}
	return flatten(res, multiDepth(p.GJSON))
}

func flatten(res gjson.Result, depth int) []gjson.Result {
	if depth == 0 {
		if !res.Exists() {
			return nil
		}
		return []gjson.Result{res}
	}
	var out []gjson.Result
	for _, item := range res.Array() {
		out = append(out, flatten(item, depth-1)...)
	}
	return out
}

// First handles first.
func First(doc Source, p catgen.Path) (gjson.Result, bool) {
	m := Matches(doc, p)
	if len(m) == 0 {
		return gjson.Result{}, false
	}
	return m[0], true
}

func AnyExists(doc Source, p catgen.Path) bool {
	return len(Matches(doc, p)) > 0
}

func AnyNonEmpty(doc Source, p catgen.Path) bool {
	for _, m := range Matches(doc, p) {
		if NonEmpty(m) {
			return true
		}
	}
	return false
}

func NonEmptyView(v jsondoc.Value) bool {
	switch v.Kind() {
	case jsondoc.String:
		return len(v.Raw()) > 2
	case jsondoc.Number, jsondoc.True:
		return true
	case jsondoc.Array:
		for item := range v.Elements() {
			if NonEmptyView(item) {
				return true
			}
		}
		return false
	case jsondoc.Object:
		for range v.Members() {
			return true
		}
	}
	return false
}

func NonEmpty(r gjson.Result) bool {
	switch r.Type {
	case gjson.String:
		return r.Str != ""
	case gjson.Number, gjson.True:
		return true
	case gjson.False, gjson.Null:
		return false
	}
	if !r.Exists() {
		return false
	}
	if r.IsArray() {
		for _, item := range r.Array() {
			if NonEmpty(item) {
				return true
			}
		}
		return false
	}
	has := false
	r.ForEach(func(_, _ gjson.Result) bool {
		has = true
		return false
	})
	return has
}

func Truthy(r gjson.Result) bool {
	switch r.Type {
	case gjson.True:
		return true
	case gjson.Number:
		return r.Num != 0
	case gjson.String:
		return r.Str != ""
	case gjson.JSON:
		return true
	}
	return false
}

// UnescapeName handles unescape name.
func UnescapeName(path string) string {
	if !strings.Contains(path, `\`) {
		return path
	}
	var b strings.Builder
	for i := 0; i < len(path); i++ {
		if path[i] == '\\' && i+1 < len(path) {
			i++
		}
		b.WriteByte(path[i])
	}
	return b.String()
}
