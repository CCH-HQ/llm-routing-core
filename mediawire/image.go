// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediawire

import (
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/imageinput"
)

// ImageFacts 是 cchp-vips 读取图片头部后返回的事实摘要（§7.2、§7.5、§8.1）。
type ImageFacts struct {
	Format       string `json:"format"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	Pages        int    `json:"pages"`
	HasAlpha     bool   `json:"has_alpha"`
	DecodedBytes int64  `json:"decoded_bytes"`
	Base64Bytes  int64  `json:"base64_bytes,omitempty"`
}

// ImagePrepareRequest 对应 vips.sock 的 POST /v1/image/prepare（§7.2、§7.5）。
// 携带输入引用、处理条件、图片上下文、截止时间与输出文件约束。
type ImagePrepareRequest struct {
	Input               InputRef                `json:"input"`
	Condition           imageinput.Condition    `json:"condition"`
	DeclaredMediaType   string                  `json:"declared_media_type,omitempty"`
	Source              catgen.ImageInputSource `json:"source,omitempty"`
	URLFetched          bool                    `json:"url_fetched,omitempty"`
	CoordinateSensitive bool                    `json:"coordinate_sensitive,omitempty"`
	OversizedImage      string                  `json:"oversized_image,omitempty"`
	HasTransformations  bool                    `json:"has_transformations,omitempty"`
	TotalImages         int                     `json:"total_images,omitempty"`
	ImageAPI            bool                    `json:"image_api,omitempty"`
	ByteTargetOverride  int64                   `json:"byte_target_override,omitempty"`
	MaxSourcePixels     int64                   `json:"max_source_pixels,omitempty"`
	// OutputPath 是 gateway 指定的 media-out/ 下相对文件路径，cchp-vips 以 O_CREAT|O_EXCL 写出（§6.3）。
	OutputPath     string `json:"output_path"`
	MaxOutputBytes int64  `json:"max_output_bytes"`
	TimeoutMs      int    `json:"timeout_ms,omitempty"`
	DeadlineUnixMs int64  `json:"deadline_unix_ms,omitempty"`
}

// ImagePrepareResponse 是 POST /v1/image/prepare 的响应（§7.2、§8.1）。
type ImagePrepareResponse struct {
	KeepOriginal       bool                  `json:"keep_original"`
	FixMediaTypeOnly   bool                  `json:"fix_media_type_only,omitempty"`
	InlineOnly         bool                  `json:"inline_only,omitempty"`
	OutputPath         string                `json:"output_path,omitempty"`
	OutputBase64Bytes  int64                 `json:"output_base64_bytes,omitempty"`
	OutputDecodedBytes int64                 `json:"output_decoded_bytes,omitempty"`
	OutputFormat       string                `json:"output_format,omitempty"`
	OutputWidth        int                   `json:"output_width,omitempty"`
	OutputHeight       int                   `json:"output_height,omitempty"`
	OutputSHA256       string                `json:"output_sha256,omitempty"`
	SourceFacts        ImageFacts            `json:"source_facts"`
	Actions            []imageinput.Action   `json:"actions,omitempty"`
	Required           bool                  `json:"required,omitempty"`
	SkipReason         imageinput.SkipReason `json:"skip_reason,omitempty"`
	EngineVersion      string                `json:"engine_version"`
}

// ImageComposeMember 是合并图中的一个成员（输入引用与左上角绘制的 1-based 请求序号）。
type ImageComposeMember struct {
	Input InputRef `json:"input"`
	Order int      `json:"order"`
}

// ImageComposeRequest 对应 vips.sock 的 POST /v1/image/compose（§7.2、§5.3、§7.5 第 9 步）。
type ImageComposeRequest struct {
	Members         []ImageComposeMember `json:"members"`
	Cols            int                  `json:"cols"`
	Rows            int                  `json:"rows"`
	CellWidth       int                  `json:"cell_width"`
	CellHeight      int                  `json:"cell_height"`
	LabelFontSize   int                  `json:"label_font_size,omitempty"`
	OutputFormat    string               `json:"output_format"`
	Quality         int                  `json:"quality"`
	TargetBytes     int64                `json:"target_bytes,omitempty"`
	MaxSourcePixels int64                `json:"max_source_pixels,omitempty"`
	OutputPath      string               `json:"output_path"`
	MaxOutputBytes  int64                `json:"max_output_bytes"`
	TimeoutMs       int                  `json:"timeout_ms,omitempty"`
	DeadlineUnixMs  int64                `json:"deadline_unix_ms,omitempty"`
}

// ImageComposeResponse 是 POST /v1/image/compose 的响应。
type ImageComposeResponse struct {
	OutputPath         string `json:"output_path"`
	OutputBase64Bytes  int64  `json:"output_base64_bytes"`
	OutputDecodedBytes int64  `json:"output_decoded_bytes"`
	OutputFormat       string `json:"output_format"`
	OutputWidth        int    `json:"output_width"`
	OutputHeight       int    `json:"output_height"`
	OutputSHA256       string `json:"output_sha256,omitempty"`
	EngineVersion      string `json:"engine_version"`
}

// VipsInfoResponse 对应 vips.sock 的 GET /v1/info（§7.2、§7.9）。
type VipsInfoResponse struct {
	Version           string                          `json:"version"`
	LibvipsVersion    string                          `json:"libvips_version"`
	Arch              string                          `json:"arch"`
	AlgorithmVersion  string                          `json:"algorithm_version"`
	EngineVersion     string                          `json:"engine_version"`
	Capabilities      map[Capability]CapabilityStatus `json:"capabilities"`
	ReadFormats       []string                        `json:"read_formats,omitempty"`
	WriteFormats      []string                        `json:"write_formats,omitempty"`
	MaxConcurrency    int                             `json:"max_concurrency"`
	Inflight          int                             `json:"inflight"`
	QueueLength       int                             `json:"queue_length"`
	MemoryBudgetBytes int64                           `json:"memory_budget_bytes"`
	MemoryUsedBytes   int64                           `json:"memory_used_bytes"`
}
