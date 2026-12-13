// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imageinput

import (
	"math"
	"slices"
	"strings"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

// DecideInput 是 §5.2 单张图片决策规则的输入事实与请求上下文。
type DecideInput struct {
	// Source 是图片来源（base64 / url / file），留空视为 base64。
	Source catgen.ImageInputSource
	// URLFetched 为 true 表示外部链接图片已下载完成，按内联图片走处理规则。
	URLFetched bool
	// DeclaredMediaType 是请求体里声明的媒体类型（可能为空）。
	DeclaredMediaType string
	// ActualFormat 是探测出的实际图片 MIME 类型（如 image/png、image/heic）。
	ActualFormat string
	// Width 与 Height 是按 EXIF 方向转正后的像素宽高。
	Width  int
	Height int
	// Pages 是帧数/页数；<= 1 为静态图，> 1 为动图。
	Pages int
	// HasAlpha 表示图片带有透明通道。
	HasAlpha bool
	// DecodedBytes 是解码后的原始文件字节数。
	DecodedBytes int64
	// Base64Bytes 是原请求体里 base64 文本字节数；为 0 时按 DecodedBytes 换算。
	Base64Bytes int64
	// CoordinateSensitive 为 true 表示坐标敏感图片（computer use / browser use 截图等）。
	CoordinateSensitive bool
	// OversizedImage 是 Anthropic 图片块的 oversized_image 原值（如 "error"）。
	OversizedImage string
	// HasTransformations 表示 Anthropic 图片块带有 transformations 字段。
	HasTransformations bool
	// TotalImages 是本次请求中的全部图片张数 M，用于判定 manyImages.above。
	TotalImages int
	// ImageAPI 为 true 表示图片接口请求（§12：只做转码、压缩与缩小，不合并、不补白、不转帧图）。
	ImageAPI bool
	// ByteTargetOverride 大于 0 时覆盖字节目标（用于 §5.4 请求总体积超限降档重算）。
	ByteTargetOverride int64
}

// IsCoordinateSensitive 返回按 §4.1 与术语定义判定的有效坐标敏感标记。
// 包含 computer use / browser use 截图，以及带 oversized_image: "error" 或 transformations 的 Anthropic 图片块。
func (in DecideInput) IsCoordinateSensitive() bool {
	return in.CoordinateSensitive ||
		strings.EqualFold(strings.TrimSpace(in.OversizedImage), "error") ||
		in.HasTransformations
}

// Decision 是 Decide 输出的单张图片处理方案，直接驱动 cchp-vips（§7.5）与 gateway 改写（§5.6）。
type Decision struct {
	// KeepOriginal 为 true 表示保持原图不做任何修改。
	KeepOriginal bool
	// NeedFetchURL 为 true 表示需先由 gateway 下载链接图片再重新决策。
	NeedFetchURL bool
	// FixMediaTypeOnly 为 true 表示只需改写媒体类型字段，无需像素解码/重编码。
	FixMediaTypeOnly bool
	// InlineOnly 为 true 表示下载的外部链接图片无需重编码，直接按原字节转 base64 内联写回。
	InlineOnly bool
	// Required 表示本次处理属于必需处理（决定等待上限 wait.required_ms 与字节目标策略）。
	Required bool
	// Actions 按执行顺序记录本次命中的动作集合。
	Actions []Action
	// SkipReason 在因设置关闭、外部链接禁用或坐标敏感跳过必需处理时记录跳过原因（§13.1）。
	SkipReason SkipReason

	// FrameCount > 0 表示将动图按 §7.5 第 3 步抽取 FrameCount 帧拼成网格（Cols × Rows）。
	FrameCount int
	FrameCols  int
	FrameRows  int

	// ResizeWidth / ResizeHeight 是缩放后的内容像素尺寸（供 NewThumbnailSource 使用）。
	ResizeWidth  int
	ResizeHeight int
	// OutputWidth / OutputHeight 是补白后的最终画布尺寸（不补白时与 ResizeWidth / ResizeHeight 相同）。
	OutputWidth  int
	OutputHeight int
	// PadAnchor 是补白锚点（普通图 center，坐标敏感图 top_left）。
	PadAnchor PadAnchor
	// FlattenAlpha 为 true 表示编码前把透明区域铺白色背景。
	FlattenAlpha bool

	// OutputFormat 是编码输出 MIME 类型（image/jpeg、image/webp、image/png）；仅改写类型时为 ActualFormat。
	OutputFormat string
	// Quality 是有损编码初始质量（40–100）。
	Quality int
	// TargetBytes > 0 表示解码后字节目标（必需处理或 §5.4 降档）；0 表示按 Quality 编码。
	TargetBytes int64
	// EnforceMinSaving 为 true 表示编码结果必须至少比原图小 MinSavingPercent%，否则回退为保持原样
	// （若同时存在声明类型不符或需内联，则分别回退到 FallbackFixMediaType / FallbackInlineOnly）。
	// 缩小到有效分辨率的结果不受最小节省比例限制（§5.2 第 9 条）。
	EnforceMinSaving     bool
	MinSavingPercent     int
	FallbackFixMediaType bool
	FallbackInlineOnly   bool
	// ShrunkToEffectiveResolution 标记本次是否因超过端点有效分辨率而缩小。
	ShrunkToEffectiveResolution bool
}

// NeedsPixelWork 报告决策是否需要调用 cchp-vips 做像素解码与重编码。
func (d Decision) NeedsPixelWork() bool {
	return !d.KeepOriginal && !d.NeedFetchURL && !d.FixMediaTypeOnly && !d.InlineOnly
}

// HasAction 报告决策动作列表中是否包含指定动作。
func (d Decision) HasAction(a Action) bool {
	return slices.Contains(d.Actions, a)
}

// Decide 按设计文档 §5.2 的固定顺序计算单张图片的处理动作。
func Decide(in DecideInput, cond Condition) Decision {
	actual := normalizeMIME(in.ActualFormat)
	declared := normalizeMIME(in.DeclaredMediaType)
	src := in.Source
	if src == "" {
		src = catgen.ImageInputSourceBase64
	}
	if !cond.Enabled {
		return keepDecision(actual, in.Width, in.Height, "")
	}

	// 1. 来源。
	switch src {
	case catgen.ImageInputSourceFile:
		return keepDecision(actual, in.Width, in.Height, "")
	case catgen.ImageInputSourceURL:
		if !in.URLFetched {
			if !cond.URLEnabled {
				return keepDecision(actual, in.Width, in.Height, SkipReasonURLDisabled)
			}
			return Decision{
				NeedFetchURL: true,
				Required:     !cond.AcceptsSource(catgen.ImageInputSourceURL),
				OutputFormat: actual,
				OutputWidth:  in.Width,
				OutputHeight: in.Height,
			}
		}
	}

	coordSensitive := in.IsCoordinateSensitive()
	needInline := src == catgen.ImageInputSourceURL && in.URLFetched && !cond.AcceptsSource(catgen.ImageInputSourceURL)

	var (
		actions                  []Action
		required                 = needInline
		pixelRequired            bool
		requiredBlockedBySetting bool
		skipCoordSensitive       bool

		needTranscode     bool
		needFixMediaType  bool
		needCompress      bool
		frameCount        int
		frameCols         int
		frameRows         int
		padAnchor         PadAnchor
		shrunkToEffective bool
		pixelWork         bool
	)
	addAction := func(a Action) {
		if !slices.Contains(actions, a) {
			actions = append(actions, a)
		}
	}
	if needInline {
		addAction(ActionInlineURL)
	}

	// 2. 格式。
	if actual != "" && !cond.AcceptsFormat(actual) {
		if !cond.Transcode.Enabled {
			requiredBlockedBySetting = true
		} else {
			needTranscode = true
			required = true
			pixelRequired = true
			pixelWork = true
			addAction(ActionTranscode)
		}
	} else if actual != "" && declared != "" && declared != actual {
		if !cond.Transcode.Enabled {
			requiredBlockedBySetting = true
		} else {
			needFixMediaType = true
			required = true
		}
	}

	// 3. 动图（页数 > 1）。图片接口不转帧图（§12）。
	isAnimated := in.Pages > 1 && !in.ImageAPI
	if isAnimated && cond.Animated == catgen.ImageInputAnimatedReject {
		if !cond.Transcode.Enabled {
			requiredBlockedBySetting = true
		} else {
			frameCount = effectiveFrameCount(in.Pages, cond.Transcode.AnimatedFrames)
			frameCols, frameRows = GridLayout(frameCount)
			required = true
			pixelRequired = true
			pixelWork = true
			addAction(ActionFrameGrid)
		}
	}

	// 工作尺寸评估：先按当前帧网格（静态图为 1×1）评估第 5、6 条（长宽比与尺寸）。
	evalGeometry := func(baseW, baseH int) (resW, resH, outW, outH int, anchor PadAnchor, geoRequired, geoPixel, geoBlocked, geoCoordSkip, geoEffShrink bool, geoActions []Action) {
		if baseW <= 0 || baseH <= 0 {
			return baseW, baseH, baseW, baseH, PadAnchorNone, false, false, false, false, false, nil
		}
		contentW, contentH := baseW, baseH
		canvasW, canvasH := baseW, baseH
		padded := false

		// 5. 长宽比。图片接口不补白（§12）。
		if !in.ImageAPI && cond.MaxAspectRatio >= 1 {
			if pw, ph, changed := padToMaxAspectRatio(canvasW, canvasH, cond.MaxAspectRatio); changed {
				if !cond.AspectPad.Enabled {
					geoBlocked = true
				} else {
					canvasW, canvasH = pw, ph
					padded = true
					geoRequired = true
					geoPixel = true
					geoActions = append(geoActions, ActionAspectPad)
				}
			}
		}

		// 6a. 超过硬性尺寸或像素上限（含 manyImages）。
		maxW, maxH := cond.EffectiveMaxDims(in.TotalImages)
		maxPx := cond.MaxPixels
		if exceedsHardDims(canvasW, canvasH, maxW, maxH, maxPx) {
			if coordSensitive {
				// 坐标敏感图片不缩放，保持原尺寸，跳过原因记为 coordinate_sensitive。
				geoCoordSkip = true
			} else if !cond.Resize.Enabled {
				geoBlocked = true
			} else {
				newCanvasW, newCanvasH, newContentW, newContentH := scaleCanvasAndContent(canvasW, canvasH, contentW, contentH, maxW, maxH, maxPx, cond.MaxAspectRatio, padded)
				canvasW, canvasH = newCanvasW, newCanvasH
				contentW, contentH = newContentW, newContentH
				geoRequired = true
				geoPixel = true
				geoActions = append(geoActions, ActionResize)
			}
		}

		// 6b. 小于最小尺寸：补白，必需处理。图片接口不补白（§12）。
		if !in.ImageAPI && belowMinDims(canvasW, canvasH, cond.MinWidth, cond.MinHeight, cond.MinPixels) {
			if !cond.Resize.Enabled {
				geoBlocked = true
			} else {
				pw, ph := padToMinDims(canvasW, canvasH, cond.MinWidth, cond.MinHeight, cond.MinPixels, maxW, maxH)
				canvasW, canvasH = pw, ph
				padded = true
				geoRequired = true
				geoPixel = true
				geoActions = append(geoActions, ActionMinSizePad)
				// 只补一边到最小尺寸会拉大长宽比（例如 10×100 在长宽比上限 3、最小高度 200 时补成 34×200），
				// 再按第 5 条把短边补白到长宽比上限以内；补白只增大尺寸，不会跌破刚满足的最小尺寸。
				if cond.MaxAspectRatio >= 1 {
					if aw, ah, changed := padToMaxAspectRatio(canvasW, canvasH, cond.MaxAspectRatio); changed {
						if !cond.AspectPad.Enabled {
							geoBlocked = true
						} else {
							canvasW, canvasH = aw, ah
							if !slices.Contains(geoActions, ActionAspectPad) {
								geoActions = append(geoActions, ActionAspectPad)
							}
						}
					}
				}
			}
		}

		// 6c. 可选缩小：超过有效分辨率，或超过 compress.max_long_edge（> 0 时）。
		// 坐标敏感图片永不缩放；受 compress.enabled 控制。
		if !coordSensitive && cond.Compress.Enabled {
			optEdge := minPositive(cond.EffectiveMaxLongEdge, cond.Compress.MaxLongEdge)
			optPx := cond.EffectiveMaxPixels

			exceedsEff := (cond.EffectiveMaxLongEdge > 0 && int64(max(canvasW, canvasH)) > cond.EffectiveMaxLongEdge) ||
				(cond.EffectiveMaxPixels > 0 && int64(canvasW)*int64(canvasH) > cond.EffectiveMaxPixels)
			exceedsOptEdge := optEdge > 0 && int64(max(canvasW, canvasH)) > optEdge
			exceedsOptPx := optPx > 0 && int64(canvasW)*int64(canvasH) > optPx

			if exceedsOptEdge || exceedsOptPx {
				newCanvasW, newCanvasH, newContentW, newContentH := scaleCanvasAndContent(canvasW, canvasH, contentW, contentH, optEdge, optEdge, optPx, cond.MaxAspectRatio, padded)
				// 确保可选缩小不会跌破端点的最小尺寸硬限制。
				if !belowMinDims(newCanvasW, newCanvasH, cond.MinWidth, cond.MinHeight, cond.MinPixels) &&
					(newCanvasW < canvasW || newCanvasH < canvasH) {
					canvasW, canvasH = newCanvasW, newCanvasH
					contentW, contentH = newContentW, newContentH
					geoPixel = true
					geoEffShrink = exceedsEff
					if !slices.Contains(geoActions, ActionResize) {
						geoActions = append(geoActions, ActionResize)
					}
				}
			}
		}

		if padded {
			if coordSensitive {
				anchor = PadAnchorTopLeft
			} else {
				anchor = PadAnchorCenter
			}
		}
		return contentW, contentH, canvasW, canvasH, anchor, geoRequired, geoPixel, geoBlocked, geoCoordSkip, geoEffShrink, geoActions
	}

	gridW, gridH := in.Width, in.Height
	if frameCount > 0 {
		gridW *= frameCols
		gridH *= frameRows
	}
	resW, resH, outW, outH, geoAnchor, geoReq, geoPix, geoBlk, geoCoord, geoEff, geoActs := evalGeometry(gridW, gridH)
	if geoReq {
		required = true
		pixelRequired = true
	}
	if geoPix {
		pixelWork = true
	}
	if geoBlk {
		requiredBlockedBySetting = true
	}
	skipCoordSensitive = geoCoord
	shrunkToEffective = geoEff
	padAnchor = geoAnchor

	// 7. 体积。
	exceedsMaxBytes := cond.ExceedsMaxImageBytes(in.DecodedBytes, in.Base64Bytes)
	exceedsBudgetOverride := in.ByteTargetOverride > 0 && in.DecodedBytes > in.ByteTargetOverride
	if exceedsMaxBytes || exceedsBudgetOverride {
		if !cond.Compress.Enabled {
			requiredBlockedBySetting = true
		} else {
			required = true
			pixelRequired = true
			pixelWork = true
			needCompress = true
		}
	} else if cond.Compress.Enabled && in.DecodedBytes > cond.Compress.ThresholdBytes {
		pixelWork = true
		needCompress = true
	}

	// 第 3 条补充：animated 为 first_frame / accept（或未声明）时，
	// 仅在图片因其他原因触发像素处理时才转为帧图，并对展开后的帧图重新校核长宽比与尺寸。
	// 若帧图网格扩展了尺寸，以第 2 遍的几何动作与跳过/有效分辨率标记替换第 1 遍结果（保留第 1 遍已触发的必需性）。
	if isAnimated && frameCount == 0 && pixelWork && !requiredBlockedBySetting && cond.Transcode.Enabled {
		frameCount = effectiveFrameCount(in.Pages, cond.Transcode.AnimatedFrames)
		frameCols, frameRows = GridLayout(frameCount)
		addAction(ActionFrameGrid)
		if frameCols > 1 || frameRows > 1 {
			resW, resH, outW, outH, geoAnchor, geoReq, _, geoBlk, geoCoord, geoEff, geoActs = evalGeometry(in.Width*frameCols, in.Height*frameRows)
			if geoReq {
				required = true
				pixelRequired = true
			}
			if geoBlk {
				requiredBlockedBySetting = true
			}
			skipCoordSensitive = geoCoord
			shrunkToEffective = geoEff
			padAnchor = geoAnchor
		}
	}

	// 按固定顺序合并最终几何动作与体积压缩动作，避免第 1 遍过期的几何动作残留在 Actions 中。
	for _, a := range geoActs {
		addAction(a)
	}
	if needCompress {
		addAction(ActionCompress)
	}

	// 开关关闭导致必需处理无法完成：保持原样，跳过原因记为 disabled_by_setting（§5.2 末段）。
	if requiredBlockedBySetting {
		return keepDecision(actual, in.Width, in.Height, SkipReasonDisabledBySetting)
	}
	// 端点或覆盖的限制互相矛盾(例如最小像素数在最大宽高内放不下、长宽比上限与宽高上限冲突)时，几何处理的结果
	// 仍违反硬性限制：不发出必然被拒绝的图片，保持原样，跳过原因记为 cannot_fit。坐标敏感图片本来就不改尺寸。
	if pixelWork && !skipCoordSensitive && geometryViolatesHardLimits(outW, outH, in.TotalImages, cond, in.ImageAPI) {
		return keepDecision(actual, in.Width, in.Height, SkipReasonCannotFit)
	}

	skipReason := SkipReason("")
	if skipCoordSensitive {
		skipReason = SkipReasonCoordinateSensitive
	}

	// 无需像素重编码的分支：先判内联下载图（内联写回已包含实际媒体类型 OutputFormat），
	// 再判仅修正媒体类型，最后保持原样。
	if !pixelWork {
		if needInline {
			return Decision{
				InlineOnly:   true,
				Required:     true,
				Actions:      actions,
				SkipReason:   skipReason,
				ResizeWidth:  in.Width,
				ResizeHeight: in.Height,
				OutputWidth:  in.Width,
				OutputHeight: in.Height,
				OutputFormat: actual,
			}
		}
		if needFixMediaType {
			addAction(ActionFixMediaType)
			return Decision{
				FixMediaTypeOnly: true,
				Required:         true,
				Actions:          actions,
				SkipReason:       skipReason,
				ResizeWidth:      in.Width,
				ResizeHeight:     in.Height,
				OutputWidth:      in.Width,
				OutputHeight:     in.Height,
				OutputFormat:     actual,
			}
		}
		return keepDecision(actual, in.Width, in.Height, skipReason)
	}

	// 8. 输出格式。
	keepAlpha := in.HasAlpha && !cond.Transcode.FlattenAlpha
	outputFormat := chooseOutputFormat(actual, keepAlpha, cond)
	if outputFormat == "" {
		// 端点不接受 libvips 支持写出的任何格式（jpeg/webp/png），保持原样。
		return keepDecision(actual, in.Width, in.Height, SkipReasonUndecodable)
	}

	// 4. 透明：输出格式不支持透明，或 transcode.flatten_alpha 为真时铺白。透明本身不触发处理。
	flattenAlpha := in.HasAlpha && (!formatSupportsAlpha(outputFormat) || cond.Transcode.FlattenAlpha)
	if flattenAlpha {
		addAction(ActionFlattenAlpha)
	}
	// 若此前仅标记了媒体类型不符且后来触发了像素重编码，不需要单独的 fix_media_type，
	// 除非输出格式与原声明不同且未做转码；此处编码结果本身会一并更新媒体类型。
	_ = needTranscode

	// 9. 字节目标与最小节省比例。
	quality := cond.Compress.Quality
	if quality <= 0 {
		quality = DefaultCompressQuality
	}
	var targetBytes int64
	endpointTarget := cond.MaxImageDecodedBytes()
	switch {
	case in.ByteTargetOverride > 0:
		targetBytes = in.ByteTargetOverride
		if endpointTarget > 0 && endpointTarget < targetBytes {
			targetBytes = endpointTarget
		}
	case pixelRequired:
		targetBytes = endpointTarget
	default:
		// 可选像素处理没有字节目标，以 compress.quality 编码。
		targetBytes = 0
	}

	enforceMinSaving := !pixelRequired && !shrunkToEffective
	minSavingPct := 0
	if enforceMinSaving {
		minSavingPct = cond.Compress.MinSavingPercent
	}

	return Decision{
		Required:                    required,
		Actions:                     actions,
		SkipReason:                  skipReason,
		FrameCount:                  frameCount,
		FrameCols:                   frameCols,
		FrameRows:                   frameRows,
		ResizeWidth:                 resW,
		ResizeHeight:                resH,
		OutputWidth:                 outW,
		OutputHeight:                outH,
		PadAnchor:                   padAnchor,
		FlattenAlpha:                flattenAlpha,
		OutputFormat:                outputFormat,
		Quality:                     quality,
		TargetBytes:                 targetBytes,
		EnforceMinSaving:            enforceMinSaving,
		MinSavingPercent:            minSavingPct,
		FallbackFixMediaType:        enforceMinSaving && needFixMediaType && !needInline,
		FallbackInlineOnly:          enforceMinSaving && needInline,
		ShrunkToEffectiveResolution: shrunkToEffective,
	}
}

func keepDecision(format string, w, h int, skip SkipReason) Decision {
	return Decision{
		KeepOriginal: true,
		Actions:      []Action{ActionKeep},
		SkipReason:   skip,
		ResizeWidth:  w,
		ResizeHeight: h,
		OutputWidth:  w,
		OutputHeight: h,
		OutputFormat: format,
	}
}

// chooseOutputFormat 按 §5.2 第 8 条选择输出 MIME 类型：
//   - 原图是 jpeg 且端点接受：image/jpeg；
//   - 保留透明：按 webp、png 顺序取第一个端点接受的格式；
//   - 其他：按 jpeg、webp、png 顺序取第一个端点接受的格式。
func chooseOutputFormat(actual string, keepAlpha bool, cond Condition) string {
	if actual == "image/jpeg" && cond.AcceptsFormat("image/jpeg") {
		return "image/jpeg"
	}
	if keepAlpha {
		for _, candidate := range []string{"image/webp", "image/png"} {
			if cond.AcceptsFormat(candidate) {
				return candidate
			}
		}
	}
	for _, candidate := range []string{"image/jpeg", "image/webp", "image/png"} {
		if cond.AcceptsFormat(candidate) {
			return candidate
		}
	}
	return ""
}

func formatSupportsAlpha(mime string) bool {
	switch normalizeMIME(mime) {
	case "image/png", "image/webp", "image/gif":
		return true
	default:
		return false
	}
}

func effectiveFrameCount(pages, configured int) int {
	if pages <= 1 {
		return 1
	}
	if configured <= 0 {
		configured = DefaultAnimatedFrames
	}
	return min(pages, configured)
}

// FrameIndices 按 §7.5 第 3 步计算动图抽帧索引：
// n = min(maxFrames, pages)；n == 1 时取 [0]；n > 1 时第 k 帧取 round(k*(pages-1)/(n-1))。
func FrameIndices(pages, maxFrames int) []int {
	if pages <= 0 {
		return nil
	}
	n := effectiveFrameCount(pages, maxFrames)
	if n == 1 {
		return []int{0}
	}
	out := make([]int, n)
	for k := range n {
		out[k] = int(math.Round(float64(k*(pages-1)) / float64(n-1)))
	}
	return out
}

// GridLayout 返回排布 count 个单元格的网格列数与行数：cols = ceil(sqrt(count))，rows = ceil(count/cols)。
func GridLayout(count int) (cols, rows int) {
	if count <= 0 {
		return 0, 0
	}
	cols = int(math.Ceil(math.Sqrt(float64(count))))
	rows = (count + cols - 1) / cols
	return cols, rows
}

// MeetsMinSaving 报告压缩后字节数是否满足至少比原图小 minSavingPercent% 的要求（§5.2 第 9 条）。
func MeetsMinSaving(origBytes, newBytes int64, minSavingPercent int) bool {
	if origBytes <= 0 {
		return false
	}
	if newBytes > origBytes {
		return false
	}
	if minSavingPercent <= 0 {
		return newBytes <= origBytes
	}
	return (origBytes-newBytes)*100 >= origBytes*int64(minSavingPercent)
}

func padToMaxAspectRatio(w, h int, maxRatio float64) (newW, newH int, changed bool) {
	if w <= 0 || h <= 0 || maxRatio < 1 {
		return w, h, false
	}
	if w >= h {
		if float64(w)/float64(h) <= maxRatio {
			return w, h, false
		}
		nh := max(h, int(math.Ceil(float64(w)/maxRatio)))
		for float64(w)/float64(nh) > maxRatio {
			nh++
		}
		return w, nh, true
	}
	if float64(h)/float64(w) <= maxRatio {
		return w, h, false
	}
	nw := max(w, int(math.Ceil(float64(h)/maxRatio)))
	for float64(h)/float64(nw) > maxRatio {
		nw++
	}
	return nw, h, true
}

func exceedsHardDims(w, h int, maxW, maxH, maxPx int64) bool {
	if maxW > 0 && int64(w) > maxW {
		return true
	}
	if maxH > 0 && int64(h) > maxH {
		return true
	}
	if maxPx > 0 && int64(w)*int64(h) > maxPx {
		return true
	}
	return false
}

func belowMinDims(w, h int, minW, minH, minPx int64) bool {
	if minW > 0 && int64(w) < minW {
		return true
	}
	if minH > 0 && int64(h) < minH {
		return true
	}
	if minPx > 0 && int64(w)*int64(h) < minPx {
		return true
	}
	return false
}

// geometryViolatesHardLimits 报告 w×h 是否违反硬性尺寸、像素与长宽比限制。图片接口不补白(§12),不检查下限。
func geometryViolatesHardLimits(w, h, totalImages int, cond Condition, imageAPI bool) bool {
	maxW, maxH := cond.EffectiveMaxDims(totalImages)
	if exceedsHardDims(w, h, maxW, maxH, cond.MaxPixels) {
		return true
	}
	if !imageAPI && belowMinDims(w, h, cond.MinWidth, cond.MinHeight, cond.MinPixels) {
		return true
	}
	return !imageAPI && cond.MaxAspectRatio >= 1 && float64(max(w, h)) > cond.MaxAspectRatio*float64(min(w, h))
}

// padToMinDims 把画布补到最小宽高，再补到最小像素数。补像素时先补短边(长宽比只会变小)，短边追上长边后两边
// 一起补成接近正方形；每一边都不超过 maxW、maxH(0 表示不限)。按比例同时放大两边会保持原来的极端长宽比，
// 例如 3×2 补到 158×4 后再按比例放大会超出最大宽度。上限放不下时返回的尺寸达不到最小像素数，由调用方按
// cannot_fit 处理。
func padToMinDims(w, h int, minW, minH, minPx, maxW, maxH int64) (int, int) {
	pw := max(w, int(minW))
	ph := max(h, int(minH))
	if minPx <= 0 || int64(pw)*int64(ph) >= minPx {
		return pw, ph
	}
	capW, capH := math.MaxInt32, math.MaxInt32
	if maxW > 0 {
		capW = max(pw, int(maxW))
	}
	if maxH > 0 {
		capH = max(ph, int(maxH))
	}
	ceilDiv := func(a int64, b int) int { return int((a + int64(b) - 1) / int64(b)) }
	// 1. 只补短边，最多补到与长边相等。
	if pw <= ph {
		pw = min(max(pw, min(ceilDiv(minPx, ph), ph)), capW)
	} else {
		ph = min(max(ph, min(ceilDiv(minPx, pw), pw)), capH)
	}
	if int64(pw)*int64(ph) >= minPx {
		return pw, ph
	}
	// 2. 两边一起补到 ⌈√minPx⌉ 的正方形；一边到了上限时只补另一边。
	side := int(math.Ceil(math.Sqrt(float64(minPx))))
	pw = min(max(pw, side), capW)
	ph = min(max(ph, side), capH)
	if int64(pw)*int64(ph) < minPx {
		if pw >= capW {
			ph = min(max(ph, ceilDiv(minPx, pw)), capH)
		} else {
			pw = min(max(pw, ceilDiv(minPx, ph)), capW)
		}
	}
	return pw, ph
}

// scaleCanvasAndContent 等比缩小画布与内容尺寸，严格满足 maxW、maxH、maxPx 上限。
// 先尝试四舍五入（避免浮点误差丢 1 像素，例如 2880×1800 缩到 1568×980），若越界则向下取整并微调。
func scaleCanvasAndContent(canvasW, canvasH, contentW, contentH int, maxW, maxH, maxPx int64, maxAspect float64, padded bool) (outW, outH, resW, resH int) {
	scale := 1.0
	if maxW > 0 && int64(canvasW) > maxW {
		scale = min(scale, float64(maxW)/float64(canvasW))
	}
	if maxH > 0 && int64(canvasH) > maxH {
		scale = min(scale, float64(maxH)/float64(canvasH))
	}
	if maxPx > 0 && int64(canvasW)*int64(canvasH) > maxPx {
		scale = min(scale, math.Sqrt(float64(maxPx)/float64(int64(canvasW)*int64(canvasH))))
	}
	if scale >= 1.0 {
		return canvasW, canvasH, contentW, contentH
	}

	outW = max(1, int(math.Round(float64(canvasW)*scale)))
	outH = max(1, int(math.Round(float64(canvasH)*scale)))
	if maxW > 0 && int64(outW) > maxW {
		outW = int(maxW)
	}
	if maxH > 0 && int64(outH) > maxH {
		outH = int(maxH)
	}
	if maxPx > 0 && int64(outW)*int64(outH) > maxPx {
		outW = max(1, int(math.Floor(float64(canvasW)*scale+1e-9)))
		outH = max(1, int(math.Floor(float64(canvasH)*scale+1e-9)))
		if maxW > 0 && int64(outW) > maxW {
			outW = int(maxW)
		}
		if maxH > 0 && int64(outH) > maxH {
			outH = int(maxH)
		}
		for int64(outW)*int64(outH) > maxPx && (outW > 1 || outH > 1) {
			if outW >= outH && outW > 1 {
				outW--
			} else if outH > 1 {
				outH--
			}
		}
	}
	if !padded {
		return outW, outH, outW, outH
	}

	// 补白后的画布若因取整略微超出 maxAspectRatio，向短边补 1 像素（不超过上限）保持合规。
	if maxAspect >= 1 {
		if outW >= outH && float64(outW)/float64(outH) > maxAspect {
			if maxH == 0 || int64(outH+1) <= maxH {
				if maxPx == 0 || int64(outW)*int64(outH+1) <= maxPx {
					outH++
				}
			}
		} else if outH > outW && float64(outH)/float64(outW) > maxAspect {
			if maxW == 0 || int64(outW+1) <= maxW {
				if maxPx == 0 || int64(outW+1)*int64(outH) <= maxPx {
					outW++
				}
			}
		}
	}

	resW = min(outW, max(1, int(math.Round(float64(contentW)*scale))))
	resH = min(outH, max(1, int(math.Round(float64(contentH)*scale))))
	return outW, outH, resW, resH
}

func minPositive(a, b int64) int64 {
	switch {
	case a <= 0:
		return b
	case b <= 0:
		return a
	default:
		return min(a, b)
	}
}
