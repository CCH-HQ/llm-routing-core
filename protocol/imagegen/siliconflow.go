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

	"github.com/CCH-HQ/llm-routing-core/canonical"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

const siliconFlowResultTTL = time.Hour

var siliconFlowKnownKeys = map[string]bool{
	"model": true, "prompt": true, "negative_prompt": true, "image_size": true, "seed": true,
	"num_inference_steps": true, "guidance_scale": true, "cfg": true,
	"image": true, "image2": true, "image3": true,
}

type siliconFlowCodec struct{}

func (siliconFlowCodec) decodeRequest(_ *catgen.Endpoint, body []byte, headers http.Header, req *canonical.Request) error {
	doc, err := decodeJSONObject("siliconflow image request", body)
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
	if image.NegativePrompt, err = stringField(doc, "negative_prompt"); err != nil {
		return err
	}
	if image.Size, err = stringField(doc, "image_size"); err != nil {
		return err
	}
	if image.Seed, err = int64Ptr(doc, "seed"); err != nil {
		return err
	}
	for _, key := range []string{"image", "image2", "image3"} {
		if raw := doc.Get(key).String(); raw != "" {
			r, err := refFromWire(raw)
			if err != nil {
				return routingerr.Wrap(routingerr.KindInvalidParam, key, err)
			}
			image.SourceImages = append(image.SourceImages, r)
		}
	}
	if headers != nil && headers.Get("X-Enable-Watermark") == "0" {
		wm := false
		image.Watermark = &wm
	}
	image.Extras = extrasOf(doc, siliconFlowKnownKeys)
	return nil
}

func isSiliconFlowImageEditModel(model string) bool {
	return strings.Contains(strings.ToLower(model), "qwen-image-edit")
}

func siliconFlowSizeForAspect(ar string) string {
	switch ar {
	case "16:9":
		return "1280x720"
	case "9:16":
		return "720x1280"
	case "4:3":
		return "1024x768"
	case "3:4":
		return "768x1024"
	default:
		return "1024x1024"
	}
}

func (siliconFlowCodec) encodeRequest(_ *catgen.Endpoint, req *canonical.Request) ([]byte, http.Header, error) {
	image := req.Image
	if image.N != nil && *image.N > 1 {
		return nil, nil, routingerr.New(routingerr.KindUnprocessable, "SiliconFlow image generation produces 1 image per request (batch_size has been removed)")
	}
	if len(image.SourceImages) > 3 {
		return nil, nil, routingerr.New(routingerr.KindUnprocessable, "SiliconFlow image generation accepts at most 3 reference images (image, image2, image3)")
	}
	body := map[string]any{"model": req.Model, "prompt": image.Prompt}
	if image.NegativePrompt != "" {
		body["negative_prompt"] = image.NegativePrompt
	}
	if !isSiliconFlowImageEditModel(req.Model) {
		size := image.Size
		if size == "" && image.AspectRatio != "" {
			size = siliconFlowSizeForAspect(image.AspectRatio)
		}
		if size == "" {
			size = "1024x1024"
		}
		body["image_size"] = size
	}
	if image.Seed != nil {
		s := *image.Seed
		if s < 0 || s > 9999999999 {
			u := uint64(s)
			if s < 0 {
				u = uint64(-s)
			}
			s = int64(u % 10000000000)
		}
		body["seed"] = s
	}
	imageKeys := []string{"image", "image2", "image3"}
	for i, ref := range image.SourceImages {
		v, err := wireImageValue(ref)
		if err != nil {
			return nil, nil, err
		}
		body[imageKeys[i]] = v
	}
	if req.ClientFormat == canonical.ClientFormat(FormatSiliconFlow) {
		for k, v := range image.Extras {
			if k == "batch_size" {
				continue
			}
			body[k] = json.RawMessage(v)
		}
	}
	hdr := http.Header{"Content-Type": {"application/json"}}
	if image.Watermark != nil && !*image.Watermark {
		hdr.Set("X-Enable-Watermark", "0")
	}
	recordLossy(req, FormatSiliconFlow, map[string]bool{"negative_prompt": true, "seed": true, "watermark": true, "reference_images": true})
	data, err := requestJSON.Marshal(body)
	return data, hdr, err
}

type siliconFlowImageResponse struct {
	Images []struct {
		URL string `json:"url"`
	} `json:"images"`
	Timings struct {
		Inference float64 `json:"inference,omitempty"`
	} `json:"timings"`
	Seed *int64 `json:"seed,omitempty"`
	Code int    `json:"code,omitempty"`
	Msg  string `json:"message,omitempty"`
}

func (siliconFlowCodec) decodeResponse(ep *catgen.Endpoint, body []byte, _ http.Header) (*canonical.Response, error) {
	var raw siliconFlowImageResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("siliconflow image decode response: %w", err)
	}
	if raw.Code != 0 && len(raw.Images) == 0 {
		return nil, routingerr.New(routingerr.KindUpstreamError, fmt.Sprintf("siliconflow image generation failed: %d %s", raw.Code, raw.Msg))
	}
	created := time.Now().Unix()
	var images []canonical.ImageContent
	for _, img := range raw.Images {
		if img.URL != "" {
			images = append(images, urlImage(img.URL, "png", created, siliconFlowResultTTL))
		}
	}
	resp := imageResponse(ep.Operation, "", created, images)
	resp.Usage = imageUsage(images, "", "")
	return resp, nil
}

func (siliconFlowCodec) encodeResponse(_ *catgen.Endpoint, resp *canonical.Response) ([]byte, string, error) {
	var out siliconFlowImageResponse
	for _, img := range responseImages(resp) {
		u := img.URL
		if u == "" && img.Data != "" {
			mt := img.MediaType
			if mt == "" {
				mt = "image/png"
			}
			u = "data:" + mt + ";base64," + canonical.StripDataURL(img.Data)
		}
		out.Images = append(out.Images, struct {
			URL string `json:"url"`
		}{URL: u})
	}
	data, err := sonic.Marshal(out)
	return data, "", err
}

func (siliconFlowCodec) encodeError(statusCode int, ce protocol.ClientError) ([]byte, error) {
	code := 20012
	if statusCode >= http.StatusInternalServerError {
		code = 50505
	}
	return sonic.Marshal(map[string]any{"code": code, "message": ce.Message, "data": nil})
}
