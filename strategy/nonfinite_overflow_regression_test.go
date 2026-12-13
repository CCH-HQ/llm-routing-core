// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import (
	"errors"
	"math"
	"testing"
	"time"
)

func TestParseDeltaRejectsNonFiniteValues(t *testing.T) {
	cell := CellKey{OrganizationID: "org1", ProviderKeyID: "key1", ModelID: "m1", Operation: "generate", UAClass: "cli"}
	prefix := EncodeCell(cell) + metricSep
	for _, bad := range []string{"NaN", "+Inf", "-Inf", "Inf"} {
		if _, err := ParseDelta(map[string]string{prefix + "n": bad}); err == nil {
			t.Fatalf("ParseDelta(%q): expected error, got nil", bad)
		}
	}
}

func TestMomentsOfIgnoresNonFiniteTimings(t *testing.T) {
	failedInf := MomentsOf(Outcome{
		Failed:          true,
		DurationSeconds: math.Inf(1),
	})
	if math.IsNaN(failedInf.WasteSum) || math.IsInf(failedInf.WasteSum, 0) || failedInf.WasteSum != 0 {
		t.Fatalf("failed +Inf DurationSeconds produced WasteSum=%v, want 0", failedInf.WasteSum)
	}

	bothInf := MomentsOf(Outcome{
		Basis:           TimingBasisTTFB,
		TTFBSeconds:     math.Inf(1),
		TTFTSeconds:     math.Inf(1),
		DurationSeconds: math.Inf(1),
		OutputTokens:    128,
	})
	if bothInf.TTFTN != 0 || bothInf.TPSN != 0 || math.IsNaN(bothInf.TTFTSum) || math.IsNaN(bothInf.TPSSum) {
		t.Fatalf("non-finite Outcome produced tainted Moments: %+v", bothInf)
	}
}

func TestDecayTauSmallRateDoesNotOverflowDuration(t *testing.T) {
	cell := DecayedCell{
		Attempts:      10,
		TTFTN:         1,
		TTFTSum:       -0.5,
		TPSN:          1,
		TPSSum:        3.5,
		RateAttempts:  20,
		RateTTFT:      1e-25,
		RateTPS:       1e-25,
		ExposureHours: 24,
	}
	if cell.Prunable() {
		t.Fatal("cell with active RateAttempts must not be prunable")
	}
	prevTTFTN := cell.TTFTN
	prevTPSN := cell.TPSN
	cell.Fold(10*time.Minute, Moments{Attempts: 1}, TimingBasisTTFB)

	if cell.TauTTFTSeconds <= 0 || cell.TauTTFTSeconds > maxDecayTau.Seconds() {
		t.Fatalf("TauTTFTSeconds=%v outside (0, %v]", cell.TauTTFTSeconds, maxDecayTau.Seconds())
	}
	if cell.TauTPSSeconds <= 0 || cell.TauTPSSeconds > maxDecayTau.Seconds() {
		t.Fatalf("TauTPSSeconds=%v outside (0, %v]", cell.TauTPSSeconds, maxDecayTau.Seconds())
	}
	if cell.TTFTN > prevTTFTN || cell.TPSN > prevTPSN {
		t.Fatalf("Fold grew decayed sample counts instead of decaying: TTFTN %v -> %v, TPSN %v -> %v", prevTTFTN, cell.TTFTN, prevTPSN, cell.TPSN)
	}
}

func TestManualScoreAndOrderKeyGuardNonFiniteInputs(t *testing.T) {
	if got := ManualScore(10, false, math.NaN(), 0, 100); math.IsNaN(got) || math.IsInf(got, 0) || got != 10 {
		t.Fatalf("ManualScore with NaN healthMultiplier = %v, want 10", got)
	}
	if got := ManualScore(10, false, math.Inf(1), 0, 100); math.IsNaN(got) || math.IsInf(got, 0) || got != 10 {
		t.Fatalf("ManualScore with +Inf healthMultiplier = %v, want 10", got)
	}
	if got := ManualOrderKey("seed", "cand", math.NaN()); got != math.MaxFloat64 {
		t.Fatalf("ManualOrderKey(NaN) = %v, want MaxFloat64", got)
	}
	if got := ManualOrderKey("seed", "cand", math.Inf(1)); got != math.MaxFloat64 {
		t.Fatalf("ManualOrderKey(+Inf) = %v, want MaxFloat64", got)
	}

	ranked := RankManual([]ManualCandidate{
		{Priority: 1, Weight: 0, HealthMultiplier: math.NaN(), StableKey: "zero-nan"},
		{Priority: 1, Weight: 10, HealthMultiplier: math.NaN(), StableKey: "healthy"},
	}, ManualModePriorityWeighted, false, "seed-1")
	if len(ranked) != 2 || ranked[0] != 1 {
		t.Fatalf("RankManual promoted zero-weight NaN candidate ahead of positive candidate: %v", ranked)
	}
}

func TestCompactionNonFiniteEvidenceAndRate(t *testing.T) {
	ev := CompactionEvidence{Native: math.NaN(), Miss: math.Inf(1)}
	p := ev.NativeProbability()
	if math.IsNaN(p) || math.IsInf(p, 0) || p < 0 || p > 1 {
		t.Fatalf("NativeProbability with non-finite evidence = %v, want finite [0, 1]", p)
	}
	floor := CompactionExplorationFloor(math.NaN(), 4)
	if math.IsNaN(floor) || floor != 0.25 {
		t.Fatalf("CompactionExplorationFloor(NaN, 4) = %v, want 0.25", floor)
	}
}

func TestPriceBasisRejectsNegativeRatesAndOverflow(t *testing.T) {
	if _, err := StaticPriceBasis(ModelPriceRates{Prompt: 500, Completion: -100}, PPM); !errors.Is(err, ErrNoModelPrice) {
		t.Fatalf("StaticPriceBasis mixed negative completion err = %v, want ErrNoModelPrice", err)
	}
	if _, err := EffectivePriceBasis(ModelPriceRates{
		Prompt:       500,
		Completion:   500,
		CacheRead:    -50,
		HasCacheRead: true,
	}, CacheObservation{CoefficientPPM: 500_000, PoolTheoreticalRatePPM: 500_000}, PPM); !errors.Is(err, ErrNoModelPrice) {
		t.Fatalf("EffectivePriceBasis negative CacheRead err = %v, want ErrNoModelPrice", err)
	}
	if _, err := StaticPriceBasis(ModelPriceRates{
		Prompt:     math.MaxInt64 / 100,
		Completion: math.MaxInt64,
	}, PPM); err == nil {
		t.Fatal("StaticPriceBasis expected overflow error when weighted + Completion exceeds MaxInt64")
	}
}
