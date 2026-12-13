// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clientrules

import (
	"errors"
	"strings"
	"testing"
)

func TestRegisteredRuleExamples(t *testing.T) {
	rules := All()
	if len(rules) == 0 {
		t.Fatal("no client rule is registered")
	}
	for _, r := range rules {
		t.Run(r.ID, func(t *testing.T) {
			check := func(kind string, examples []Example, wantViolation bool) {
				for i, ex := range examples {
					x := ex.Exchange(r)
					if !r.AppliesTo(x.Format, x.Surface) {
						t.Errorf("%s[%d]: surface %q is outside the rule's surfaces %v", kind, i, x.Surface, r.Surfaces)
						continue
					}
					err := r.Check(x)
					switch {
					case wantViolation && err == nil:
						t.Errorf("%s[%d]: the rule accepted a violating exchange:\n%s", kind, i, ex.Body)
					case !wantViolation && err != nil:
						t.Errorf("%s[%d]: the rule rejected a conforming exchange: %v\n%s", kind, i, err, ex.Body)
					}
				}
			}
			check("Accepted", r.Accepted, false)
			check("Rejected", r.Rejected, true)
		})
	}
}

func TestAcceptedExamplesSatisfyEveryRuleOfTheFormat(t *testing.T) {
	for _, r := range All() {
		for i, ex := range r.Accepted {
			x := ex.Exchange(r)
			for _, v := range Check(x) {
				if v.Rule.ID == r.ID || v.Rule.Conflict != "" || r.Conflict != "" {
					continue
				}
				t.Errorf("%s Accepted[%d] violates %s: %v", r.ID, i, v.Rule.ID, v.Err)
			}
		}
	}
}

func TestRuleValidateRejectsIncompleteRules(t *testing.T) {
	complete := Rule{
		ID:       "format.surface.constraint",
		Format:   OpenAIChat,
		Surfaces: []Surface{SurfaceStream},
		Summary:  "the stream names a teapot",
		Sources:  []Source{{Client: "Lamp", Version: "abc123", Location: "example.invalid/lamp@abc123 src/parse.ts:12", Reads: "throws when the teapot is missing"}},
		Effect:   EffectCrash,
		Check:    func(Exchange) error { return nil },
		Accepted: []Example{{Body: "data: {}\n\n"}},
		Rejected: []Example{{Body: "data: []\n\n"}},
	}
	if err := complete.validate(); err != nil {
		t.Fatalf("complete rule rejected: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*Rule)
		want   string
	}{
		{"id without three segments", func(r *Rule) { r.ID = "format.constraint" }, "does not match"},
		{"no format", func(r *Rule) { r.Format = "" }, "no format"},
		{"no surface", func(r *Rule) { r.Surfaces = nil }, "no surface"},
		{"blank summary", func(r *Rule) { r.Summary = " " }, "no summary"},
		{"no source", func(r *Rule) { r.Sources = nil }, "no source"},
		{"source without version", func(r *Rule) { r.Sources = []Source{{Client: "Lamp", Location: "a@b c:1", Reads: "x"}} }, "without client or version"},
		{"source without line", func(r *Rule) {
			r.Sources = []Source{{Client: "Lamp", Version: "abc", Location: "example.invalid/lamp src/parse.ts", Reads: "x"}}
		}, "is not <repo>@<commit> <file>:<line>"},
		{"source without behaviour", func(r *Rule) { r.Sources = []Source{{Client: "Lamp", Version: "abc", Location: "a@b c:1"}} }, "does not say what the parser does"},
		{"unknown effect", func(r *Rule) { r.Effect = "annoy" }, "unknown effect"},
		{"no check", func(r *Rule) { r.Check = nil }, "no check"},
		{"no rejected example", func(r *Rule) { r.Rejected = nil }, "accepted and rejected examples"},
		{"no accepted example", func(r *Rule) { r.Accepted = nil }, "accepted and rejected examples"},
		{"request rule without sample", func(r *Rule) { r.Surfaces = []Surface{SurfaceRequest} }, "no sample request"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := complete
			c.mutate(&r)
			err := r.validate()
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("validate() = %v, want an error containing %q", err, c.want)
			}
		})
	}
}

func TestCheckReportsEveryViolatedRule(t *testing.T) {
	src := []Source{{Client: "Lamp", Version: "abc"}}
	empty := Rule{ID: "format.stream.not_empty", Sources: src, Effect: EffectHang, Check: func(x Exchange) error {
		if len(x.Body) == 0 {
			return errors.New("stream is empty")
		}
		return nil
	}}
	status := Rule{ID: "format.stream.status_200", Sources: src, Effect: EffectCrash, Check: func(x Exchange) error {
		if x.Status != 200 {
			return errors.New("status is not 200")
		}
		return nil
	}}
	got := Join(checkWith([]Rule{empty, status}, Exchange{Status: 201}))
	want := "format.stream.not_empty [hang; Lamp]: stream is empty\nformat.stream.status_200 [crash; Lamp]: status is not 200"
	if got != want {
		t.Fatalf("violations =\n%s\nwant\n%s", got, want)
	}
	if vs := checkWith([]Rule{empty, status}, Exchange{Status: 200, Body: []byte("data: {}\n\n")}); len(vs) != 0 {
		t.Fatalf("conforming exchange reported %v", vs)
	}
}

func TestRankOrdersByEffectThenClientCount(t *testing.T) {
	one := []Source{{Client: "Lamp"}}
	two := []Source{{Client: "Lamp"}, {Client: "Teapot"}}
	rules := []Rule{
		{ID: "a.b.degrade", Effect: EffectDegrade, Sources: two},
		{ID: "a.b.crash_one", Effect: EffectCrash, Sources: one},
		{ID: "a.b.crash_two", Effect: EffectCrash, Sources: two},
		{ID: "a.b.drop", Effect: EffectDrop, Sources: one},
	}
	var got []string
	for _, r := range Rank(rules) {
		got = append(got, r.ID)
	}
	if want := "a.b.crash_two a.b.crash_one a.b.drop a.b.degrade"; strings.Join(got, " ") != want {
		t.Fatalf("Rank order = %v, want %s", got, want)
	}
}

func TestParseSSEKeepsEveryLine(t *testing.T) {
	frames := ParseSSE([]byte(": keepalive\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\ndata: {\"a\":\ndata: 1}\n\nid: 7\ndata:[DONE]"))
	if len(frames) != 4 {
		t.Fatalf("frames = %d, want 4: %+v", len(frames), frames)
	}
	if len(frames[0].Comments) != 1 || len(frames[0].DataLines) != 0 {
		t.Errorf("frame 0 = %+v, want one comment and no data", frames[0])
	}
	if !frames[1].HasEvent || frames[1].Event != "message_stop" || frames[1].JSON().Get("type").String() != "message_stop" {
		t.Errorf("frame 1 = %+v, want event message_stop with JSON data", frames[1])
	}
	if len(frames[2].DataLines) != 2 || frames[2].Data != "{\"a\":\n1}" {
		t.Errorf("frame 2 = %+v, want two joined data lines", frames[2])
	}
	if !frames[3].IsDone() || frames[3].Terminated || len(frames[3].Other) != 1 {
		t.Errorf("frame 3 = %+v, want an unterminated [DONE] with one other line", frames[3])
	}
}
