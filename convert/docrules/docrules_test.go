// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package docrules

import (
	"errors"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestRegisteredRuleExamples(t *testing.T) {
	for _, r := range All() {
		t.Run(r.ID, func(t *testing.T) {
			check := func(kind string, examples []Example, wantViolation bool) {
				for i, ex := range examples {
					if !gjson.Valid(ex.Body) {
						t.Errorf("%s[%d]: body is not JSON: %s", kind, i, ex.Body)
						continue
					}
					req := ex.Request(r)
					if !r.AppliesTo(req.Endpoint) {
						t.Errorf("%s[%d]: endpoint %q is outside the rule's endpoints %v", kind, i, req.Endpoint, r.Endpoints)
						continue
					}
					err := r.Check(req)
					switch {
					case wantViolation && err == nil:
						t.Errorf("%s[%d]: the rule accepted a violating request: %s", kind, i, ex.Body)
					case !wantViolation && err != nil:
						t.Errorf("%s[%d]: the rule rejected a conforming request: %v\n%s", kind, i, err, ex.Body)
					}
				}
			}
			check("Valid", r.Valid, false)
			check("Invalid", r.Invalid, true)
		})
	}
}

func TestRuleValidateRejectsIncompleteRules(t *testing.T) {
	complete := Rule{
		ID:        "vendor.surface.constraint",
		Source:    "https://example.invalid/docs",
		Quote:     "field: maxLength 1",
		Endpoints: []string{OpenAIChat},
		Check:     func(Request) error { return nil },
		Valid:     []Example{{Body: `{}`}},
		Invalid:   []Example{{Body: `{"field":"ab"}`}},
	}
	if err := complete.validate(); err != nil {
		t.Fatalf("complete rule rejected: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*Rule)
		want   string
	}{
		{"id without three segments", func(r *Rule) { r.ID = "vendor.constraint" }, "does not match"},
		{"blank source", func(r *Rule) { r.Source = " " }, "no source"},
		{"blank quote", func(r *Rule) { r.Quote = "" }, "no quote"},
		{"no endpoints", func(r *Rule) { r.Endpoints = nil }, "no endpoint"},
		{"no check", func(r *Rule) { r.Check = nil }, "no check"},
		{"no invalid example", func(r *Rule) { r.Invalid = nil }, "valid and invalid examples"},
		{"no valid example", func(r *Rule) { r.Valid = nil }, "valid and invalid examples"},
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
	tooLong := Rule{ID: "vendor.surface.max_length", Source: "doc A", Check: func(r Request) error {
		if len(r.Body.Get("name").String()) > 3 {
			return errors.New("name is longer than 3")
		}
		return nil
	}}
	needsHeader := Rule{ID: "vendor.surface.version_header", Source: "doc B", Check: func(r Request) error {
		if r.Header.Get("X-Version") == "" {
			return errors.New("X-Version is missing")
		}
		return nil
	}}
	req := Example{Body: `{"name":"abcd"}`}.Request(Rule{Endpoints: []string{OpenAIChat}})
	got := Join(checkWith([]Rule{tooLong, needsHeader}, req))
	want := "vendor.surface.max_length: name is longer than 3 (doc A)\nvendor.surface.version_header: X-Version is missing (doc B)"
	if got != want {
		t.Fatalf("violations =\n%s\nwant\n%s", got, want)
	}
	req = Example{Header: map[string]string{"X-Version": "1"}, Body: `{"name":"abc"}`}.Request(Rule{Endpoints: []string{OpenAIChat}})
	if vs := checkWith([]Rule{tooLong, needsHeader}, req); len(vs) != 0 {
		t.Fatalf("conforming request reported %v", vs)
	}
}

func TestCheckBodyRejectsInvalidJSON(t *testing.T) {
	vs := CheckBody(OpenAIChat, "", nil, []byte(`{"model":`))
	if len(vs) != 1 || vs[0].RuleID != "docrules.body.json" {
		t.Fatalf("violations = %v, want one docrules.body.json violation", vs)
	}
}
