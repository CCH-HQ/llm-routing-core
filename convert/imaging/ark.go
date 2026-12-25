// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const arkResultTTL = 24 * time.Hour

const arkMaxImages = 15

const (
	arkLayerMinImages = 2
	arkLayerMaxImages = 100
)

var arkKnownKeys = map[string]bool{
	"model": true, "prompt": true, "image": true, "size": true, "seed": true, "stream": true,
	"sequential_image_generation": true, "sequential_image_generation_options": true,
	"response_format": true, "watermark": true, "output_format": true, "background": true,
	"layer_decomposition": true, "layer_decomposition_options": true,
}

type arkCodec struct{}

func (arkCodec) decodeRequest(_ *catgen.Endpoint, body []byte, _ http.Header, req *Request) error {
	doc, err := decodeJSONObject("ark image request", body)
	if err != nil {
		return err
	}
	if req.Image == nil {
		req.Image = &Params{}
	}
	image := req.Image
	if _, err := stringField(doc, "model"); err != nil {
		return err
	}
	if image.Prompt, err = stringField(doc, "prompt"); err != nil {
		return err
	}
	stream, err := boolPtr(doc, "stream")
	if err != nil {
		return err
	}
	req.Stream = stream != nil && *stream
	switch v := doc.Get("image"); {
	case v.Type == gjson.String:
		ref, err := refFromWire(v.String())
		if err != nil {
			return invalidWrap("image", err)
		}
		image.Sources = append(image.Sources, ref)
	case v.IsArray():
		for i, item := range v.Array() {
			ref, err := refFromWire(item.String())
			if err != nil {
				return invalidWrap(fmt.Sprintf("image[%d]", i), err)
			}
			image.Sources = append(image.Sources, ref)
		}
	case v.Exists() && v.Type != gjson.Null:
		return invalid("image must be a string or an array of strings")
	}
	size, err := stringField(doc, "size")
	if err != nil {
		return err
	}
	var sizeKeyword json.RawMessage
	switch {
	case arkResolution(size) != "":
		image.Resolution = arkResolution(size)
	case strings.EqualFold(strings.TrimSpace(size), "auto") || strings.EqualFold(strings.TrimSpace(size), "adaptive"):
		sizeKeyword, _ = sonic.Marshal(strings.TrimSpace(size))
	default:
		image.Size = size
	}
	if image.Seed, err = int64Ptr(doc, "seed"); err != nil {
		return err
	}
	if image.ResponseFormat, err = stringField(doc, "response_format"); err != nil {
		return err
	}
	if image.OutputFormat, err = stringField(doc, "output_format"); err != nil {
		return err
	}
	if image.Background, err = stringField(doc, "background"); err != nil {
		return err
	}
	if image.Watermark, err = boolPtr(doc, "watermark"); err != nil {
		return err
	}
	if image.LayerDecomposition, err = boolPtr(doc, "layer_decomposition"); err != nil {
		return err
	}
	if opts := doc.Get("layer_decomposition_options"); opts.IsObject() {
		if image.LayerMaxImages, err = intPtr(opts, "max_images"); err != nil {
			return err
		}
		if image.LayerTextRecognition, err = boolPtr(opts, "text_recognition"); err != nil {
			return err
		}
	} else if opts.Exists() && opts.Type != gjson.Null {
		return invalid("layer_decomposition_options must be an object")
	}
	if doc.Get("sequential_image_generation").String() == "auto" {
		max, err := intPtr(doc, "sequential_image_generation_options.max_images")
		if err != nil {
			return err
		}
		n := arkMaxImages
		if max != nil {
			n = *max
		}
		image.N = &n
	}
	image.Extras = extrasOf(doc, arkKnownKeys)
	if len(sizeKeyword) > 0 {
		if image.Extras == nil {
			image.Extras = map[string]json.RawMessage{}
		}
		image.Extras["size"] = sizeKeyword
	}
	return nil
}

func arkResolution(size string) string {
	switch strings.ToUpper(strings.TrimSpace(size)) {
	case Resolution1K:
		return Resolution1K
	case "1.5K":
		return "1.5K"
	case Resolution2K:
		return Resolution2K
	case "3K":
		return "3K"
	case Resolution4K:
		return Resolution4K
	}
	return ""
}

func arkNeeds2KFloor(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.Contains(m, "seedream-4-5") || strings.Contains(m, "seedream-4.5") ||
		strings.Contains(m, "seedream-5-0") || strings.Contains(m, "seedream-5.0") ||
		strings.Contains(m, "seedream-5-5") || strings.Contains(m, "seedream-5.5")
}

func arkForbidsSequentialImageGeneration(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.Contains(m, "seedream-5-0-pro") || strings.Contains(m, "seedream-5.0-pro") ||
		strings.Contains(m, "seedream-5-0-flash") || strings.Contains(m, "seedream-5.0-flash") ||
		strings.Contains(m, "seedream-5-5") || strings.Contains(m, "seedream-5.5")
}

func arkSupportsOutputFormat(model, format string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if strings.Contains(m, "seedream-3") || strings.Contains(m, "seedream-4") {
		return false
	}
	if strings.Contains(m, "seedream-5-0-lite") || strings.Contains(m, "seedream-5.0-lite") {
		return format == "png"
	}
	return format == "png" || format == "jpeg"
}

func (arkCodec) encodeRequest(_ *catgen.Endpoint, req *Request, audit Auditor, wire *structure.Wire) error {
	if req.Image == nil {
		req.Image = &Params{}
	}
	image := req.Image
	body := map[string]any{"model": req.Model, "prompt": image.Prompt}
	switch len(image.Sources) {
	case 0:
	case 1:
		v, err := wireImageValue(image.Sources[0])
		if err != nil {
			return err
		}
		body["image"] = v
	default:
		values := make([]string, 0, len(image.Sources))
		for _, ref := range image.Sources {
			v, err := wireImageValue(ref)
			if err != nil {
				return err
			}
			values = append(values, v)
		}
		body["image"] = values
	}
	switch {
	case image.Size != "":
		body["size"] = image.Size
	case image.Resolution != "" && image.AspectRatio == "":
		tier := arkResolutionOrDefault(image.Resolution)
		if arkNeeds2KFloor(req.Model) && (tier == Resolution1K || tier == "1.5K") {
			audit.AuditLossy("$.image.resolution", "ark model requires at least 2K resolution; upgraded "+image.Resolution+" to 2K")
			tier = Resolution2K
		}
		body["size"] = tier
	default:
		if w, h := image.Dimensions(); w > 0 && h > 0 {
			const minSeedreamPixels = int64(3_686_400)
			if arkNeeds2KFloor(req.Model) && w*h < minSeedreamPixels {
				scale := math.Sqrt(float64(minSeedreamPixels) / float64(w*h))
				w = int64(math.Ceil(float64(w)*scale/16.0)) * 16
				h = int64(math.Ceil(float64(h)*scale/16.0)) * 16
				audit.AuditLossy("$.image.size", fmt.Sprintf("ark model requires >= %d pixels; scaled to %dx%d", minSeedreamPixels, w, h))
			}
			body["size"] = fmt.Sprintf("%dx%d", w, h)
		}
	}
	if image.Seed != nil {
		body["seed"] = *image.Seed
	}
	if image.Watermark != nil {
		body["watermark"] = *image.Watermark
	}
	layerDecomp := image.LayerDecomposition != nil && *image.LayerDecomposition
	if image.LayerDecomposition != nil {
		body["layer_decomposition"] = *image.LayerDecomposition
	}
	if layerDecomp {
		opts := map[string]any{}
		if image.LayerMaxImages != nil {
			v := *image.LayerMaxImages
			if v < arkLayerMinImages {
				audit.AuditLossy("$.image.layer_max_images", fmt.Sprintf("ark layer_decomposition_options.max_images minimum is %d; clamped %d to %d", arkLayerMinImages, v, arkLayerMinImages))
				v = arkLayerMinImages
			} else if v > arkLayerMaxImages {
				audit.AuditLossy("$.image.layer_max_images", fmt.Sprintf("ark layer_decomposition_options.max_images maximum is %d; clamped %d to %d", arkLayerMaxImages, v, arkLayerMaxImages))
				v = arkLayerMaxImages
			}
			opts["max_images"] = v
		}
		if image.LayerTextRecognition != nil {
			opts["text_recognition"] = *image.LayerTextRecognition
		}
		if len(opts) > 0 {
			body["layer_decomposition_options"] = opts
		}
	}
	outputFmtSupported := true
	if rawFmt := strings.TrimSpace(image.OutputFormat); rawFmt != "" {
		normFmt := strings.ToLower(rawFmt)
		if normFmt == "jpg" {
			normFmt = "jpeg"
		}
		if arkSupportsOutputFormat(req.Model, normFmt) {
			body["output_format"] = normFmt
		} else {
			outputFmtSupported = false
		}
	}
	bgSupported := false
	if bg := strings.ToLower(strings.TrimSpace(image.Background)); bg != "" {
		if layerDecomp {
			audit.AuditLossy("$.image.background", "ark layer_decomposition forbids background; omitted")
			bgSupported = true
		} else if bg == "transparent" || bg == "opaque" || bg == "auto" {
			if bg == "transparent" {
				if body["output_format"] == "jpeg" {
					audit.AuditLossy("$.image.output_format", "ark transparent background requires png output_format; coerced jpeg to png")
					body["output_format"] = "png"
					outputFmtSupported = true
				} else if _, hasFmt := body["output_format"]; !hasFmt && arkSupportsOutputFormat(req.Model, "png") {
					body["output_format"] = "png"
				}
			}
			body["background"] = bg
			bgSupported = true
		}
	}

	responseFormat := strings.TrimSpace(image.ResponseFormat)
	if responseFormat == "" && req.ClientFormat != FormatArk {
		responseFormat = "b64_json"
	} else if responseFormat != "" && responseFormat != "url" {
		responseFormat = "b64_json"
	}
	if responseFormat != "" {
		body["response_format"] = responseFormat
	}
	forbidSeq := layerDecomp || arkForbidsSequentialImageGeneration(req.Model)
	if n := image.OutputCount(); n > 1 {
		switch {
		case layerDecomp:
			audit.AuditLossy("$.image.n", "ark layer_decomposition forbids sequential_image_generation; omitted")
		case arkForbidsSequentialImageGeneration(req.Model):
			audit.AuditLossy("$.image.n", "ark model does not support sequential_image_generation; omitted")
		default:
			body["sequential_image_generation"] = "auto"
			body["sequential_image_generation_options"] = map[string]any{"max_images": min(n, arkMaxImages)}
		}
	}
	if req.Stream {
		body["stream"] = true
	}
	for k, v := range ownExtras(req, FormatArk) {
		if layerDecomp && k == "background" {
			continue
		}
		if forbidSeq && (k == "sequential_image_generation" || k == "sequential_image_generation_options") {
			continue
		}
		body[k] = json.RawMessage(v)
	}
	recordLossy(audit, image, FormatArk, map[string]bool{
		"seed":                   true,
		"watermark":              true,
		"n":                      true,
		"reference_images":       true,
		"output_format":          outputFmtSupported,
		"background":             bgSupported,
		"layer_decomposition":    true,
		"layer_max_images":       layerDecomp,
		"layer_text_recognition": layerDecomp,
	})
	data, err := requestJSON.Marshal(body)
	if err != nil {
		return err
	}
	wire.Body = data
	wire.Header.Set("Content-Type", "application/json")
	return nil
}

func arkResolutionOrDefault(resolution string) string {
	if r := arkResolution(resolution); r != "" {
		return r
	}
	return Resolution1K
}

type arkImagesResponse struct {
	Model   string         `json:"model"`
	Created int64          `json:"created"`
	Data    []arkImageItem `json:"data"`
	Usage   *arkUsage      `json:"usage,omitempty"`
	Error   *arkError      `json:"error,omitempty"`
}

type arkImageItem struct {
	URL             string          `json:"url,omitempty"`
	B64JSON         string          `json:"b64_json,omitempty"`
	Size            string          `json:"size,omitempty"`
	ZIndex          *int            `json:"z_index,omitempty"`
	BoundingBox     json.RawMessage `json:"bounding_box,omitempty"`
	TextRecognition json.RawMessage `json:"text_recognition,omitempty"`
	Error           *arkError       `json:"error,omitempty"`
}

type arkUsage struct {
	GeneratedImages int64 `json:"generated_images"`
	OutputTokens    int64 `json:"output_tokens"`
	TotalTokens     int64 `json:"total_tokens"`
}

type arkError struct {
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
	Type    string `json:"type,omitempty"`
}

func (arkCodec) decodeResponse(ep *catgen.Endpoint, body []byte, _ http.Header) (*Response, error) {
	var raw arkImagesResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("ark image decode response: %w", err)
	}
	if raw.Error != nil && len(raw.Data) == 0 {
		return nil, &UpstreamError{Reason: fmt.Sprintf("ark image generation failed: %s %s", raw.Error.Code, raw.Error.Message)}
	}
	var images []Image
	var audit []AuditEntry
	for i, item := range raw.Data {
		switch {
		case item.Error != nil:
			audit = append(audit, filteredAudit(fmt.Sprintf("$.data[%d].error", i), item.Error.Code+": "+item.Error.Message))
		case item.B64JSON != "":
			img := base64Image(item.B64JSON, "")
			img.Size = item.Size
			applyArkLayerMetadata(&img, item)
			images = append(images, img)
		case item.URL != "":
			img := urlImage(item.URL, "", raw.Created, arkResultTTL)
			img.Size = item.Size
			applyArkLayerMetadata(&img, item)
			images = append(images, img)
		}
	}
	resp := imageResponse(ep.Operation, raw.Model, raw.Created, images)
	resp.Usage = imagesUsage(images, "", "")
	if raw.Usage != nil {
		resp.Usage.OutputTokens = raw.Usage.OutputTokens
		resp.Usage.ImageOutputTokens = raw.Usage.OutputTokens
		resp.Usage.TotalTokens = raw.Usage.TotalTokens
		if raw.Usage.GeneratedImages != resp.Usage.OutputCount {

			resp.Usage.OutputCount = raw.Usage.GeneratedImages
		}
	}
	resp.Audit = audit
	return resp, nil
}

func (arkCodec) encodeResponse(_ *catgen.Endpoint, resp *Response) ([]byte, string, error) {
	out := arkImagesResponse{Model: resp.Model, Created: responseCreated(resp)}
	for _, image := range resp.Images() {
		item := arkImageItem{Size: pixelSize(image)}
		if image.Data != "" {
			item.B64JSON = StripDataURL(image.Data)
		} else {
			item.URL = image.URL
		}
		if image.ZIndex != nil {
			z := *image.ZIndex
			item.ZIndex = &z
		}
		if raw := cleanArkRawJSON(image.BoundingBox); len(raw) > 0 {
			item.BoundingBox = raw
		}
		if raw := cleanArkRawJSON(image.TextRecognition); len(raw) > 0 {
			item.TextRecognition = raw
		}
		out.Data = append(out.Data, item)
	}
	if out.Data == nil {
		out.Data = []arkImageItem{}
	}
	out.Usage = &arkUsage{GeneratedImages: int64(len(out.Data)), OutputTokens: resp.Usage.OutputTokens, TotalTokens: resp.Usage.TotalTokens}
	data, err := sonic.Marshal(out)
	return data, "", err
}

func cleanArkRawJSON(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	return append(json.RawMessage(nil), trimmed...)
}

func pixelSize(image Image) string {
	if size := firstNonEmpty(image.Size, sizeOf(image)); size != "" {
		return size
	}
	if w, h, ok := DecodeDimensions(image.Data); ok {
		return fmt.Sprintf("%dx%d", w, h)
	}
	return ""
}

func applyArkLayerMetadata(img *Image, item arkImageItem) {
	if item.ZIndex != nil {
		z := *item.ZIndex
		img.ZIndex = &z
		if z == 0 {
			img.LayerRole = "background"
		} else {
			img.LayerRole = "foreground"
		}
	}
	if len(item.BoundingBox) > 0 && strings.TrimSpace(string(item.BoundingBox)) != "null" {
		img.BoundingBox = append(json.RawMessage(nil), item.BoundingBox...)
	}
	if len(item.TextRecognition) > 0 && strings.TrimSpace(string(item.TextRecognition)) != "null" {
		img.TextRecognition = append(json.RawMessage(nil), item.TextRecognition...)
	}
}

func sizeOf(image Image) string {
	if image.Width <= 0 || image.Height <= 0 {
		return ""
	}
	return fmt.Sprintf("%dx%d", image.Width, image.Height)
}
