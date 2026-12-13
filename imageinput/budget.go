// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imageinput

import (
	"slices"
)

// §5.4 请求总体积超限降档的固定常量。
const (
	// BudgetThresholdPercent 是触发降档的请求总上限占比（98%）。
	BudgetThresholdPercent int64 = 98
	// MaxBudgetRounds 是降档的最多轮次/档数（最多降两档、两轮）。
	MaxBudgetRounds = 2
)

// BudgetLimit 返回触发请求总体积降档的字节阈值（maxRequestBytes 的 98%）。
// maxRequestBytes <= 0 时返回 0（不限制）。
func BudgetLimit(maxRequestBytes int64) int64 {
	if maxRequestBytes <= 0 {
		return 0
	}
	return (maxRequestBytes * BudgetThresholdPercent) / 100
}

// BudgetItem 表示参与 §5.4 请求总体积预算评估的一张图片（单张结果或合并图结果）。
type BudgetItem struct {
	// Index 是图片（或合并组）在调用方列表中的标识下标。
	Index int
	// Order 是图片在请求中的顺序号（1-based）；合并图可取组内最后一张成员的序号。
	// 降档按 Order 从大到小（从最新的图片开始往前）进行。
	Order int
	// DecodedBytes 是当前结果的解码字节数。
	DecodedBytes int64
	// EncodedBytes 是当前结果在请求体中所占的字节数（如 base64 文本长度）；
	// 为 0 时按 Base64EncodedLen(DecodedBytes) 估算。
	EncodedBytes int64
	// Tier 是当前已经降过的档数（0=初始结果，1=第 1 轮减半，2=第 2 轮再减半）。
	Tier int
	// Downscalable 表示该图片是否允许降档重处理（文件图片、未下载链接图片等为 false）。
	Downscalable bool
}

// EffectiveEncodedBytes 返回图片当前计入请求体的编码字节数。
func (b BudgetItem) EffectiveEncodedBytes() int64 {
	if b.EncodedBytes > 0 {
		return b.EncodedBytes
	}
	return Base64EncodedLen(b.DecodedBytes)
}

// BudgetState 是 §5.4 降档循环的当前状态。
type BudgetState struct {
	// TotalRequestBytes 是估算的处理后请求体当前总字节数。
	TotalRequestBytes int64
	// MaxRequestBytes 是端点的请求总上限（maxRequestBytes）。
	MaxRequestBytes int64
	// Items 是参与评估的全部图片项。
	Items []BudgetItem
}

// BudgetStep 描述下一次应当执行的单张图片降档指令。
type BudgetStep struct {
	// Slot 是目标项在 BudgetState.Items 中的切片下标。
	Slot int
	// Index 是目标项的 BudgetItem.Index。
	Index int
	// Order 是目标项的请求序号。
	Order int
	// Round 是本次降档所属的轮次（1 或 2）。
	Round int
	// TargetDecodedBytes 是本次重处理的解码字节目标（上一轮结果的一半，至少 1 字节）。
	TargetDecodedBytes int64
}

// BudgetResult 是调用方对单张图片按 TargetDecodedBytes 重新处理后的实际结果。
type BudgetResult struct {
	DecodedBytes int64
	EncodedBytes int64
}

// NextBudgetStep 按 §5.4 返回下一步应当降档的图片；若当前总长度已在 98% 以内或两轮已全部降完，返回 false。
// 顺序保证：在每一轮（第 1 轮、第 2 轮）内，严格从最新图片（Order 最大）往前推进，
// 让较早图片保持上一轮结果以维持上游提示缓存前缀有效。
func NextBudgetStep(state BudgetState) (BudgetStep, bool) {
	limit := BudgetLimit(state.MaxRequestBytes)
	if limit <= 0 || state.TotalRequestBytes <= limit || len(state.Items) == 0 {
		return BudgetStep{}, false
	}

	// 按 Order 降序（同 Order 按切片逆序）得到“从最新往前”的扫描顺序。
	order := make([]int, len(state.Items))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		ia, ib := state.Items[a], state.Items[b]
		if ia.Order != ib.Order {
			if ia.Order > ib.Order {
				return -1
			}
			return 1
		}
		if a > b {
			return -1
		}
		if a < b {
			return 1
		}
		return 0
	})

	for round := 1; round <= MaxBudgetRounds; round++ {
		for _, slot := range order {
			item := state.Items[slot]
			if !item.Downscalable || item.Tier >= round || item.DecodedBytes <= 1 {
				continue
			}
			target := max(int64(1), item.DecodedBytes/2)
			return BudgetStep{
				Slot:               slot,
				Index:              item.Index,
				Order:              item.Order,
				Round:              round,
				TargetDecodedBytes: target,
			}, true
		}
	}
	return BudgetStep{}, false
}

// ApplyBudgetDownscale 执行 §5.4 的逐张降档循环：
// 每次选出最新未降档的图片调用 reprocess，若成功且体积更小则更新总长度与该项大小；
// 只要总长度落回 maxRequestBytes 的 98% 以内，或完成最多两轮降档，即停止并返回已执行的步骤与最终状态。
func ApplyBudgetDownscale(state BudgetState, reprocess func(BudgetStep) (BudgetResult, bool)) (BudgetState, []BudgetStep) {
	cur := BudgetState{
		TotalRequestBytes: state.TotalRequestBytes,
		MaxRequestBytes:   state.MaxRequestBytes,
		Items:             slices.Clone(state.Items),
	}
	var steps []BudgetStep
	for {
		step, ok := NextBudgetStep(cur)
		if !ok {
			return cur, steps
		}
		steps = append(steps, step)
		item := &cur.Items[step.Slot]
		item.Tier = step.Round

		if reprocess == nil {
			continue
		}
		res, ok := reprocess(step)
		if !ok || res.DecodedBytes <= 0 {
			// 重处理失败（如 cannot_fit）时不再在下一轮对同一字节目标重复尝试。
			item.Tier = MaxBudgetRounds
			continue
		}
		oldEnc := item.EffectiveEncodedBytes()
		newEnc := res.EncodedBytes
		if newEnc <= 0 {
			newEnc = Base64EncodedLen(res.DecodedBytes)
		}
		if newEnc < oldEnc {
			cur.TotalRequestBytes -= oldEnc - newEnc
			item.DecodedBytes = res.DecodedBytes
			item.EncodedBytes = newEnc
		} else {
			// 未能缩小体积时，同样不再于下一轮以相同目标重复尝试。
			item.Tier = MaxBudgetRounds
		}
	}
}

// PlanBudgetDownscales 在假定每次降档刚好达到一半字节目标的前提下，预览 §5.4 所需的降档步骤序列。
func PlanBudgetDownscales(totalRequestBytes, maxRequestBytes int64, items []BudgetItem) []BudgetStep {
	_, steps := ApplyBudgetDownscale(BudgetState{
		TotalRequestBytes: totalRequestBytes,
		MaxRequestBytes:   maxRequestBytes,
		Items:             items,
	}, func(step BudgetStep) (BudgetResult, bool) {
		return BudgetResult{
			DecodedBytes: step.TargetDecodedBytes,
			EncodedBytes: Base64EncodedLen(step.TargetDecodedBytes),
		}, true
	})
	return steps
}
