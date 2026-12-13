// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package jsondoc

import (
	"fmt"
	"slices"
)

type Piece struct {
	From, To int
	Data     []byte
	// Index 允许调用方传入预先构建好的局部 JSON 结构索引（例如零拷贝包含大 base64 载荷的对象），
	// 避免把只读映射中的图片数据拼进 Go 堆再扫描。非 nil 时优先于 Data。
	Index *Index
	At    int
}

// Splice handles splice.
func (x *Index) Splice(pieces []Piece) *Index {
	if !x.valid {
		panic("jsondoc: splice an invalid document")
	}
	type item struct {
		start int32
		end   uint32
	}
	var copies []Piece
	for _, p := range pieces {
		if p.Data == nil && p.Index == nil {
			copies = append(copies, p)
		}
	}

	at := func(pos int, start bool) (int, bool) {
		i, _ := slices.BinarySearchFunc(copies, pos, func(p Piece, pos int) int {
			if start && p.To <= pos || !start && p.To < pos {
				return -1
			}
			return 1
		})
		if i == len(copies) {
			return 0, false
		}
		p := copies[i]
		if start && pos < p.From || !start && pos <= p.From {
			return 0, false
		}
		return p.At + pos - p.From, true
	}
	out := &Index{valid: true, rootObject: x.rootObject, duplicate: len(copies) > 0 && x.duplicate}
	items := make([]item, 0, len(x.starts))
	for k, s := range x.starts {
		e := x.ends[k]
		end := int(e &^ escapedEnd)
		ns, okStart := at(int(s), true)
		ne, okEnd := at(end, false)
		switch {
		case okStart && okEnd:
			items = append(items, item{start: int32(ns), end: uint32(ne) | e&escapedEnd}) // #nosec G115 -- validated or intentional usage
		case okStart || okEnd:
			panic(fmt.Sprintf("jsondoc: the span [%d,%d) crosses the edge of a spliced piece", s, end))
		}
	}
	earliestNewAt := -1
	for _, p := range pieces {
		var idx *Index
		switch {
		case p.Index != nil:
			idx = p.Index
		case p.Data != nil:
			idx = Scan(p.Data)
		default:
			continue
		}
		if !idx.valid {
			panic(fmt.Sprintf("jsondoc: the new bytes at %d are not a JSON value", p.At))
		}
		if (len(copies) == 0 || p.At < copies[0].At) && (earliestNewAt < 0 || p.At < earliestNewAt) {
			earliestNewAt = p.At
			out.rootObject = idx.rootObject
		}
		out.duplicate = out.duplicate || idx.duplicate
		for k, s := range idx.starts {
			e := idx.ends[k]
			ne := int(e&^escapedEnd) + p.At
			items = append(items, item{start: s + int32(p.At), end: uint32(ne) | e&escapedEnd}) // #nosec G115 -- validated or intentional usage
		}
	}
	slices.SortFunc(items, func(a, b item) int { return int(a.start - b.start) })
	out.starts = make([]int32, len(items))
	out.ends = make([]uint32, len(items))
	for k, it := range items {
		out.starts[k], out.ends[k] = it.start, it.end
	}
	return out
}
