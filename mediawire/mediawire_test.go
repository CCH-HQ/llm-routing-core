// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediawire_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"reflect"
	"sync"
	"testing"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/imageinput"
	"github.com/CCH-HQ/llm-routing-core/mediawire"
)

func TestInputRefValidation(t *testing.T) {
	valid := []mediawire.InputRef{
		{Root: mediawire.RootScratch, Path: "request-body/req-1.bin", Offset: 128, Length: 4096, Encoding: mediawire.EncodingBase64},
		{Root: mediawire.RootScratch, Path: "request-body/req-2.bin", Offset: 0, Length: 1024, Encoding: mediawire.EncodingJSONBase64},
		{Root: mediawire.RootNode, Path: "task-spool/out.mp4", Encoding: mediawire.EncodingRaw},
		{Root: mediawire.RootTaskResults, Path: "org-1/res.png"},
		{Path: "/var/cache/cchp/media-spool/a.jpg", Encoding: mediawire.EncodingRaw},
		{Stream: true, Length: 8192, Encoding: mediawire.EncodingBase64},
		{Stream: true, Encoding: mediawire.EncodingRaw},
	}
	for i, ref := range valid {
		if err := ref.Validate(); err != nil {
			t.Errorf("valid[%d] %+v unexpected err: %v", i, ref, err)
		}
	}

	invalid := []mediawire.InputRef{
		{Path: ""},
		{Root: "unknown", Path: "a.bin"},
		{Root: mediawire.RootScratch, Path: "/abs/path.bin"},
		{Root: mediawire.RootScratch, Path: "../etc/passwd"},
		{Root: mediawire.RootScratch, Path: "a/../../b"},
		{Path: "a\\b.png"},
		{Path: "a\x00b.png"},
		{Path: "a.bin", Offset: -1, Length: 10},
		{Path: "a.bin", Offset: 10, Length: 0},
		{Path: "a.bin", Length: -5},
		{Path: "a.bin", Encoding: "hex"},
		{Stream: true, Path: "a.bin"},
		{Stream: true, Root: mediawire.RootScratch},
		{Stream: true, Offset: 10, Length: 20},
		{Root: mediawire.RootScratch, Path: "request-body/a.bin", Offset: 1, Length: math.MaxInt64},
	}
	for i, ref := range invalid {
		if err := ref.Validate(); err == nil {
			t.Errorf("invalid[%d] %+v succeeded, want error", i, ref)
		}
	}
}

func TestMetaHeaderAndWireTypesRoundTrip(t *testing.T) {
	cond := imageinput.Condition{
		Enabled:              true,
		Formats:              []string{"image/jpeg", "image/png"},
		Animated:             catgen.ImageInputAnimatedFirstFrame,
		Sources:              []catgen.ImageInputSource{catgen.ImageInputSourceBase64},
		MaxImageBytes:        10 << 20,
		ImageBytesMeasure:    catgen.ImageInputBytesMeasureBase64,
		MaxWidth:             8000,
		MaxHeight:            8000,
		EffectiveMaxLongEdge: 1568,
		EffectiveMaxPixels:   1229312,
		Compress:             imageinput.DefaultSettings().Compress,
		Transcode:            imageinput.DefaultSettings().Transcode,
		Resize:               imageinput.DefaultSettings().Resize,
		AspectPad:            imageinput.DefaultSettings().AspectPad,
		Merge:                imageinput.DefaultSettings().Merge,
	}

	prepReq := mediawire.ImagePrepareRequest{
		Input:               mediawire.InputRef{Stream: true, Length: 12345, Encoding: mediawire.EncodingJSONBase64},
		Condition:           cond,
		DeclaredMediaType:   "image/png",
		Source:              catgen.ImageInputSourceBase64,
		CoordinateSensitive: true,
		OversizedImage:      "error",
		TotalImages:         5,
		MaxSourcePixels:     400_000_000,
		OutputPath:          "job-123.b64",
		MaxOutputBytes:      16 << 20,
		TimeoutMs:           30000,
	}

	hdr, err := mediawire.EncodeMetaHeader(prepReq)
	if err != nil {
		t.Fatalf("EncodeMetaHeader err: %v", err)
	}
	var gotPrep mediawire.ImagePrepareRequest
	if err := mediawire.DecodeMetaHeader(hdr, &gotPrep); err != nil {
		t.Fatalf("DecodeMetaHeader err: %v", err)
	}
	if !reflect.DeepEqual(gotPrep, prepReq) {
		t.Fatalf("ImagePrepareRequest round-trip mismatch:\n got: %+v\nwant: %+v", gotPrep, prepReq)
	}

	// 验证所有 media.sock 与 vips.sock 关键消息类型 JSON 往返。
	w := int64(1920)
	h := int64(1080)
	dur := int64(5432)
	fps := int64(30)
	sr := int64(48000)
	ch := int64(2)

	roundTrip := func(name string, in any, out any) {
		t.Helper()
		b, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("%s marshal: %v", name, err)
		}
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("%s unmarshal: %v", name, err)
		}
		got := reflect.ValueOf(out).Elem().Interface()
		if !reflect.DeepEqual(got, in) {
			t.Fatalf("%s round-trip mismatch:\n got: %+v\nwant: %+v", name, got, in)
		}
	}

	roundTrip("AudioDurationRequest",
		mediawire.AudioDurationRequest{Input: mediawire.InputRef{Root: mediawire.RootScratch, Path: "a.wav"}, PCM: true, SampleRate: 24000, TimeoutMs: 15000},
		new(mediawire.AudioDurationRequest))
	roundTrip("FileProbeResponse",
		mediawire.FileProbeResponse{Format: "mov,mp4,m4a,3gp,3g2,mj2", Width: &w, Height: &h, DurationMillis: &dur, FPS: &fps, HasVideo: true, HasAudio: true, VideoCodec: "h264", AudioCodec: "aac", SampleRate: &sr, Channels: &ch},
		new(mediawire.FileProbeResponse))
	roundTrip("AudioTranscodeRequest",
		mediawire.AudioTranscodeRequest{
			Input:          mediawire.InputRef{Stream: true, Length: 4096},
			From:           mediawire.SpeechAudioSpec{Format: "pcm", SampleRate: 24000},
			To:             mediawire.SpeechAudioSpec{Format: "mp3"},
			OutputPath:     "audio-1.mp3",
			MaxOutputBytes: 64 << 20,
		},
		new(mediawire.AudioTranscodeRequest))
	roundTrip("PreviewWaveformResponse",
		mediawire.PreviewWaveformResponse{Peaks: []float64{0.125, 0.5, 0.875}, OutputPath: "wave-1.json", OutputBytes: 64, SHA256: "abc"},
		new(mediawire.PreviewWaveformResponse))
	roundTrip("MediaInfoResponse",
		mediawire.MediaInfoResponse{
			Version:        "1.0.16",
			FFmpegVersion:  "7.1.5",
			FFprobeVersion: "7.1.5",
			Capabilities: map[mediawire.Capability]mediawire.CapabilityStatus{
				mediawire.CapabilityAudio: {Available: true},
				mediawire.CapabilityVideo: {Available: false, Reason: "ffmpeg missing"},
			},
			MaxConcurrency: 8,
			Inflight:       2,
			QueueLength:    1,
		},
		new(mediawire.MediaInfoResponse))
	roundTrip("ImageComposeRequest",
		mediawire.ImageComposeRequest{
			Members: []mediawire.ImageComposeMember{
				{Input: mediawire.InputRef{Root: mediawire.RootScratch, Path: "request-body/r1", Offset: 10, Length: 500, Encoding: mediawire.EncodingBase64}, Order: 1},
				{Input: mediawire.InputRef{Root: mediawire.RootScratch, Path: "request-body/r1", Offset: 600, Length: 500, Encoding: mediawire.EncodingJSONBase64}, Order: 2},
			},
			Cols: 2, Rows: 1, CellWidth: 554, CellHeight: 554, LabelFontSize: 33,
			OutputFormat: "image/jpeg", Quality: 85, TargetBytes: 7864320,
			OutputPath: "merge-1.b64", MaxOutputBytes: 10 << 20,
		},
		new(mediawire.ImageComposeRequest))
	roundTrip("VipsInfoResponse",
		mediawire.VipsInfoResponse{
			Version:           "1.0.16",
			LibvipsVersion:    "8.16.1",
			Arch:              "amd64",
			AlgorithmVersion:  "1",
			EngineVersion:     "1.0.16+8.16.1+amd64+1",
			Capabilities:      map[mediawire.Capability]mediawire.CapabilityStatus{mediawire.CapabilityImage: {Available: true}},
			ReadFormats:       []string{"image/jpeg", "image/png", "image/webp", "image/gif", "image/heic", "image/avif", "image/tiff", "image/bmp", "image/jxl"},
			WriteFormats:      []string{"image/jpeg", "image/png", "image/webp"},
			MaxConcurrency:    4,
			MemoryBudgetBytes: 420 << 20,
		},
		new(mediawire.VipsInfoResponse))
	roundTrip("ImagePrepareResponse",
		mediawire.ImagePrepareResponse{
			OutputPath:         "out-1.b64",
			OutputBase64Bytes:  4096,
			OutputDecodedBytes: 3072,
			OutputFormat:       "image/jpeg",
			OutputWidth:        1568,
			OutputHeight:       980,
			OutputSHA256:       "deadbeef",
			SourceFacts:        mediawire.ImageFacts{Format: "image/png", Width: 2880, Height: 1800, Pages: 1, HasAlpha: true, DecodedBytes: 4_800_000},
			Actions:            []imageinput.Action{imageinput.ActionResize, imageinput.ActionCompress, imageinput.ActionFlattenAlpha},
			EngineVersion:      "1.0.16+8.16.1+amd64+1",
		},
		new(mediawire.ImagePrepareResponse))
}

func TestSpeechStreamFullDuplexFramingRoundTrip(t *testing.T) {
	// 用两条 io.Pipe 模拟 HTTP/1.1 全双工连接（客户端写 PCM 帧，服务端边收边回写编码帧）。
	reqR, reqW := io.Pipe()
	respR, respW := io.Pipe()

	flushes := 0
	var flushMu sync.Mutex
	serverDone := make(chan error, 1)

	go func() {
		defer func() { _ = respW.Close() }()
		fr := mediawire.NewFrameReader(reqR)
		fw := mediawire.NewFrameWriterWithFlush(respW, func() error {
			flushMu.Lock()
			flushes++
			flushMu.Unlock()
			return nil
		})

		first, err := fr.ReadFrame()
		if err != nil {
			serverDone <- err
			return
		}
		if first.Type != mediawire.FrameOpen {
			serverDone <- errors.New("expected FrameOpen first")
			return
		}
		open, err := mediawire.DecodeOpen(first.Payload)
		if err != nil || open.SampleRate != 24000 || open.Format != "mp3" {
			serverDone <- errors.New("unexpected open payload")
			return
		}

		for {
			f, err := fr.ReadFrame()
			if err != nil {
				serverDone <- err
				return
			}
			switch f.Type {
			case mediawire.FrameData:
				// 回写模拟编码后的分片（原字节按位取反以便核对顺序与内容）。
				enc := make([]byte, len(f.Payload))
				for i, b := range f.Payload {
					enc[i] = ^b
				}
				if err := fw.WriteData(enc); err != nil {
					serverDone <- err
					return
				}
			case mediawire.FrameEOF:
				serverDone <- fw.WriteEOF()
				return
			default:
				serverDone <- errors.New("unexpected frame type")
				return
			}
		}
	}()

	// 客户端并发写请求帧与读响应帧。
	chunks := [][]byte{
		bytes.Repeat([]byte{0x11, 0x22}, 1024),
		bytes.Repeat([]byte{0x33, 0x44}, 2048),
		{0x55, 0x66, 0x77},
	}

	writeDone := make(chan error, 1)
	go func() {
		defer func() { _ = reqW.Close() }()
		fw := mediawire.NewFrameWriter(reqW)
		if err := fw.WriteOpen(mediawire.SpeechStreamOpen{SampleRate: 24000, Format: "mp3"}); err != nil {
			writeDone <- err
			return
		}
		for _, c := range chunks {
			if err := fw.WriteData(c); err != nil {
				writeDone <- err
				return
			}
		}
		writeDone <- fw.WriteEOF()
	}()

	fr := mediawire.NewFrameReader(respR)
	var received [][]byte
	for {
		f, err := fr.ReadFrame()
		if err != nil {
			t.Fatalf("client ReadFrame err: %v", err)
		}
		if f.Type == mediawire.FrameEOF {
			break
		}
		if f.Type != mediawire.FrameData {
			t.Fatalf("unexpected resp frame type %d", f.Type)
		}
		received = append(received, append([]byte(nil), f.Payload...))
	}
	if err := <-writeDone; err != nil {
		t.Fatalf("client write err: %v", err)
	}
	if err := <-serverDone; err != nil {
		t.Fatalf("server err: %v", err)
	}
	if len(received) != len(chunks) {
		t.Fatalf("received %d chunks, want %d", len(received), len(chunks))
	}
	for i, got := range received {
		want := make([]byte, len(chunks[i]))
		for j, b := range chunks[i] {
			want[j] = ^b
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("chunk %d payload mismatch", i)
		}
	}
	flushMu.Lock()
	gotFlushes := flushes
	flushMu.Unlock()
	if gotFlushes != len(chunks)+1 {
		t.Fatalf("flushes = %d, want %d", gotFlushes, len(chunks)+1)
	}
}

func TestSpeechStreamErrorFrameAndValidationErrors(t *testing.T) {
	var buf bytes.Buffer
	fw := mediawire.NewFrameWriter(&buf)
	wantErr := mediawire.ErrorResponse{
		Code:    mediawire.ErrCodeUnsupportedSpeechFormat,
		Message: "unknown codec",
		Detail:  "ogg_bad",
	}
	if err := fw.WriteError(wantErr); err != nil {
		t.Fatalf("WriteError err: %v", err)
	}
	f, err := mediawire.ReadFrame(&buf)
	if err != nil {
		t.Fatalf("ReadFrame err: %v", err)
	}
	if f.Type != mediawire.FrameError {
		t.Fatalf("type = %d, want FrameError", f.Type)
	}
	gotErr, err := mediawire.DecodeError(f.Payload)
	if err != nil {
		t.Fatalf("DecodeError err: %v", err)
	}
	if gotErr != wantErr {
		t.Fatalf("decoded err = %+v, want %+v", gotErr, wantErr)
	}

	// 畸形帧校验。
	makeHdr := func(ver uint8, typ uint8, length uint32) []byte {
		var h [8]byte
		h[0] = ver
		h[1] = typ
		binary.BigEndian.PutUint32(h[4:8], length)
		return h[:]
	}

	badFrames := []struct {
		name    string
		raw     []byte
		wantErr error
	}{
		{"bad_version", makeHdr(2, uint8(mediawire.FrameData), 0), mediawire.ErrInvalidFrame},
		{"bad_type", makeHdr(1, 99, 0), mediawire.ErrInvalidFrame},
		{"eof_with_payload", append(makeHdr(1, uint8(mediawire.FrameEOF), 1), 'x'), mediawire.ErrInvalidFrame},
		{"oversized_frame", makeHdr(1, uint8(mediawire.FrameData), mediawire.MaxStreamFrameBytes+1), mediawire.ErrFrameTooLarge},
		{"truncated_header", []byte{1, 2, 3}, io.ErrUnexpectedEOF},
		{"truncated_payload", append(makeHdr(1, uint8(mediawire.FrameData), 10), "abc"...), io.ErrUnexpectedEOF},
		{"reserved_flags", func() []byte {
			h := makeHdr(1, uint8(mediawire.FrameData), 0)
			binary.BigEndian.PutUint16(h[2:4], 1)
			return h
		}(), mediawire.ErrInvalidFrame},
	}
	for _, tc := range badFrames {
		t.Run(tc.name, func(t *testing.T) {
			_, err := mediawire.ReadFrame(bytes.NewReader(tc.raw))
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ReadFrame(%s) err = %v, want %v", tc.name, err, tc.wantErr)
			}
		})
	}

	// 握手帧的声道数、采样率与超时都有上限或下限，越界的握手在解码时拒绝。
	badOpens := map[string]mediawire.SpeechStreamOpen{
		"too_many_input_channels":  {SampleRate: 24000, Format: "mp3", InputChannels: mediawire.MaxStreamChannels + 1},
		"too_many_output_channels": {SampleRate: 24000, Format: "mp3", OutputChannels: mediawire.MaxStreamChannels + 1},
		"sample_rate_too_high":     {SampleRate: mediawire.MaxStreamSampleRate + 1, Format: "mp3"},
		"output_rate_too_high":     {SampleRate: 24000, Format: "mp3", OutputRate: mediawire.MaxStreamSampleRate + 1},
		"negative_timeout":         {SampleRate: 24000, Format: "mp3", TimeoutMs: -1},
	}
	for name, open := range badOpens {
		t.Run(name, func(t *testing.T) {
			raw, err := json.Marshal(open)
			if err != nil {
				t.Fatalf("marshal open: %v", err)
			}
			if _, err := mediawire.DecodeOpen(raw); !errors.Is(err, mediawire.ErrInvalidFrame) {
				t.Fatalf("DecodeOpen(%s) err = %v, want ErrInvalidFrame", name, err)
			}
		})
	}
	okOpen, err := json.Marshal(mediawire.SpeechStreamOpen{SampleRate: 24000, Format: "mp3", InputChannels: 1, OutputChannels: 2, OutputRate: 48000})
	if err != nil {
		t.Fatalf("marshal open: %v", err)
	}
	if _, err := mediawire.DecodeOpen(okOpen); err != nil {
		t.Fatalf("DecodeOpen(valid) err = %v", err)
	}
}
