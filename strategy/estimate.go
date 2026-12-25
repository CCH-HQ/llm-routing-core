// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import (
	"math"
	"time"
)

type EstimateInput struct {
	OrganizationID string

	Basis TimingBasis

	Cells map[CellKey]DecayedCell

	CacheCoefficients map[string]float64

	LogPrices map[string]float64
}

type poolCells struct {
	pool  DecayedCell
	keys  map[string]DecayedCell
	ua    map[string]map[string]DecayedCell
	poolU map[string]DecayedCell
}

// Build handles build.
func Build(in EstimateInput) Snapshot {
	pools, keyCount, uaCount, outputCount := groupCells(in.Cells)
	timing := timingFor(in.Basis)
	byOperation := poolsByOperation(pools)
	snap := Snapshot{
		OrganizationID: in.OrganizationID,
		TimingBasis:    in.Basis,
		Hypers:         make(map[string]Hyper, len(byOperation)),
		Scales:         make(map[string]Scales, len(byOperation)),
		Pools:          make(map[string]PoolEstimate, len(pools)),
		Keys:           make(map[string]Estimate, keyCount),
		UACells:        make(map[string]Estimate, uaCount),
		OutputTokens:   make(map[string]float64, outputCount),
	}
	sigmaT := make(map[Subject]float64, len(pools))
	sigmaR := make(map[Subject]float64, len(pools))
	for subject, pc := range pools {
		sigmaT[subject] = withinVariance(pc.keys, timing.logFirstSigma2, func(c DecayedCell) (float64, float64, float64) { return c.TTFTN, c.TTFTSum, c.TTFTSq })
		sigmaR[subject] = withinVariance(pc.keys, timing.logTPSSigma2, func(c DecayedCell) (float64, float64, float64) { return c.TPSN, c.TPSSum, c.TPSSq })
	}
	for op, opPools := range byOperation {
		snap.Hypers[op] = estimateHyper(opPools, sigmaT, sigmaR, in.Basis)
	}
	cold := ColdPool(in.Basis)

	for subject, pc := range pools {
		h := snap.Hypers[subject.Operation]
		pool := poolEstimate(pc.pool, cold, h, sigmaT[subject], sigmaR[subject])
		pool.CacheMean = cacheMean(pc.keys, subject, in.CacheCoefficients)
		snap.Pools[subject.PoolID()] = pool
		for key, cell := range pc.keys {
			snap.Keys[KeyID(key, subject)] = childEstimate(pool.Pool, cell, h.Tau2LogitKey, h.TTFTTau2Key, h.TPSTau2Key, sigmaT[subject], sigmaR[subject])
		}
		for key, byUA := range pc.ua {
			parent, ok := snap.Keys[KeyID(key, subject)]
			if !ok {
				continue
			}
			for ua, cell := range byUA {
				snap.UACells[UACellID(key, subject, ua)] = childEstimate(parent, cell, h.Tau2LogitUA, h.TTFTTau2UA, h.TPSTau2UA, parent.TTFTSigma2, parent.TPSSigma2)
			}
		}
		for ua, cell := range pc.poolU {
			snap.OutputTokens[OutputID(subject, ua)] = (pool.OutputTokens*unitInformation + cell.OutputSum) / (unitInformation + cell.OutputN)
		}
	}
	for op, opPools := range byOperation {
		snap.Scales[op] = estimateScales(opPools, snap, in.CacheCoefficients, in.LogPrices, in.Basis)
	}
	return snap
}

func poolsByOperation(pools map[Subject]*poolCells) map[string]map[Subject]*poolCells {
	out := make(map[string]map[Subject]*poolCells)
	for subject, pc := range pools {
		byOp := out[subject.Operation]
		if byOp == nil {
			byOp = make(map[Subject]*poolCells)
			out[subject.Operation] = byOp
		}
		byOp[subject] = pc
	}
	return out
}

func groupCells(cells map[CellKey]DecayedCell) (map[Subject]*poolCells, int, int, int) {
	pools := make(map[Subject]*poolCells)
	var keyCount, uaCount, outputCount int
	get := func(subject Subject) *poolCells {
		pc, ok := pools[subject]
		if !ok {
			pc = &poolCells{keys: map[string]DecayedCell{}, ua: map[string]map[string]DecayedCell{}, poolU: map[string]DecayedCell{}}
			pools[subject] = pc
		}
		return pc
	}
	for k, c := range cells {
		pc := get(k.Subject())
		switch {
		case k.ProviderKeyID == "" && k.UAClass == "":
			pc.pool = c
		case k.ProviderKeyID == "":
			if _, exists := pc.poolU[k.UAClass]; !exists {
				outputCount++
			}
			pc.poolU[k.UAClass] = c
		case k.UAClass == "":
			if _, exists := pc.keys[k.ProviderKeyID]; !exists {
				keyCount++
			}
			pc.keys[k.ProviderKeyID] = c
		default:
			if pc.ua[k.ProviderKeyID] == nil {
				pc.ua[k.ProviderKeyID] = map[string]DecayedCell{}
			}
			if _, exists := pc.ua[k.ProviderKeyID][k.UAClass]; !exists {
				uaCount++
			}
			pc.ua[k.ProviderKeyID][k.UAClass] = c
		}
	}
	return pools, keyCount, uaCount, outputCount
}

func withinVariance(keys map[string]DecayedCell, prior float64, moments func(DecayedCell) (n, sum, sq float64)) float64 {
	ss, df := prior*unitInformation, unitInformation
	for _, c := range keys {
		n, sum, sq := moments(c)
		if n <= 1 {
			continue
		}
		ss += math.Max(sq-sum*sum/n, 0)
		df += n - 1
	}
	return ss / df
}

func dlTau2(ys, vs []float64) (float64, float64) {
	k := len(ys)
	if k < 2 {
		return 0, 0
	}
	sw, sw2, swy := 0.0, 0.0, 0.0
	for i := range ys {
		w := 1 / vs[i]
		sw += w
		sw2 += w * w
		swy += w * ys[i]
	}
	ybar := swy / sw
	q := 0.0
	for i := range ys {
		d := ys[i] - ybar
		q += d * d / vs[i]
	}
	c := sw - sw2/sw
	if c <= 0 {
		return 0, float64(k - 1)
	}
	return math.Max(0, (q-float64(k-1))/c), float64(k - 1)
}

type pooledVariance struct{ ss, df float64 }

func newPooled(prior float64) pooledVariance {
	return pooledVariance{ss: prior * scalePriorDegrees, df: scalePriorDegrees}
}

func (p *pooledVariance) add(tau2, df float64) {
	if df <= 0 {
		return
	}
	p.ss += tau2 * df
	p.df += df
}

func (p pooledVariance) value() float64 { return p.ss / p.df }

func estimateHyper(pools map[Subject]*poolCells, sigmaT, sigmaR map[Subject]float64, basis TimingBasis) Hyper {
	cold := ColdHyper(basis)
	lk, lu := newPooled(cold.Tau2LogitKey), newPooled(cold.Tau2LogitUA)
	tk, tu := newPooled(cold.TTFTTau2Key), newPooled(cold.TTFTTau2UA)
	rk, ru := newPooled(cold.TPSTau2Key), newPooled(cold.TPSTau2UA)
	for subject, pc := range pools {
		lk.add(dlFailure(pc.keys))
		tk.add(dlMean(pc.keys, sigmaT[subject], func(c DecayedCell) (float64, float64) { return c.TTFTN, c.TTFTSum }))
		rk.add(dlMean(pc.keys, sigmaR[subject], func(c DecayedCell) (float64, float64) { return c.TPSN, c.TPSSum }))
		for _, byUA := range pc.ua {
			lu.add(dlFailure(byUA))
			tu.add(dlMean(byUA, sigmaT[subject], func(c DecayedCell) (float64, float64) { return c.TTFTN, c.TTFTSum }))
			ru.add(dlMean(byUA, sigmaR[subject], func(c DecayedCell) (float64, float64) { return c.TPSN, c.TPSSum }))
		}
	}
	return Hyper{
		Tau2LogitKey: lk.value(), Tau2LogitUA: lu.value(),
		TTFTTau2Key: tk.value(), TTFTTau2UA: tu.value(),
		TPSTau2Key: rk.value(), TPSTau2UA: ru.value(),
	}
}

func dlFailure(cells map[string]DecayedCell) (float64, float64) {
	ys, vs := make([]float64, 0, len(cells)), make([]float64, 0, len(cells))
	for _, c := range cells {
		if c.Attempts < 1 {
			continue
		}
		p := (c.Failures + 0.5) / (c.Attempts + 1)
		ys = append(ys, math.Log(p/(1-p)))
		vs = append(vs, 1/(c.Attempts*p*(1-p)))
	}
	return dlTau2(ys, vs)
}

func dlMean(cells map[string]DecayedCell, sigma2 float64, moments func(DecayedCell) (n, sum float64)) (float64, float64) {
	ys, vs := make([]float64, 0, len(cells)), make([]float64, 0, len(cells))
	for _, c := range cells {
		n, sum := moments(c)
		if n < 1 {
			continue
		}
		ys = append(ys, sum/n)
		vs = append(vs, sigma2/n)
	}
	return dlTau2(ys, vs)
}

func poolEstimate(cell DecayedCell, cold PoolEstimate, h Hyper, sigmaT, sigmaR float64) PoolEstimate {
	cp := cold.Pool
	m := (cp.FailureMean()*unitInformation + cell.Failures) / (unitInformation + cell.Attempts)
	pool := Estimate{
		FailA:        m * (unitInformation + cell.Attempts),
		FailB:        (1 - m) * (unitInformation + cell.Attempts),
		WasteSeconds: (cp.WasteSeconds*unitInformation + cell.WasteSum) / (unitInformation + cell.Failures),
		TTFTSigma2:   sigmaT,
		TPSSigma2:    sigmaR,
		Attempts:     cell.Attempts,
		Failures:     cell.Failures,
		TTFTSamples:  cell.TTFTN,
		TPSSamples:   cell.TPSN,
		RatePerHour:  cell.AttemptRatePerHour(),

		TauFailureSeconds: cell.TauFailureSeconds,
		TauTTFTSeconds:    cell.TauTTFTSeconds,
		TauTPSSeconds:     cell.TauTPSSeconds,
	}
	pool.TTFTMu, pool.TTFTMuVar = cp.TTFTMu, h.TTFTTau2Key
	if cell.TTFTN > 0 {
		pool.TTFTMu, pool.TTFTMuVar = normalUpdate(cp.TTFTMu, h.TTFTTau2Key, sigmaT, cell.TTFTN, cell.TTFTSum/cell.TTFTN)
	}
	pool.TPSMu, pool.TPSMuVar = cp.TPSMu, h.TPSTau2Key
	if cell.TPSN > 0 {
		pool.TPSMu, pool.TPSMuVar = normalUpdate(cp.TPSMu, h.TPSTau2Key, sigmaR, cell.TPSN, cell.TPSSum/cell.TPSN)
	}
	strength := betaStrength(h.Tau2LogitKey, m)
	newKey := pool
	newKey.FailA, newKey.FailB = strength*m, strength*(1-m)
	newKey.TTFTMuVar, newKey.TPSMuVar = h.TTFTTau2Key, h.TPSTau2Key
	newKey.Attempts, newKey.Failures, newKey.TTFTSamples, newKey.TPSSamples, newKey.RatePerHour = 0, 0, 0, 0, 0
	out := (cold.OutputTokens*unitInformation + cell.OutputSum) / (unitInformation + cell.OutputN)
	return PoolEstimate{Pool: pool, NewKey: newKey, OutputTokens: out, RatePerHour: cell.AttemptRatePerHour()}
}

func childEstimate(parent Estimate, cell DecayedCell, tau2Logit, tau2TTFT, tau2TPS, parentSigmaT, parentSigmaR float64) Estimate {
	m := parent.FailureMean()
	strength := betaStrength(tau2Logit, m)
	e := Estimate{
		FailA:        strength*m + cell.Failures,
		FailB:        strength*(1-m) + cell.Attempts - cell.Failures,
		WasteSeconds: (parent.WasteSeconds*unitInformation + cell.WasteSum) / (unitInformation + cell.Failures),
		TTFTSigma2:   ownVariance(parentSigmaT, cell.TTFTN, cell.TTFTSum, cell.TTFTSq),
		TPSSigma2:    ownVariance(parentSigmaR, cell.TPSN, cell.TPSSum, cell.TPSSq),
		Attempts:     cell.Attempts,
		Failures:     cell.Failures,
		TTFTSamples:  cell.TTFTN,
		TPSSamples:   cell.TPSN,
		RatePerHour:  cell.AttemptRatePerHour(),

		TauFailureSeconds: cell.TauFailureSeconds,
		TauTTFTSeconds:    cell.TauTTFTSeconds,
		TauTPSSeconds:     cell.TauTPSSeconds,

		CompactNative:      cell.CompactNative,
		CompactMiss:        cell.CompactMiss,
		CompactRatePerHour: cell.CompactRatePerHour(),
		TauCompactSeconds:  cell.TauCompactSeconds,
	}
	e.TTFTMu, e.TTFTMuVar = parent.TTFTMu, tau2TTFT
	if cell.TTFTN > 0 {
		e.TTFTMu, e.TTFTMuVar = normalUpdate(parent.TTFTMu, tau2TTFT, e.TTFTSigma2, cell.TTFTN, cell.TTFTSum/cell.TTFTN)
	}
	e.TPSMu, e.TPSMuVar = parent.TPSMu, tau2TPS
	if cell.TPSN > 0 {
		e.TPSMu, e.TPSMuVar = normalUpdate(parent.TPSMu, tau2TPS, e.TPSSigma2, cell.TPSN, cell.TPSSum/cell.TPSN)
	}
	return e
}

func ownVariance(parent, n, sum, sq float64) float64 {
	if n <= 1 {
		return parent
	}
	return (parent*unitInformation + math.Max(sq-sum*sum/n, 0)) / (unitInformation + n - 1)
}

func cacheMean(keys map[string]DecayedCell, subject Subject, coefficients map[string]float64) float64 {
	sum, n := 0.0, 0
	for key := range keys {
		if v, ok := coefficients[KeyID(key, subject)]; ok {
			sum += v
			n++
		}
	}
	if n == 0 {
		return coldCacheMean
	}
	return sum / float64(n)
}

func estimateScales(pools map[Subject]*poolCells, snap Snapshot, coefficients, logPrices map[string]float64, basis TimingBasis) Scales {
	cold := ColdScales(basis).Values
	acc := [4]pooledVariance{newPooled(cold[0] * cold[0]), newPooled(cold[1] * cold[1]), newPooled(cold[2] * cold[2]), newPooled(cold[3] * cold[3])}
	for subject, pc := range pools {
		pool := snap.Pools[subject.PoolID()]
		nKeys := len(pc.keys)
		relY, relV := make([]float64, 0, nKeys), make([]float64, 0, nKeys)
		timeY, timeV := make([]float64, 0, nKeys), make([]float64, 0, nKeys)
		cacheX, moneyX := make([]float64, 0, nKeys), make([]float64, 0, nKeys)
		for key, cell := range pc.keys {
			if cell.Attempts >= 1 {
				raw := rawEstimate(cell, pool)
				p := raw.FailureMean()
				relY = append(relY, math.Log(p/(1-p)))
				relV = append(relV, 1/(cell.Attempts*p*(1-p)))
				t, v := timeCriterion(raw, pool, pool.OutputTokens)
				timeY = append(timeY, t)
				timeV = append(timeV, v)
			}
			if v, ok := coefficients[KeyID(key, subject)]; ok {
				cacheX = append(cacheX, v)
			}
			if v, ok := logPrices[KeyID(key, subject)]; ok {
				moneyX = append(moneyX, v)
			}
		}
		acc[idxReliability].add(dlTau2(relY, relV))
		acc[idxTime].add(dlTau2(timeY, timeV))
		acc[idxCache].add(sampleVariance(cacheX))
		acc[idxMoney].add(sampleVariance(moneyX))
	}
	var out Scales
	for i := range acc {
		out.Values[i] = math.Sqrt(acc[i].value())
		out.Degrees[i] = acc[i].df
	}
	return out
}

func rawEstimate(cell DecayedCell, pool PoolEstimate) Estimate {
	e := pool.NewKey
	e.FailA, e.FailB = cell.Failures+0.5, cell.Attempts-cell.Failures+0.5
	if cell.Failures > 0 {
		e.WasteSeconds = cell.WasteSum / cell.Failures
	}
	if cell.TTFTN > 0 {
		e.TTFTMu, e.TTFTMuVar = cell.TTFTSum/cell.TTFTN, e.TTFTSigma2/cell.TTFTN
	}
	if cell.TPSN > 0 {
		e.TPSMu, e.TPSMuVar = cell.TPSSum/cell.TPSN, e.TPSSigma2/cell.TPSN
	}
	return e
}

func sampleVariance(xs []float64) (float64, float64) {
	n := len(xs)
	if n < 2 {
		return 0, 0
	}
	mean := 0.0
	for _, x := range xs {
		mean += x
	}
	mean /= float64(n)
	ss := 0.0
	for _, x := range xs {
		ss += (x - mean) * (x - mean)
	}
	return ss / float64(n-1), float64(n - 1)
}

func timeCriterion(e Estimate, pool PoolEstimate, o float64) (float64, float64) {
	tp := timeParts(e, pool, o)
	pf := e.FailureMean()
	gP := (e.WasteSeconds + tp.rest - tp.succ) / tp.total
	gT := (1 - pf) * tp.ttft / tp.total
	gR := -(1 - pf) * tp.gen / tp.total
	return math.Log(tp.total), gP*gP*e.FailureVar() + gT*gT*e.TTFTMuVar + gR*gR*e.TPSMuVar
}

type expectedTime struct{ ttft, gen, succ, rest, total float64 }

func timeParts(e Estimate, pool PoolEstimate, o float64) expectedTime {
	pf := e.FailureMean()
	a := e.TTFTSeconds()
	b := o * e.SecondsPerToken()
	pp := pool.Pool
	poolP := pp.FailureMean()
	rest := pp.TTFTSeconds() + o*pp.SecondsPerToken() + pp.WasteSeconds*poolP/(1-poolP)
	return expectedTime{ttft: a, gen: b, succ: a + b, rest: rest, total: (1-pf)*(a+b) + pf*(e.WasteSeconds+rest)}
}

// RefreshInterval handles refresh interval.
func RefreshInterval(busiestRatePerHour float64) time.Duration {
	if busiestRatePerHour <= 0 {
		return MaxRefreshInterval
	}
	d := time.Duration(float64(MinProbeSamples) / (busiestRatePerHour / 3600) * float64(time.Second))
	return min(max(d, MinRefreshInterval), MaxRefreshInterval)
}
