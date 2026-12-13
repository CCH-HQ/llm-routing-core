// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"encoding/base64"
	"iter"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"unicode"
)

// MaxInlineURIHeaderBytes 限制去掉前导空白后 data: URL 从协议名到逗号的解码字节数。
const MaxInlineURIHeaderBytes = 1024

// InvalidInlineURIError 标记必须由网关直接拒绝的 URL 槽内联载荷错误。
type InvalidInlineURIError struct {
	UnsupportedError
}

func (e *InvalidInlineURIError) Unwrap() error { return &e.UnsupportedError }

func invalidInlineURI(field, reason string) error {
	return &InvalidInlineURIError{UnsupportedError{Field: field, Reason: reason}}
}

// IsDataURI 仅在媒体 URL 槽中使用；普通文本不参与媒体转换。
func IsDataURI(value string) bool {
	return hasDataScheme(strings.TrimLeftFunc(value, unicode.IsSpace))
}

func hasDataScheme(value string) bool {
	return len(value) >= 5 && strings.EqualFold(value[:5], "data:")
}

// SplitNativeDataURI 识别协议原生支持的 data URL 载体，保留上游接受的载荷拼写。
func SplitNativeDataURI(uri string) (mediaType, data string, ok bool) {
	header, payload, inline, err := splitInlineURI(uri, "")
	if !inline || err != nil {
		return "", "", false
	}
	semi := strings.LastIndexByte(header, ';')
	if semi < 0 || !strings.EqualFold(header[semi+1:], "base64") {
		return "", "", false
	}
	rawType, _, _ := strings.Cut(header[:semi], ";")
	mt := inlineMIME(rawType)
	if mt == "" {
		mt = rawType
	}
	if genericInlineMIME(mt) {
		if detected := sniffInlineMIME(payload); detected != "" {
			mt = detected
		} else if mt == "" {
			mt = "image/*"
		}
	}
	return mt, payload, true
}

// ParseInlineURI 校验 URL 槽中的内联载荷。已是标准 base64 时直接引用原字符串，
// 仅在媒体类型缺失或过于宽泛时解码固定长度的前缀。
func ParseInlineURI(uri, declaration, family, field string) (mediaType, data string, inline bool, err error) {
	header, payload, inline, err := splitInlineURI(uri, field)
	if !inline || err != nil {
		return "", "", inline, err
	}
	mediaType, data, err = ParseInlinePayload(header, payload, declaration, family, field)
	return mediaType, data, true, err
}

func splitInlineURI(uri, field string) (header, payload string, inline bool, err error) {
	uri = strings.TrimLeftFunc(uri, unicode.IsSpace)
	if !hasDataScheme(uri) {
		return "", "", false, nil
	}
	comma := strings.IndexByte(uri[5:min(len(uri), MaxInlineURIHeaderBytes)], ',')
	if comma < 0 {
		reason := "expected a data URI with a base64 payload"
		if len(uri) >= MaxInlineURIHeaderBytes {
			reason = "data URI header exceeds the size limit"
		}
		return "", "", true, invalidInlineURI(field, reason)
	}
	return uri[5 : 5+comma], uri[6+comma:], true, nil
}

// ParseInlinePayload 校验已定位的 data URI 头部和载荷，允许调用方分别引用不同请求体区段。
func ParseInlinePayload(header, payload, declaration, family, field string) (mediaType, data string, err error) {
	mediaType, err = InspectInlinePayload(header, payload, declaration, family, field)
	if err != nil {
		return "", "", err
	}
	return mediaType, StdBase64(payload), nil
}

// InspectInlinePayload 与 ParseInlinePayload 使用相同的校验和类型解析规则，但不转码载荷。
func InspectInlinePayload(header, payload, declaration, family, field string) (mediaType string, err error) {
	uriType, err := inspectInlineURIContent(header, payload, field)
	if err != nil {
		return "", err
	}
	return resolveInlineMIME(uriType, payload, declaration, family, field)
}

// InspectInlinePayloadChunks 校验已解码的 JSON 字符串片段，仅保留嗅探所需的固定前缀。
func InspectInlinePayloadChunks(header string, chunks iter.Seq[string], declaration, family, field string) (string, int64, error) {
	uriType, err := inlineURIHeaderType(header, field)
	if err != nil {
		return "", 0, err
	}
	var prefix [inlineSniffEncodedLimit]byte
	n := 0
	length, padding, last := 0, 0, 0
	for chunk := range chunks {
		n += copy(prefix[n:], chunk)
		for i := range len(chunk) {
			switch value := base64Value(chunk[i]); {
			case chunk[i] == '=' && padding < 2:
				padding++
			case value >= 0 && padding == 0:
				last = value
				length++
			default:
				return "", 0, invalidInlineBase64(field)
			}
		}
	}
	if !validBase64Tail(length, padding, last) {
		return "", 0, invalidInlineBase64(field)
	}
	mt, err := resolveInlineMIME(uriType, string(prefix[:n]), declaration, family, field)
	return mt, int64(length) * 6 / 8, err
}

func resolveInlineMIME(uriType, payload, declaration, family, field string) (string, error) {
	declaredType := inlineMIME(declaration)
	if declaration != "" && declaredType == "" {
		return "", invalidInlineURI(field, "invalid declared media type")
	}

	mediaType := uriType
	if genericInlineMIME(mediaType) {
		mediaType = declaredType
	}
	if genericInlineMIME(mediaType) {
		mediaType = sniffInlineMIME(payload)
	}
	if mediaType == "" {
		mediaType = "application/octet-stream"
		switch {
		case family != "":
			mediaType = family + "/*"
		case strings.HasSuffix(declaredType, "/*"):
			mediaType = declaredType
		case strings.HasSuffix(uriType, "/*"):
			mediaType = uriType
		}
	}
	if !matchesInlineMIME(uriType, mediaType) || !matchesInlineMIME(declaredType, mediaType) ||
		(family != "" && TopLevelMediaType(mediaType) != family) {
		return "", invalidInlineURI(field, "data URI media type conflicts with the declared media type or part type")
	}
	return mediaType, nil
}

// RecoverStoredInlineURI 用于历史记录：旧版解码器可能曾为 URL 填入默认 MIME，优先取 URI 或载荷证据。
func RecoverStoredInlineURI(uri, declaration string) (mediaType, data string, ok bool) {
	header, payload, inline, err := splitInlineURI(uri, "")
	if !inline || err != nil {
		return "", "", false
	}
	uriType, err := inspectInlineURIContent(header, payload, "")
	if err != nil {
		return "", "", false
	}
	mediaType = uriType
	if genericInlineMIME(mediaType) {
		mediaType = sniffInlineMIME(payload)
		if mediaType == "" {
			mediaType = inlineMIME(declaration)
		}
		if mediaType == "" {
			mediaType = uriType
		}
		if mediaType == "" {
			mediaType = "application/octet-stream"
		}
	}
	return mediaType, StdBase64(payload), true
}

func inspectInlineURIContent(header, payload, field string) (string, error) {
	mt, err := inlineURIHeaderType(header, field)
	if err != nil {
		return "", err
	}
	if !validBase64(payload) {
		return "", invalidInlineBase64(field)
	}
	return mt, nil
}

func invalidInlineBase64(field string) error {
	return invalidInlineURI(field, "invalid base64 payload in data URI")
}

func inlineURIHeaderType(header, field string) (string, error) {
	reject := func(reason string) (string, error) {
		return "", invalidInlineURI(field, reason)
	}
	if 5+len(header)+1 > MaxInlineURIHeaderBytes {
		return reject("data URI header exceeds the size limit")
	}
	semi := strings.LastIndexByte(header, ';')
	if semi < 0 || !strings.EqualFold(header[semi+1:], "base64") {
		return reject("expected a data URI with a base64 payload")
	}
	rawType := header[:semi]
	if strings.HasPrefix(rawType, ";") {
		rawType = "text/plain" + rawType
	}
	uriType := inlineMIME(rawType)
	if rawType != "" && uriType == "" {
		return reject("invalid media type in data URI")
	}
	return uriType, nil
}

func inlineMIME(value string) string {
	if value == "" {
		return ""
	}
	mt, _, err := mime.ParseMediaType(value)
	if err != nil || !strings.Contains(mt, "/") {
		return ""
	}
	switch mt {
	case "image/jpg":
		return "image/jpeg"
	case "application/x-pdf":
		return "application/pdf"
	case "audio/x-wav", "audio/wave":
		return "audio/wav"
	case "audio/mp3":
		return "audio/mpeg"
	case "binary/octet-stream":
		return "application/octet-stream"
	}
	return mt
}

func genericInlineMIME(mt string) bool {
	return mt == "" || mt == "application/octet-stream" || strings.HasSuffix(mt, "/*")
}

func matchesInlineMIME(constraint, actual string) bool {
	if family, ok := strings.CutSuffix(constraint, "/*"); ok {
		return family == "*" || TopLevelMediaType(actual) == family
	}
	return genericInlineMIME(constraint) || constraint == actual
}

const inlineSniffEncodedLimit = 684 // 513 decoded bytes, enough for http.DetectContentType.

func sniffInlineMIME(data string) string {
	var head [inlineSniffEncodedLimit / 4 * 3]byte
	prefix := StdBase64(data[:min(len(data), inlineSniffEncodedLimit)])
	n, _ := base64.StdEncoding.Decode(head[:], []byte(prefix))
	mt := inlineMIME(http.DetectContentType(head[:n]))
	switch TopLevelMediaType(mt) {
	case "image", "audio", "video":
		return mt
	}
	if mt == "application/pdf" {
		return mt
	}
	return ""
}

// GoogleFileURI 区分 Gemini Files API 与 Vertex AI 的 GCS 引用。签名 HTTP(S) 链接按原值保留。
func GoogleFileURI(value string) (filesAPI, cloudStorage bool) {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "files/") {
		return true, false
	}
	if len(value) >= len("gs://") && strings.EqualFold(value[:len("gs://")], "gs://") {
		return false, true
	}
	scheme, _, ok := strings.Cut(value, "://")
	if !ok || (!strings.EqualFold(scheme, "https") && !strings.EqualFold(scheme, "http")) {
		return false, false
	}
	u, err := url.Parse(value)
	if err != nil || u.Host == "" {
		return false, false
	}
	path := strings.ToLower(u.Path)
	if !strings.Contains(path, "/files/") {
		return false, false
	}
	const googleHost = "generativelanguage.googleapis.com"
	host := strings.ToLower(u.Hostname())
	if host == googleHost || strings.HasSuffix(host, "."+googleHost) {
		return true, false
	}
	// 代理链接可把实际 Google 主机保存在路径段中；查询参数和片段仍是外部链接的一部分。
	_, routedPath, proxy := strings.Cut(path, "/"+googleHost+"/")
	return proxy && (strings.HasPrefix(routedPath, "files/") || strings.Contains(routedPath, "/files/")), false
}
