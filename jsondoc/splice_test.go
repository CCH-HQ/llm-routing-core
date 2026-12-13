// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package jsondoc

import (
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func genItem(t *rapid.T) string {
	if rapid.IntRange(0, 4).Draw(t, "long") == 0 {
		return `"` + strings.Repeat(`x\"中`, rapid.IntRange(60, 120).Draw(t, "repeat")) + `"`
	}
	return genValue(t, 1)
}

func TestSpliceMatchesScan(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		head := `{"model":` + genValue(t, 2) + `,` + space(t) + `"input"` + space(t) + `:` + space(t)
		tail := space(t) + `,"tools":` + genValue(t, 2) + `,"text":` + genItem(t) + `}`
		items := rapid.SliceOfN(rapid.Custom(genItem), 0, 8).Draw(t, "items")
		old := head + "[" + strings.Join(items, ",") + "]" + tail
		x := Scan([]byte(old))
		if !x.Valid() {
			t.Fatalf("generated an invalid document %q", old)
		}
		arrayStart := len(head)
		arrayEnd := len(old) - len(tail)

		pieces := []Piece{{From: 0, To: arrayStart + 1, At: 0}}
		var b strings.Builder
		b.WriteString(old[:arrayStart+1])
		from := arrayStart + 1
		kept := 0
		for i, item := range items {
			if i > 0 {
				from++
			}
			switch rapid.IntRange(0, 2).Draw(t, "fate") {
			case 0:
			case 1:
				if kept > 0 {
					b.WriteByte(',')
				}
				value := genItem(t)
				pieces = append(pieces, Piece{Data: []byte(value), At: b.Len()})
				b.WriteString(value)
				kept++
			default:
				if kept > 0 {
					b.WriteByte(',')
				}
				pieces = append(pieces, Piece{From: from, To: from + len(item), At: b.Len()})
				b.WriteString(item)
				kept++
			}
			from += len(item)
		}
		pieces = append(pieces, Piece{From: arrayEnd - 1, To: len(old), At: b.Len()})
		b.WriteString(old[arrayEnd-1:])
		next := b.String()
		want := Scan([]byte(next))
		if !want.Valid() {
			t.Fatalf("spliced an invalid document %q", next)
		}
		got := x.Splice(pieces)
		if got.Valid() != want.Valid() || got.RootObject() != want.RootObject() {
			t.Fatalf("validity or root type differ on %q", next)
		}
		if want.Duplicate() && !got.Duplicate() {
			t.Fatalf("the spliced index misses a duplicate member on %q", next)
		}
		if !slices.Equal(got.starts, want.starts) || !slices.Equal(got.ends, want.ends) {
			t.Fatalf("skip table of %q\n got %v %v\nwant %v %v", next, got.starts, got.ends, want.starts, want.ends)
		}
	})
}

func TestSpliceRejectsCrossingSpans(t *testing.T) {
	x := Scan([]byte(`{"a":[1,{"b":2}],"c":3}`))
	defer func() {
		if recover() == nil {
			t.Fatal("a piece that cuts the object at 8 must panic")
		}
	}()
	x.Splice([]Piece{{From: 0, To: 10, At: 0}})
}

// TestSplicePrecomputedIndex 验证通过 Piece.Index 零拷贝接入局部对象索引（如外部链接图片转内联对象替换）
// 后，整份文档的跳过表与从头重新 Scan 的结果逐位一致。
func TestSplicePrecomputedIndex(t *testing.T) {
	old := `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"image","source":{"type":"url","url":"https://example.com/a.png"},"cache_control":{"type":"ephemeral"}}]}]}`
	x := Scan([]byte(old))
	if !x.Valid() {
		t.Fatalf("invalid old doc")
	}
	srcStart := strings.Index(old, `{"type":"url"`)
	srcEnd := strings.Index(old[srcStart:], `}`) + srcStart + 1

	for _, payloadLen := range []int{16, 254, 256, 4096} {
		payload := strings.Repeat("A", payloadLen)
		prefix := `{"type":"base64","media_type":"image/jpeg","data":"`
		suffix := `"}`

		// 构造零拷贝拉伸局部索引：占位最多 256 字节，再拉伸到 payloadLen。
		placeholder := 0
		if payloadLen+2 >= 256 {
			placeholder = 256
		}
		skel := prefix + strings.Repeat("A", placeholder) + suffix
		subIdx := Scan([]byte(skel))
		if !subIdx.Valid() {
			t.Fatalf("invalid skel for len=%d", payloadLen)
		}
		if payloadLen != placeholder {
			subIdx = subIdx.Splice([]Piece{
				{From: 0, To: len(prefix), At: 0},
				{From: len(prefix) + placeholder, To: len(skel), At: len(prefix) + payloadLen},
			})
		}

		next := old[:srcStart] + prefix + payload + suffix + old[srcEnd:]
		want := Scan([]byte(next))
		got := x.Splice([]Piece{
			{From: 0, To: srcStart, At: 0},
			{Index: subIdx, At: srcStart},
			{From: srcEnd, To: len(old), At: srcStart + len(prefix) + payloadLen + len(suffix)},
		})

		if !got.Valid() || got.RootObject() != want.RootObject() {
			t.Fatalf("len=%d: validity/root mismatch", payloadLen)
		}
		if !slices.Equal(got.starts, want.starts) || !slices.Equal(got.ends, want.ends) {
			t.Fatalf("len=%d: skip table mismatch\n got %v %v\nwant %v %v", payloadLen, got.starts, got.ends, want.starts, want.ends)
		}
	}
}
