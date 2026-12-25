// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var stabilityAspectRatios = []string{"16:9", "1:1", "21:9", "2:3", "3:2", "4:5", "5:4", "9:16", "9:21"}

const stabilityResponseFormatBinary = "binary"

type stabilityCodec struct{}

func (stabilityCodec) decodeRequest(ep *catgen.Endpoint, body []byte, header http.Header, req *Request) error {
	if ep.RequestBodyKind == catgen.EndpointRequestBodyKindNone {
		return nil
	}
	form, err := readMultipart(body, header.Get("Content-Type"))
	if err != nil {
		return invalidWrap("stability image request", err)
	}
	image := req.Image
	f := form.fields
	image.Prompt = f["prompt"]
	image.NegativePrompt = f["negative_prompt"]
	image.AspectRatio = f["aspect_ratio"]
	image.OutputFormat = f["output_format"]
	image.Style = f["style_preset"]
	if s := f["seed"]; s != "" {
		seed, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return invalidWrap("seed", err)
		}
		image.Seed = &seed
	}
	image.Sources = form.files["image"]
	if masks := form.files["mask"]; len(masks) > 0 {
		image.Mask = &masks[0]
	}
	extras := map[string]json.RawMessage{}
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
	switch accept := strings.ToLower(header.Get("Accept")); {
	case strings.HasPrefix(accept, "application/json"):
		image.ResponseFormat = "b64_json"
	default:
		image.ResponseFormat = stabilityResponseFormatBinary
	}
	return nil
}

func (stabilityCodec) encodeRequest(ep *catgen.Endpoint, req *Request, audit Auditor, wire *structure.Wire) error {
	image := req.Image
	form := &structure.Form{}
	set := func(name, value string) {
		if value != "" {
			form.Add(name, value)
		}
	}
	if ep.Variant == "sd3" {
		set("model", req.Model)
	}
	upscale := ep.Operation == "image.upscale"
	if !upscale || ep.AsyncTask != nil {
		set("prompt", image.Prompt)
		set("negative_prompt", image.NegativePrompt)
	}
	hasImage := len(image.Sources) > 0
	if ep.Operation == "image.generate" {
		if hasImage && ep.Variant == "" {
			return unprocessable("stability.image.generate takes no input image")
		}
		if image.Mask != nil {
			return unprocessable(ep.Key + " does not accept an inpainting mask")
		}
		if !hasImage || ep.Variant != "sd3" {
			set("aspect_ratio", requestAspectRatio(image, stabilityAspectRatios))
		}
	}
	styleSupported := ep.Operation == "image.generate" || ep.Operation == "image.edit" || (upscale && ep.AsyncTask != nil)
	if styleSupported {
		set("style_preset", image.Style)
	}
	fastUpscale := upscale && ep.AsyncTask == nil
	if !fastUpscale && image.Seed != nil {
		s := *image.Seed
		const maxStabilitySeed = int64(4294967294)
		if s < 0 || s > maxStabilitySeed {
			clamped := min(maxStabilitySeed, max(int64(0), s))
			audit.AuditLossy("$.image.seed", fmt.Sprintf("stability seed range is [0, 4294967294]; clamped %d to %d", s, clamped))
			s = clamped
		}
		set("seed", strconv.FormatInt(s, 10))
	}
	set("output_format", stabilityOutputFormat(image.OutputFormat))
	wroteMode, wroteStrength := false, false
	if !fastUpscale {
		for key, raw := range ownExtras(req, FormatStability) {
			if (key == "mode" || key == "cfg_scale") && ep.Variant != "sd3" {
				continue
			}
			var v string
			if err := sonic.Unmarshal(raw, &v); err != nil {
				return fmt.Errorf("stability field %s: %w", key, err)
			}
			if key == "mode" && v != "" {
				wroteMode = true
			}
			if key == "strength" && v != "" {
				wroteStrength = true
			}
			set(key, v)
		}
	}
	if ep.Operation == "image.generate" && hasImage {
		if ep.Variant == "sd3" && !wroteMode {
			set("mode", "image-to-image")
		}
		if (ep.Variant == "sd3" || ep.Variant == "ultra") && !wroteStrength {
			set("strength", "0.7")
		}
	}
	for i, ref := range image.Sources {
		if i > 0 {
			audit.AuditLossy("$.image.image", fmt.Sprintf("stability image endpoint accepts one input image; dropped %d more", len(image.Sources)-1))
			break
		}
		if err := formFile(form, "image", "image", ref); err != nil {
			return err
		}
	}
	if ep.Operation == "image.edit" && image.Mask != nil {
		if err := formFile(form, "mask", "mask", *image.Mask); err != nil {
			return err
		}
	}
	accept := "application/json"
	if image.ResponseFormat == stabilityResponseFormatBinary && req.ClientFormat == FormatStability {
		accept = "image/*"
	}
	outFmtSupported := strings.TrimSpace(image.OutputFormat) == "" || stabilityOutputFormat(image.OutputFormat) != ""
	fields := map[string]bool{"negative_prompt": !fastUpscale, "seed": !fastUpscale, "style": styleSupported, "output_format": outFmtSupported, "reference_images": ep.Operation != "image.generate" || ep.Variant != "", "mask": ep.Operation == "image.edit"}
	recordLossy(audit, image, FormatStability, fields)
	wire.Form = form
	wire.Header.Set("Accept", accept)
	return nil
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

func (stabilityCodec) decodeResponse(ep *catgen.Endpoint, body []byte, header http.Header) (*Response, error) {
	mediaType, _, _ := mime.ParseMediaType(header.Get("Content-Type"))
	if strings.HasPrefix(mediaType, "image/") {
		data := base64.StdEncoding.EncodeToString(body)
		image := base64Image(data, FormatOf(mediaType))
		image.MediaType = mediaType
		resp := imageResponse(ep.Operation, "", 0, []Image{image})
		resp.Usage = imagesUsage([]Image{image}, "", "")
		if reason := header.Get("Finish-Reason"); strings.EqualFold(reason, "CONTENT_FILTERED") {
			resp.Audit = append(resp.Audit, filteredAudit("header:finish-reason", reason))
		}
		return resp, nil
	}
	var raw stabilityJSONResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("stability image decode response: %w", err)
	}
	var images []Image
	if raw.Image != "" {
		images = append(images, base64Image(raw.Image, ""))
	}

	if len(images) == 0 && ep.AsyncTask == nil && ep.TaskBinding == nil {
		return nil, &UpstreamError{Reason: "the upstream model returned no image"}
	}
	resp := imageResponse(ep.Operation, "", 0, images)
	resp.ID = raw.ID
	resp.Resource = Resource{ID: raw.ID, Status: raw.Status}
	resp.Usage = imagesUsage(images, "", "")
	if strings.EqualFold(raw.FinishReason, "CONTENT_FILTERED") {
		resp.Audit = append(resp.Audit, filteredAudit("$.finish_reason", raw.FinishReason))
	}
	return resp, nil
}

func (stabilityCodec) encodeResponse(ep *catgen.Endpoint, resp *Response) ([]byte, string, error) {
	images := resp.Images()
	if len(images) == 0 {

		if ep.AsyncTask == nil {
			return nil, "", &UpstreamError{Reason: "the upstream model returned no image"}
		}
		data, err := sonic.Marshal(stabilityJSONResponse{ID: firstNonEmpty(resp.Resource.ID, resp.ID), Status: resp.Resource.Status})
		return data, "", err
	}
	image := images[0]
	if resp.ResponseFormat == stabilityResponseFormatBinary && image.Data != "" {
		data, err := base64.StdEncoding.DecodeString(StripDataURL(image.Data))
		if err != nil {

			return nil, "", &UpstreamError{Reason: "the upstream image is not valid base64", Err: err}
		}
		return data, firstNonEmpty(image.MediaType, "image/png"), nil
	}
	if image.Data == "" {
		return nil, "", unprocessable("stability clients receive image bytes; the upstream returned an image address only")
	}
	data, err := sonic.Marshal(stabilityJSONResponse{Image: StripDataURL(image.Data), FinishReason: "SUCCESS"})
	return data, "", err
}
