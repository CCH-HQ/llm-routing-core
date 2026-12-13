// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imageinput_test

import (
	"slices"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/imageinput"
)

func TestBudgetDownscaleNewestFirstAndPrefixPreserved(t *testing.T) {
	// maxRequestBytes = 10_000_000 -> 98% = 9_800_000。
	// 3 张图，每张解码 3_000_000（base64 = 4_000_000），非图片字节 100_000，总计 12_100_000 > 9_800_000。
	// 从最新 (#3) 开始降档：
	//   #3 减半 -> 1_500_000 (base64 2_000_000)，总计 10_100_000 > 9_800_000
	//   #2 减半 -> 1_500_000 (base64 2_000_000)，总计 8_100_000 <= 9_800_000 -> 停止！
	// #1 完全未动，上游提示缓存前缀保持有效。
	items := []imageinput.BudgetItem{
		{Index: 0, Order: 1, DecodedBytes: 3_000_000, EncodedBytes: 4_000_000, Downscalable: true},
		{Index: 1, Order: 2, DecodedBytes: 3_000_000, EncodedBytes: 4_000_000, Downscalable: true},
		{Index: 2, Order: 3, DecodedBytes: 3_000_000, EncodedBytes: 4_000_000, Downscalable: true},
	}

	steps := imageinput.PlanBudgetDownscales(12_100_000, 10_000_000, items)
	if len(steps) != 2 {
		t.Fatalf("len(steps) = %d, want 2: %+v", len(steps), steps)
	}
	if steps[0].Order != 3 || steps[0].Round != 1 || steps[0].TargetDecodedBytes != 1_500_000 {
		t.Fatalf("step[0] = %+v, want Order=3 Round=1 Target=1500000", steps[0])
	}
	if steps[1].Order != 2 || steps[1].Round != 1 || steps[1].TargetDecodedBytes != 1_500_000 {
		t.Fatalf("step[1] = %+v, want Order=2 Round=1 Target=1500000", steps[1])
	}
}

func TestBudgetDownscaleMaxTwoRoundsAndSkipsNonDownscalable(t *testing.T) {
	// 极小预算，迫使走完完整的两轮（最多两档），并在每轮跳过不可降档项（如 file 图片）。
	items := []imageinput.BudgetItem{
		{Index: 0, Order: 1, DecodedBytes: 4000, Downscalable: true},
		{Index: 1, Order: 2, DecodedBytes: 4000, Downscalable: false}, // 跳过
		{Index: 2, Order: 3, DecodedBytes: 4000, Downscalable: true},
	}

	finalState, steps := imageinput.ApplyBudgetDownscale(imageinput.BudgetState{
		TotalRequestBytes: 50_000,
		MaxRequestBytes:   1_000, // 98% = 980，永不满足
		Items:             items,
	}, func(step imageinput.BudgetStep) (imageinput.BudgetResult, bool) {
		return imageinput.BudgetResult{
			DecodedBytes: step.TargetDecodedBytes,
			EncodedBytes: imageinput.Base64EncodedLen(step.TargetDecodedBytes),
		}, true
	})

	// 预期：第 1 轮 #3(2000) -> #1(2000)，第 2 轮 #3(1000) -> #1(1000)，随后停止。
	var gotOrders, gotRounds []int
	var gotTargets []int64
	for _, s := range steps {
		gotOrders = append(gotOrders, s.Order)
		gotRounds = append(gotRounds, s.Round)
		gotTargets = append(gotTargets, s.TargetDecodedBytes)
	}
	if !slices.Equal(gotOrders, []int{3, 1, 3, 1}) {
		t.Fatalf("orders = %v, want [3 1 3 1]", gotOrders)
	}
	if !slices.Equal(gotRounds, []int{1, 1, 2, 2}) {
		t.Fatalf("rounds = %v, want [1 1 2 2]", gotRounds)
	}
	if !slices.Equal(gotTargets, []int64{2000, 2000, 1000, 1000}) {
		t.Fatalf("targets = %v, want [2000 2000 1000 1000]", gotTargets)
	}
	if finalState.Items[0].Tier != 2 || finalState.Items[1].Tier != 0 || finalState.Items[2].Tier != 2 {
		t.Fatalf("final tiers = [%d %d %d], want [2 0 2]",
			finalState.Items[0].Tier, finalState.Items[1].Tier, finalState.Items[2].Tier)
	}
}

func TestBudgetWithin98PercentDoesNothing(t *testing.T) {
	items := []imageinput.BudgetItem{
		{Index: 0, Order: 1, DecodedBytes: 1_000_000, Downscalable: true},
	}
	if steps := imageinput.PlanBudgetDownscales(9_800_000, 10_000_000, items); len(steps) != 0 {
		t.Fatalf("at exact 98%% threshold expected 0 steps, got %+v", steps)
	}
	if steps := imageinput.PlanBudgetDownscales(99_999_999, 0, items); len(steps) != 0 {
		t.Fatalf("with unlimited maxRequestBytes expected 0 steps, got %+v", steps)
	}
}

func TestBudgetFailedOrNonShrinkingItemNotRetriedInRound2(t *testing.T) {
	items := []imageinput.BudgetItem{
		{Index: 0, Order: 1, DecodedBytes: 4000, Downscalable: true}, // 正常缩减两轮
		{Index: 1, Order: 2, DecodedBytes: 4000, Downscalable: true}, // 第 1 轮返回不缩小
		{Index: 2, Order: 3, DecodedBytes: 4000, Downscalable: true}, // 第 1 轮失败（cannot_fit）
	}

	_, steps := imageinput.ApplyBudgetDownscale(imageinput.BudgetState{
		TotalRequestBytes: 50_000,
		MaxRequestBytes:   1_000,
		Items:             items,
	}, func(step imageinput.BudgetStep) (imageinput.BudgetResult, bool) {
		switch step.Order {
		case 3:
			return imageinput.BudgetResult{}, false
		case 2:
			return imageinput.BudgetResult{DecodedBytes: 4000, EncodedBytes: imageinput.Base64EncodedLen(4000)}, true
		default:
			return imageinput.BudgetResult{
				DecodedBytes: step.TargetDecodedBytes,
				EncodedBytes: imageinput.Base64EncodedLen(step.TargetDecodedBytes),
			}, true
		}
	})

	// 预期：第 1 轮依次试 #3（失败）-> #2（未缩小）-> #1（缩到 2000）；第 2 轮仅试 #1（缩到 1000），不重复试 #3/#2。
	var gotOrders, gotRounds []int
	for _, s := range steps {
		gotOrders = append(gotOrders, s.Order)
		gotRounds = append(gotRounds, s.Round)
	}
	if !slices.Equal(gotOrders, []int{3, 2, 1, 1}) || !slices.Equal(gotRounds, []int{1, 1, 1, 2}) {
		t.Fatalf("got orders=%v rounds=%v, want orders=[3 2 1 1] rounds=[1 1 1 2]", gotOrders, gotRounds)
	}
}
