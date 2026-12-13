// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import (
	"testing"
)

func TestManualStrategyAndPriceBasis(t *testing.T) {
	cands := []ManualCandidate{
		{Priority: 2, Weight: 100, HealthMultiplier: 1.0, StableKey: "k-low-prio", SortID: "ep-2"},
		{Priority: 1, Weight: 10, HealthMultiplier: 1.0, StableKey: "k-tier1-b", SortID: "ep-b"},
		{Priority: 1, Weight: 50, HealthMultiplier: 1.0, StableKey: "k-tier1-a", SortID: "ep-a"},
	}
	strict := RankManual(cands, ManualModeStrictOrder, false, "seed")
	if strict[0] != 2 || strict[1] != 1 || strict[2] != 0 {
		t.Fatalf("unexpected strict manual order: %v", strict)
	}

	weighted := RankManual(cands, ManualModePriorityWeighted, false, "seed-42")
	if weighted[2] != 0 {
		t.Fatalf("priority tier 2 must remain after priority tier 1, got %v", weighted)
	}

	if got := SoftLoadFactor(50, 100); got != 1.0 {
		t.Fatalf("expected 1.0 below 80%% load, got %v", got)
	}
	if got := SoftLoadFactor(95, 100); got != 0.10 {
		t.Fatalf("expected 0.10 at 95%% load, got %v", got)
	}

	rates := &ModelPriceRates{
		Prompt:        30_000_000_000,  // $3 / M
		Completion:    150_000_000_000, // $15 / M
		CacheRead:     3_000_000_000,   // $0.30 / M
		CacheWrite:    37_500_000_000,  // $3.75 / M
		HasCacheRead:  true,
		HasCacheWrite: true,
	}
	staticQ := ResolvePriceQuote(rates, 1_000_000, nil, false)
	effQ := ResolvePriceQuote(rates, 1_000_000, &CacheObservation{
		CoefficientPPM:         900_000,
		PoolTheoreticalRatePPM: 800_000,
		WriteSharePPM:          50_000,
	}, false)
	if !staticQ.Known || !effQ.Known || !effQ.FromCache || effQ.USDPerMillion >= staticQ.USDPerMillion {
		t.Fatalf("expected cache-effective quote cheaper than static: static=%+v eff=%+v", staticQ, effQ)
	}

}
