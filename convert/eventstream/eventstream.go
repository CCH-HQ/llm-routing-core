// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package eventstream provides eventstream primitives.
package eventstream

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
)

const (
	ContentType = "application/vnd.amazon.eventstream"

	preludeLen    = 12
	trailerCRCLen = 4
	minMessageLen = preludeLen + trailerCRCLen

	SpecMaxHeadersBytes = 131072
	SpecMaxPayloadBytes = 25165824
	DefaultMaxFrameSize = preludeLen + SpecMaxHeadersBytes + SpecMaxPayloadBytes + trailerCRCLen
)

type HeaderValueType uint8

const (
	TypeBoolTrue  HeaderValueType = 0
	TypeBoolFalse HeaderValueType = 1
	TypeByte      HeaderValueType = 2
	TypeInt16     HeaderValueType = 3
	TypeInt32     HeaderValueType = 4
	TypeInt64     HeaderValueType = 5
	TypeByteArray HeaderValueType = 6
	TypeString    HeaderValueType = 7
	TypeTimestamp HeaderValueType = 8
	TypeUUID      HeaderValueType = 9
)

const (
	HeaderMessageType   = ":message-type"
	HeaderEventType     = ":event-type"
	HeaderExceptionType = ":exception-type"
	HeaderErrorCode     = ":error-code"
	HeaderErrorMessage  = ":error-message"
	HeaderContentType   = ":content-type"
)

const (
	MessageTypeEvent     = "event"
	MessageTypeException = "exception"
	MessageTypeError     = "error"
)

var (
	// ErrTruncatedMessage indicates truncated message.
	ErrTruncatedMessage = errors.New("eventstream: truncated message")
	// ErrChecksumMismatch indicates checksum mismatch.
	ErrChecksumMismatch = errors.New("eventstream: CRC32 checksum mismatch")
	// ErrMalformedHeader indicates malformed header.
	ErrMalformedHeader = errors.New("eventstream: malformed frame or header")
	// ErrMessageTooLarge indicates message too large.
	ErrMessageTooLarge = errors.New("eventstream: message exceeds max size")
)

type Header struct {
	Name  string
	Type  HeaderValueType
	Int   int64 // TypeByte / TypeInt16 / TypeInt32 / TypeInt64 / TypeTimestamp
	Bytes []byte
	Str   string // TypeString
}

// StringHeader handles string header.
func StringHeader(name, value string) Header {
	return Header{Name: name, Type: TypeString, Str: value}
}

type Message struct {
	Headers []Header
	Payload []byte
	Raw     []byte
}

// HeaderString handles header string.
func (m *Message) HeaderString(name string) string {
	if m == nil {
		return ""
	}
	for i := range m.Headers {
		if m.Headers[i].Name == name && m.Headers[i].Type == TypeString {
			return m.Headers[i].Str
		}
	}
	return ""
}

// Encode handles encode.
func Encode(headers []Header, payload []byte) ([]byte, error) {
	var hbuf bytes.Buffer
	seen := make(map[string]struct{}, len(headers))
	for i := range headers {
		h := &headers[i]
		if len(h.Name) == 0 || len(h.Name) > 255 {
			return nil, fmt.Errorf("%w: header name length %d outside 1..255", ErrMalformedHeader, len(h.Name))
		}
		if _, dup := seen[h.Name]; dup {
			return nil, fmt.Errorf("%w: duplicate header %q", ErrMalformedHeader, h.Name)
		}
		seen[h.Name] = struct{}{}
		hbuf.WriteByte(byte(len(h.Name)))
		hbuf.WriteString(h.Name)
		hbuf.WriteByte(byte(h.Type))
		switch h.Type {
		case TypeBoolTrue, TypeBoolFalse:
		case TypeByte:
			hbuf.WriteByte(byte(h.Int))
		case TypeInt16:
			var b [2]byte
			binary.BigEndian.PutUint16(b[:], uint16(h.Int))
			hbuf.Write(b[:])
		case TypeInt32:
			var b [4]byte
			binary.BigEndian.PutUint32(b[:], uint32(h.Int))
			hbuf.Write(b[:])
		case TypeInt64, TypeTimestamp:
			var b [8]byte
			binary.BigEndian.PutUint64(b[:], uint64(h.Int))
			hbuf.Write(b[:])
		case TypeByteArray:
			if len(h.Bytes) > 65535 {
				return nil, fmt.Errorf("%w: byte_array header %q exceeds 65535 bytes", ErrMalformedHeader, h.Name)
			}
			var b [2]byte
			binary.BigEndian.PutUint16(b[:], uint16(len(h.Bytes)))
			hbuf.Write(b[:])
			hbuf.Write(h.Bytes)
		case TypeString:
			if len(h.Str) > 65535 {
				return nil, fmt.Errorf("%w: string header %q exceeds 65535 bytes", ErrMalformedHeader, h.Name)
			}
			var b [2]byte
			binary.BigEndian.PutUint16(b[:], uint16(len(h.Str)))
			hbuf.Write(b[:])
			hbuf.WriteString(h.Str)
		case TypeUUID:
			if len(h.Bytes) != 16 {
				return nil, fmt.Errorf("%w: uuid header %q must be 16 bytes, got %d", ErrMalformedHeader, h.Name, len(h.Bytes))
			}
			hbuf.Write(h.Bytes)
		default:
			return nil, fmt.Errorf("%w: unknown header type %d", ErrMalformedHeader, h.Type)
		}
	}
	headersBytes := hbuf.Bytes()
	totalLen := preludeLen + len(headersBytes) + len(payload) + trailerCRCLen
	out := make([]byte, totalLen)
	binary.BigEndian.PutUint32(out[0:4], uint32(totalLen))
	binary.BigEndian.PutUint32(out[4:8], uint32(len(headersBytes)))
	binary.BigEndian.PutUint32(out[8:12], crc32.ChecksumIEEE(out[0:8]))
	copy(out[preludeLen:], headersBytes)
	copy(out[preludeLen+len(headersBytes):], payload)
	msgCRC := crc32.ChecksumIEEE(out[:totalLen-trailerCRCLen])
	binary.BigEndian.PutUint32(out[totalLen-trailerCRCLen:], msgCRC)
	return out, nil
}

// EncodeEvent encodes event into wire format.
func EncodeEvent(eventType, contentType string, payload []byte) ([]byte, error) {
	headers := make([]Header, 0, 3)
	headers = append(headers,
		StringHeader(HeaderMessageType, MessageTypeEvent),
		StringHeader(HeaderEventType, eventType),
	)
	if contentType != "" {
		headers = append(headers, StringHeader(HeaderContentType, contentType))
	}
	return Encode(headers, payload)
}

// EncodeException encodes exception into wire format.
func EncodeException(exceptionType, contentType string, payload []byte) ([]byte, error) {
	headers := make([]Header, 0, 3)
	headers = append(headers,
		StringHeader(HeaderMessageType, MessageTypeException),
		StringHeader(HeaderExceptionType, exceptionType),
	)
	if contentType != "" {
		headers = append(headers, StringHeader(HeaderContentType, contentType))
	}
	return Encode(headers, payload)
}

// ReadMessage handles read message.
func ReadMessage(r io.Reader, maxMessageBytes int) (*Message, error) {
	if maxMessageBytes <= 0 {
		maxMessageBytes = DefaultMaxFrameSize
	}
	var prelude [preludeLen]byte
	n, err := io.ReadFull(r, prelude[:])
	if err != nil {
		if errors.Is(err, io.EOF) && n == 0 {
			return nil, io.EOF
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, fmt.Errorf("%w: read %d of %d prelude bytes", ErrTruncatedMessage, n, preludeLen)
		}
		return nil, err
	}
	totalLen := binary.BigEndian.Uint32(prelude[0:4])
	headersLen := binary.BigEndian.Uint32(prelude[4:8])
	wantPreludeCRC := binary.BigEndian.Uint32(prelude[8:12])
	if gotPreludeCRC := crc32.ChecksumIEEE(prelude[0:8]); gotPreludeCRC != wantPreludeCRC {
		return nil, fmt.Errorf("%w: prelude CRC got 0x%08x, want 0x%08x", ErrChecksumMismatch, gotPreludeCRC, wantPreludeCRC)
	}
	if totalLen < minMessageLen || uint64(headersLen)+minMessageLen > uint64(totalLen) {
		return nil, fmt.Errorf("%w: total_length=%d headers_length=%d", ErrMalformedHeader, totalLen, headersLen)
	}
	if int64(totalLen) > int64(maxMessageBytes) {
		return nil, fmt.Errorf("%w: %d > %d", ErrMessageTooLarge, totalLen, maxMessageBytes)
	}
	raw := make([]byte, int(totalLen))
	copy(raw[:preludeLen], prelude[:])
	if _, err := io.ReadFull(r, raw[preludeLen:]); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, fmt.Errorf("%w: incomplete body of %d-byte frame", ErrTruncatedMessage, totalLen)
		}
		return nil, err
	}
	bodyEnd := int(totalLen) - trailerCRCLen
	wantMsgCRC := binary.BigEndian.Uint32(raw[bodyEnd:])
	if gotMsgCRC := crc32.ChecksumIEEE(raw[:bodyEnd]); gotMsgCRC != wantMsgCRC {
		return nil, fmt.Errorf("%w: message CRC got 0x%08x, want 0x%08x", ErrChecksumMismatch, gotMsgCRC, wantMsgCRC)
	}
	headersEnd := preludeLen + int(headersLen)
	headers, err := decodeHeaders(raw[preludeLen:headersEnd])
	if err != nil {
		return nil, err
	}
	payload := make([]byte, bodyEnd-headersEnd)
	copy(payload, raw[headersEnd:bodyEnd])
	return &Message{Headers: headers, Payload: payload, Raw: raw}, nil
}

// DecodeBytes decodes bytes from wire format.
func DecodeBytes(frame []byte) (*Message, error) {
	r := bytes.NewReader(frame)
	msg, err := ReadMessage(r, len(frame))
	if err != nil {
		return nil, err
	}
	if r.Len() != 0 {
		return nil, fmt.Errorf("%w: %d trailing bytes after frame", ErrMalformedHeader, r.Len())
	}
	return msg, nil
}

func decodeHeaders(b []byte) ([]Header, error) {
	var headers []Header
	seen := map[string]struct{}{}
	pos := 0
	for pos < len(b) {
		nameLen := int(b[pos])
		pos++
		if nameLen == 0 || pos+nameLen+1 > len(b) {
			return nil, fmt.Errorf("%w: truncated header name at offset %d", ErrMalformedHeader, pos-1)
		}
		name := string(b[pos : pos+nameLen])
		pos += nameLen
		if _, dup := seen[name]; dup {
			return nil, fmt.Errorf("%w: duplicate header %q", ErrMalformedHeader, name)
		}
		seen[name] = struct{}{}
		vtype := HeaderValueType(b[pos])
		pos++
		h := Header{Name: name, Type: vtype}
		switch vtype {
		case TypeBoolTrue:
			h.Int = 1
		case TypeBoolFalse:
			h.Int = 0
		case TypeByte:
			if pos+1 > len(b) {
				return nil, fmt.Errorf("%w: truncated byte header %q", ErrMalformedHeader, name)
			}
			h.Int = int64(int8(b[pos]))
			pos++
		case TypeInt16:
			if pos+2 > len(b) {
				return nil, fmt.Errorf("%w: truncated int16 header %q", ErrMalformedHeader, name)
			}
			h.Int = int64(int16(binary.BigEndian.Uint16(b[pos : pos+2])))
			pos += 2
		case TypeInt32:
			if pos+4 > len(b) {
				return nil, fmt.Errorf("%w: truncated int32 header %q", ErrMalformedHeader, name)
			}
			h.Int = int64(int32(binary.BigEndian.Uint32(b[pos : pos+4])))
			pos += 4
		case TypeInt64, TypeTimestamp:
			if pos+8 > len(b) {
				return nil, fmt.Errorf("%w: truncated int64/timestamp header %q", ErrMalformedHeader, name)
			}
			h.Int = int64(binary.BigEndian.Uint64(b[pos : pos+8]))
			pos += 8
		case TypeByteArray:
			if pos+2 > len(b) {
				return nil, fmt.Errorf("%w: truncated byte_array length on %q", ErrMalformedHeader, name)
			}
			vlen := int(binary.BigEndian.Uint16(b[pos : pos+2]))
			pos += 2
			if pos+vlen > len(b) {
				return nil, fmt.Errorf("%w: truncated byte_array value on %q", ErrMalformedHeader, name)
			}
			val := make([]byte, vlen)
			copy(val, b[pos:pos+vlen])
			h.Bytes = val
			pos += vlen
		case TypeString:
			if pos+2 > len(b) {
				return nil, fmt.Errorf("%w: truncated string length on %q", ErrMalformedHeader, name)
			}
			vlen := int(binary.BigEndian.Uint16(b[pos : pos+2]))
			pos += 2
			if pos+vlen > len(b) {
				return nil, fmt.Errorf("%w: truncated string value on %q", ErrMalformedHeader, name)
			}
			h.Str = string(b[pos : pos+vlen])
			pos += vlen
		case TypeUUID:
			if pos+16 > len(b) {
				return nil, fmt.Errorf("%w: truncated uuid header %q", ErrMalformedHeader, name)
			}
			val := make([]byte, 16)
			copy(val, b[pos:pos+16])
			h.Bytes = val
			pos += 16
		default:
			return nil, fmt.Errorf("%w: unknown header value type %d on %q", ErrMalformedHeader, vtype, name)
		}
		headers = append(headers, h)
	}
	return headers, nil
}
