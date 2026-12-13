// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package clientrules provides clientrules primitives.
package clientrules

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
)

type Format string

const (
	AnthropicMessages     Format = "anthropic_messages"
	OpenAIChat            Format = "openai_chat"
	OpenAIResponses       Format = "openai_responses"
	GeminiGenerateContent Format = "gemini_generate_content"
	GeminiInteractions    Format = "google_interactions"
)

type Surface string

const (
	SurfaceBody    Surface = "body"
	SurfaceStream  Surface = "stream"
	SurfaceError   Surface = "error"
	SurfaceRequest Surface = "request"
)

type Effect string

const (
	EffectCrash      Effect = "crash"
	EffectHang       Effect = "hang"
	EffectDrop       Effect = "drop"
	EffectWrongError Effect = "wrong_error"
	EffectDegrade    Effect = "degrade"
)

var effectRank = map[Effect]int{EffectCrash: 0, EffectHang: 1, EffectDrop: 2, EffectWrongError: 3, EffectDegrade: 4}

type Source struct {
	Client  string
	Version string

	Location string

	Reads string
}

type Request struct {
	Method string
	Path   string
	Header http.Header
	Body   []byte
}

type Facts struct {
	ContextOverflow bool
}

type Exchange struct {
	Format  Format
	Surface Surface
	Request Request
	Status  int
	Header  http.Header
	Body    []byte
	Facts   Facts
}

type Example struct {
	Surface Surface

	Status  int
	Header  map[string]string
	Body    string
	Facts   Facts
	Request *Request
}

// Exchange handles exchange.
func (e Example) Exchange(r Rule) Exchange {
	surface := e.Surface
	if surface == "" && len(r.Surfaces) > 0 {
		surface = r.Surfaces[0]
	}
	status := e.Status
	if status == 0 {
		status = http.StatusOK
		if surface == SurfaceError {
			status = http.StatusBadRequest
		}
	}
	header := http.Header{}
	for k, v := range e.Header {
		header.Set(k, v)
	}
	x := Exchange{Format: r.Format, Surface: surface, Status: status, Header: header, Body: []byte(e.Body), Facts: e.Facts}
	if e.Request != nil {
		x.Request = *e.Request
	} else if r.Sample != nil {
		x.Request = *r.Sample
	}
	return x
}

type Rule struct {
	ID string

	Format   Format
	Surfaces []Surface

	Summary string

	Sources []Source

	Research []string

	Effect Effect

	Conflict string

	Check func(Exchange) error

	Accepted []Example
	Rejected []Example

	Sample *Request
}

var ruleIDPattern = regexp.MustCompile(`^[a-z0-9]+(\.[a-z0-9_]+){2,}$`)

var sourceLocationPattern = regexp.MustCompile(`^\S+@\S+ \S+:\d+`)

func (r Rule) validate() error {
	switch {
	case !ruleIDPattern.MatchString(r.ID):
		return fmt.Errorf("clientrules: rule id %q does not match %s", r.ID, ruleIDPattern)
	case r.Format == "":
		return fmt.Errorf("clientrules: rule %s has no format", r.ID)
	case len(r.Surfaces) == 0:
		return fmt.Errorf("clientrules: rule %s applies to no surface", r.ID)
	case strings.TrimSpace(r.Summary) == "":
		return fmt.Errorf("clientrules: rule %s has no summary", r.ID)
	case len(r.Sources) == 0:
		return fmt.Errorf("clientrules: rule %s has no source", r.ID)
	case r.Check == nil:
		return fmt.Errorf("clientrules: rule %s has no check", r.ID)
	case len(r.Accepted) == 0 || len(r.Rejected) == 0:
		return fmt.Errorf("clientrules: rule %s needs accepted and rejected examples", r.ID)
	case slices.Contains(r.Surfaces, SurfaceRequest) && r.Sample == nil:
		return fmt.Errorf("clientrules: request rule %s has no sample request", r.ID)
	}
	if _, ok := effectRank[r.Effect]; !ok {
		return fmt.Errorf("clientrules: rule %s has unknown effect %q", r.ID, r.Effect)
	}
	for _, s := range r.Sources {
		switch {
		case strings.TrimSpace(s.Client) == "" || strings.TrimSpace(s.Version) == "":
			return fmt.Errorf("clientrules: rule %s has a source without client or version", r.ID)
		case !sourceLocationPattern.MatchString(s.Location):
			return fmt.Errorf("clientrules: rule %s source location %q is not <repo>@<commit> <file>:<line>", r.ID, s.Location)
		case strings.TrimSpace(s.Reads) == "":
			return fmt.Errorf("clientrules: rule %s source %s does not say what the parser does", r.ID, s.Location)
		}
	}
	return nil
}

func (r Rule) AppliesTo(format Format, surface Surface) bool {
	return r.Format == format && slices.Contains(r.Surfaces, surface)
}

// Clients handles clients.
func (r Rule) Clients() []string {
	var out []string
	for _, s := range r.Sources {
		if !slices.Contains(out, s.Client) {
			out = append(out, s.Client)
		}
	}
	sort.Strings(out)
	return out
}

var (
	registryMu sync.RWMutex
	registry   = map[string]Rule{}
)

// Register handles register.
func Register(rules ...Rule) {
	registryMu.Lock()
	defer registryMu.Unlock()
	for _, r := range rules {
		if err := r.validate(); err != nil {
			panic(err)
		}
		if _, dup := registry[r.ID]; dup {
			panic(fmt.Sprintf("clientrules: duplicate rule id %q", r.ID))
		}
		registry[r.ID] = r
	}
}

// All handles all.
func All() []Rule {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]Rule, 0, len(registry))
	for _, r := range registry {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// For handles for.
func For(format Format, surface Surface) []Rule {
	var out []Rule
	for _, r := range All() {
		if r.AppliesTo(format, surface) {
			out = append(out, r)
		}
	}
	return out
}

// RulesFor handles rules for.
func RulesFor(format Format) []Rule {
	var out []Rule
	for _, r := range All() {
		if r.Format == format {
			out = append(out, r)
		}
	}
	return out
}

type Violation struct {
	Rule Rule
	Err  error
}

func (v Violation) Error() string {
	return fmt.Sprintf("%s [%s; %s]: %v", v.Rule.ID, v.Rule.Effect, strings.Join(v.Rule.Clients(), ", "), v.Err)
}

// Check handles check.
func Check(x Exchange) []Violation {
	return checkWith(For(x.Format, x.Surface), x)
}

func checkWith(rules []Rule, x Exchange) []Violation {
	var out []Violation
	for _, r := range rules {
		if err := r.Check(x); err != nil {
			out = append(out, Violation{Rule: r, Err: err})
		}
	}
	return out
}

// Rank handles rank.
func Rank(rules []Rule) []Rule {
	out := slices.Clone(rules)
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := effectRank[out[i].Effect], effectRank[out[j].Effect]; a != b {
			return a < b
		}
		if a, b := len(out[i].Clients()), len(out[j].Clients()); a != b {
			return a > b
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Join handles join.
func Join(violations []Violation) string {
	lines := make([]string, 0, len(violations))
	for _, v := range violations {
		lines = append(lines, v.Error())
	}
	return strings.Join(lines, "\n")
}
