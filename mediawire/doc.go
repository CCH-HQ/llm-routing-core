// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package mediawire 定义 gateway 与媒体处理容器（cchp media worker 与 cchp-vips）之间
// 两个 Unix 套接字上的纯 Go 通信契约（设计文档 §6.2、§6.3、§7.1–§7.10）：
//   - 两个套接字的路径、端点路径与能力常量；
//   - 输入引用（文件区间 / 流式输入与 raw / base64 / json_base64 编码）；
//   - media.sock（ffmpeg / ffprobe）与 vips.sock（libvips）的全部请求与响应类型；
//   - /v1/audio/speech-stream 全双工流式编码的二进制帧格式。
//
// 本包位于 llm-routing-core 模块内，不依赖宿主主模块或任何原生媒体库。
package mediawire

import "fmt"

// 套接字目录与文件名常量（§3.1、§7.1、§7.2）。
const (
	DefaultSocketDir = "/run/cchp-media"
	MediaSocketName  = "media.sock"
	VipsSocketName   = "vips.sock"
)

// media.sock（cchp media worker）与 vips.sock（cchp-vips）的 HTTP/1.1 端点路径（§7.2）。
const (
	PathInfo = "/v1/info"

	// media.sock 端点路径。
	PathAudioDuration       = "/v1/audio/duration"
	PathAudioRemoteDuration = "/v1/audio/remote-duration"
	PathFileProbe           = "/v1/file/probe"
	PathAudioDecodePCM      = "/v1/audio/decode-pcm"
	PathAudioEncode         = "/v1/audio/encode"
	PathAudioTranscode      = "/v1/audio/transcode"
	PathAudioSpeechStream   = "/v1/audio/speech-stream"
	PathPreviewVideoFrame   = "/v1/preview/video-frame"
	PathPreviewImage        = "/v1/preview/image"
	PathPreviewWaveform     = "/v1/preview/waveform"

	// vips.sock 端点路径。
	PathImagePrepare = "/v1/image/prepare"
	PathImageCompose = "/v1/image/compose"
)

// HTTP 媒体类型与流式请求元数据头常量。
const (
	ContentTypeJSON         = "application/json"
	ContentTypeStream       = "application/octet-stream"
	ContentTypeSpeechStream = "application/vnd.cchp.speech-stream"
	// HeaderRequestMeta 在请求体直接流式传输媒体字节（堆上小请求体等，§6.2）时携带 base64url 编码的 JSON 请求元数据。
	HeaderRequestMeta = "X-CCHP-Media-Meta"
)

// Capability 表示媒体处理容器对外提供的能力类别（§7.2、§13.3）。
type Capability string

const (
	CapabilityAudio Capability = "audio"
	CapabilityVideo Capability = "video"
	CapabilityImage Capability = "image"
)

// Valid 报告 c 是否为已知的能力常量。
func (c Capability) Valid() bool {
	switch c {
	case CapabilityAudio, CapabilityVideo, CapabilityImage:
		return true
	default:
		return false
	}
}

// CapabilityStatus 描述某项能力在 /v1/info 中的当前可用性。
type CapabilityStatus struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

// ErrorCode 表示媒体处理容器返回的结构化错误码（§5.5、§7.5、§7.7、§11、§13.1）。
type ErrorCode string

const (
	ErrCodeUnsupportedFormat       ErrorCode = "unsupported_format"
	ErrCodeNoDuration              ErrorCode = "no_duration"
	ErrCodeTooLarge                ErrorCode = "too_large"
	ErrCodeUnsupportedSpeechFormat ErrorCode = "unsupported_speech_format"
	ErrCodeUndecodable             ErrorCode = "undecodable"
	ErrCodeTooManyPixels           ErrorCode = "too_many_pixels"
	ErrCodeCannotFit               ErrorCode = "cannot_fit"
	ErrCodeBusy                    ErrorCode = "busy"
	ErrCodeTimeout                 ErrorCode = "timeout"
	ErrCodeInvalidRequest          ErrorCode = "invalid_request"
	ErrCodeForbiddenPath           ErrorCode = "forbidden_path"
	ErrCodeOutputTooLarge          ErrorCode = "output_too_large"
	ErrCodeUnavailable             ErrorCode = "unavailable"
	ErrCodeInternal                ErrorCode = "internal"
)

// ErrorResponse 是两个套接字在非 2xx 响应或全双工流 FrameError 帧中返回的统一错误体。
type ErrorResponse struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
	Detail  string    `json:"detail,omitempty"`
}

// Error 实现 error 接口。
func (e ErrorResponse) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("mediawire: %s: %s (%s)", e.Code, e.Message, e.Detail)
	}
	if e.Message != "" {
		return fmt.Sprintf("mediawire: %s: %s", e.Code, e.Message)
	}
	return fmt.Sprintf("mediawire: %s", e.Code)
}
