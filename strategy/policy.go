// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import (
	"math"
)

type Candidate struct {
	ProviderKeyID string
	ModelID       string

	Operation string

	Price      float64
	PriceKnown bool

	PriceFromCache bool

	CacheCoefficient    float64
	HasCacheCoefficient bool

	RealtimeSessionLimit int
}

// Subject handles subject.
func (c Candidate) Subject() Subject { return Subject{ModelID: c.ModelID, Operation: c.Operation} }

type Input struct {
	Strategy Strategy

	Weights Weights

	UAClass  string
	Snapshot *Snapshot

	TimingBasis TimingBasis

	Overlay func(providerKeyID string, subject Subject, ua string) Moments
}

type Decision struct {
	Probability     float64 `json:"probability"`
	BestProbability float64 `json:"bestProbability"`
	Floor           float64 `json:"floor"`

	Utility    float64 `json:"utility"`
	UtilityStd float64 `json:"utilityStd"`

	Criteria      [4]float64     `json:"criteria"`
	Contributions [4]float64     `json:"contributions"`
	Source        EstimateSource `json:"source"`

	FailureMean float64 `json:"failureMean"`
	FailureStd  float64 `json:"failureStd"`

	TTFTSeconds     float64 `json:"ttftSeconds"`
	TPS             float64 `json:"tps"`
	OutputTokens    float64 `json:"outputTokens"`
	SuccessSeconds  float64 `json:"successSeconds"`
	WasteSeconds    float64 `json:"wasteSeconds"`
	RestSeconds     float64 `json:"restSeconds"`
	ExpectedSeconds float64 `json:"expectedSeconds"`
	Price           float64 `json:"price"`
	PriceKnown      bool    `json:"priceKnown"`
	PriceFromCache  bool    `json:"priceFromCache"`
	RestPrice       float64 `json:"restPrice"`
	ExpectedPrice   float64 `json:"expectedPrice"`
	PriceSigma      float64 `json:"priceSigma"`
	Cache           float64 `json:"cache"`
	CacheKnown      bool    `json:"cacheKnown"`

	Attempts          float64 `json:"attempts"`
	Failures          float64 `json:"failures"`
	TTFTSamples       float64 `json:"ttftSamples"`
	TPSSamples        float64 `json:"tpsSamples"`
	RatePerHour       float64 `json:"ratePerHour"`
	TauFailureSeconds float64 `json:"tauFailureSeconds"`

	Spilled bool `json:"spilled"`

	RealtimeSessions     float64 `json:"realtimeSessions"`
	RealtimeSessionLimit float64 `json:"realtimeSessionLimit"`
	SessionUtilization   float64 `json:"sessionUtilization"`
	SessionSlowdown      float64 `json:"sessionSlowdown"`
}

type Result struct {
	Strategy Strategy   `json:"strategy"`
	Weights  Weights    `json:"weights"`
	Scales   [4]float64 `json:"scales"`

	TimingBasis TimingBasis `json:"timingBasis"`

	Floor          float64    `json:"floor"`
	SetRatePerHour float64    `json:"setRatePerHour"`
	Decisions      []Decision `json:"decisions"`
}

type Evidence struct {
	Strategy Strategy   `json:"strategy"`
	UAClass  string     `json:"uaClass"`
	Weights  Weights    `json:"weights"`
	Scales   [4]float64 `json:"scales"`

	TimingBasis TimingBasis `json:"timingBasis"`

	SetSize        int     `json:"setSize"`
	SetRatePerHour float64 `json:"setRatePerHour"`

	SnapshotVersion int64 `json:"snapshotVersion"`
	Decision
}

// EvidenceFor handles evidence for.
func EvidenceFor(res Result, i int, ua string, snapshotVersion int64) Evidence {
	return Evidence{
		Strategy: res.Strategy, UAClass: ua, Weights: res.Weights, Scales: res.Scales, TimingBasis: res.TimingBasis,
		SetSize: len(res.Decisions), SetRatePerHour: res.SetRatePerHour, SnapshotVersion: snapshotVersion,
		Decision: res.Decisions[i],
	}
}

type prepared struct {
	est     Estimate
	pool    PoolEstimate
	source  EstimateSource
	out     float64
	keyRate float64
	load    SessionLoad
}

// Decide handles decide.
func Decide(in Input, cands []Candidate) Result {
	set := prepareSet(in, cands)
	res := Result{Strategy: in.Strategy, Weights: set.weights, Scales: set.scales, TimingBasis: in.TimingBasis, SetRatePerHour: set.rate,
		Decisions: make([]Decision, len(cands))}
	if len(cands) == 0 {
		return res
	}
	means := make([]float64, len(cands))
	vars := make([]float64, len(cands))
	for i, c := range cands {
		d, mean, variance := evaluate(c, set.preps[i], set.weights, set.scales, set.basis)
		res.Decisions[i] = d
		means[i], vars[i] = mean, variance
	}

	best := bestProbabilities(means, vars)
	k := float64(len(cands))
	floor := 0.0
	if len(cands) > 1 && res.SetRatePerHour > 0 {
		floor = math.Min(MinExplorationRatePerHour/res.SetRatePerHour, 1/k)
	}
	res.Floor = floor
	for i := range res.Decisions {
		res.Decisions[i].BestProbability = best[i]
		res.Decisions[i].Floor = floor
		res.Decisions[i].Probability = (1-k*floor)*best[i] + floor
		res.Decisions[i].Spilled = set.preps[i].load.Full
	}
	return res
}

// Utilities handles utilities.
func Utilities(in Input, cands []Candidate) []float64 {
	set := prepareSet(in, cands)
	out := make([]float64, len(cands))
	for i, c := range cands {
		_, out[i], _ = evaluate(c, set.preps[i], set.weights, set.scales, set.basis)
	}
	return out
}

type preparedSet struct {
	weights Weights
	scales  [4]float64
	basis   priceBasis
	preps   []prepared

	rate float64
}

func prepareSet(in Input, cands []Candidate) preparedSet {
	set := preparedSet{weights: in.Weights, scales: in.Snapshot.setScales(in.TimingBasis, cands).Values, preps: make([]prepared, len(cands))}
	if in.Strategy != StrategyCustom {
		set.weights = WeightsFor(in.Strategy)
	}
	seenKeys := make(map[string]struct{}, len(cands))
	for i, c := range cands {
		subject := c.Subject()
		est, pool, source := in.Snapshot.Lookup(in.TimingBasis, c.ProviderKeyID, subject, in.UAClass)
		if in.Overlay != nil {
			est = est.Observe(in.Overlay(c.ProviderKeyID, subject, in.UAClass))
		}
		set.preps[i] = prepared{est: est, pool: pool, source: source, out: in.Snapshot.ExpectedOutputTokens(subject, in.UAClass, pool),
			load: sessionLoadFor(in.Snapshot.RealtimeSessionsFor(c.ProviderKeyID), c.RealtimeSessionLimit)}
		if in.Snapshot != nil {
			if k, ok := in.Snapshot.Keys[KeyID(c.ProviderKeyID, subject)]; ok {
				set.preps[i].keyRate = k.RatePerHour
			}
		}
		if _, dup := seenKeys[c.ProviderKeyID]; !dup {
			seenKeys[c.ProviderKeyID] = struct{}{}
			set.rate += set.preps[i].keyRate
		}
	}

	for _, c := range cands {
		if !c.PriceKnown {
			continue
		}
		set.basis.knownSum += c.Price
		set.basis.known++
		if c.PriceFromCache {
			set.basis.anyEffective = true
		}
		if c.Price > 0 {
			set.basis.logSum += math.Log(c.Price)
			set.basis.positive++
		}
	}
	return set
}

type priceBasis struct {
	logSum       float64
	positive     int
	knownSum     float64
	known        int
	anyEffective bool
}

func (b priceBasis) restPrice(c Candidate, price float64) float64 {
	sum, n := b.knownSum, b.known
	if c.PriceKnown {
		sum -= c.Price
		n--
	}
	if n > 0 {
		return sum / float64(n)
	}
	return price
}

func (b priceBasis) sigmaFor(c Candidate) float64 {
	switch {
	case c.PriceFromCache:
		return PriceSigmaEffective
	case b.anyEffective:
		return PriceSigmaStaticMixed
	default:
		return PriceSigmaStaticSpread
	}
}

func evaluate(c Candidate, p prepared, w Weights, s [4]float64, basis priceBasis) (Decision, float64, float64) {
	e := p.est
	pf := e.FailureMean()
	varP := e.FailureVar()
	o := p.out

	tp := timeParts(e, p.pool, o).slowed(pf, e.WasteSeconds, p.load.Slowdown)
	a, b, succ, rest, t := tp.ttft, tp.gen, tp.succ, tp.rest, tp.total

	price, priceSigma := 0.0, 0.0
	moneyUsed := basis.positive > 0
	if moneyUsed {
		switch {
		case !c.PriceKnown:
			price = math.Exp(basis.logSum / float64(basis.positive))
			priceSigma = s[idxMoney]
		case c.Price > 0:
			price = c.Price
			priceSigma = basis.sigmaFor(c)
		}
	}
	restPrice := price
	if moneyUsed {
		restPrice = basis.restPrice(c, price)
	}
	cost := (1-pf)*price + pf*restPrice

	cache := p.pool.CacheMean
	cacheVar := s[idxCache] * s[idxCache]
	if c.HasCacheCoefficient {
		cache, cacheVar = c.CacheCoefficient, 0
	}

	var x [4]float64
	x[idxReliability] = math.Log(pf / (1 - pf))
	x[idxTime] = math.Log(t)
	x[idxCache] = -cache
	if moneyUsed {
		x[idxMoney] = math.Log(cost)
	}

	var contrib [4]float64
	mean := 0.0
	for i := range x {
		contrib[i] = -w[i] * x[i] / s[i]
		mean += contrib[i]
	}

	ws := func(i int) float64 { return w[i] / s[i] }
	gP := -ws(idxReliability)/(pf*(1-pf)) - ws(idxTime)*(e.WasteSeconds+rest-succ)/t
	if moneyUsed {
		gP -= ws(idxMoney) * (restPrice - price) / cost
	}
	gTTFT := -ws(idxTime) * (1 - pf) * a / t
	gTPS := ws(idxTime) * (1 - pf) * b / t
	gPrice := 0.0
	if moneyUsed {
		gPrice = -ws(idxMoney) * (1 - pf) * price / cost
	}
	gCache := ws(idxCache)
	variance := gP*gP*varP + gTTFT*gTTFT*e.TTFTMuVar + gTPS*gTPS*e.TPSMuVar +
		gPrice*gPrice*priceSigma*priceSigma + gCache*gCache*cacheVar

	d := Decision{
		Utility:           mean,
		UtilityStd:        math.Sqrt(variance),
		Criteria:          x,
		Contributions:     contrib,
		Source:            p.source,
		FailureMean:       pf,
		FailureStd:        math.Sqrt(varP),
		TTFTSeconds:       a,
		TPS:               e.TPS(),
		OutputTokens:      o,
		SuccessSeconds:    succ,
		WasteSeconds:      e.WasteSeconds,
		RestSeconds:       rest,
		ExpectedSeconds:   t,
		Price:             price,
		PriceKnown:        c.PriceKnown,
		PriceFromCache:    c.PriceFromCache,
		RestPrice:         restPrice,
		ExpectedPrice:     cost,
		PriceSigma:        priceSigma,
		Cache:             cache,
		CacheKnown:        c.HasCacheCoefficient,
		Attempts:          e.Attempts,
		Failures:          e.Failures,
		TTFTSamples:       e.TTFTSamples,
		TPSSamples:        e.TPSSamples,
		RatePerHour:       p.keyRate,
		TauFailureSeconds: e.TauFailureSeconds,

		RealtimeSessions:     p.load.Active,
		RealtimeSessionLimit: p.load.Limit,
		SessionUtilization:   p.load.Utilization,
		SessionSlowdown:      p.load.Slowdown,
	}
	return d, mean, variance
}

// OrderKey handles order key.
func OrderKey(u, probability float64) float64 {
	return -math.Log(u) / probability
}
