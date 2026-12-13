// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package config

import (
	"context"
	"testing"
)

func TestDefaultsValidateAndScopedResolve(t *testing.T) {
	def := Defaults()
	if err := def.Validate(); err != nil {
		t.Fatalf("Defaults().Validate() failed: %v", err)
	}

	r := NewStaticResolver(def)
	r.SetOverlay(Scope{Type: ScopeOrganization, ID: "org-1"}, func(s *Settings) {
		s.Strategy = StrategySpeed
		s.PassthroughFirst = true
	})
	r.SetOverlay(Scope{Type: ScopeProviderKey, ID: "key-1"}, func(s *Settings) {
		s.Transform.PreferUpstreamStreaming = false
	})

	got, err := r.Resolve(context.Background(), []Scope{
		{Type: ScopeProviderKey, ID: "key-1"},
		{Type: ScopeOrganization, ID: "org-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Strategy != StrategySpeed || !got.PassthroughFirst || got.Transform.PreferUpstreamStreaming {
		t.Fatalf("unexpected resolved settings: %+v", got)
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("resolved settings invalid: %v", err)
	}

	got.Strategy = StrategyCustom
	got.PlannerWeights = CriterionWeights{Reliability: 0.5, Time: 0.5, Cache: 0.2, Money: 0.0}
	if err := got.Validate(); err == nil {
		t.Fatal("expected custom weights not summing to 1 to fail validation")
	}
}
