// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package contextbreakdown

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"strings"

	_ "golang.org/x/image/webp"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/protocol/tracebuild"
)

const (
	mediaBase64CharsPerToken = 1000
	documentBytesPerPage     = 100 * 1024
	documentTokensPerPage    = 1500
)

const (
	sourceInline = "inline"
	sourceURL    = "url"
	sourceFile   = "file"
)

type media struct {
	payload   string
	mediaType string
	source    string
	text      string
}

var inlineKeys = []string{"source.data", "image_url.url", "image_url", "input_audio.data", "file.file_data", "file_data", "inlineData.data", "result"}

func mediaOf(part gjson.Result) media {
	m := media{mediaType: part.Get("source.media_type").String()}
	switch src := part.Get("source"); src.Get("type").String() {
	case "text":
		m.text, m.source = src.Get("data").String(), sourceInline
		return m
	case "content":
		var texts []string
		src.Get("content").ForEach(func(_, item gjson.Result) bool {
			texts = append(texts, item.Get("text").String())
			return true
		})
		m.text, m.source = joinText(texts...), sourceInline
		return m
	case "url":
		m.source = sourceURL
		return m
	case "file":
		m.source = sourceFile
		return m
	}
	for _, key := range inlineKeys {
		v := part.Get(key)
		if v.Type != gjson.String || v.Str == "" {
			continue
		}
		if rest, ok := strings.CutPrefix(v.Str, "data:"); ok {
			header, payload, _ := strings.Cut(rest, ",")
			mime, _, _ := strings.Cut(header, ";")
			m.payload, m.mediaType, m.source = payload, mime, sourceInline
			return m
		}
		if strings.Contains(key, "url") {
			m.source = sourceURL
			return m
		}
		m.payload, m.source = v.Str, sourceInline
		if mime := part.Get("inlineData.mimeType").String(); mime != "" {
			m.mediaType = mime
		}
		return m
	}
	switch {
	case part.Get("fileData.fileUri").Exists() || part.Get("file_url").Exists():
		m.source = sourceURL
	case part.Get("file_id").Exists() || part.Get("file.file_id").Exists():
		m.source = sourceFile
	}
	return m
}

func (m media) tokens(ctx context.Context, c Counter, typ tracebuild.BlockType) (int64, error) {
	if m.text != "" {
		return c.text(ctx, m.text)
	}
	if m.payload == "" {
		return 0, nil
	}
	switch typ {
	case tracebuild.BlockImage:
		if c.Media != nil {
			return c.Media.ImageTokens(m.payload, m.mediaType, c.Family), nil
		}
		return defaultImageTokens(m.payload, c.Family), nil
	case tracebuild.BlockFile:
		if c.Media != nil {
			return c.Media.DocumentTokens(len(m.payload)), nil
		}
		return defaultDocumentTokens(len(m.payload)), nil
	default:
		return int64(len(m.payload) / mediaBase64CharsPerToken), nil
	}
}

func defaultDocumentTokens(base64Len int) int64 {
	decoded := base64Len * 3 / 4
	if decoded <= 0 {
		return 0
	}
	pages := (decoded + documentBytesPerPage - 1) / documentBytesPerPage
	return int64(pages * documentTokensPerPage)
}

func defaultImageTokens(payload, family string) int64 {
	headerPrefix := payload
	if len(headerPrefix) > 4096 {
		headerPrefix = headerPrefix[:4096]
	}
	raw, err := base64.StdEncoding.DecodeString(headerPrefix)
	if err != nil {
		if alt, _ := base64.RawStdEncoding.DecodeString(strings.TrimRight(headerPrefix, "=")); len(alt) > len(raw) {
			raw = alt
		}
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		n := len(payload) / mediaBase64CharsPerToken
		if n <= 0 {
			return 1
		}
		return int64(n)
	}
	w, h := float64(cfg.Width), float64(cfg.Height)
	switch family {
	case "anthropic":
		if w > 1568 || h > 1568 {
			scale := math.Min(1568/w, 1568/h)
			w, h = math.Floor(w*scale), math.Floor(h*scale)
		}
		return int64(math.Ceil((w * h) / 750))
	case "gemini":
		if w <= 384 && h <= 384 {
			return 258
		}
		tiles := math.Ceil(w/768) * math.Ceil(h/768)
		return int64(tiles * 258)
	default:
		if w > 2048 || h > 2048 {
			scale := math.Min(2048/w, 2048/h)
			w, h = w*scale, h*scale
		}
		if minSide := math.Min(w, h); minSide > 768 {
			scale := 768 / minSide
			w, h = w*scale, h*scale
		}
		tiles := math.Ceil(w/512) * math.Ceil(h/512)
		return int64(85 + 170*tiles)
	}
}

func (m media) bytes() int64 {
	if m.text != "" {
		return int64(len(m.text))
	}
	return int64(len(m.payload)) * 3 / 4
}

func nestedMediaType(part gjson.Result) (tracebuild.BlockType, bool) {
	switch part.Get("type").String() {
	case "image", "input_image":
		return tracebuild.BlockImage, true
	case "document", "input_file":
		return tracebuild.BlockFile, true
	}
	return "", false
}
