// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package jsondoc

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/buger/jsonparser"
)

// ErrInvalidEscape 表示按块反转义 JSON 字符串时遇到非法转义序列或未转义的控制字符/引号。
var ErrInvalidEscape = errors.New("jsondoc: invalid JSON string escape")

// ChunkUnescaper 按块对 JSON 字符串内容（不含首尾引号）做流式反转义。
// 跨块截断的转义序列（含 12 字节的 UTF-16 代理对 \uXXXX\uYYYY）缓存在固定 12 字节数组里，
// 内存占用恒定，复用 text.go 的 escapeLen / surrogate 与 jsonparser.Unescape 解码逻辑。
type ChunkUnescaper struct {
	// pending 保存上一块末尾尚未凑齐的转义序列前缀，最多 maxEscapeBytes-1 字节。
	pending [maxEscapeBytes]byte
	nPend   int
}

// Reset 重置内部状态以便复用。
func (u *ChunkUnescaper) Reset() {
	u.nPend = 0
}

// Pending 返回当前缓存在内部尚未输出的截断转义字节数。
func (u *ChunkUnescaper) Pending() int {
	return u.nPend
}

// Append 将一块 JSON 字符串原文 src 反转义后追加到 dst 并返回更新后的切片。
// eof 为 true 时会冲刷所有剩余挂起字节；若末尾存在不完整的转义序列则返回 ErrInvalidEscape。
func (u *ChunkUnescaper) Append(dst, src []byte, eof bool) ([]byte, error) {
	// 先补齐上一块末尾残留的转义序列。
	if u.nPend > 0 {
		var err error
		dst, src, err = u.flushPending(dst, src, eof)
		if err != nil {
			return dst, err
		}
	}

	for len(src) > 0 {
		// 扫描到下一个反斜杠、双引号或非法控制字符。
		i := scanPlainJSONChunk(src)
		if i > 0 {
			dst = append(dst, src[:i]...)
			src = src[i:]
			if len(src) == 0 {
				break
			}
		}
		switch c := src[0]; {
		case c == '"':
			return dst, fmt.Errorf("%w: unescaped quote", ErrInvalidEscape)
		case c < 0x20:
			return dst, fmt.Errorf("%w: unescaped control byte 0x%02x", ErrInvalidEscape, c)
		case c == '\\':
			need, complete, err := inspectEscape(src, eof)
			if err != nil {
				return dst, err
			}
			if !complete {
				// 剩余字节不足以确定完整转义（或高代理等待后续低代理），暂存到 pending。
				u.nPend = copy(u.pending[:], src)
				return dst, nil
			}
			var decoded [maxEscapeBytes]byte
			out, err := jsonparser.Unescape(src[:need], decoded[:])
			if err != nil {
				return dst, fmt.Errorf("%w: %v", ErrInvalidEscape, err)
			}
			dst = append(dst, out...)
			src = src[need:]
		}
	}
	return dst, nil
}

// flushPending 尝试结合新到来的 src 字节完成挂起的转义序列。
func (u *ChunkUnescaper) flushPending(dst, src []byte, eof bool) ([]byte, []byte, error) {
	for u.nPend > 0 {
		// 从 src 补足到最多 maxEscapeBytes 字节以便完整判断。
		take := min(len(src), maxEscapeBytes-u.nPend)
		var scratch [maxEscapeBytes]byte
		n := copy(scratch[:], u.pending[:u.nPend])
		n += copy(scratch[n:], src[:take])

		need, complete, err := inspectEscape(scratch[:n], eof)
		if err != nil {
			return dst, src, err
		}
		if !complete {
			// 仍然不够，把新读入的字节并入 pending，消耗完 src。
			u.nPend = copy(u.pending[:], scratch[:n])
			return dst, src[take:], nil
		}

		var decoded [maxEscapeBytes]byte
		out, err := jsonparser.Unescape(scratch[:need], decoded[:])
		if err != nil {
			return dst, src, fmt.Errorf("%w: %v", ErrInvalidEscape, err)
		}
		dst = append(dst, out...)

		// 计算这次实际消耗了多少 pending 与 src 字节。
		if need >= u.nPend {
			consumedSrc := need - u.nPend
			u.nPend = 0
			src = src[consumedSrc:]
		} else {
			// 罕见情况：高代理原本在 pending 里带了非 \u 字符（实际上不会超过 6 字节，但保持通用）。
			rem := u.nPend - need
			copy(u.pending[:], u.pending[need:u.nPend])
			u.nPend = rem
		}
	}
	return dst, src, nil
}

// scanPlainJSONChunk 返回 src 开头连续的无需反转义且合法的普通字节长度。
func scanPlainJSONChunk(src []byte) int {
	// 快速路径：无反斜杠且全部为常见可见 ASCII 时可整段拷贝。
	for i := 0; i < len(src); i++ {
		c := src[i]
		if c == '\\' || c == '"' || c < 0x20 {
			return i
		}
	}
	return len(src)
}

// inspectEscape 检查以 '\' 开头的转义切片 s：
//   - 若已经构成完整且合法的转义序列（复用 text.go 的 escapeLen / surrogate），返回 (序列字节数, true, nil)；
//   - 若需要更多字节且 !eof，返回 (0, false, nil)；
//   - 若语法非法或 eof 下截断，返回 ErrInvalidEscape。
func inspectEscape(s []byte, eof bool) (need int, complete bool, err error) {
	if len(s) < 2 {
		if eof {
			return 0, false, fmt.Errorf("%w: truncated escape at EOF", ErrInvalidEscape)
		}
		return 0, false, nil
	}
	switch s[1] {
	case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
		return 2, true, nil
	case 'u':
		if len(s) < 6 {
			for i := 2; i < len(s); i++ {
				if !isHex(s[i]) {
					return 0, false, fmt.Errorf("%w: invalid hex digit %q in \\u escape", ErrInvalidEscape, s[i])
				}
			}
			if eof {
				return 0, false, fmt.Errorf("%w: truncated \\u escape at EOF", ErrInvalidEscape)
			}
			return 0, false, nil
		}
		for i := 2; i < 6; i++ {
			if !isHex(s[i]) {
				return 0, false, fmt.Errorf("%w: invalid hex digit %q in \\u escape", ErrInvalidEscape, s[i])
			}
		}
		// 若是 UTF-16 高代理（\uD800..\uDBFF），需向前看最多 6 字节以判断是否紧跟低代理（\uDC00..\uDFFF）。
		if surrogate(string(s[2:6]), "89abAB") {
			if len(s) < maxEscapeBytes {
				if !eof {
					// 如果后续已出现的字节明显不是 "\u" + 低代理前缀，则可提前确定为孤立高代理。
					if len(s) >= 7 && s[6] != '\\' {
						return 6, true, nil
					}
					if len(s) >= 8 && s[7] != 'u' {
						return 6, true, nil
					}
					if len(s) >= 9 && s[8] != 'd' && s[8] != 'D' {
						return 6, true, nil
					}
					if len(s) >= 10 && bytes.IndexByte([]byte("cdefCDEF"), s[9]) < 0 {
						return 6, true, nil
					}
					return 0, false, nil
				}
				// eof 且长度不足 12：作为孤立高代理按 6 字节解码，剩余字节由外层继续校验。
				return 6, true, nil
			}
			// 长度 >= 12，复用 text.go 的 escapeLen 精确判定代理对（12 字节）或孤立高代理（6 字节）。
			if s[6] == '\\' && s[7] == 'u' {
				if surrogate(string(s[8:12]), "cdefCDEF") {
					// 校验低代理 4 位十六进制合法性。
					if isHex(s[8]) && isHex(s[9]) && isHex(s[10]) && isHex(s[11]) {
						return escapeLen(string(s[:maxEscapeBytes])), true, nil
					}
				}
			}
			return 6, true, nil
		}
		return 6, true, nil
	default:
		return 0, false, fmt.Errorf("%w: unknown escape \\%c", ErrInvalidEscape, s[1])
	}
}

// defaultUnescapeBufSize 是 UnescapeReader 的固定读写缓冲区大小（32 KiB）。
const defaultUnescapeBufSize = 32 << 10

// maxConsecutiveEmptyReads 防止异常底层 io.Reader 持续返回 (0, nil) 导致死循环。
const maxConsecutiveEmptyReads = 100

// UnescapeReader 把底层 io.Reader 提供的 JSON 字符串原文（不含引号）流式反转义为 io.Reader。
// 内部缓冲区大小固定，适合 cchp-vips 对百兆级 json_base64 图片做常数内存流式解码。
type UnescapeReader struct {
	r    io.Reader
	u    ChunkUnescaper
	in   []byte
	out  []byte
	off  int
	eof  bool
	done bool
}

// NewUnescapeReader 返回流式反转义 r 的读取器。
func NewUnescapeReader(r io.Reader) *UnescapeReader {
	return NewUnescapeReaderSize(r, defaultUnescapeBufSize)
}

// NewUnescapeReaderSize 返回指定内部读取块大小的流式反转义读取器。
func NewUnescapeReaderSize(r io.Reader, bufSize int) *UnescapeReader {
	if bufSize < maxEscapeBytes {
		bufSize = defaultUnescapeBufSize
	}
	return &UnescapeReader{
		r:   r,
		in:  make([]byte, bufSize),
		out: make([]byte, 0, bufSize+maxEscapeBytes),
	}
}

// Read 实现 io.Reader，从底层流按块读取并输出反转义后的字节。
func (ur *UnescapeReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	emptyReads := 0
	for {
		if ur.off < len(ur.out) {
			n := copy(p, ur.out[ur.off:])
			ur.off += n
			if ur.off == len(ur.out) {
				ur.out = ur.out[:0]
				ur.off = 0
			}
			return n, nil
		}
		if ur.done {
			return 0, io.EOF
		}
		n, readErr := ur.r.Read(ur.in)
		isEOF := errors.Is(readErr, io.EOF)
		if readErr != nil && !isEOF {
			return 0, readErr
		}
		if n == 0 && !isEOF {
			emptyReads++
			if emptyReads > maxConsecutiveEmptyReads {
				return 0, io.ErrNoProgress
			}
			continue
		}
		emptyReads = 0
		if isEOF {
			ur.eof = true
		}
		var err error
		ur.out, err = ur.u.Append(ur.out[:0], ur.in[:n], ur.eof)
		ur.off = 0
		if err != nil {
			return 0, err
		}
		if ur.eof {
			ur.done = true
			if len(ur.out) == 0 {
				return 0, io.EOF
			}
		}
	}
}
