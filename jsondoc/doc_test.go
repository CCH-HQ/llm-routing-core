// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package jsondoc

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"
)

func genValue(t *rapid.T, depth int) string {
	kinds := []string{"null", "true", "false", "number", "string"}
	if depth < 4 {
		kinds = append(kinds, "object", "array")
	}
	switch rapid.SampledFrom(kinds).Draw(t, "kind") {
	case "null", "true", "false":
		return rapid.SampledFrom([]string{"null", "true", "false"}).Draw(t, "literal")
	case "number":
		return rapid.SampledFrom([]string{"0", "-1", "12", "3.5", "-0.25e3", "1E+2", "123456789012345678901"}).Draw(t, "number")
	case "string":
		return genString(t)
	case "object":
		n := rapid.IntRange(0, 4).Draw(t, "members")
		parts := make([]string, n)
		for i := range parts {
			key := rapid.SampledFrom([]string{`"a"`, `"b"`, `"type"`, `"text"`, `"k\"q"`, `""`}).Draw(t, "key")
			parts[i] = space(t) + key + space(t) + ":" + space(t) + genValue(t, depth+1) + space(t)
		}
		return "{" + strings.Join(parts, ",") + space(t) + "}"
	default:
		n := rapid.IntRange(0, 4).Draw(t, "elements")
		parts := make([]string, n)
		for i := range parts {
			parts[i] = space(t) + genValue(t, depth+1) + space(t)
		}
		return "[" + strings.Join(parts, ",") + space(t) + "]"
	}
}

func space(t *rapid.T) string {
	return rapid.SampledFrom([]string{"", " ", "\n\t", "  "}).Draw(t, "space")
}

func genString(t *rapid.T) string {
	pieces := []string{"a", "中文", "😀", `\n`, `\"`, `\\`, `\/`, `\t`, `中`, `😀`, `\ud83d`, `\ude00`, `\ud83dA`, `\u0000`, " ", "}", "]", ","}
	n := rapid.IntRange(0, 12).Draw(t, "pieces")
	var b strings.Builder
	b.WriteByte('"')
	for range n {
		b.WriteString(rapid.SampledFrom(pieces).Draw(t, "piece"))
	}
	b.WriteByte('"')
	return b.String()
}

type fataler interface {
	Helper()
	Fatal(args ...any)
	Fatalf(format string, args ...any)
}

func decodeString(t fataler, literal string) string {
	t.Helper()
	var s string
	if err := json.Unmarshal([]byte(literal), &s); err != nil {
		t.Fatalf("decode %s: %v", literal, err)
	}
	return s
}

func checkSame(t fataler, v Value, g gjson.Result) {
	t.Helper()
	if string(v.Raw()) != strings.TrimSpace(g.Raw) {
		t.Fatalf("raw = %q, gjson raw = %q", v.Raw(), g.Raw)
	}
	start, _ := v.Span()
	if start != g.Index {
		t.Fatalf("start = %d, gjson index = %d (%s)", start, g.Index, g.Raw)
	}
	switch {
	case g.IsObject():
		if v.Kind() != Object {
			t.Fatalf("kind = %d, want object", v.Kind())
		}
		var keys []string
		var values []gjson.Result
		g.ForEach(func(key, value gjson.Result) bool {
			keys = append(keys, decodeString(t, key.Raw))
			values = append(values, value)
			return true
		})
		i := 0
		for key, member := range v.Members() {
			if key != keys[i] {
				t.Fatalf("member %d key = %q, want %q", i, key, keys[i])
			}
			checkSame(t, member, values[i])
			i++
		}
		if i != len(keys) || v.Len() != len(keys) {
			t.Fatalf("members = %d (len %d), want %d", i, v.Len(), len(keys))
		}
		for _, key := range keys {
			first := -1
			for j, k := range keys {
				if k == key {
					first = j
					break
				}
			}
			if got := v.Get(key); string(got.Raw()) != strings.TrimSpace(values[first].Raw) {
				t.Fatalf("Get(%q) = %s, want the first member %s", key, got.Raw(), values[first].Raw)
			}
		}
	case g.IsArray():
		if v.Kind() != Array {
			t.Fatalf("kind = %d, want array", v.Kind())
		}
		elems := g.Array()
		if v.Len() != len(elems) {
			t.Fatalf("len = %d, want %d", v.Len(), len(elems))
		}
		i := 0
		for elem := range v.Elements() {
			checkSame(t, elem, elems[i])
			if got := v.Index(i); string(got.Raw()) != string(elem.Raw()) {
				t.Fatalf("Index(%d) = %s, want %s", i, got.Raw(), elem.Raw())
			}
			i++
		}
		if v.Index(len(elems)).Exists() || v.Index(-1).Exists() {
			t.Fatal("out of range index exists")
		}
	case g.Type == gjson.String:
		want := decodeString(t, g.Raw)
		text := v.Text()
		if got := text.String(); got != want {
			t.Fatalf("String = %q, want %q", got, want)
		}
		if got := string(text.AppendTo(nil)); got != want {
			t.Fatalf("AppendTo = %q, want %q", got, want)
		}
		if text.Len() != len(want) || !v.Equal(want) || v.Equal(want+"x") || !text.HasPrefix(want[:len(want)/2]) {
			t.Fatalf("Len/Equal/HasPrefix disagree with %q", want)
		}
		if len(want) > 0 && v.Equal(want[:len(want)-1]) {
			t.Fatalf("Equal accepts a shorter string than %q", want)
		}
	case g.Type == gjson.Number:
		if v.Kind() != Number {
			t.Fatalf("kind = %d, want number", v.Kind())
		}
		if f, ok := v.Float(); !ok || f != g.Float() {
			t.Fatalf("Float = %v %v, want %v", f, ok, g.Float())
		}
	case g.Type == gjson.True || g.Type == gjson.False:
		if b, ok := v.Bool(); !ok || b != g.Bool() {
			t.Fatalf("Bool = %v %v, want %v", b, ok, g.Bool())
		}
	case g.Type == gjson.Null:
		if v.Kind() != Null {
			t.Fatalf("kind = %d, want null", v.Kind())
		}
	}
}

func TestDocMatchesGJSON(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		body := space(rt) + genValue(rt, 0) + space(rt)
		doc, err := New([]byte(body))
		if err != nil {
			rt.Fatalf("New(%s): %v", body, err)
		}
		checkSame(rt, doc.Root(), gjson.Parse(body))
	})
}

func TestNewRejectsInvalidJSON(t *testing.T) {
	for _, body := range []string{"", "{", `{"a":}`, `{"a":1}x`, `"\x"`} {
		if _, err := New([]byte(body)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("New(%q) err = %v, want ErrInvalid", body, err)
		}
	}
}

func TestMissingValues(t *testing.T) {
	doc, err := New([]byte(`{"a":[1,"x"],"s":"v"}`))
	if err != nil {
		t.Fatal(err)
	}
	root := doc.Root()
	for name, v := range map[string]Value{
		"absent member":     root.Get("b"),
		"member of array":   root.Get("a").Get("x"),
		"member of string":  root.Get("s").Get("x"),
		"index of object":   root.Index(0),
		"path through miss": root.Path("b", "c"),
		"index past end":    root.Get("a").Index(2),
	} {
		if v.Exists() || v.Raw() != nil || v.Str() != "" || v.Len() != 0 {
			t.Fatalf("%s exists: %+v", name, v)
		}
	}
	if root.Path("a").Index(1).Str() != "x" {
		t.Fatal("path lookup lost the element")
	}
}

func TestTablesScannedOnce(t *testing.T) {
	long := strings.Repeat("x", 4*tableMinChildBytes)
	doc, err := New([]byte(`{"messages":[{"role":"user","content":[{"type":"text","text":"` + long + `"}]}],"model":"m","small":[1,2,3]}`))
	if err != nil {
		t.Fatal(err)
	}
	walk := func() {
		root := doc.Root()
		if root.Get("model").Str() != "m" {
			t.Fatal("model lost")
		}
		for msg := range root.Get("messages").Elements() {
			for block := range msg.Get("content").Elements() {
				if block.Get("text").Text().String() != long {
					t.Fatal("text lost")
				}
			}
		}
	}
	walk()

	if got := doc.TableScans(); got != 5 {
		t.Fatalf("first walk scanned %d containers, want 5", got)
	}
	walk()
	walk()
	if got := doc.TableScans(); got != 5 {
		t.Fatalf("later walks scanned again: %d scans", got)
	}
	small := doc.Root().Get("small")
	for range 2 {
		if small.Len() != 3 {
			t.Fatal("small container lost elements")
		}
	}
	if got := doc.TableScans(); got != 7 {
		t.Fatalf("a container of small members must be scanned on each use: %d scans", got)
	}

	if table, decided := doc.cached(small); decided || table != nil {
		t.Fatalf("small container: table %v decided %v", table, decided)
	}
}

func TestSmallContainersRecordNothing(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"messages":[`)
	for i := range 1000 {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"role":"user","content":"turn %d"}`, i)
	}
	b.WriteString(`]}`)
	doc, err := New([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	messages := doc.Root().Get("messages")
	walk := func() {
		n := 0
		for msg := range messages.Elements() {
			if msg.Get("content").Str() != fmt.Sprintf("turn %d", n) {
				t.Fatalf("message %d lost its content", n)
			}
			n++
		}
	}
	walk()
	if len(doc.tables) != 2 {
		t.Fatalf("recorded %d containers, want the root table and the messages decision", len(doc.tables))
	}
	if table, decided := doc.cached(messages); !decided || table != nil {
		t.Fatalf("messages: table %v decided %v", table, decided)
	}
	contents := func() {
		for msg := range messages.Elements() {
			_ = msg.Get("content").Raw()
		}
	}
	if allocs := testing.AllocsPerRun(10, contents); allocs > 4 {
		t.Fatalf("a walk over small messages allocated %.0f times", allocs)
	}
}

func TestEarlyStopKeepsNoPartialTable(t *testing.T) {
	long := strings.Repeat("y", 2*tableMinChildBytes)
	doc, err := New([]byte(`{"a":"` + long + `","b":"` + long + `","c":"` + long + `"}`))
	if err != nil {
		t.Fatal(err)
	}
	for key := range doc.Root().Members() {
		if key == "a" {
			break
		}
	}
	if _, decided := doc.cached(doc.Root()); decided {
		t.Fatal("an interrupted walk stored a table")
	}
	if doc.Root().Len() != 3 {
		t.Fatal("len lost members")
	}
	scans := doc.TableScans()
	var keys []string
	for key := range doc.Root().Members() {
		keys = append(keys, key)
	}
	if len(keys) != 3 || doc.TableScans() != scans {
		t.Fatalf("keys = %v, scans %d -> %d", keys, scans, doc.TableScans())
	}
}

func TestLargeArrayOfSmallValuesKeepsNoTable(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"input":[`)
	for i := range 10000 {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%d", i)
	}
	b.WriteString(`]}`)
	doc, err := New([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	input := doc.Root().Get("input")
	n := 0
	for v := range input.Elements() {
		if got, ok := v.Int(); !ok || got != int64(n) {
			t.Fatalf("element %d = %s", n, v.Raw())
		}
		n++
	}
	if table, decided := doc.cached(input); n != 10000 || !decided || table != nil {
		t.Fatalf("elements %d, table %v decided %v", n, table, decided)
	}
	if input.Index(9999).Raw() == nil || input.Len() != 10000 {
		t.Fatal("lookups on an array without a table lost elements")
	}
}

func TestFieldsMatchesGet(t *testing.T) {
	doc, err := New([]byte(`{"type":"image","source":{"data":"x"},"type":"text","text":"t\n"}`))
	if err != nil {
		t.Fatal(err)
	}
	fields := doc.Root().Fields("text", "type", "missing", "source")
	if !fields[0].Equal("t\n") || !fields[1].Equal("image") || fields[2].Exists() || !fields[3].IsObject() {
		t.Fatalf("fields = %+v", fields)
	}
	for i, name := range []string{"text", "type", "missing", "source"} {
		if got := doc.Root().Get(name); got != fields[i] {
			t.Fatalf("Fields(%s) = %+v, Get = %+v", name, fields[i], got)
		}
	}
	if got := doc.Root().Get("type"); !got.Equal("image") {
		t.Fatalf("Get(type) = %s, want the first occurrence", got.Raw())
	}
	if none := (Value{}).Fields("a"); none[0].Exists() {
		t.Fatal("fields of a missing value exist")
	}
}

func TestIterationStopsEarly(t *testing.T) {
	doc, err := New([]byte(`{"a":1,"b":2,"c":3,"list":[1,2,3]}`))
	if err != nil {
		t.Fatal(err)
	}
	for pass := range 2 {
		var keys []string
		for key := range doc.Root().Members() {
			keys = append(keys, key)
			if key == "b" {
				break
			}
		}
		count := 0
		for range doc.Root().Get("list").Elements() {
			count++
			break
		}
		if len(keys) != 2 || count != 1 {
			t.Fatalf("pass %d: keys = %v, elements = %d", pass, keys, count)
		}
		_ = doc.Root().Get("list").Len()
	}
}

func TestConcurrentReaders(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"messages":[`)
	for i := range 200 {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"role":"user","content":[{"type":"text","text":"line %d\n%s"}]}`, i, strings.Repeat("z", 2*tableMinChildBytes))
	}
	b.WriteString(`]}`)
	doc, err := New([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	walk := func() {
		i := 0
		for msg := range doc.Root().Get("messages").Elements() {
			want := fmt.Sprintf("line %d\n%s", i, strings.Repeat("z", 2*tableMinChildBytes))
			if got := msg.Get("content").Index(0).Get("text").Str(); got != want {
				t.Errorf("message %d text = %q, want %q", i, got, want)
			}
			i++
		}
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(walk)
	}
	wg.Wait()
	scans := doc.TableScans()
	walk()
	if doc.TableScans() != scans {
		t.Fatalf("a walk after the concurrent readers scanned again: %d -> %d", scans, doc.TableScans())
	}
}

func TestTextChunksAcrossBuffer(t *testing.T) {
	pieces := []string{`\n`, `😀`, "中", `中`, "abc", `\"`, `\ud83d`, "x"}
	var literal strings.Builder
	literal.WriteByte('"')
	for i := 0; literal.Len() < 5*chunkBytes; i++ {
		literal.WriteString(pieces[i%len(pieces)])
		if i%997 == 0 {
			literal.WriteString(strings.Repeat("y", chunkBytes))
		}
	}
	literal.WriteByte('"')
	doc, err := New([]byte(literal.String()))
	if err != nil {
		t.Fatal(err)
	}
	want := decodeString(t, literal.String())
	text := doc.Root().Text()
	var got strings.Builder
	chunks := 0
	text.Chunks(func(c string) bool {
		if len(c) > chunkBytes && !strings.Contains(literal.String(), c) {
			t.Fatalf("decoded chunk of %d bytes is larger than the buffer", len(c))
		}
		got.WriteString(c)
		chunks++
		return true
	})
	if got.String() != want {
		t.Fatal("chunked decoding differs from encoding/json")
	}
	if chunks < 5 || text.Len() != len(want) || !text.Equal(want) || text.Equal(want[:len(want)-1]+"z") {
		t.Fatalf("chunks = %d, Len/Equal disagree", chunks)
	}
}
