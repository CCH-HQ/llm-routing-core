package canonical

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"io"

	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"math/bits"
	"net/http"
	"os"
	"strconv"
	"strings"

	_ "golang.org/x/image/webp"

	"github.com/CCH-HQ/llm-routing-core/internal/base64util"
	"github.com/CCH-HQ/llm-routing-core/internal/svgutil"
)

var GeminiImageAspectRatios = []string{"1:1", "1:4", "4:1", "1:8", "8:1", "2:3", "3:2", "3:4", "4:3", "4:5", "5:4", "9:16", "16:9", "21:9"}

var ImagenAspectRatios = []string{"1:1", "3:4", "4:3", "9:16", "16:9"}

var imageResolutionEdges = []struct {
	name string
	edge int64
}{
	{ImageResolution05K, 512}, {ImageResolution1K, 1024}, {ImageResolution2K, 2048}, {ImageResolution4K, 4096}, {ImageResolution8K, 8192},
}

// ImageResolutionLongEdge handles image resolution long edge.
func ImageResolutionLongEdge(resolution string) int64 {
	v := strings.ToUpper(strings.TrimSpace(resolution))
	if v == "512" || v == "512PX" {
		v = ImageResolution05K
	}
	for _, r := range imageResolutionEdges {
		if v == strings.ToUpper(r.name) {
			return r.edge
		}
	}
	return 0
}

// ImageResolutionFor handles image resolution for.
func ImageResolutionFor(longEdge int64) string {
	if longEdge <= 0 {
		return ""
	}
	for _, r := range imageResolutionEdges {
		if longEdge <= r.edge {
			return r.name
		}
	}
	return ImageResolution8K
}

// ParseImageSize parses image size from its wire or text representation.
func ParseImageSize(size string) (width, height int64, ok bool) {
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

func scaleEdgeRound(longEdge, num, den int64) int64 {
	hi, lo := bits.Mul64(uint64(longEdge), uint64(num))
	lo, carry := bits.Add64(lo, uint64(den)/2, 0)
	hi += carry
	if hi >= uint64(den) {
		return math.MaxInt64
	}
	q, _ := bits.Div64(hi, lo, uint64(den))
	if q > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(q)
}

// ImageDimensionsFor handles image dimensions for.
func ImageDimensionsFor(aspectRatio string, longEdge int64) (width, height int64) {
	if longEdge <= 0 {
		return 0, 0
	}
	w, h, ok := ParseAspectRatio(aspectRatio)
	if !ok {
		return longEdge, longEdge
	}
	if w >= h {
		return longEdge, scaleEdgeRound(longEdge, h, w)
	}
	return scaleEdgeRound(longEdge, w, h), longEdge
}

// ImageRequestDimensions handles image request dimensions.
func ImageRequestDimensions(r *ImageRequest) (width, height int64) {
	if r == nil {
		return 0, 0
	}
	if w, h, ok := ParseImageSize(r.Size); ok {
		return w, h
	}
	edge := ImageResolutionLongEdge(r.Resolution)
	if edge == 0 && strings.TrimSpace(r.AspectRatio) == "" {
		return 0, 0
	}
	if edge == 0 {
		edge = ImageResolutionLongEdge(ImageResolution1K)
	}
	return ImageDimensionsFor(r.AspectRatio, edge)
}

func ImageRequestSizeFixed(r *ImageRequest) bool {
	if r == nil {
		return false
	}
	if _, _, ok := ParseImageSize(r.Size); ok {
		return true
	}
	return ImageResolutionLongEdge(r.Resolution) > 0
}

var ImageLargestLongEdge = imageResolutionEdges[len(imageResolutionEdges)-1].edge

const (
	FieldAuditKindLossy             = "lossy"
	FieldAuditKindImageNotDelivered = "image_not_delivered"
)

const (
	ImageQualityLow    = "low"
	ImageQualityMedium = "medium"
	ImageQualityHigh   = "high"
	ImageQualityHD     = "hd"
	ImageQualityXHigh  = "xhigh"
	ImageQualityMax    = "max"
)

// NormalizeImageQuality handles normalize image quality.
func NormalizeImageQuality(quality string) string {
	switch strings.ToLower(strings.TrimSpace(quality)) {
	case ImageQualityLow:
		return ImageQualityLow
	case ImageQualityMedium:
		return ImageQualityMedium
	case ImageQualityHigh:
		return ImageQualityHigh
	case ImageQualityHD:
		return ImageQualityHD
	case ImageQualityXHigh:
		return ImageQualityXHigh
	case ImageQualityMax:
		return ImageQualityMax
	}
	return ""
}

var imageFormatMediaTypes = map[string]string{
	"png":  "image/png",
	"jpeg": "image/jpeg",
	"jpg":  "image/jpeg",
	"webp": "image/webp",
	"gif":  "image/gif",
	"svg":  "image/svg+xml",
}

// ImageFormatMediaType handles image format media type.
func ImageFormatMediaType(format string) string {
	v := strings.ToLower(strings.TrimSpace(format))
	if strings.HasPrefix(v, "image/") {
		return v
	}
	return imageFormatMediaTypes[v]
}

// ImageFormatOf handles image format of.
func ImageFormatOf(mediaType string) string {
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

// ImageMediaType handles image media type.
func ImageMediaType(outputFormat, data string) string {
	if mt := ImageFormatMediaType(outputFormat); mt != "" {
		return mt
	}
	if mt := DataURLMediaType(data); mt != "" {
		return mt
	}
	if mt := sniffImageMediaType(data); mt != "" {
		return mt
	}
	return "image/png"
}

func sniffImageMediaType(data string) string {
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

// DecodeImageDimensions decodes image dimensions from wire format without buffering
// multi-megabyte payloads into memory.
func DecodeImageDimensions(data string) (width, height int64, ok bool) {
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

// DecodeImageBytesDimensions decodes image bytes dimensions from wire format.
func DecodeImageBytesDimensions(raw []byte) (width, height int64, ok bool) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err == nil && cfg.Width > 0 && cfg.Height > 0 {
		return int64(cfg.Width), int64(cfg.Height), true
	}
	return svgutil.ParseDimensions(raw)
}

// ErrMediaRefUnreadable indicates media ref unreadable.
var ErrMediaRefUnreadable = errors.New("canonical: media reference has no readable content")

// IsRemoteImageURL reports whether the condition for is remote image URL holds.
func IsRemoteImageURL(value string) bool {
	value = strings.TrimSpace(value)
	return strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://") || strings.HasPrefix(value, "gs://")
}

// MediaRefFromImage handles media ref from image.
func MediaRefFromImage(ic ImageContent) (MediaRef, error) {
	ref := MediaRef{Kind: MediaKindImage, MIMEType: ic.MediaType, ReferenceType: ic.ReferenceType}
	data := strings.TrimSpace(ic.Data)
	if data == "" || IsRemoteImageURL(data) {
		ref.SourcePath = strings.TrimSpace(firstNonBlank(ic.URL, data))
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
		return MediaRef{}, fmt.Errorf("canonical: decode inline image: %w", err)
	}
	ref.Inline = raw
	ref.SizeBytes = int64(len(raw))
	if ref.MIMEType == "" {
		ref.MIMEType = ImageMediaType("", data)
	}
	return ref, nil
}

// ReadBytes handles read bytes.
func (m MediaRef) ReadBytes() ([]byte, error) {
	switch {
	case len(m.Inline) > 0:
		return m.Inline, nil
	case m.BodyRef != nil && m.BodyRef.SpoolPath != "":
		data, err := os.ReadFile(m.BodyRef.SpoolPath)
		if err != nil {
			return nil, fmt.Errorf("canonical: read spooled media: %w", err)
		}
		return data, nil
	}
	return nil, ErrMediaRefUnreadable
}

// ImageContent handles image content.
func (m MediaRef) ImageContent() (ImageContent, error) {
	mt := m.MIMEType
	if mt == "" {
		mt = "image/png"
	}
	data, err := m.ReadBytes()
	if errors.Is(err, ErrMediaRefUnreadable) {
		if strings.TrimSpace(m.SourcePath) == "" {
			return ImageContent{}, err
		}
		return ImageContent{URL: m.SourcePath, MediaType: mt, ReferenceType: m.ReferenceType}, nil
	}
	if err != nil {
		return ImageContent{}, err
	}
	return ImageContent{Data: "data:" + mt + ";base64," + base64.StdEncoding.EncodeToString(data), MediaType: mt, ReferenceType: m.ReferenceType}, nil
}

func firstNonBlank(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
