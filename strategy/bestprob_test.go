// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import (
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
	"testing"
	"time"

	"gonum.org/v1/gonum/integrate/quad"
)

const perfOp = "conversation.chat_completions.create"

var perfUAs = []string{"codex-tui", "bun", "codex desktop", "claude-cli", "kelivo", "go-http-client"}

func perfOrg(nKeys, nModels, nUA int, seed uint64) EstimateInput {
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	deltas := map[CellKey]Moments{}
	logPrices := map[string]float64{}
	coefficients := map[string]float64{}
	for k := range nKeys {
		key := fmt.Sprintf("01J%023d", k)
		failRate := 0.01 + 0.3*rng.Float64()*rng.Float64()
		lt := math.Log(1.5+6*rng.Float64()) + 0.1*rng.NormFloat64()
		lr := math.Log(20+60*rng.Float64()) + 0.1*rng.NormFloat64()
		for m := range nModels {
			subject := Subject{ModelID: fmt.Sprintf("model-%03d", m), Operation: perfOp}
			logPrices[KeyID(key, subject)] = math.Log(0.5 + 2.5*rng.Float64())
			if rng.IntN(2) == 0 {
				coefficients[KeyID(key, subject)] = 0.4 + 0.6*rng.Float64()
			}
			for u := range nUA {
				n := float64(5 + rng.IntN(300))
				f := math.Round(n * failRate * (0.5 + rng.Float64()))
				ok := n - f
				deltas[CellKey{OrganizationID: "org", ProviderKeyID: key, ModelID: subject.ModelID, Operation: perfOp, UAClass: perfUAs[u%len(perfUAs)]}] = Moments{
					Attempts: n, Failures: f, WasteSum: f * 8,
					TTFTN: ok, TTFTSum: ok * lt, TTFTSq: ok * (lt*lt + 0.4),
					TPSN: ok, TPSSum: ok * lr, TPSSq: ok * (lr*lr + 0.4),
					OutputN: ok, OutputSum: ok * 300,
				}
			}
		}
	}
	cells := map[CellKey]DecayedCell{}
	for key, m := range Rollup(deltas) {
		var c DecayedCell
		c.Fold(time.Minute, m, TimingBasisTTFB)
		cells[key] = c
	}
	return EstimateInput{OrganizationID: "org", Basis: TimingBasisTTFB, Cells: cells, CacheCoefficients: coefficients, LogPrices: logPrices}
}

func perfCandidates(in EstimateInput, n int) []Candidate {
	subject := Subject{ModelID: "model-000", Operation: perfOp}
	out := make([]Candidate, 0, n)
	for k := range n {
		key := fmt.Sprintf("01J%023d", k)
		c := Candidate{ProviderKeyID: key, ModelID: subject.ModelID, Operation: perfOp}
		if lp, ok := in.LogPrices[KeyID(key, subject)]; ok {
			c.Price, c.PriceKnown = math.Exp(lp), true
		}
		if v, ok := in.CacheCoefficients[KeyID(key, subject)]; ok {
			c.CacheCoefficient, c.HasCacheCoefficient, c.PriceFromCache = v, true, true
		}
		out = append(out, c)
	}
	return out
}

var perfSink any

var perfSizes = []int{2, 8, 32, 128, 512}

func perfSnapshot(tb testing.TB, nKeys int) (*Snapshot, EstimateInput) {
	tb.Helper()
	in := perfOrg(nKeys, 4, 3, 1)
	snap := Build(in)
	snap.Version = 7
	return &snap, in
}

func perfMoments(input Input, cands []Candidate) ([]float64, []float64) {
	set := prepareSet(input, cands)
	means, vars := make([]float64, len(cands)), make([]float64, len(cands))
	for i, c := range cands {
		_, means[i], vars[i] = evaluate(c, set.preps[i], set.weights, set.scales, set.basis)
	}
	return means, vars
}

// BenchmarkPerfDecide handles benchmark perf decide.
func BenchmarkPerfDecide(b *testing.B) {
	snap, in := perfSnapshot(b, 512)
	for _, n := range perfSizes {
		cands := perfCandidates(in, n)
		input := Input{Strategy: StrategySuccess, UAClass: "codex-tui", Snapshot: snap, TimingBasis: TimingBasisTTFB}
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				perfSink = Decide(input, cands)
			}
		})
	}
}

func bestProbabilitiesGaussHermite(means, vars []float64) []float64 {
	const nodes = 40
	x, wts := make([]float64, nodes), make([]float64, nodes)
	quad.Hermite{}.FixedLocations(x, wts, math.Inf(-1), math.Inf(1))
	n := len(means)
	out := make([]float64, n)
	if n == 1 {
		out[0] = 1
		return out
	}
	total := 0.0
	for i := range n {
		sum := 0.0
		scale := math.Sqrt(2 * vars[i])
		for k := range x {
			u := means[i] + scale*x[k]
			prod := wts[k]
			for j := range n {
				if j != i {
					prod *= phi((u - means[j]) / math.Sqrt(vars[j]))
				}
			}
			sum += prod
		}
		out[i] = sum / math.Sqrt(math.Pi)
		total += out[i]
	}
	for i := range out {
		out[i] /= total
	}
	return out
}

func bestProbabilitiesReference(means, vars []float64) []float64 {
	n := len(means)
	out := make([]float64, n)
	if n == 1 {
		out[0] = 1
		return out
	}
	sMin, cut := math.Inf(1), math.Inf(-1)
	for i, v := range vars {
		if v > 0 {
			sMin = math.Min(sMin, math.Sqrt(v))
		} else {
			cut = math.Max(cut, means[i])
		}
	}
	for i := range n {
		if vars[i] == 0 {
			continue
		}
		si := math.Sqrt(vars[i])
		lo, hi := math.Max(means[i]-12*si, cut), means[i]+12*si
		if lo >= hi {
			continue
		}
		perSigma := 16.0
		if lo == cut {
			perSigma = 1024
		}
		g := max(401, int(math.Ceil((hi-lo)/(sMin/perSigma)))|1)
		h := (hi - lo) / float64(g-1)
		sum := 0.0
		for k := range g {
			u := lo + float64(k)*h
			w := h / 3
			switch {
			case k == 0 || k == g-1:
			case k%2 == 1:
				w *= 4
			default:
				w *= 2
			}
			z := (u - means[i]) / si
			prod := math.Exp(-z*z/2) / (si * math.Sqrt(2*math.Pi))
			for j := range n {
				if j != i && vars[j] > 0 {
					prod *= phi((u - means[j]) / math.Sqrt(vars[j]))
				}
			}
			sum += w * prod
		}
		out[i] = sum
	}
	tied := 0
	for i := range n {
		if vars[i] == 0 && means[i] == cut {
			tied++
		}
	}
	for i := range n {
		if vars[i] == 0 && means[i] == cut {
			p := 1.0
			for j := range n {
				if vars[j] > 0 {
					p *= phi((cut - means[j]) / math.Sqrt(vars[j]))
				}
			}
			out[i] = p / float64(tied)
		}
	}
	total := 0.0
	for _, v := range out {
		total += v
	}
	for i := range out {
		out[i] /= total
	}
	return out
}

func TestPerfBestProbabilitiesAccuracy(t *testing.T) {
	snap, in := perfSnapshot(t, 512)
	type set struct {
		name        string
		means, vars []float64
	}
	sets := []set{}
	for _, n := range []int{2, 8, 32, 128} {
		m, v := perfMoments(Input{Strategy: StrategySuccess, UAClass: "codex-tui", Snapshot: snap, TimingBasis: TimingBasisTTFB}, perfCandidates(in, n))
		sets = append(sets, set{fmt.Sprintf("org/n=%d", n), m, v})
	}
	for _, n := range []int{4, 16, 64} {
		cands := perfCandidates(in, n)
		for k := range max(1, n/8) {
			cands[k].ProviderKeyID = fmt.Sprintf("new-key-%03d", k)
		}
		m, v := perfMoments(Input{Strategy: StrategySuccess, UAClass: "codex-tui", Snapshot: snap, TimingBasis: TimingBasisTTFB}, cands)
		sets = append(sets, set{fmt.Sprintf("org+new/n=%d", n), m, v})
	}
	rng := rand.New(rand.NewPCG(9, 9))
	for trial := range 40 {
		n := 2 + rng.IntN(60)
		m, v := make([]float64, n), make([]float64, n)
		spread := []float64{0.05, 0.5, 3}[trial%3]
		for i := range n {
			m[i] = spread * rng.NormFloat64()
			s := math.Exp(-3 + 3.5*rng.Float64())
			v[i] = s * s
		}
		sets = append(sets, set{fmt.Sprintf("random/%d/n=%d/spread=%v", trial, n, spread), m, v})
	}

	for _, n := range []int{3, 16, 64} {
		cands := perfCandidates(in, n)
		input := Input{Strategy: StrategyCustom, Weights: Weights{idxCache: 1}, UAClass: "codex-tui", Snapshot: snap, TimingBasis: TimingBasisTTFB}
		m, v := perfMoments(input, cands)
		points := 0
		for _, x := range v {
			if x == 0 {
				points++
			}
		}
		if points == 0 || points == n {
			t.Fatalf("cache-only n=%d: %d deterministic candidates, want a mix", n, points)
		}
		sets = append(sets, set{fmt.Sprintf("cache-only/n=%d", n), m, v})
	}
	for trial := range 20 {
		n := 2 + rng.IntN(30)
		m, v := make([]float64, n), make([]float64, n)
		for i := range n {
			m[i] = rng.NormFloat64()
			if rng.IntN(3) > 0 {
				s := math.Exp(-2 + 2.5*rng.Float64())
				v[i] = s * s
			}
		}
		if trial%4 == 0 && n > 2 {
			m[1] = m[0]
			v[0], v[1] = 0, 0
		}
		sets = append(sets, set{fmt.Sprintf("points/%d/n=%d", trial, n), m, v})
	}
	worst := 0.0
	for _, s := range sets {
		ref := bestProbabilitiesReference(s.means, s.vars)
		got := bestProbabilities(s.means, s.vars)
		setErr, sum := 0.0, 0.0
		for i := range ref {
			setErr = math.Max(setErr, math.Abs(got[i]-ref[i]))
			sum += got[i]
		}
		if math.Abs(sum-1) > 1e-12 {
			t.Fatalf("%s: probabilities sum to %v", s.name, sum)
		}
		if setErr > 1e-10 {
			t.Errorf("%s: max abs error %.3e > 1e-10", s.name, setErr)
		}
		worst = math.Max(worst, setErr)
	}
	t.Logf("%d sets: max abs error against the reference %.3e", len(sets), worst)
}

func TestBestProbabilitiesDeterministicUtilities(t *testing.T) {
	p := bestProbabilities([]float64{1, 3, 3, 2}, []float64{0, 0, 0, 0})
	if p[0] != 0 || p[3] != 0 || math.Abs(p[1]-0.5) > 1e-15 || math.Abs(p[2]-0.5) > 1e-15 {
		t.Fatalf("deterministic utilities %v, want [0 0.5 0.5 0]", p)
	}
	p = bestProbabilities([]float64{100, 0, 1}, []float64{0, 1, 1})
	if p[0] != 1 || p[1] != 0 || p[2] != 0 {
		t.Fatalf("dominating deterministic utility %v, want [1 0 0]", p)
	}

	p = bestProbabilities([]float64{0, 0}, []float64{0, 1})
	if math.Abs(p[0]-0.5) > 1e-10 || math.Abs(p[1]-0.5) > 1e-10 {
		t.Fatalf("deterministic against N(0,1) %v, want halves", p)
	}
}

func TestBestProbabilitiesPanicsOnInvalidMoments(t *testing.T) {
	for _, tc := range []struct {
		name        string
		means, vars []float64
	}{
		{"negative variance", []float64{0, 1}, []float64{1, -1e-9}},
		{"NaN variance", []float64{0, 1}, []float64{1, math.NaN()}},
		{"infinite mean", []float64{math.Inf(-1), 1}, []float64{1, 1}},
		{"NaN mean", []float64{math.NaN(), 1}, []float64{1, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("want a panic")
				}
			}()
			bestProbabilities(tc.means, tc.vars)
		})
	}
}

func TestPerfDecideOrderUnchanged(t *testing.T) {
	snap, in := perfSnapshot(t, 512)
	top := func(p []float64) []int {
		idx := make([]int, len(p))
		for i := range idx {
			idx[i] = i
		}
		sort.SliceStable(idx, func(x, y int) bool { return p[idx[x]] > p[idx[y]] })
		return idx[:min(3, len(idx))]
	}
	for _, n := range perfSizes {
		m, v := perfMoments(Input{Strategy: StrategySuccess, UAClass: "codex-tui", Snapshot: snap, TimingBasis: TimingBasisTTFB}, perfCandidates(in, n))
		a, b := bestProbabilitiesGaussHermite(m, v), bestProbabilities(m, v)
		diff := 0.0
		for i := range a {
			diff = math.Max(diff, math.Abs(a[i]-b[i]))
		}
		ta, tb := top(a), top(b)
		t.Logf("n=%d: max |Δπ| = %.2e, top-3 Gauss–Hermite %v, grid %v", n, diff, ta, tb)
		if diff > 5e-4 {
			t.Errorf("n=%d: max |Δπ| = %.2e > 5e-4", n, diff)
		}
		if fmt.Sprint(ta) != fmt.Sprint(tb) {
			t.Errorf("n=%d: top-3 changed from %v to %v", n, ta, tb)
		}
	}
}
