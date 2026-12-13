// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy_test

import (
	"slices"
	"strconv"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/strategy"
)

func TestManualPriorityAndWeight(t *testing.T) {
	candidates := []strategy.ManualCandidate{
		{StableKey: "backup", Priority: 2, Weight: 999},
		{StableKey: "primary-a", Priority: 1, Weight: 3},
		{StableKey: "primary-b", Priority: 1, Weight: 1},
		{StableKey: "inactive", Priority: 1},
	}
	before := slices.Clone(candidates)
	const draws = 10_000
	first := 0
	for i := range draws {
		seed := strconv.Itoa(i)
		order := strategy.RankManual(candidates, strategy.ManualModePriorityWeighted, false, seed)
		if len(order) != 4 || order[2] != 3 || order[3] != 0 || order[0]+order[1] != 3 || order[0] == order[1] {
			t.Fatalf("seed %q gave invalid order %v", seed, order)
		}
		if order[0] == 1 {
			first++
		}
	}
	if first < 7200 || first > 7800 {
		t.Fatalf("primary-a selected %d/%d times with 3:1 weights", first, draws)
	}
	if !slices.Equal(candidates, before) {
		t.Fatal("ranking changed the input slice")
	}
}

func TestManualAllZeroWeights(t *testing.T) {
	candidates := []strategy.ManualCandidate{{StableKey: "a"}, {StableKey: "b"}}
	first := 0
	for i := range 1000 {
		seed := strconv.Itoa(i)
		order := strategy.RankManual(candidates, strategy.ManualModePriorityWeighted, true, seed)
		if order[0] == 0 {
			first++
		}
		if repeated := strategy.RankManual(candidates, strategy.ManualModePriorityWeighted, true, seed); !slices.Equal(order, repeated) {
			t.Fatalf("seed %q changed order from %v to %v", seed, order, repeated)
		}
	}
	if first < 420 || first > 580 {
		t.Fatalf("first candidate selected %d/1000 times with equal weights", first)
	}
}
