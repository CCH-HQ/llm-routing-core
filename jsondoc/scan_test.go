// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package jsondoc

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/buger/jsonparser"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

type scanInput struct {
	name string
	body []byte
}

var (
	largeOnce sync.Once
	largeVal  []scanInput
)

func wireFixtures(_ testing.TB) []scanInput { return nil }

func largeBodies() []scanInput {
	largeOnce.Do(func() {
		var sb strings.Builder
		sb.WriteString(`{"model":"claude-sonnet-4-5","messages":[`)
		for i := range 120 {
			if i > 0 {
				sb.WriteByte(',')
			}
			fmt.Fprintf(&sb, `{"role":"user","content":"line %d\n\"quoted\" %s"}`, i, strings.Repeat("x", 1500))
		}
		sb.WriteString(`]}`)
		largeVal = []scanInput{{name: "synthetic200KiB", body: []byte(sb.String())}}
	})
	return largeVal
}

func edgeInputs() []scanInput {
	var out []scanInput
	add := func(s string) { out = append(out, scanInput{name: fmt.Sprintf("edge%d", len(out)), body: []byte(s)}) }
	for _, s := range []string{
		`{"a":1,"a":2}`, `{"x":[{"k":1},{"k":2,"k":3}]}`, `{"x":{"y":{"z":1,"z\/":2}}}`, `{"a\/b":1,"a/b":2}`,
		`[{"a":1},{"a":1}]`, `{"a":{"b":1},"b":{"a":1}}`, `{"a":1,"a":2}`, `{"😀":1,"😀":2}`,
		`{"\ud83d":1,"�":2}`, `{}`, `[]`, ` {} `, `{"":1,"":2}`, `[1,]`, `{"a":1,}`, `{,}`, `[,1]`, `{"a" 1}`,
		`{"a":}`, `-`, `-0`, `01`, `1.`, `1.5e`, `1E+5`, `-0.25e-3`, `tru`, `true`, `nul`, `"\u12"`, `"\u12G4"`,
		`"\x"`, "\"\x7f\"", "\"\x1f\"", `"`, `""`, ` `, ``, `[[[[[]]]]]`, `[[[[[]]]]`, `{"a":[}`, `{"a":1}}`,
		`{"a":1} x`, "{\"a\":1}\n", `"` + strings.Repeat("x", 300) + `"`, `"` + strings.Repeat(`\n`, 200) + `"`,
	} {
		add(s)
	}
	var many strings.Builder
	many.WriteByte('{')
	for k := range 40 {
		fmt.Fprintf(&many, `"k%d":%d,`, k, k)
	}
	add(many.String() + `"k39":0}`)
	add(many.String() + `"k40":0}`)
	for pad := range 40 {
		for _, tail := range []string{`\n"`, `é"`, `\q"`, "\x01\"", `"`, `\"x"`, `\\"`, `\u12"`, `é"`} {
			add(`{"k":"` + strings.Repeat("a", pad) + tail + `}`)
		}
	}
	return out
}

var interestingBytes = []byte{'"', '\\', '{', '}', '[', ']', ',', ':', ' ', 0x00, 0x1f, 0x7f, 0xc3, 0xff, 'e', 'E', '-', '+', '.', '0', '1', 'n', 't', 'u', '/'}

func mutate(r *rand.Rand, body []byte) []byte {
	out := append([]byte(nil), body...)
	if len(out) == 0 {
		return out
	}
	pos := r.IntN(len(out))
	switch r.IntN(4) {
	case 0:
		return out[:pos]
	case 1:
		out[pos] = interestingBytes[r.IntN(len(interestingBytes))]
		return out
	case 2:
		return slices.Insert(out, pos, interestingBytes[r.IntN(len(interestingBytes))])
	default:
		return slices.Delete(out, pos, pos+1)
	}
}

var errStop = fmt.Errorf("stop")

func parserDuplicate(tb testing.TB, value []byte, typ jsonparser.ValueType) bool {
	switch typ {
	case jsonparser.Object:
		seen := map[string]bool{}
		dup := false
		err := jsonparser.ObjectEach(value, func(key, member []byte, memberType jsonparser.ValueType, _ int) error {
			name := string(key)
			if seen[name] || parserDuplicate(tb, member, memberType) {
				dup = true
				return errStop
			}
			seen[name] = true
			return nil
		})
		if err != nil && err != errStop {
			tb.Fatalf("jsonparser object: %v", err)
		}
		return dup
	case jsonparser.Array:
		dup := false
		_, err := jsonparser.ArrayEach(value, func(elem []byte, elemType jsonparser.ValueType, _ int, err error) {
			if err != nil {
				tb.Fatalf("jsonparser array: %v", err)
			}
			dup = dup || parserDuplicate(tb, elem, elemType)
		})
		if err != nil {
			tb.Fatalf("jsonparser array: %v", err)
		}
		return dup
	}
	return false
}

func hasDuplicateKeys(tb testing.TB, body []byte) bool {
	value, typ, _, err := jsonparser.Get(body)
	if err != nil {
		tb.Fatalf("jsonparser: %v", err)
	}
	return parserDuplicate(tb, value, typ)
}

func TestFusedScanAgreement(t *testing.T) {
	inputs := append(append(slices.Clone(wireFixtures(t)), largeBodies()...), edgeInputs()...)
	r := rand.New(rand.NewPCG(3, 4))
	cases, valid := 0, 0
	for _, in := range inputs {
		n := 200
		if len(in.body) > 1<<20 {
			n = 10
		} else if testing.Short() {
			n = 20
		}
		for k := -1; k < n; k++ {
			c := in.body
			if k >= 0 {
				c = mutate(r, in.body)
			}
			cases++
			idx := Scan(c)
			if want := gjson.ValidBytes(c); idx.Valid() != want {
				t.Fatalf("%s mutation %d: Valid() = %v, gjson.ValidBytes = %v on %.120q", in.name, k, idx.Valid(), want, c)
			}
			if !idx.Valid() {
				if idx.Duplicate() || idx.RootObject() || idx.Spans() != 0 {
					t.Fatalf("%s mutation %d: an invalid document reports facts", in.name, k)
				}
				continue
			}
			valid++
			if want := hasDuplicateKeys(t, c); idx.Duplicate() != want {
				t.Fatalf("%s mutation %d: Duplicate() = %v, jsonfacts = %v on %.120q", in.name, k, idx.Duplicate(), want, c)
			}
			root := gjson.ParseBytes(c)
			if idx.RootObject() != root.IsObject() {
				t.Fatalf("%s mutation %d: RootObject() = %v, gjson = %v", in.name, k, idx.RootObject(), root.IsObject())
			}
			if !root.IsObject() {
				continue
			}
			var want [][2]int
			root.ForEach(func(_, v gjson.Result) bool {
				want = append(want, [2]int{v.Index, v.Index + len(v.Raw)})
				return true
			})
			var got [][2]int
			for _, v := range NewIndexed(c, idx).Root().Members() {
				start, end := v.Span()
				got = append(got, [2]int{start, end})
			}
			if !slices.Equal(got, want) {
				t.Fatalf("%s mutation %d: root member spans %v, gjson %v", in.name, k, got, want)
			}
		}
	}
	t.Logf("cases=%d valid=%d", cases, valid)
}

type parserMember struct {
	key        string
	start, end int
	kind       Kind
}

func parserKind(t jsonparser.ValueType) Kind {
	switch t {
	case jsonparser.Object:
		return Object
	case jsonparser.Array:
		return Array
	case jsonparser.String:
		return String
	case jsonparser.Number:
		return Number
	case jsonparser.Null:
		return Null
	case jsonparser.Boolean:
		return True
	}
	return Missing
}

func parserMembers(tb testing.TB, raw []byte, start, end int, object bool) []parserMember {
	tb.Helper()
	data := raw[start:end]
	var out []parserMember
	if object {
		err := jsonparser.ObjectEach(data, func(key, value []byte, typ jsonparser.ValueType, offset int) error {
			e := start + offset
			s := e - len(value)
			if typ == jsonparser.String {
				s -= 2
			}
			name := string(key)
			if jsonview.Within(data, key) {
				name = jsonview.Of(key)
			}
			out = append(out, parserMember{key: name, start: s, end: e, kind: parserKind(typ)})
			return nil
		})
		if err != nil {
			tb.Fatalf("jsonparser object at %d: %v", start, err)
		}
		return out
	}
	_, err := jsonparser.ArrayEach(data, func(value []byte, typ jsonparser.ValueType, offset int, err error) {
		if err != nil {
			tb.Fatalf("jsonparser array at %d: %v", start, err)
		}
		e := start + offset + len(value)
		s := e - len(value)
		if typ == jsonparser.String {
			s -= 2
		}
		out = append(out, parserMember{start: s, end: e, kind: parserKind(typ)})
	})
	if err != nil {
		tb.Fatalf("jsonparser array at %d: %v", start, err)
	}
	return out
}

func TestSkipIndexMatchesParser(t *testing.T) {
	inputs := append(append(slices.Clone(wireFixtures(t)), largeBodies()...), edgeInputs()...)
	containers := 0
	for _, in := range inputs {
		idx := Scan(in.body)
		if !idx.Valid() {
			continue
		}
		doc := NewIndexed(in.body, idx)
		var wantSpans [][2]int
		var walk func(v Value)
		walk = func(v Value) {
			start, end := v.Span()
			switch v.Kind() {
			case Object, Array:
				containers++
				wantSpans = append(wantSpans, [2]int{start, end})
				want := parserMembers(t, in.body, start, end, v.Kind() == Object)
				var got []parserMember
				var children []Value
				if v.Kind() == Object {
					for key, member := range v.Members() {
						s, e := member.Span()
						got = append(got, parserMember{key: key, start: s, end: e, kind: kindForCompare(member.Kind())})
						children = append(children, member)
					}
				} else {
					for item := range v.Elements() {
						s, e := item.Span()
						got = append(got, parserMember{start: s, end: e, kind: kindForCompare(item.Kind())})
						children = append(children, item)
					}
				}
				if !slices.Equal(got, want) {
					t.Fatalf("%s: container at %d: members %+v, jsonparser %+v", in.name, start, got, want)
				}
				for _, c := range children {
					walk(c)
				}
			case String:
				if end-start >= skipStringBytes {
					wantSpans = append(wantSpans, [2]int{start, end})
				}
				spanEnd, escaped, ok := idx.span(start)
				if ok != (end-start >= skipStringBytes) || (ok && spanEnd != end) {
					t.Fatalf("%s: string at %d: span (%d, %v), want end %d recorded=%v", in.name, start, spanEnd, ok, end, end-start >= skipStringBytes)
				}
				if ok && escaped != strings.Contains(string(in.body[start+1:end-1]), `\`) {
					t.Fatalf("%s: string at %d: escaped flag %v", in.name, start, escaped)
				}
			}
		}
		walk(doc.Root())
		slices.SortFunc(wantSpans, func(a, b [2]int) int { return a[0] - b[0] })
		if len(wantSpans) != idx.Spans() {
			t.Fatalf("%s: skip table has %d spans, want %d", in.name, idx.Spans(), len(wantSpans))
		}
		for k, s := range wantSpans {
			if int(idx.starts[k]) != s[0] || int(idx.ends[k]&^escapedEnd) != s[1] {
				t.Fatalf("%s: skip table entry %d = [%d,%d), want %v", in.name, k, idx.starts[k], idx.ends[k]&^escapedEnd, s)
			}
		}
	}
	t.Logf("containers=%d", containers)
}

func kindForCompare(k Kind) Kind {
	if k == False {
		return True
	}
	return k
}

func TestNewTrustedScansOnce(t *testing.T) {
	body := largeBodies()[0].body
	doc := NewTrusted(body)
	if doc.idx != nil {
		t.Fatal("NewTrusted scanned before the first walk")
	}
	n := 0
	for range doc.Root().Get("messages").Elements() {
		n++
	}
	first := doc.idx
	for range doc.Root().Members() {
	}
	if first == nil || doc.idx != first || n == 0 {
		t.Fatalf("index after walks = %p then %p, %d messages", first, doc.idx, n)
	}
	idx := Scan(body)
	indexed := NewIndexed(body, idx)
	if got := indexed.Root().Get("messages").Len(); got != n || indexed.idx != idx {
		t.Fatalf("NewIndexed: %d messages, index reused %v", got, indexed.idx == idx)
	}
}

func TestNewIndexedRejectsInvalidIndex(t *testing.T) {
	mustPanic := func(name string, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Fatalf("%s did not panic", name)
			}
		}()
		f()
	}
	mustPanic("NewIndexed", func() { NewIndexed([]byte(`{"a":`), Scan([]byte(`{"a":`))) })
	mustPanic("NewTrusted walk", func() {
		for range NewTrusted([]byte(`{"a":"x` + "\x01" + `"}`)).Root().Members() {
		}
	})
}

func BenchmarkScan(b *testing.B) {
	for _, in := range largeBodies() {
		b.Run(in.name+"/scan", func(b *testing.B) {
			b.SetBytes(int64(len(in.body)))
			b.ReportAllocs()
			for b.Loop() {
				if !Scan(in.body).Valid() {
					b.Fatal("invalid")
				}
			}
		})
		b.Run(in.name+"/gjson_valid_and_duplicates", func(b *testing.B) {
			b.SetBytes(int64(len(in.body)))
			b.ReportAllocs()
			for b.Loop() {
				if !gjson.ValidBytes(in.body) || hasDuplicateKeys(b, in.body) {
					b.Fatal("unexpected")
				}
			}
		})
	}
}

func fullWalk(v Value) int {
	n := 1
	switch v.Kind() {
	case Object:
		for _, m := range v.Members() {
			n += fullWalk(m)
		}
	case Array:
		for e := range v.Elements() {
			n += fullWalk(e)
		}
	}
	return n
}

func BenchmarkDocWalk(b *testing.B) {
	for _, in := range largeBodies() {
		idx := Scan(in.body)
		b.Run(in.name+"/first_walk_indexed", func(b *testing.B) {
			b.SetBytes(int64(len(in.body)))
			b.ReportAllocs()
			for b.Loop() {
				fullWalk(NewIndexed(in.body, idx).Root())
			}
		})
		b.Run(in.name+"/first_walk_trusted", func(b *testing.B) {
			b.SetBytes(int64(len(in.body)))
			b.ReportAllocs()
			for b.Loop() {
				fullWalk(NewTrusted(in.body).Root())
			}
		})
	}
}
