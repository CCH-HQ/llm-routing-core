// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import "fmt"

// TimingBasis selects the boundary separating initial wait latency from token
// generation throughput (TPS).
type TimingBasis string

const (
	// TimingBasisTTFB measures initial latency up to the first upstream byte.
	TimingBasisTTFB TimingBasis = "ttfb"
	// TimingBasisTTFT measures initial latency up to the first valid content chunk.
	TimingBasisTTFT TimingBasis = "ttft"
)

// DefaultTimingBasis is the default TPS timing boundary.
const DefaultTimingBasis = TimingBasisTTFB

// ParseTimingBasis parses raw into a TimingBasis or returns an error.
func ParseTimingBasis(raw string) (TimingBasis, error) {
	switch TimingBasis(raw) {
	case TimingBasisTTFB, TimingBasisTTFT:
		return TimingBasis(raw), nil
	default:
		return "", fmt.Errorf("strategy: unknown timing basis %q", raw)
	}
}

// Valid reports whether b is a supported TimingBasis.
func (b TimingBasis) Valid() bool {
	return b == TimingBasisTTFB || b == TimingBasisTTFT
}
