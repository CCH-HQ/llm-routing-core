package volcspeech

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"testing"
)

func be32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

func gz(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func join(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

func TestParseDocumentedFrames(t *testing.T) {
	request := []byte(`{"user":{"uid":"388808088185088"},"audio":{"format":"wav","rate":16000,"bits":16,"channel":1},"request":{"model_name":"bigmodel"}}`)
	gzRequest := gz(t, request)
	result := []byte(`{"audio_info":{"duration":3696},"result":{"text":"这是字节跳动， 今日头条母公司。"}}`)
	gzResult := gz(t, result)
	audio := []byte{0x01, 0x02, 0x03, 0x04}
	gzAudio := gz(t, audio)
	cases := []struct {
		name string

		source string
		frame  []byte
		want   Message
		gzip   bool
	}{
		{

			name: "full client request without sequence", source: "https://www.volcengine.com/docs/6561/1354869",
			frame: join([]byte{0x11, 0x10, 0x11, 0x00}, be32(uint32(len(gzRequest))), gzRequest),
			want:  Message{Type: FullClientRequest, Flags: FlagNone, Serialization: SerializationJSON, Compression: CompressionGzip, Payload: request},
			gzip:  true,
		},
		{

			name: "full client request with sequence 1", source: "https://www.volcengine.com/docs/6561/1354869",
			frame: join([]byte{0x11, 0x11, 0x11, 0x00}, be32(1), be32(uint32(len(gzRequest))), gzRequest),
			want:  Message{Type: FullClientRequest, Flags: FlagSequence, Serialization: SerializationJSON, Compression: CompressionGzip, Sequence: 1, Payload: request},
			gzip:  true,
		},
		{

			name: "full server response sequence 1", source: "https://www.volcengine.com/docs/6561/1354869",
			frame: join([]byte{0x11, 0x91, 0x11, 0x00}, be32(1), be32(uint32(len(gzResult))), gzResult),
			want:  Message{Type: FullServerResponse, Flags: FlagSequence, Serialization: SerializationJSON, Compression: CompressionGzip, Sequence: 1, Payload: result},
			gzip:  true,
		},
		{

			name: "audio only request sequence 2", source: "https://www.volcengine.com/docs/6561/1354869",
			frame: join([]byte{0x11, 0x21, 0x01, 0x00}, be32(2), be32(uint32(len(gzAudio))), gzAudio),
			want:  Message{Type: AudioOnlyRequest, Flags: FlagSequence, Serialization: SerializationRaw, Compression: CompressionGzip, Sequence: 2, Payload: audio},
			gzip:  true,
		},
		{

			name: "last audio without sequence", source: "https://www.volcengine.com/docs/6561/1354869",
			frame: join([]byte{0x11, 0x22, 0x01, 0x00}, be32(uint32(len(gzAudio))), gzAudio),
			want:  Message{Type: AudioOnlyRequest, Flags: FlagLast, Serialization: SerializationRaw, Compression: CompressionGzip, Payload: audio},
			gzip:  true,
		},
		{

			name: "last audio with negative sequence", source: "https://www.volcengine.com/docs/6561/1354869",
			frame: join([]byte{0x11, 0x23, 0x01, 0x00}, []byte{0xff, 0xff, 0xff, 0xfd}, be32(uint32(len(gzAudio))), gzAudio),
			want:  Message{Type: AudioOnlyRequest, Flags: FlagLastSequence, Serialization: SerializationRaw, Compression: CompressionGzip, Sequence: -3, Payload: audio},
			gzip:  true,
		},
		{

			name: "final server response", source: "https://www.volcengine.com/docs/6561/1354869",
			frame: join([]byte{0x11, 0x93, 0x11, 0x00}, []byte{0xff, 0xff, 0xff, 0xfd}, be32(uint32(len(gzResult))), gzResult),
			want:  Message{Type: FullServerResponse, Flags: FlagLastSequence, Serialization: SerializationJSON, Compression: CompressionGzip, Sequence: -3, Payload: result},
			gzip:  true,
		},
		{

			name: "error frame", source: "https://www.volcengine.com/docs/6561/1354869",
			frame: join([]byte{0x11, 0xf0, 0x10, 0x00}, be32(45000001), be32(32), []byte(`{"error":"invalid audio format"}`)),
			want:  Message{Type: ErrorResponse, Serialization: SerializationJSON, ErrorCode: 45000001, Payload: []byte(`{"error":"invalid audio format"}`)},
		},
		{

			name: "StartConnection", source: "https://www.volcengine.com/docs/6561/1329505",
			frame: join([]byte{0x11, 0x14, 0x10, 0x00}, be32(1), be32(2), []byte(`{}`)),
			want:  Message{Type: FullClientRequest, Flags: FlagEvent, Serialization: SerializationJSON, Event: EventStartConnection, Payload: []byte(`{}`)},
		},
		{

			name: "ConnectionStarted", source: "https://www.volcengine.com/docs/6561/1329505",
			frame: join([]byte{0x11, 0x94, 0x10, 0x00}, be32(50), be32(7), []byte("bxnweiu"), be32(2), []byte(`{}`)),
			want:  Message{Type: FullServerResponse, Flags: FlagEvent, Serialization: SerializationJSON, Event: EventConnectionStarted, ConnectID: "bxnweiu", Payload: []byte(`{}`)},
		},
		{

			name: "StartSession", source: "https://www.volcengine.com/docs/6561/1329505",
			frame: join([]byte{0x11, 0x14, 0x10, 0x00}, be32(100), be32(13), []byte("nxckjoejnkegf"), be32(uint32(len(`{"event":100}`))), []byte(`{"event":100}`)),
			want:  Message{Type: FullClientRequest, Flags: FlagEvent, Serialization: SerializationJSON, Event: EventStartSession, SessionID: "nxckjoejnkegf", Payload: []byte(`{"event":100}`)},
		},
		{

			name: "TTSResponse audio", source: "https://www.volcengine.com/docs/6561/1329505",
			frame: join([]byte{0x11, 0xb4, 0x00, 0x00}, be32(352), be32(13), []byte("nxckjoejnkegf"), be32(4), audio),
			want:  Message{Type: AudioOnlyResponse, Flags: FlagEvent, Serialization: SerializationRaw, Event: EventTTSResponse, SessionID: "nxckjoejnkegf", Payload: audio},
		},
		{

			name: "SessionFinished", source: "https://www.volcengine.com/docs/6561/1329505",
			frame: join([]byte{0x11, 0x94, 0x10, 0x00}, be32(152), be32(13), []byte("nxckjoejnkegf"),
				be32(uint32(len(`{"status_code":20000000,"message":"ok","usage":{"text_words":4}}`))), []byte(`{"status_code":20000000,"message":"ok","usage":{"text_words":4}}`)),
			want: Message{Type: FullServerResponse, Flags: FlagEvent, Serialization: SerializationJSON, Event: EventSessionFinished, SessionID: "nxckjoejnkegf",
				Payload: []byte(`{"status_code":20000000,"message":"ok","usage":{"text_words":4}}`)},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.frame)
			if err != nil {
				t.Fatalf("Parse (%s): %v", tc.source, err)
			}
			assertMessage(t, got, &tc.want)
			again, err := got.Marshal()
			if err != nil {
				t.Fatal(err)
			}
			if !tc.gzip && !bytes.Equal(again, tc.frame) {
				t.Fatalf("re-encoded frame\n got % x\nwant % x", again, tc.frame)
			}
			back, err := Parse(again)
			if err != nil {
				t.Fatal(err)
			}
			assertMessage(t, back, &tc.want)
		})
	}
}

func assertMessage(t *testing.T, got, want *Message) {
	t.Helper()
	if got.Type != want.Type || got.Flags != want.Flags || got.Serialization != want.Serialization || got.Compression != want.Compression ||
		got.Sequence != want.Sequence || got.Event != want.Event || got.SessionID != want.SessionID || got.ConnectID != want.ConnectID ||
		got.ErrorCode != want.ErrorCode || !bytes.Equal(got.Payload, want.Payload) {
		t.Fatalf("message\n got %+v (payload %q)\nwant %+v (payload %q)", *got, got.Payload, *want, want.Payload)
	}
}

func TestFlags(t *testing.T) {
	for _, tc := range []struct {
		flags          Flags
		seq, last, evt bool
	}{
		{FlagNone, false, false, false},
		{FlagSequence, true, false, false},
		{FlagLast, false, true, false},
		{FlagLastSequence, true, true, false},
		{FlagEvent, false, false, true},
	} {
		if tc.flags.HasSequence() != tc.seq || tc.flags.IsLast() != tc.last || tc.flags.HasEvent() != tc.evt {
			t.Fatalf("flags %#04b: sequence=%v last=%v event=%v", tc.flags, tc.flags.HasSequence(), tc.flags.IsLast(), tc.flags.HasEvent())
		}
	}
}

func TestParseSkipsHeaderExtension(t *testing.T) {
	frame := join([]byte{0x12, 0x10, 0x10, 0x00}, []byte{0xaa, 0xbb, 0xcc, 0xdd}, be32(2), []byte(`{}`))
	got, err := Parse(frame)
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != FullClientRequest || string(got.Payload) != `{}` {
		t.Fatalf("got %+v", got)
	}
}

func TestParseRejectsMalformedFrames(t *testing.T) {
	for name, frame := range map[string][]byte{
		"short header":     {0x11, 0x10},
		"version 2":        join([]byte{0x21, 0x10, 0x10, 0x00}, be32(0)),
		"unknown type":     join([]byte{0x11, 0x30, 0x10, 0x00}, be32(0)),
		"truncated size":   {0x11, 0x10, 0x10, 0x00, 0x00, 0x00},
		"payload too long": join([]byte{0x11, 0x10, 0x10, 0x00}, be32(10), []byte(`{}`)),
		"trailing bytes":   join([]byte{0x11, 0x10, 0x10, 0x00}, be32(2), []byte(`{}x`)),
		"bad gzip":         join([]byte{0x11, 0x10, 0x11, 0x00}, be32(3), []byte("abc")),
		"truncated id":     join([]byte{0x11, 0x14, 0x10, 0x00}, be32(100), be32(40), []byte("abc")),
	} {
		if _, err := Parse(frame); !errors.Is(err, ErrMalformed) {
			t.Fatalf("%s: err = %v, want ErrMalformed", name, err)
		}
	}
}

func TestParseRejectsGzipBomb(t *testing.T) {
	oversized := make([]byte, MaxDecompressedPayloadBytes+1024)
	compressed := gz(t, oversized)
	frame := join([]byte{0x11, 0x10, 0x11, 0x00}, be32(uint32(len(compressed))), compressed)
	if _, err := Parse(frame); !errors.Is(err, ErrMalformed) {
		t.Fatalf("gzip bomb Parse err = %v, want ErrMalformed", err)
	}
}
