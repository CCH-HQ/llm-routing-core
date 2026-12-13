// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import (
	"math"
	"testing"
)

func wantSlowdown(n, limit int) float64 {
	psiInt := 0.0
	for k := 1; k <= limit; k++ {
		psiInt += 1 / float64(k)
	}
	psiHalf := -2 * math.Ln2
	for k := 1; k <= limit-n; k++ {
		psiHalf += 2 / float64(2*k-1)
	}
	return math.Exp(psiInt - psiHalf)
}

func relClose(got, want float64) bool { return math.Abs(got-want) <= 1e-9*math.Abs(want) }

func TestSessionLoadPosterior(t *testing.T) {
	if l := sessionLoadFor(5, 0); l.Slowdown != 1 || l.Utilization != 0 || l.Full || l.Limit != 0 {
		t.Fatalf("unlimited key load %+v", l)
	}
	l := sessionLoadFor(3, 9)
	if math.Abs(l.Utilization-0.35) > 1e-15 || !relClose(l.Slowdown, wantSlowdown(3, 9)) || l.Full {
		t.Fatalf("load 3/9 = %+v, want slowdown %v", l, wantSlowdown(3, 9))
	}
	full := sessionLoadFor(12, 10)
	if !full.Full || math.Abs(full.Utilization-10.5/11) > 1e-15 || !relClose(full.Slowdown, wantSlowdown(10, 10)) {
		t.Fatalf("over-limit load %+v, want slowdown %v", full, wantSlowdown(10, 10))
	}

	prev := 1.0
	for n := 0; n <= 10; n++ {
		f := sessionLoadFor(float64(n), 10).Slowdown
		if f <= prev {
			t.Fatalf("slowdown at n=%d is %v after %v", n, f, prev)
		}
		prev = f
	}
	if sessionLoadFor(0, 50).Slowdown >= sessionLoadFor(0, 5).Slowdown {
		t.Fatal("a larger limit must leave more headroom at zero sessions")
	}
}

func sessionSnapshot(sessions map[string]float64) *Snapshot {
	cells := buildCells("org", Subject{ModelID: "rt"}, UAClassUnknown, map[string][4]float64{
		"busy": {300, 15, math.Log(1), math.Log(50)},
		"idle": {300, 15, math.Log(1), math.Log(50)},
	})
	snap := Build(EstimateInput{OrganizationID: "org", Basis: TimingBasisTTFB, Cells: cells})
	snap.Version = 1
	snap.RealtimeSessions = sessions
	return &snap
}

func TestDecideSessionLoadFollowsDerivation(t *testing.T) {
	snap := sessionSnapshot(map[string]float64{"busy": 8, "idle": 1})
	busy := Candidate{ProviderKeyID: "busy", ModelID: "rt", Price: 1, PriceKnown: true, RealtimeSessionLimit: 10}
	idle := Candidate{ProviderKeyID: "idle", ModelID: "rt", Price: 1, PriceKnown: true, RealtimeSessionLimit: 10}
	for _, strategy := range []Strategy{StrategySpeed, StrategySuccess} {
		res := Decide(Input{TimingBasis: TimingBasisTTFB, Strategy: strategy, UAClass: UAClassUnknown, Snapshot: snap}, []Candidate{busy, idle})
		requireFiniteResult(t, res)
		pBusy, pIdle := res.Decisions[0].Probability, res.Decisions[1].Probability
		if !(pBusy < pIdle && pBusy >= res.Floor && pBusy > 0 && res.Floor > 0) {
			t.Fatalf("%s: busy %v idle %v floor %v", strategy, pBusy, pIdle, res.Floor)
		}

		plain := busy
		plain.RealtimeSessionLimit = 0
		base := Decide(Input{TimingBasis: TimingBasisTTFB, Strategy: strategy, UAClass: UAClassUnknown, Snapshot: snap}, []Candidate{plain, idle}).Decisions[0]
		d := res.Decisions[0]
		rho := (8 + 0.5) / 11
		f := wantSlowdown(8, 10)
		wantT := (1-d.FailureMean)*base.SuccessSeconds*f + d.FailureMean*(d.WasteSeconds+d.RestSeconds)
		if !relClose(d.ExpectedSeconds, wantT) || !relClose(d.SessionSlowdown, f) ||
			d.RealtimeSessions != 8 || d.RealtimeSessionLimit != 10 || math.Abs(d.SessionUtilization-rho) > 1e-15 {
			t.Fatalf("%s: busy decision %+v, want T %v slowdown %v", strategy, d, wantT, f)
		}
		w, s := res.Weights[idxTime], res.Scales[idxTime]
		wantDiff := -w * (math.Log(wantT) - math.Log(base.ExpectedSeconds)) / s
		if got := d.Utility - base.Utility; !relClose(got, wantDiff) {
			t.Fatalf("%s: utility shift %v, want %v", strategy, got, wantDiff)
		}
		if d.Spilled {
			t.Fatalf("%s: a key below its limit must not spill", strategy)
		}
	}

	shareOf := func(s Strategy) float64 {
		return Decide(Input{TimingBasis: TimingBasisTTFB, Strategy: s, UAClass: UAClassUnknown, Snapshot: snap}, []Candidate{busy, idle}).Decisions[0].BestProbability
	}
	if !(shareOf(StrategySpeed) < shareOf(StrategySuccess)) {
		t.Fatalf("speed priority must react to session load most: speed %v success %v", shareOf(StrategySpeed), shareOf(StrategySuccess))
	}
}

func TestDecideSessionLoadMonotoneAndFull(t *testing.T) {
	for _, strategy := range []Strategy{StrategySpeed, StrategySuccess} {
		prevU, prevP := math.Inf(1), 1.0
		for n := 0.0; n <= 10; n++ {
			snap := sessionSnapshot(map[string]float64{"busy": n, "idle": 0})
			res := Decide(Input{TimingBasis: TimingBasisTTFB, Strategy: strategy, UAClass: UAClassUnknown, Snapshot: snap}, []Candidate{
				{ProviderKeyID: "busy", ModelID: "rt", RealtimeSessionLimit: 10},
				{ProviderKeyID: "idle", ModelID: "rt", RealtimeSessionLimit: 10},
			})
			requireFiniteResult(t, res)
			d := res.Decisions[0]
			if d.Utility >= prevU || d.Probability > prevP || d.Probability < res.Floor || res.Floor <= 0 {
				t.Fatalf("%s n=%v: utility %v (prev %v) probability %v (prev %v) floor %v", strategy, n, d.Utility, prevU, d.Probability, prevP, res.Floor)
			}
			if n == 1 && d.Probability >= 0.5 {
				t.Fatalf("%s: one session must already lower the share below an idle twin, got %v", strategy, d.Probability)
			}
			prevU, prevP = d.Utility, d.Probability
			if full := n >= 10; d.Spilled != full {
				t.Fatalf("%s n=%v: spilled %v", strategy, n, d.Spilled)
			}
		}
	}
}
