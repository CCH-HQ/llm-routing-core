// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package eventstream

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"testing"

	"pgregory.net/rapid"
)

func TestEventStreamAllHeaderTypesRoundTrip(t *testing.T) {
	uuid := []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f, 0x10}
	headers := []Header{
		{Name: "h-true", Type: TypeBoolTrue},
		{Name: "h-false", Type: TypeBoolFalse},
		{Name: "h-byte", Type: TypeByte, Int: -42},
		{Name: "h-i16", Type: TypeInt16, Int: -12345},
		{Name: "h-i32", Type: TypeInt32, Int: 987654321},
		{Name: "h-i64", Type: TypeInt64, Int: -9000000000000},
		{Name: "h-bytes", Type: TypeByteArray, Bytes: []byte{0xde, 0xad, 0xbe, 0xef}},
		StringHeader(HeaderMessageType, MessageTypeEvent),
		StringHeader(HeaderEventType, "contentBlockDelta"),
		StringHeader(HeaderContentType, "application/json"),
		{Name: ":date", Type: TypeTimestamp, Int: 1731542400123},
		{Name: "h-uuid", Type: TypeUUID, Bytes: uuid},
	}
	payload := []byte(`{"contentBlockIndex":0,"delta":{"text":"Hello, Bedrock!"}}`)
	frame, err := Encode(headers, payload)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	msg, err := DecodeBytes(frame)
	if err != nil {
		t.Fatalf("DecodeBytes: %v", err)
	}
	if msg.HeaderString(HeaderEventType) != "contentBlockDelta" || !bytes.Equal(msg.Payload, payload) {
		t.Fatalf("unexpected decoded message: %+v", msg)
	}
	if len(msg.Headers) != len(headers) {
		t.Fatalf("headers len = %d, want %d", len(msg.Headers), len(headers))
	}
	if msg.Headers[2].Int != -42 || msg.Headers[3].Int != -12345 || msg.Headers[4].Int != 987654321 || msg.Headers[5].Int != -9000000000000 {
		t.Fatalf("integer headers mismatch: %+v", msg.Headers)
	}
	if !bytes.Equal(msg.Headers[11].Bytes, uuid) {
		t.Fatalf("uuid mismatch: %x", msg.Headers[11].Bytes)
	}
}

func TestEventStreamDetectsCorruptionAndTruncation(t *testing.T) {
	frame, err := EncodeEvent("messageStop", "application/json", []byte(`{"stopReason":"end_turn"}`))
	if err != nil {
		t.Fatal(err)
	}

	badPrelude := append([]byte(nil), frame...)
	badPrelude[3] ^= 0x01
	if _, err := ReadMessage(bytes.NewReader(badPrelude), 0); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("prelude corruption err = %v, want ErrChecksumMismatch", err)
	}

	badMsg := append([]byte(nil), frame...)
	badMsg[len(badMsg)-5] ^= 0xff
	if _, err := ReadMessage(bytes.NewReader(badMsg), 0); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("payload corruption err = %v, want ErrChecksumMismatch", err)
	}

	for _, cut := range []int{1, 11, 12, len(frame) - 1} {
		if _, err := ReadMessage(bytes.NewReader(frame[:cut]), 0); !errors.Is(err, ErrTruncatedMessage) {
			t.Fatalf("cut=%d err = %v, want ErrTruncatedMessage", cut, err)
		}
	}

	if _, err := Encode([]Header{StringHeader("x", "1"), StringHeader("x", "2")}, nil); !errors.Is(err, ErrMalformedHeader) {
		t.Fatalf("duplicate header err = %v, want ErrMalformedHeader", err)
	}

	if _, err := ReadMessage(bytes.NewReader(frame), 32); !errors.Is(err, ErrMessageTooLarge) {
		t.Fatalf("size limit err = %v, want ErrMessageTooLarge", err)
	}
}

func TestPropertyEventStreamSequenceRoundTrip(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		count := rapid.IntRange(1, 8).Draw(rt, "count")
		var streamBuf bytes.Buffer
		type wantItem struct {
			msgType string
			evType  string
			payload []byte
		}
		want := make([]wantItem, count)
		for i := range count {
			isExc := rapid.Bool().Draw(rt, fmt.Sprintf("exc_%d", i))
			name := rapid.SampledFrom([]string{"messageStart", "contentBlockStart", "contentBlockDelta", "contentBlockStop", "messageStop", "metadata", "throttlingException"}).Draw(rt, fmt.Sprintf("name_%d", i))
			body := []byte(rapid.StringMatching(`^\{[a-zA-Z0-9_":, ]{0,80}\}$`).Draw(rt, fmt.Sprintf("body_%d", i)))
			var raw []byte
			var err error
			if isExc {
				raw, err = EncodeException(name, "application/json", body)
				want[i] = wantItem{MessageTypeException, name, body}
			} else {
				raw, err = EncodeEvent(name, "application/json", body)
				want[i] = wantItem{MessageTypeEvent, name, body}
			}
			if err != nil {
				rt.Fatalf("encode %d: %v", i, err)
			}
			streamBuf.Write(raw)
		}
		r := bytes.NewReader(streamBuf.Bytes())
		for i, w := range want {
			msg, err := ReadMessage(r, 0)
			if err != nil {
				rt.Fatalf("read %d: %v", i, err)
			}
			if got := msg.HeaderString(HeaderMessageType); got != w.msgType {
				rt.Fatalf("frame %d message-type = %q, want %q", i, got, w.msgType)
			}
			key := HeaderEventType
			if w.msgType == MessageTypeException {
				key = HeaderExceptionType
			}
			if got := msg.HeaderString(key); got != w.evType {
				rt.Fatalf("frame %d type = %q, want %q", i, got, w.evType)
			}
			if !bytes.Equal(msg.Payload, w.payload) {
				rt.Fatalf("frame %d payload = %q, want %q", i, msg.Payload, w.payload)
			}
		}
		if _, err := ReadMessage(r, 0); !errors.Is(err, io.EOF) {
			rt.Fatalf("trailing read err = %v, want io.EOF", err)
		}
	})
}
