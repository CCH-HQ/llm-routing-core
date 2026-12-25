// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imagegen

import (
	"encoding/json"
	"fmt"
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

const replicateResultTTL = time.Hour

const replicatePreferWait = "wait=60"

type replicateCodec struct{}

func (replicateCodec) decodeRequest(ep *catgen.Endpoint, body []byte, _ http.Header, req *canonical.Request) error {
	if ep.RequestBodyKind == catgen.EndpointRequestBodyKindNone {
		return nil
	}
	doc, err := decodeJSONObject("replicate prediction request", body)
	if err != nil {
		return err
	}
	image := req.Image
	input := doc.Get("input")
	if image.Prompt, err = stringField(input, "prompt"); err != nil {
		return err
	}
	if image.NegativePrompt, err = stringField(input, "negative_prompt"); err != nil {
		return err
	}
	if image.AspectRatio, err = stringField(input, "aspect_ratio"); err != nil {
		return err
	}
	if image.Size, err = stringField(input, "size"); err != nil {
		return err
	}
	if image.Seed, err = int64Ptr(input, "seed"); err != nil {
		return err
	}
	if image.N, err = intPtr(input, "num_outputs"); err != nil {
		return err
	}
	if image.OutputFormat, err = stringField(input, "output_format"); err != nil {
		return err
	}
	for _, key := range []string{"image", "image_prompt", "input_image", "input_image_2", "input_image_3", "input_image_4"} {
		if v := input.Get(key); v.Type == gjson.String && v.String() != "" {
			ref, err := refFromWire(v.String())
			if err != nil {
				return routingerr.Wrap(routingerr.KindInvalidParam, "input."+key, err)
			}
			image.SourceImages = append(image.SourceImages, ref)
		}
	}
	for _, arrKey := range []string{"input_images", "image_input", "images"} {
		for i, item := range input.Get(arrKey).Array() {
			if item.Type == gjson.String && item.String() != "" {
				ref, err := refFromWire(item.String())
				if err != nil {
					return routingerr.Wrap(routingerr.KindInvalidParam, fmt.Sprintf("input.%s[%d]", arrKey, i), err)
				}
				image.SourceImages = append(image.SourceImages, ref)
			}
		}
	}
	if v := input.Get("mask"); v.Type == gjson.String && v.String() != "" {
		ref, err := refFromWire(v.String())
		if err != nil {
			return routingerr.Wrap(routingerr.KindInvalidParam, "input.mask", err)
		}
		image.Mask = &ref
	}
	image.Extras = extrasOf(input, map[string]bool{
		"prompt": true, "negative_prompt": true, "aspect_ratio": true, "size": true, "seed": true, "num_outputs": true,
		"output_format": true, "image": true, "image_prompt": true, "input_image": true, "input_image_2": true, "input_image_3": true, "input_image_4": true,
		"input_images": true, "image_input": true, "images": true, "mask": true,
	})
	return nil
}

func replicateFlux2(model string) bool {
	return strings.HasPrefix(strings.ToLower(model), "black-forest-labs/flux-2")
}

func replicateImageArrayKey(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.HasPrefix(m, "google/nano-banana") || strings.HasPrefix(m, "bytedance/seedream"):
		return "image_input"
	case strings.HasPrefix(m, "openai/gpt-image"):
		return "input_images"
	}
	return ""
}

func replicateSingleImageKey(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.HasPrefix(m, "black-forest-labs/flux-kontext"):
		return "input_image"
	case strings.HasPrefix(m, "black-forest-labs/flux-1.1-pro"):
		return "image_prompt"
	}
	return "image"
}

func replicateUsesLiteralJPEG(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.HasPrefix(m, "openai/gpt-image") || strings.HasPrefix(m, "bytedance/seedream")
}

func (replicateCodec) encodeRequest(_ *catgen.Endpoint, req *canonical.Request) ([]byte, http.Header, error) {
	image := req.Image
	input := map[string]any{"prompt": image.Prompt}
	if image.AspectRatio != "" {
		input["aspect_ratio"] = image.AspectRatio
	} else if image.Size != "" {
		input["size"] = image.Size
	} else if ratio := requestAspectRatio(image, nil); ratio != "" {
		input["aspect_ratio"] = ratio
	}
	if image.Seed != nil {
		input["seed"] = *image.Seed
	}
	if image.N != nil {
		input["num_outputs"] = *image.N
	}
	if image.NegativePrompt != "" {
		input["negative_prompt"] = image.NegativePrompt
	}
	switch format := stabilityOutputFormat(image.OutputFormat); format {
	case "jpeg":
		if replicateUsesLiteralJPEG(req.Model) {
			input["output_format"] = "jpeg"
		} else {
			input["output_format"] = "jpg"
		}
	case "png", "webp":
		input["output_format"] = format
	}
	if image.OutputCompression != nil {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(req.Model)), "openai/gpt-image") {
			input["output_compression"] = *image.OutputCompression
		} else {
			input["output_quality"] = *image.OutputCompression
		}
	}
	if arrKey := replicateImageArrayKey(req.Model); arrKey != "" && len(image.SourceImages) > 0 {
		vals := make([]string, 0, len(image.SourceImages))
		for _, ref := range image.SourceImages {
			v, err := wireImageValue(ref)
			if err != nil {
				return nil, nil, err
			}
			vals = append(vals, v)
		}
		input[arrKey] = vals
	} else if replicateFlux2(req.Model) {
		for i, ref := range image.SourceImages {
			if i >= 4 {
				addImageLossy(req, FormatReplicate, "image", fmt.Sprintf("replicate flux-2 accepts at most 4 input images; dropped %d more", len(image.SourceImages)-4))
				break
			}
			v, err := wireImageValue(ref)
			if err != nil {
				return nil, nil, err
			}
			key := "input_image"
			if i > 0 {
				key = fmt.Sprintf("input_image_%d", i+1)
			}
			input[key] = v
		}
	} else if len(image.SourceImages) > 0 {
		v, err := wireImageValue(image.SourceImages[0])
		if err != nil {
			return nil, nil, err
		}
		input[replicateSingleImageKey(req.Model)] = v
		if len(image.SourceImages) > 1 {
			addImageLossy(req, FormatReplicate, "image", fmt.Sprintf("replicate model accepts one reference image; dropped %d more", len(image.SourceImages)-1))
		}
	}
	if image.Mask != nil {
		v, err := wireImageValue(*image.Mask)
		if err != nil {
			return nil, nil, err
		}
		input["mask"] = v
	}
	if req.ClientFormat == canonical.ClientFormat(FormatReplicate) {
		for k, v := range image.Extras {
			input[k] = json.RawMessage(v)
		}
	}
	outFmtSupported := strings.TrimSpace(image.OutputFormat) == "" || stabilityOutputFormat(image.OutputFormat) != ""
	recordLossy(req, FormatReplicate, map[string]bool{"negative_prompt": true, "seed": true, "n": true, "reference_images": true, "mask": true, "output_format": outFmtSupported, "output_compression": true})
	data, err := requestJSON.Marshal(map[string]any{"input": input})
	return data, http.Header{"Content-Type": {"application/json"}, "Prefer": {replicatePreferWait}}, err
}

type replicatePrediction struct {
	ID          string          `json:"id"`
	Model       string          `json:"model,omitempty"`
	Status      string          `json:"status"`
	Output      json.RawMessage `json:"output,omitempty"`
	Error       any             `json:"error,omitempty"`
	CreatedAt   string          `json:"created_at,omitempty"`
	CompletedAt string          `json:"completed_at,omitempty"`
	Metrics     *struct {
		PredictTime float64 `json:"predict_time,omitempty"`
	} `json:"metrics,omitempty"`
}

func (replicateCodec) decodeResponse(ep *catgen.Endpoint, body []byte, _ http.Header) (*canonical.Response, error) {
	var raw replicatePrediction
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("replicate prediction decode response: %w", err)
	}
	created := int64(0)
	if t, err := time.Parse(time.RFC3339Nano, raw.CreatedAt); err == nil {
		created = t.Unix()
	}
	ttlBase := created
	if raw.CompletedAt != "" {
		if t, err := time.Parse(time.RFC3339Nano, raw.CompletedAt); err == nil {
			ttlBase = t.Unix()
		}
	}
	var images []canonical.ImageContent
	if raw.Status == "succeeded" || raw.Status == "processing" {
		output := gjson.ParseBytes(raw.Output)
		urls := []gjson.Result{output}
		if output.IsArray() {
			urls = output.Array()
		}
		for _, u := range urls {
			if u.Type == gjson.String && u.String() != "" {
				s := u.String()
				if strings.HasPrefix(s, "data:") {
					images = append(images, base64Image(canonical.StripDataURL(s), canonical.ImageFormatOf(canonical.DataURLMediaType(s))))
				} else {
					images = append(images, urlImage(s, "", ttlBase, replicateResultTTL))
				}
			}
		}
	}
	resp := imageResponse(ep.Operation, raw.Model, created, images)
	resp.ID = raw.ID
	resp.Resource.ID = raw.ID
	resp.Resource.Status = raw.Status
	resp.Usage = imageUsage(images, "", "")
	if raw.Status == "failed" && raw.Error != nil {
		resp.FieldAudit = append(resp.FieldAudit, filteredAudit(ep, "$.error", fmt.Sprint(raw.Error)))
	}
	return resp, nil
}

func (replicateCodec) encodeResponse(_ *catgen.Endpoint, resp *canonical.Response) ([]byte, string, error) {
	out := replicatePrediction{ID: firstNonEmpty(resp.Resource.ID, resp.ID), Model: resp.Model, Status: firstNonEmpty(resp.Resource.Status, "starting"),
		CreatedAt: time.Unix(responseCreated(resp), 0).UTC().Format(time.RFC3339)}
	if images := responseImages(resp); len(images) > 0 {
		urls := make([]string, 0, len(images))
		for _, image := range images {
			urls = append(urls, dashScopeImageValue(image))
		}
		raw, err := sonic.Marshal(urls)
		if err != nil {
			return nil, "", err
		}
		out.Output, out.Status = raw, "succeeded"
	}
	data, err := sonic.Marshal(out)
	return data, "", err
}

func (replicateCodec) encodeError(statusCode int, ce protocol.ClientError) ([]byte, error) {
	return sonic.Marshal(map[string]any{"detail": ce.Message, "status": statusCode})
}
