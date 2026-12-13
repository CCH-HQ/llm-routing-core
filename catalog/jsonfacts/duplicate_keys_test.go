// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package jsonfacts

import (
	"bytes"
	"fmt"
	"testing"

	"pgregory.net/rapid"
)

func TestHasDuplicateKeysTrustedMatchesBodyScan(t *testing.T) {
	for _, body := range []string{
		`{"a":1,"a":2}`,
		`{"a":{"b":1,"b":2}}`,
		`[{"a":1},{"a":1}]`,
		`{"a":1,"A":2}`,
		`{"a":[1,{"c":1}],"b":"a"}`,
		` {"a":"x\"y","b":{"c":[{"d":1,"d":2}]}}`,
		`"s"`, `1`, `null`, `[]`, `{}`,
	} {
		if got, want := HasDuplicateKeysTrusted([]byte(body)), HasDuplicateObjectKeys([]byte(body)); got != want {
			t.Errorf("HasDuplicateKeysTrusted(%s) = %v, want %v", body, got, want)
		}
	}
}

func referenceHasDuplicateObjectKeys(body []byte) bool { return hasDuplicateObjectKeysTokens(body) }

func duplicateKeyBody(t *rapid.T, depth int) string {
	switch kind := rapid.IntRange(0, 6).Draw(t, "kind"); {
	case depth <= 0 || kind < 2:
		return rapid.SampledFrom([]string{`1`, `"s"`, `null`, `true`, `"\u0061"`, `-0.5e3`}).Draw(t, "leaf")
	case kind < 4:
		n := rapid.IntRange(0, 3).Draw(t, "n")
		var b bytes.Buffer
		b.WriteByte('[')
		for i := 0; i < n; i++ {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(duplicateKeyBody(t, depth-1))
		}
		b.WriteByte(']')
		return b.String()
	default:
		n := rapid.IntRange(0, 5).Draw(t, "fields")
		var b bytes.Buffer
		b.WriteByte('{')
		for i := 0; i < n; i++ {
			if i > 0 {
				b.WriteByte(',')
			}
			if rapid.IntRange(0, 4).Draw(t, "escapedKey") == 0 {

				b.WriteByte('"')
				for _, r := range rapid.SliceOfN(rapid.SampledFrom([]rune{0xd800, 0xdbff, 0xdc00, 0xfffd, 0x61}), 1, 2).Draw(t, "escapedRunes") {
					fmt.Fprintf(&b, `\u%04x`, r)
				}
				b.WriteString(`":0,`)
			}

			b.WriteString(rapid.SampledFrom([]string{`"a"`, `"b"`, `"\u0061"`, `"A"`, `"a\/b"`, `"a/b"`, `"é"`, `"\u00e9"`}).Draw(t, "key"))
			b.WriteString(rapid.SampledFrom([]string{`:`, ` : `}).Draw(t, "colon"))
			b.WriteString(duplicateKeyBody(t, depth-1))
		}
		b.WriteByte('}')
		return b.String()
	}
}

func TestPropertyHasDuplicateObjectKeysMatchesTokenScanner(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		body := duplicateKeyBody(t, 4)
		if rapid.IntRange(0, 9).Draw(t, "trailing") == 0 {
			body += rapid.SampledFrom([]string{` `, ` 1`, ` {"a":1,"a":2}`, `x`}).Draw(t, "suffix")
		}
		if got, want := HasDuplicateObjectKeys([]byte(body)), referenceHasDuplicateObjectKeys([]byte(body)); got != want {
			t.Fatalf("HasDuplicateObjectKeys(%s) = %v, reference %v", body, got, want)
		}
	})
}

func TestHasDuplicateObjectKeysEdgeCases(t *testing.T) {
	for _, body := range []string{
		``, `{`, `{"a":1,"a":2}`, `{"a":1,"\u0061":2}`, `{"a":1,"A":2}`, `[{"a":1},{"a":2}]`,
		`{"x":{"a":1,"a":2}}`, `{"a":1} {"a":1,"a":2}`, `{"a":1}x`, `{"a":"\ud800","a":1}`,
		`{"k1":1,"k2":2,"k3":3,"k4":4,"k5":5,"k6":6,"k7":7,"k8":8,"k9":9,"k10":10,"k11":11,"k12":12,"k13":13,"k14":14,"k15":15,"k16":16,"k17":17,"k1":0}`,
	} {
		if got, want := HasDuplicateObjectKeys([]byte(body)), referenceHasDuplicateObjectKeys([]byte(body)); got != want {
			t.Errorf("HasDuplicateObjectKeys(%s) = %v, reference %v", body, got, want)
		}
	}
}
