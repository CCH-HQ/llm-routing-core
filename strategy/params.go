// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package strategy implements manual, price-first, latency-first, reliability-first, and custom multi-criterion routing strategies backed by hierarchical Empirical Bayes estimation.
package strategy

import (
	"time"
)

const driftRatioFailureHours = 4.006

const maxDecayTau = 24 * time.Hour

const rateHorizon = time.Duration(driftRatioFailureHours * float64(time.Hour))

const MinProbeSamples = 3

const MinExplorationRatePerHour = float64(MinProbeSamples*MinProbeSamples) / driftRatioFailureHours

const (
	MinRefreshInterval = 10 * time.Second
	MaxRefreshInterval = 60 * time.Second
)

const (
	minTPSOutputTokens      = 20
	minTPSGenerationSeconds = 0.5
)

const (
	coldFailureMean   = 0.0714
	coldWasteSeconds  = 15.6
	coldOutputTokens  = 455.0
	coldCacheMean     = 0.7413
	coldTau2LogitKey  = 0.9973 * 0.9973
	coldTau2LogitUA   = 1.5249
	coldScaleReliable = 0.9973
	coldScaleMoney    = 0.4163
	coldScaleCache    = 0.2510
)

type timingParams struct {
	firstSeconds    float64
	logFirstSigma2  float64
	tps             float64
	logTPSSigma2    float64
	tau2FirstKey    float64
	tau2FirstUA     float64
	tau2TPSKey      float64
	tau2TPSUA       float64
	scaleTime       float64
	driftFirstHours float64
	driftTPSHours   float64
}

var (
	timingTTFB = timingParams{
		firstSeconds: 4.98, logFirstSigma2: 0.448, tps: 28.5, logTPSSigma2: 0.368,
		tau2FirstKey: 0.0943, tau2FirstUA: 0.0729, tau2TPSKey: 0.3848, tau2TPSUA: 0.0954,
		scaleTime: 0.3287, driftFirstHours: 2.257, driftTPSHours: 3.174,
	}
	timingTTFT = timingParams{
		firstSeconds: 7.10, logFirstSigma2: 0.445, tps: 42.0, logTPSSigma2: 0.447,
		tau2FirstKey: 0.1134, tau2FirstUA: 0.0844, tau2TPSKey: 0.4969, tau2TPSUA: 0.1090,
		scaleTime: 0.3210, driftFirstHours: 2.471, driftTPSHours: 2.945,
	}
)

func timingFor(b TimingBasis) timingParams {
	switch b {
	case TimingBasisTTFB:
		return timingTTFB
	case TimingBasisTTFT:
		return timingTTFT
	default:
		panic("scheduling: unknown tps timing basis " + string(b))
	}
}

const scalePriorDegrees = 1.0

const (
	PriceSigmaEffective    = 0.4170
	PriceSigmaStaticSpread = 0.2404
	PriceSigmaStaticMixed  = 1.4683
)

const unitInformation = 1.0

type Strategy string

const (
	StrategySpeed   Strategy = "speed"
	StrategySuccess Strategy = "success"
	StrategyCustom  Strategy = "custom"
)

type Criterion string

const (
	CriterionReliability Criterion = "reliability"
	CriterionTime        Criterion = "time"
	CriterionCache       Criterion = "cache"
	CriterionMoney       Criterion = "money"
)

var Criteria = [4]Criterion{CriterionReliability, CriterionTime, CriterionCache, CriterionMoney}

const (
	idxReliability = 0
	idxTime        = 1
	idxCache       = 2
	idxMoney       = 3
)

// PriorityOrder handles priority order.
func (s Strategy) PriorityOrder() [4]Criterion {
	switch s {
	case StrategySpeed:
		return [4]Criterion{CriterionTime, CriterionReliability, CriterionCache, CriterionMoney}
	case StrategySuccess:
		return [4]Criterion{CriterionReliability, CriterionCache, CriterionTime, CriterionMoney}
	default:
		panic("scheduling: unknown strategy " + string(s))
	}
}

type Weights [4]float64

// WeightsFor handles weights for.
func WeightsFor(s Strategy) Weights {
	order := s.PriorityOrder()
	n := len(order)
	var w Weights
	for k, c := range order {
		v := 0.0
		for j := k + 1; j <= n; j++ {
			v += 1 / float64(j)
		}
		v /= float64(n)
		for i, name := range Criteria {
			if name == c {
				w[i] = v
			}
		}
	}
	return w
}

// StrategyFromGroup handles strategy from group.
func StrategyFromGroup(groupStrategy string) (Strategy, bool) {
	switch groupStrategy {
	case "ttft_priority":
		return StrategySpeed, true
	case "success_rate_priority":
		return StrategySuccess, true
	default:
		return "", false
	}
}

// StrategyFromConfig handles strategy from config.
func StrategyFromConfig(value string) (Strategy, bool) {
	switch value {
	case "speed":
		return StrategySpeed, true
	case "success_rate":
		return StrategySuccess, true
	case "custom":
		return StrategyCustom, true
	default:
		return "", false
	}
}
