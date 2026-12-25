// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imagegen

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

	"github.com/CCH-HQ/llm-routing-core/canonical"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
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

func (arkCodec) decodeRequest(_ *catgen.Endpoint, body []byte, _ http.Header, req *canonical.Request) error {
	doc, err := decodeJSONObject("ark image request", body)
	if err != nil {
		return err
	}
	image := req.Image
	if req.Model, err = stringField(doc, "model"); err != nil {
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
			return routingerr.Wrap(routingerr.KindInvalidParam, "image", err)
		}
		image.SourceImages = append(image.SourceImages, ref)
	case v.IsArray():
		for i, item := range v.Array() {
			ref, err := refFromWire(item.String())
			if err != nil {
				return routingerr.Wrap(routingerr.KindInvalidParam, fmt.Sprintf("image[%d]", i), err)
			}
			image.SourceImages = append(image.SourceImages, ref)
		}
	case v.Exists() && v.Type != gjson.Null:
		return routingerr.New(routingerr.KindInvalidParam, "image must be a string or an array of strings")
	}
	if len(image.SourceImages) > 0 {
		image.Verb = "edit"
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
		return routingerr.New(routingerr.KindInvalidParam, "layer_decomposition_options must be an object")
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
			image.Extras = canonical.Extras{}
		}
		image.Extras["size"] = sizeKeyword
	}
	return nil
}

func arkResolution(size string) string {
	switch strings.ToUpper(strings.TrimSpace(size)) {
	case canonical.ImageResolution1K:
		return canonical.ImageResolution1K
	case "1.5K":
		return "1.5K"
	case canonical.ImageResolution2K:
		return canonical.ImageResolution2K
	case "3K":
		return "3K"
	case canonical.ImageResolution4K:
		return canonical.ImageResolution4K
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

func (arkCodec) encodeRequest(_ *catgen.Endpoint, req *canonical.Request) ([]byte, http.Header, error) {
	image := req.Image
	body := map[string]any{"model": req.Model, "prompt": image.Prompt}
	switch len(image.SourceImages) {
	case 0:
	case 1:
		v, err := wireImageValue(image.SourceImages[0])
		if err != nil {
			return nil, nil, err
		}
		body["image"] = v
	default:
		values := make([]string, 0, len(image.SourceImages))
		for _, ref := range image.SourceImages {
			v, err := wireImageValue(ref)
			if err != nil {
				return nil, nil, err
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
		if arkNeeds2KFloor(req.Model) && (tier == canonical.ImageResolution1K || tier == "1.5K") {
			addImageLossy(req, FormatArk, "resolution", "ark model requires at least 2K resolution; upgraded "+image.Resolution+" to 2K")
			tier = canonical.ImageResolution2K
		}
		body["size"] = tier
	default:
		if w, h := imageDims(image); w > 0 && h > 0 {
			const minSeedreamPixels = int64(3_686_400)
			if arkNeeds2KFloor(req.Model) && w*h < minSeedreamPixels {
				scale := math.Sqrt(float64(minSeedreamPixels) / float64(w*h))
				w = int64(math.Ceil(float64(w)*scale/16.0)) * 16
				h = int64(math.Ceil(float64(h)*scale/16.0)) * 16
				addImageLossy(req, FormatArk, "size", fmt.Sprintf("ark model requires >= %d pixels; scaled to %dx%d", minSeedreamPixels, w, h))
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
				addImageLossy(req, FormatArk, "layer_max_images", fmt.Sprintf("ark layer_decomposition_options.max_images minimum is %d; clamped %d to %d", arkLayerMinImages, v, arkLayerMinImages))
				v = arkLayerMinImages
			} else if v > arkLayerMaxImages {
				addImageLossy(req, FormatArk, "layer_max_images", fmt.Sprintf("ark layer_decomposition_options.max_images maximum is %d; clamped %d to %d", arkLayerMaxImages, v, arkLayerMaxImages))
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
			addImageLossy(req, FormatArk, "background", "ark layer_decomposition forbids background; omitted")
			bgSupported = true
		} else if bg == "transparent" || bg == "opaque" || bg == "auto" {
			if bg == "transparent" {
				if body["output_format"] == "jpeg" {
					addImageLossy(req, FormatArk, "output_format", "ark transparent background requires png output_format; coerced jpeg to png")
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
	if responseFormat == "" && req.ClientFormat != canonical.ClientFormat(FormatArk) {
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
			addImageLossy(req, FormatArk, "n", "ark layer_decomposition forbids sequential_image_generation; omitted")
		case arkForbidsSequentialImageGeneration(req.Model):
			addImageLossy(req, FormatArk, "n", "ark model does not support sequential_image_generation; omitted")
		default:
			body["sequential_image_generation"] = "auto"
			body["sequential_image_generation_options"] = map[string]any{"max_images": min(n, arkMaxImages)}
		}
	}
	if req.Stream {
		body["stream"] = true
	}
	if req.ClientFormat == canonical.ClientFormat(FormatArk) {
		for k, v := range image.Extras {
			if layerDecomp && k == "background" {
				continue
			}
			if forbidSeq && (k == "sequential_image_generation" || k == "sequential_image_generation_options") {
				continue
			}
			body[k] = json.RawMessage(v)
		}
	}
	recordLossy(req, FormatArk, map[string]bool{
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
	return data, http.Header{"Content-Type": {"application/json"}}, err
}

func arkResolutionOrDefault(resolution string) string {
	if r := arkResolution(resolution); r != "" {
		return r
	}
	return canonical.ImageResolution1K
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

func (arkCodec) decodeResponse(ep *catgen.Endpoint, body []byte, _ http.Header) (*canonical.Response, error) {
	var raw arkImagesResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("ark image decode response: %w", err)
	}
	if raw.Error != nil && len(raw.Data) == 0 {
		return nil, routingerr.New(routingerr.KindUpstreamError, fmt.Sprintf("ark image generation failed: %s %s", raw.Error.Code, raw.Error.Message))
	}
	var images []canonical.ImageContent
	var audit []canonical.FieldAuditEntry
	for i, item := range raw.Data {
		switch {
		case item.Error != nil:
			audit = append(audit, filteredAudit(ep, fmt.Sprintf("$.data[%d].error", i), item.Error.Code+": "+item.Error.Message))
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
	resp.Usage = imageUsage(images, "", "")
	if raw.Usage != nil {
		resp.Usage.OutputTokens = raw.Usage.OutputTokens
		resp.Usage.ImageOutputTokens = raw.Usage.OutputTokens
		resp.Usage.TotalTokens = raw.Usage.TotalTokens
		if raw.Usage.GeneratedImages != resp.Usage.ImageOutputCount {

			resp.Usage.ImageOutputCount = raw.Usage.GeneratedImages
		}
	}
	resp.FieldAudit = audit
	return resp, nil
}

func (arkCodec) encodeResponse(_ *catgen.Endpoint, resp *canonical.Response) ([]byte, string, error) {
	out := arkImagesResponse{Model: resp.Model, Created: responseCreated(resp)}
	for _, image := range responseImages(resp) {
		item := arkImageItem{Size: pixelSize(image)}
		if image.Data != "" {
			item.B64JSON = canonical.StripDataURL(image.Data)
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

func (arkCodec) encodeError(statusCode int, ce protocol.ClientError) ([]byte, error) {
	errType := ce.Type
	code := ce.Code
	if errType == "" {
		errType = "BadRequest"
		if statusCode >= http.StatusInternalServerError {
			errType = "InternalServerError"
			if code == "" {
				code = "InternalServiceError"
			}
		}
	}
	if code == "" {
		code = errType
	}
	return sonic.Marshal(map[string]any{"error": arkError{Code: code, Message: ce.Message, Type: errType}})
}

const (
	arkEventPartialSucceeded = "image_generation.partial_succeeded"
	arkEventPartialFailed    = "image_generation.partial_failed"
	arkEventCompleted        = "image_generation.completed"
)

type arkStreamEvent struct {
	Type            string          `json:"type"`
	Model           string          `json:"model,omitempty"`
	Created         int64           `json:"created,omitempty"`
	ImageIndex      int             `json:"image_index"`
	URL             string          `json:"url,omitempty"`
	B64JSON         string          `json:"b64_json,omitempty"`
	Size            string          `json:"size,omitempty"`
	ZIndex          *int            `json:"z_index,omitempty"`
	BoundingBox     json.RawMessage `json:"bounding_box,omitempty"`
	TextRecognition json.RawMessage `json:"text_recognition,omitempty"`
	Usage           *arkUsage       `json:"usage,omitempty"`
	Error           *arkError       `json:"error,omitempty"`
}

type arkPartialSucceededOut struct {
	Type            string          `json:"type"`
	Model           string          `json:"model"`
	Created         int64           `json:"created"`
	ImageIndex      int             `json:"image_index"`
	URL             string          `json:"url,omitempty"`
	B64JSON         string          `json:"b64_json,omitempty"`
	Size            string          `json:"size"`
	ZIndex          *int            `json:"z_index,omitempty"`
	BoundingBox     json.RawMessage `json:"bounding_box,omitempty"`
	TextRecognition json.RawMessage `json:"text_recognition,omitempty"`
}

type arkCompletedOut struct {
	Type    string    `json:"type"`
	Model   string    `json:"model,omitempty"`
	Created int64     `json:"created,omitempty"`
	Usage   *arkUsage `json:"usage,omitempty"`
}

func pixelSize(image canonical.ImageContent) string {
	if size := firstNonEmpty(image.Size, sizeOf(image)); size != "" {
		return size
	}
	if w, h, ok := canonical.DecodeImageDimensions(image.Data); ok {
		return fmt.Sprintf("%dx%d", w, h)
	}
	return ""
}

func (arkCodec) decodeStreamEvent(ep *catgen.Endpoint, eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	if strings.TrimSpace(string(data)) == "[DONE]" {
		return []*canonical.StreamEvent{{Type: canonical.StreamEventDone, RawEventType: eventType, RawData: data}}, nil
	}
	var raw arkStreamEvent
	if err := sonic.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("ark image stream event: %w", err)
	}

	kind := eventType
	if t := gjson.GetBytes(data, "type"); t.Type == gjson.String && t.Str != "" {
		kind = t.Str
	}
	evt := &canonical.StreamEvent{Type: canonical.StreamEventDelta, Model: raw.Model, Index: raw.ImageIndex, RawEventType: kind, RawData: data, SourceProtocol: FormatArk}
	switch kind {
	case arkEventPartialSucceeded:
		var image canonical.ImageContent
		switch {
		case raw.B64JSON != "":
			image = base64Image(raw.B64JSON, "")
		case raw.URL != "":
			image = urlImage(raw.URL, "", raw.Created, arkResultTTL)
		default:

			return []*canonical.StreamEvent{evt}, nil
		}
		image.Size = raw.Size
		applyArkLayerMetadata(&image, arkImageItem{ZIndex: raw.ZIndex, BoundingBox: raw.BoundingBox, TextRecognition: raw.TextRecognition})
		evt.MediaDelta = []canonical.ContentBlock{{Type: canonical.ContentTypeImage, Image: &image}}
		evt.UsageDelta = imageUsage([]canonical.ImageContent{image}, "", "")
	case arkEventPartialFailed:
		reason := ""
		if raw.Error != nil {
			reason = raw.Error.Code + ": " + raw.Error.Message
		}
		evt.FieldAudit = []canonical.FieldAuditEntry{filteredAudit(ep, fmt.Sprintf("$.image_index=%d", raw.ImageIndex), reason)}
	case arkEventCompleted:
		evt.Type = canonical.StreamEventDone
		evt.FinishReason = string(canonical.StopReasonEnd)
		if raw.Usage != nil {
			evt.Usage = &canonical.Usage{OutputTokens: raw.Usage.OutputTokens, ImageOutputTokens: raw.Usage.OutputTokens, TotalTokens: raw.Usage.TotalTokens}
		}
		if raw.Error != nil {
			evt.Type = canonical.StreamEventError
			evt.Error = arkStreamError(raw.Error)
		}
	default:
		if raw.Error != nil {
			evt.Type = canonical.StreamEventError
			evt.Error = arkStreamError(raw.Error)
		}
	}
	return []*canonical.StreamEvent{evt}, nil
}

func (arkCodec) newStreamEncoder(_ *catgen.Endpoint) protocol.StreamEncoder {
	return &arkStreamEncoder{}
}

type arkStreamEncoder struct {
	index    int
	model    string
	usage    canonical.Usage
	finished bool
}

func (e *arkStreamEncoder) PrepareStreamEvents(evt *canonical.StreamEvent) (*protocol.PreparedStreamEvents, error) {
	if evt == nil || e.finished {
		return protocol.NewPreparedStreamEvents(nil, nil), nil
	}
	next := *e
	if evt.Model != "" {
		next.model = evt.Model
	}
	var out []protocol.EncodedStreamEvent
	now := time.Now().Unix()
	for _, block := range append(append([]canonical.ContentBlock(nil), evt.MediaDelta...), evt.ContentDelta...) {
		if block.Type != canonical.ContentTypeImage || block.Image == nil {
			continue
		}
		image := block.Image
		item := arkPartialSucceededOut{Type: arkEventPartialSucceeded, Model: next.model, Created: now, ImageIndex: next.index, Size: pixelSize(*image)}
		if image.Data != "" {
			item.B64JSON = canonical.StripDataURL(image.Data)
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
		data, err := sonic.Marshal(item)
		if err != nil {
			return nil, err
		}
		out = append(out, protocol.EncodedStreamEvent{EventName: arkEventPartialSucceeded, Data: data})
		next.index++
	}
	if evt.Usage != nil {
		next.usage = canonical.MaxUsage(next.usage, *evt.Usage)
	}
	kind := evt.Type
	if evt.UpstreamTerminal && kind != canonical.StreamEventError {

		kind = canonical.StreamEventDone
	}
	switch kind {
	case canonical.StreamEventError:
		ce := arkError{Code: "InternalServiceError", Message: "upstream stream failed", Type: "InternalServerError"}
		if evt.Error != nil {
			code := firstNonEmpty(evt.Error.Type, "InternalServiceError")
			ce = arkError{Code: code, Message: evt.Error.Message, Type: evt.Error.Type}
		}
		data, err := sonic.Marshal(map[string]any{"error": ce})
		if err != nil {
			return nil, err
		}
		out = append(out, protocol.EncodedStreamEvent{EventName: "error", Data: data})
		next.finished = true
	case canonical.StreamEventDone:

		done := arkCompletedOut{Type: arkEventCompleted, Model: next.model, Created: now, Usage: &arkUsage{GeneratedImages: int64(next.index), OutputTokens: next.usage.OutputTokens, TotalTokens: next.usage.InputTokens + next.usage.OutputTokens}}
		data, err := sonic.Marshal(done)
		if err != nil {
			return nil, err
		}
		out = append(out, protocol.EncodedStreamEvent{EventName: arkEventCompleted, Data: data}, protocol.EncodedStreamEvent{Data: []byte("[DONE]")})
		next.finished = true
	}
	return protocol.NewPreparedStreamEvents(out, func() { *e = next }), nil
}

func arkStreamError(e *arkError) *canonical.StreamError {
	return &canonical.StreamError{Type: firstNonEmpty(e.Type, e.Code), Message: e.Message}
}

func applyArkLayerMetadata(img *canonical.ImageContent, item arkImageItem) {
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

func sizeOf(image canonical.ImageContent) string {
	if image.Width <= 0 || image.Height <= 0 {
		return ""
	}
	return fmt.Sprintf("%dx%d", image.Width, image.Height)
}
