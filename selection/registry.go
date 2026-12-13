package selection

import (
	"errors"
	"sync"
)

const (
	DefaultName  = "hyperion"
	BaselineName = "original"
)

type HotFunc func(HotInput) Decision

type OutcomeFunc func(HotState, Outcome) HotMutation

type Calculator interface {
	Initialize(InitialInput) Publication
	Publish(PublishInput) Publication
	MarshalState(limit int) ([]byte, error)
	UnmarshalState([]byte) error
}

type Functions struct {
	Version int
	Hot     HotFunc
	Outcome OutcomeFunc
	New     func() Calculator
}

var registry = struct {
	sync.RWMutex
	pairs map[string]Functions
}{pairs: map[string]Functions{
	DefaultName:  {Version: 1, Hot: hot, Outcome: out, New: func() Calculator { return newC() }},
	BaselineName: {Version: 1, Hot: originalOrder, Outcome: originalOutcome, New: func() Calculator { return original{} }},
}}

func Register(name string, f Functions) error {
	registry.Lock()
	defer registry.Unlock()
	if name == "" || f.Version <= 0 || f.Hot == nil || f.Outcome == nil || f.New == nil {
		return errors.New("incomplete routing functions")
	}
	if _, exists := registry.pairs[name]; exists {
		return errors.New("routing functions already registered")
	}
	registry.pairs[name] = f
	return nil
}

func Lookup(name string) (Functions, bool) {
	registry.RLock()
	defer registry.RUnlock()
	f, ok := registry.pairs[name]
	return f, ok
}

func (f Functions) decide(name string, in HotInput) (d Decision) {
	defer func() {
		if recover() != nil {
			d = originalOrder(in)
		}
	}()
	if s := in.Snapshot; s != nil && !s.matches(Header{Scope: in.Request.Scope, Function: name, Format: f.Version}) {
		in.Snapshot = nil
	}
	d = f.Hot(in)
	if !validOrder(d.Order, in.Candidates) {
		return originalOrder(in)
	}
	return d
}

func validOrder(order []int, candidates []Candidate) bool {
	n, zero := len(candidates), 0
	for _, c := range candidates {
		if c.ZeroRate {
			zero++
		}
	}
	if n == 0 {
		return len(order) == 0
	}
	if len(order) == 0 || len(order) > zero+min(4, n-zero) {
		return false
	}
	seen := make([]bool, n)
	for _, i := range order {
		if i < 0 || i >= n || seen[i] {
			return false
		}
		seen[i] = true
	}
	return true
}

func originalOrder(in HotInput) Decision {
	order := make([]int, len(in.Candidates))
	for i := range order {
		order[i] = i
	}
	return Decision{Order: order}
}

func originalOutcome(HotState, Outcome) HotMutation { return HotMutation{} }

type original struct{}

func (original) Initialize(in InitialInput) Publication { return originalPublication(in.Topology) }
func (original) Publish(in PublishInput) Publication    { return originalPublication(in.Topology) }
func (original) MarshalState(int) ([]byte, error)       { return nil, nil }
func (original) UnmarshalState([]byte) error            { return nil }

func originalPublication(t Topology) Publication {
	p := Publication{Snapshot: &Snapshot{}}
	for _, g := range t.Groups {
		if len(g.Members) == 0 {
			continue
		}
		first, total := g.Members[0].Tier, 0.
		for _, m := range g.Members {
			first = min(first, m.Tier)
		}
		for _, m := range g.Members {
			if m.Tier == first {
				total += float64(max(1, m.Weight))
			}
		}
		for _, m := range g.Members {
			v := 0.
			if m.Tier == first {
				v = float64(max(1, m.Weight)) / total
			}
			p.Shares = append(p.Shares, Share{GroupID: g.ID, Model: g.Model, KeyID: m.KeyID, Probability: v})
		}
	}
	return p
}
