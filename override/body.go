// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package override

import (
	"bytes"
	"fmt"
	"io"
)

// Edit replaces byte range [Start, End) of a JSON payload with Data.
type Edit struct {
	Start int
	End   int
	Data  []byte
}

// ValueSpan records the byte offsets [Start, End) of a top-level JSON field value.
type ValueSpan struct {
	Start int
	End   int
}

// Body abstracts an immutable or piece-table JSON payload so override engines
// can inspect and splice fields without copying entire large request bodies.
type Body interface {
	Len() int
	At(i int) byte
	Slice(start, end int) []byte
	NewReader() io.Reader
	Apply(edits []Edit) (Body, error)
}

// TopLevelIndex is an optional Body extension exposing precomputed top-level
// object member spans so override mutations skip full-document scanning.
type TopLevelIndex interface {
	TopLevelFields() (map[string][]ValueSpan, bool)
}

// BytesBody implements Body over a contiguous []byte slice.
type BytesBody struct {
	raw []byte
}

// NewBytesBody wraps raw as an immutable Body. Apply returns a new BytesBody
// without mutating raw in place.
func NewBytesBody(raw []byte) *BytesBody {
	return &BytesBody{raw: raw}
}

// Bytes returns the underlying byte slice.
func (b *BytesBody) Bytes() []byte {
	if b == nil {
		return nil
	}
	return b.raw
}

func (b *BytesBody) Len() int             { return len(b.raw) }
func (b *BytesBody) At(i int) byte        { return b.raw[i] }
func (b *BytesBody) NewReader() io.Reader { return bytes.NewReader(b.raw) }

func (b *BytesBody) Slice(start, end int) []byte {
	if start == end {
		return []byte{}
	}
	return b.raw[start:end:end]
}

// Apply applies non-overlapping sorted edits [Start, End) and returns a new BytesBody.
func (b *BytesBody) Apply(edits []Edit) (Body, error) {
	if len(edits) == 0 {
		return b, nil
	}
	delta := 0
	prev := 0
	for _, e := range edits {
		if e.Start < prev || e.End < e.Start || e.End > len(b.raw) {
			return nil, fmt.Errorf("override: invalid edit span [%d, %d) for body length %d", e.Start, e.End, len(b.raw))
		}
		delta += len(e.Data) - (e.End - e.Start)
		prev = e.End
	}
	out := make([]byte, 0, len(b.raw)+delta)
	cursor := 0
	for _, e := range edits {
		out = append(out, b.raw[cursor:e.Start]...)
		out = append(out, e.Data...)
		cursor = e.End
	}
	out = append(out, b.raw[cursor:]...)
	return &BytesBody{raw: out}, nil
}
