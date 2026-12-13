// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediawire

// AudioDurationRequest 对应 media.sock 的 POST /v1/audio/duration（§7.2），
// 替代 MeasureAudio、MeasureAudioReader 与 MeasurePCM。
type AudioDurationRequest struct {
	Input      InputRef `json:"input"`
	PCM        bool     `json:"pcm,omitempty"`
	SampleRate int      `json:"sample_rate,omitempty"`
	TimeoutMs  int      `json:"timeout_ms,omitempty"`
}

// AudioDurationResponse 是 POST /v1/audio/duration 与 POST /v1/audio/remote-duration 的响应。
type AudioDurationResponse struct {
	Format string `json:"format"`
	Millis int64  `json:"millis"`
}

// RemoteAudioDurationRequest 对应 media.sock 的 POST /v1/audio/remote-duration（§7.2、§7.4），替代 MeasureRemoteAudio。
//
// gateway 在 scratch 卷里开一个只服务这一次测量的 HTTP 中继，监听 Unix 套接字；媒体处理进程在自己的 127.0.0.1 上
// 开一个临时端口转到这个套接字，ffprobe 从这个端口读取。两边只经共享卷相连，不共用网络：任何一边重启或重建，
// 另一边都不受影响。
type RemoteAudioDurationRequest struct {
	// RelaySocket 是中继套接字在 scratch 卷下的相对路径(以 "/" 分隔)。
	RelaySocket string `json:"relay_socket"`
	ProbeBytes  int64  `json:"probe_bytes,omitempty"`
	TimeoutMs   int    `json:"timeout_ms,omitempty"`
}

// RemoteAudioRelayPath 是远程音频中继上唯一的 HTTP 路径。
const RemoteAudioRelayPath = "/media"

// FileProbeRequest 对应 media.sock 的 POST /v1/file/probe（§7.2），
// 替代 ProbeFile 与 ProbePCMFile。
type FileProbeRequest struct {
	Input      InputRef `json:"input"`
	PCM        bool     `json:"pcm,omitempty"`
	SampleRate int      `json:"sample_rate,omitempty"`
	TimeoutMs  int      `json:"timeout_ms,omitempty"`
}

// FileProbeResponse 是 POST /v1/file/probe 的响应，字段与 internal/gateway/mediaprobe.FileInfo 逐项对应。
type FileProbeResponse struct {
	Format         string `json:"format"`
	Width          *int64 `json:"width,omitempty"`
	Height         *int64 `json:"height,omitempty"`
	DurationMillis *int64 `json:"duration_millis,omitempty"`
	FPS            *int64 `json:"fps,omitempty"`
	HasVideo       bool   `json:"has_video,omitempty"`
	HasAudio       bool   `json:"has_audio,omitempty"`
	VideoCodec     string `json:"video_codec,omitempty"`
	AudioCodec     string `json:"audio_codec,omitempty"`
	SampleRate     *int64 `json:"sample_rate,omitempty"`
	Channels       *int64 `json:"channels,omitempty"`
}

// SpeechAudioSpec 描述语音合成音频的格式、采样率与声道数，对应 mediaprobe.SpeechAudio。
// Channels<=0 时默认按单声道（1）处理。
type SpeechAudioSpec struct {
	Format     string `json:"format"`
	SampleRate int    `json:"sample_rate,omitempty"`
	Channels   int    `json:"channels,omitempty"`
}

// AudioDecodePCMRequest 对应 media.sock 的 POST /v1/audio/decode-pcm（§7.2），输出写进 media-out/。
type AudioDecodePCMRequest struct {
	Input          InputRef `json:"input"`
	SampleRate     int      `json:"sample_rate"`
	OutputPath     string   `json:"output_path"`
	MaxOutputBytes int64    `json:"max_output_bytes,omitempty"`
	TimeoutMs      int      `json:"timeout_ms,omitempty"`
}

// AudioEncodeRequest 对应 media.sock 的 POST /v1/audio/encode（§7.2），输出写进 media-out/。
type AudioEncodeRequest struct {
	Input          InputRef `json:"input"`
	SampleRate     int      `json:"sample_rate"`
	Format         string   `json:"format"`
	OutputPath     string   `json:"output_path"`
	MaxOutputBytes int64    `json:"max_output_bytes,omitempty"`
	TimeoutMs      int      `json:"timeout_ms,omitempty"`
}

// AudioTranscodeRequest 对应 media.sock 的 POST /v1/audio/transcode（§7.2），输出写进 media-out/。
type AudioTranscodeRequest struct {
	Input          InputRef        `json:"input"`
	From           SpeechAudioSpec `json:"from"`
	To             SpeechAudioSpec `json:"to"`
	OutputPath     string          `json:"output_path"`
	MaxOutputBytes int64           `json:"max_output_bytes,omitempty"`
	TimeoutMs      int             `json:"timeout_ms,omitempty"`
}

// AudioTransformResponse 是音频解码、编码与转码接口的统一响应。
type AudioTransformResponse struct {
	OutputPath  string `json:"output_path"`
	OutputBytes int64  `json:"output_bytes"`
	MediaType   string `json:"media_type"`
	SHA256      string `json:"sha256,omitempty"`
}

// PreviewVideoFrameRequest 对应 media.sock 的 POST /v1/preview/video-frame（§7.2）。
type PreviewVideoFrameRequest struct {
	Input          InputRef `json:"input"`
	DurationMs     *int64   `json:"duration_ms,omitempty"`
	LongEdge       int      `json:"long_edge,omitempty"`
	OutputPath     string   `json:"output_path"`
	MaxOutputBytes int64    `json:"max_output_bytes,omitempty"`
	TimeoutMs      int      `json:"timeout_ms,omitempty"`
}

// PreviewImageRequest 对应 media.sock 的 POST /v1/preview/image（§7.2）。
type PreviewImageRequest struct {
	Input          InputRef `json:"input"`
	LongEdge       int      `json:"long_edge,omitempty"`
	OutputPath     string   `json:"output_path"`
	MaxOutputBytes int64    `json:"max_output_bytes,omitempty"`
	TimeoutMs      int      `json:"timeout_ms,omitempty"`
}

// PreviewImageResponse 是视频封面与图片缩略图预览接口的统一响应。
type PreviewImageResponse struct {
	OutputPath  string `json:"output_path"`
	OutputBytes int64  `json:"output_bytes"`
	MediaType   string `json:"media_type"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	SHA256      string `json:"sha256,omitempty"`
}

// PreviewWaveformRequest 对应 media.sock 的 POST /v1/preview/waveform（§7.2）。
type PreviewWaveformRequest struct {
	Input          InputRef `json:"input"`
	PCMRate        int      `json:"pcm_rate,omitempty"`
	Points         int      `json:"points,omitempty"`
	OutputPath     string   `json:"output_path,omitempty"`
	MaxOutputBytes int64    `json:"max_output_bytes,omitempty"`
	TimeoutMs      int      `json:"timeout_ms,omitempty"`
}

// PreviewWaveformResponse 是音频波形预览接口的响应。
type PreviewWaveformResponse struct {
	Peaks       []float64 `json:"peaks,omitempty"`
	OutputPath  string    `json:"output_path,omitempty"`
	OutputBytes int64     `json:"output_bytes,omitempty"`
	SHA256      string    `json:"sha256,omitempty"`
}

// MediaInfoResponse 对应 media.sock 的 GET /v1/info（§7.2、§7.10）。
type MediaInfoResponse struct {
	Version        string                          `json:"version"`
	FFmpegVersion  string                          `json:"ffmpeg_version,omitempty"`
	FFprobeVersion string                          `json:"ffprobe_version,omitempty"`
	Capabilities   map[Capability]CapabilityStatus `json:"capabilities"`
	MaxConcurrency int                             `json:"max_concurrency"`
	Inflight       int                             `json:"inflight"`
	QueueLength    int                             `json:"queue_length"`
}
