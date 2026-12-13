// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package imageinput 实现图片输入预处理的纯函数核心逻辑，不依赖宿主主模块或任何原生图像库。
// 覆盖设计文档 §§2、5.2–5.4、6.5 与 §10：
//   - limits.go：端点目录限制与作用域 limit_overrides 合并、模型规则选择与处理条件摘要；
//   - decide.go：单张图片处理决策规则（来源、格式、动图、透明、长宽比、尺寸、体积、输出格式与字节目标）；
//   - merge.go：张数超限时的前缀稳定合并分组与网格布局；
//   - budget.go：请求总体积超限时的按最新图片优先降档计划；
//   - render.go：四种对话协议的零拷贝替换片段、合并说明文字块与 cache_control 保留复制；
//   - restore.go：跨格式转换路径的图片外置标记生成、查找与还原；
//   - tighten.go：上游图片拒绝后的单次收紧条件推导。
package imageinput

import "strings"

// Action 表示对单张图片或合并组执行的预处理动作。
type Action string

const (
	ActionKeep         Action = "keep"
	ActionCompress     Action = "compress"
	ActionResize       Action = "resize"
	ActionTranscode    Action = "transcode"
	ActionFixMediaType Action = "fix_media_type"
	ActionFrameGrid    Action = "frame_grid"
	ActionFlattenAlpha Action = "flatten_alpha"
	ActionAspectPad    Action = "aspect_pad"
	ActionMinSizePad   Action = "min_size_pad"
	ActionInlineURL    Action = "inline_url"
	ActionMerge        Action = "merge"
)

// SkipReason 表示图片预处理跳过或未能完成的原因，取值与 §13.1 决策事件 image_preprocess_skipped 一致。
type SkipReason string

const (
	SkipReasonDisabledBySetting   SkipReason = "disabled_by_setting"
	SkipReasonMediaUnavailable    SkipReason = "media_unavailable"
	SkipReasonMediaBusy           SkipReason = "media_busy"
	SkipReasonTimeout             SkipReason = "timeout"
	SkipReasonUndecodable         SkipReason = "undecodable"
	SkipReasonTooManyPixels       SkipReason = "too_many_pixels"
	SkipReasonTooLarge            SkipReason = "too_large"
	SkipReasonCannotFit           SkipReason = "cannot_fit"
	SkipReasonURLDisabled         SkipReason = "url_disabled"
	SkipReasonURLFetchFailed      SkipReason = "url_fetch_failed"
	SkipReasonCoordinateSensitive SkipReason = "coordinate_sensitive"
	SkipReasonResultInvalid       SkipReason = "result_invalid"
)

// PadAnchor 表示补白时原图在目标画布中的锚点位置（§5.2 第 5、6 条）。
type PadAnchor string

const (
	// PadAnchorNone 表示不补白。
	PadAnchorNone PadAnchor = ""
	// PadAnchorCenter 表示普通图片居中补白。
	PadAnchorCenter PadAnchor = "center"
	// PadAnchorTopLeft 表示坐标敏感图片固定在左上角，仅在右侧或下方补白，保持原图区域像素坐标不变。
	PadAnchorTopLeft PadAnchor = "top_left"
)

// Protocol 表示图片块渲染所针对的对话协议形状（§5.3、§9）。
type Protocol string

const (
	ProtocolAnthropic       Protocol = "anthropic_messages"
	ProtocolOpenAIChat      Protocol = "openai_compatible"
	ProtocolOpenAIResponses Protocol = "openai_responses"
	ProtocolGemini          Protocol = "google_gemini"
)

// ParseProtocol 把目录或转换器里的格式名规范化为 Protocol。
func ParseProtocol(format string) (Protocol, bool) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "anthropic", "anthropic_messages":
		return ProtocolAnthropic, true
	case "openai", "openai_chat", "openai_compatible", "chat_completions":
		return ProtocolOpenAIChat, true
	case "responses", "openai_responses":
		return ProtocolOpenAIResponses, true
	case "gemini", "google_gemini", "gemini_generate_content":
		return ProtocolGemini, true
	default:
		return "", false
	}
}

// SpanEdit 表示把字节序列中的半开区间 [Start, End) 替换为 Data。
// Start == End 表示插入，len(Data) == 0 表示删除。结构与 internal/gateway/pieces.Edit 一致，
// Data 直接引用调用方切片（如 bodyfile 只读映射页），不产生堆拷贝。
type SpanEdit struct {
	Start int
	End   int
	Data  []byte
}

// normalizeMIME 把媒体类型规范化为小写且不带参数的形式，并统一 image/jpg 为 image/jpeg。
func normalizeMIME(mime string) string {
	base, _, _ := strings.Cut(mime, ";")
	base = strings.ToLower(strings.TrimSpace(base))
	if base == "image/jpg" {
		return "image/jpeg"
	}
	return base
}
