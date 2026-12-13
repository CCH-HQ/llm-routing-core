package realtime

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"

	"github.com/zaf/g711/v2"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

// FFmpegBinary 仅为兼容旧符号保留；实时音频重采样与 G.711 编解码均在纯 Go 内完成，
// 压缩音频（MP3/Opus）由外部 AudioTranscoder（经 media.sock 媒体处理容器）承担，本包不执行任何本地子进程。
const FFmpegBinary = "ffmpeg"

// ErrUnsupportedAudio indicates unsupported audio.
var ErrUnsupportedAudio = errors.New("realtime: unsupported audio conversion")

// ErrAudioTranscoderUnavailable 表示压缩音频（MP3/Opus）需要外部转码后端，但当前未注册或不可用。
var ErrAudioTranscoderUnavailable = errors.New("realtime: audio transcoder unavailable")

// AudioTranscodeStream 是压缩音频（MP3/Opus）全双工流式转码会话接口（由媒体处理容器经 media.sock 实现）。
type AudioTranscodeStream interface {
	Write(data []byte) error
	Close() error
	Abort()
}

// AudioTranscoder 承担压缩音频（MP3/Opus）的单次与流式转码，使网关进程不引用 os/exec 也不依赖本机 ffmpeg。
type AudioTranscoder interface {
	Convert(ctx context.Context, data []byte, from, to canonical.RealtimeAudioFormat) ([]byte, error)
	OpenStream(ctx context.Context, from, to canonical.RealtimeAudioFormat, onChunk func([]byte) error) (AudioTranscodeStream, error)
}

type transcoderHolder struct {
	t AudioTranscoder
}

var defaultAudioTranscoder atomic.Pointer[transcoderHolder]

// SetAudioTranscoder 注册全局压缩音频转码后端并返回先前注册的后端。传 nil 会清空注册。
func SetAudioTranscoder(t AudioTranscoder) AudioTranscoder {
	var next *transcoderHolder
	if t != nil {
		next = &transcoderHolder{t: t}
	}
	prev := defaultAudioTranscoder.Swap(next)
	if prev == nil {
		return nil
	}
	return prev.t
}

func currentAudioTranscoder() AudioTranscoder {
	h := defaultAudioTranscoder.Load()
	if h == nil {
		return nil
	}
	return h.t
}

// SampleBytes handles sample bytes.
func SampleBytes(f canonical.RealtimeAudioFormat) int {
	channels := max(f.Channels, 1)
	switch f.Encoding {
	case canonical.RealtimeAudioPCM16:
		return 2 * channels
	case canonical.RealtimeAudioG711ULaw, canonical.RealtimeAudioG711ALaw:
		return channels
	}
	return 1
}

func normalize(f canonical.RealtimeAudioFormat) canonical.RealtimeAudioFormat {
	if f.Channels == 0 {
		f.Channels = 1
	}
	return f
}

func SameAudioFormat(a, b canonical.RealtimeAudioFormat) bool {
	return normalize(a) == normalize(b)
}

// needsExternalTranscode 报告格式转换是否涉及压缩编码（MP3/Opus），需要经 media.sock 调用媒体处理容器。
// 纯 PCM16 与 G.711（μ-law/A-law）的任意采样率与声道数转换均在纯 Go 内同步完成，不依赖外部进程。
func needsExternalTranscode(from, to canonical.RealtimeAudioFormat) bool {
	from, to = normalize(from), normalize(to)
	return from.Encoding == canonical.RealtimeAudioOpus ||
		from.Encoding == canonical.RealtimeAudioMP3 ||
		to.Encoding == canonical.RealtimeAudioMP3
}

func needsPureGoResample(from, to canonical.RealtimeAudioFormat) bool {
	from, to = normalize(from), normalize(to)
	return from.SampleRate != to.SampleRate || from.Channels != to.Channels
}

func decodeG711(data []byte, enc canonical.RealtimeAudioEncoding) []byte {
	if enc == canonical.RealtimeAudioG711ALaw {
		return g711.DecodeAlaw(data)
	}
	return g711.DecodeUlaw(data)
}

func encodeTarget(pcm []byte, enc canonical.RealtimeAudioEncoding) ([]byte, error) {
	switch enc {
	case canonical.RealtimeAudioPCM16, canonical.RealtimeAudioMP3, "":
		return pcm, nil
	case canonical.RealtimeAudioG711ULaw:
		return g711.EncodeUlaw(pcm), nil
	case canonical.RealtimeAudioG711ALaw:
		return g711.EncodeAlaw(pcm), nil
	}
	return nil, fmt.Errorf("%w: encode to %s", ErrUnsupportedAudio, enc)
}

func pcmIntermediate(f canonical.RealtimeAudioFormat) canonical.RealtimeAudioFormat {
	if f.Encoding == canonical.RealtimeAudioG711ULaw || f.Encoding == canonical.RealtimeAudioG711ALaw {
		f.Encoding = canonical.RealtimeAudioPCM16
	}
	return f
}

// ConvertAudio handles convert audio.
func ConvertAudio(ctx context.Context, data []byte, from, to canonical.RealtimeAudioFormat) ([]byte, error) {
	if SameAudioFormat(from, to) || len(data) == 0 {
		return data, nil
	}
	if to.Encoding == canonical.RealtimeAudioOpus || to.Encoding == canonical.RealtimeAudioWAV {
		return nil, fmt.Errorf("%w: encode to %s", ErrUnsupportedAudio, to.Encoding)
	}
	if from.Encoding == canonical.RealtimeAudioWAV {
		return nil, fmt.Errorf("%w: decode wav", ErrUnsupportedAudio)
	}
	from, to = normalize(from), normalize(to)
	pcm := data
	if from.Encoding == canonical.RealtimeAudioG711ULaw || from.Encoding == canonical.RealtimeAudioG711ALaw {
		pcm = decodeG711(data, from.Encoding)
	}
	if needsExternalTranscode(from, to) {
		tr := currentAudioTranscoder()
		if tr == nil {
			return nil, fmt.Errorf("%w: convert %v -> %v", ErrAudioTranscoderUnavailable, from, to)
		}
		target := to
		if target.Encoding == canonical.RealtimeAudioG711ULaw || target.Encoding == canonical.RealtimeAudioG711ALaw {
			target = pcmIntermediate(target)
		}
		out, err := tr.Convert(ctx, pcm, pcmIntermediate(from), target)
		if err != nil {
			return nil, err
		}
		if to.Encoding == canonical.RealtimeAudioMP3 {
			return out, nil
		}
		return encodeTarget(out, to.Encoding)
	}
	if needsPureGoResample(from, to) {
		resampler, err := newPCMResampler(from.SampleRate, from.Channels, to.SampleRate, to.Channels)
		if err != nil {
			return nil, err
		}
		part := resampler.Process(pcm)
		tail := resampler.Flush()
		pcm = append(part, tail...)
	}
	return encodeTarget(pcm, to.Encoding)
}

type AudioStream struct {
	from, to canonical.RealtimeAudioFormat
	output   chan []byte
	done     chan struct{}

	// 纯 Go 同步路径（PCM16 / G.711，含任意采样率重采样与声道转换）。
	resampler *pcmResampler
	pending   []byte

	// 外部压缩音频流式转码路径（MP3/Opus 经 media.sock）。
	ext     AudioTranscodeStream
	input   chan []byte
	inDone  chan struct{}
	abortCh chan struct{}
	outMu   sync.Mutex
	carry   []byte
	errMu   sync.Mutex
	err     error
	aborted atomic.Bool

	finMu    sync.Mutex
	finished bool
}

const (
	outputBuffer = 256
	inputBuffer  = 256
)

// ErrAudioBackpressure indicates audio backpressure.
var ErrAudioBackpressure = errors.New("realtime: audio conversion cannot keep up")

func (s *AudioStream) Async() bool { return s.ext != nil }

// CheckAudioConversion handles check audio conversion.
func CheckAudioConversion(from, to canonical.RealtimeAudioFormat) (async bool, err error) {
	if to.Encoding == canonical.RealtimeAudioOpus || to.Encoding == canonical.RealtimeAudioWAV {
		return false, fmt.Errorf("%w: encode to %s", ErrUnsupportedAudio, to.Encoding)
	}
	if from.Encoding == canonical.RealtimeAudioWAV {
		return false, fmt.Errorf("%w: decode wav", ErrUnsupportedAudio)
	}
	return needsExternalTranscode(from, to), nil
}

// NewAudioStream constructs and initializes a audio stream.
func NewAudioStream(ctx context.Context, from, to canonical.RealtimeAudioFormat) (*AudioStream, error) {
	if _, err := CheckAudioConversion(from, to); err != nil {
		return nil, err
	}
	from, to = normalize(from), normalize(to)
	s := &AudioStream{
		from:    from,
		to:      to,
		output:  make(chan []byte, outputBuffer),
		done:    make(chan struct{}),
		abortCh: make(chan struct{}),
	}
	if !needsExternalTranscode(from, to) {
		if needsPureGoResample(from, to) {
			r, err := newPCMResampler(from.SampleRate, from.Channels, to.SampleRate, to.Channels)
			if err != nil {
				return nil, err
			}
			s.resampler = r
		}
		close(s.done)
		return s, nil
	}

	tr := currentAudioTranscoder()
	if tr == nil {
		return nil, fmt.Errorf("%w: stream %v -> %v", ErrAudioTranscoderUnavailable, from, to)
	}
	target := to
	if target.Encoding == canonical.RealtimeAudioG711ULaw || target.Encoding == canonical.RealtimeAudioG711ALaw {
		target = pcmIntermediate(target)
	}
	frameSize := SampleBytes(target)
	if to.Encoding == canonical.RealtimeAudioMP3 {
		frameSize = 1
	}

	ext, err := tr.OpenStream(ctx, pcmIntermediate(from), target, func(chunk []byte) error {
		if s.aborted.Load() {
			return errStreamAborted
		}
		if len(chunk) == 0 {
			return nil
		}
		s.outMu.Lock()
		merged := append(s.carry, chunk...)
		whole := len(merged) - len(merged)%frameSize
		s.carry = append([]byte(nil), merged[whole:]...)
		s.outMu.Unlock()
		if whole == 0 {
			return nil
		}
		out := append([]byte(nil), merged[:whole]...)
		if to.Encoding != canonical.RealtimeAudioMP3 {
			var encErr error
			out, encErr = encodeTarget(out, to.Encoding)
			if encErr != nil {
				s.setErr(encErr)
				return encErr
			}
		}
		if len(out) > 0 {
			select {
			case s.output <- out:
			case <-s.abortCh:
				return errStreamAborted
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.ext = ext
	s.input = make(chan []byte, inputBuffer)
	s.inDone = make(chan struct{})
	go s.runExternal()
	return s, nil
}

func (s *AudioStream) runExternal() {
	defer close(s.done)
	defer close(s.output)
	defer close(s.inDone)

	var writeErr error
	for chunk := range s.input {
		if writeErr != nil || s.aborted.Load() {
			continue
		}
		if err := s.ext.Write(chunk); err != nil && !s.aborted.Load() {
			writeErr = err
			s.setErr(err)
		}
	}
	if s.aborted.Load() {
		s.ext.Abort()
		return
	}
	if err := s.ext.Close(); err != nil && !s.aborted.Load() {
		s.setErr(err)
	}
}

func (s *AudioStream) setErr(err error) {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	if s.err == nil {
		s.err = err
	}
}

// Err handles err.
func (s *AudioStream) Err() error {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	return s.err
}

// Output handles output.
func (s *AudioStream) Output() <-chan []byte { return s.output }

// Write handles write.
func (s *AudioStream) Write(data []byte) ([]byte, error) {
	if err := s.Err(); err != nil {
		return nil, err
	}
	pcm := data
	if s.from.Encoding == canonical.RealtimeAudioG711ULaw || s.from.Encoding == canonical.RealtimeAudioG711ALaw {
		pcm = decodeG711(data, s.from.Encoding)
	}
	s.finMu.Lock()
	defer s.finMu.Unlock()
	if s.finished {
		return nil, errStreamFinished
	}
	if s.ext == nil {
		chunk := append(s.pending, pcm...)
		frame := SampleBytes(pcmIntermediate(s.from))
		whole := len(chunk) - len(chunk)%frame
		s.pending = append([]byte(nil), chunk[whole:]...)
		inPCM := chunk[:whole]
		if s.resampler != nil {
			inPCM = s.resampler.Process(inPCM)
		}
		if len(inPCM) == 0 {
			return nil, nil
		}
		return encodeTarget(inPCM, s.to.Encoding)
	}
	select {
	case s.input <- append([]byte(nil), pcm...):
		return nil, nil
	default:
		return nil, ErrAudioBackpressure
	}
}

var (
	errStreamFinished = errors.New("realtime: audio stream input already finished")
	errStreamAborted  = errors.New("realtime: audio stream aborted")
)

// Finish handles finish.
func (s *AudioStream) Finish() {
	s.finMu.Lock()
	defer s.finMu.Unlock()
	if s.finished {
		return
	}
	s.finished = true

	if s.ext == nil {
		if s.resampler != nil && !s.aborted.Load() {
			if tail := s.resampler.Flush(); len(tail) > 0 {
				if encoded, err := encodeTarget(tail, s.to.Encoding); err == nil && len(encoded) > 0 {
					select {
					case s.output <- encoded:
					case <-s.abortCh:
					}
				} else if err != nil {
					s.setErr(err)
				}
			}
		}
		close(s.output)
		return
	}
	close(s.input)
}

// Close releases resources associated with the receiver.
func (s *AudioStream) Close() error {
	s.Finish()
	<-s.done
	return s.Err()
}

// Abort handles abort.
func (s *AudioStream) Abort() {
	if !s.aborted.CompareAndSwap(false, true) {
		return
	}
	// 先关闭 abortCh 唤醒可能阻塞在 s.output 发送上的 onChunk，避免与 s.ext.Abort() 形成互锁。
	close(s.abortCh)
	s.Finish()
	if s.ext == nil {
		return
	}
	s.ext.Abort()
	<-s.inDone
	<-s.done
}

// pcmResampler 实现纯 Go 流式加窗 sinc（Blackman 32 抽头）PCM16 LE 重采样与声道混音器。
// 使用有理相位步进（gcd 约分），长时间流式运行无浮点累积漂移，抗混叠截止频率按 min(1, toRate/fromRate) 自适应。
const sincHalfWidth = 16

type pcmResampler struct {
	fromRate int
	toRate   int
	fromCh   int
	toCh     int

	inStep  int64
	outStep int64
	cutoff  float64

	buf     []float64 // 按 toCh 交错存储的归一化输入帧
	bufBase int64     // buf[0] 对应的全局输入帧序号（初始预填 -(W-1) 零帧以消除相移）
	totalIn int64     // 已送入的真实输入帧数
	outIdx  int64     // 下一个待生成的输出帧序号
	flushed bool
}

func newPCMResampler(fromRate, fromCh, toRate, toCh int) (*pcmResampler, error) {
	if fromCh <= 0 {
		fromCh = 1
	}
	if toCh <= 0 {
		toCh = 1
	}
	if fromRate <= 0 || toRate <= 0 {
		return nil, fmt.Errorf("%w: invalid sample rate %d -> %d", ErrUnsupportedAudio, fromRate, toRate)
	}
	g := gcdInt(fromRate, toRate)
	fc := 1.0
	if toRate < fromRate {
		fc = float64(toRate) / float64(fromRate)
	}
	r := &pcmResampler{
		fromRate: fromRate,
		toRate:   toRate,
		fromCh:   fromCh,
		toCh:     toCh,
		inStep:   int64(fromRate / g),
		outStep:  int64(toRate / g),
		cutoff:   fc,
	}
	if fromRate != toRate {
		pad := sincHalfWidth - 1
		r.bufBase = -int64(pad)
		r.buf = make([]float64, pad*toCh)
	}
	return r, nil
}

func gcdInt(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	if a <= 0 {
		return 1
	}
	return a
}

func (r *pcmResampler) Process(pcm []byte) []byte {
	inFrameBytes := 2 * r.fromCh
	frames := len(pcm) / inFrameBytes
	if frames == 0 {
		return nil
	}

	// 同采样率仅做声道转换，零延迟输出。
	if r.fromRate == r.toRate {
		out := make([]byte, frames*2*r.toCh)
		for i := range frames {
			off := i * inFrameBytes
			dstOff := i * 2 * r.toCh
			r.mixFrameToBytes(pcm[off:off+inFrameBytes], out[dstOff:dstOff+2*r.toCh])
		}
		r.totalIn += int64(frames)
		return out
	}

	// 解码 PCM16 并完成声道转换后追加到滑动窗口缓冲区。
	oldLen := len(r.buf)
	r.buf = append(r.buf, make([]float64, frames*r.toCh)...)
	dst := r.buf[oldLen:]
	for i := range frames {
		off := i * inFrameBytes
		r.mixFrameToFloat(pcm[off:off+inFrameBytes], dst[i*r.toCh:(i+1)*r.toCh])
	}
	r.totalIn += int64(frames)

	out := r.renderAvailable(r.totalIn, -1)
	r.trimBuffer()
	return out
}

func (r *pcmResampler) Flush() []byte {
	if r.flushed {
		return nil
	}
	r.flushed = true
	if r.fromRate == r.toRate || r.totalIn == 0 {
		return nil
	}
	targetOut := (r.totalIn * int64(r.toRate)) / int64(r.fromRate)
	if r.outIdx >= targetOut {
		return nil
	}
	// 末尾补零帧使滑动窗口覆盖最后一个真实输入帧。
	pad := sincHalfWidth + 2
	r.buf = append(r.buf, make([]float64, pad*r.toCh)...)
	return r.renderAvailable(r.totalIn+int64(pad), targetOut)
}

func (r *pcmResampler) renderAvailable(availEnd int64, maxOut int64) []byte {
	// 预估本次可产出的最大帧数。
	var est int64
	if maxOut >= 0 {
		est = maxOut - r.outIdx
	} else {
		est = ((availEnd - int64(sincHalfWidth)) * r.outStep / r.inStep) - r.outIdx + 2
	}
	if est <= 0 {
		return nil
	}
	out := make([]byte, 0, int(est)*2*r.toCh)
	var weights [2 * sincHalfWidth]float64
	var acc []float64
	if r.toCh <= 8 {
		var stackAcc [8]float64
		acc = stackAcc[:r.toCh]
	} else {
		acc = make([]float64, r.toCh)
	}

	for {
		if maxOut >= 0 && r.outIdx >= maxOut {
			break
		}
		num := r.outIdx * r.inStep
		q := num / r.outStep
		rem := num % r.outStep
		if q+int64(sincHalfWidth) >= availEnd {
			break
		}
		frac := float64(rem) / float64(r.outStep)

		var sumW float64
		for idx := range 2 * sincHalfWidth {
			j := idx - (sincHalfWidth - 1) // -(W-1) .. W
			d := float64(j) - frac
			if math.Abs(d) >= float64(sincHalfWidth) {
				weights[idx] = 0
				continue
			}
			u := d / float64(sincHalfWidth)
			win := 0.42 + 0.5*math.Cos(math.Pi*u) + 0.08*math.Cos(2*math.Pi*u)
			x := math.Pi * r.cutoff * d
			s := 1.0
			if math.Abs(x) >= 1e-12 {
				s = math.Sin(x) / x
			}
			w := win * s
			weights[idx] = w
			sumW += w
		}
		invSum := 1.0
		if sumW != 0 {
			invSum = 1.0 / sumW
		}

		for c := range r.toCh {
			acc[c] = 0
		}
		baseIdx := q - int64(sincHalfWidth-1) - r.bufBase
		for idx := range 2 * sincHalfWidth {
			w := weights[idx] * invSum
			if w == 0 {
				continue
			}
			framePos := int(baseIdx+int64(idx)) * r.toCh
			for c := range r.toCh {
				acc[c] += w * r.buf[framePos+c]
			}
		}
		for c := range r.toCh {
			v := math.Round(acc[c])
			if v > 32767 {
				v = 32767
			} else if v < -32768 {
				v = -32768
			}
			var b [2]byte
			binary.LittleEndian.PutUint16(b[:], uint16(int16(v)))
			out = append(out, b[0], b[1])
		}
		r.outIdx++
	}
	return out
}

func (r *pcmResampler) trimBuffer() {
	oldestNeeded := (r.outIdx*r.inStep)/r.outStep - int64(sincHalfWidth-1)
	drop := oldestNeeded - r.bufBase
	if drop <= 256 {
		return
	}
	dropElems := int(drop) * r.toCh
	if dropElems >= len(r.buf) {
		r.buf = r.buf[:0]
		r.bufBase += drop
		return
	}
	copy(r.buf, r.buf[dropElems:])
	r.buf = r.buf[:len(r.buf)-dropElems]
	r.bufBase += drop
}

func (r *pcmResampler) mixFrameToFloat(src []byte, dst []float64) {
	if r.fromCh == r.toCh {
		for c := range r.toCh {
			dst[c] = float64(int16(binary.LittleEndian.Uint16(src[2*c:])))
		}
		return
	}
	if r.toCh == 1 {
		var sum float64
		for c := range r.fromCh {
			sum += float64(int16(binary.LittleEndian.Uint16(src[2*c:])))
		}
		dst[0] = sum / float64(r.fromCh)
		return
	}
	if r.fromCh == 1 {
		v := float64(int16(binary.LittleEndian.Uint16(src[0:2])))
		for c := range r.toCh {
			dst[c] = v
		}
		return
	}
	for c := range r.toCh {
		if c < r.fromCh {
			dst[c] = float64(int16(binary.LittleEndian.Uint16(src[2*c:])))
		} else {
			dst[c] = 0
		}
	}
}

func (r *pcmResampler) mixFrameToBytes(src, dst []byte) {
	if r.fromCh == r.toCh {
		copy(dst, src)
		return
	}
	if r.toCh == 1 {
		var sum int32
		for c := range r.fromCh {
			sum += int32(int16(binary.LittleEndian.Uint16(src[2*c:])))
		}
		binary.LittleEndian.PutUint16(dst[0:2], uint16(int16(sum/int32(r.fromCh))))
		return
	}
	if r.fromCh == 1 {
		for c := range r.toCh {
			dst[2*c] = src[0]
			dst[2*c+1] = src[1]
		}
		return
	}
	for c := range r.toCh {
		if c < r.fromCh {
			dst[2*c] = src[2*c]
			dst[2*c+1] = src[2*c+1]
		} else {
			dst[2*c] = 0
			dst[2*c+1] = 0
		}
	}
}
