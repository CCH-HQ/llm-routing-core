// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"encoding/base64"
	"fmt"
	"mime"
	"strings"

	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

// MediaTypeToExtension handles media type to extension.
func MediaTypeToExtension(mediaType string) string {
	base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(mediaType)), ";")
	_, sub, _ := strings.Cut(strings.TrimSpace(base), "/")
	switch sub {
	case "mpeg":
		return "mp3"
	case "x-wav":
		return "wav"
	case "opus":
		return "ogg"
	case "mp4", "x-m4a":
		return "m4a"
	case "svg+xml":
		return "svg"
	case "jpg":
		return "jpeg"
	}
	return sub
}

// ExtensionToMediaType handles extension to media type.
func ExtensionToMediaType(filename string) string {
	idx := strings.LastIndexByte(filename, '.')
	if idx < 0 {
		return "application/octet-stream"
	}
	ext := strings.ToLower(filename[idx:])
	switch ext {
	case ".mp3":
		return "audio/mpeg"
	case ".m4a":
		return "audio/mp4"
	case ".wav":
		return "audio/wav"
	case ".ogg", ".oga":
		return "audio/ogg"
	case ".webm":
		return "audio/webm"
	case ".flac":
		return "audio/flac"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".svg":
		return "image/svg+xml"
	}
	if t := mime.TypeByExtension(ext); t != "" {
		mt, _, _ := strings.Cut(t, ";")
		return mt
	}
	return "application/octet-stream"
}

type GeneratedImage struct {
	URL       string
	Base64    string
	MediaType string
}

// GeneratedImageOf handles generated image of.
func GeneratedImageOf(mediaType string, data *v4.LanguageModelContentData) (GeneratedImage, bool) {
	if data == nil {
		return GeneratedImage{}, false
	}
	return generatedImage(mediaType, data.Type == v4.LanguageModelContentDataTypeURL, data.Data, Deref(data.URL))
}

// GeneratedStreamImageOf handles generated stream image of.
func GeneratedStreamImageOf(mediaType string, data *v4.LanguageModelStreamPartData) (GeneratedImage, bool) {
	if data == nil {
		return GeneratedImage{}, false
	}
	return generatedImage(mediaType, data.Type == v4.LanguageModelStreamPartDataTypeURL, data.Data, Deref(data.URL))
}

func generatedImage(mediaType string, isURL bool, data, url string) (GeneratedImage, bool) {
	if !isURL {
		if mt, b64, ok := ParseDataURL(data); ok {
			if mediaType == "" {
				mediaType = mt
			}
			data = b64
		}
	}
	if TopLevelMediaType(mediaType) != "image" {
		return GeneratedImage{}, false
	}
	if isURL {
		if url == "" {
			return GeneratedImage{}, false
		}
		return GeneratedImage{URL: url, MediaType: mediaType}, true
	}
	if data == "" {
		return GeneratedImage{}, false
	}
	return GeneratedImage{URL: DataURL(mediaType, data), Base64: data, MediaType: mediaType}, true
}

// Markdown handles markdown.
func (g GeneratedImage) Markdown() string {
	return "![generated image](" + g.URL + ")"
}

// DecodeBase64 decodes base64 from wire format.
func DecodeBase64(field, s string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("%s: invalid base64: %w", field, err)
	}
	return b, nil
}

// StdBase64 handles std base64.
// See https://protobuf.dev/programming-guides/json/
func StdBase64(s string) string {
	pad := 0
	switch len(s) % 4 {
	case 2:
		pad = 2
	case 3:
		pad = 1
	}
	if pad == 0 && strings.IndexByte(s, '-') < 0 && strings.IndexByte(s, '_') < 0 {
		return s
	}
	var sb strings.Builder
	sb.Grow(len(s) + pad)
	start := 0
	for i := range len(s) {
		var std byte
		switch s[i] {
		case '-':
			std = '+'
		case '_':
			std = '/'
		default:
			continue
		}
		sb.WriteString(s[start:i])
		sb.WriteByte(std)
		start = i + 1
	}
	sb.WriteString(s[start:])
	sb.WriteString("=="[:pad])
	return sb.String()
}

// CanonicalBase64 handles canonical base64.
func CanonicalBase64(s string) (std string, ok bool) {
	if !validBase64(s) {
		return s, false
	}
	return StdBase64(s), true
}

func validBase64(s string) bool {
	end := len(s)
	for end > 0 && len(s)-end < 2 && s[end-1] == '=' {
		end--
	}
	last := 0
	for i := range end {
		if last = base64Value(s[i]); last < 0 {
			return false
		}
	}
	return validBase64Tail(end, len(s)-end, last)
}

func validBase64Tail(length, padding, last int) bool {
	if length == 0 || (padding > 0 && (length+padding)%4 != 0) {
		return false
	}
	// 末组不足四个字符时，最后一个字符中未使用的位必须为零。
	switch length % 4 {
	case 1:
		return false
	case 2:
		return last&0xF == 0
	case 3:
		return last&0x3 == 0
	default:
		return true
	}
}

func base64Value(c byte) int {
	switch {
	case c >= 'A' && c <= 'Z':
		return int(c - 'A')
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 26
	case c >= '0' && c <= '9':
		return int(c-'0') + 52
	case c == '+' || c == '-':
		return 62
	case c == '/' || c == '_':
		return 63
	}
	return -1
}

// PartFilename handles part filename.
func PartFilename(index int, mediaType string) string {
	if mediaType == "application/pdf" {
		return fmt.Sprintf("part-%d.pdf", index)
	}
	return fmt.Sprintf("part-%d", index)
}
