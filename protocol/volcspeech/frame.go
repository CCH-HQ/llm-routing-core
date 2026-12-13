// Package volcspeech 是火山引擎豆包语音 WebSocket 二进制协议的帧编解码(#1130 AU10)。流式语音识别
// (wss /api/v3/sauc/bigmodel、bigmodel_async、bigmodel_nostream)与双向流式语音合成
// (wss /api/v3/tts/bidirection)共用这种帧格式,整数一律是大端:
//
//   - 4 字节头:协议版本(高 4 位,目前只有 1)与头大小(低 4 位,乘 4 是字节数);消息类型与类型标志;
//     负载的序列化方式与压缩方式;保留字节。头大小超过 1 时多出的部分是头扩展,解码时跳过;
//   - 类型标志 0b0001 表示头之后是序号(int32),0b0010 表示最后一包(不带序号),0b0011 表示带负序号的
//     最后一包,0b0100 表示头之后是事件号(int32);
//   - 带事件号的帧,会话类事件随后是会话 ID(uint32 长度 + 字节),连接类的服务端事件(ConnectionStarted、
//     ConnectionFailed、ConnectionFinished)随后是连接 ID,客户端的 StartConnection、FinishConnection 两者都没有;
//   - 错误帧(消息类型 0b1111)随后是错误码(uint32);
//   - 最后是负载长度(uint32,压缩之后的长度)与负载。
//
// 依据:https://www.volcengine.com/docs/6561/1354869(流式语音识别的头、标志、序号与错误帧)、
// https://www.volcengine.com/docs/6561/1329505(双向流式语音合成的事件号、会话 ID 与连接 ID)。
package volcspeech

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// MessageType 是消息类型(头第 2 字节的高 4 位)。
type MessageType byte

// MessageType 取值。
const (
	// FullClientRequest 是带请求参数的客户端消息(识别的 full client request、合成的连接与会话事件、文本)。
	FullClientRequest MessageType = 0b0001
	// AudioOnlyRequest 是只带音频的客户端消息。
	AudioOnlyRequest MessageType = 0b0010
	// FullServerResponse 是带 JSON 结果的服务端消息。
	FullServerResponse MessageType = 0b1001
	// AudioOnlyResponse 是只带音频的服务端消息(合成的 TTSResponse)。
	AudioOnlyResponse MessageType = 0b1011
	// FrontEndResultServer 是服务端的前端分析/字幕辅助消息(官方协议示例 protocols_.py:FrontEndResultServer = 0b1100)。
	FrontEndResultServer MessageType = 0b1100
	// ErrorResponse 是服务端的错误消息。
	ErrorResponse MessageType = 0b1111
)

// Flags 是消息类型标志(头第 2 字节的低 4 位)。
type Flags byte

// Flags 取值。
const (
	// FlagNone 表示没有序号、不是最后一包。
	FlagNone Flags = 0b0000
	// FlagSequence 表示头之后是序号(正序号)。
	FlagSequence Flags = 0b0001
	// FlagLast 表示最后一包(不带序号)。
	FlagLast Flags = 0b0010
	// FlagLastSequence 表示带负序号的最后一包。
	FlagLastSequence Flags = 0b0011
	// FlagEvent 表示头之后是事件号。
	FlagEvent Flags = 0b0100
)

// HasSequence 报告帧带序号。
func (f Flags) HasSequence() bool { return f&0b0011 == FlagSequence || f&0b0011 == FlagLastSequence }

// IsLast 报告帧是最后一包。
func (f Flags) IsLast() bool { return f&FlagLast != 0 }

// HasEvent 报告帧带事件号。
func (f Flags) HasEvent() bool { return f&FlagEvent != 0 }

// Serialization 是负载的序列化方式。
type Serialization byte

// Serialization 取值。
const (
	// SerializationRaw 是不序列化(音频字节)。
	SerializationRaw Serialization = 0b0000
	// SerializationJSON 是 JSON。
	SerializationJSON Serialization = 0b0001
)

// Compression 是负载的压缩方式。
type Compression byte

// Compression 取值。
const (
	// CompressionNone 是不压缩。
	CompressionNone Compression = 0b0000
	// CompressionGzip 是 gzip。
	CompressionGzip Compression = 0b0001
)

// Event 是事件号(双向流式语音合成的连接、会话与数据事件)。
type Event int32

// Event 取值(https://www.volcengine.com/docs/6561/1329505 第 2.3 节)。
const (
	EventStartConnection    Event = 1
	EventFinishConnection   Event = 2
	EventConnectionStarted  Event = 50
	EventConnectionFailed   Event = 51
	EventConnectionFinished Event = 52
	EventStartSession       Event = 100
	EventCancelSession      Event = 101
	EventFinishSession      Event = 102
	EventSessionStarted     Event = 150
	EventSessionCanceled    Event = 151
	EventSessionFinished    Event = 152
	EventSessionFailed      Event = 153
	EventUsageResponse      Event = 154
	EventTaskRequest        Event = 200
	EventTTSSentenceStart   Event = 350
	EventTTSSentenceEnd     Event = 351
	EventTTSResponse        Event = 352
	EventTTSSubtitle        Event = 364
)

// hasConnectID 报告事件后面跟着连接 ID(连接类的服务端事件)。
func (e Event) hasConnectID() bool {
	return e == EventConnectionStarted || e == EventConnectionFailed || e == EventConnectionFinished
}

// hasSessionID 报告事件后面跟着会话 ID(连接类事件之外的事件)。
func (e Event) hasSessionID() bool {
	switch e {
	case EventStartConnection, EventFinishConnection, EventConnectionStarted, EventConnectionFailed, EventConnectionFinished:
		return false
	}
	return true
}

// ProtocolVersion 是协议版本(目前只有 1)。
const ProtocolVersion = 0b0001

// Message 是一帧。Payload 是解压之后的负载;编码时按 Compression 压缩。
type Message struct {
	Type          MessageType
	Flags         Flags
	Serialization Serialization
	Compression   Compression
	// Sequence 是序号(Flags 带序号时);最后一包是负数。
	Sequence int32
	// Event 是事件号(Flags 带事件号时)。
	Event Event
	// SessionID 是会话类事件的会话 ID;ConnectID 是连接类服务端事件的连接 ID。
	SessionID string
	ConnectID string
	// ErrorCode 是错误帧的错误码。
	ErrorCode uint32
	Payload   []byte
}

// ErrMalformed 表示帧不是这种二进制协议的合法帧。
var ErrMalformed = errors.New("volcspeech: malformed frame")

// MaxDecompressedPayloadBytes 是 gzip 负载解压后的最大字节数(16 MiB),防止压缩炸弹耗尽网关内存。
const MaxDecompressedPayloadBytes = 16 << 20

// Marshal 把消息编码为一帧。
func (m *Message) Marshal() ([]byte, error) {
	payload := m.Payload
	if m.Compression == CompressionGzip {
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		if _, err := w.Write(payload); err != nil {
			return nil, fmt.Errorf("volcspeech: gzip payload: %w", err)
		}
		if err := w.Close(); err != nil {
			return nil, fmt.Errorf("volcspeech: gzip payload: %w", err)
		}
		payload = buf.Bytes()
	}
	if len(payload) > math.MaxUint32 {
		return nil, fmt.Errorf("volcspeech: payload of %d bytes exceeds the uint32 size field", len(payload))
	}
	out := make([]byte, 0, 4+4+4+len(m.SessionID)+len(m.ConnectID)+4+len(payload))
	out = append(out, ProtocolVersion<<4|1, byte(m.Type)<<4|byte(m.Flags&0x0f), byte(m.Serialization)<<4|byte(m.Compression&0x0f), 0)
	if m.Type == ErrorResponse {
		out = binary.BigEndian.AppendUint32(out, m.ErrorCode)
	} else if m.Flags.HasSequence() {
		out = binary.BigEndian.AppendUint32(out, uint32(m.Sequence)) // #nosec G115 -- 序号按 int32 的补码写出,负数是最后一包
	}
	if m.Flags.HasEvent() {
		out = binary.BigEndian.AppendUint32(out, uint32(m.Event)) // #nosec G115 -- 事件号按 int32 的补码写出
		switch {
		case m.Event.hasConnectID():
			out = appendString(out, m.ConnectID)
		case m.Event.hasSessionID():
			out = appendString(out, m.SessionID)
		}
	}
	out = binary.BigEndian.AppendUint32(out, uint32(len(payload)))
	return append(out, payload...), nil
}

func appendString(out []byte, s string) []byte {
	out = binary.BigEndian.AppendUint32(out, uint32(len(s))) // #nosec G115 -- ID 是网关或上游生成的短字符串
	return append(out, s...)
}

// Parse 解码一帧。
func Parse(data []byte) (*Message, error) {
	if len(data) < 4 {
		return nil, fmt.Errorf("%w: %d bytes is shorter than the 4-byte header", ErrMalformed, len(data))
	}
	if version := data[0] >> 4; version != ProtocolVersion {
		return nil, fmt.Errorf("%w: protocol version %d", ErrMalformed, version)
	}
	headerSize := int(data[0]&0x0f) * 4
	if headerSize < 4 || len(data) < headerSize {
		return nil, fmt.Errorf("%w: header size %d", ErrMalformed, headerSize)
	}
	m := &Message{
		Type:          MessageType(data[1] >> 4),
		Flags:         Flags(data[1] & 0x0f),
		Serialization: Serialization(data[2] >> 4),
		Compression:   Compression(data[2] & 0x0f),
	}
	switch m.Type {
	case FullClientRequest, AudioOnlyRequest, FullServerResponse, AudioOnlyResponse, FrontEndResultServer, ErrorResponse:
	default:
		return nil, fmt.Errorf("%w: message type %#04b", ErrMalformed, m.Type)
	}
	r := reader{data: data[headerSize:]}
	if m.Type == ErrorResponse {
		m.ErrorCode = r.uint32()
	} else if m.Flags.HasSequence() {
		m.Sequence = int32(r.uint32()) // #nosec G115 -- 序号是 int32 的补码
	}
	if m.Flags.HasEvent() {
		m.Event = Event(int32(r.uint32())) // #nosec G115 -- 事件号是 int32 的补码
		switch {
		case m.Event.hasConnectID():
			m.ConnectID = r.string()
		case m.Event.hasSessionID():
			m.SessionID = r.string()
		}
	}
	size := r.uint32()
	payload := r.bytes(int(size))
	if r.err != nil {
		return nil, r.err
	}
	if len(r.data) > 0 {
		return nil, fmt.Errorf("%w: %d bytes after the payload", ErrMalformed, len(r.data))
	}
	if m.Compression == CompressionGzip && len(payload) > 0 {
		zr, err := gzip.NewReader(bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("%w: gzip payload: %v", ErrMalformed, err)
		}
		plain, err := io.ReadAll(io.LimitReader(zr, MaxDecompressedPayloadBytes+1))
		if err != nil {
			_ = zr.Close()
			return nil, fmt.Errorf("%w: gzip payload: %v", ErrMalformed, err)
		}
		if len(plain) > MaxDecompressedPayloadBytes {
			_ = zr.Close()
			return nil, fmt.Errorf("%w: gzip payload exceeds %d bytes", ErrMalformed, MaxDecompressedPayloadBytes)
		}
		if err := zr.Close(); err != nil {
			return nil, fmt.Errorf("%w: gzip payload: %v", ErrMalformed, err)
		}
		payload = plain
	} else {
		payload = append([]byte(nil), payload...)
	}
	m.Payload = payload
	return m, nil
}

// reader 顺序读取帧的字段;第一次越界后记下错误,之后的读取返回零值。
type reader struct {
	data []byte
	err  error
}

func (r *reader) uint32() uint32 {
	if r.err != nil {
		return 0
	}
	if len(r.data) < 4 {
		r.err = fmt.Errorf("%w: truncated before a 4-byte field", ErrMalformed)
		return 0
	}
	v := binary.BigEndian.Uint32(r.data)
	r.data = r.data[4:]
	return v
}

func (r *reader) bytes(n int) []byte {
	if r.err != nil {
		return nil
	}
	if n < 0 || len(r.data) < n {
		r.err = fmt.Errorf("%w: declared %d bytes, %d left", ErrMalformed, n, len(r.data))
		return nil
	}
	v := r.data[:n]
	r.data = r.data[n:]
	return v
}

func (r *reader) string() string {
	n := r.uint32()
	return string(r.bytes(int(n)))
}
