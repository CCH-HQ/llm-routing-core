// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"errors"
	"reflect"
	"strconv"
	"strings"
	"unsafe"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type wireTree struct {
	root *jnode

	body []byte
}

type jnode struct {
	raw   []byte
	split bool
	array bool
	keys  []string
	kids  []*jnode
	dirty bool

	compact      bool
	unsplittable bool
}

var errDescend = errors.New("structure: path descends into a scalar")

func newWireTree(body []byte) *wireTree {
	return &wireTree{root: &jnode{raw: body}, body: body}
}

func (n *jnode) bytes() []byte {
	if !n.dirty {
		return n.raw
	}
	size := 2
	for i, k := range n.kids {
		size += len(k.bytes()) + 1
		if !n.array {
			size += len(n.keys[i]) + 3
		}
	}
	out := make([]byte, 0, size)
	if n.array {
		out = append(out, '[')
	} else {
		out = append(out, '{')
	}
	for i, k := range n.kids {
		if i > 0 {
			out = append(out, ',')
		}
		if !n.array {
			out = append(out, '"')
			out = append(out, n.keys[i]...)
			out = append(out, '"', ':')
		}
		out = append(out, k.raw...)
	}
	if n.array {
		out = append(out, ']')
	} else {
		out = append(out, '}')
	}
	n.raw, n.dirty = out, false
	return out
}

func (n *jnode) memberSpans() ([]MemberSpan, bool) {
	if !n.split || !n.compact || n.array || n.dirty {
		return nil, false
	}
	spans := make([]MemberSpan, len(n.kids))
	offset := 1
	for i, k := range n.kids {
		if i > 0 {
			offset++
		}
		offset += len(n.keys[i]) + 3
		spans[i] = MemberSpan{Key: n.keys[i], Start: offset, End: offset + len(k.raw)}
		offset += len(k.raw)
	}
	if offset+1 != len(n.raw) {
		return nil, false
	}
	return spans, true
}

func (n *jnode) trySplit() bool {
	if n.split {
		return true
	}
	if n.unsplittable {
		return false
	}
	raw := n.raw
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if raw[0] != '{' && raw[0] != '[' {
		n.unsplittable = true
		return false
	}

	root := gjson.Parse(unsafe.String(unsafe.SliceData(raw), len(raw)))
	array := raw[0] == '['
	var keys []string
	var kids []*jnode
	index := map[string]bool{}
	size, ok := 2, true
	root.ForEach(func(k, v gjson.Result) bool {
		if !array {
			key := k.Str
			if k.Raw != `"`+key+`"` || !plainKey(key) || index[key] {
				ok = false
				return false
			}
			index[key] = true
			keys = append(keys, strings.Clone(key))
			size += len(k.Raw) + 1
		}
		kids = append(kids, &jnode{raw: subslice(raw, v.Raw)})
		size += len(v.Raw)
		return true
	})
	if len(kids) > 1 {
		size += len(kids) - 1
	}
	if !ok {
		n.unsplittable = true
		return false
	}
	n.raw, n.split, n.array, n.keys, n.kids = raw, true, array, keys, kids
	n.compact = size == len(raw)
	return true
}

func (n *jnode) writable() bool {
	return n.trySplit() && n.compact
}

func (n *jnode) child(seg string) int {
	if n.array {
		i, err := strconv.Atoi(seg)
		if err != nil || i < 0 || i >= len(n.kids) || strconv.Itoa(i) != seg {
			return -1
		}
		return i
	}
	for i, k := range n.keys {
		if k == seg {
			return i
		}
	}
	return -1
}

func (n *jnode) get(segs []string, rest string) gjson.Result {
	if len(segs) == 0 {
		if rest == "" {
			return gjson.ParseBytes(n.bytes())
		}
		return gjson.GetBytes(n.bytes(), rest)
	}
	if n.split {
		if i := n.child(segs[0]); i >= 0 {
			return n.kids[i].get(segs[1:], rest)
		}
		if !n.array && plainKey(segs[0]) {
			return gjson.Result{}
		}
	}
	path := strings.Join(segs, ".")
	if rest != "" {
		path += "." + rest
	}
	return gjson.GetBytes(n.bytes(), path)
}

func readSegments(path string) (segs []string, rest string, ok bool) {
	if path == "" || strings.ContainsRune(path, '\\') || strings.ContainsAny(path[:1], "@[{#!|.") {
		return nil, "", false
	}
	for path != "" {
		end := strings.IndexByte(path, '.')
		seg := path
		if end >= 0 {
			seg = path[:end]
		}
		if seg == "" || strings.ContainsAny(seg, "*?|#@!:[{") {
			return segs, path, len(segs) > 0
		}
		segs = append(segs, seg)
		if end < 0 {
			return segs, "", true
		}
		path = path[end+1:]
	}
	return segs, "", true
}

func (n *jnode) set(segs []string, raw []byte) error {
	if len(segs) == 0 {
		*n = jnode{raw: raw}
		return nil
	}
	if !n.writable() {
		if len(n.raw) > 0 && n.raw[0] != '{' && n.raw[0] != '[' {
			return errDescend
		}
		return n.local(segs, raw)
	}
	seg := segs[0]
	if !n.array && !plainKey(seg) {
		return n.local(segs, raw)
	}
	i := n.child(seg)
	switch {
	case i >= 0:
		if err := n.kids[i].set(segs[1:], raw); err != nil {
			if !errors.Is(err, errDescend) {
				return err
			}
			return n.local(segs, raw)
		}
	case n.array:

		return n.local(segs, raw)
	default:
		built := raw
		if len(segs) > 1 {

			doc, err := sjson.SetRawBytes([]byte("{}"), strings.Join(segs, "."), raw)
			if err != nil {
				return err
			}
			built = []byte(gjson.GetBytes(doc, seg).Raw)
		}
		n.keys = append(n.keys, seg)
		n.kids = append(n.kids, &jnode{raw: built})
	}
	n.dirty = true
	return nil
}

func (n *jnode) local(segs []string, raw []byte) error {
	doc := n.bytes()
	if len(doc) == 0 {
		doc = []byte("{}")
	}
	out, err := sjson.SetRawBytes(doc, strings.Join(segs, "."), raw)
	if err != nil {
		return err
	}
	*n = jnode{raw: out}
	return nil
}

func (n *jnode) remove(segs []string) error {
	if !n.writable() {
		if len(n.raw) > 0 && n.raw[0] != '{' && n.raw[0] != '[' {
			return errDescend
		}
		return n.localDelete(segs)
	}
	seg := segs[0]
	if n.array || !plainKey(seg) {
		return n.localDelete(segs)
	}
	i := n.child(seg)
	switch {
	case i < 0:
		return nil
	case len(segs) == 1:
		n.keys = append(n.keys[:i], n.keys[i+1:]...)
		n.kids = append(n.kids[:i], n.kids[i+1:]...)
	default:
		if err := n.kids[i].remove(segs[1:]); err != nil {
			if !errors.Is(err, errDescend) {
				return err
			}
			return n.localDelete(segs)
		}
	}
	n.dirty = true
	return nil
}

func (n *jnode) localDelete(segs []string) error {
	doc := n.bytes()
	if len(doc) == 0 {
		return nil
	}
	out, err := sjson.DeleteBytes(doc, strings.Join(segs, "."))
	if err != nil {
		return err
	}
	*n = jnode{raw: out}
	return nil
}

func segments(path string) ([]string, bool) {
	if path == "" || strings.ContainsAny(path, "\\*?|#@!:[{") {
		return nil, false
	}
	segs := strings.Split(path, ".")
	for _, s := range segs {
		if s == "" {
			return nil, false
		}
	}
	return segs, true
}

func subslice(doc []byte, raw string) []byte {
	if len(raw) == 0 {
		return nil
	}
	start := uintptr(unsafe.Pointer(unsafe.StringData(raw))) - uintptr(unsafe.Pointer(unsafe.SliceData(doc)))
	if start <= uintptr(len(doc)) && uintptr(len(raw)) <= uintptr(len(doc))-start {
		return doc[start : start+uintptr(len(raw)) : start+uintptr(len(raw))]
	}
	return []byte(raw)
}

func plainKey(key string) bool {
	if key == "" {
		return false
	}
	digits := true
	for i := 0; i < len(key); i++ {
		c := key[i]
		switch {
		case c >= '0' && c <= '9':
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '_', c == '$':
			digits = false
		case c == '-' && i > 0:
			digits = false
		default:
			return false
		}
	}
	return !digits
}

func sjsonValue(v any) ([]byte, error) {
	if raw, ok, err := encodedValue(v); ok {
		return raw, err
	}
	doc, err := sjson.SetBytes([]byte("{}"), "v", v)
	if err != nil {
		return nil, err
	}
	return []byte(gjson.GetBytes(doc, "v").Raw), nil
}

func encodedValue(v any) (raw []byte, ok bool, err error) {
	switch v.(type) {
	case nil, string, []byte, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return nil, false, nil
	}
	if reflect.TypeOf(v).PkgPath() == "github.com/tidwall/sjson" {
		return nil, false, nil
	}
	raw, err = MarshalRaw(v)
	return raw, true, err
}
