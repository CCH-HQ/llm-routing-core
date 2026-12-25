// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"

	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"

	_ "golang.org/x/image/webp"

	"github.com/CCH-HQ/llm-routing-core/internal/base64util"
	"github.com/CCH-HQ/llm-routing-core/internal/svgutil"
)

const (
	Resolution05K = "0.5K"
	Resolution1K  = "1K"
	Resolution2K  = "2K"
	Resolution4K  = "4K"
	Resolution8K  = "8K"
)

var GeminiAspectRatios = []string{"1:1", "1:4", "4:1", "1:8", "8:1", "2:3", "3:2", "3:4", "4:3", "4:5", "5:4", "9:16", "16:9", "21:9"}

var ImagenAspectRatios = []string{"1:1", "3:4", "4:3", "9:16", "16:9"}

var resolutionEdges = []struct {
	name string
	edge int64
}{
	{Resolution05K, 512}, {Resolution1K, 1024}, {Resolution2K, 2048}, {Resolution4K, 4096}, {Resolution8K, 8192},
}

// ResolutionLongEdge handles resolution long edge.
func ResolutionLongEdge(resolution string) int64 {
	v := strings.ToUpper(strings.TrimSpace(resolution))
	if v == "512" || v == "512PX" {
		v = Resolution05K
	}
	for _, r := range resolutionEdges {
		if v == strings.ToUpper(r.name) {
			return r.edge
		}
	}
	return 0
}

// ResolutionFor handles resolution for.
func ResolutionFor(longEdge int64) string {
	if longEdge <= 0 {
		return ""
	}
	for _, r := range resolutionEdges {
		if longEdge <= r.edge {
			return r.name
		}
	}
	return Resolution8K
}

// ParseSize parses size from its wire or text representation.
func ParseSize(size string) (width, height int64, ok bool) {
	v := strings.ToLower(strings.TrimSpace(size))
	for _, sep := range []string{"x", "*"} {
		w, h, found := strings.Cut(v, sep)
		if !found {
			continue
		}
		wi, errW := strconv.ParseInt(strings.TrimSpace(w), 10, 64)
		hi, errH := strconv.ParseInt(strings.TrimSpace(h), 10, 64)
		if errW != nil || errH != nil || wi <= 0 || hi <= 0 {
			return 0, 0, false
		}
		return wi, hi, true
	}
	return 0, 0, false
}

// ParseAspectRatio parses aspect ratio from its wire or text representation.
func ParseAspectRatio(ratio string) (w, h int64, ok bool) {
	a, b, found := strings.Cut(strings.TrimSpace(ratio), ":")
	if !found {
		return 0, 0, false
	}
	numW, scaleW, okW := parseAspectComponent(a)
	numH, scaleH, okH := parseAspectComponent(b)
	if !okW || !okH {
		return 0, 0, false
	}
	return numW * scaleH, numH * scaleW, true
}

func parseAspectComponent(raw string) (num, scale int64, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, 0, false
	}
	whole, frac, hasDot := strings.Cut(s, ".")
	if !hasDot {
		v, err := strconv.ParseInt(whole, 10, 64)
		if err != nil || v <= 0 || v > 1_000_000 {
			return 0, 0, false
		}
		return v, 1, true
	}
	if whole == "" || frac == "" || len(frac) > 4 || strings.Contains(frac, ".") {
		return 0, 0, false
	}
	for i := range len(frac) {
		if frac[i] < '0' || frac[i] > '9' {
			return 0, 0, false
		}
	}
	wv, errW := strconv.ParseInt(whole, 10, 64)
	fv, errF := strconv.ParseInt(frac, 10, 64)
	if errW != nil || errF != nil || wv < 0 || wv > 1_000_000 {
		return 0, 0, false
	}
	mult := int64(1)
	for range len(frac) {
		mult *= 10
	}
	total := wv*mult + fv
	if total <= 0 {
		return 0, 0, false
	}
	return total, mult, true
}

// NearestAspectRatio handles nearest aspect ratio.
func NearestAspectRatio(width, height int64, allowed []string) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	target := math.Log(float64(width) / float64(height))
	best, bestDist := "", math.Inf(1)
	for _, ratio := range allowed {
		w, h, ok := ParseAspectRatio(ratio)
		if !ok {
			continue
		}
		if dist := math.Abs(math.Log(float64(w)/float64(h)) - target); dist < bestDist {
			best, bestDist = ratio, dist
		}
	}
	return best
}

// DimensionsFor handles dimensions for.
func DimensionsFor(aspectRatio string, longEdge int64) (width, height int64) {
	if longEdge <= 0 {
		return 0, 0
	}
	w, h, ok := ParseAspectRatio(aspectRatio)
	if !ok {
		return longEdge, longEdge
	}
	if w >= h {
		return longEdge, (longEdge*h + w/2) / w
	}
	return (longEdge*w + h/2) / h, longEdge
}

// Dimensions handles dimensions.
func (p *Params) Dimensions() (width, height int64) {
	if p == nil {
		return 0, 0
	}
	if w, h, ok := ParseSize(p.Size); ok {
		return w, h
	}
	edge := ResolutionLongEdge(p.Resolution)
	if edge == 0 && strings.TrimSpace(p.AspectRatio) == "" {
		return 0, 0
	}
	if edge == 0 {
		edge = ResolutionLongEdge(Resolution1K)
	}
	return DimensionsFor(p.AspectRatio, edge)
}

const (
	QualityLow    = "low"
	QualityMedium = "medium"
	QualityHigh   = "high"
	QualityHD     = "hd"
	QualityXHigh  = "xhigh"
	QualityMax    = "max"
)

// NormalizeQuality handles normalize quality.
func NormalizeQuality(quality string) string {
	switch q := strings.ToLower(strings.TrimSpace(quality)); q {
	case QualityLow, QualityMedium, QualityHigh, QualityHD, QualityXHigh, QualityMax:
		return q
	}
	return ""
}

var formatMediaTypes = map[string]string{
	"png":  "image/png",
	"jpeg": "image/jpeg",
	"jpg":  "image/jpeg",
	"webp": "image/webp",
	"gif":  "image/gif",
	"svg":  "image/svg+xml",
}

// FormatMediaType handles format media type.
func FormatMediaType(format string) string {
	v := strings.ToLower(strings.TrimSpace(format))
	if strings.HasPrefix(v, "image/") {
		return v
	}
	return formatMediaTypes[v]
}

// FormatOf handles format of.
func FormatOf(mediaType string) string {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "image/png":
		return "png"
	case "image/jpeg", "image/jpg":
		return "jpeg"
	case "image/webp":
		return "webp"
	case "image/gif":
		return "gif"
	case "image/svg+xml":
		return "svg"
	}
	return ""
}

// MediaType handles media type.
func MediaType(outputFormat, data string) string {
	if mt := FormatMediaType(outputFormat); mt != "" {
		return mt
	}
	if mt := DataURLMediaType(data); mt != "" {
		return mt
	}
	if mt := sniffMediaType(data); mt != "" {
		return mt
	}
	return "image/png"
}

func sniffMediaType(data string) string {
	payload := StripDataURL(data)
	if payload == "" {
		return ""
	}

	raw, err := base64util.DecodeHead(payload)
	if err != nil {
		return ""
	}
	if svgutil.IsSVG(raw) {
		return "image/svg+xml"
	}
	mt := http.DetectContentType(raw)
	if strings.HasPrefix(mt, "image/") {
		return mt
	}
	return ""
}

// StripDataURL handles strip data URL.
func StripDataURL(value string) string {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "data:") {
		if _, payload, ok := strings.Cut(value, ","); ok {
			return payload
		}
	}
	return value
}

// DataURLMediaType handles data URL media type.
func DataURLMediaType(value string) string {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "data:") {
		return ""
	}
	head, _, _ := strings.Cut(strings.TrimPrefix(value, "data:"), ",")
	mt, _, _ := strings.Cut(head, ";")
	return strings.TrimSpace(mt)
}

type limitedHeadWriter struct {
	buf       []byte
	limit     int
	truncated bool
}

func (w *limitedHeadWriter) Write(p []byte) (int, error) {
	if rem := w.limit - len(w.buf); rem > 0 {
		if len(p) <= rem {
			w.buf = append(w.buf, p...)
		} else {
			w.buf = append(w.buf, p[:rem]...)
			w.truncated = true
		}
	} else if len(p) > 0 {
		w.truncated = true
	}
	return len(p), nil
}

// DecodeDimensions decodes dimensions from wire format in a single bounded pass
// for standard headers and SVG documents.
func DecodeDimensions(data string) (width, height int64, ok bool) {
	payload := StripDataURL(data)
	if payload == "" {
		return 0, 0, false
	}
	head := &limitedHeadWriter{limit: svgutil.MaxScanBytes}
	if _, err := io.Copy(head, base64util.NewDecoder(payload)); err != nil {
		return 0, 0, false
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(head.buf))
	if err == nil && cfg.Width > 0 && cfg.Height > 0 {
		return int64(cfg.Width), int64(cfg.Height), true
	}
	if svgutil.IsSVG(head.buf) {
		return svgutil.ParseDimensions(head.buf)
	}
	if head.truncated {
		cfg, _, err = image.DecodeConfig(base64util.NewDecoder(payload))
		if err == nil && cfg.Width > 0 && cfg.Height > 0 {
			return int64(cfg.Width), int64(cfg.Height), true
		}
	}
	return 0, 0, false
}

// DecodeBytesDimensions decodes bytes dimensions from wire format.
func DecodeBytesDimensions(raw []byte) (width, height int64, ok bool) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err == nil && cfg.Width > 0 && cfg.Height > 0 {
		return int64(cfg.Width), int64(cfg.Height), true
	}
	return svgutil.ParseDimensions(raw)
}

// ErrRefUnreadable indicates ref unreadable.
var ErrRefUnreadable = errors.New("imaging: image reference has no readable content")

// IsRemoteURL reports whether the condition for is remote URL holds.
func IsRemoteURL(value string) bool {
	value = strings.TrimSpace(value)
	return strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://") || strings.HasPrefix(value, "gs://")
}

// RefFromImage handles ref from image.
func RefFromImage(url, data, mediaType string) (Ref, error) {
	ref := Ref{MIMEType: mediaType}
	data = strings.TrimSpace(data)
	if data == "" || IsRemoteURL(data) {
		ref.Source = strings.TrimSpace(firstNonEmpty(url, data))
		if ref.MIMEType == "" {
			ref.MIMEType = "image/png"
		}
		return ref, nil
	}
	if mt := DataURLMediaType(data); mt != "" {
		ref.MIMEType = mt
	}
	raw, err := base64util.Decode(StripDataURL(data))
	if err != nil {
		return Ref{}, fmt.Errorf("imaging: decode inline image: %w", err)
	}
	ref.Data = raw
	if ref.MIMEType == "" {
		if svgutil.IsSVG(raw) {
			ref.MIMEType = "image/svg+xml"
		} else {
			ref.MIMEType = http.DetectContentType(raw)
			if !strings.HasPrefix(ref.MIMEType, "image/") {
				ref.MIMEType = "image/png"
			}
		}
	}
	return ref, nil
}

// Bytes handles bytes.
func (r Ref) Bytes() ([]byte, error) {
	if len(r.Data) > 0 {
		return r.Data, nil
	}
	return nil, ErrRefUnreadable
}

// Content handles content.
func (r Ref) Content() (url, data, mediaType string, err error) {
	mt := r.MIMEType
	if mt == "" {
		mt = "image/png"
	}
	if len(r.Data) == 0 {
		if strings.TrimSpace(r.Source) == "" {
			return "", "", "", ErrRefUnreadable
		}
		return r.Source, "", mt, nil
	}
	return "", "data:" + mt + ";base64," + base64.StdEncoding.EncodeToString(r.Data), mt, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func gcd(a, b int64) int64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}
