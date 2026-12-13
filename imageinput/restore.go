// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imageinput

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
)

// §6.5 转换路径图片外置标记的固定格式常量：
//
//	"CCHPIMG" (7 字节) + 96 位请求随机数十六进制 (24 字节) + 8 位十六进制图片序号 (8 字节) + 补 "A" 至 4 的倍数 (1 字节) = 40 字节。
//
// 全部字符均属于标准 base64 字符集且不含 JSON 需转义字符。
const (
	MarkerPrefix     = "CCHPIMG"
	MarkerNonceBytes = 12 // 96 位
	MarkerLength     = 40 // 7 + 24 + 8 + 1，为 4 的倍数
)

var (
	// ErrDuplicateMarker 表示同一个外置图片标记在编码结果中出现多于 1 次（转换器缺陷，§6.5）。
	ErrDuplicateMarker = errors.New("imageinput: externalized image marker appeared more than once")
	// ErrDuplicateSourceMarker 表示传入 Restore 的 sources 列表里包含重复标记。
	ErrDuplicateSourceMarker = errors.New("imageinput: duplicate marker in restore sources")
	// ErrInvalidMarker 表示标记不符合 §6.5 的格式要求。
	ErrInvalidMarker = errors.New("imageinput: invalid externalized image marker")
)

// MarkerNonce 是单次请求的 96 位随机标记盐值。
type MarkerNonce [MarkerNonceBytes]byte

// NewMarkerNonce 从 crypto/rand 生成 96 位随机 MarkerNonce。
func NewMarkerNonce() (MarkerNonce, error) {
	var n MarkerNonce
	if _, err := rand.Read(n[:]); err != nil {
		return MarkerNonce{}, fmt.Errorf("imageinput: generate marker nonce: %w", err)
	}
	return n, nil
}

// FormatMarker 按 §6.5 生成第 order 张图片的外置标记（40 字节，仅含 base64 字符，长度为 4 的倍数）。
func FormatMarker(nonce MarkerNonce, order uint32) string {
	var buf [MarkerLength]byte
	copy(buf[0:7], MarkerPrefix)
	hex.Encode(buf[7:31], nonce[:])
	var ordBytes [4]byte
	binary.BigEndian.PutUint32(ordBytes[:], order)
	hex.Encode(buf[31:39], ordBytes[:])
	buf[39] = 'A'
	return string(buf[:])
}

// ParseMarker 校验并解析 §6.5 外置图片标记。
func ParseMarker(marker string) (nonce MarkerNonce, order uint32, ok bool) {
	if len(marker) != MarkerLength {
		return MarkerNonce{}, 0, false
	}
	if marker[:len(MarkerPrefix)] != MarkerPrefix || marker[MarkerLength-1] != 'A' {
		return MarkerNonce{}, 0, false
	}
	if _, err := hex.Decode(nonce[:], []byte(marker[7:31])); err != nil {
		return MarkerNonce{}, 0, false
	}
	var ordBytes [4]byte
	if _, err := hex.Decode(ordBytes[:], []byte(marker[31:39])); err != nil {
		return MarkerNonce{}, 0, false
	}
	return nonce, binary.BigEndian.Uint32(ordBytes[:]), true
}

// IsValidMarker 报告 marker 是否符合 §6.5 的合法标记格式。
func IsValidMarker(marker string) bool {
	_, _, ok := ParseMarker(marker)
	return ok
}

// RestoreSource 绑定一个外置图片标记及其对应的原始或处理后 base64 数据来源。
type RestoreSource struct {
	Marker string
	// Data 直接引用原请求体的映射区间或结果文件的只读映射页，Restore 过程不复制。
	Data []byte
}

// Restore 按 §6.5 在跨格式转换编码后的小请求体 encoded 中查找外置标记，
// 并生成按位置升序排列的零拷贝 SpanEdit 列表：
//   - 标记出现 0 次（目标模型不支持图片或被替换为文字占位）：静默跳过，不做替换；
//   - 标记出现 1 次：生成指向对应 source.Data 的 SpanEdit；
//   - 标记出现多于 1 次：返回 ErrDuplicateMarker，由调用方按转换错误处理并写决策事件。
func Restore(encoded []byte, sources []RestoreSource) ([]SpanEdit, error) {
	if len(sources) == 0 {
		return nil, nil
	}
	byMarker := make(map[string]RestoreSource, len(sources))
	for _, s := range sources {
		if !IsValidMarker(s.Marker) {
			return nil, fmt.Errorf("%w: %q", ErrInvalidMarker, s.Marker)
		}
		if _, dup := byMarker[s.Marker]; dup {
			return nil, fmt.Errorf("%w: %s", ErrDuplicateSourceMarker, s.Marker)
		}
		byMarker[s.Marker] = s
	}

	prefix := []byte(MarkerPrefix)
	seen := make(map[string]int, len(sources))
	var edits []SpanEdit

	for pos := 0; pos < len(encoded); {
		idx := bytes.Index(encoded[pos:], prefix)
		if idx < 0 {
			break
		}
		start := pos + idx
		if start+MarkerLength > len(encoded) {
			break
		}
		candidate := string(encoded[start : start+MarkerLength])
		src, ok := byMarker[candidate]
		if !ok {
			// 用户文本中偶然出现字面 "CCHPIMG" 但并非本请求的随机标记，前进 1 字节继续查找。
			pos = start + 1
			continue
		}
		seen[candidate]++
		if seen[candidate] > 1 {
			return nil, fmt.Errorf("%w: %s", ErrDuplicateMarker, candidate)
		}
		edits = append(edits, SpanEdit{
			Start: start,
			End:   start + MarkerLength,
			Data:  src.Data,
		})
		pos = start + MarkerLength
	}
	return edits, nil
}
