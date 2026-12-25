// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imagegen

import (
	"encoding/base64"
	"fmt"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

var stabilityAspectRatios = []string{"16:9", "1:1", "21:9", "2:3", "3:2", "4:5", "5:4", "9:16", "9:21"}

const stabilityResponseFormatBinary = "binary"

type stabilityCodec struct{}

func (stabilityCodec) decodeRequest(ep *catgen.Endpoint, body []byte, headers http.Header, req *canonical.Request) error {
	if ep.RequestBodyKind == catgen.EndpointRequestBodyKindNone {
		return nil
	}
	form, err := readMultipart(body, headers.Get("Content-Type"))
	if err != nil {
		return routingerr.Wrap(routingerr.KindInvalidParam, "stability image request", err)
	}
	image := req.Image
	f := form.fields
	req.Model = f["model"]
	image.Prompt = f["prompt"]
	image.NegativePrompt = f["negative_prompt"]
	image.AspectRatio = f["aspect_ratio"]
	image.OutputFormat = f["output_format"]
	image.Style = f["style_preset"]
	if s := f["seed"]; s != "" {
		seed, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return routingerr.Wrap(routingerr.KindInvalidParam, "seed", err)
		}
		image.Seed = &seed
	}
	image.SourceImages = form.files["image"]
	if masks := form.files["mask"]; len(masks) > 0 {
		image.Mask = &masks[0]
	}
	extras := canonical.Extras{}
	for _, key := range []string{"strength", "mode", "grow_mask", "creativity", "cfg_scale"} {
		if v, ok := f[key]; ok {
			raw, err := sonic.Marshal(v)
			if err != nil {
				return err
			}
			extras[key] = raw
		}
	}
	if len(extras) > 0 {
		image.Extras = extras
	}
	switch accept := strings.ToLower(headers.Get("Accept")); {
	case strings.HasPrefix(accept, "application/json"):
		image.ResponseFormat = "b64_json"
	default:
		image.ResponseFormat = stabilityResponseFormatBinary
	}
	return nil
}

func (stabilityCodec) encodeRequest(ep *catgen.Endpoint, req *canonical.Request) ([]byte, http.Header, error) {
	image := req.Image
	w := newMultipartWriter()
	set := func(name, value string) error {
		if value == "" {
			return nil
		}
		return w.field(name, value)
	}
	if ep.Variant == "sd3" {
		if err := set("model", req.Model); err != nil {
			return nil, nil, err
		}
	}
	upscale := ep.Operation == "image.upscale"
	if !upscale || ep.AsyncTask != nil {
		if err := set("prompt", image.Prompt); err != nil {
			return nil, nil, err
		}
		if err := set("negative_prompt", image.NegativePrompt); err != nil {
			return nil, nil, err
		}
	}
	hasImage := len(image.SourceImages) > 0
	if ep.Operation == "image.generate" {
		if hasImage && ep.Variant == "" {
			return nil, nil, routingerr.New(routingerr.KindUnprocessable, "stability.image.generate takes no input image")
		}
		if image.Mask != nil {
			return nil, nil, routingerr.New(routingerr.KindUnprocessable, ep.Key+" does not accept an inpainting mask")
		}
		if !hasImage || ep.Variant != "sd3" {
			if err := set("aspect_ratio", requestAspectRatio(image, stabilityAspectRatios)); err != nil {
				return nil, nil, err
			}
		}
	}
	styleSupported := ep.Operation == "image.generate" || ep.Operation == "image.edit" || (upscale && ep.AsyncTask != nil)
	if styleSupported {
		if err := set("style_preset", image.Style); err != nil {
			return nil, nil, err
		}
	}
	fastUpscale := upscale && ep.AsyncTask == nil
	if !fastUpscale && image.Seed != nil {
		s := *image.Seed
		const maxStabilitySeed = int64(4294967294)
		if s < 0 || s > maxStabilitySeed {
			clamped := min(maxStabilitySeed, max(int64(0), s))
			addImageLossy(req, FormatStability, "seed", fmt.Sprintf("stability seed range is [0, 4294967294]; clamped %d to %d", s, clamped))
			s = clamped
		}
		if err := set("seed", strconv.FormatInt(s, 10)); err != nil {
			return nil, nil, err
		}
	}
	if err := set("output_format", stabilityOutputFormat(image.OutputFormat)); err != nil {
		return nil, nil, err
	}
	wroteMode, wroteStrength := false, false
	if !fastUpscale && req.ClientFormat == canonical.ClientFormat(FormatStability) {
		for key, raw := range image.Extras {
			if (key == "mode" || key == "cfg_scale") && ep.Variant != "sd3" {
				continue
			}
			var v string
			if err := sonic.Unmarshal(raw, &v); err != nil {
				return nil, nil, fmt.Errorf("stability field %s: %w", key, err)
			}
			if key == "mode" && v != "" {
				wroteMode = true
			}
			if key == "strength" && v != "" {
				wroteStrength = true
			}
			if err := set(key, v); err != nil {
				return nil, nil, err
			}
		}
	}
	if ep.Operation == "image.generate" && hasImage {
		if ep.Variant == "sd3" && !wroteMode {
			if err := set("mode", "image-to-image"); err != nil {
				return nil, nil, err
			}
		}
		if (ep.Variant == "sd3" || ep.Variant == "ultra") && !wroteStrength {
			if err := set("strength", "0.7"); err != nil {
				return nil, nil, err
			}
		}
	}
	for i, ref := range image.SourceImages {
		if i > 0 {
			addImageLossy(req, FormatStability, "image", fmt.Sprintf("stability image endpoint accepts one input image; dropped %d more", len(image.SourceImages)-1))
			break
		}
		if err := w.file("image", "image", ref); err != nil {
			return nil, nil, err
		}
	}
	if ep.Operation == "image.edit" && image.Mask != nil {
		if err := w.file("mask", "mask", *image.Mask); err != nil {
			return nil, nil, err
		}
	}
	data, contentType, err := w.close()
	if err != nil {
		return nil, nil, err
	}
	accept := "application/json"
	if image.ResponseFormat == stabilityResponseFormatBinary && req.ClientFormat == canonical.ClientFormat(FormatStability) {
		accept = "image/*"
	}
	outFmtSupported := strings.TrimSpace(image.OutputFormat) == "" || stabilityOutputFormat(image.OutputFormat) != ""
	fields := map[string]bool{"negative_prompt": !fastUpscale, "seed": !fastUpscale, "style": styleSupported, "output_format": outFmtSupported, "reference_images": ep.Operation != "image.generate" || ep.Variant != "", "mask": ep.Operation == "image.edit"}
	recordLossy(req, FormatStability, fields)
	return data, http.Header{"Content-Type": {contentType}, "Accept": {accept}}, nil
}

func stabilityOutputFormat(format string) string {
	switch f := strings.ToLower(format); f {
	case "png", "webp":
		return f
	case "jpeg", "jpg":
		return "jpeg"
	}
	return ""
}

type stabilityJSONResponse struct {
	ID           string `json:"id,omitempty"`
	Status       string `json:"status,omitempty"`
	Image        string `json:"image,omitempty"`
	FinishReason string `json:"finish_reason,omitempty"`
	Seed         *int64 `json:"seed,omitempty"`
}

func (stabilityCodec) decodeResponse(ep *catgen.Endpoint, body []byte, headers http.Header) (*canonical.Response, error) {
	mediaType, _, _ := mime.ParseMediaType(headers.Get("Content-Type"))
	if strings.HasPrefix(mediaType, "image/") {
		data := base64.StdEncoding.EncodeToString(body)
		image := base64Image(data, canonical.ImageFormatOf(mediaType))
		image.MediaType = mediaType
		resp := imageResponse(ep.Operation, "", 0, []canonical.ImageContent{image})
		resp.Usage = imageUsage([]canonical.ImageContent{image}, "", "")
		if reason := headers.Get("Finish-Reason"); strings.EqualFold(reason, "CONTENT_FILTERED") {
			resp.FieldAudit = append(resp.FieldAudit, filteredAudit(ep, "header:finish-reason", reason))
		}
		return resp, nil
	}
	var raw stabilityJSONResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("stability image decode response: %w", err)
	}
	var images []canonical.ImageContent
	if raw.Image != "" {
		images = append(images, base64Image(raw.Image, ""))
	}

	if len(images) == 0 && ep.AsyncTask == nil && ep.TaskBinding == nil {
		return nil, routingerr.New(routingerr.KindUpstreamError, "the upstream model returned no image")
	}
	resp := imageResponse(ep.Operation, "", 0, images)
	resp.ID = raw.ID
	resp.Resource.ID = raw.ID
	resp.Resource.Status = raw.Status
	resp.Usage = imageUsage(images, "", "")
	if strings.EqualFold(raw.FinishReason, "CONTENT_FILTERED") {
		resp.FieldAudit = append(resp.FieldAudit, filteredAudit(ep, "$.finish_reason", raw.FinishReason))
	}
	return resp, nil
}

func (stabilityCodec) encodeResponse(ep *catgen.Endpoint, resp *canonical.Response) ([]byte, string, error) {
	images := responseImages(resp)
	if len(images) == 0 {

		if ep.AsyncTask == nil {
			return nil, "", routingerr.New(routingerr.KindUpstreamError, "the upstream model returned no image")
		}
		data, err := sonic.Marshal(stabilityJSONResponse{ID: firstNonEmpty(resp.Resource.ID, resp.ID), Status: resp.Resource.Status})
		return data, "", err
	}
	image := images[0]
	if resp.ResponseFormat == stabilityResponseFormatBinary && image.Data != "" {
		data, err := base64.StdEncoding.DecodeString(canonical.StripDataURL(image.Data))
		if err != nil {

			return nil, "", routingerr.Wrap(routingerr.KindUpstreamError, "the upstream image is not valid base64", err)
		}
		return data, firstNonEmpty(image.MediaType, "image/png"), nil
	}
	if image.Data == "" {
		return nil, "", routingerr.New(routingerr.KindUnprocessable, "stability clients receive image bytes; the upstream returned an image address only")
	}
	data, err := sonic.Marshal(stabilityJSONResponse{Image: canonical.StripDataURL(image.Data), FinishReason: "SUCCESS"})
	return data, "", err
}

func (stabilityCodec) encodeError(statusCode int, ce protocol.ClientError) ([]byte, error) {
	name := ce.Type
	if name == "" {
		switch {
		case statusCode == http.StatusUnauthorized:
			name = "unauthorized"
		case statusCode == http.StatusForbidden:
			name = "content_moderation"
		case statusCode == http.StatusTooManyRequests:
			name = "rate_limit_exceeded"
		case statusCode >= http.StatusInternalServerError:
			name = "internal_error"
		default:
			name = "bad_request"
		}
	}
	return sonic.Marshal(map[string]any{"id": ce.Code, "name": name, "errors": []string{ce.Message}})
}
