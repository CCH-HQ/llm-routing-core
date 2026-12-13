// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imageinput_test

import (
	"slices"
	"testing"

	"pgregory.net/rapid"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/imageinput"
)

func TestPlanMergeFormulaAndGridLayout(t *testing.T) {
	// 任务 22 场景：Anthropic + limit_overrides maxImages=4，C=4，发送 10 张图。
	ov := imageinput.OverridesFromLimits(&catgen.ImageInputLimits{MaxImages: 4})
	cond := imageinput.ResolveCondition(
		mustEndpointLimits(t, "anthropic.conversation.anthropic_messages.create"),
		ov,
		imageinput.DefaultSettings(),
		imageinput.ModelInfo{Name: "claude-sonnet-4-5", MaxInputTokens: 200000},
	)

	cands := make([]imageinput.MergeCandidate, 10)
	for i := range cands {
		cands[i] = imageinput.MergeCandidate{
			Index:  i,
			Order:  i + 1,
			Source: catgen.ImageInputSourceBase64,
		}
	}

	plan := imageinput.PlanMerge(cands, cond, false)
	if plan.NeededGroups != 2 || len(plan.Groups) != 2 || plan.ResultingImages != 4 {
		t.Fatalf("plan = %+v, want NeededGroups=2 len=2 ResultingImages=4", plan)
	}
	if !slices.Equal(plan.Groups[0].MemberOrders(), []int{1, 2, 3, 4}) {
		t.Fatalf("group 0 = %v, want [1 2 3 4]", plan.Groups[0].MemberOrders())
	}
	if !slices.Equal(plan.Groups[1].MemberOrders(), []int{5, 6, 7, 8}) {
		t.Fatalf("group 1 = %v, want [5 6 7 8]", plan.Groups[1].MemberOrders())
	}
	// Anthropic 标准有效分辨率 1568 / 1229312 -> 2x2 网格，每格 floor(sqrt(1229312/4))=554。
	g0 := plan.Groups[0]
	if g0.Cols != 2 || g0.Rows != 2 || g0.CellWidth != 554 || g0.CellHeight != 554 || g0.CanvasWidth != 1108 || g0.CanvasHeight != 1108 {
		t.Fatalf("grid = %+v, want 2x2 cell=554 canvas=1108", g0)
	}
	if g0.LabelFontSize != 33 { // round(554 * 0.06) = 33
		t.Fatalf("LabelFontSize = %d, want 33", g0.LabelFontSize)
	}
	if g0.OutputFormat != "image/jpeg" {
		t.Fatalf("OutputFormat = %q, want image/jpeg", g0.OutputFormat)
	}

	// Claude 4.7 高有效分辨率 2576 / 3750656 -> 2x2 每格 floor(sqrt(3750656/4))=968。
	cond47 := imageinput.ResolveCondition(
		mustEndpointLimits(t, "anthropic.conversation.anthropic_messages.create"),
		ov,
		imageinput.DefaultSettings(),
		imageinput.ModelInfo{Name: "claude-opus-4-7", MaxInputTokens: 200000},
	)
	plan47 := imageinput.PlanMerge(cands, cond47, false)
	if plan47.Groups[0].CellWidth != 968 || plan47.Groups[0].CanvasWidth != 1936 {
		t.Fatalf("claude 4.7 merge grid = %+v, want cell=968 canvas=1936", plan47.Groups[0])
	}
}

func TestPlanMergeExclusionsAndFallbacks(t *testing.T) {
	cond := anthropicCond(t, nil)
	cond.MaxImages = 4
	cond.Merge.MaxImagesPerMerge = 4

	cands := []imageinput.MergeCandidate{
		{Index: 0, Order: 1, Source: catgen.ImageInputSourceFile},                   // 不可合并
		{Index: 1, Order: 2, Source: catgen.ImageInputSourceURL, URLFetched: false}, // 不可合并
		{Index: 2, Order: 3, Source: catgen.ImageInputSourceBase64},                 // 可合并 #1
		{Index: 3, Order: 4, Source: catgen.ImageInputSourceBase64, CoordinateSensitive: true},
		{Index: 4, Order: 5, Source: catgen.ImageInputSourceURL, URLFetched: true}, // 可合并 #2
		{Index: 5, Order: 6, Source: catgen.ImageInputSourceBase64, OversizedImage: "error"},
		{Index: 6, Order: 7, Source: catgen.ImageInputSourceBase64}, // 可合并 #3
		{Index: 7, Order: 8, Source: catgen.ImageInputSourceBase64}, // 可合并 #4
		{Index: 8, Order: 9, Source: catgen.ImageInputSourceBase64}, // 可合并 #5（不足第二组）
	}

	// M=9, N=4, C=4 -> k = ceil(5/3) = 2；但可合并图片仅 5 张 -> 只能形成 1 组 [3,5,7,8]，剩余照常发送。
	plan := imageinput.PlanMerge(cands, cond, false)
	if plan.NeededGroups != 2 || len(plan.Groups) != 1 || plan.ResultingImages != 6 {
		t.Fatalf("plan = %+v, want NeededGroups=2 len=1 ResultingImages=6", plan)
	}
	if !slices.Equal(plan.Groups[0].MemberOrders(), []int{3, 5, 7, 8}) {
		t.Fatalf("group 0 = %v, want [3 5 7 8]", plan.Groups[0].MemberOrders())
	}

	// 图片接口或关闭 merge 开关时不合并。
	if p := imageinput.PlanMerge(cands, cond, true); len(p.Groups) != 0 {
		t.Fatalf("image API must not merge: %+v", p)
	}
	disabled := cond.Clone()
	disabled.Merge.Enabled = false
	if p := imageinput.PlanMerge(cands, disabled, false); len(p.Groups) != 0 {
		t.Fatalf("disabled merge must not merge: %+v", p)
	}
}

// TestPlanMergeMonotonicPrefixStabilityProperty 是任务 2 规定的稳定性属性测试：
// 对任意 M1 < M2 与任意交错的可合并/不可合并图片序列，M1 下已形成的全部组在 M2 下完全不变。
func TestPlanMergeMonotonicPrefixStabilityProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 30).Draw(t, "maxImages")
		c := rapid.IntRange(2, 16).Draw(t, "maxPerMerge")
		m2 := rapid.IntRange(2, 80).Draw(t, "M2")
		m1 := rapid.IntRange(1, m2-1).Draw(t, "M1")

		cond := imageinput.Condition{
			Enabled:   true,
			Formats:   []string{"image/jpeg", "image/png"},
			MaxImages: int64(n),
			Merge: imageinput.MergeSettings{
				Enabled:           true,
				MaxImagesPerMerge: c,
			},
			Compress: imageinput.CompressSettings{
				Enabled: true,
				Quality: 85,
			},
			EffectiveMaxLongEdge: 1568,
			EffectiveMaxPixels:   1229312,
		}

		all := make([]imageinput.MergeCandidate, m2)
		for i := range all {
			kind := rapid.IntRange(0, 6).Draw(t, "kind")
			cand := imageinput.MergeCandidate{Index: i, Order: i + 1}
			switch kind {
			case 0, 1, 2, 3:
				cand.Source = catgen.ImageInputSourceBase64
			case 4:
				cand.Source = catgen.ImageInputSourceURL
				cand.URLFetched = rapid.Bool().Draw(t, "fetched")
			case 5:
				cand.Source = catgen.ImageInputSourceFile
			default:
				cand.Source = catgen.ImageInputSourceBase64
				cand.CoordinateSensitive = true
			}
			all[i] = cand
		}

		p1 := imageinput.PlanMerge(all[:m1], cond, false)
		p2 := imageinput.PlanMerge(all[:m2], cond, false)

		if len(p1.Groups) > len(p2.Groups) {
			t.Fatalf("groups shrank from %d (M1=%d) to %d (M2=%d)", len(p1.Groups), m1, len(p2.Groups), m2)
		}
		for j, g1 := range p1.Groups {
			g2 := p2.Groups[j]
			if g1.GroupIndex != g2.GroupIndex || g1.Cols != g2.Cols || g1.Rows != g2.Rows {
				t.Fatalf("group %d layout changed between M1=%d and M2=%d: %+v vs %+v", j, m1, m2, g1, g2)
			}
			if !slices.Equal(g1.MemberOrders(), g2.MemberOrders()) {
				t.Fatalf("group %d members changed between M1=%d and M2=%d: %v vs %v",
					j, m1, m2, g1.MemberOrders(), g2.MemberOrders())
			}
			if len(g1.Members) != c {
				t.Fatalf("group %d size=%d, want C=%d", j, len(g1.Members), c)
			}
		}
	})
}

// TestPlanMergeManyImagesThresholdStability 固定合并图尺寸与 manyImages.above 的关系(§5.3:张数超过 above 时取多图规则的尺寸):
//   - M1、M2 在阈值同一侧时，已形成的组连同格子尺寸完全不变，上游前缀缓存不失效；
//   - 跨过阈值时成员与网格不变，格子只缩小到满足多图规则的尺寸，这是硬性上限，只会发生一次。
func TestPlanMergeManyImagesThresholdStability(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 12).Draw(t, "maxImages")
		c := rapid.IntRange(2, 9).Draw(t, "maxPerMerge")
		above := rapid.IntRange(n, 30).Draw(t, "above")
		manyEdge := rapid.Int64Range(600, 2000).Draw(t, "manyEdge")
		m2 := rapid.IntRange(n+2, 60).Draw(t, "M2")
		m1 := rapid.IntRange(n+1, m2-1).Draw(t, "M1")

		cond := imageinput.Condition{
			Enabled:    true,
			Formats:    []string{"image/jpeg", "image/png"},
			MaxImages:  int64(n),
			MaxWidth:   8000,
			MaxHeight:  8000,
			ManyImages: &imageinput.ManyImagesLimits{Above: int64(above), MaxWidth: manyEdge, MaxHeight: manyEdge},
			Merge:      imageinput.MergeSettings{Enabled: true, MaxImagesPerMerge: c},
			Compress:   imageinput.CompressSettings{Enabled: true, Quality: 85},
		}
		all := make([]imageinput.MergeCandidate, m2)
		for i := range all {
			all[i] = imageinput.MergeCandidate{Index: i, Order: i + 1, Source: catgen.ImageInputSourceBase64}
		}
		p1 := imageinput.PlanMerge(all[:m1], cond, false)
		p2 := imageinput.PlanMerge(all[:m2], cond, false)
		sameSide := (m1 > above) == (m2 > above)
		for j, g1 := range p1.Groups {
			g2 := p2.Groups[j]
			if !slices.Equal(g1.MemberOrders(), g2.MemberOrders()) || g1.Cols != g2.Cols || g1.Rows != g2.Rows {
				t.Fatalf("group %d members or grid changed between M1=%d and M2=%d", j, m1, m2)
			}
			if sameSide && (g1.CellWidth != g2.CellWidth || g1.CellHeight != g2.CellHeight) {
				t.Fatalf("group %d cells changed on the same side of above=%d: M1=%d %dx%d, M2=%d %dx%d",
					j, above, m1, g1.CellWidth, g1.CellHeight, m2, g2.CellWidth, g2.CellHeight)
			}
			if !sameSide && (g2.CellWidth > g1.CellWidth || g2.CellHeight > g1.CellHeight) {
				t.Fatalf("group %d cells grew when crossing above=%d: %dx%d -> %dx%d", j, above, g1.CellWidth, g1.CellHeight, g2.CellWidth, g2.CellHeight)
			}
		}
		for _, p := range []struct {
			plan imageinput.MergePlan
			m    int
		}{{p1, m1}, {p2, m2}} {
			for _, g := range p.plan.Groups {
				if p.m > above && (int64(g.CanvasWidth) > manyEdge || int64(g.CanvasHeight) > manyEdge) {
					t.Fatalf("M=%d > above=%d: canvas %dx%d exceeds the many-images limit %d", p.m, above, g.CanvasWidth, g.CanvasHeight, manyEdge)
				}
			}
		}
	})
}

func TestMergeTexts(t *testing.T) {
	gotCombined := imageinput.CombinedImageText([]int{3, 4, 5, 6})
	wantCombined := "[Combined image: images 3, 4, 5, 6 of this request, each labeled with its number in the top-left corner, left to right, top to bottom.]"
	if gotCombined != wantCombined {
		t.Fatalf("CombinedImageText =\n  %q\nwant:\n  %q", gotCombined, wantCombined)
	}

	gotPlaceholder := imageinput.PlaceholderImageText(4)
	wantPlaceholder := "[Image 4 of this request is shown in the combined image above, labeled 4.]"
	if gotPlaceholder != wantPlaceholder {
		t.Fatalf("PlaceholderImageText =\n  %q\nwant:\n  %q", gotPlaceholder, wantPlaceholder)
	}
}
