// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediawire

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// POST /v1/audio/speech-stream 全双工流（§7.2、§7.6）的二进制帧协议常量。
//
// 帧头固定 8 字节（大端序）：
//   - Byte 0      : Version（固定为 StreamFrameVersion = 1）
//   - Byte 1      : Type（FrameOpen / FrameData / FrameEOF / FrameError）
//   - Bytes 2..3  : Flags（保留，当前固定为 0）
//   - Bytes 4..7  : Length（uint32，载荷字节数，上限 MaxStreamFrameBytes）
//
// 后接 Length 字节载荷。
//
// 双向通信约定：
//   - 请求流（gateway -> media worker）：首帧为 FrameOpen（JSON 编码 SpeechStreamOpen），
//     随后若干 FrameData（PCM 分片），最后以 FrameEOF 结束输入（或异常取消时写 FrameError）。
//   - 响应流（media worker -> gateway）：返回若干 FrameData（编码后的音频分片），
//     正常结束写 FrameEOF，中途失败写 FrameError（JSON 编码 ErrorResponse）。
const (
	StreamFrameVersion  uint8  = 1
	StreamHeaderBytes   int    = 8
	MaxStreamFrameBytes uint32 = 4 << 20 // 4 MiB 单帧上限
	// MaxStreamChannels 是握手帧允许的输入与输出声道数上限。
	MaxStreamChannels int = 8
	// MaxStreamSampleRate 是握手帧允许的输入与输出采样率上限（Hz）。
	MaxStreamSampleRate int = 384000
)

// FrameType 表示全双工流的一帧类别。
type FrameType uint8

const (
	// FrameOpen 携带 JSON 编码的 SpeechStreamOpen 握手参数。
	FrameOpen FrameType = 1
	// FrameData 携带原始 PCM 分片（请求方向）或编码后的音频分片（响应方向）。
	FrameData FrameType = 2
	// FrameEOF 表示本方向数据正常结束（空载荷）。
	FrameEOF FrameType = 3
	// FrameError 携带 JSON 编码的 ErrorResponse，用于在 HTTP 200 头已发出后传递流内错误。
	FrameError FrameType = 4
)

// Valid 报告 t 是否为已知的帧类型。
func (t FrameType) Valid() bool {
	switch t {
	case FrameOpen, FrameData, FrameEOF, FrameError:
		return true
	default:
		return false
	}
}

var (
	// ErrInvalidFrame 表示帧头版本号、帧类型或载荷语义不合法。
	ErrInvalidFrame = errors.New("mediawire: invalid stream frame")
	// ErrFrameTooLarge 表示单帧长度超过 MaxStreamFrameBytes。
	ErrFrameTooLarge = errors.New("mediawire: stream frame exceeds max size")
)

// SpeechStreamOpen 是 FrameOpen 帧的 JSON 载荷，声明输入音频格式/采样率与目标语音格式。
// InputFormat 为空时保持默认语义：输入为单声道 s16le PCM（采样率 SampleRate），输出为 Format。
type SpeechStreamOpen struct {
	SampleRate     int    `json:"sample_rate"`
	Format         string `json:"format"`
	TimeoutMs      int    `json:"timeout_ms,omitempty"`
	InputFormat    string `json:"input_format,omitempty"`
	InputChannels  int    `json:"input_channels,omitempty"`
	OutputRate     int    `json:"output_rate,omitempty"`
	OutputChannels int    `json:"output_channels,omitempty"`
}

// Frame 表示一帧完整的全双工流消息。
type Frame struct {
	Type    FrameType
	Flags   uint16
	Payload []byte
}

// Flusher 是可选的冲刷接口（兼容 http.Flusher 与 *http.ResponseController）。
type Flusher interface {
	Flush()
}

// FrameWriter 向底层 io.Writer 写入全双工流帧，并在每帧后按需 Flush。
type FrameWriter struct {
	w       io.Writer
	flusher func() error
}

// NewFrameWriter 构造帧写入器；若 w 实现了 Flusher，写入每帧后自动冲刷。
func NewFrameWriter(w io.Writer) *FrameWriter {
	fw := &FrameWriter{w: w}
	if f, ok := w.(Flusher); ok {
		fw.flusher = func() error {
			f.Flush()
			return nil
		}
	}
	return fw
}

// NewFrameWriterWithFlush 构造带自定义冲刷函数（例如 http.ResponseController.Flush）的帧写入器。
func NewFrameWriterWithFlush(w io.Writer, flush func() error) *FrameWriter {
	return &FrameWriter{w: w, flusher: flush}
}

// WriteFrame 写入指定类型与载荷的一帧，并在配置了冲刷函数时立即冲刷。
func (fw *FrameWriter) WriteFrame(frameType FrameType, payload []byte) error {
	if err := WriteFrame(fw.w, frameType, payload); err != nil {
		return err
	}
	if fw.flusher != nil {
		return fw.flusher()
	}
	return nil
}

// WriteOpen 写入 FrameOpen 握手帧。
func (fw *FrameWriter) WriteOpen(open SpeechStreamOpen) error {
	raw, err := json.Marshal(open)
	if err != nil {
		return fmt.Errorf("mediawire: marshal speech stream open: %w", err)
	}
	return fw.WriteFrame(FrameOpen, raw)
}

// WriteData 写入一帧音频数据分片；空切片直接忽略。
func (fw *FrameWriter) WriteData(chunk []byte) error {
	if len(chunk) == 0 {
		return nil
	}
	for len(chunk) > 0 {
		n := min(len(chunk), int(MaxStreamFrameBytes))
		if err := fw.WriteFrame(FrameData, chunk[:n]); err != nil {
			return err
		}
		chunk = chunk[n:]
	}
	return nil
}

// WriteEOF 写入流正常结束帧。
func (fw *FrameWriter) WriteEOF() error {
	return fw.WriteFrame(FrameEOF, nil)
}

// WriteError 写入流内错误帧。
func (fw *FrameWriter) WriteError(errResp ErrorResponse) error {
	raw, err := json.Marshal(errResp)
	if err != nil {
		return fmt.Errorf("mediawire: marshal speech stream error: %w", err)
	}
	return fw.WriteFrame(FrameError, raw)
}

// WriteFrame 按固定 8 字节帧头格式把一帧写入 w。
func WriteFrame(w io.Writer, frameType FrameType, payload []byte) error {
	if !frameType.Valid() {
		return fmt.Errorf("%w: unknown type %d", ErrInvalidFrame, frameType)
	}
	if frameType == FrameEOF && len(payload) > 0 {
		return fmt.Errorf("%w: EOF frame must have empty payload", ErrInvalidFrame)
	}
	if uint64(len(payload)) > uint64(MaxStreamFrameBytes) {
		return fmt.Errorf("%w: %d bytes > %d", ErrFrameTooLarge, len(payload), MaxStreamFrameBytes)
	}
	var hdr [StreamHeaderBytes]byte
	hdr[0] = StreamFrameVersion
	hdr[1] = uint8(frameType)
	binary.BigEndian.PutUint16(hdr[2:4], 0)
	binary.BigEndian.PutUint32(hdr[4:8], uint32(len(payload))) // #nosec G115 -- 上界已由 MaxStreamFrameBytes 校验

	if err := writeAll(w, hdr[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if err := writeAll(w, payload); err != nil {
			return err
		}
	}
	return nil
}

func writeAll(w io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := w.Write(p)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}

// FrameReader 从底层 io.Reader 顺序读取全双工流帧，并复用内部载荷缓冲区以降低堆分配。
type FrameReader struct {
	r   io.Reader
	buf []byte
}

// NewFrameReader 构造帧读取器。
func NewFrameReader(r io.Reader) *FrameReader {
	return &FrameReader{r: r}
}

// ReadFrame 读取下一帧；返回的 Frame.Payload 指向内部复用缓冲区，在下一次调用 ReadFrame 前有效。
func (fr *FrameReader) ReadFrame() (Frame, error) {
	frame, buf, err := ReadFrameInto(fr.r, fr.buf)
	fr.buf = buf
	return frame, err
}

// ReadFrame 从 r 读取一帧并为其载荷分配独立切片。
func ReadFrame(r io.Reader) (Frame, error) {
	frame, _, err := ReadFrameInto(r, nil)
	return frame, err
}

// ReadFrameInto 从 r 读取一帧并尽量复用 buf 作为载荷存储，返回帧与（可能扩容后的）buf。
// 流在帧边界正常结束时返回 io.EOF；帧头或载荷截断时返回 io.ErrUnexpectedEOF。
func ReadFrameInto(r io.Reader, buf []byte) (Frame, []byte, error) {
	var hdr [StreamHeaderBytes]byte
	n, err := io.ReadFull(r, hdr[:])
	if err != nil {
		if errors.Is(err, io.EOF) && n == 0 {
			return Frame{}, buf, io.EOF
		}
		return Frame{}, buf, err
	}
	if hdr[0] != StreamFrameVersion {
		return Frame{}, buf, fmt.Errorf("%w: unsupported version %d", ErrInvalidFrame, hdr[0])
	}
	ft := FrameType(hdr[1])
	if !ft.Valid() {
		return Frame{}, buf, fmt.Errorf("%w: unknown type %d", ErrInvalidFrame, hdr[1])
	}
	flags := binary.BigEndian.Uint16(hdr[2:4])
	if flags != 0 {
		return Frame{}, buf, fmt.Errorf("%w: reserved flags must be zero, got %#04x", ErrInvalidFrame, flags)
	}
	length := binary.BigEndian.Uint32(hdr[4:8])
	if length > MaxStreamFrameBytes {
		return Frame{}, buf, fmt.Errorf("%w: %d bytes > %d", ErrFrameTooLarge, length, MaxStreamFrameBytes)
	}
	if ft == FrameEOF && length != 0 {
		return Frame{}, buf, fmt.Errorf("%w: EOF frame has non-zero length %d", ErrInvalidFrame, length)
	}
	if length == 0 {
		return Frame{Type: ft, Flags: flags}, buf, nil
	}
	if cap(buf) < int(length) {
		buf = make([]byte, length)
	} else {
		buf = buf[:length]
	}
	if _, err := io.ReadFull(r, buf); err != nil {
		if errors.Is(err, io.EOF) {
			return Frame{}, buf, io.ErrUnexpectedEOF
		}
		return Frame{}, buf, err
	}
	return Frame{Type: ft, Flags: flags, Payload: buf}, buf, nil
}

// DecodeOpen 解析 FrameOpen 帧的载荷。
func DecodeOpen(payload []byte) (SpeechStreamOpen, error) {
	var open SpeechStreamOpen
	if err := json.Unmarshal(payload, &open); err != nil {
		return SpeechStreamOpen{}, fmt.Errorf("%w: decode open payload: %v", ErrInvalidFrame, err)
	}
	if (open.InputFormat == "" || open.InputFormat == "pcm") && open.SampleRate <= 0 {
		return SpeechStreamOpen{}, fmt.Errorf("%w: sample_rate must be positive, got %d", ErrInvalidFrame, open.SampleRate)
	}
	if open.InputChannels < 0 || open.OutputChannels < 0 || open.OutputRate < 0 || open.TimeoutMs < 0 {
		return SpeechStreamOpen{}, fmt.Errorf("%w: invalid stream channel, output rate or timeout", ErrInvalidFrame)
	}
	if open.InputChannels > MaxStreamChannels || open.OutputChannels > MaxStreamChannels {
		return SpeechStreamOpen{}, fmt.Errorf("%w: stream channels must be at most %d", ErrInvalidFrame, MaxStreamChannels)
	}
	if open.SampleRate > MaxStreamSampleRate || open.OutputRate > MaxStreamSampleRate {
		return SpeechStreamOpen{}, fmt.Errorf("%w: stream sample rate must be at most %d", ErrInvalidFrame, MaxStreamSampleRate)
	}
	if open.Format == "" {
		return SpeechStreamOpen{}, fmt.Errorf("%w: format must be non-empty", ErrInvalidFrame)
	}
	return open, nil
}

// DecodeError 解析 FrameError 帧的载荷。
func DecodeError(payload []byte) (ErrorResponse, error) {
	var resp ErrorResponse
	if err := json.Unmarshal(payload, &resp); err != nil {
		return ErrorResponse{}, fmt.Errorf("%w: decode error payload: %v", ErrInvalidFrame, err)
	}
	if resp.Code == "" {
		return ErrorResponse{}, fmt.Errorf("%w: error code must be non-empty", ErrInvalidFrame)
	}
	return resp, nil
}
