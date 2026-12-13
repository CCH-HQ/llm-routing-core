// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package effortlevel provides effortlevel primitives.
package effortlevel

import "slices"

const None = "none"

var scale = []string{None, "minimal", "low", "medium", "high", "xhigh", "max"}

const lowRequestRank = 2

// Scale handles scale.
func Scale() []string {
	return slices.Clone(scale)
}

// Rank handles rank.
func Rank(effort string) (rank int, ok bool) {
	rank = slices.Index(scale, effort)
	return rank, rank >= 0
}

// Resolve handles resolve.
func Resolve(requested string, supported []string) (string, bool) {
	want, ok := Rank(requested)
	if !ok || len(supported) == 0 {
		return requested, false
	}
	best, bestDistance := -1, 0
	for _, value := range supported {
		rank, known := Rank(value)
		if !known {
			continue
		}
		distance := rank - want
		if distance < 0 {
			distance = -distance
		}
		if best < 0 || distance < bestDistance || (distance == bestDistance && closerOnTie(want, rank, best)) {
			best, bestDistance = rank, distance
		}
	}
	if best < 0 {
		return requested, false
	}
	return scale[best], true
}

// AnthropicOutput handles anthropic output.
func AnthropicOutput() []string {
	return []string{"low", "medium", "high", "xhigh", "max"}
}

// GeminiGenerate handles gemini generate.
func GeminiGenerate() []string {
	return []string{None, "minimal", "low", "medium", "high"}
}

// Available handles available.
func Available(protocol, modelEfforts []string) []string {
	out := make([]string, 0, len(protocol))
	for _, value := range protocol {
		if slices.Contains(modelEfforts, value) {
			out = append(out, value)
		}
	}
	if len(out) == 0 {
		return protocol
	}
	return out
}

func closerOnTie(want, candidate, current int) bool {
	if want <= lowRequestRank {
		return candidate < current
	}
	return candidate > current
}
