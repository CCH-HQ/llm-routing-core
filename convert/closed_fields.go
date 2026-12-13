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
)

type fieldNode struct {
	members  map[string]*fieldNode
	items    *fieldNode
	values   *fieldNode
	branches []fieldBranch
}

type fieldBranch struct {
	prop, value string
	node        *fieldNode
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
				cur.branches = append(cur.branches, fieldBranch{prop: s.Name, value: s.Value, node: &fieldNode{}})
				i = len(cur.branches) - 1
			}
			cur = cur.branches[i].node
		default:
			panic(fmt.Sprintf("convert: unknown field segment kind %q", s.Kind))
		}
	}
}

var closedSchemas = sync.OnceValue(func() map[string]*fieldNode {
	cat, err := fieldsgen.Load()
	if err != nil {
		panic("convert: load the field catalog: " + err.Error())
	}
	out := map[string]*fieldNode{}
	for i := range cat.Fields {
		f := &cat.Fields[i]
		if f.Segments == nil {
			continue
		}
		key := f.Endpoint + "\x00" + string(f.Surface)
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
	root := closedSchemas()[endpoint+"\x00"+string(surface)]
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
	root := closedSchema(endpoint, fieldsgen.FieldSurfaceStream)
	if root == nil {
		return
	}
	for i := range frames {
		frames[i].Data, _ = closeJSON(root, frames[i].Data)
	}
}

func closeJSON(root *fieldNode, raw []byte) ([]byte, []string) {
	doc := gjson.ParseBytes(raw)
	if !doc.IsObject() && !doc.IsArray() {
		return raw, nil
	}
	var dropped []string
	out, changed := closeValue([]*fieldNode{root}, doc, "$", &dropped)
	if !changed {
		return raw, nil
	}
	return out, dropped
}

func closeValue(nodes []*fieldNode, v gjson.Result, path string, dropped *[]string) ([]byte, bool) {
	switch {
	case v.IsObject():
		return closeObject(nodes, v, path, dropped)
	case v.IsArray():
		var items []*fieldNode
		for _, n := range nodes {
			if n.items != nil {
				items = append(items, n.items)
			}
		}
		if len(items) == 0 {
			return []byte(v.Raw), false
		}
		var parts [][]byte
		changed := false
		v.ForEach(func(_, elem gjson.Result) bool {
			raw, c := closeValue(items, elem, path+"[]", dropped)
			parts = append(parts, raw)
			changed = changed || c
			return true
		})
		if !changed {
			return []byte(v.Raw), false
		}
		return joinJSON('[', ']', parts), true
	default:
		return []byte(v.Raw), false
	}
}

func closeObject(nodes []*fieldNode, obj gjson.Result, path string, dropped *[]string) ([]byte, bool) {
	nodes = slices.Clone(nodes)
	for i := 0; i < len(nodes); i++ {
		for _, b := range nodes[i].branches {
			if value := obj.Get(gjson.Escape(b.prop)); value.Exists() && value.String() == b.value && !slices.Contains(nodes, b.node) {
				nodes = append(nodes, b.node)
			}
		}
	}
	constrained := false
	for _, n := range nodes {
		if n.members != nil || n.values != nil {
			constrained = true
			break
		}
	}
	if !constrained {
		return []byte(obj.Raw), false
	}
	var parts [][]byte
	changed := false
	obj.ForEach(func(key, value gjson.Result) bool {
		name := key.String()
		var children []*fieldNode
		for _, n := range nodes {
			if child := n.members[name]; child != nil {
				children = append(children, child)
			}
		}
		if len(children) == 0 {
			for _, n := range nodes {
				if n.values != nil {
					children = append(children, n.values)
				}
			}
		}
		memberPath := path + "." + name
		if len(children) == 0 {
			*dropped = appendUnique(*dropped, memberPath)
			changed = true
			return true
		}
		raw, c := closeValue(children, value, memberPath, dropped)
		changed = changed || c
		part := make([]byte, 0, len(key.Raw)+1+len(raw))
		part = append(part, key.Raw...)
		part = append(part, ':')
		part = append(part, raw...)
		parts = append(parts, part)
		return true
	})
	if !changed {
		return []byte(obj.Raw), false
	}
	return joinJSON('{', '}', parts), true
}

func joinJSON(open, closing byte, parts [][]byte) []byte {
	n := 2
	for _, p := range parts {
		n += len(p) + 1
	}
	out := make([]byte, 0, n)
	out = append(out, open)
	for i, p := range parts {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, p...)
	}
	return append(out, closing)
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
