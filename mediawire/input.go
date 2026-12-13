// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediawire

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path"
	"strings"
)

// InputEncoding 表示媒体输入引用的字节编码方式（§6.2）。
type InputEncoding string

const (
	// EncodingRaw 表示原始二进制媒体字节。
	EncodingRaw InputEncoding = "raw"
	// EncodingBase64 表示无 JSON 转义的 base64 文本（允许含 CR/LF）。
	EncodingBase64 InputEncoding = "base64"
	// EncodingJSONBase64 表示含 JSON 转义的 base64 字符串内容，需先经 jsondoc 按块反转义再解码。
	EncodingJSONBase64 InputEncoding = "json_base64"
)

// Valid 报告 e 是否为合法的输入编码方式。
func (e InputEncoding) Valid() bool {
	switch e {
	case EncodingRaw, EncodingBase64, EncodingJSONBase64:
		return true
	default:
		return false
	}
}

// InputRoot 指定文件型输入引用所在的共享卷根目录（§7.3：读取用 os.OpenRoot 限定在三个卷内）。
type InputRoot string

const (
	RootScratch     InputRoot = "scratch"
	RootNode        InputRoot = "node"
	RootTaskResults InputRoot = "task_results"
)

// Valid 报告 r 是否为合法的共享卷标识。
func (r InputRoot) Valid() bool {
	switch r {
	case RootScratch, RootNode, RootTaskResults:
		return true
	default:
		return false
	}
}

// InputRef 是交给媒体处理容器的输入位置描述（§6.2）：
//   - 文件/区间引用：Root（可选，缺省按挂载根路径校验）+ Path + Offset + Length（Length==0 且 Offset==0 表示整文件）+ Encoding；
//   - 流式输入（堆上小请求体等）：Stream=true，字节随 HTTP 请求体直接流式发送，Length 为字节长度（可为 0 表示未知直到 EOF）。
type InputRef struct {
	Root     InputRoot     `json:"root,omitempty"`
	Path     string        `json:"path,omitempty"`
	Offset   int64         `json:"offset,omitempty"`
	Length   int64         `json:"length,omitempty"`
	Encoding InputEncoding `json:"encoding,omitempty"`
	Stream   bool          `json:"stream,omitempty"`
}

// EffectiveEncoding 返回未显式指定时默认按 EncodingRaw 处理的编码方式。
func (r InputRef) EffectiveEncoding() InputEncoding {
	if r.Encoding == "" {
		return EncodingRaw
	}
	return r.Encoding
}

// Validate 校验输入引用的基本合法性，并在传输层提前拦截路径穿越与非法偏移。
func (r InputRef) Validate() error {
	if r.Encoding != "" && !r.Encoding.Valid() {
		return fmt.Errorf("mediawire: invalid input encoding %q", r.Encoding)
	}
	if r.Root != "" && !r.Root.Valid() {
		return fmt.Errorf("mediawire: invalid input root %q", r.Root)
	}
	if r.Offset < 0 {
		return fmt.Errorf("mediawire: negative input offset %d", r.Offset)
	}
	if r.Length < 0 {
		return fmt.Errorf("mediawire: negative input length %d", r.Length)
	}
	if r.Offset > math.MaxInt64-r.Length {
		return fmt.Errorf("mediawire: input span offset %d plus length %d overflows", r.Offset, r.Length)
	}
	if r.Stream {
		if r.Path != "" || r.Root != "" {
			return errors.New("mediawire: stream input must not set path or root")
		}
		if r.Offset != 0 {
			return fmt.Errorf("mediawire: stream input must have zero offset, got %d", r.Offset)
		}
		return nil
	}
	if r.Path == "" {
		return errors.New("mediawire: file input requires non-empty path")
	}
	if err := ValidateRelativeOrScopedPath(r.Path, r.Root != ""); err != nil {
		return err
	}
	if r.Offset > 0 && r.Length == 0 {
		return errors.New("mediawire: file span with positive offset requires positive length")
	}
	return nil
}

// ValidateRelativeOrScopedPath 校验路径不含 NUL、反斜杠或 ".." 越界段；
// 当 mustBeRelative 为 true 时（指定了 Root 或用于 media-out/ 相对输出路径），同时拒绝绝对路径。
func ValidateRelativeOrScopedPath(p string, mustBeRelative bool) error {
	if p == "" {
		return errors.New("mediawire: empty path")
	}
	if strings.IndexByte(p, 0) >= 0 {
		return errors.New("mediawire: path contains NUL byte")
	}
	if strings.ContainsRune(p, '\\') {
		return errors.New("mediawire: path must use slash separators")
	}
	if mustBeRelative && strings.HasPrefix(p, "/") {
		return fmt.Errorf("mediawire: path %q must be relative to its root", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return fmt.Errorf("mediawire: path %q must not contain parent traversal", p)
		}
	}
	cleaned := path.Clean(p)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return fmt.Errorf("mediawire: invalid path %q", p)
	}
	return nil
}

// EncodeMetaHeader 把请求元数据编码为可放入 HeaderRequestMeta（X-CCHP-Media-Meta）的 base64url 字符串。
func EncodeMetaHeader(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("mediawire: marshal meta header: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// DecodeMetaHeader 从 HeaderRequestMeta 的值解码请求元数据 JSON 到 dst。
func DecodeMetaHeader(header string, dst any) error {
	if strings.TrimSpace(header) == "" {
		return errors.New("mediawire: empty meta header")
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(header))
	if err != nil {
		return fmt.Errorf("mediawire: decode meta header base64: %w", err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("mediawire: unmarshal meta header JSON: %w", err)
	}
	return nil
}
