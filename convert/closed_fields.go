// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"fmt"
	"slices"
	"sync"

	"github.com/tidwall/gjson"

	fieldsgen "github.com/CCH-HQ/llm-routing-core/catalog/fields/gen"
	catalog "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

type fieldNode struct {
	members  map[string]*fieldNode
	items    *fieldNode
	values   *fieldNode
	branches []fieldBranch
}

type fieldBranch struct {
	prop, escapedProp, value string
	node                     *fieldNode
}

type closedSchemaKey struct {
	endpoint string
	surface  fieldsgen.FieldSurface
}

func (n *fieldNode) insert(segs []fieldsgen.FieldSegment) {
	cur := n
	for _, s := range segs {
		switch s.Kind {
		case fieldsgen.FieldSegmentKindMember:
			if cur.members == nil {
				cur.members = map[string]*fieldNode{}
			}
			next := cur.members[s.Name]
			if next == nil {
				next = &fieldNode{}
				cur.members[s.Name] = next
			}
			cur = next
		case fieldsgen.FieldSegmentKindArray:
			if cur.items == nil {
				cur.items = &fieldNode{}
			}
			cur = cur.items
		case fieldsgen.FieldSegmentKindMap:
			if cur.values == nil {
				cur.values = &fieldNode{}
			}
			cur = cur.values
		case fieldsgen.FieldSegmentKindSelect:
			i := slices.IndexFunc(cur.branches, func(b fieldBranch) bool { return b.prop == s.Name && b.value == s.Value })
			if i < 0 {
				cur.branches = append(cur.branches, fieldBranch{prop: s.Name, escapedProp: gjson.Escape(s.Name), value: s.Value, node: &fieldNode{}})
				i = len(cur.branches) - 1
			}
			cur = cur.branches[i].node
		default:
			panic(fmt.Sprintf("convert: unknown field segment kind %q", s.Kind))
		}
	}
}

var closedSchemas = sync.OnceValue(func() map[closedSchemaKey]*fieldNode {
	entries, err := fieldsgen.LoadClosedFields()
	if err != nil {
		panic("convert: load the closed field catalog: " + err.Error())
	}
	out := map[closedSchemaKey]*fieldNode{}
	for i := range entries {
		f := &entries[i]
		if len(f.Segments) == 0 {
			continue
		}
		key := closedSchemaKey{endpoint: f.Endpoint, surface: f.Surface}
		root := out[key]
		if root == nil {
			root = &fieldNode{}
			out[key] = root
		}
		root.insert(f.Segments)
	}
	return out
})

func closedSchema(endpoint string, surface fieldsgen.FieldSurface) *fieldNode {
	idx, ok := catalog.EndpointIndex[endpoint]
	if !ok || !slices.Contains(catalog.Endpoints[idx].ClosedFields, string(surface)) {
		return nil
	}
	root := closedSchemas()[closedSchemaKey{endpoint: endpoint, surface: surface}]
	if root == nil {
		panic(fmt.Sprintf("convert: endpoint %s lists %s in x-cchp-closedFields but the field catalog has no segments for it", endpoint, surface))
	}
	return root
}

func closeWire(endpoint string, surface fieldsgen.FieldSurface, wire *structure.Wire) []structure.Warning {
	if wire.Form != nil || wire.Binary != nil {
		return nil
	}
	body, dropped := CloseBody(endpoint, surface, wire.Body)
	wire.Body = body
	return droppedWarnings(endpoint, dropped)
}

// CloseBody handles close body.
func CloseBody(endpoint string, surface fieldsgen.FieldSurface, body []byte) ([]byte, []string) {
	root := closedSchema(endpoint, surface)
	if root == nil {
		return body, nil
	}
	return closeJSON(root, body)
}

func closeFrames(endpoint string, frames []structure.Frame) {
	closeFramesWithRoot(closedSchema(endpoint, fieldsgen.FieldSurfaceStream), frames)
}

func closeFramesWithRoot(root *fieldNode, frames []structure.Frame) {
	if root == nil {
		return
	}
	for i := range frames {
		frames[i].Data, _ = closeJSON(root, frames[i].Data)
	}
}

func closeJSON(root *fieldNode, raw []byte) ([]byte, []string) {
	if len(raw) == 0 {
		return raw, nil
	}
	doc := gjson.Parse(jsonview.Of(raw))
	if !doc.IsObject() && !doc.IsArray() {
		return raw, nil
	}
	rootArr := [1]*fieldNode{root}
	if !needsClose(rootArr[:], doc) {
		return raw, nil
	}
	var dropped []string
	out := make([]byte, 0, len(raw))
	out = appendClosedValue(out, rootArr[:], doc, "$", &dropped)
	return out, dropped
}

func resolveObjectNodes(dst []*fieldNode, nodes []*fieldNode, obj gjson.Result) []*fieldNode {
	dst = append(dst[:0], nodes...)
	for i := 0; i < len(dst); i++ {
		for _, b := range dst[i].branches {
			if value := obj.Get(b.escapedProp); value.Exists() && value.String() == b.value && !slices.Contains(dst, b.node) {
				dst = append(dst, b.node)
			}
		}
	}
	return dst
}

// needsClose performs a zero-allocation read-only check for whether any field in v
// must be dropped according to nodes. For valid frames (the common path on every SSE
// chunk), this avoids cloning node slices, building JSONPath strings, or copying bytes.
func needsClose(nodes []*fieldNode, v gjson.Result) bool {
	switch {
	case v.IsObject():
		var mergedBuf [8]*fieldNode
		merged := resolveObjectNodes(mergedBuf[:0], nodes, v)
		constrained := false
		for _, n := range merged {
			if n.members != nil || n.values != nil {
				constrained = true
				break
			}
		}
		if !constrained {
			return false
		}
		dirty := false
		v.ForEach(func(key, value gjson.Result) bool {
			name := key.String()
			var childBuf [8]*fieldNode
			children := childBuf[:0]
			for _, n := range merged {
				if child := n.members[name]; child != nil {
					children = append(children, child)
				}
			}
			if len(children) == 0 {
				for _, n := range merged {
					if n.values != nil {
						children = append(children, n.values)
					}
				}
			}
			if len(children) == 0 {
				dirty = true
				return false
			}
			if (value.IsObject() || value.IsArray()) && needsClose(children, value) {
				dirty = true
				return false
			}
			return true
		})
		return dirty
	case v.IsArray():
		var itemsBuf [8]*fieldNode
		items := itemsBuf[:0]
		for _, n := range nodes {
			if n.items != nil {
				items = append(items, n.items)
			}
		}
		if len(items) == 0 {
			return false
		}
		dirty := false
		v.ForEach(func(_, elem gjson.Result) bool {
			if (elem.IsObject() || elem.IsArray()) && needsClose(items, elem) {
				dirty = true
				return false
			}
			return true
		})
		return dirty
	default:
		return false
	}
}

func appendClosedValue(dst []byte, nodes []*fieldNode, v gjson.Result, path string, dropped *[]string) []byte {
	switch {
	case v.IsObject():
		return appendClosedObject(dst, nodes, v, path, dropped)
	case v.IsArray():
		var itemsBuf [8]*fieldNode
		items := itemsBuf[:0]
		for _, n := range nodes {
			if n.items != nil {
				items = append(items, n.items)
			}
		}
		if len(items) == 0 || !needsClose(nodes, v) {
			return append(dst, v.Raw...)
		}
		dst = append(dst, '[')
		first := true
		elemPath := path + "[]"
		v.ForEach(func(_, elem gjson.Result) bool {
			if !first {
				dst = append(dst, ',')
			}
			first = false
			if (elem.IsObject() || elem.IsArray()) && needsClose(items, elem) {
				dst = appendClosedValue(dst, items, elem, elemPath, dropped)
			} else {
				dst = append(dst, elem.Raw...)
			}
			return true
		})
		return append(dst, ']')
	default:
		return append(dst, v.Raw...)
	}
}

func appendClosedObject(dst []byte, nodes []*fieldNode, obj gjson.Result, path string, dropped *[]string) []byte {
	var mergedBuf [8]*fieldNode
	merged := resolveObjectNodes(mergedBuf[:0], nodes, obj)
	constrained := false
	for _, n := range merged {
		if n.members != nil || n.values != nil {
			constrained = true
			break
		}
	}
	if !constrained {
		return append(dst, obj.Raw...)
	}
	dst = append(dst, '{')
	first := true
	obj.ForEach(func(key, value gjson.Result) bool {
		name := key.String()
		var childBuf [8]*fieldNode
		children := childBuf[:0]
		for _, n := range merged {
			if child := n.members[name]; child != nil {
				children = append(children, child)
			}
		}
		if len(children) == 0 {
			for _, n := range merged {
				if n.values != nil {
					children = append(children, n.values)
				}
			}
		}
		if len(children) == 0 {
			*dropped = appendUnique(*dropped, path+"."+name)
			return true
		}
		if !first {
			dst = append(dst, ',')
		}
		first = false
		dst = append(dst, key.Raw...)
		dst = append(dst, ':')
		if (value.IsObject() || value.IsArray()) && needsClose(children, value) {
			dst = appendClosedValue(dst, children, value, path+"."+name, dropped)
		} else {
			dst = append(dst, value.Raw...)
		}
		return true
	})
	return append(dst, '}')
}

func appendUnique(list []string, values ...string) []string {
	for _, v := range values {
		if !slices.Contains(list, v) {
			list = append(list, v)
		}
	}
	return list
}

func droppedWarnings(endpoint string, dropped []string) []structure.Warning {
	out := make([]structure.Warning, 0, len(dropped))
	for _, path := range dropped {
		out = append(out, structure.Warning{
			Type:    "unsupported",
			Feature: structure.FeatureFieldAuditLossy,
			Details: path,
			Message: "the field is not in the official schema of " + endpoint,
		})
	}
	return out
}
