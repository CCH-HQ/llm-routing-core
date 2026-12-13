// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"fmt"
	"testing"
)

func TestPathRoots(t *testing.T) {
	cases := []struct {
		paths []string
		want  []string
	}{
		{[]string{"usage", "usage.prompt_tokens"}, []string{"usage"}},
		{[]string{"response.usage.input_tokens", `a\.b.c`}, []string{"response", "a.b"}},
		{[]string{"choices.#.delta.annotations.#(type==\"url_citation\")#"}, []string{"choices"}},
		{[]string{"usage", "#.x"}, nil},
		{[]string{"@this"}, nil},
		{[]string{"us*ge"}, nil},
	}
	for _, c := range cases {
		got := pathRoots(c.paths)
		if fmt.Sprint(got) != fmt.Sprint(c.want) || (got == nil) != (c.want == nil) {
			t.Errorf("pathRoots(%q) = %q, want %q", c.paths, got, c.want)
		}
	}
}
