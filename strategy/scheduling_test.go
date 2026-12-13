// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	opChat  = "conversation.chat_completions.create"
	opImage = "image.generate"
)

func TestWeightsForRankOrderCentroid(t *testing.T) {
	want := []float64{25.0 / 48, 13.0 / 48, 7.0 / 48, 3.0 / 48}
	for _, s := range []Strategy{StrategySpeed, StrategySuccess} {
		w := WeightsFor(s)
		sum := 0.0
		for _, v := range w {
			if v <= 0 {
				t.Fatalf("%s: every criterion must carry weight, got %v", s, w)
			}
			sum += v
		}
		if math.Abs(sum-1) > 1e-12 {
			t.Fatalf("%s: weights sum %v", s, sum)
		}
		for k, c := range s.PriorityOrder() {
			got := 0.0
			for i, name := range Criteria {
				if name == c {
					got = w[i]
				}
			}
			if math.Abs(got-want[k]) > 1e-12 {
				t.Fatalf("%s rank %d (%s) = %v, want %v", s, k, c, got, want[k])
			}
		}
	}
	if w := WeightsFor(StrategySuccess); w[idxReliability] <= w[idxCache] || w[idxReliability] <= w[idxTime] {
		t.Fatalf("success-rate priority must weigh failure rate most: %v", w)
	}
	if w := WeightsFor(StrategySpeed); w[idxTime] <= w[idxReliability] {
		t.Fatalf("speed priority must weigh expected time most: %v", w)
	}

}

func TestStrategyMapping(t *testing.T) {
	for group, want := range map[string]Strategy{"ttft_priority": StrategySpeed, "success_rate_priority": StrategySuccess} {
		if got, ok := StrategyFromGroup(group); !ok || got != want {
			t.Fatalf("%s → %s %v", group, got, ok)
		}
	}
	if _, ok := StrategyFromGroup("manual"); ok {
		t.Fatal("manual is not a unified strategy")
	}
	for cfg, want := range map[string]Strategy{"speed": StrategySpeed, "success_rate": StrategySuccess, "custom": StrategyCustom} {
		if got, ok := StrategyFromConfig(cfg); !ok || got != want {
			t.Fatalf("%s → %s %v", cfg, got, ok)
		}
	}
	if _, ok := StrategyFromConfig("manual"); ok {
		t.Fatal("manual is not a unified strategy")
	}
}

func TestDerivedConstants(t *testing.T) {
	if math.Abs(MinExplorationRatePerHour-9/4.006) > 1e-12 {
		t.Fatalf("λ_min = %v", MinExplorationRatePerHour)
	}
	if RefreshInterval(0) != MaxRefreshInterval || RefreshInterval(1) != MaxRefreshInterval {
		t.Fatal("idle pools refresh at the upper bound")
	}
	if got := RefreshInterval(3600 * 3 / 30.0); got != 30*time.Second {
		t.Fatalf("0.1/s pool: interval %v, want 30s", got)
	}
	if RefreshInterval(1e6) != MinRefreshInterval {
		t.Fatal("busy pools refresh at the lower bound")
	}
	basis := priceBasis{positive: 2}
	static := Candidate{Price: 1, PriceKnown: true}
	effective := Candidate{Price: 1, PriceKnown: true, PriceFromCache: true}
	if basis.sigmaFor(static) != PriceSigmaStaticSpread || basis.sigmaFor(effective) != PriceSigmaEffective {
		t.Fatal("all-static sets compare static prices by the discount spread")
	}
	basis.anyEffective = true
	if basis.sigmaFor(static) != PriceSigmaStaticMixed {
		t.Fatal("static prices next to effective prices carry the full static deviation")
	}
}

func TestClassifyUA(t *testing.T) {
	cases := map[string]string{
		"codex-tui/0.160.0 (Mac OS 15.6.1; arm64) iTerm.app/3.5.14": "codex-tui",
		"claude-cli/2.0.1 (external, cli)":                          "claude-cli",
		"Bun/1.2.3":                                                 "bun",
		"":                                                          UAClassUnknown,
		"   ":                                                       UAClassUnknown,
		"Codex Desktop/1.0":                                         "codex desktop",
		"<script>/x":                                                "script",
	}
	for ua, want := range cases {
		if got := ClassifyUA(ua); got != want {
			t.Fatalf("ClassifyUA(%q) = %q, want %q", ua, got, want)
		}
	}
	if got := ClassifyUA("abcdefghijklmnopqrstuvwxyz0123456789abcdef/1"); len(got) != maxUAClassLen {
		t.Fatalf("long product names are truncated, got %q", got)
	}
}

func TestDeltaRoundTripAndMerge(t *testing.T) {
	cell := CellKey{OrganizationID: "org", ProviderKeyID: "k1", ModelID: "m1", Operation: opChat, UAClass: "codex-tui"}
	a := MomentsOf(Outcome{Cell: cell, DurationSeconds: 10, Basis: TimingBasisTTFT, TTFBSeconds: 1, TTFTSeconds: 2, OutputTokens: 400})
	b := MomentsOf(Outcome{Cell: cell, Failed: true, DurationSeconds: 1.5})
	c := MomentsOf(Outcome{Cell: cell, Failed: true, DurationSeconds: 0.5})
	fields := map[string]string{}
	for _, m := range []Moments{a, b, c} {
		for _, f := range DeltaFields(cell, m) {
			cur, ok := fields[f.Field]
			v := f.Value
			if ok {
				prev, err := strconv.ParseFloat(cur, 64)
				if err != nil {
					t.Fatal(err)
				}
				v += prev
			}
			fields[f.Field] = strconv.FormatFloat(v, 'g', -1, 64)
		}
	}
	parsed, err := ParseDelta(fields)
	if err != nil {
		t.Fatal(err)
	}
	got := parsed[cell]
	if got.Attempts != 3 || got.Failures != 2 {
		t.Fatalf("merged = %+v", got)
	}
	if math.Abs(got.WasteSum-2) > 1e-12 || got.TTFTN != 1 || math.Abs(got.TTFTSum-math.Log(2)) > 1e-12 {
		t.Fatalf("merged = %+v", got)
	}
	if got.TPSN != 1 || math.Abs(got.TPSSum-math.Log(400.0/8)) > 1e-12 {
		t.Fatalf("tps moments = %+v", got)
	}
	if _, err := ParseDelta(map[string]string{"bad": "1"}); err == nil {
		t.Fatal("malformed field must fail")
	}
	if _, err := ParseDelta(map[string]string{EncodeCell(cell) + metricSep + "zz": "1"}); err == nil {
		t.Fatal("unknown metric must fail")
	}

	older := map[string]string{EncodeCell(cell) + metricSep + "n": "2", "\x1dorg\x1fk1\x1f5000\x1f9\x1es": "0.4"}
	for _, name := range []string{"ov", "cs", "cm", "ocm"} {
		older[EncodeCell(cell)+metricSep+name] = "3"
	}
	if kept, err := ParseDelta(older); err != nil || len(kept) != 1 || kept[cell] != (Moments{Attempts: 2}) {
		t.Fatalf("fields of an older version must be skipped: %+v, %v", kept, err)
	}

	legacy := strings.Join([]string{"org", "k1", "m1", "codex-tui"}, fieldSep) + metricSep + "n"
	if _, err := ParseDelta(map[string]string{legacy: "1"}); err == nil {
		t.Fatal("a field without the request type segment must fail")
	}
	rolled := Rollup(parsed)
	if len(rolled) != 4 || rolled[CellKey{OrganizationID: "org", ModelID: "m1", Operation: opChat}].Attempts != 3 {
		t.Fatalf("rollup = %+v", rolled)
	}

	if m := MomentsOf(Outcome{DurationSeconds: 2.2, Basis: TimingBasisTTFT, TTFTSeconds: 2, OutputTokens: 400}); m.TPSN != 0 {
		t.Fatal("generation shorter than 0.5 s must not produce a TPS sample")
	}
}

func TestMomentsOfTimingBasis(t *testing.T) {
	o := Outcome{DurationSeconds: 12, TTFBSeconds: 2, TTFTSeconds: 4, OutputTokens: 400}
	o.Basis = TimingBasisTTFB
	byFirstByte := MomentsOf(o)
	if math.Abs(byFirstByte.TTFTSum-math.Log(2)) > 1e-12 || math.Abs(byFirstByte.TPSSum-math.Log(400.0/10)) > 1e-12 {
		t.Fatalf("ttfb moments = %+v", byFirstByte)
	}
	o.Basis = TimingBasisTTFT
	byFirstContent := MomentsOf(o)
	if math.Abs(byFirstContent.TTFTSum-math.Log(4)) > 1e-12 || math.Abs(byFirstContent.TPSSum-math.Log(400.0/8)) > 1e-12 {
		t.Fatalf("ttft moments = %+v", byFirstContent)
	}

	noFirstByte := Outcome{DurationSeconds: 12, Basis: TimingBasisTTFB, TTFTSeconds: 4, OutputTokens: 400}
	if m := MomentsOf(noFirstByte); m.TTFTN != 0 || m.TPSN != 0 || m.OutputN != 1 {
		t.Fatalf("missing first byte must not produce timing samples: %+v", m)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("an outcome without a timing basis must panic")
		}
	}()
	MomentsOf(Outcome{DurationSeconds: 3, TTFTSeconds: 1, OutputTokens: 100})
}

func TestTimingParamsPerBasis(t *testing.T) {
	ttft := timingFor(TimingBasisTTFT)
	if ttft.firstSeconds != 7.10 || ttft.tps != 42.0 || ttft.driftFirstHours != 2.471 || ttft.driftTPSHours != 2.945 || ttft.scaleTime != 0.3210 {
		t.Fatalf("ttft params %+v", ttft)
	}
	ttfb := timingFor(TimingBasisTTFB)
	if !(ttfb.firstSeconds < ttft.firstSeconds && ttfb.tps < ttft.tps) {
		t.Fatalf("ttfb params %+v", ttfb)
	}
	succ := func(b TimingBasis) float64 {
		p := ColdPool(b)
		return p.Pool.TTFTSeconds() + p.OutputTokens*p.Pool.SecondsPerToken()
	}
	if r := succ(TimingBasisTTFB) / succ(TimingBasisTTFT); r < 0.8 || r > 1.25 {
		t.Fatalf("cold success seconds ttfb/ttft = %v", r)
	}
	if ColdScales(TimingBasisTTFB).Values[idxTime] != ttfb.scaleTime || ColdHyper(TimingBasisTTFB).TPSTau2Key != ttfb.tau2TPSKey {
		t.Fatal("cold priors must follow the basis")
	}
}

func TestBasisSwitchFadesOldSamples(t *testing.T) {
	var c DecayedCell
	old := MomentsOf(Outcome{DurationSeconds: 12, Basis: TimingBasisTTFT, TTFBSeconds: 2, TTFTSeconds: 4, OutputTokens: 400})
	for range 60 {
		m := old
		m.Attempts, m.TTFTN, m.TTFTSum, m.TTFTSq = 10, 10, 10*old.TTFTSum, 10*old.TTFTSq
		m.TPSN, m.TPSSum, m.TPSSq = 10, 10*old.TPSSum, 10*old.TPSSq
		c.Fold(time.Minute, m, TimingBasisTTFT)
	}
	oldWeight := c.TPSN
	fresh := MomentsOf(Outcome{DurationSeconds: 12, Basis: TimingBasisTTFB, TTFBSeconds: 2, TTFTSeconds: 4, OutputTokens: 400})
	for range 180 {
		m := fresh
		m.Attempts, m.TTFTN, m.TTFTSum, m.TTFTSq = 10, 10, 10*fresh.TTFTSum, 10*fresh.TTFTSq
		m.TPSN, m.TPSSum, m.TPSSq = 10, 10*fresh.TPSSum, 10*fresh.TPSSq
		c.Fold(time.Minute, m, TimingBasisTTFB)
	}

	mean := c.TPSSum / c.TPSN
	if math.Abs(mean-math.Log(400.0/10)) > 0.01*math.Abs(math.Log(400.0/10)-math.Log(400.0/8)) {
		t.Fatalf("ln TPS mean %v after switching, want close to %v (old weight was %v)", mean, math.Log(400.0/10), oldWeight)
	}
	key := CellKey{OrganizationID: "org", ProviderKeyID: "k", ModelID: "m", Operation: opChat}
	snap := Build(EstimateInput{OrganizationID: "org", Basis: TimingBasisTTFB, Cells: map[CellKey]DecayedCell{key: c, {OrganizationID: "org", ModelID: "m", Operation: opChat}: c}})
	if snap.TimingBasis != TimingBasisTTFB {
		t.Fatalf("snapshot basis %q", snap.TimingBasis)
	}
	res := Decide(Input{TimingBasis: TimingBasisTTFB, Strategy: StrategySpeed, Snapshot: &snap}, []Candidate{{ProviderKeyID: "k", ModelID: "m", Operation: opChat}})
	if ev := EvidenceFor(res, 0, "", 1); ev.TimingBasis != TimingBasisTTFB || math.Abs(ev.TPS-40) > 1 {
		t.Fatalf("evidence basis %q tps %v", ev.TimingBasis, ev.TPS)
	}
}

func TestDecayedCellFold(t *testing.T) {
	var c DecayedCell
	c.Fold(0, Moments{Attempts: 100, Failures: 10}, TimingBasisTTFB)

	for range 60 {
		c.Fold(time.Minute, Moments{Attempts: 100.0 / 60}, TimingBasisTTFB)
	}
	rate := c.AttemptRatePerHour()
	if rate < 170 || rate > 210 {
		t.Fatalf("rate %v per hour", rate)
	}
	tau := decayTau(driftRatioFailureHours, rate)
	if math.Abs(tau.Hours()-math.Sqrt(driftRatioFailureHours/rate)) > 1e-9 {
		t.Fatalf("tau %v", tau)
	}
	before := c.Failures
	c.Fold(tau, Moments{}, TimingBasisTTFB)
	if math.Abs(c.Failures-before/math.E) > 1e-6*before {
		t.Fatalf("after one time constant failures %v, want %v", c.Failures, before/math.E)
	}
	if decayTau(driftRatioFailureHours, 0) != maxDecayTau || decayTau(driftRatioFailureHours, 1e-9) != maxDecayTau {
		t.Fatal("no traffic keeps the maximum memory")
	}
	var empty DecayedCell
	empty.Fold(48*time.Hour, Moments{Attempts: 1e-9}, TimingBasisTTFB)
	if !empty.Prunable() {
		t.Fatal("a fully forgotten cell is prunable")
	}
}

func TestBestProbabilities(t *testing.T) {
	p := bestProbabilities([]float64{0, 0, 0}, []float64{1, 1, 1})
	for _, v := range p {
		if math.Abs(v-1.0/3) > 1e-6 {
			t.Fatalf("identical candidates %v", p)
		}
	}
	p = bestProbabilities([]float64{0.5, 0}, []float64{0.3, 0.2})
	want := phi(0.5 / math.Sqrt(0.5))
	if math.Abs(p[0]-want) > 1e-6 || math.Abs(p[0]+p[1]-1) > 1e-12 {
		t.Fatalf("two candidates %v, want %v", p, want)
	}
	if got := bestProbabilities([]float64{3}, []float64{1}); got[0] != 1 {
		t.Fatal("single candidate takes everything")
	}
}

func TestOrderKeyFirstPickFrequency(t *testing.T) {
	probs := []float64{0.6, 0.3, 0.1}
	rng := rand.New(rand.NewPCG(1, 2))
	counts := make([]int, len(probs))
	const n = 200000
	for range n {
		best, bestKey := 0, math.Inf(1)
		for i, p := range probs {
			if k := OrderKey(rng.Float64()*(1-1e-16)+1e-17, p); k < bestKey {
				best, bestKey = i, k
			}
		}
		counts[best]++
	}
	for i, p := range probs {
		got := float64(counts[i]) / n
		if math.Abs(got-p) > 4*math.Sqrt(p*(1-p)/n) {
			t.Fatalf("candidate %d first-pick share %v, want %v", i, got, p)
		}
	}
}

func TestEstimateObserve(t *testing.T) {
	e := ColdPool(TimingBasisTTFB).NewKey
	before := e.FailureMean()
	after := e.Observe(Moments{Attempts: 5, Failures: 5, WasteSum: 50})
	if after.FailureMean() <= before || after.Attempts != 5 {
		t.Fatalf("failure mean %v → %v", before, after.FailureMean())
	}
	fast := e.Observe(Moments{Attempts: 20, TTFTN: 20, TTFTSum: 20 * math.Log(0.5), TTFTSq: 20 * math.Log(0.5) * math.Log(0.5)})
	if fast.TTFTMu >= e.TTFTMu || fast.TTFTMuVar >= e.TTFTMuVar {
		t.Fatalf("ttft posterior %v/%v → %v/%v", e.TTFTMu, e.TTFTMuVar, fast.TTFTMu, fast.TTFTMuVar)
	}
	if same := e.Observe(Moments{}); same != e {
		t.Fatal("empty overlay leaves the estimate unchanged")
	}
}

func buildCells(org string, subject Subject, ua string, keys map[string][4]float64) map[CellKey]DecayedCell {
	deltas := map[CellKey]Moments{}
	for key, v := range keys {
		n, f, lt, lr := v[0], v[1], v[2], v[3]
		ok := n - f
		deltas[CellKey{OrganizationID: org, ProviderKeyID: key, ModelID: subject.ModelID, Operation: subject.Operation, UAClass: ua}] = Moments{
			Attempts: n, Failures: f, WasteSum: f * 8,
			TTFTN: ok, TTFTSum: ok * lt, TTFTSq: ok * (lt*lt + 0.4),
			TPSN: ok, TPSSum: ok * lr, TPSSq: ok * (lr*lr + 0.4),
			OutputN: ok, OutputSum: ok * 300,
		}
	}
	cells := map[CellKey]DecayedCell{}
	for key, m := range Rollup(deltas) {
		var c DecayedCell
		c.Fold(time.Minute, m, TimingBasisTTFB)
		cells[key] = c
	}
	return cells
}

func TestBuildHierarchicalEstimates(t *testing.T) {
	m1 := Subject{ModelID: "m1", Operation: opChat}
	cells := buildCells("org", m1, "codex-tui", map[string][4]float64{
		"good": {300, 6, math.Log(2), math.Log(50)},
		"bad":  {300, 120, math.Log(4), math.Log(30)},
		"mid":  {300, 30, math.Log(3), math.Log(40)},
	})
	snap := Build(EstimateInput{OrganizationID: "org", Basis: TimingBasisTTFB, Cells: cells,
		CacheCoefficients: map[string]float64{KeyID("good", m1): 0.95, KeyID("bad", m1): 0.4},
		LogPrices:         map[string]float64{KeyID("good", m1): math.Log(1), KeyID("bad", m1): math.Log(2), KeyID("mid", m1): math.Log(1.5)},
	})
	good, _, src := snap.Lookup(TimingBasisTTFB, "good", m1, "codex-tui")
	bad, _, _ := snap.Lookup(TimingBasisTTFB, "bad", m1, "codex-tui")
	if src != SourceUACell || good.FailureMean() >= bad.FailureMean() {
		t.Fatalf("good %v bad %v source %s", good.FailureMean(), bad.FailureMean(), src)
	}
	if good.TTFTSeconds() >= bad.TTFTSeconds() {
		t.Fatalf("ttft good %v bad %v", good.TTFTSeconds(), bad.TTFTSeconds())
	}
	if _, _, s := snap.Lookup(TimingBasisTTFB, "good", m1, "claude-cli"); s != SourceKeyUA {
		t.Fatalf("unseen UA on a known key uses the key prior, got %s", s)
	}
	fresh, pool, s := snap.Lookup(TimingBasisTTFB, "new", m1, "codex-tui")
	if s != SourceNewKey || math.Abs(fresh.FailureMean()-pool.Pool.FailureMean()) > 1e-9 {
		t.Fatalf("new key %v pool %v source %s", fresh.FailureMean(), pool.Pool.FailureMean(), s)
	}
	if _, _, s := snap.Lookup(TimingBasisTTFB, "x", Subject{ModelID: "other-model", Operation: opChat}, ""); s != SourceCold {
		t.Fatalf("unknown model uses cold priors, got %s", s)
	}
	scales := snap.ScalesOf(TimingBasisTTFB, opChat)
	for i, v := range scales.Values {
		if !(v > 0) || math.IsInf(v, 0) || scales.Degrees[i] < 1 {
			t.Fatalf("scale %d = %v (df %v)", i, v, scales.Degrees[i])
		}
	}
	if snap.Pools[m1.PoolID()].CacheMean < 0.67 || snap.Pools[m1.PoolID()].CacheMean > 0.68 {
		t.Fatalf("cache mean %v", snap.Pools[m1.PoolID()].CacheMean)
	}
	if snap.HyperFor(TimingBasisTTFB, opChat).Tau2LogitKey <= 0 {
		t.Fatalf("hyper %+v", snap.Hypers)
	}
}

func TestRequestTypesNeverMoveEachOther(t *testing.T) {
	chat := Subject{ModelID: "m1", Operation: opChat}
	image := Subject{ModelID: "m1", Operation: opImage}
	chatCells := buildCells("org", chat, "codex-tui", map[string][4]float64{
		"a": {300, 6, math.Log(1.5), math.Log(60)},
		"b": {300, 30, math.Log(3), math.Log(40)},
	})
	imageCells := buildCells("org", image, "codex-tui", map[string][4]float64{
		"a": {300, 150, math.Log(40), math.Log(2)},
		"b": {300, 3, math.Log(8), math.Log(9)},
	})
	both := map[CellKey]DecayedCell{}
	for k, c := range chatCells {
		both[k] = c
	}
	for k, c := range imageCells {
		both[k] = c
	}
	alone := Build(EstimateInput{OrganizationID: "org", Basis: TimingBasisTTFB, Cells: chatCells})
	mixed := Build(EstimateInput{OrganizationID: "org", Basis: TimingBasisTTFB, Cells: both})

	for _, key := range []string{"a", "b"} {
		want, wantPool, _ := alone.Lookup(TimingBasisTTFB, key, chat, "codex-tui")
		got, gotPool, _ := mixed.Lookup(TimingBasisTTFB, key, chat, "codex-tui")
		if got != want || gotPool != wantPool {
			t.Fatalf("chat estimate of %s moved by image traffic: %+v vs %+v", key, got, want)
		}
	}
	if mixed.HyperFor(TimingBasisTTFB, opChat) != alone.HyperFor(TimingBasisTTFB, opChat) {
		t.Fatalf("chat hyper moved: %+v vs %+v", mixed.HyperFor(TimingBasisTTFB, opChat), alone.HyperFor(TimingBasisTTFB, opChat))
	}
	if mixed.ScalesOf(TimingBasisTTFB, opChat) != alone.ScalesOf(TimingBasisTTFB, opChat) {
		t.Fatalf("chat scales moved: %+v vs %+v", mixed.ScalesOf(TimingBasisTTFB, opChat), alone.ScalesOf(TimingBasisTTFB, opChat))
	}
	cands := []Candidate{
		{ProviderKeyID: "a", ModelID: "m1", Operation: opChat, Price: 1, PriceKnown: true},
		{ProviderKeyID: "b", ModelID: "m1", Operation: opChat, Price: 1, PriceKnown: true},
	}
	for _, strategy := range []Strategy{StrategySpeed, StrategySuccess} {
		want := Decide(Input{Strategy: strategy, UAClass: "codex-tui", Snapshot: &alone, TimingBasis: TimingBasisTTFB}, cands)
		got := Decide(Input{Strategy: strategy, UAClass: "codex-tui", Snapshot: &mixed, TimingBasis: TimingBasisTTFB}, cands)
		for i := range cands {
			if got.Decisions[i].Probability != want.Decisions[i].Probability {
				t.Fatalf("%s: chat probability of %s moved by image traffic: %v vs %v", strategy, cands[i].ProviderKeyID,
					got.Decisions[i].Probability, want.Decisions[i].Probability)
			}
		}
	}

	imageA, _, _ := mixed.Lookup(TimingBasisTTFB, "a", image, "codex-tui")
	chatA, _, _ := mixed.Lookup(TimingBasisTTFB, "a", chat, "codex-tui")
	if imageA.FailureMean() <= chatA.FailureMean() {
		t.Fatalf("image failure %v must exceed chat failure %v", imageA.FailureMean(), chatA.FailureMean())
	}
}

func TestMixedSetScalesCombineOnlyItsOperations(t *testing.T) {
	chat := Subject{ModelID: "m1", Operation: opChat}
	responses := Subject{ModelID: "m1", Operation: "conversation.responses.create"}
	image := Subject{ModelID: "m1", Operation: opImage}
	cells := map[CellKey]DecayedCell{}
	for _, part := range []map[CellKey]DecayedCell{
		buildCells("org", chat, "", map[string][4]float64{"a": {200, 4, math.Log(1), math.Log(50)}, "b": {200, 40, math.Log(4), math.Log(20)}}),
		buildCells("org", responses, "", map[string][4]float64{"a": {200, 10, math.Log(2), math.Log(30)}, "c": {200, 20, math.Log(3), math.Log(35)}}),
	} {
		for k, c := range part {
			cells[k] = c
		}
	}
	snap := Build(EstimateInput{OrganizationID: "org", Basis: TimingBasisTTFB, Cells: cells})
	mixed := snap.setScales(TimingBasisTTFB, []Candidate{{Operation: opChat}, {Operation: responses.Operation}, {Operation: opChat}})
	want := combineScales(TimingBasisTTFB, []Scales{snap.ScalesOf(TimingBasisTTFB, opChat), snap.ScalesOf(TimingBasisTTFB, responses.Operation)})
	if mixed != want {
		t.Fatalf("mixed set scales %+v, want %+v", mixed, want)
	}
	withImage := map[CellKey]DecayedCell{}
	for k, c := range cells {
		withImage[k] = c
	}
	for k, c := range buildCells("org", image, "", map[string][4]float64{"a": {200, 100, math.Log(30), math.Log(1)}, "b": {200, 1, math.Log(5), math.Log(9)}}) {
		withImage[k] = c
	}
	snapImage := Build(EstimateInput{OrganizationID: "org", Basis: TimingBasisTTFB, Cells: withImage})
	if got := snapImage.setScales(TimingBasisTTFB, []Candidate{{Operation: opChat}, {Operation: responses.Operation}}); got != mixed {
		t.Fatalf("an operation outside the set moved its scales: %+v vs %+v", got, mixed)
	}
	if single := snap.setScales(TimingBasisTTFB, []Candidate{{Operation: opChat}, {Operation: opChat}}); single != snap.ScalesOf(TimingBasisTTFB, opChat) {
		t.Fatalf("a single-operation set uses that operation's scales, got %+v", single)
	}
}

func decideTwo(t *testing.T, strategy Strategy, snap *Snapshot, a, b Candidate) Result {
	t.Helper()
	res := Decide(Input{TimingBasis: TimingBasisTTFB, Strategy: strategy, UAClass: "codex-tui", Snapshot: snap}, []Candidate{a, b})
	sum := 0.0
	for _, d := range res.Decisions {
		if d.Probability < res.Floor-1e-12 || d.Probability <= 0 {
			t.Fatalf("probability %v below floor %v", d.Probability, res.Floor)
		}
		sum += d.Probability
	}
	if math.Abs(sum-1) > 1e-9 {
		t.Fatalf("probabilities sum %v", sum)
	}
	return res
}

func TestDecideStrategiesShareData(t *testing.T) {
	m1 := Subject{ModelID: "m1", Operation: opChat}
	cells := buildCells("org", m1, "codex-tui", map[string][4]float64{
		"fast-flaky":   {400, 80, math.Log(1.2), math.Log(80)},
		"slow-steady":  {400, 4, math.Log(6), math.Log(25)},
		"cheap-medium": {400, 20, math.Log(3), math.Log(40)},
	})
	snap := Build(EstimateInput{OrganizationID: "org", Basis: TimingBasisTTFB, Cells: cells})
	snap.Version = 1
	fast := Candidate{ProviderKeyID: "fast-flaky", ModelID: "m1", Operation: opChat, Price: 2, PriceKnown: true}
	steady := Candidate{ProviderKeyID: "slow-steady", ModelID: "m1", Operation: opChat, Price: 2, PriceKnown: true}
	cheap := Candidate{ProviderKeyID: "cheap-medium", ModelID: "m1", Operation: opChat, Price: 0.5, PriceKnown: true, PriceFromCache: true, CacheCoefficient: 0.9, HasCacheCoefficient: true}

	speed := decideTwo(t, StrategySpeed, &snap, fast, steady)
	if speed.Decisions[0].Probability <= speed.Decisions[1].Probability {
		t.Fatalf("speed: fast %v steady %v", speed.Decisions[0].Probability, speed.Decisions[1].Probability)
	}
	success := decideTwo(t, StrategySuccess, &snap, fast, steady)
	if success.Decisions[1].Probability <= success.Decisions[0].Probability {
		t.Fatalf("success: fast %v steady %v", success.Decisions[0].Probability, success.Decisions[1].Probability)
	}
	priced := decideTwo(t, StrategySuccess, &snap, steady, cheap)

	wantFloor := MinExplorationRatePerHour / (snap.Keys[KeyID("slow-steady", m1)].RatePerHour + snap.Keys[KeyID("cheap-medium", m1)].RatePerHour)
	if math.Abs(priced.Floor-math.Min(wantFloor, 0.5)) > 1e-9 {
		t.Fatalf("floor %v, want %v", priced.Floor, wantFloor)
	}
}

func requireFiniteResult(t *testing.T, res Result) {
	t.Helper()
	finite := func(name string, v float64) {
		t.Helper()
		if math.IsNaN(v) || math.IsInf(v, 0) {
			t.Fatalf("%s = %v", name, v)
		}
	}
	sum := 0.0
	for i, d := range res.Decisions {
		finite("utility", d.Utility)
		finite("utilityStd", d.UtilityStd)
		finite("probability", d.Probability)
		finite("bestProbability", d.BestProbability)
		finite("price", d.Price)
		finite("restPrice", d.RestPrice)
		finite("expectedPrice", d.ExpectedPrice)
		finite("priceSigma", d.PriceSigma)
		for c := range d.Criteria {
			finite("criteria", d.Criteria[c])
			finite("contributions", d.Contributions[c])
		}
		sum += d.Probability
		if _, err := json.Marshal(EvidenceFor(res, i, "", 1)); err != nil {
			t.Fatalf("evidence %d is not serializable: %v", i, err)
		}
	}
	if math.Abs(sum-1) > 1e-9 {
		t.Fatalf("probabilities sum %v", sum)
	}
}

func TestDecideZeroPriceCandidate(t *testing.T) {
	free := Candidate{ProviderKeyID: "free", ModelID: "m", Price: 0, PriceKnown: true}
	cheap := Candidate{ProviderKeyID: "cheap", ModelID: "m", Price: 0.5, PriceKnown: true}
	dear := Candidate{ProviderKeyID: "dear", ModelID: "m", Price: 2, PriceKnown: true}
	res := Decide(Input{TimingBasis: TimingBasisTTFB, Strategy: StrategySuccess}, []Candidate{dear, free, cheap})
	requireFiniteResult(t, res)
	pDear, pFree, pCheap := res.Decisions[0].Probability, res.Decisions[1].Probability, res.Decisions[2].Probability
	if !(pFree > pCheap && pCheap > pDear && pDear > 0) {
		t.Fatalf("p(free)=%v p(cheap)=%v p(dear)=%v: want strictly decreasing by price, all positive", pFree, pCheap, pDear)
	}
	d := res.Decisions[1]
	if !d.PriceKnown || d.Price != 0 || d.PriceSigma != 0 {
		t.Fatalf("free decision price %v known %v sigma %v", d.Price, d.PriceKnown, d.PriceSigma)
	}
	if want := d.FailureMean * (0.5 + 2) / 2; d.RestPrice != 1.25 || math.Abs(d.ExpectedPrice-want) > 1e-12 {
		t.Fatalf("free expected price %v rest %v, want p·P_rest = %v", d.ExpectedPrice, d.RestPrice, want)
	}

	if got := res.Decisions[0].RestPrice; got != 0.25 {
		t.Fatalf("dear rest price %v, want mean(0, 0.5)", got)
	}

	cached := free
	cached.PriceFromCache, cached.CacheCoefficient, cached.HasCacheCoefficient = true, 0.9, true
	for _, s := range []Strategy{StrategySpeed, StrategySuccess} {
		requireFiniteResult(t, Decide(Input{TimingBasis: TimingBasisTTFB, Strategy: s}, []Candidate{dear, cached, cheap}))
	}

	cells := buildCells("org", Subject{ModelID: "m"}, UAClassUnknown, map[string][4]float64{
		"free":  {400, 20, math.Log(3), math.Log(40)},
		"cheap": {400, 20, math.Log(3), math.Log(40)},
		"dear":  {400, 20, math.Log(3), math.Log(40)},
	})
	snap := Build(EstimateInput{OrganizationID: "org", Basis: TimingBasisTTFB, Cells: cells})
	warm := Decide(Input{TimingBasis: TimingBasisTTFB, Strategy: StrategySuccess, UAClass: UAClassUnknown, Snapshot: &snap}, []Candidate{dear, free, cheap})
	requireFiniteResult(t, warm)
	if warm.Floor <= 0 {
		t.Fatalf("floor %v, want positive with arrival rates", warm.Floor)
	}
	for _, d := range warm.Decisions {
		if d.Probability < warm.Floor {
			t.Fatalf("probability %v below floor %v", d.Probability, warm.Floor)
		}
	}
	if !(warm.Decisions[1].Probability > warm.Decisions[2].Probability && warm.Decisions[2].Probability > warm.Decisions[0].Probability) {
		t.Fatalf("warm probabilities %v / %v / %v", warm.Decisions[0].Probability, warm.Decisions[1].Probability, warm.Decisions[2].Probability)
	}
}

func TestDecideAllZeroPrices(t *testing.T) {
	freeA := Candidate{ProviderKeyID: "a", ModelID: "m", Price: 0, PriceKnown: true}
	freeB := Candidate{ProviderKeyID: "b", ModelID: "m", Price: 0, PriceKnown: true}
	unpricedA := Candidate{ProviderKeyID: "a", ModelID: "m"}
	unpricedB := Candidate{ProviderKeyID: "b", ModelID: "m"}
	zero := Decide(Input{TimingBasis: TimingBasisTTFB, Strategy: StrategySuccess}, []Candidate{freeA, freeB})
	requireFiniteResult(t, zero)
	none := Decide(Input{TimingBasis: TimingBasisTTFB, Strategy: StrategySuccess}, []Candidate{unpricedA, unpricedB})
	for i := range zero.Decisions {
		if zero.Decisions[i].Probability != none.Decisions[i].Probability || zero.Decisions[i].Utility != none.Decisions[i].Utility {
			t.Fatalf("all-zero decision %+v differs from unpriced %+v", zero.Decisions[i], none.Decisions[i])
		}
		if !zero.Decisions[i].PriceKnown || zero.Decisions[i].Price != 0 {
			t.Fatalf("all-zero decision price %v known %v", zero.Decisions[i].Price, zero.Decisions[i].PriceKnown)
		}
	}
	single := Decide(Input{TimingBasis: TimingBasisTTFB, Strategy: StrategySuccess}, []Candidate{freeA})
	requireFiniteResult(t, single)
	if single.Decisions[0].Probability != 1 {
		t.Fatalf("single candidate probability %v", single.Decisions[0].Probability)
	}
	requireFiniteResult(t, Decide(Input{TimingBasis: TimingBasisTTFB, Strategy: StrategySuccess}, []Candidate{freeA, unpricedB}))
}

func TestDecideOverlayPenaltyIsImmediate(t *testing.T) {
	a := Candidate{ProviderKeyID: "a", ModelID: "m"}
	b := Candidate{ProviderKeyID: "b", ModelID: "m"}
	before := Decide(Input{TimingBasis: TimingBasisTTFB, Strategy: StrategySuccess}, []Candidate{a, b})
	overlay := func(key string, _ Subject, _ string) Moments {
		if key == "a" {
			return Moments{Attempts: 10, Failures: 10, WasteSum: 100}
		}
		return Moments{}
	}
	after := Decide(Input{TimingBasis: TimingBasisTTFB, Strategy: StrategySuccess, Overlay: overlay}, []Candidate{a, b})
	if after.Decisions[0].Probability >= before.Decisions[0].Probability || after.Decisions[0].Probability <= 0 {
		t.Fatalf("failing key share %v → %v", before.Decisions[0].Probability, after.Decisions[0].Probability)
	}
}

func TestUtilitiesMatchDecide(t *testing.T) {
	chat := Subject{ModelID: "m1", Operation: opChat}
	responses := Subject{ModelID: "m1", Operation: "conversation.responses.create"}
	cells := map[CellKey]DecayedCell{}
	for _, part := range []map[CellKey]DecayedCell{
		buildCells("org", chat, "codex-tui", map[string][4]float64{"a0": {300, 6, math.Log(2), math.Log(50)}, "b0": {300, 90, math.Log(4), math.Log(25)},
			"c1": {80, 4, math.Log(1.5), math.Log(60)}}),
		buildCells("org", responses, "codex-tui", map[string][4]float64{"a0": {200, 10, math.Log(2), math.Log(30)}, "d1": {150, 30, math.Log(3), math.Log(35)}}),
	} {
		for k, c := range part {
			cells[k] = c
		}
	}
	snap := Build(EstimateInput{OrganizationID: "org", Basis: TimingBasisTTFB, Cells: cells})
	r := rand.New(rand.NewPCG(5, 9))
	var cands []Candidate
	for i := range 40 {
		c := Candidate{ProviderKeyID: []string{"a", "b", "c", "d", "e"}[i%5] + strconv.Itoa(i/5%2), ModelID: "m1", Operation: opChat}
		if i%3 == 0 {
			c.Operation = responses.Operation
		}
		switch i % 7 {
		case 0:
		case 1:
			c.Price, c.PriceKnown = 0, true
		default:
			c.Price, c.PriceKnown, c.PriceFromCache = 0.2+r.Float64()*8, true, i%4 == 0
		}
		if i%5 == 2 {
			c.CacheCoefficient, c.HasCacheCoefficient = r.Float64(), true
		}
		cands = append(cands, c)
	}
	overlay := func(key string, _ Subject, _ string) Moments {
		if strings.HasPrefix(key, "b") {
			return Moments{Attempts: 5, Failures: 3, WasteSum: 20}
		}
		return Moments{}
	}
	for _, strategy := range []Strategy{StrategySpeed, StrategySuccess, StrategyCustom} {
		in := Input{Strategy: strategy, Weights: Weights{0.1, 0.2, 0.3, 0.4}, UAClass: "codex-tui", Snapshot: &snap, TimingBasis: TimingBasisTTFB, Overlay: overlay}
		decided := Decide(in, cands)
		utilities := Utilities(in, cands)
		for i := range cands {
			if utilities[i] != decided.Decisions[i].Utility {
				t.Fatalf("%s candidate %d: utility %v, decide %v", strategy, i, utilities[i], decided.Decisions[i].Utility)
			}
		}
	}
}

func TestReliabilityByRequestType(t *testing.T) {
	chat := Subject{ModelID: "m1", Operation: opChat}
	image := Subject{ModelID: "m1", Operation: opImage}
	cells := map[CellKey]DecayedCell{}
	for _, part := range []map[CellKey]DecayedCell{
		buildCells("org", chat, "codex-tui", map[string][4]float64{"k": {300, 9, math.Log(2), math.Log(50)}, "other": {300, 30, math.Log(2), math.Log(40)}}),
		buildCells("org", image, "codex-tui", map[string][4]float64{"k": {100, 60, math.Log(8), math.Log(5)}, "other": {100, 5, math.Log(8), math.Log(5)}}),
	} {
		for key, c := range part {
			cells[key] = c
		}
	}
	snap := Build(EstimateInput{OrganizationID: "org", Basis: TimingBasisTTFB, Cells: cells})
	overlay := Moments{Attempts: 4, Failures: 4, WasteSum: 30}
	for _, s := range []*Snapshot{nil, &snap} {
		for _, subject := range []Subject{chat, image, {ModelID: "m2", Operation: opChat}} {
			for _, ua := range []string{"", "codex-tui", "claude-cli"} {
				for _, key := range []string{"k", "fresh"} {
					for _, m := range []Moments{{}, overlay} {
						got := s.ReliabilityOf(key, subject, ua, m)
						for _, basis := range []TimingBasis{TimingBasisTTFB, TimingBasisTTFT} {
							est, pool, source := s.Lookup(basis, key, subject, ua)
							if got.FailureMean != est.Observe(m).FailureMean() || got.NewKeyFailureMean != pool.NewKey.FailureMean() || got.Source != source {
								t.Fatalf("%s %s %q %v basis %s: reliability %+v, lookup %v/%v/%s", key, subject.PoolID(), ua, m, basis, got,
									est.Observe(m).FailureMean(), pool.NewKey.FailureMean(), source)
							}
						}
						if (key == "fresh" || s == nil) && m == (Moments{}) && got.SuccessRatio() != 1 {
							t.Fatalf("%s %s %q: a key without statistics has ratio %v", key, subject.PoolID(), ua, got.SuccessRatio())
						}
					}
				}
			}
		}
	}
	chatRatio := snap.ReliabilityOf("k", chat, "codex-tui", Moments{}).SuccessRatio()
	imageRatio := snap.ReliabilityOf("k", image, "codex-tui", Moments{}).SuccessRatio()
	if !(chatRatio > 1 && imageRatio < 1) {
		t.Fatalf("chat ratio %v image ratio %v: each request type keeps its own reliability", chatRatio, imageRatio)
	}

	if after := snap.ReliabilityOf("k", image, "codex-tui", overlay).SuccessRatio(); after >= imageRatio {
		t.Fatalf("image failures in the overlay must lower the image ratio: %v → %v", imageRatio, after)
	}
}
