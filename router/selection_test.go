package router

import (
	"context"
	"testing"
	"time"

	"github.com/CCH-HQ/llm-routing-core/config"
	"github.com/CCH-HQ/llm-routing-core/selection"
)

type selectionInput struct{ engine *selection.Engine }

func (s selectionInput) Prepare(_ context.Context, req Request, attempts []Attempt) (*selection.Engine, selection.HotInput, error) {
	in := selection.HotInput{Request: selection.Request{Scope: selection.Scope{OrganizationID: req.OrganizationID, RequestType: "op"}, RequestID: "r", Model: "m", Now: time.Now()}}
	for _, a := range attempts {
		in.Candidates = append(in.Candidates, selection.Candidate{Cell: selection.Cell{KeyID: a.Candidate.ProviderKeyID, UpstreamModel: a.UpstreamModel}})
	}
	return s.engine, in, nil
}

type fixedOrder struct{}

func (fixedOrder) Initialize(selection.InitialInput) selection.Publication {
	return selection.Publication{}
}
func (fixedOrder) Publish(selection.PublishInput) selection.Publication {
	return selection.Publication{}
}
func (fixedOrder) MarshalState(int) ([]byte, error) { return nil, nil }
func (fixedOrder) UnmarshalState([]byte) error      { return nil }

func TestRouterPriceOrder(t *testing.T) {
	orders := map[string][]int{"partial": {2, 0}, "invalid": {2, 2}, "full": {1, 2, 0}}
	want := map[string][]string{"partial": {"c", "a", "b"}, "invalid": {"a", "b", "c"}, "full": {"b", "c", "a"}}
	for kind, order := range orders {
		name := t.Name() + kind
		if _, ok := selection.Lookup(name); !ok {
			if err := selection.Register(name, selection.Functions{Version: 1,
				Hot:     func(selection.HotInput) selection.Decision { return selection.Decision{Order: order} },
				Outcome: func(selection.HotState, selection.Outcome) selection.HotMutation { return selection.HotMutation{} },
				New:     func() selection.Calculator { return fixedOrder{} },
			}); err != nil {
				t.Fatal(err)
			}
		}
		engine, err := selection.NewEngine(name, nil)
		if err != nil {
			t.Fatal(err)
		}
		cands := []Candidate{{ID: "a", ProviderKeyID: "a", Priority: 1, Weight: 100, Enabled: true}, {ID: "b", ProviderKeyID: "b", Priority: 2, Weight: 100, Enabled: true}, {ID: "c", ProviderKeyID: "c", Priority: 3, Weight: 100, Enabled: true}}
		cfg := config.Defaults()
		cfg.SchedulingMode = config.SchedulingModeStrictOrder
		p, err := New(Options{Selection: selectionInput{engine}}).Select(t.Context(), Request{OrganizationID: "org", Settings: &cfg}, cands)
		if err != nil || len(p.Attempts) != 3 {
			t.Fatal(kind, p, err)
		}
		for i, id := range want[kind] {
			if p.Attempts[i].Candidate.ProviderKeyID != id {
				t.Fatalf("%s: position %d is %s", kind, i, p.Attempts[i].Candidate.ProviderKeyID)
			}
		}
	}
}
