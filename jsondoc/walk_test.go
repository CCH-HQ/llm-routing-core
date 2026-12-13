// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package jsondoc

import (
	"fmt"
	"reflect"
	"testing"
)

type recorder struct {
	paths []Path
	got   []string
}

func (r *recorder) Paths() []Path { return r.paths }

func (r *recorder) Visit(path int, v Value) {
	r.got = append(r.got, fmt.Sprintf("%d %s", path, v.Raw()))
}

type indexedRecorder struct{ recorder }

func (r *indexedRecorder) VisitAt(path int, v Value, indices []int) {
	r.got = append(r.got, fmt.Sprintf("%d %s %v", path, v.Raw(), indices))
}

func isText(v Value) bool { return v.Get("type").Equal("text") }

func TestWalk(t *testing.T) {
	doc := NewTrusted([]byte(`{"messages":[{"role":"user","content":[{"type":"text","text":"a"},{"type":"image"},{"type":"text","text":"b"}]},` +
		`{"role":"assistant","content":"plain"},{"content":[[{"type":"text"}]]}],"model":"m","model":"second","tools":{"x":1}}`))
	root := doc.Root()
	messages := MemberStep("messages")
	plain := &recorder{paths: []Path{
		{MemberStep("model")},
		{messages, AnyElementStep(), MemberStep("role")},
		{messages},
		{MemberStep("tools"), AnyElementStep()},
		{MemberStep("missing"), MemberStep("x")},
	}}
	indexed := &indexedRecorder{recorder{paths: []Path{
		{messages, AnyElementStep(), MemberStep("content"), MatchingElementStep(isText), MemberStep("text")},
		{messages, AnyElementStep(), MemberStep("content"), AnyElementStep(), AnyElementStep()},
		{},
	}}}
	Walk(root, plain, indexed)

	wantPlain := []string{
		`2 ` + string(root.Get("messages").Raw()),
		`1 "user"`,
		`1 "assistant"`,
		`0 "m"`,
	}
	if !reflect.DeepEqual(plain.got, wantPlain) {
		t.Fatalf("plain visitor got\n%q\nwant\n%q", plain.got, wantPlain)
	}
	wantIndexed := []string{
		`2 ` + string(root.Raw()) + ` []`,
		`0 "a" [0 0]`,
		`0 "b" [0 2]`,
		`1 {"type":"text"} [2 0 0]`,
	}
	if !reflect.DeepEqual(indexed.got, wantIndexed) {
		t.Fatalf("indexed visitor got\n%q\nwant\n%q", indexed.got, wantIndexed)
	}
}
