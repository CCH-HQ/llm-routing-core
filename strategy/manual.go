// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import (
	"cmp"
	"crypto/sha256"
	"math"
	"slices"
	"strings"
)

// StrategyManual orders candidates by explicit priority tiers and weighted
// sampling (or deterministic strict order).
const StrategyManual Strategy = "manual"

// ManualMode governs tie-breaking within a manual priority tier.
type ManualMode string

const (
	// ManualModePriorityWeighted samples within each priority tier without
	// replacement proportionally to score using Efraimidis-Spirakis order keys.
	ManualModePriorityWeighted ManualMode = "priority_weighted"
	// ManualModeStrictOrder orders within each priority tier deterministically by
	// descending score and ascending StableKey.
	ManualModeStrictOrder ManualMode = "strict_order"
)

const (
	defaultSoftLoadThreshold = 0.80
	defaultHardLoadThreshold = 0.95
	defaultLoadFloor         = 0.10
)

// SoftLoadFactor returns a piecewise-linear soft concurrency load multiplier in
// [0.1, 1.0]. Candidates below 80% utilization incur zero penalty so low-load
// jitter does not concentrate traffic onto a single idle endpoint; utilization
// between 80% and 95% linearly decays toward 0.10.
func SoftLoadFactor(inflight, capacity int64) float64 {
	return SoftLoadFactorWith(inflight, capacity, defaultSoftLoadThreshold, defaultHardLoadThreshold, defaultLoadFloor)
}

// SoftLoadFactorWith computes a parameterized piecewise-linear load multiplier.
func SoftLoadFactorWith(inflight, capacity int64, soft, hard, floor float64) float64 {
	if inflight <= 0 {
		return 1.0
	}
	if capacity <= 0 {
		return 1.0 / (1.0 + float64(inflight))
	}
	if soft <= 0 || hard <= soft {
		return 1.0 / (1.0 + float64(inflight)/float64(capacity))
	}
	u := float64(inflight) / float64(capacity)
	if u < soft {
		return 1.0
	}
	if u >= hard {
		return floor
	}
	ratio := (u - soft) / (hard - soft)
	return 1.0 - ratio*(1.0-floor)
}

// ManualScore computes a manual-strategy candidate score from base weight,
// rolling health multiplier, and in-flight load factor.
func ManualScore(weight int, equalIfZero bool, healthMultiplier float64, inflight, capacity int64) float64 {
	return ManualScoreWithLoadFactor(weight, equalIfZero, healthMultiplier, SoftLoadFactor(inflight, capacity))
}

// ManualScoreWithLoadFactor computes a manual-strategy candidate score using a
// precomputed load factor to avoid redundant SoftLoadFactor calculation.
func ManualScoreWithLoadFactor(weight int, equalIfZero bool, healthMultiplier, loadFactor float64) float64 {
	base := float64(weight)
	if base <= 0 && equalIfZero {
		base = 1.0
	}
	if base <= 0 {
		return 0
	}
	if !(healthMultiplier > 0) || math.IsInf(healthMultiplier, 0) {
		healthMultiplier = 1.0
	}
	return base * healthMultiplier * loadFactor
}

// ManualOrderKey computes the deterministic Efraimidis-Spirakis key -ln(u)/score
// seeded by seedHash and stableKey. Non-positive or non-finite scores sort last (MaxFloat64).
func ManualOrderKey(seedHash, stableKey string, score float64) float64 {
	if !(score > 0) || math.IsInf(score, 0) {
		return math.MaxFloat64
	}
	var stack [256]byte
	need := len(seedHash) + 1 + len(stableKey)
	var buf []byte
	if need <= len(stack) {
		buf = stack[:0]
	} else {
		buf = make([]byte, 0, need)
	}
	buf = append(buf, seedHash...)
	buf = append(buf, 0)
	buf = append(buf, stableKey...)
	sum := sha256.Sum256(buf)
	var raw uint64
	for _, b := range sum[:8] {
		raw = (raw << 8) | uint64(b)
	}
	u := float64(raw+1) / float64(math.MaxUint64)
	if u <= 0 {
		u = math.SmallestNonzeroFloat64
	}
	return -math.Log(u) / score
}

// UniformSample derives a deterministic uniform variate u in (0, 1) for
// unified-strategy weighted-without-replacement ordering.
func UniformSample(seedHash, requestID, stableKey string) float64 {
	var stack [256]byte
	const prefix = "unified\x00"
	need := len(prefix) + len(seedHash) + 1 + len(requestID) + 1 + len(stableKey)
	var buf []byte
	if need <= len(stack) {
		buf = stack[:0]
	} else {
		buf = make([]byte, 0, need)
	}
	buf = append(buf, prefix...)
	buf = append(buf, seedHash...)
	buf = append(buf, 0)
	buf = append(buf, requestID...)
	buf = append(buf, 0)
	buf = append(buf, stableKey...)
	sum := sha256.Sum256(buf)
	var raw uint64
	for _, b := range sum[:8] {
		raw = (raw << 8) | uint64(b)
	}
	u := (float64(raw>>11) + 0.5) / float64(uint64(1)<<53)
	return math.Min(math.Max(u, math.SmallestNonzeroFloat64), 1-1e-16)
}

// ManualCandidate describes a candidate input for manual priority-weighted or
// strict-order ranking.
type ManualCandidate struct {
	Priority         int
	Weight           int
	HealthMultiplier float64
	Inflight         int64
	Capacity         int64
	StableKey        string
	SortID           string
}

// RankManual returns candidate indices ordered according to StrategyManual under mode.
func RankManual(cands []ManualCandidate, mode ManualMode, equalIfZero bool, seedHash string) []int {
	indices := make([]int, len(cands))
	scores := make([]float64, len(cands))
	keys := make([]float64, len(cands))
	for i, c := range cands {
		indices[i] = i
		scores[i] = ManualScore(c.Weight, equalIfZero, c.HealthMultiplier, c.Inflight, c.Capacity)
		if mode != ManualModeStrictOrder {
			keys[i] = ManualOrderKey(seedHash, c.StableKey, scores[i])
		}
	}
	slices.SortStableFunc(indices, func(ia, ib int) int {
		a, b := cands[ia], cands[ib]
		if a.Priority != b.Priority {
			return cmp.Compare(a.Priority, b.Priority)
		}
		if mode == ManualModeStrictOrder {
			if scores[ia] != scores[ib] {
				return cmp.Compare(scores[ib], scores[ia])
			}
			idA, idB := a.SortID, b.SortID
			if idA == "" {
				idA = a.StableKey
			}
			if idB == "" {
				idB = b.StableKey
			}
			return strings.Compare(idA, idB)
		}
		if keys[ia] != keys[ib] {
			return cmp.Compare(keys[ia], keys[ib])
		}
		if scores[ia] != scores[ib] {
			return cmp.Compare(scores[ib], scores[ia])
		}
		return strings.Compare(a.StableKey, b.StableKey)
	})
	return indices
}
