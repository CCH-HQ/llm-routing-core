// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imageinput

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

// DefaultMergeCanvasEdge 是端点既无有效分辨率又无单张尺寸上限时合并图的默认长边像素。
const DefaultMergeCanvasEdge int64 = 2048

// MergeCandidate 是参与 §5.3 张数超限分组计算的一张请求图片。
type MergeCandidate struct {
	// Index 是图片在调用方数组中的下标（0-based）。
	Index int
	// Order 是图片在请求中的顺序号（1-based，按文档顺序），绘于合并图格子左上角。
	Order int
	// Source 是图片来源（base64 / url / file）。
	Source catgen.ImageInputSource
	// URLFetched 表示链接图片是否已下载为本地字节。
	URLFetched bool
	// CoordinateSensitive / OversizedImage / HasTransformations 用于排除坐标敏感图片。
	CoordinateSensitive bool
	OversizedImage      string
	HasTransformations  bool
}

// IsMergeable 报告该图片是否允许参与合并（§5.3：内联图片与已下载的链接图片，排除坐标敏感图片）。
func (c MergeCandidate) IsMergeable() bool {
	if c.CoordinateSensitive ||
		strings.EqualFold(strings.TrimSpace(c.OversizedImage), "error") ||
		c.HasTransformations {
		return false
	}
	switch c.Source {
	case "", catgen.ImageInputSourceBase64:
		return true
	case catgen.ImageInputSourceURL:
		return c.URLFetched
	default:
		return false
	}
}

// MergeGroup 描述一组被拼成单张合并图的成员与网格规格（§5.3、§7.5 第 9 步）。
type MergeGroup struct {
	// GroupIndex 是合并组序号（0-based）。第 j 组的成员只取决于 j，不取决于总张数 M。
	GroupIndex int
	// Members 是按请求顺序排列的成员列表（固定长度 C = MaxImagesPerMerge）。
	Members []MergeCandidate
	// Cols 与 Rows 是网格列数与行数：Cols = ceil(sqrt(C))。
	Cols int
	Rows int
	// CellWidth 与 CellHeight 是每格等分后的像素尺寸。
	CellWidth  int
	CellHeight int
	// CanvasWidth 与 CanvasHeight 是合并图总像素尺寸（Cols*CellWidth × Rows*CellHeight）。
	CanvasWidth  int
	CanvasHeight int
	// LabelFontSize 是左上角序号字号（格子短边的 6% 取整，§7.5 第 9 步）。
	LabelFontSize int
	// OutputFormat 是合并图输出格式（白底不透明，按 jpeg → webp → png 选端点首个接受格式）。
	OutputFormat string
	// Quality 与 TargetBytes 是编码质量与单张解码字节目标。
	Quality     int
	TargetBytes int64
}

// MemberOrders 返回组内成员的 1-based 请求序号列表。
func (g MergeGroup) MemberOrders() []int {
	orders := make([]int, len(g.Members))
	for i, m := range g.Members {
		orders[i] = m.Order
	}
	return orders
}

// MergePlan 是 PlanMerge 输出的完整合并方案。
type MergePlan struct {
	// TotalImages 是原始图片张数 M。
	TotalImages int
	// MaxImages 是生效的张数上限 N。
	MaxImages int
	// NeededGroups 是公式 k = ceil((M - N) / (C - 1)) 计算出的所需组数。
	NeededGroups int
	// Groups 是实际形成的合并组；可合并图片不足时取前 min(k, len(mergeable)/C) 组。
	Groups []MergeGroup
	// ResultingImages 是合并后的总图片张数。
	ResultingImages int
}

// PlanMerge 按设计文档 §5.3 计算张数超限时的合并分组与网格布局。
//
// 前缀稳定性保证（§5.3、任务 2）：
//   - 每组固定容纳 C = merge.max_images_per_merge 张可合并图片；
//   - 按请求顺序从最早的可合并图片开始，每 C 张为一组，取前 min(k, len(mergeable)/C) 组；
//   - 第 j 组的成员恒为 mergeable[j*C : (j+1)*C]，仅取决于 j，不取决于 M；
//   - 因此对任意 M1 < M2（前 M1 张图片保持不变），M1 下已形成的全部组在 M2 下逐一保持完全不变。
func PlanMerge(candidates []MergeCandidate, cond Condition, isImageAPI bool) MergePlan {
	m := len(candidates)
	n := int(cond.MaxImages)
	plan := MergePlan{
		TotalImages:     m,
		MaxImages:       n,
		ResultingImages: m,
	}
	if !cond.Enabled || !cond.Merge.Enabled || isImageAPI || n <= 0 || m <= n {
		return plan
	}
	c := cond.Merge.MaxImagesPerMerge
	if c < 2 {
		c = DefaultMaxImagesPerMerge
	}
	// k = ceil((M - N) / (C - 1))。
	k := (m - n + (c - 2)) / (c - 1)
	plan.NeededGroups = k

	mergeable := make([]MergeCandidate, 0, m)
	for _, cand := range candidates {
		if cand.IsMergeable() {
			mergeable = append(mergeable, cand)
		}
	}
	// 只形成满 C 张的组，严格保证“第 j 组的成员只取决于 j，不取决于 M”与单调前缀稳定；
	// 可合并图片不足时尽量形成满组，剩下的张数照常发送（§5.3）。
	numGroups := min(k, len(mergeable)/c)
	if numGroups <= 0 {
		return plan
	}

	cols, rows := GridLayout(c)
	cellW, cellH := computeMergeCellSize(cols, rows, m, cond)
	labelFont := max(1, int(math.Round(float64(min(cellW, cellH))*0.06)))
	outFmt := chooseOutputFormat("", false, cond)
	if outFmt == "" {
		outFmt = "image/jpeg"
	}
	quality := cond.Compress.Quality
	if quality <= 0 {
		quality = DefaultCompressQuality
	}
	targetBytes := cond.MaxImageDecodedBytes()

	groups := make([]MergeGroup, numGroups)
	for j := range numGroups {
		members := make([]MergeCandidate, c)
		copy(members, mergeable[j*c:(j+1)*c])
		groups[j] = MergeGroup{
			GroupIndex:    j,
			Members:       members,
			Cols:          cols,
			Rows:          rows,
			CellWidth:     cellW,
			CellHeight:    cellH,
			CanvasWidth:   cols * cellW,
			CanvasHeight:  rows * cellH,
			LabelFontSize: labelFont,
			OutputFormat:  outFmt,
			Quality:       quality,
			TargetBytes:   targetBytes,
		}
	}
	plan.Groups = groups
	plan.ResultingImages = m - numGroups*(c-1)
	return plan
}

// computeMergeCellSize 按 §5.3 计算每格等分尺寸：
// 优先取端点的有效分辨率；没有有效分辨率时取单张尺寸与像素上限（张数超过 manyImages.above 时取多图规则尺寸）；
// 若均未声明则回退到 compress.max_long_edge 或默认画布长边。
func computeMergeCellSize(cols, rows, totalImages int, cond Condition) (cellW, cellH int) {
	hardW, hardH := cond.EffectiveMaxDims(totalImages)
	var maxW, maxH, maxPx int64

	if cond.EffectiveMaxLongEdge > 0 || cond.EffectiveMaxPixels > 0 {
		maxW = minPositive(cond.EffectiveMaxLongEdge, hardW)
		maxH = minPositive(cond.EffectiveMaxLongEdge, hardH)
		maxPx = minPositive(cond.EffectiveMaxPixels, cond.MaxPixels)
	} else {
		maxW = hardW
		maxH = hardH
		maxPx = cond.MaxPixels
	}

	if maxW <= 0 && maxH <= 0 && maxPx <= 0 {
		edge := cond.Compress.MaxLongEdge
		if edge <= 0 {
			edge = DefaultMergeCanvasEdge
		}
		maxW = edge
		maxH = edge
	}

	// 每格等分采用正方形单元格，保证所有格子大小一致且画布不超过 maxW、maxH、maxPx。
	var cell int64
	if maxW > 0 {
		cell = maxW / int64(cols)
	}
	if maxH > 0 {
		hCell := maxH / int64(rows)
		if cell == 0 || hCell < cell {
			cell = hCell
		}
	}
	if maxPx > 0 {
		pxCell := int64(math.Floor(math.Sqrt(float64(maxPx) / float64(int64(cols)*int64(rows)))))
		if cell == 0 || pxCell < cell {
			cell = pxCell
		}
	}
	if cell < 1 {
		cell = 1
	}
	// 防止浮点开方边界导致总像素超出 maxPx。
	for maxPx > 0 && (int64(cols)*cell)*(int64(rows)*cell) > maxPx && cell > 1 {
		cell--
	}
	return int(cell), int(cell)
}

// CombinedImageText 返回插入在合并图之前的固定英文说明文字（§5.3）。
func CombinedImageText(orders []int) string {
	var b strings.Builder
	b.WriteString("[Combined image: images ")
	for i, order := range orders {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(strconv.Itoa(order))
	}
	b.WriteString(" of this request, each labeled with its number in the top-left corner, left to right, top to bottom.]")
	return b.String()
}

// PlaceholderImageText 返回替换组内其余图片块的固定英文占位文字（§5.3）。
func PlaceholderImageText(order int) string {
	return fmt.Sprintf("[Image %d of this request is shown in the combined image above, labeled %d.]", order, order)
}
