package jsonfacts

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	catjsonfacts "github.com/CCH-HQ/llm-routing-core/catalog/jsonfacts"
)

var scanLeaves = []string{
	`1`, `-0`, `-12.5e+3`, `0.000001`, `true`, `false`, `null`, `""`, `"plain"`,
	`"esc \" quote"`, `"back\\slash"`, `"tail\\"`, `"\\\""`, `"é\n\t"`, `"中文😀"`, `"}]{["`, `",:"`,
}

func genScanValue(t *rapid.T, depth int) string {
	kind := rapid.IntRange(0, 5).Draw(t, "kind")
	if depth <= 0 || kind < 2 {
		return rapid.SampledFrom(scanLeaves).Draw(t, "leaf")
	}
	ws := func() string { return rapid.SampledFrom([]string{"", " ", "\n\t", "\r\n  "}).Draw(t, "ws") }
	var b strings.Builder
	n := rapid.IntRange(0, 4).Draw(t, "n")
	if kind < 4 {
		b.WriteString("[" + ws())
		for i := 0; i < n; i++ {
			if i > 0 {
				b.WriteString(ws() + "," + ws())
			}
			b.WriteString(genScanValue(t, depth-1))
		}
		b.WriteString(ws() + "]")
		return b.String()
	}
	b.WriteString("{" + ws())
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteString(ws() + "," + ws())
		}
		b.WriteString(rapid.SampledFrom([]string{`"a"`, `"A"`, `"k\"ey"`, `"k"`, `"x\\"`, `"中"`, `""`}).Draw(t, "key"))
		b.WriteString(ws() + ":" + ws())
		b.WriteString(genScanValue(t, depth-1))
	}
	b.WriteString(ws() + "}")
	return b.String()
}

func TestPropertyMemberIterMatchesGJSON(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		lead := rapid.SampledFrom([]string{"", " ", "\n "}).Draw(t, "lead")
		raw := lead + genScanValue(t, 4)
		if !gjson.Valid(raw) {
			t.Fatalf("generator produced invalid JSON: %s", raw)
		}
		v := gjson.Parse(raw)
		type pair struct{ key, value string }
		var want, got []pair
		v.ForEach(func(key, value gjson.Result) bool {
			if v.IsObject() {
				want = append(want, pair{catjsonfacts.KeyText(key), value.Raw})
			} else {
				want = append(want, pair{"", value.Raw})
			}
			return true
		})
		switch {
		case v.IsObject():
			it := newMemberIter(raw)
			for key, value, ok := it.next(); ok; key, value, ok = it.next() {
				got = append(got, pair{rawKeyText(key), value})
			}
		case v.IsArray():
			it := newElemIter(raw)
			for value, ok := it.next(); ok; value, ok = it.next() {
				got = append(got, pair{"", value})
			}
		default:
			return
		}
		if len(got) != len(want) {
			t.Fatalf("members: got %d, want %d\nraw=%s", len(got), len(want), raw)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("member %d: got %+v, want %+v\nraw=%s", i, got[i], want[i], raw)
			}
			if materialize(got[i].value).String() != gjson.Parse(want[i].value).String() {
				t.Fatalf("member %d materializes differently", i)
			}
		}
	})
}

func TestScannerTerminatesOnArbitraryInput(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		raw := rapid.StringOfN(rapid.SampledFrom([]rune(`{}[]",:\ a1n`)), 0, 40, -1).Draw(t, "raw")
		members := newMemberIter(raw)
		for steps := 0; ; steps++ {
			if _, _, ok := members.next(); !ok {
				break
			}
			if steps > len(raw) {
				t.Fatalf("member iterator does not terminate on %q", raw)
			}
		}
		elems := newElemIter(raw)
		for steps := 0; ; steps++ {
			if _, ok := elems.next(); !ok {
				break
			}
			if steps > len(raw) {
				t.Fatalf("element iterator does not terminate on %q", raw)
			}
		}
		_ = checkRawKind(raw, "f", KindStringSlice)
		_ = checkRawKind(raw, "f", KindStringMap)
	})
}

func TestCheckRawKindMatchesTypedReaders(t *testing.T) {
	cases := []struct {
		raw  string
		kind FieldKind
		ok   bool
	}{
		{``, KindString, true},
		{`null`, KindInt, true},
		{`"x"`, KindString, true},
		{`1`, KindString, false},
		{`true`, KindBool, true},
		{`"true"`, KindBool, false},
		{`-0`, KindInt, true},
		{`1.0`, KindInt, false},
		{`1e3`, KindInt, false},
		{`9223372036854775808`, KindInt, false},
		{`1e3`, KindFloat, true},
		{`"1"`, KindFloat, false},
		{`{}`, KindObject, true},
		{`[]`, KindObject, false},
		{`[]`, KindArray, true},
		{`["a",null]`, KindStringSlice, true},
		{`["a",1]`, KindStringSlice, false},
		{`{"a":"b","c":null}`, KindStringMap, true},
		{`{"a":{}}`, KindStringMap, false},
		{`"x"`, KindAny, true},
	}
	for _, tc := range cases {
		err := checkRawKind(tc.raw, "f", tc.kind)
		if (err == nil) != tc.ok {
			t.Errorf("checkRawKind(%q, %v) err=%v, want ok=%v", tc.raw, tc.kind, err, tc.ok)
		}
	}
}

func TestMalformedRawKeyAndLiteralTextDoNotPanic(t *testing.T) {
	if got := rawKeyText(`"unterminated`); got != "unterminated" {
		t.Fatalf("rawKeyText(unterminated) = %q, want %q", got, "unterminated")
	}
	spec := Names("model")
	for _, raw := range []string{
		`{"model":"gpt\q"}`,
		`{"model":"gpt\u12"}`,
		`{"model":"unterminated`,
	} {
		f := Collect(gjson.Parse(raw), spec)
		txt := f.Text("model")
		_ = txt.String()
		_ = txt.Head(0)
		_ = txt.Head(-3)
	}
}
