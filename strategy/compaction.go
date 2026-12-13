// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import (
	"math"

	"gonum.org/v1/gonum/mathext"
)

const compactionAlpha = 0.05

const jeffreysPrior = 0.5

type CompactionSupport string

const (
	CompactionSupported   CompactionSupport = "native"
	CompactionUnknown     CompactionSupport = "unknown"
	CompactionUnsupported CompactionSupport = "unsupported"
)

type CompactionEvidence struct {
	Native      float64 `json:"native"`
	Miss        float64 `json:"miss"`
	RatePerHour float64 `json:"ratePerHour"`
}

const maxCompactionEvidence = 1e9

func clampNonNegFinite(v float64) float64 {
	if !(v > 0) {
		return 0
	}
	if v > maxCompactionEvidence {
		return maxCompactionEvidence
	}
	return v
}

// NativeProbability handles native probability.
func (e CompactionEvidence) NativeProbability() float64 {
	return 1 - mathext.RegIncBeta(jeffreysPrior+clampNonNegFinite(e.Native), jeffreysPrior+clampNonNegFinite(e.Miss), 0.5)
}

// Support handles support.
func (e CompactionEvidence) Support() CompactionSupport {
	p := e.NativeProbability()
	switch {
	case p >= 1-compactionAlpha:
		return CompactionSupported
	case p <= compactionAlpha:
		return CompactionUnsupported
	default:
		return CompactionUnknown
	}
}

// CompactionEvidenceFor handles compaction evidence for.
func (s *Snapshot) CompactionEvidenceFor(providerKeyID string, subject Subject, local Moments) CompactionEvidence {
	var out CompactionEvidence
	if s != nil {
		if e, ok := s.Keys[KeyID(providerKeyID, subject)]; ok {
			out = CompactionEvidence{Native: e.CompactNative, Miss: e.CompactMiss, RatePerHour: e.CompactRatePerHour}
		}
	}
	out.Native += local.CompactNative
	out.Miss += local.CompactMiss
	return out
}

// CompactionExplorationFloor handles compaction exploration floor.
func CompactionExplorationFloor(setRatePerHour float64, candidates int) float64 {
	if candidates <= 0 {
		return 0
	}
	even := 1 / float64(candidates)
	if !(setRatePerHour > 0) {
		return even
	}
	return math.Min(MinExplorationRatePerHour/setRatePerHour, even)
}
