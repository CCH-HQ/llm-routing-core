// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import (
	"fmt"
	"math"
	"testing"
	"time"
)

func checkProbabilities(t *testing.T, name string, p []float64) {
	t.Helper()
	sum := 0.0
	for i, x := range p {
		if math.IsNaN(x) || math.IsInf(x, 0) || x < 0 {
			t.Fatalf("%s: probability %d is %v (%v)", name, i, x, p)
		}
		sum += x
	}
	if math.Abs(sum-1) > 1e-12 {
		t.Fatalf("%s: probabilities sum to %v (%v)", name, sum, p)
	}
}

func TestBestProbabilitiesBoundedWorkForTinyWeights(t *testing.T) {
	snap, in := perfSnapshot(t, 512)
	for _, n := range []int{8, 32, 128} {
		cands := perfCandidates(in, n)
		pointMass := Input{Strategy: StrategyCustom, Weights: Weights{idxCache: 1}, UAClass: "codex-tui", Snapshot: snap, TimingBasis: TimingBasisTTFB}
		m0, v0 := perfMoments(pointMass, cands)
		limit := bestProbabilities(m0, v0)
		for _, w := range []float64{1e-4, 1e-6, 1e-12, 1e-17, 1e-300} {
			name := fmt.Sprintf("w_reliability=%g/n=%d", w, n)
			input := Input{Strategy: StrategyCustom, Weights: Weights{idxReliability: w, idxCache: 1 - w}, UAClass: "codex-tui", Snapshot: snap, TimingBasis: TimingBasisTTFB}
			m, v := perfMoments(input, cands)
			sd := make([]float64, n)
			bestProbSigmas(m, v, sd)
			if plan := planBestProb(m, sd); plan.nodes > bestProbMaxNodes {
				t.Fatalf("%s: %v integration nodes, above %d", name, plan.nodes, bestProbMaxNodes)
			}
			start := time.Now()
			Decide(input, cands)

			if elapsed := time.Since(start); elapsed > 250*time.Millisecond {
				t.Fatalf("%s: Decide took %v", name, elapsed)
			}
			p := bestProbabilities(m, v)
			checkProbabilities(t, name, p)
			if w <= 1e-12 {
				for i := range p {
					if math.Abs(p[i]-limit[i]) > 1e-6 {
						t.Fatalf("%s: candidate %d probability %v, the point-mass limit gives %v", name, i, p[i], limit[i])
					}
				}
			}
		}
	}
}

func TestBestProbabilitiesTinyAndSubULPSigmas(t *testing.T) {
	p := bestProbabilities([]float64{0, 0}, []float64{1e-300, 1})
	checkProbabilities(t, "sigma 1e-150 against N(0,1)", p)
	if math.Abs(p[0]-0.5) > 1e-9 {
		t.Fatalf("sigma 1e-150 at 0 against N(0,1): %v, want halves", p)
	}
	p = bestProbabilities([]float64{1, 0}, []float64{1e-40, 1})
	checkProbabilities(t, "sub-ULP sigma against N(0,1)", p)
	if want := phi(1); math.Abs(p[0]-want) > 1e-9 {
		t.Fatalf("sub-ULP sigma at 1 against N(0,1): %v, want [%v %v]", p, want, 1-want)
	}
	p = bestProbabilities([]float64{1, 0}, []float64{1e-40, 1e-40})
	checkProbabilities(t, "all sub-ULP", p)
	if p[0] != 1 || p[1] != 0 {
		t.Fatalf("two sub-ULP sigmas at 1 and 0: %v, want [1 0]", p)
	}
	p = bestProbabilities([]float64{0, 0, 0.5}, []float64{1e-12, 1, 1})
	checkProbabilities(t, "sigma 1e-6 among N(·,1)", p)
}
