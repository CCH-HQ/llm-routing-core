// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imageinput

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

// 默认配置值与边界常量，与设计文档 §3.1 逐项一致。
const (
	DefaultCompressThresholdBytes   int64 = 102400   // 100 KB
	DefaultCompressQuality          int   = 85       // 40–100
	DefaultCompressMinSavingPercent int   = 10       // 0–90
	DefaultCompressMaxLongEdge      int64 = 0        // 0 表示按端点有效分辨率缩小
	DefaultAnimatedFrames           int   = 4        // 1–16
	DefaultMaxImagesPerMerge        int   = 4        // 2–16
	DefaultURLMaxBytes              int64 = 20971520 // 20 MiB
	DefaultURLTimeoutMs             int   = 10000    // 10 s
	DefaultWaitOptionalMs           int   = 3000     // 3 s
	DefaultWaitRequiredMs           int   = 30000    // 30 s
)

// CompressSettings 对应 routing.image_preprocess.compress.* 配置键（§3.1）。
type CompressSettings struct {
	Enabled          bool  `json:"enabled"`
	ThresholdBytes   int64 `json:"threshold_bytes"`
	Quality          int   `json:"quality"`
	MinSavingPercent int   `json:"min_saving_percent"`
	MaxLongEdge      int64 `json:"max_long_edge"`
}

// TranscodeSettings 对应 routing.image_preprocess.transcode.* 配置键（§3.1）。
type TranscodeSettings struct {
	Enabled        bool `json:"enabled"`
	FlattenAlpha   bool `json:"flatten_alpha"`
	AnimatedFrames int  `json:"animated_frames"`
}

// ResizeSettings 对应 routing.image_preprocess.resize.* 配置键（§3.1）。
type ResizeSettings struct {
	Enabled bool `json:"enabled"`
}

// AspectPadSettings 对应 routing.image_preprocess.aspect_pad.* 配置键（§3.1）。
type AspectPadSettings struct {
	Enabled bool `json:"enabled"`
}

// MergeSettings 对应 routing.image_preprocess.merge.* 配置键（§3.1）。
type MergeSettings struct {
	Enabled           bool `json:"enabled"`
	MaxImagesPerMerge int  `json:"max_images_per_merge"`
}

// URLSettings 对应 routing.image_preprocess.url.* 配置键（§3.1）。
// MaxBytes 与 TimeoutMs 属于下载保护参数，不影响图片处理结果摘要。
type URLSettings struct {
	Enabled   bool  `json:"enabled"`
	MaxBytes  int64 `json:"max_bytes,omitempty"`
	TimeoutMs int   `json:"timeout_ms,omitempty"`
}

// WaitSettings 对应 routing.image_preprocess.wait.* 配置键（§3.1）。
// 等待上限属于运行时调度参数，不影响图片处理结果摘要。
type WaitSettings struct {
	OptionalMs int `json:"optional_ms,omitempty"`
	RequiredMs int `json:"required_ms,omitempty"`
}

// Settings 是一次尝试生效的 routing.image_preprocess.* 配置（不含只用于进程的 cache/engine 全局键）。
type Settings struct {
	Enabled   bool              `json:"enabled"`
	Compress  CompressSettings  `json:"compress"`
	Transcode TranscodeSettings `json:"transcode"`
	Resize    ResizeSettings    `json:"resize"`
	AspectPad AspectPadSettings `json:"aspect_pad"`
	Merge     MergeSettings     `json:"merge"`
	URL       URLSettings       `json:"url"`
	Wait      WaitSettings      `json:"wait"`
}

// DefaultSettings 返回设计文档 §3.1 规定的全部默认值。
func DefaultSettings() Settings {
	return Settings{
		Enabled: true,
		Compress: CompressSettings{
			Enabled:          true,
			ThresholdBytes:   DefaultCompressThresholdBytes,
			Quality:          DefaultCompressQuality,
			MinSavingPercent: DefaultCompressMinSavingPercent,
			MaxLongEdge:      DefaultCompressMaxLongEdge,
		},
		Transcode: TranscodeSettings{
			Enabled:        true,
			FlattenAlpha:   true,
			AnimatedFrames: DefaultAnimatedFrames,
		},
		Resize: ResizeSettings{
			Enabled: true,
		},
		AspectPad: AspectPadSettings{
			Enabled: true,
		},
		Merge: MergeSettings{
			Enabled:           true,
			MaxImagesPerMerge: DefaultMaxImagesPerMerge,
		},
		URL: URLSettings{
			Enabled:   false,
			MaxBytes:  DefaultURLMaxBytes,
			TimeoutMs: DefaultURLTimeoutMs,
		},
		Wait: WaitSettings{
			OptionalMs: DefaultWaitOptionalMs,
			RequiredMs: DefaultWaitRequiredMs,
		},
	}
}

// ManyImagesOverride 对应 x-cchp-imageInput.manyImages 的 JSON 覆盖结构。
type ManyImagesOverride struct {
	Above     int64 `json:"above"`
	MaxWidth  int64 `json:"maxWidth,omitempty"`
	MaxHeight int64 `json:"maxHeight,omitempty"`
}

// MaxImagesRuleOverride 对应 x-cchp-imageInput.maxImagesRules 的 JSON 覆盖条目。
type MaxImagesRuleOverride struct {
	WhenMaxInputTokensAtMost int64 `json:"whenMaxInputTokensAtMost"`
	MaxImages                int64 `json:"maxImages"`
}

// EffectiveRuleOverride 对应 x-cchp-imageInput.effectiveRules 的 JSON 覆盖条目。
type EffectiveRuleOverride struct {
	Models               []string `json:"models"`
	EffectiveMaxLongEdge int64    `json:"effectiveMaxLongEdge,omitempty"`
	EffectiveMaxPixels   int64    `json:"effectiveMaxPixels,omitempty"`
}

// LimitOverrides 对应配置键 routing.image_preprocess.limit_overrides（§2.4）。
// 字段名与 spec/schema/common.schema.json#/$defs/imageInput 完全一致。
// 标量字段非 nil 时覆盖目录值；formats、sources、effectiveRules、maxImagesRules 非 nil 时整体替换。
type LimitOverrides struct {
	Formats              []string                       `json:"formats,omitempty"`
	Animated             *catgen.ImageInputAnimated     `json:"animated,omitempty"`
	Sources              []catgen.ImageInputSource      `json:"sources,omitempty"`
	MaxImageBytes        *int64                         `json:"maxImageBytes,omitempty"`
	ImageBytesMeasure    *catgen.ImageInputBytesMeasure `json:"imageBytesMeasure,omitempty"`
	MaxRequestBytes      *int64                         `json:"maxRequestBytes,omitempty"`
	MaxImages            *int64                         `json:"maxImages,omitempty"`
	MaxImagesRules       []MaxImagesRuleOverride        `json:"maxImagesRules,omitempty"`
	MaxWidth             *int64                         `json:"maxWidth,omitempty"`
	MaxHeight            *int64                         `json:"maxHeight,omitempty"`
	MaxPixels            *int64                         `json:"maxPixels,omitempty"`
	MinWidth             *int64                         `json:"minWidth,omitempty"`
	MinHeight            *int64                         `json:"minHeight,omitempty"`
	MinPixels            *int64                         `json:"minPixels,omitempty"`
	MaxAspectRatio       *float64                       `json:"maxAspectRatio,omitempty"`
	ManyImages           *ManyImagesOverride            `json:"manyImages,omitempty"`
	EffectiveMaxLongEdge *int64                         `json:"effectiveMaxLongEdge,omitempty"`
	EffectiveMaxPixels   *int64                         `json:"effectiveMaxPixels,omitempty"`
	EffectiveRules       []EffectiveRuleOverride        `json:"effectiveRules,omitempty"`
}

// OverridesFromLimits 把配置层解析并校验过的 routing.image_preprocess.limit_overrides
// (internal/platform/config.ParseImageInputLimitOverrides 的结果，唯一的解析与校验入口)
// 转换为 LimitOverrides。配置层要求标量为正、枚举非空，零值表示未覆盖；没有覆盖任何字段时返回 nil。
func OverridesFromLimits(in *catgen.ImageInputLimits) *LimitOverrides {
	if in == nil {
		return nil
	}
	ov := &LimitOverrides{}
	hasAny := false
	setInt := func(dst **int64, v int64) {
		if v > 0 {
			*dst = &v
			hasAny = true
		}
	}
	if len(in.Formats) > 0 {
		ov.Formats = slices.Clone(in.Formats)
		hasAny = true
	}
	if in.Animated != "" {
		v := in.Animated
		ov.Animated = &v
		hasAny = true
	}
	if len(in.Sources) > 0 {
		ov.Sources = slices.Clone(in.Sources)
		hasAny = true
	}
	setInt(&ov.MaxImageBytes, in.MaxImageBytes)
	if in.ImageBytesMeasure != "" {
		v := in.ImageBytesMeasure
		ov.ImageBytesMeasure = &v
		hasAny = true
	}
	setInt(&ov.MaxRequestBytes, in.MaxRequestBytes)
	setInt(&ov.MaxImages, in.MaxImages)
	if len(in.MaxImagesRules) > 0 {
		ov.MaxImagesRules = make([]MaxImagesRuleOverride, len(in.MaxImagesRules))
		for i, r := range in.MaxImagesRules {
			ov.MaxImagesRules[i] = MaxImagesRuleOverride{
				WhenMaxInputTokensAtMost: r.WhenMaxInputTokensAtMost,
				MaxImages:                r.MaxImages,
			}
		}
		hasAny = true
	}
	setInt(&ov.MaxWidth, in.MaxWidth)
	setInt(&ov.MaxHeight, in.MaxHeight)
	setInt(&ov.MaxPixels, in.MaxPixels)
	setInt(&ov.MinWidth, in.MinWidth)
	setInt(&ov.MinHeight, in.MinHeight)
	setInt(&ov.MinPixels, in.MinPixels)
	if in.MaxAspectRatio > 0 {
		v := in.MaxAspectRatio
		ov.MaxAspectRatio = &v
		hasAny = true
	}
	if in.ManyImages != nil {
		ov.ManyImages = &ManyImagesOverride{
			Above:     in.ManyImages.Above,
			MaxWidth:  in.ManyImages.MaxWidth,
			MaxHeight: in.ManyImages.MaxHeight,
		}
		hasAny = true
	}
	setInt(&ov.EffectiveMaxLongEdge, in.EffectiveMaxLongEdge)
	setInt(&ov.EffectiveMaxPixels, in.EffectiveMaxPixels)
	if len(in.EffectiveRules) > 0 {
		ov.EffectiveRules = make([]EffectiveRuleOverride, len(in.EffectiveRules))
		for i, r := range in.EffectiveRules {
			ov.EffectiveRules[i] = EffectiveRuleOverride{
				Models:               slices.Clone(r.Models),
				EffectiveMaxLongEdge: r.EffectiveMaxLongEdge,
				EffectiveMaxPixels:   r.EffectiveMaxPixels,
			}
		}
		hasAny = true
	}
	if !hasAny {
		return nil
	}
	return ov
}

// MergeLimits 把端点目录的 ImageInputLimits 与作用域上的 LimitOverrides 合并（§2.4）。
// 标量字段取覆盖值；formats、sources、effectiveRules、maxImagesRules 用覆盖值整体替换；
// 返回全新的 *catgen.ImageInputLimits，不修改入参。
func MergeLimits(base *catgen.ImageInputLimits, ov *LimitOverrides) *catgen.ImageInputLimits {
	out := cloneCatalogLimits(base)
	if ov == nil {
		return out
	}
	if len(ov.Formats) > 0 {
		out.Formats = slices.Clone(ov.Formats)
	}
	if ov.Animated != nil {
		out.Animated = *ov.Animated
	}
	if len(ov.Sources) > 0 {
		out.Sources = slices.Clone(ov.Sources)
	}
	if ov.MaxImageBytes != nil {
		out.MaxImageBytes = *ov.MaxImageBytes
	}
	if ov.ImageBytesMeasure != nil {
		out.ImageBytesMeasure = *ov.ImageBytesMeasure
	}
	if ov.MaxRequestBytes != nil {
		out.MaxRequestBytes = *ov.MaxRequestBytes
	}
	if ov.MaxImages != nil {
		out.MaxImages = *ov.MaxImages
	}
	if len(ov.MaxImagesRules) > 0 {
		out.MaxImagesRules = make([]catgen.ImageInputMaxImagesRule, len(ov.MaxImagesRules))
		for i, r := range ov.MaxImagesRules {
			out.MaxImagesRules[i] = catgen.ImageInputMaxImagesRule{
				WhenMaxInputTokensAtMost: r.WhenMaxInputTokensAtMost,
				MaxImages:                r.MaxImages,
			}
		}
	}
	if ov.MaxWidth != nil {
		out.MaxWidth = *ov.MaxWidth
	}
	if ov.MaxHeight != nil {
		out.MaxHeight = *ov.MaxHeight
	}
	if ov.MaxPixels != nil {
		out.MaxPixels = *ov.MaxPixels
	}
	if ov.MinWidth != nil {
		out.MinWidth = *ov.MinWidth
	}
	if ov.MinHeight != nil {
		out.MinHeight = *ov.MinHeight
	}
	if ov.MinPixels != nil {
		out.MinPixels = *ov.MinPixels
	}
	if ov.MaxAspectRatio != nil {
		out.MaxAspectRatio = *ov.MaxAspectRatio
	}
	if ov.ManyImages != nil {
		out.ManyImages = &catgen.ImageInputManyImages{
			Above:     ov.ManyImages.Above,
			MaxWidth:  ov.ManyImages.MaxWidth,
			MaxHeight: ov.ManyImages.MaxHeight,
		}
	}
	if ov.EffectiveMaxLongEdge != nil {
		out.EffectiveMaxLongEdge = *ov.EffectiveMaxLongEdge
	}
	if ov.EffectiveMaxPixels != nil {
		out.EffectiveMaxPixels = *ov.EffectiveMaxPixels
	}
	if len(ov.EffectiveRules) > 0 {
		out.EffectiveRules = make([]catgen.ImageInputEffectiveRule, len(ov.EffectiveRules))
		for i, r := range ov.EffectiveRules {
			out.EffectiveRules[i] = catgen.ImageInputEffectiveRule{
				Models:               slices.Clone(r.Models),
				EffectiveMaxLongEdge: r.EffectiveMaxLongEdge,
				EffectiveMaxPixels:   r.EffectiveMaxPixels,
			}
		}
	}
	return out
}

func cloneCatalogLimits(base *catgen.ImageInputLimits) *catgen.ImageInputLimits {
	if base == nil {
		return &catgen.ImageInputLimits{}
	}
	out := *base
	out.Formats = slices.Clone(base.Formats)
	out.Sources = slices.Clone(base.Sources)
	out.MaxImagesRules = slices.Clone(base.MaxImagesRules)
	if base.ManyImages != nil {
		m := *base.ManyImages
		out.ManyImages = &m
	}
	if len(base.EffectiveRules) > 0 {
		out.EffectiveRules = make([]catgen.ImageInputEffectiveRule, len(base.EffectiveRules))
		for i, r := range base.EffectiveRules {
			out.EffectiveRules[i] = catgen.ImageInputEffectiveRule{
				Models:               slices.Clone(r.Models),
				EffectiveMaxLongEdge: r.EffectiveMaxLongEdge,
				EffectiveMaxPixels:   r.EffectiveMaxPixels,
			}
		}
	}
	return &out
}

// ModelInfo 携带用于选择 effectiveRules 与 maxImagesRules 的模型信息（§5.1）。
type ModelInfo struct {
	// Name 是出站模型名（用于匹配 effectiveRules 通配模式）。
	Name string
	// MaxInputTokens 是模型的最大输入 token 上下文窗口（用于匹配 maxImagesRules）；0 表示未知。
	MaxInputTokens int64
}

// MatchModelWildcard 按 * 通配符（大小写不敏感，不把 / 当分隔符）匹配模型名，
// 与任务 1 spec/supplements/endpoints/image_input_limits_test.go 的规则完全一致。
func MatchModelWildcard(pattern, model string) bool {
	p := strings.ToLower(pattern)
	v := strings.ToLower(model)
	pi, vi := 0, 0
	starIdx, matchIdx := -1, 0
	for vi < len(v) {
		switch {
		case pi < len(p) && p[pi] == v[vi]:
			pi++
			vi++
		case pi < len(p) && p[pi] == '*':
			starIdx = pi
			matchIdx = vi
			pi++
		case starIdx != -1:
			pi = starIdx + 1
			matchIdx++
			vi = matchIdx
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

// SelectEffectiveResolution 按模型名从 effectiveRules 中选出命中的有效分辨率，未命中时返回端点默认值。
func SelectEffectiveResolution(limits *catgen.ImageInputLimits, model string) (maxLongEdge, maxPixels int64) {
	if limits == nil {
		return 0, 0
	}
	maxLongEdge = limits.EffectiveMaxLongEdge
	maxPixels = limits.EffectiveMaxPixels
	if model == "" {
		return maxLongEdge, maxPixels
	}
	for _, rule := range limits.EffectiveRules {
		matched := false
		for _, pat := range rule.Models {
			if MatchModelWildcard(pat, model) {
				matched = true
				break
			}
		}
		if matched {
			if rule.EffectiveMaxLongEdge > 0 {
				maxLongEdge = rule.EffectiveMaxLongEdge
			}
			if rule.EffectiveMaxPixels > 0 {
				maxPixels = rule.EffectiveMaxPixels
			}
			break
		}
	}
	return maxLongEdge, maxPixels
}

// SelectMaxImages 按模型最大输入窗口从 maxImagesRules 中选出有效张数上限。
// 多条规则同时满足 maxInputTokens <= whenMaxInputTokensAtMost 时，选阈值最紧（最小）的一条；
// 若外层 limits.MaxImages 更严（例如通过 limit_overrides 把张数上限压低到 4），取两者较小值。
func SelectMaxImages(limits *catgen.ImageInputLimits, maxInputTokens int64) int64 {
	if limits == nil {
		return 0
	}
	result := limits.MaxImages
	if maxInputTokens <= 0 || len(limits.MaxImagesRules) == 0 {
		return result
	}
	var bestThreshold int64
	var bestLimit int64
	matched := false
	for _, rule := range limits.MaxImagesRules {
		if rule.WhenMaxInputTokensAtMost <= 0 || rule.MaxImages <= 0 {
			continue
		}
		if maxInputTokens <= rule.WhenMaxInputTokensAtMost {
			if !matched ||
				rule.WhenMaxInputTokensAtMost < bestThreshold ||
				(rule.WhenMaxInputTokensAtMost == bestThreshold && rule.MaxImages < bestLimit) {
				matched = true
				bestThreshold = rule.WhenMaxInputTokensAtMost
				bestLimit = rule.MaxImages
			}
		}
	}
	if !matched {
		return result
	}
	if result > 0 && result < bestLimit {
		return result
	}
	return bestLimit
}

// ManyImagesLimits 是已解析的 Condition 中携带的多图尺寸限制。
type ManyImagesLimits struct {
	Above     int64 `json:"above"`
	MaxWidth  int64 `json:"max_width,omitempty"`
	MaxHeight int64 `json:"max_height,omitempty"`
}

// Condition 是一次尝试合并目录值、作用域覆盖、生效设置并选定模型规则后的处理条件（§5.1）。
// Condition 序列化后直接作为处理条件传入 cchp-vips，也用于计算处理条件摘要。
type Condition struct {
	// 来自合并并解析后的端点限制。
	Formats              []string                      `json:"formats,omitempty"`
	Animated             catgen.ImageInputAnimated     `json:"animated,omitempty"`
	Sources              []catgen.ImageInputSource     `json:"sources,omitempty"`
	MaxImageBytes        int64                         `json:"max_image_bytes,omitempty"`
	ImageBytesMeasure    catgen.ImageInputBytesMeasure `json:"image_bytes_measure,omitempty"`
	MaxRequestBytes      int64                         `json:"max_request_bytes,omitempty"`
	MaxImages            int64                         `json:"max_images,omitempty"`
	MaxWidth             int64                         `json:"max_width,omitempty"`
	MaxHeight            int64                         `json:"max_height,omitempty"`
	MaxPixels            int64                         `json:"max_pixels,omitempty"`
	MinWidth             int64                         `json:"min_width,omitempty"`
	MinHeight            int64                         `json:"min_height,omitempty"`
	MinPixels            int64                         `json:"min_pixels,omitempty"`
	MaxAspectRatio       float64                       `json:"max_aspect_ratio,omitempty"`
	ManyImages           *ManyImagesLimits             `json:"many_images,omitempty"`
	EffectiveMaxLongEdge int64                         `json:"effective_max_long_edge,omitempty"`
	EffectiveMaxPixels   int64                         `json:"effective_max_pixels,omitempty"`

	// 来自生效设置的影响处理结果的开关与参数。
	Enabled    bool              `json:"enabled"`
	Compress   CompressSettings  `json:"compress"`
	Transcode  TranscodeSettings `json:"transcode"`
	Resize     ResizeSettings    `json:"resize"`
	AspectPad  AspectPadSettings `json:"aspect_pad"`
	Merge      MergeSettings     `json:"merge"`
	URLEnabled bool              `json:"url_enabled"`
}

// ResolveCondition 按 §5.1 合并端点目录限制、limit_overrides、模型规则与生效设置，构造处理条件。
// 选出的 effectiveRules 与 maxImagesRules 结果直接写入条件，使相同有效限制的模型共享处理条件摘要。
func ResolveCondition(base *catgen.ImageInputLimits, overrides *LimitOverrides, settings Settings, model ModelInfo) Condition {
	merged := MergeLimits(base, overrides)
	effLongEdge, effPixels := SelectEffectiveResolution(merged, model.Name)
	maxImages := SelectMaxImages(merged, model.MaxInputTokens)

	cond := Condition{
		Formats:              normalizeFormats(merged.Formats),
		Animated:             merged.Animated,
		Sources:              normalizeSources(merged.Sources),
		MaxImageBytes:        merged.MaxImageBytes,
		ImageBytesMeasure:    merged.ImageBytesMeasure,
		MaxRequestBytes:      merged.MaxRequestBytes,
		MaxImages:            maxImages,
		MaxWidth:             merged.MaxWidth,
		MaxHeight:            merged.MaxHeight,
		MaxPixels:            merged.MaxPixels,
		MinWidth:             merged.MinWidth,
		MinHeight:            merged.MinHeight,
		MinPixels:            merged.MinPixels,
		MaxAspectRatio:       normalizeFloat(merged.MaxAspectRatio),
		EffectiveMaxLongEdge: effLongEdge,
		EffectiveMaxPixels:   effPixels,
		Enabled:              settings.Enabled,
		Compress:             settings.Compress,
		Transcode:            settings.Transcode,
		Resize:               settings.Resize,
		AspectPad:            settings.AspectPad,
		Merge:                settings.Merge,
		URLEnabled:           settings.URL.Enabled,
	}
	if merged.ManyImages != nil && merged.ManyImages.Above > 0 && (merged.ManyImages.MaxWidth > 0 || merged.ManyImages.MaxHeight > 0) {
		cond.ManyImages = &ManyImagesLimits{
			Above:     merged.ManyImages.Above,
			MaxWidth:  merged.ManyImages.MaxWidth,
			MaxHeight: merged.ManyImages.MaxHeight,
		}
	}
	if cond.MaxImageBytes <= 0 {
		cond.ImageBytesMeasure = ""
	}
	return cond
}

// Clone 深拷贝 Condition。
func (c Condition) Clone() Condition {
	out := c
	out.Formats = slices.Clone(c.Formats)
	out.Sources = slices.Clone(c.Sources)
	if c.ManyImages != nil {
		m := *c.ManyImages
		out.ManyImages = &m
	}
	return out
}

// canonicalDigestPayload 是按规范 JSON 计算处理条件摘要的固定字段集合。
// 字段顺序固定、集合排序去重、无关的运行参数（wait.*、url.max_bytes、url.timeout_ms 等）不参与摘要。
type canonicalDigestPayload struct {
	Version              int                           `json:"v"`
	Enabled              bool                          `json:"enabled"`
	Formats              []string                      `json:"formats,omitempty"`
	Animated             catgen.ImageInputAnimated     `json:"animated,omitempty"`
	Sources              []catgen.ImageInputSource     `json:"sources,omitempty"`
	MaxImageBytes        int64                         `json:"max_image_bytes,omitempty"`
	ImageBytesMeasure    catgen.ImageInputBytesMeasure `json:"image_bytes_measure,omitempty"`
	MaxRequestBytes      int64                         `json:"max_request_bytes,omitempty"`
	MaxImages            int64                         `json:"max_images,omitempty"`
	MaxWidth             int64                         `json:"max_width,omitempty"`
	MaxHeight            int64                         `json:"max_height,omitempty"`
	MaxPixels            int64                         `json:"max_pixels,omitempty"`
	MinWidth             int64                         `json:"min_width,omitempty"`
	MinHeight            int64                         `json:"min_height,omitempty"`
	MinPixels            int64                         `json:"min_pixels,omitempty"`
	MaxAspectRatio       float64                       `json:"max_aspect_ratio,omitempty"`
	ManyImages           *ManyImagesLimits             `json:"many_images,omitempty"`
	EffectiveMaxLongEdge int64                         `json:"effective_max_long_edge,omitempty"`
	EffectiveMaxPixels   int64                         `json:"effective_max_pixels,omitempty"`
	CompressEnabled      bool                          `json:"compress_enabled,omitempty"`
	CompressThreshold    int64                         `json:"compress_threshold_bytes,omitempty"`
	CompressQuality      int                           `json:"compress_quality,omitempty"`
	CompressMinSaving    int                           `json:"compress_min_saving_percent,omitempty"`
	CompressMaxLongEdge  int64                         `json:"compress_max_long_edge,omitempty"`
	TranscodeEnabled     bool                          `json:"transcode_enabled,omitempty"`
	TranscodeFlatten     bool                          `json:"transcode_flatten_alpha,omitempty"`
	TranscodeFrames      int                           `json:"transcode_animated_frames,omitempty"`
	ResizeEnabled        bool                          `json:"resize_enabled,omitempty"`
	AspectPadEnabled     bool                          `json:"aspect_pad_enabled,omitempty"`
	MergeEnabled         bool                          `json:"merge_enabled,omitempty"`
	MergeMaxPerMerge     int                           `json:"merge_max_images_per_merge,omitempty"`
	URLEnabled           bool                          `json:"url_enabled,omitempty"`
}

// Digest 按规范 JSON 计算处理条件的 SHA-256 十六进制摘要（§5.1）。
// 用于 rc.ImageInput.Variants 记忆键、buildEncodedAttemptMemoKey 与缓存结果键。
func (c Condition) Digest() string {
	p := canonicalDigestPayload{
		Version:              1,
		Enabled:              c.Enabled,
		Formats:              normalizeFormats(c.Formats),
		Animated:             c.Animated,
		Sources:              normalizeSources(c.Sources),
		MaxImageBytes:        c.MaxImageBytes,
		MaxRequestBytes:      c.MaxRequestBytes,
		MaxImages:            c.MaxImages,
		MaxWidth:             c.MaxWidth,
		MaxHeight:            c.MaxHeight,
		MaxPixels:            c.MaxPixels,
		MinWidth:             c.MinWidth,
		MinHeight:            c.MinHeight,
		MinPixels:            c.MinPixels,
		MaxAspectRatio:       normalizeFloat(c.MaxAspectRatio),
		EffectiveMaxLongEdge: c.EffectiveMaxLongEdge,
		EffectiveMaxPixels:   c.EffectiveMaxPixels,
		CompressEnabled:      c.Compress.Enabled,
		CompressQuality:      c.Compress.Quality,
		TranscodeEnabled:     c.Transcode.Enabled,
		TranscodeFlatten:     c.Transcode.FlattenAlpha,
		ResizeEnabled:        c.Resize.Enabled,
		AspectPadEnabled:     c.AspectPad.Enabled,
		MergeEnabled:         c.Merge.Enabled,
		URLEnabled:           c.URLEnabled,
	}
	if p.MaxImageBytes > 0 {
		measure := c.ImageBytesMeasure
		if measure == "" {
			measure = catgen.ImageInputBytesMeasureDecoded
		}
		p.ImageBytesMeasure = measure
	}
	if c.ManyImages != nil && c.ManyImages.Above > 0 && (c.ManyImages.MaxWidth > 0 || c.ManyImages.MaxHeight > 0) {
		p.ManyImages = &ManyImagesLimits{
			Above:     c.ManyImages.Above,
			MaxWidth:  c.ManyImages.MaxWidth,
			MaxHeight: c.ManyImages.MaxHeight,
		}
	}
	if c.Compress.Enabled {
		p.CompressThreshold = c.Compress.ThresholdBytes
		p.CompressMinSaving = c.Compress.MinSavingPercent
		p.CompressMaxLongEdge = c.Compress.MaxLongEdge
	}
	if c.Transcode.Enabled {
		p.TranscodeFrames = c.Transcode.AnimatedFrames
	}
	if c.Merge.Enabled {
		p.MergeMaxPerMerge = c.Merge.MaxImagesPerMerge
	}
	return hashCanonical(p)
}

// SingleImageDigestOpts 描述单张图片级别会影响处理结果的上下文参数。
type SingleImageDigestOpts struct {
	TotalImages         int
	CoordinateSensitive bool
	ImageAPI            bool
	ByteTargetOverride  int64
	// NeedInline 表示该图片为已下载的外部链接且目标端点不接受 URL，必须内联写回（区隔 KeepOriginal 与 InlineOnly）。
	NeedInline bool
}

// SingleImageDigest 计算单张图片缓存条目用的规范处理条件摘要。
// 把 manyImages 是否触发折算进 MaxWidth / MaxHeight，并排除与单张图片无关的 MaxRequestBytes / MaxImages / Merge 字段，
// 使单张图片在 M 未跨越 manyImages.above 时跨轮次稳定命中缓存，而在跨越 manyImages.above、需强制内联或触发 §5.4 降档时自动区隔。
func (c Condition) SingleImageDigest(opts SingleImageDigestOpts) string {
	maxW, maxH := c.EffectiveMaxDims(opts.TotalImages)
	type singlePayload struct {
		Version              int                           `json:"v"`
		Enabled              bool                          `json:"enabled"`
		Formats              []string                      `json:"formats,omitempty"`
		Animated             catgen.ImageInputAnimated     `json:"animated,omitempty"`
		MaxImageBytes        int64                         `json:"max_image_bytes,omitempty"`
		ImageBytesMeasure    catgen.ImageInputBytesMeasure `json:"image_bytes_measure,omitempty"`
		ByteTargetOverride   int64                         `json:"byte_target_override,omitempty"`
		MaxWidth             int64                         `json:"max_width,omitempty"`
		MaxHeight            int64                         `json:"max_height,omitempty"`
		MaxPixels            int64                         `json:"max_pixels,omitempty"`
		MinWidth             int64                         `json:"min_width,omitempty"`
		MinHeight            int64                         `json:"min_height,omitempty"`
		MinPixels            int64                         `json:"min_pixels,omitempty"`
		MaxAspectRatio       float64                       `json:"max_aspect_ratio,omitempty"`
		EffectiveMaxLongEdge int64                         `json:"effective_max_long_edge,omitempty"`
		EffectiveMaxPixels   int64                         `json:"effective_max_pixels,omitempty"`
		CompressEnabled      bool                          `json:"compress_enabled,omitempty"`
		CompressThreshold    int64                         `json:"compress_threshold_bytes,omitempty"`
		CompressQuality      int                           `json:"compress_quality,omitempty"`
		CompressMinSaving    int                           `json:"compress_min_saving_percent,omitempty"`
		CompressMaxLongEdge  int64                         `json:"compress_max_long_edge,omitempty"`
		TranscodeEnabled     bool                          `json:"transcode_enabled,omitempty"`
		TranscodeFlatten     bool                          `json:"transcode_flatten_alpha,omitempty"`
		TranscodeFrames      int                           `json:"transcode_animated_frames,omitempty"`
		ResizeEnabled        bool                          `json:"resize_enabled,omitempty"`
		AspectPadEnabled     bool                          `json:"aspect_pad_enabled,omitempty"`
		CoordinateSensitive  bool                          `json:"coordinate_sensitive,omitempty"`
		ImageAPI             bool                          `json:"image_api,omitempty"`
		NeedInline           bool                          `json:"need_inline,omitempty"`
	}
	p := singlePayload{
		Version:              1,
		Enabled:              c.Enabled,
		Formats:              normalizeFormats(c.Formats),
		Animated:             c.Animated,
		MaxImageBytes:        c.MaxImageBytes,
		ByteTargetOverride:   opts.ByteTargetOverride,
		MaxWidth:             maxW,
		MaxHeight:            maxH,
		MaxPixels:            c.MaxPixels,
		MinWidth:             c.MinWidth,
		MinHeight:            c.MinHeight,
		MinPixels:            c.MinPixels,
		MaxAspectRatio:       normalizeFloat(c.MaxAspectRatio),
		EffectiveMaxLongEdge: c.EffectiveMaxLongEdge,
		EffectiveMaxPixels:   c.EffectiveMaxPixels,
		CompressEnabled:      c.Compress.Enabled,
		CompressQuality:      c.Compress.Quality,
		TranscodeEnabled:     c.Transcode.Enabled,
		TranscodeFlatten:     c.Transcode.FlattenAlpha,
		ResizeEnabled:        c.Resize.Enabled,
		AspectPadEnabled:     c.AspectPad.Enabled,
		CoordinateSensitive:  opts.CoordinateSensitive,
		ImageAPI:             opts.ImageAPI,
		NeedInline:           opts.NeedInline,
	}
	if p.MaxImageBytes > 0 {
		measure := c.ImageBytesMeasure
		if measure == "" {
			measure = catgen.ImageInputBytesMeasureDecoded
		}
		p.ImageBytesMeasure = measure
	}
	if c.Compress.Enabled {
		p.CompressThreshold = c.Compress.ThresholdBytes
		p.CompressMinSaving = c.Compress.MinSavingPercent
		p.CompressMaxLongEdge = c.Compress.MaxLongEdge
	}
	if c.Transcode.Enabled {
		p.TranscodeFrames = c.Transcode.AnimatedFrames
	}
	return hashCanonical(p)
}

func hashCanonical(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("imageinput: marshal canonical condition: %v", err))
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// EffectiveMaxDims 返回结合 manyImages 规则后、在 totalImages 张图片下生效的宽高硬上限。
func (c Condition) EffectiveMaxDims(totalImages int) (maxW, maxH int64) {
	maxW, maxH = c.MaxWidth, c.MaxHeight
	if c.ManyImages != nil && c.ManyImages.Above > 0 && int64(totalImages) > c.ManyImages.Above {
		if c.ManyImages.MaxWidth > 0 && (maxW == 0 || c.ManyImages.MaxWidth < maxW) {
			maxW = c.ManyImages.MaxWidth
		}
		if c.ManyImages.MaxHeight > 0 && (maxH == 0 || c.ManyImages.MaxHeight < maxH) {
			maxH = c.ManyImages.MaxHeight
		}
	}
	return maxW, maxH
}

// AcceptsFormat 报告端点是否接受给定 MIME 类型；Formats 为空时表示未限制。
func (c Condition) AcceptsFormat(mime string) bool {
	if len(c.Formats) == 0 {
		return true
	}
	want := normalizeMIME(mime)
	for _, f := range c.Formats {
		if normalizeMIME(f) == want {
			return true
		}
	}
	return false
}

// AcceptsSource 报告端点是否接受给定图片来源；Sources 为空时表示未限制。
func (c Condition) AcceptsSource(src catgen.ImageInputSource) bool {
	if len(c.Sources) == 0 {
		return true
	}
	return slices.Contains(c.Sources, src)
}

// Base64EncodedLen 返回 decodedBytes 字节经标准 base64 编码后的字节长度。
func Base64EncodedLen(decodedBytes int64) int64 {
	if decodedBytes <= 0 {
		return 0
	}
	return ((decodedBytes + 2) / 3) * 4
}

// MaxDecodedBytesForBase64 返回编码后不超过 maxBase64Bytes 的最大原始字节数。
func MaxDecodedBytesForBase64(maxBase64Bytes int64) int64 {
	if maxBase64Bytes <= 0 {
		return 0
	}
	return (maxBase64Bytes / 4) * 3
}

// MaxImageDecodedBytes 把端点的 MaxImageBytes 按 ImageBytesMeasure 换算为解码后的字节上限。
// 未设置 MaxImageBytes 时返回 0。
func (c Condition) MaxImageDecodedBytes() int64 {
	if c.MaxImageBytes <= 0 {
		return 0
	}
	if c.ImageBytesMeasure == catgen.ImageInputBytesMeasureBase64 {
		return MaxDecodedBytesForBase64(c.MaxImageBytes)
	}
	return c.MaxImageBytes
}

// ExceedsMaxImageBytes 按 ImageBytesMeasure 判断给定大小是否超过单张上限 MaxImageBytes。
func (c Condition) ExceedsMaxImageBytes(decodedBytes, base64Bytes int64) bool {
	if c.MaxImageBytes <= 0 {
		return false
	}
	if c.ImageBytesMeasure == catgen.ImageInputBytesMeasureBase64 {
		measured := base64Bytes
		if measured <= 0 {
			measured = Base64EncodedLen(decodedBytes)
		}
		return measured > c.MaxImageBytes
	}
	return decodedBytes > c.MaxImageBytes
}

func normalizeFormats(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, f := range in {
		n := normalizeMIME(f)
		if n != "" {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func normalizeSources(in []catgen.ImageInputSource) []catgen.ImageInputSource {
	if len(in) == 0 {
		return nil
	}
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}

func normalizeFloat(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v == 0 {
		return 0
	}
	return v
}
