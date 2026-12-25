// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imagegen

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

var falKnownKeys = map[string]bool{
	"prompt": true, "negative_prompt": true, "image_size": true, "num_images": true, "seed": true, "image_url": true,
	"image_urls": true, "mask_url": true, "mask_image_url": true, "output_format": true, "aspect_ratio": true, "resolution": true,
	"background": true, "output_compression": true,
}

type falCodec struct{}

func (falCodec) decodeRequest(ep *catgen.Endpoint, body []byte, _ http.Header, req *canonical.Request) error {
	if ep.RequestBodyKind == catgen.EndpointRequestBodyKindNone {
		return nil
	}
	doc, err := decodeJSONObject("fal request", body)
	if err != nil {
		return err
	}
	image := req.Image
	if image.Prompt, err = stringField(doc, "prompt"); err != nil {
		return err
	}
	if image.NegativePrompt, err = stringField(doc, "negative_prompt"); err != nil {
		return err
	}
	if image.AspectRatio, err = stringField(doc, "aspect_ratio"); err != nil {
		return err
	}
	if res, err := stringField(doc, "resolution"); err != nil {
		return err
	} else if res != "" {
		image.Resolution = strings.ToUpper(res)
	}
	var rawSizeExtra json.RawMessage
	switch size := doc.Get("image_size"); {
	case size.IsObject():
		w, h := size.Get("width").Int(), size.Get("height").Int()
		if w > 0 && h > 0 && w <= 14142 && h <= 14142 {
			image.Size = fmt.Sprintf("%dx%d", w, h)
		}
	case size.Type == gjson.String:
		s := strings.TrimSpace(size.String())
		if w, h, ok := falPresetSize(s); ok {
			image.Size = fmt.Sprintf("%dx%d", w, h)
		} else if pw, ph, ok := canonical.ParseImageSize(s); ok {
			image.Size = fmt.Sprintf("%dx%d", pw, ph)
		} else if s != "" {
			rawSizeExtra = json.RawMessage(size.Raw)
		}
	}
	if image.N, err = intPtr(doc, "num_images"); err != nil {
		return err
	}
	if image.Seed, err = int64Ptr(doc, "seed"); err != nil {
		return err
	}
	if outFmt, err := stringField(doc, "output_format"); err != nil {
		return err
	} else if strings.EqualFold(outFmt, "jpg") {
		image.OutputFormat = "jpeg"
	} else {
		image.OutputFormat = outFmt
	}
	if image.Background, err = stringField(doc, "background"); err != nil {
		return err
	}
	if image.OutputCompression, err = intPtr(doc, "output_compression"); err != nil {
		return err
	}
	urls := doc.Get("image_urls").Array()
	if u := doc.Get("image_url"); u.Type == gjson.String {
		urls = append([]gjson.Result{u}, urls...)
	}
	for i, u := range urls {
		ref, err := refFromWire(u.String())
		if err != nil {
			return routingerr.Wrap(routingerr.KindInvalidParam, fmt.Sprintf("image_urls[%d]", i), err)
		}
		image.SourceImages = append(image.SourceImages, ref)
	}
	maskVal := doc.Get("mask_url")
	if maskVal.Type != gjson.String {
		maskVal = doc.Get("mask_image_url")
	}
	if maskVal.Type == gjson.String && maskVal.String() != "" {
		ref, err := refFromWire(maskVal.String())
		if err != nil {
			return routingerr.Wrap(routingerr.KindInvalidParam, "mask_url", err)
		}
		image.Mask = &ref
	}
	image.Extras = extrasOf(doc, falKnownKeys)
	if len(rawSizeExtra) > 0 {
		if image.Extras == nil {
			image.Extras = canonical.Extras{}
		}
		image.Extras["image_size"] = rawSizeExtra
	}
	return nil
}

var falPresets = map[string][2]int64{
	"square_hd": {1024, 1024}, "square": {512, 512}, "portrait_4_3": {768, 1024}, "portrait_16_9": {576, 1024},
	"landscape_4_3": {1024, 768}, "landscape_16_9": {1024, 576},
}

func falPresetSize(preset string) (int64, int64, bool) {
	v, ok := falPresets[preset]
	return v[0], v[1], ok
}

func falUsesAspectRatio(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.Contains(m, "nano-banana") || strings.Contains(m, "grok-imagine") ||
		strings.Contains(m, "v1.1-ultra") || strings.Contains(m, "kontext") ||
		strings.HasPrefix(m, "bria/") || strings.Contains(m, "/bria/")
}

func falAcceptsResolution(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.Contains(m, "nano-banana") || strings.Contains(m, "grok-imagine")
}

func falUsesImageURLsArray(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.Contains(m, "nano-banana") || strings.Contains(m, "flux-2") ||
		strings.Contains(m, "seedream") || strings.Contains(m, "gpt-image") ||
		strings.Contains(m, "grok-imagine")
}

func falUsesMaskImageURL(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.Contains(m, "gpt-image") || strings.Contains(m, "z-image")
}

func (falCodec) encodeRequest(_ *catgen.Endpoint, req *canonical.Request) ([]byte, http.Header, error) {
	image := req.Image
	body := map[string]any{"prompt": image.Prompt}
	if falUsesAspectRatio(req.Model) {
		if ratio := requestAspectRatio(image, nil); ratio != "" {
			body["aspect_ratio"] = ratio
		}
		if falAcceptsResolution(req.Model) && strings.TrimSpace(image.Resolution) != "" {
			res := strings.TrimSpace(image.Resolution)
			if strings.Contains(strings.ToLower(req.Model), "grok-imagine") {
				res = strings.ToLower(res)
			} else {
				res = strings.ToUpper(res)
			}
			body["resolution"] = res
		}
	} else if w, h := imageDims(image); w > 0 && h > 0 {
		if w > 14142 || h > 14142 {
			w = min(w, int64(14142))
			h = min(h, int64(14142))
			addImageLossy(req, FormatFal, "size", "fal image_size width/height maximum is 14142; clamped")
		}
		body["image_size"] = map[string]int64{"width": w, "height": h}
	}
	if image.N != nil {
		body["num_images"] = *image.N
	}
	if image.Seed != nil {
		body["seed"] = *image.Seed
	}
	if image.NegativePrompt != "" {
		body["negative_prompt"] = image.NegativePrompt
	}
	outputFmtSupported := strings.TrimSpace(image.OutputFormat) == ""
	resolvedFmt := ""
	switch format := stabilityOutputFormat(image.OutputFormat); format {
	case "jpeg", "png", "webp":
		body["output_format"] = format
		resolvedFmt = format
		outputFmtSupported = true
	}
	bgSupported := false
	if bg := strings.ToLower(strings.TrimSpace(image.Background)); bg != "" {
		if bg == "transparent" && resolvedFmt == "jpeg" {
			addImageLossy(req, FormatFal, "background", "fal transparent background is incompatible with jpeg output_format; omitted")
			bgSupported = true
		} else if bg == "auto" || bg == "opaque" || bg == "transparent" {
			body["background"] = bg
			bgSupported = true
		}
	}
	compSupported := false
	if image.OutputCompression != nil {
		if resolvedFmt == "png" {
			addImageLossy(req, FormatFal, "output_compression", "fal output_compression applies only to jpeg or webp; omitted for png")
			compSupported = true
		} else {
			c := *image.OutputCompression
			if c < 0 || c > 100 {
				clamped := min(100, max(0, c))
				addImageLossy(req, FormatFal, "output_compression", fmt.Sprintf("fal output_compression range is [0, 100]; clamped %d to %d", c, clamped))
				c = clamped
			}
			body["output_compression"] = c
			compSupported = true
		}
	}
	switch {
	case len(image.SourceImages) == 0:
	case len(image.SourceImages) == 1 && !falUsesImageURLsArray(req.Model):
		v, err := wireImageValue(image.SourceImages[0])
		if err != nil {
			return nil, nil, err
		}
		body["image_url"] = v
	default:
		values := make([]string, 0, len(image.SourceImages))
		for _, ref := range image.SourceImages {
			v, err := wireImageValue(ref)
			if err != nil {
				return nil, nil, err
			}
			values = append(values, v)
		}
		body["image_urls"] = values
	}
	if image.Mask != nil {
		v, err := wireImageValue(*image.Mask)
		if err != nil {
			return nil, nil, err
		}
		if falUsesMaskImageURL(req.Model) {
			body["mask_image_url"] = v
		} else {
			body["mask_url"] = v
		}
	}
	if req.ClientFormat == canonical.ClientFormat(FormatFal) {
		for k, v := range image.Extras {
			body[k] = json.RawMessage(v)
		}
	}
	recordLossy(req, FormatFal, map[string]bool{
		"negative_prompt":    true,
		"seed":               true,
		"n":                  true,
		"reference_images":   true,
		"mask":               true,
		"output_format":      outputFmtSupported,
		"background":         bgSupported,
		"output_compression": compSupported,
	})
	data, err := requestJSON.Marshal(body)
	return data, http.Header{"Content-Type": {"application/json"}}, err
}

type falImage struct {
	URL         string `json:"url"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	ZIndex      *int   `json:"z_index,omitempty"`
	LayerRole   string `json:"layer_role,omitempty"`
}

type falResult struct {
	RequestID       string     `json:"request_id,omitempty"`
	ResponseURL     string     `json:"response_url,omitempty"`
	StatusURL       string     `json:"status_url,omitempty"`
	CancelURL       string     `json:"cancel_url,omitempty"`
	Images          []falImage `json:"images,omitempty"`
	Layers          []falImage `json:"layers,omitempty"`
	Image           *falImage  `json:"image,omitempty"`
	Seed            *int64     `json:"seed,omitempty"`
	HasNSFWConcepts []bool     `json:"has_nsfw_concepts,omitempty"`
}

func (falCodec) decodeResponse(ep *catgen.Endpoint, body []byte, _ http.Header) (*canonical.Response, error) {
	var raw falResult
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("fal decode response: %w", err)
	}
	items := raw.Images
	fromLayers := false
	if len(items) == 0 && len(raw.Layers) > 0 {
		items = raw.Layers
		fromLayers = true
	}
	if len(items) == 0 && raw.Image != nil && raw.Image.URL != "" {
		items = []falImage{*raw.Image}
	}
	var images []canonical.ImageContent
	var audit []canonical.FieldAuditEntry
	for i, item := range items {
		if i < len(raw.HasNSFWConcepts) && raw.HasNSFWConcepts[i] {
			audit = append(audit, filteredAudit(ep, fmt.Sprintf("$.has_nsfw_concepts[%d]", i), "nsfw content detected"))
		}
		var img canonical.ImageContent
		if strings.HasPrefix(item.URL, "data:") {
			img = base64Image(canonical.StripDataURL(item.URL), canonical.ImageFormatOf(canonical.DataURLMediaType(item.URL)))
		} else {
			img = urlImage(item.URL, canonical.ImageFormatOf(item.ContentType), 0, 0)
			if item.ContentType != "" {
				img.MediaType = item.ContentType
			}
		}
		if item.Width > 0 && item.Height > 0 {
			img.Width, img.Height = item.Width, item.Height
		}
		if item.ZIndex != nil {
			z := *item.ZIndex
			img.ZIndex = &z
		} else if fromLayers {
			z := i
			img.ZIndex = &z
		}
		if item.LayerRole != "" {
			img.LayerRole = item.LayerRole
		} else if img.ZIndex != nil {
			if *img.ZIndex == 0 {
				img.LayerRole = "background"
			} else {
				img.LayerRole = "foreground"
			}
		}
		images = append(images, img)
	}
	resp := imageResponse(ep.Operation, "", 0, images)
	resp.ID = raw.RequestID
	resp.Resource.ID = raw.RequestID
	if raw.RequestID != "" && len(images) == 0 {
		resp.Resource.Status = "IN_QUEUE"
	}
	resp.Usage = imageUsage(images, "", "")
	resp.FieldAudit = audit
	return resp, nil
}

func (falCodec) encodeResponse(_ *catgen.Endpoint, resp *canonical.Response) ([]byte, string, error) {
	images := responseImages(resp)
	if len(images) == 0 {
		data, err := sonic.Marshal(falResult{RequestID: firstNonEmpty(resp.Resource.ID, resp.ID)})
		return data, "", err
	}
	out := falResult{}
	for _, image := range images {
		var zCopy *int
		if image.ZIndex != nil {
			z := *image.ZIndex
			zCopy = &z
		}
		out.Images = append(out.Images, falImage{
			URL:         dashScopeImageValue(image),
			Width:       image.Width,
			Height:      image.Height,
			ContentType: image.MediaType,
			ZIndex:      zCopy,
			LayerRole:   image.LayerRole,
		})
		out.HasNSFWConcepts = append(out.HasNSFWConcepts, false)
	}
	data, err := sonic.Marshal(out)
	return data, "", err
}

func (falCodec) encodeError(_ int, ce protocol.ClientError) ([]byte, error) {
	return sonic.Marshal(map[string]string{"detail": ce.Message})
}

// FalAppOf handles fal app of.
func FalAppOf(model string) string {
	parts := strings.Split(strings.Trim(model, "/"), "/")
	if len(parts) <= 2 {
		return strings.Join(parts, "/")
	}
	return parts[0] + "/" + parts[1]
}
