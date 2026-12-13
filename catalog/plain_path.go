// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/tidwall/gjson"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

type plainPart struct {
	name  string
	any   bool
	query *plainQuery
}

type plainQuery struct {
	path  []string
	value string
}

func (q *plainQuery) holds(item jsondoc.Value) bool {
	v := item.Path(q.path...)
	switch v.Kind() {
	case jsondoc.String:
		return v.Text().Equal(q.value)
	case jsondoc.Number:
		n, _ := strconv.ParseFloat(q.value, 64)
		return gjson.Parse(jsonview.Of(v.Raw())).Num == n
	case jsondoc.True:
		return q.value == "true"
	case jsondoc.False:
		return q.value == "false"
	}
	return false
}

var plainQueryPart = regexp.MustCompile(`^#\(([^=!<>%()"]+)==("(?:[^"\\()]|\\.)*")\)#$`)

var plainParts sync.Map

func partsOf(gj string) (parts []plainPart, ok bool) {
	if v, found := plainParts.Load(gj); found {
		parts = v.([]plainPart)
		return parts, parts != nil
	}
	raw := splitGJSON(gj)
	parts = make([]plainPart, 0, len(raw))
	for i, part := range raw {
		p, plain := plainPartOf(part, i == len(raw)-1)
		if !plain {
			parts = nil
			break
		}
		parts = append(parts, p)
	}
	plainParts.Store(gj, parts)
	return parts, parts != nil
}

func plainPartOf(part string, last bool) (plainPart, bool) {
	if part == "#" {
		return plainPart{any: true}, !last
	}
	if m := plainQueryPart.FindStringSubmatch(part); m != nil {
		path, ok := plainNames(m[1])
		literal := gjson.Parse(m[2])
		if !ok || literal.Type != gjson.String {
			return plainPart{}, false
		}
		return plainPart{query: &plainQuery{path: path, value: literal.Str}}, true
	}
	names, ok := plainNames(part)
	if !ok || len(names) != 1 {
		return plainPart{}, false
	}
	return plainPart{name: names[0]}, true
}

func plainNames(path string) ([]string, bool) {
	names := strings.Split(path, ".")
	for _, name := range names {
		head, rest, named := plainHead(name)
		if !named || rest != "" || head != name || strings.Trim(name, "0123456789") == "" {
			return nil, false
		}
	}
	return names, true
}

func IsPlainPath(p catgen.Path) bool {
	if _, ok := partsOf(p.GJSON); !ok {
		return false
	}
	for _, check := range p.Checks {
		if _, ok := checkNames(check.GJSON); !ok {
			return false
		}
	}
	return true
}

func checkNames(gj string) ([]string, bool) {
	parts, ok := partsOf(gj)
	if !ok || len(parts) == 0 {
		return nil, false
	}
	names := make([]string, len(parts))
	for i, part := range parts {
		if part.any || part.query != nil {
			return nil, false
		}
		names[i] = part.name
	}
	return names, true
}

// PlainMatches handles plain matches.
func PlainMatches(root jsondoc.Value, p catgen.Path) ([]jsondoc.Value, error) {
	parts, ok := partsOf(p.GJSON)
	if !ok || !IsPlainPath(p) {
		return nil, fmt.Errorf("catalog: path %s is not a plain path", p.Path)
	}
	for _, check := range p.Checks {
		names, _ := checkNames(check.GJSON)
		if !checkHolds(root.Path(names...), check.Value) {
			return nil, nil
		}
	}
	return plainMatches(root, parts, nil), nil
}

var plainWalkPaths sync.Map

// PlainWalkPath handles plain walk path.
func PlainWalkPath(p catgen.Path) (jsondoc.Path, bool) {
	if !IsPlainPath(p) {
		return nil, false
	}
	if v, found := plainWalkPaths.Load(p.GJSON); found {
		return v.(jsondoc.Path), true
	}
	parts, _ := partsOf(p.GJSON)
	path := make(jsondoc.Path, len(parts))
	for i, part := range parts {
		switch {
		case part.any:
			path[i] = jsondoc.AnyElementStep()
		case part.query != nil:
			path[i] = jsondoc.MatchingElementStep(part.query.holds)
		default:
			path[i] = jsondoc.MemberStep(part.name)
		}
	}
	plainWalkPaths.Store(p.GJSON, path)
	return path, true
}

func PlainChecksHold(root jsondoc.Value, p catgen.Path) bool {
	for _, check := range p.Checks {
		names, _ := checkNames(check.GJSON)
		if !checkHolds(root.Path(names...), check.Value) {
			return false
		}
	}
	return true
}

func plainMatches(v jsondoc.Value, parts []plainPart, out []jsondoc.Value) []jsondoc.Value {
	for i, part := range parts {
		switch {
		case part.any:
			for item := range v.Elements() {
				out = plainMatches(item, parts[i+1:], out)
			}
			return out
		case part.query != nil:
			for item := range v.Elements() {
				if part.query.holds(item) {
					out = plainMatches(item, parts[i+1:], out)
				}
			}
			return out
		}
		v = v.Get(part.name)
		if !v.Exists() {
			return out
		}
	}
	return append(out, v)
}

func checkHolds(v jsondoc.Value, want string) bool {
	if v.Kind() == jsondoc.String {
		return v.Text().Equal(want)
	}
	return gjson.Parse(jsonview.Of(v.Raw())).String() == want
}
