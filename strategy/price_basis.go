// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import (
	"errors"
	"math"
	"math/bits"
)

// Fixed-point scaling constants for pure routing price comparison.
// Note: llm-routing-core computes relative candidate price indices strictly for
// route selection; billing ledgers, wallets, and invoicing live outside this module.
const (
	PPM              int64   = 1_000_000
	PriceUnitsPerUSD float64 = 1e10
	basisWeightInput int64   = 100
	basisWeightTotal int64   = 101
)

// Price source classifications recorded in routing traces.
const (
	PriceSourceStatic           = "static"
	PriceSourceCacheCoefficient = "cache_coefficient"
	PriceSourceUnavailable      = "unavailable"
	PriceSourceNoPrice          = "no_price"
	PriceSourceRealtimeMinute   = "realtime_session_minute"
)

var (
	// ErrNoModelPrice indicates a model has neither prompt nor completion base rates.
	ErrNoModelPrice = errors.New("strategy: model has no prompt/completion price")
	// ErrNegativeMultiplier indicates a negative procurement cost multiplier.
	ErrNegativeMultiplier = errors.New("strategy: negative procurement multiplier")
	errFixedPointOverflow = errors.New("strategy: fixed-point price overflow")
)

// ModelPriceRates holds per-million-token base rates (in 1e-10 USD units) used to
// compare prices across candidates.
type ModelPriceRates struct {
	Prompt        int64
	Completion    int64
	CacheRead     int64
	CacheWrite    int64
	HasCacheRead  bool
	HasCacheWrite bool
}

// CacheObservation captures observed prompt-cache effectiveness for a (providerKey, model) pair.
type CacheObservation struct {
	CoefficientPPM         int64
	PoolTheoreticalRatePPM int64
	WriteSharePPM          int64
}

type PriceQuote struct {
	USDPerMillion       float64
	StaticUSDPerMillion float64
	Units               int64
	StaticUnits         int64
	Known               bool
	FromCache           bool
	Source              string
	HasCacheCoefficient bool
	CacheCoefficient    float64
}

// PriceProvider supplies pure routing price quotes for candidates without coupling
// route selection to any billing ledger or account balance store.
type PriceProvider interface {
	QuoteCandidatePrice(providerKeyID, modelID, operation string) PriceQuote
}

// StaticPriceBasis computes the uncached routing price basis:
// ((100 * Prompt + Completion) / 101) * (multiplierPPM / 1e6), rounded half-to-even.
func StaticPriceBasis(p ModelPriceRates, multiplierPPM int64) (int64, error) {
	return computePriceBasis(p, p.Prompt, multiplierPPM)
}

// EffectivePriceBasis computes the cache-adjusted routing price basis using
// expected cache read ratio r = Coefficient * PoolTheoreticalRate and write share w:
// effectiveInput = Prompt*(1 - r - w) + CacheRead*r + CacheWrite*w.
func EffectivePriceBasis(p ModelPriceRates, c CacheObservation, multiplierPPM int64) (int64, error) {
	if (p.HasCacheRead && p.CacheRead < 0) || (p.HasCacheWrite && p.CacheWrite < 0) {
		return 0, ErrNoModelPrice
	}
	r, err := mulDivRoundHalfEven(clampPPM(c.CoefficientPPM), clampPPM(c.PoolTheoreticalRatePPM), PPM)
	if err != nil {
		return 0, err
	}
	w := min(clampPPM(c.WriteSharePPM), PPM-r)
	readPrice, writePrice := p.Prompt, p.Prompt
	if p.HasCacheRead {
		readPrice = p.CacheRead
	}
	if p.HasCacheWrite {
		writePrice = p.CacheWrite
	}
	uncached, err := mulDivRoundHalfEven(p.Prompt, PPM-r-w, PPM)
	if err != nil {
		return 0, err
	}
	read, err := mulDivRoundHalfEven(readPrice, r, PPM)
	if err != nil {
		return 0, err
	}
	write, err := mulDivRoundHalfEven(writePrice, w, PPM)
	if err != nil {
		return 0, err
	}
	sumUR, err := addNonNegInt64(uncached, read)
	if err != nil {
		return 0, err
	}
	effectiveInput, err := addNonNegInt64(sumUR, write)
	if err != nil {
		return 0, err
	}
	return computePriceBasis(p, effectiveInput, multiplierPPM)
}

// ResolvePriceQuote evaluates static and optional cache-adjusted candidate price quotes.
func ResolvePriceQuote(rates *ModelPriceRates, multiplierPPM int64, cache *CacheObservation, cacheLookupFailed bool) PriceQuote {
	if rates == nil {
		return PriceQuote{Source: PriceSourceNoPrice}
	}
	staticUnits, err := StaticPriceBasis(*rates, multiplierPPM)
	if err != nil {
		return PriceQuote{Source: PriceSourceNoPrice}
	}
	staticUSD := float64(staticUnits) / PriceUnitsPerUSD
	out := PriceQuote{
		USDPerMillion:       staticUSD,
		StaticUSDPerMillion: staticUSD,
		Units:               staticUnits,
		StaticUnits:         staticUnits,
		Known:               true,
		Source:              PriceSourceStatic,
	}
	switch {
	case cacheLookupFailed:
		out.Source = PriceSourceUnavailable
	case cache != nil:
		out.HasCacheCoefficient = true
		out.CacheCoefficient = float64(clampPPM(cache.CoefficientPPM)) / float64(PPM)
		effUnits, err := EffectivePriceBasis(*rates, *cache, multiplierPPM)
		if err != nil {
			return out
		}
		out.Units = effUnits
		out.USDPerMillion = float64(effUnits) / PriceUnitsPerUSD
		out.FromCache = true
		out.Source = PriceSourceCacheCoefficient
	}
	return out
}

func computePriceBasis(p ModelPriceRates, inputRate, multiplierPPM int64) (int64, error) {
	if p.Prompt < 0 || p.Completion < 0 || (p.Prompt == 0 && p.Completion == 0) {
		return 0, ErrNoModelPrice
	}
	if multiplierPPM < 0 {
		return 0, ErrNegativeMultiplier
	}
	weighted, err := mulDivRoundHalfEven(inputRate, basisWeightInput, 1)
	if err != nil {
		return 0, err
	}
	totalWeighted, err := addNonNegInt64(weighted, p.Completion)
	if err != nil {
		return 0, err
	}
	b, err := mulDivRoundHalfEven(totalWeighted, 1, basisWeightTotal)
	if err != nil {
		return 0, err
	}
	return mulDivRoundHalfEven(b, multiplierPPM, PPM)
}

func addNonNegInt64(a, b int64) (int64, error) {
	if a < 0 || b < 0 || a > math.MaxInt64-b {
		return 0, errFixedPointOverflow
	}
	return a + b, nil
}

func clampPPM(v int64) int64 {
	return min(max(v, 0), PPM)
}

// mulDivRoundHalfEven computes (a * b) / den for non-negative int64 inputs using
// exact 128-bit intermediate arithmetic and banker's rounding (round half to even).
func mulDivRoundHalfEven(a, b, den int64) (int64, error) {
	if a < 0 || b < 0 || den <= 0 {
		return 0, errFixedPointOverflow
	}
	if a == 0 || b == 0 {
		return 0, nil
	}
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	d := uint64(den)
	if hi >= d {
		return 0, errFixedPointOverflow
	}
	q, rem := bits.Div64(hi, lo, d)
	if q > math.MaxInt64 {
		return 0, errFixedPointOverflow
	}
	// Compare 2*rem against d without uint64 overflow.
	half := d >> 1
	var roundUp bool
	if d&1 == 0 {
		roundUp = rem > half || (rem == half && q&1 == 1)
	} else {
		roundUp = rem > half
	}
	if roundUp {
		if q == math.MaxInt64 {
			return 0, errFixedPointOverflow
		}
		q++
	}
	return int64(q), nil
}
