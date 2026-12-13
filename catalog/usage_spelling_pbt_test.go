// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

var simpleWirePath = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)

type wireLeaf struct {
	path     string
	document bool
	literals []string
	text     bool
}

var sizeQualityValues = []string{"1024x1024", "1536x1024", "512x512", "auto", "low", "high", "hd"}

func ruleLeaves(rule *catgen.UsageRule) []wireLeaf {
	seen := map[string]int{}
	var out []wireLeaf
	add := func(o *catgen.Operand, literals []string, text bool) {
		if o == nil || o.Side != catgen.OperandSideWire || !simpleWirePath.MatchString(o.Path.Path) {
			return
		}
		key := string(o.From) + "\x00" + o.Path.Path
		if i, ok := seen[key]; ok {
			out[i].literals = append(out[i].literals, literals...)
			out[i].text = out[i].text || text
			return
		}
		seen[key] = len(out)
		out = append(out, wireLeaf{path: o.Path.Path, document: o.From == catgen.OperandFromDocument, literals: literals, text: text})
	}
	var expr func(x *catgen.Expr)
	expr = func(x *catgen.Expr) {
		if x.Ref != nil {
			add(x.Ref, nil, false)
		}
		for i := range x.Args {
			expr(&x.Args[i])
		}
	}
	var cond func(c *catgen.Condition)
	cond = func(c *catgen.Condition) {
		if c == nil {
			return
		}
		for i := range c.All {
			cond(&c.All[i])
		}
		for i := range c.Any {
			cond(&c.Any[i])
		}
		cond(c.Not)
		var literals []string
		for _, raw := range append([]json.RawMessage{c.Value}, c.Values...) {
			var s string
			if len(raw) > 0 && json.Unmarshal(raw, &s) == nil {
				literals = append(literals, s)
			}
		}
		add(c.Ref, literals, false)
	}
	for i := range rule.Fields {
		f := &rule.Fields[i]
		expr(&f.Expr)
		cond(f.When)
		for j := range f.Key {
			add(&f.Key[j], sizeQualityValues, true)
		}
	}
	return out
}

type jsonNode = any

func setPath(root map[string]jsonNode, path string, v jsonNode) {
	parts := strings.Split(path, ".")
	node := root
	for _, p := range parts[:len(parts)-1] {
		next, ok := node[p].(map[string]jsonNode)
		if !ok {
			next = map[string]jsonNode{}
			node[p] = next
		}
		node = next
	}
	if _, isObject := node[parts[len(parts)-1]].(map[string]jsonNode); !isObject {
		node[parts[len(parts)-1]] = v
	}
}

func spellInt(t *rapid.T, n int64, label string) string {
	plain := strconv.FormatInt(n, 10)
	choices := []string{plain, plain + ".0", plain + ".000", plain + "e0", plain + "E+0"}
	if n == 0 {
		choices = append(choices, "-0", "-0.0", "0e5", "0.0E-3")
	} else {
		// 7 → 70e-1
		choices = append(choices, plain+"0e-1")
		digits := strings.TrimPrefix(plain, "-")
		sign := strings.TrimSuffix(plain, digits)

		choices = append(choices,
			sign+digits[:1]+"."+digits[1:]+"0e"+strconv.Itoa(len(digits)-1),
			sign+digits[:1]+"."+digits[1:]+"0E+"+strconv.Itoa(len(digits)-1))
		if trimmed := strings.TrimRight(digits, "0"); len(trimmed) < len(digits) {
			// 1000 → 1e3
			choices = append(choices, sign+trimmed+"e"+strconv.Itoa(len(digits)-len(trimmed)))
		}
	}
	return rapid.SampledFrom(choices).Draw(t, label)
}

func renderJSON(t *rapid.T, node jsonNode, spelled bool, label string) string {
	ws := func(l string) string {
		if !spelled {
			return ""
		}
		return rapid.SampledFrom([]string{"", " ", "\n  ", "\t"}).Draw(t, l)
	}
	switch v := node.(type) {
	case map[string]jsonNode:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if spelled {
			keys = rapid.Permutation(keys).Draw(t, label+":order")
		}
		var b strings.Builder
		b.WriteString("{")
		for i, k := range keys {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(ws(label + ":ws:" + k))
			b.WriteString(strconv.Quote(k))
			b.WriteString(":" + ws(label+":ws2:"+k))
			b.WriteString(renderJSON(t, v[k], spelled, label+"."+k))
		}
		b.WriteString(ws(label+":end") + "}")
		return b.String()
	case int64:
		if spelled {
			return spellInt(t, v, label)
		}
		return strconv.FormatInt(v, 10)
	case string:
		return strconv.Quote(v)
	}
	panic(fmt.Sprintf("renderJSON: unexpected node %T", node))
}

func usageBody(t *rapid.T, rule *catgen.UsageRule, leaves []wireLeaf) map[string]jsonNode {
	doc := map[string]jsonNode{}
	root := doc
	if p := rule.Roots.Body.Path; p != "$" && p != "" {
		root = map[string]jsonNode{}
		setPath(doc, p, root)
	}
	for i, leaf := range leaves {
		label := fmt.Sprintf("leaf%d", i)
		if rapid.IntRange(0, 5).Draw(t, label+":present") == 0 {
			continue
		}
		var v jsonNode
		if leaf.text || (len(leaf.literals) > 0 && rapid.Bool().Draw(t, label+":literal")) {
			v = rapid.SampledFrom(leaf.literals).Draw(t, label+":string")
		} else {
			v = rapid.Int64Range(0, 5_000_000).Draw(t, label+":int")
		}
		if leaf.document {
			setPath(doc, leaf.path, v)
		} else {
			setPath(root, leaf.path, v)
		}
	}
	return doc
}

func TestPropertyUsageRulesIgnoreKeyOrderAndNumberSpelling(t *testing.T) {
	src := UsageSources{ModelTrait: func(string) bool { return false }}
	nonEmpty := 0
	checked := 0
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		rule := ep.Usage
		if rule == nil || rule.Free || rule.Roots.Body == nil {
			continue
		}
		leaves := ruleLeaves(rule)
		if len(leaves) == 0 {
			continue
		}
		checked++
		t.Run(ep.Key, func(t *testing.T) {
			rapid.Check(t, func(rt *rapid.T) {
				doc := usageBody(rt, rule, leaves)
				canonical := renderJSON(rt, doc, false, "canonical")
				spelled := renderJSON(rt, doc, true, "spelled")
				want, wantErr := EvaluateBody(rule, []byte(canonical), src)
				got, gotErr := EvaluateBody(rule, []byte(spelled), src)
				if (wantErr == nil) != (gotErr == nil) {
					rt.Fatalf("errors differ: canonical %v, spelled %v\ncanonical=%s\nspelled=%s", wantErr, gotErr, canonical, spelled)
				}
				if !usageEqual(want, got) {
					rt.Fatalf("usage differs\ncanonical=%s → %v %v\nspelled=%s → %v %v", canonical, want.Values, want.BySizeQuality, spelled, got.Values, got.BySizeQuality)
				}
				if !want.Empty() {
					nonEmpty++
				}
			})
		})
	}
	if checked < 20 || nonEmpty == 0 {
		t.Fatalf("checked %d endpoints, %d non-empty evaluations; the generator no longer reaches the usage rules", checked, nonEmpty)
	}
}

func usageEqual(a, b Usage) bool {
	if len(a.Values) != len(b.Values) || len(a.BySizeQuality) != len(b.BySizeQuality) {
		return false
	}
	for k, v := range a.Values {
		if w, ok := b.Values[k]; !ok || w != v {
			return false
		}
	}
	for k, v := range a.BySizeQuality {
		if w, ok := b.BySizeQuality[k]; !ok || w != v {
			return false
		}
	}
	return true
}

func TestPropertySpellIntIsExact(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		n := rapid.OneOf(rapid.Just(int64(0)), rapid.Int64Range(1, 9), rapid.Int64Range(0, 1<<40)).Draw(rt, "n")
		s := spellInt(rt, n, "spelling")
		r, ok := new(big.Rat).SetString(s)
		if !ok || !r.IsInt() || r.Num().Int64() != n {
			rt.Fatalf("%q is not the integer %d", s, n)
		}
		if !json.Valid([]byte(s)) {
			rt.Fatalf("%q is not a JSON number", s)
		}
	})
}
