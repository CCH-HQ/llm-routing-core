package realtime

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/zaf/g711/v2"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

var (
	pcm24k       = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 24000, Channels: 1}
	pcm16k       = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 16000, Channels: 1}
	pcm16kStereo = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 16000, Channels: 2}
	pcm8k        = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 8000, Channels: 1}
	ulaw8k       = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioG711ULaw, SampleRate: 8000, Channels: 1}
	alaw8k       = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioG711ALaw, SampleRate: 8000, Channels: 1}
	mp316k       = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioMP3, SampleRate: 16000, Channels: 1}
)

const toneHz = 440

func sine(rate, millis int, amp float64) []byte {
	n := rate * millis / 1000
	out := make([]byte, 2*n)
	for i := range n {
		binary.LittleEndian.PutUint16(out[2*i:], uint16(int16(amp*math.Sin(2*math.Pi*toneHz*float64(i)/float64(rate)))))
	}
	return out
}

func samples(pcm []byte) []float64 {
	out := make([]float64, len(pcm)/2)
	for i := range out {
		out[i] = float64(int16(binary.LittleEndian.Uint16(pcm[2*i:])))
	}
	return out
}

func toneError(t *testing.T, pcm []byte, rate, skip int) float64 {
	t.Helper()
	s := samples(pcm)
	if len(s) <= 2*skip {
		t.Fatalf("only %d samples", len(s))
	}
	s = s[skip : len(s)-skip]

	var ss, cc, sc, ys, yc, yy float64
	for i, y := range s {
		x := 2 * math.Pi * toneHz * float64(i+skip) / float64(rate)
		sn, cs := math.Sin(x), math.Cos(x)
		ss += sn * sn
		cc += cs * cs
		sc += sn * cs
		ys += y * sn
		yc += y * cs
		yy += y * y
	}
	det := ss*cc - sc*sc
	a := (ys*cc - yc*sc) / det
	b := (yc*ss - ys*sc) / det
	var residual float64
	for i, y := range s {
		x := 2 * math.Pi * toneHz * float64(i+skip) / float64(rate)
		d := y - a*math.Sin(x) - b*math.Cos(x)
		residual += d * d
	}
	return math.Sqrt(residual / yy)
}

func TestConvertAudioResamplesWithoutFFmpeg(t *testing.T) {
	// 清空 PATH 证明纯 Go 重采样与 G.711 编解码完全不依赖本地 ffmpeg 二进制（解耦场景 #2）。
	t.Setenv("PATH", "")

	ctx := context.Background()
	in := sine(24000, 1000, 8000)
	down, err := ConvertAudio(ctx, in, pcm24k, pcm16k)
	if err != nil {
		t.Fatal(err)
	}
	if want := 32000; abs(len(down)-want) > 64 {
		t.Fatalf("24 kHz → 16 kHz: %d bytes, want about %d", len(down), want)
	}
	if e := toneError(t, down, 16000, 200); e > 0.01 {
		t.Fatalf("24 kHz → 16 kHz relative error %.4f", e)
	}
	up, err := ConvertAudio(ctx, down, pcm16k, pcm24k)
	if err != nil {
		t.Fatal(err)
	}
	if want := 48000; abs(len(up)-want) > 96 {
		t.Fatalf("16 kHz → 24 kHz: %d bytes, want about %d", len(up), want)
	}
	if e := toneError(t, up, 24000, 300); e > 0.01 {
		t.Fatalf("16 kHz → 24 kHz relative error %.4f", e)
	}

	// 单声道 24 kHz → 双声道 16 kHz → 单声道 16 kHz。
	stereo, err := ConvertAudio(ctx, in, pcm24k, pcm16kStereo)
	if err != nil {
		t.Fatal(err)
	}
	if want := 64000; abs(len(stereo)-want) > 128 {
		t.Fatalf("24 kHz mono → 16 kHz stereo: %d bytes, want about %d", len(stereo), want)
	}
	monoBack, err := ConvertAudio(ctx, stereo, pcm16kStereo, pcm16k)
	if err != nil {
		t.Fatal(err)
	}
	if e := toneError(t, monoBack, 16000, 200); e > 0.01 {
		t.Fatalf("stereo → mono relative error %.4f", e)
	}
}

func TestAudioStreamDeliversEverythingBeforeOutputCloses(t *testing.T) {
	t.Setenv("PATH", "")

	ctx := context.Background()
	in := sine(24000, 500, 8000)
	stream, err := NewAudioStream(ctx, pcm24k, pcm16k)
	if err != nil {
		t.Fatal(err)
	}
	if stream.Async() {
		t.Fatal("24 kHz → 16 kHz PCM16 resampling must be synchronous pure Go without ffmpeg")
	}
	const chunk = 960 // 20 ms
	var out []byte
	for off := 0; off < len(in); off += chunk {
		got, err := stream.Write(in[off:min(off+chunk, len(in))])
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, got...)
	}
	stream.Finish()
	for data := range stream.Output() {
		out = append(out, data...)
	}
	if err := stream.Err(); err != nil {
		t.Fatal(err)
	}
	if want := len(in) * 2 / 3; abs(len(out)-want) > 64 {
		t.Fatalf("streamed %d bytes, want about %d", len(out), want)
	}
	if e := toneError(t, out, 16000, 200); e > 0.01 {
		t.Fatalf("streamed relative error %.4f", e)
	}
	if _, err := stream.Write(in[:chunk]); err == nil {
		t.Fatal("Write after Finish succeeded")
	}
}

func TestG711RoundTrip(t *testing.T) {
	t.Setenv("PATH", "")

	ctx := context.Background()
	in := sine(8000, 200, 8000)
	for _, f := range []canonical.RealtimeAudioFormat{ulaw8k, alaw8k} {
		stream, err := NewAudioStream(ctx, pcm8k, f)
		if err != nil {
			t.Fatal(err)
		}
		if stream.Async() {
			t.Fatalf("%s: re-encoding at the same rate must be synchronous", f.Encoding)
		}

		first, err := stream.Write(in[:101])
		if err != nil {
			t.Fatal(err)
		}
		rest, err := stream.Write(in[101:])
		if err != nil {
			t.Fatal(err)
		}
		encoded := append(first, rest...)
		if len(encoded) != len(in)/2 {
			t.Fatalf("%s: %d bytes, want one byte per sample (%d)", f.Encoding, len(encoded), len(in)/2)
		}
		want := g711.EncodeUlaw(in)
		if f.Encoding == canonical.RealtimeAudioG711ALaw {
			want = g711.EncodeAlaw(in)
		}
		if string(encoded) != string(want) {
			t.Fatalf("%s: stream encoding differs from the reference encoder", f.Encoding)
		}
		back, err := ConvertAudio(ctx, encoded, f, pcm8k)
		if err != nil {
			t.Fatal(err)
		}
		if e := toneError(t, back, 8000, 0); e > 0.03 {
			t.Fatalf("%s round trip relative error %.4f", f.Encoding, e)
		}
	}

	encoded := g711.EncodeUlaw(in)
	wide, err := ConvertAudio(ctx, encoded, ulaw8k, pcm24k)
	if err != nil {
		t.Fatal(err)
	}
	if want := len(in) * 3; abs(len(wide)-want) > 96 {
		t.Fatalf("μ-law 8 kHz → 24 kHz: %d bytes, want about %d", len(wide), want)
	}
	if e := toneError(t, wide, 24000, 300); e > 0.03 {
		t.Fatalf("μ-law 8 kHz → 24 kHz relative error %.4f", e)
	}
}

func TestAudioStreamRejectsOpusTarget(t *testing.T) {
	_, err := NewAudioStream(context.Background(), pcm24k, canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioOpus, SampleRate: 48000, Channels: 1})
	if err == nil {
		t.Fatal("encoding to opus succeeded")
	}
}

func TestAudioStreamAbort(t *testing.T) {
	stream, err := NewAudioStream(context.Background(), pcm24k, pcm16k)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Write(sine(24000, 100, 8000)); err != nil {
		t.Fatal(err)
	}
	stream.Abort()
	for range stream.Output() {
	}
	stream.Abort()
}

type stubTranscoder struct {
	convertFn func(ctx context.Context, data []byte, from, to canonical.RealtimeAudioFormat) ([]byte, error)
}

type stubTranscodeStream struct {
	onChunk func([]byte) error
	buf     bytes.Buffer
}

func (s *stubTranscodeStream) Write(data []byte) error {
	s.buf.Write(data)
	return nil
}

func (s *stubTranscodeStream) Close() error {
	if s.buf.Len() == 0 {
		return nil
	}
	return s.onChunk(s.buf.Bytes())
}

func (s *stubTranscodeStream) Abort() {}

func (s stubTranscoder) Convert(ctx context.Context, data []byte, from, to canonical.RealtimeAudioFormat) ([]byte, error) {
	return s.convertFn(ctx, data, from, to)
}

func (s stubTranscoder) OpenStream(_ context.Context, _, _ canonical.RealtimeAudioFormat, onChunk func([]byte) error) (AudioTranscodeStream, error) {
	return &stubTranscodeStream{onChunk: onChunk}, nil
}

func TestCompressedAudioDelegatesToRegisteredTranscoder(t *testing.T) {
	prev := SetAudioTranscoder(nil)
	t.Cleanup(func() { SetAudioTranscoder(prev) })

	// 未注册外部后端时，MP3 明确返回 ErrAudioTranscoderUnavailable（不执行本地 ffmpeg）。
	if async, err := CheckAudioConversion(mp316k, pcm16k); err != nil || !async {
		t.Fatalf("CheckAudioConversion(mp3->pcm) = (%v, %v), want (true, nil)", async, err)
	}
	if _, err := ConvertAudio(context.Background(), []byte("fake-mp3"), mp316k, pcm16k); !errors.Is(err, ErrAudioTranscoderUnavailable) {
		t.Fatalf("ConvertAudio without transcoder err = %v, want ErrAudioTranscoderUnavailable", err)
	}
	if _, err := NewAudioStream(context.Background(), mp316k, pcm16k); !errors.Is(err, ErrAudioTranscoderUnavailable) {
		t.Fatalf("NewAudioStream without transcoder err = %v, want ErrAudioTranscoderUnavailable", err)
	}

	// 注册后端后经接口异步完成流式与单次转换。
	SetAudioTranscoder(stubTranscoder{
		convertFn: func(_ context.Context, data []byte, _, _ canonical.RealtimeAudioFormat) ([]byte, error) {
			return append([]byte("conv:"), data...), nil
		},
	})
	got, err := ConvertAudio(context.Background(), []byte("abc"), mp316k, pcm16k)
	if err != nil || string(got) != "conv:abc" {
		t.Fatalf("ConvertAudio via transcoder = %q, %v", got, err)
	}
	stream, err := NewAudioStream(context.Background(), mp316k, pcm16k)
	if err != nil {
		t.Fatal(err)
	}
	if !stream.Async() {
		t.Fatal("MP3 stream must be async")
	}
	if _, err := stream.Write([]byte{1, 2, 3, 4}); err != nil {
		t.Fatal(err)
	}
	stream.Finish()
	var streamed []byte
	for chunk := range stream.Output() {
		streamed = append(streamed, chunk...)
	}
	if err := stream.Err(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(streamed, []byte{1, 2, 3, 4}) {
		t.Fatalf("streamed = %v, want [1 2 3 4]", streamed)
	}
}

type blockingAbortStream struct {
	onChunk  func([]byte) error
	stopCh   chan struct{}
	doneCh   chan struct{}
	filledCh chan struct{}
	stopOnce sync.Once
}

func newBlockingAbortStream(onChunk func([]byte) error) *blockingAbortStream {
	b := &blockingAbortStream{
		onChunk:  onChunk,
		stopCh:   make(chan struct{}),
		doneCh:   make(chan struct{}),
		filledCh: make(chan struct{}),
	}
	go func() {
		defer close(b.doneCh)
		// 持续推送直至填满 AudioStream.output 缓冲并阻塞在下一帧的 onChunk 中。
		for i := range outputBuffer + 4 {
			if i == outputBuffer {
				close(b.filledCh)
			}
			if err := b.onChunk([]byte{1, 2, 3, 4}); err != nil {
				return
			}
		}
		<-b.stopCh
	}()
	return b
}

func (b *blockingAbortStream) Write([]byte) error { return nil }
func (b *blockingAbortStream) Close() error {
	b.Abort()
	return nil
}

// Abort 镜像 mediaclient.SpeechStream.Abort：必须等读取协程从 onChunk 返回后才关闭 doneCh。
func (b *blockingAbortStream) Abort() {
	b.stopOnce.Do(func() { close(b.stopCh) })
	<-b.doneCh
}

type blockingAbortTranscoder struct {
	lastStream chan *blockingAbortStream
}

func (t blockingAbortTranscoder) Convert(context.Context, []byte, canonical.RealtimeAudioFormat, canonical.RealtimeAudioFormat) ([]byte, error) {
	return nil, errors.New("unused")
}

func (t blockingAbortTranscoder) OpenStream(_ context.Context, _, _ canonical.RealtimeAudioFormat, onChunk func([]byte) error) (AudioTranscodeStream, error) {
	st := newBlockingAbortStream(onChunk)
	t.lastStream <- st
	return st, nil
}

// TestAudioStreamAbort_FullOutputDoesNotDeadlock 验证当消费者停止读取、s.output 已满时，
// 调用 Abort() 会立即经 abortCh 唤醒阻塞在 onChunk 内的外部流，避免与 SpeechStream.Abort() 死锁。
func TestAudioStreamAbort_FullOutputDoesNotDeadlock(t *testing.T) {
	tr := blockingAbortTranscoder{lastStream: make(chan *blockingAbortStream, 1)}
	prev := SetAudioTranscoder(tr)
	t.Cleanup(func() { SetAudioTranscoder(prev) })

	stream, err := NewAudioStream(context.Background(), mp316k, pcm16k)
	if err != nil {
		t.Fatal(err)
	}
	ext := <-tr.lastStream
	// 等待外部流把 outputBuffer 填满并进入下一次阻塞发送。
	select {
	case <-ext.filledCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for external stream to fill output buffer")
	}
	time.Sleep(20 * time.Millisecond)

	aborted := make(chan struct{})
	go func() {
		stream.Abort()
		close(aborted)
	}()
	select {
	case <-aborted:
	case <-time.After(2 * time.Second):
		t.Fatal("AudioStream.Abort deadlocked with full output buffer")
	}
}

// TestAudioStreamConcurrentWriteAndAbort_NoRaceOrPanic 验证并发 Write 与 Abort/Finish
// 在纯 Go 同步流与外部异步流两条路径下均不会触发 send-on-closed-channel panic 或数据竞争。
func TestAudioStreamConcurrentWriteAndAbort_NoRaceOrPanic(t *testing.T) {
	prev := SetAudioTranscoder(stubTranscoder{
		convertFn: func(_ context.Context, data []byte, _, _ canonical.RealtimeAudioFormat) ([]byte, error) {
			return data, nil
		},
	})
	t.Cleanup(func() { SetAudioTranscoder(prev) })

	cases := []struct {
		name     string
		from, to canonical.RealtimeAudioFormat
		chunk    []byte
	}{
		{name: "pure_go_pcm", from: pcm24k, to: pcm16k, chunk: sine(24000, 10, 440)},
		{name: "external_mp3", from: mp316k, to: pcm16k, chunk: []byte{1, 2, 3, 4}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for range 20 {
				stream, err := NewAudioStream(context.Background(), tc.from, tc.to)
				if err != nil {
					t.Fatal(err)
				}
				var wg sync.WaitGroup
				for range 4 {
					wg.Add(1)
					go func() {
						defer wg.Done()
						for range 16 {
							_, _ = stream.Write(tc.chunk)
						}
					}()
				}
				wg.Add(1)
				go func() {
					defer wg.Done()
					stream.Abort()
				}()
				wg.Wait()
			}
		})
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
