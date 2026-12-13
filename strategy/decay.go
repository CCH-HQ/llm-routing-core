// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import (
	"math"
	"time"
)

const pruneBelow = 1e-3

type DecayedCell struct {
	Attempts float64 `json:"n"`
	Failures float64 `json:"f"`
	WasteSum float64 `json:"w"`

	TTFTN     float64 `json:"tn"`
	TTFTSum   float64 `json:"t1"`
	TTFTSq    float64 `json:"t2"`
	OutputN   float64 `json:"on"`
	OutputSum float64 `json:"o1"`

	TPSN   float64 `json:"rn"`
	TPSSum float64 `json:"r1"`
	TPSSq  float64 `json:"r2"`

	CompactNative float64 `json:"kn"`
	CompactMiss   float64 `json:"km"`

	RateAttempts  float64 `json:"ra"`
	RateTTFT      float64 `json:"rt"`
	RateTPS       float64 `json:"rr"`
	RateCompact   float64 `json:"rk"`
	ExposureHours float64 `json:"eh"`

	TauFailureSeconds float64 `json:"tauF"`
	TauTTFTSeconds    float64 `json:"tauT"`
	TauTPSSeconds     float64 `json:"tauR"`
	TauCompactSeconds float64 `json:"tauK"`
}

// Moments handles moments.
func (c *DecayedCell) Moments() Moments {
	return Moments{
		Attempts: c.Attempts, Failures: c.Failures, WasteSum: c.WasteSum,
		TTFTN: c.TTFTN, TTFTSum: c.TTFTSum, TTFTSq: c.TTFTSq,
		TPSN: c.TPSN, TPSSum: c.TPSSum, TPSSq: c.TPSSq,
		OutputN: c.OutputN, OutputSum: c.OutputSum,
		CompactNative: c.CompactNative, CompactMiss: c.CompactMiss,
	}
}

// CompactRatePerHour handles compact rate per hour.
func (c *DecayedCell) CompactRatePerHour() float64 { return c.rate(c.RateCompact) }

func (c *DecayedCell) rate(count float64) float64 {
	if c.ExposureHours <= 0 {
		return 0
	}
	return count / c.ExposureHours
}

// AttemptRatePerHour handles attempt rate per hour.
func (c *DecayedCell) AttemptRatePerHour() float64 { return c.rate(c.RateAttempts) }

func decayTau(ratioHours, ratePerHour float64) time.Duration {
	if !(ratePerHour > 0) || math.IsInf(ratePerHour, 0) || !(ratioHours > 0) || math.IsInf(ratioHours, 0) {
		return maxDecayTau
	}
	ns := math.Sqrt(ratioHours/ratePerHour) * float64(time.Hour)
	if !(ns < float64(maxDecayTau)) {
		return maxDecayTau
	}
	return time.Duration(ns)
}

// Fold handles fold.
func (c *DecayedCell) Fold(dt time.Duration, delta Moments, basis TimingBasis) {
	if dt < 0 {
		dt = 0
	}
	timing := timingFor(basis)
	tauF := decayTau(driftRatioFailureHours, c.rate(c.RateAttempts))
	tauT := decayTau(timing.driftFirstHours, c.rate(c.RateTTFT))
	tauR := decayTau(timing.driftTPSHours, c.rate(c.RateTPS))
	tauK := maxDecayTau
	c.TauFailureSeconds = tauF.Seconds()
	c.TauTTFTSeconds = tauT.Seconds()
	c.TauTPSSeconds = tauR.Seconds()
	c.TauCompactSeconds = tauK.Seconds()

	kF := math.Exp(-dt.Seconds() / tauF.Seconds())
	c.Attempts = c.Attempts*kF + delta.Attempts
	c.Failures = c.Failures*kF + delta.Failures
	c.WasteSum = c.WasteSum*kF + delta.WasteSum

	kT := math.Exp(-dt.Seconds() / tauT.Seconds())
	c.TTFTN = c.TTFTN*kT + delta.TTFTN
	c.TTFTSum = c.TTFTSum*kT + delta.TTFTSum
	c.TTFTSq = c.TTFTSq*kT + delta.TTFTSq
	c.OutputN = c.OutputN*kT + delta.OutputN
	c.OutputSum = c.OutputSum*kT + delta.OutputSum

	kR := math.Exp(-dt.Seconds() / tauR.Seconds())
	c.TPSN = c.TPSN*kR + delta.TPSN
	c.TPSSum = c.TPSSum*kR + delta.TPSSum
	c.TPSSq = c.TPSSq*kR + delta.TPSSq

	kK := math.Exp(-dt.Seconds() / tauK.Seconds())
	c.CompactNative = c.CompactNative*kK + delta.CompactNative
	c.CompactMiss = c.CompactMiss*kK + delta.CompactMiss

	kH := math.Exp(-dt.Seconds() / rateHorizon.Seconds())
	c.RateAttempts = c.RateAttempts*kH + delta.Attempts
	c.RateTTFT = c.RateTTFT*kH + delta.TTFTN
	c.RateTPS = c.RateTPS*kH + delta.TPSN
	c.RateCompact = c.RateCompact*kH + delta.CompactNative + delta.CompactMiss
	c.ExposureHours = c.ExposureHours*kH + rateHorizon.Hours()*(1-kH)
}

func (c *DecayedCell) Prunable() bool {
	return c.Attempts < pruneBelow && c.TTFTN < pruneBelow && c.TPSN < pruneBelow && c.RateAttempts < pruneBelow &&
		c.CompactNative+c.CompactMiss < pruneBelow && c.RateCompact < pruneBelow
}
