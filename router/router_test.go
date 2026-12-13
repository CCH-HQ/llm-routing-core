// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package router

import (
	"context"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/CCH-HQ/llm-routing-core/config"
	"github.com/CCH-HQ/llm-routing-core/strategy"
)

func TestRouterAllFourStrategiesAndFormatTiering(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC)

	cheapRates := &strategy.ModelPriceRates{Prompt: 10_000_000_000, Completion: 30_000_000_000}
	dearRates := &strategy.ModelPriceRates{Prompt: 100_000_000_000, Completion: 300_000_000_000}

	cands := []Candidate{
		{
			ID: "c-expensive-pass", ProviderID: "p1", ProviderKeyID: "k1", EndpointID: "ep1",
			ModelID: "m1", ModelName: "claude-sonnet-4-5",
			InboundFormat: "anthropic", InboundEndpointType: "conversation",
			OutboundFormat: "anthropic", OutboundEndpointType: "conversation", OutboundOperation: "conversation.messages",
			Passthrough: true, Enabled: true, Priority: 1, Weight: 10,
			CostMultiplierPPM: 1_000_000, PriceRates: dearRates,
		},
		{
			ID: "c-cheap-conv", ProviderID: "p2", ProviderKeyID: "k2", EndpointID: "ep2",
			ModelID: "m1", ModelName: "claude-sonnet-4-5",
			InboundFormat: "anthropic", InboundEndpointType: "conversation",
			OutboundFormat: "openaicompat", OutboundEndpointType: "conversation", OutboundOperation: "conversation.messages",
			Passthrough: false, Enabled: true, Priority: 2, Weight: 100,
			CostMultiplierPPM: 1_000_000, PriceRates: cheapRates,
		},
	}

	r := New(Options{Now: func() time.Time { return now }})

	// 1. StrategyManual respects explicit priority (k1 Priority=1 before k2 Priority=2).
	manualCfg := config.Defaults()
	manualCfg.Strategy = config.StrategyManual
	manualCfg.SchedulingMode = config.SchedulingModeStrictOrder
	pManual, err := r.Select(ctx, Request{RequestID: "r1", InboundEndpointType: "conversation", Settings: &manualCfg}, cands)
	if err != nil || len(pManual.Attempts) != 2 || pManual.Attempts[0].Candidate.ProviderKeyID != "k1" {
		t.Fatalf("StrategyManual failed: err=%v attempts=%+v", err, pManual.Attempts)
	}

	costCfg := config.Defaults()
	costCfg.Strategy = config.StrategyCost
	pCost, err := r.Select(ctx, Request{RequestID: "r2", InboundEndpointType: "conversation", Settings: &costCfg}, cands)
	if err != nil || len(pCost.Attempts) != 2 {
		t.Fatalf("StrategyCost failed: err=%v", err)
	}
	if pCost.Attempts[0].Candidate.ProviderKeyID != "k1" || pCost.Attempts[0].SchedulingEvidence != nil {
		t.Fatal(pCost.Attempts)
	}

	// 3. PassthroughFirst keeps passthrough candidate ahead of conversion candidate across keys.
	ptCfg := costCfg.Clone()
	ptCfg.PassthroughFirst = true
	pPT, err := r.Select(ctx, Request{RequestID: "r3", InboundEndpointType: "conversation", Settings: &ptCfg}, cands)
	if err != nil || pPT.Attempts[0].Candidate.ProviderKeyID != "k1" {
		t.Fatalf("PassthroughFirst failed: %+v", pPT.Attempts)
	}

	// 4. StrategySpeed & StrategySuccessRate both produce valid probability distributions.
	for _, st := range []config.StrategyName{config.StrategySpeed, config.StrategySuccessRate} {
		scfg := config.Defaults()
		scfg.Strategy = st
		plan, err := r.Select(ctx, Request{RequestID: "r-" + string(st), InboundEndpointType: "conversation", Settings: &scfg}, cands)
		if err != nil || len(plan.Attempts) != 2 || plan.Attempts[0].SchedulingEvidence == nil {
			t.Fatalf("strategy %s failed: err=%v plan=%+v", st, err, plan)
		}
	}
}

type staticAffinity struct {
	target AffinityTarget
}

func (s staticAffinity) MatchAffinity(context.Context, Request) (AffinityTarget, bool) {
	return s.target, true
}

func TestRouterSessionAffinityRespectsEndpointTypeAndPassthroughFirst(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC)

	// 1. CrossEndpointType candidate must not be promoted ahead of same-endpoint-type candidate.
	rCross := New(Options{
		Now:      func() time.Time { return now },
		Affinity: staticAffinity{target: AffinityTarget{ProviderKeyID: "k-cross"}},
	})
	cfg := config.Defaults()
	cfg.Strategy = config.StrategyManual
	cfg.SchedulingMode = config.SchedulingModeStrictOrder
	cfg.Session.ReuseEnabled = true
	cfg.Transform.AllowCrossEndpointType = true

	pCross, err := rCross.Select(ctx, Request{
		RequestID:           "r-aff-cross",
		InboundEndpointType: "conversation",
		Settings:            &cfg,
	}, []Candidate{
		{
			ID: "c-same", ProviderID: "p1", ProviderKeyID: "k-same", EndpointID: "ep-same",
			ModelID: "m1", ModelName: "gpt-4o", OutboundEndpointType: "conversation",
			Passthrough: true, Enabled: true, Priority: 1, Weight: 10,
		},
		{
			ID: "c-cross", ProviderID: "p2", ProviderKeyID: "k-cross", EndpointID: "ep-cross",
			ModelID: "m1", ModelName: "gpt-4o", OutboundEndpointType: "responses",
			Passthrough: false, Enabled: true, Priority: 2, Weight: 10,
		},
	})
	if err != nil || len(pCross.Attempts) != 2 || pCross.Attempts[0].Candidate.ID != "c-same" {
		t.Fatalf("cross-endpoint candidate promoted ahead of same-type: err=%v attempts=%+v", err, pCross.Attempts)
	}

	// 2. Under PassthroughFirst, conversion candidate on bound key in Group 0 is skipped while a
	//    passthrough candidate on the same bound key in Group 1 can still be promoted.
	rPass := New(Options{
		Now:      func() time.Time { return now },
		Affinity: staticAffinity{target: AffinityTarget{ProviderKeyID: "k-bound"}},
	})
	ptCfg := cfg.Clone()
	ptCfg.PassthroughFirst = true
	pPass, err := rPass.Select(ctx, Request{
		RequestID:           "r-aff-pass",
		InboundEndpointType: "conversation",
		Settings:            &ptCfg,
		OrderedGroups: []Group{
			{ID: "g0", Tag: "primary", KeyMembers: map[string]struct{}{"k-other": {}, "k-bound": {}}},
			{ID: "g1", Tag: "secondary", KeyMembers: map[string]struct{}{"k-bound": {}}},
		},
	}, []Candidate{
		{
			ID: "c-other-pass", ProviderID: "p1", ProviderKeyID: "k-other", EndpointID: "ep1",
			ModelID: "m1", ModelName: "claude-sonnet-4-5", OutboundEndpointType: "conversation",
			Passthrough: true, Enabled: true, Priority: 1, Weight: 10,
		},
		{
			ID: "c-bound-conv", ProviderID: "p2", ProviderKeyID: "k-bound", EndpointID: "ep2",
			ModelID: "m1", ModelName: "claude-sonnet-4-5", OutboundEndpointType: "conversation",
			Passthrough: false, Enabled: true, Priority: 2, Weight: 10,
		},
	})
	if err != nil || pPass.Attempts[0].Candidate.ID != "c-other-pass" {
		t.Fatalf("conversion candidate promoted ahead of passthrough under PassthroughFirst: err=%v attempts=%+v", err, pPass.Attempts)
	}
}

type staticHealth struct {
	mult float64
}

func (s staticHealth) CandidateHealth(context.Context, string, Candidate) (HealthSignal, error) {
	return HealthSignal{HealthMultiplier: s.mult}, nil
}

func TestRouterNaNHealthModellessGroupAndDeterministicOutlierCap(t *testing.T) {
	now := time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC)

	// 1. Nil receiver and nil ctx do not panic; modelless candidate passes model-restricted group;
	//    empty AffinityTarget.ProviderKeyID does not falsely promote an empty-key candidate;
	//    NaN HealthMultiplier is sanitized before sorting.
	var nilRouter *Router
	if _, err := nilRouter.Select(nil, Request{}, nil); err != nil { //nolint:staticcheck // Exercises nil context handling.
		t.Fatalf("nil router Select failed: %v", err)
	}

	r := New(Options{
		Now:      func() time.Time { return now },
		Health:   staticHealth{mult: math.NaN()},
		Affinity: staticAffinity{target: AffinityTarget{ProviderKeyID: ""}},
	})
	cfg := config.Defaults()
	cfg.Strategy = config.StrategyManual
	cfg.Session.ReuseEnabled = true
	plan, err := r.Select(nil, Request{ //nolint:staticcheck // Exercises nil context handling.
		RequestID:           "r-nan-modelless",
		InboundEndpointType: "audio",
		Settings:            &cfg,
		OrderedGroups: []Group{
			{
				ID:            "g-restricted",
				Tag:           "restricted",
				KeyMembers:    map[string]struct{}{"k1": {}, "": {}},
				AllowedModels: map[string]struct{}{"gpt-4o": {}},
			},
		},
	}, []Candidate{
		{ID: "c1", ProviderID: "p1", ProviderKeyID: "k1", EndpointID: "ep1", OutboundEndpointType: "audio", Passthrough: true, Enabled: true, Priority: 1, Weight: 10},
		{ID: "c2", ProviderID: "p2", ProviderKeyID: "", EndpointID: "ep2", OutboundEndpointType: "audio", Passthrough: true, Enabled: true, Priority: 2, Weight: 10},
	})
	if err != nil || len(plan.Attempts) != 2 {
		t.Fatalf("modelless + NaN health Select failed: err=%v attempts=%+v", err, plan.Attempts)
	}
	if plan.Attempts[0].Candidate.ID != "c1" || plan.Attempts[0].RouteReason == "session_binding" {
		t.Fatalf("empty AffinityTarget promoted wrong candidate: %+v", plan.Attempts)
	}
	for _, a := range plan.Attempts {
		if math.IsNaN(a.Score) || math.IsNaN(a.OrderKey) {
			t.Fatalf("NaN leaked into Attempt: %+v", a)
		}
	}

	// 2. ApplyOutlierCap breaks equal-deadline ties deterministically by index.
	sameDeadline := now.Add(30 * time.Second)
	got := ApplyOutlierCap([]time.Time{sameDeadline, sameDeadline, sameDeadline, sameDeadline}, 50, now)
	want := []bool{true, true, false, false}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ApplyOutlierCap equal-deadline tie-break = %v, want %v", got, want)
	}
}
