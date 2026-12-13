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

var miniMaxAspectRatios = []string{"1:1", "16:9", "4:3", "3:2", "2:3", "3:4", "9:16", "21:9"}
var miniMaxLiveAspectRatios = []string{"1:1", "16:9", "4:3", "3:2", "2:3", "3:4", "9:16"}

const miniMaxResultTTL = 24 * time.Hour

var miniMaxKnownKeys = map[string]bool{
	"model": true, "prompt": true, "aspect_ratio": true, "width": true, "height": true, "response_format": true,
	"seed": true, "n": true, "prompt_optimizer": true, "subject_reference": true, "aigc_watermark": true,
}

type miniMaxCodec struct{}

func (miniMaxCodec) decodeRequest(_ *catgen.Endpoint, body []byte, _ http.Header, req *canonical.Request) error {
	doc, err := decodeJSONObject("minimax image request", body)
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
	if image.AspectRatio, err = stringField(doc, "aspect_ratio"); err != nil {
		return err
	}
	width, err := intPtr(doc, "width")
	if err != nil {
		return err
	}
	height, err := intPtr(doc, "height")
	if err != nil {
		return err
	}
	if width != nil && height != nil {
		image.Size = fmt.Sprintf("%dx%d", *width, *height)
	}
	format, err := stringField(doc, "response_format")
	if err != nil {
		return err
	}
	if format == "base64" {
		image.ResponseFormat = "b64_json"
	} else {
		image.ResponseFormat = format
	}
	if image.Seed, err = int64Ptr(doc, "seed"); err != nil {
		return err
	}
	if image.N, err = intPtr(doc, "n"); err != nil {
		return err
	}
	if image.PromptExtend, err = boolPtr(doc, "prompt_optimizer"); err != nil {
		return err
	}
	if image.Watermark, err = boolPtr(doc, "aigc_watermark"); err != nil {
		return err
	}
	for i, ref := range doc.Get("subject_reference").Array() {
		r, err := refFromWire(ref.Get("image_file").String())
		if err != nil {
			return routingerr.Wrap(routingerr.KindInvalidParam, fmt.Sprintf("subject_reference[%d].image_file", i), err)
		}
		image.SourceImages = append(image.SourceImages, r)
	}
	image.Extras = extrasOf(doc, miniMaxKnownKeys)
	return nil
}

func (miniMaxCodec) encodeRequest(_ *catgen.Endpoint, req *canonical.Request) ([]byte, http.Header, error) {
	image := req.Image
	body := map[string]any{"model": req.Model, "prompt": image.Prompt}
	isLive := strings.EqualFold(strings.TrimSpace(req.Model), "image-01-live")
	allowedRatios := miniMaxAspectRatios
	if isLive {
		allowedRatios = miniMaxLiveAspectRatios
	}
	if w, h, ok := canonical.ParseImageSize(image.Size); ok && image.AspectRatio == "" {
		if isLive {
			addImageLossy(req, FormatMiniMax, "size", "minimax image-01-live supports aspect_ratio only; mapped pixel size to aspect_ratio")
			if ratio := canonical.NearestAspectRatio(w, h, allowedRatios); ratio != "" {
				body["aspect_ratio"] = ratio
			}
		} else if w < 512 || w > 2048 || h < 512 || h > 2048 {
			addImageLossy(req, FormatMiniMax, "size", "minimax pixel size must be in 512..2048; mapped to nearest aspect_ratio")
			if ratio := canonical.NearestAspectRatio(w, h, allowedRatios); ratio != "" {
				body["aspect_ratio"] = ratio
			}
		} else {
			body["width"], body["height"] = miniMaxEdge(w), miniMaxEdge(h)
		}
	} else if ratio := requestAspectRatio(image, allowedRatios); ratio != "" {
		if isLive && strings.TrimSpace(image.AspectRatio) == "21:9" {
			addImageLossy(req, FormatMiniMax, "aspect_ratio", "minimax image-01-live does not support 21:9; mapped to "+ratio)
		}
		body["aspect_ratio"] = ratio
	}
	switch {
	case image.ResponseFormat == "url":
		body["response_format"] = "url"
	case image.ResponseFormat != "" || req.ClientFormat != canonical.ClientFormat(FormatMiniMax):
		body["response_format"] = "base64"
	}
	if image.Seed != nil {
		body["seed"] = *image.Seed
	}
	if image.N != nil {
		if *image.N > 9 {
			addImageLossy(req, FormatMiniMax, "n", fmt.Sprintf("minimax image n maximum is 9; clamped %d to 9", *image.N))
		}
		body["n"] = min(max(*image.N, 1), 9)
	}
	if image.PromptExtend != nil {
		body["prompt_optimizer"] = *image.PromptExtend
	}
	if image.Watermark != nil {
		body["aigc_watermark"] = *image.Watermark
	}
	if len(image.SourceImages) > 0 {
		refs := make([]map[string]any, 0, len(image.SourceImages))
		for _, ref := range image.SourceImages {
			v, err := wireImageValue(ref)
			if err != nil {
				return nil, nil, err
			}
			refs = append(refs, map[string]any{"type": "character", "image_file": v})
		}
		body["subject_reference"] = refs
	}
	if req.ClientFormat == canonical.ClientFormat(FormatMiniMax) {
		for k, v := range image.Extras {
			body[k] = json.RawMessage(v)
		}
	}
	recordLossy(req, FormatMiniMax, map[string]bool{"seed": true, "n": true, "prompt_extend": true, "watermark": true, "reference_images": true})
	data, err := requestJSON.Marshal(body)
	return data, http.Header{"Content-Type": {"application/json"}}, err
}

func miniMaxEdge(v int64) int64 {
	v = min(max(v, 512), 2048)
	return v / 8 * 8
}

type miniMaxImageResponse struct {
	ID   string `json:"id"`
	Data struct {
		ImageURLs   []string `json:"image_urls,omitempty"`
		ImageBase64 []string `json:"image_base64,omitempty"`
	} `json:"data"`
	Metadata struct {
		SuccessCount any `json:"success_count"`
		FailedCount  any `json:"failed_count"`
	} `json:"metadata"`
	BaseResp miniMaxBaseResp `json:"base_resp"`
}

type miniMaxBaseResp struct {
	StatusCode int    `json:"status_code"`
	StatusMsg  string `json:"status_msg"`
}

func (miniMaxCodec) decodeResponse(ep *catgen.Endpoint, body []byte, _ http.Header) (*canonical.Response, error) {
	var raw miniMaxImageResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("minimax image decode response: %w", err)
	}
	if raw.BaseResp.StatusCode != 0 {
		return nil, routingerr.New(routingerr.KindUpstreamError, fmt.Sprintf("minimax image generation failed: %d %s", raw.BaseResp.StatusCode, raw.BaseResp.StatusMsg))
	}
	created := time.Now().Unix()
	var images []canonical.ImageContent
	for _, data := range raw.Data.ImageBase64 {
		images = append(images, base64Image(data, "jpeg"))
	}
	for _, url := range raw.Data.ImageURLs {
		images = append(images, urlImage(url, "jpeg", created, miniMaxResultTTL))
	}
	failed := countOf(raw.Metadata.FailedCount)
	if len(images) == 0 && failed > 0 {
		return nil, routingerr.New(routingerr.KindUpstreamError, fmt.Sprintf("minimax image generation failed: %d images failed the content check", failed))
	}
	resp := imageResponse(ep.Operation, "", created, images)
	resp.ID = raw.ID
	resp.ProviderResponseID = raw.ID
	resp.Usage = imageUsage(images, "", "")
	if failed > 0 {
		resp.FieldAudit = append(resp.FieldAudit, filteredAudit(ep, "$.metadata.failed_count", fmt.Sprintf("%d images failed the content check", failed)))
	}
	return resp, nil
}

func countOf(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case string:
		var out int64
		if _, err := fmt.Sscanf(n, "%d", &out); err == nil {
			return out
		}
	}
	return 0
}

func (miniMaxCodec) encodeResponse(_ *catgen.Endpoint, resp *canonical.Response) ([]byte, string, error) {
	out := miniMaxImageResponse{ID: firstNonEmpty(resp.ID, resp.ProviderResponseID)}
	images := responseImages(resp)
	for _, image := range images {
		if image.Data != "" {
			out.Data.ImageBase64 = append(out.Data.ImageBase64, canonical.StripDataURL(image.Data))
		} else {
			out.Data.ImageURLs = append(out.Data.ImageURLs, image.URL)
		}
	}
	out.Metadata.SuccessCount = fmt.Sprintf("%d", len(images))
	out.Metadata.FailedCount = "0"
	out.BaseResp = miniMaxBaseResp{StatusMsg: "success"}
	data, err := sonic.Marshal(out)
	return data, "", err
}

func (miniMaxCodec) encodeError(statusCode int, ce protocol.ClientError) ([]byte, error) {
	code := 1000
	switch {
	case statusCode == http.StatusUnauthorized:
		code = 1004
	case statusCode == http.StatusTooManyRequests:
		code = 1002
	case statusCode < http.StatusInternalServerError:
		code = 2013
	}
	return sonic.Marshal(map[string]any{"base_resp": miniMaxBaseResp{StatusCode: code, StatusMsg: ce.Message}})
}
