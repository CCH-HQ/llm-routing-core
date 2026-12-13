// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package requestfacts

import (
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

type BodyMatches struct {
	root jsondoc.Value

	index   map[string]int
	matches [][]jsondoc.Value
	walk    []jsondoc.Path
	slots   []int
}

// NewBodyMatches constructs and initializes a body matches.
func NewBodyMatches(ep *catgen.Endpoint, source catgen.RequestFeatureSource, root jsondoc.Value) *BodyMatches {
	m := &BodyMatches{root: root, index: map[string]int{}}
	for i := range ep.RequestFeatures {
		f := &ep.RequestFeatures[i]
		if f.Source != source {
			continue
		}
		for _, p := range f.Paths {
			m.add(p)
		}
	}
	return m
}

func (m *BodyMatches) add(p catgen.Path) {
	key := pathKey(p)
	if _, ok := m.index[key]; ok {
		return
	}
	walkPath, ok := catalog.PlainWalkPath(p)
	if !ok {
		return
	}
	slot := len(m.matches)
	m.index[key] = slot
	m.matches = append(m.matches, nil)
	if catalog.PlainChecksHold(m.root, p) {
		m.walk = append(m.walk, walkPath)
		m.slots = append(m.slots, slot)
	}
}

// Paths handles paths.
func (m *BodyMatches) Paths() []jsondoc.Path { return m.walk }

// Visit handles visit.
func (m *BodyMatches) Visit(path int, v jsondoc.Value) {
	slot := m.slots[path]
	m.matches[slot] = append(m.matches[slot], v)
}

func pathKey(p catgen.Path) string {
	if len(p.Checks) == 0 {
		return p.GJSON
	}
	var b strings.Builder
	b.WriteString(p.GJSON)
	for _, c := range p.Checks {
		b.WriteByte(0)
		b.WriteString(c.GJSON)
		b.WriteByte(0)
		b.WriteString(c.Value)
	}
	return b.String()
}

func (m *BodyMatches) of(p catgen.Path) ([]jsondoc.Value, error) {
	if slot, ok := m.index[pathKey(p)]; ok {
		return m.matches[slot], nil
	}
	return catalog.PlainMatches(m.root, p)
}

func (m *BodyMatches) all(doc catalog.Source, p catgen.Path) []gjson.Result {
	if !catalog.IsPlainPath(p) {
		return catalog.Matches(doc, p)
	}
	matches, err := m.of(p)
	if err != nil {
		panic("requestfacts: a plain path has no matches: " + err.Error())
	}
	out := make([]gjson.Result, len(matches))
	for i, v := range matches {
		out[i] = gjsonOf(v)
	}
	return out
}

func (m *BodyMatches) first(doc catalog.Source, p catgen.Path) (gjson.Result, bool) {
	if !catalog.IsPlainPath(p) {
		return catalog.First(doc, p)
	}
	matches, err := m.of(p)
	if err != nil {
		panic("requestfacts: a plain path has no matches: " + err.Error())
	}
	if len(matches) == 0 {
		return gjson.Result{}, false
	}
	return gjsonOf(matches[0]), true
}

func gjsonOf(v jsondoc.Value) gjson.Result {
	r := gjson.Parse(jsonview.Of(v.Raw()))
	r.Index, _ = v.Span()
	return r
}
