// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package jsondoc provides a SIMD-friendly single-pass structural JSON scanner and zero-copy value navigator.
package jsondoc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"math"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/buger/jsonparser"

	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

type Kind uint8

const (
	Missing Kind = iota
	Null
	False
	True
	Number
	String
	Object
	Array
)

// ErrInvalid indicates invalid.
var ErrInvalid = errors.New("jsondoc: invalid JSON")

const tableMinChildBytes = 128

const tableProbeEntries = 32

type Doc struct {
	raw  []byte
	root Value

	idxOnce sync.Once
	idx     *Index

	mu sync.Mutex

	tables map[int32]*table

	escapedKeys  []string
	escapedIndex map[string]int32

	scans atomic.Int64
}

type table struct {
	entries []entry
}

type entry struct {
	start, end       int32
	keyStart, keyEnd int32
	kind             Kind
	esc              bool
}

// New handles new.
func New(raw []byte) (*Doc, error) {
	if !json.Valid(raw) {
		return nil, ErrInvalid
	}
	return NewTrusted(raw), nil
}

// NewTrusted constructs and initializes a trusted.
func NewTrusted(raw []byte) *Doc {
	return newDoc(raw)
}

// NewIndexed constructs and initializes a indexed.
func NewIndexed(raw []byte, idx *Index) *Doc {
	if !idx.Valid() {
		panic("jsondoc: index of an invalid document")
	}
	d := newDoc(raw)
	d.idxOnce.Do(func() { d.idx = idx })
	return d
}

func newDoc(raw []byte) *Doc {
	if len(raw) > math.MaxInt32 {
		panic(fmt.Sprintf("jsondoc: document of %d bytes is larger than %d", len(raw), math.MaxInt32))
	}
	observeIndex(raw)
	d := &Doc{raw: raw}
	start := 0
	for start < len(raw) && isSpace(raw[start]) {
		start++
	}
	end := len(raw)
	for end > start && isSpace(raw[end-1]) {
		end--
	}
	if start < end {
		d.root = d.value(start, end)
	}
	return d
}

// Bytes handles bytes.
func (d *Doc) Bytes() []byte { return d.raw }

// Root handles root.
func (d *Doc) Root() Value { return d.root }

// TableScans handles table scans.
func (d *Doc) TableScans() int64 { return d.scans.Load() }

// Index handles index.
func (d *Doc) Index() *Index { return d.index() }

func (d *Doc) index() *Index {
	d.idxOnce.Do(func() {
		idx := Scan(d.raw)
		if !idx.Valid() {
			panic("jsondoc: a trusted document is not valid JSON")
		}
		d.idx = idx
	})
	return d.idx
}

func (d *Doc) value(start, end int) Value {
	v := Value{doc: d, start: start, end: end, kind: kindOf(d.raw[start])}
	if v.kind == String && end-start >= 2 {
		v.esc = bytes.IndexByte(d.raw[start+1:end-1], '\\') >= 0
	}
	return v
}

func kindOf(first byte) Kind {
	switch first {
	case '{':
		return Object
	case '[':
		return Array
	case '"':
		return String
	case 't':
		return True
	case 'f':
		return False
	case 'n':
		return Null
	default:
		return Number
	}
}

// RawKind handles raw kind.
func RawKind(raw string) Kind {
	if raw == "" {
		return Missing
	}
	return kindOf(raw[0])
}

func (d *Doc) cached(v Value) (t *table, decided bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	t, decided = d.tables[int32(v.start)] // #nosec G115 -- validated or intentional usage
	return t, decided
}

func (d *Doc) store(v Value, entries []entry) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.tables == nil {
		d.tables = make(map[int32]*table)
	}
	key := int32(v.start) // #nosec G115 -- validated or intentional usage
	if _, ok := d.tables[key]; ok {
		return
	}
	if entries == nil {
		d.tables[key] = nil
		return
	}
	d.tables[key] = &table{entries: entries}
}

func keeps(v Value, n int) bool {
	return v.end-v.start >= tableMinChildBytes*n
}

func (d *Doc) iterate(v Value, yield func(entry) bool) {
	if v.end-v.start < tableMinChildBytes {
		d.each(v, yield)
		return
	}
	t, decided := d.cached(v)
	switch {
	case t != nil:
		for _, e := range t.entries {
			if !yield(e) {
				return
			}
		}
		return
	case decided:
		d.each(v, yield)
		return
	}
	var probe [tableProbeEntries]entry
	var recorded []entry
	n := 0
	recording, complete := true, true
	d.each(v, func(e entry) bool {
		if recording {
			switch {
			case n < tableProbeEntries:
				probe[n] = e
			case n == tableProbeEntries:
				recorded = append(append(make([]entry, 0, 2*tableProbeEntries), probe[:]...), e)
			default:
				recorded = append(recorded, e)
			}
			n++
			if n >= tableProbeEntries && int(e.end)-v.start < tableMinChildBytes*n {
				recording, recorded = false, nil
			}
		}
		if !yield(e) {
			complete = false
			return false
		}
		return true
	})
	switch {
	case !recording:
		d.store(v, nil)
	case !complete || n == 0 || !keeps(v, n):
	case n <= tableProbeEntries:
		d.store(v, slices.Clone(probe[:n]))
	default:
		d.store(v, recorded)
	}
}

func (d *Doc) each(v Value, yield func(entry) bool) {
	d.scans.Add(1)
	idx := d.index()
	raw := d.raw
	i := skipSpace(raw, v.start+1)
	if raw[i] == '}' || raw[i] == ']' {
		return
	}
	cursor := -1
	var keyBuf [64]byte
	for {
		var keyStart, keyEnd int32
		if v.kind == Object {
			end, escaped := quotedEnd(raw, i)
			if escaped {
				decoded, err := jsonparser.Unescape(raw[i+1:end-1], keyBuf[:])
				if err != nil {
					panic(fmt.Sprintf("jsondoc: unescape the member name at %d: %v", i, err))
				}
				keyStart, keyEnd = -1, d.escapedKey(decoded)
			} else {
				keyStart, keyEnd = int32(i+1), int32(end-1) // #nosec G115 -- validated or intentional usage
			}
			i = skipSpace(raw, end)
			i = skipSpace(raw, i+1) // ':'
		}
		e := d.member(idx, i, &cursor)
		e.keyStart, e.keyEnd = keyStart, keyEnd
		if !yield(e) {
			return
		}
		i = skipSpace(raw, int(e.end))
		if raw[i] != ',' {
			return
		}
		i = skipSpace(raw, i+1)
	}
}

func (x *Index) spanFrom(start int, cursor *int) (end int, escaped, ok bool) {
	starts := x.starts
	n := len(starts)
	if n == 0 {
		return 0, false, false
	}
	target := int32(start) // #nosec G115 -- validated or intentional usage
	c := *cursor
	if c < 0 {
		pos, found := slices.BinarySearch(starts, target)
		if found {
			*cursor = pos + 1
			e := x.ends[pos]
			return int(e &^ escapedEnd), e&escapedEnd != 0, true
		}
		*cursor = pos
		return 0, false, false
	}
	if c >= n {
		return 0, false, false
	}
	s := starts[c]
	if s > target {
		return 0, false, false
	}
	if s == target {
		*cursor = c + 1
		e := x.ends[c]
		return int(e &^ escapedEnd), e&escapedEnd != 0, true
	}
	// Galloping advance from monotonic cursor c.
	lo := c + 1
	step := 1
	for lo+step < n && starts[lo+step] < target {
		lo += step
		step <<= 1
	}
	hi := min(lo+step+1, n)
	rel, found := slices.BinarySearch(starts[lo:hi], target)
	pos := lo + rel
	if found {
		*cursor = pos + 1
		e := x.ends[pos]
		return int(e &^ escapedEnd), e&escapedEnd != 0, true
	}
	*cursor = pos
	return 0, false, false
}

func (d *Doc) member(idx *Index, i int, cursor *int) entry {
	raw := d.raw
	e := entry{start: int32(i), kind: kindOf(raw[i])} // #nosec G115 -- validated or intentional usage
	var end int
	switch e.kind {
	case Object, Array:
		spanEnd, _, ok := idx.spanFrom(i, cursor)
		if !ok {
			panic(fmt.Sprintf("jsondoc: the container at %d is not in the structural index", i))
		}
		end = spanEnd
	case String:
		var ok bool
		if end, e.esc, ok = idx.spanFrom(i, cursor); !ok {
			end, e.esc = quotedEnd(raw, i)
		}
	case True, Null:
		end = i + 4
	case False:
		end = i + 5
	default:
		end = numberEnd(raw, i)
	}
	e.end = int32(end) // #nosec G115 -- validated or intentional usage
	return e
}

func numberEnd(raw []byte, i int) int {
	for i < len(raw) {
		switch c := raw[i]; {
		case c >= '0' && c <= '9', c == '-', c == '+', c == '.', c == 'e', c == 'E':
			i++
		default:
			return i
		}
	}
	return i
}

func skipSpace(raw []byte, i int) int {
	for i < len(raw) && isSpace(raw[i]) {
		i++
	}
	return i
}

func (d *Doc) escapedKey(key []byte) int32 {
	d.mu.Lock()
	defer d.mu.Unlock()
	if i, ok := d.escapedIndex[string(key)]; ok {
		return i
	}
	if d.escapedIndex == nil {
		d.escapedIndex = make(map[string]int32)
	}
	i := int32(len(d.escapedKeys)) // #nosec G115 -- validated or intentional usage
	d.escapedKeys = append(d.escapedKeys, string(key))
	d.escapedIndex[d.escapedKeys[i]] = i
	return i
}

func (d *Doc) key(e entry) string {
	if e.keyStart >= 0 {
		return jsonview.Of(d.raw[e.keyStart:e.keyEnd])
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.escapedKeys[e.keyEnd]
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

type Value struct {
	doc   *Doc
	start int
	end   int
	kind  Kind
	esc   bool
}

// Kind handles kind.
func (v Value) Kind() Kind { return v.kind }

func (v Value) Exists() bool { return v.kind != Missing }

func (v Value) IsObject() bool { return v.kind == Object }

func (v Value) IsArray() bool { return v.kind == Array }

func (v Value) IsString() bool { return v.kind == String }

// Raw handles raw.
func (v Value) Raw() []byte {
	if v.kind == Missing {
		return nil
	}
	return v.doc.raw[v.start:v.end:v.end]
}

// Span handles span.
func (v Value) Span() (start, end int) { return v.start, v.end }

// Doc handles doc.
func (v Value) Doc() *Doc { return v.doc }

// Get handles get.
func (v Value) Get(key string) Value {
	if v.kind != Object {
		return Value{}
	}
	found := Value{}
	v.doc.lookup(v, func(e entry) bool {
		if v.doc.key(e) == key {
			found = v.child(e)
			return false
		}
		return true
	})
	return found
}

func (d *Doc) lookup(v Value, visit func(entry) bool) {
	if v.end-v.start < tableMinChildBytes {
		d.each(v, visit)
		return
	}
	t, decided := d.cached(v)
	switch {
	case t != nil:
		for _, e := range t.entries {
			if !visit(e) {
				return
			}
		}
	case decided:
		d.each(v, visit)
	default:
		active := true
		d.iterate(v, func(e entry) bool {
			active = active && visit(e)
			return true
		})
	}
}

// Fields handles fields.
func (v Value) Fields(names ...string) []Value {
	out := make([]Value, len(names))
	found := 0
	for key, value := range v.Members() {
		for i, name := range names {
			if !out[i].Exists() && key == name {
				out[i] = value
				found++
			}
		}
		if found == len(names) {
			break
		}
	}
	return out
}

// Path handles path.
func (v Value) Path(keys ...string) Value {
	for _, key := range keys {
		v = v.Get(key)
	}
	return v
}

// Index handles index.
func (v Value) Index(i int) Value {
	if v.kind != Array || i < 0 {
		return Value{}
	}
	found, n := Value{}, 0
	v.doc.lookup(v, func(e entry) bool {
		if n == i {
			found = v.child(e)
			return false
		}
		n++
		return true
	})
	return found
}

// Len handles len.
func (v Value) Len() int {
	if v.kind != Array && v.kind != Object {
		return 0
	}
	n := 0
	v.doc.lookup(v, func(entry) bool {
		n++
		return true
	})
	return n
}

// Members handles members.
func (v Value) Members() iter.Seq2[string, Value] {
	return func(yield func(string, Value) bool) {
		if v.kind != Object {
			return
		}
		v.doc.iterate(v, func(e entry) bool { return yield(v.doc.key(e), v.child(e)) })
	}
}

// Elements handles elements.
func (v Value) Elements() iter.Seq[Value] {
	return func(yield func(Value) bool) {
		if v.kind != Array {
			return
		}
		v.doc.iterate(v, func(e entry) bool { return yield(v.child(e)) })
	}
}

func (v Value) child(e entry) Value {
	return Value{doc: v.doc, start: int(e.start), end: int(e.end), kind: e.kind, esc: e.esc}
}

// Text handles text.
func (v Value) Text() Text {
	if v.kind != String {
		return Text{}
	}
	return Text{s: jsonview.Of(v.doc.raw[v.start+1 : v.end-1]), escaped: v.esc}
}

// Str handles str.
func (v Value) Str() string {
	return v.Text().String()
}

func (v Value) Equal(s string) bool {
	return v.kind == String && v.Text().Equal(s)
}

// Int handles int.
func (v Value) Int() (n int64, ok bool) {
	if v.kind != Number {
		return 0, false
	}
	n, err := jsonparser.ParseInt(v.Raw())
	return n, err == nil
}

// Float handles float.
func (v Value) Float() (f float64, ok bool) {
	if v.kind != Number {
		return 0, false
	}
	f, err := jsonparser.ParseFloat(v.Raw())
	return f, err == nil
}

func (v Value) Bool() (b, ok bool) {
	switch v.kind {
	case True:
		return true, true
	case False:
		return false, true
	default:
		return false, false
	}
}
