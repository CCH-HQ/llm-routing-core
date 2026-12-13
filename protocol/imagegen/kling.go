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

var klingAspectRatios = []string{"16:9", "9:16", "1:1", "4:3", "3:4", "3:2", "2:3", "21:9"}

const klingResultTTL = 30 * 24 * time.Hour

var klingKnownKeys = map[string]bool{
	"model_name": true, "model": true, "prompt": true, "negative_prompt": true, "image": true, "resolution": true,
	"n": true, "aspect_ratio": true, "callback_url": true,
}

type klingCodec struct{}

func (klingCodec) decodeRequest(ep *catgen.Endpoint, body []byte, _ http.Header, req *canonical.Request) error {
	if ep.RequestBodyKind == catgen.EndpointRequestBodyKindNone {
		return nil
	}
	doc, err := decodeJSONObject("kling image request", body)
	if err != nil {
		return err
	}
	image := req.Image
	if req.Model, err = stringField(doc, "model_name"); err != nil {
		return err
	}
	if legacyModel, err := stringField(doc, "model"); err != nil {
		return err
	} else if req.Model == "" {
		req.Model = legacyModel
	}
	if image.Prompt, err = stringField(doc, "prompt"); err != nil {
		return err
	}
	if image.NegativePrompt, err = stringField(doc, "negative_prompt"); err != nil {
		return err
	}
	if image.AspectRatio, err = stringField(doc, "aspect_ratio"); err != nil {
		return err
	}
	resolution, err := stringField(doc, "resolution")
	if err != nil {
		return err
	}
	image.Resolution = strings.ToUpper(resolution)
	if image.N, err = intPtr(doc, "n"); err != nil {
		return err
	}
	if v := doc.Get("image"); v.Exists() && v.String() != "" {
		ref, err := refFromWire(v.String())
		if err != nil {
			return routingerr.Wrap(routingerr.KindInvalidParam, "image", err)
		}
		image.SourceImages = append(image.SourceImages, ref)
	}
	image.Extras = extrasOf(doc, klingKnownKeys)
	return nil
}

func (klingCodec) encodeRequest(_ *catgen.Endpoint, req *canonical.Request) ([]byte, http.Header, error) {
	image := req.Image
	body := map[string]any{"model_name": req.Model, "prompt": image.Prompt}
	if image.NegativePrompt != "" && len(image.SourceImages) == 0 {
		body["negative_prompt"] = image.NegativePrompt
	}
	if ratio := requestAspectRatio(image, klingAspectRatios); ratio != "" {
		body["aspect_ratio"] = ratio
	}
	switch r := image.Resolution; {
	case r == canonical.ImageResolution4K || r == canonical.ImageResolution8K:
		addImageLossy(req, FormatKling, "resolution", fmt.Sprintf("kling image resolution maximum is 2k; %s downgraded to 2k", r))
		body["resolution"] = "2k"
	case r == canonical.ImageResolution2K:
		body["resolution"] = "2k"
	case r == "0.5K":
		addImageLossy(req, FormatKling, "resolution", "kling image resolution minimum is 1k; 0.5K upgraded to 1k")
		body["resolution"] = "1k"
	case r != "":
		body["resolution"] = "1k"
	default:
		if w, h := imageDims(image); max(w, h) > 1024 {
			body["resolution"] = "2k"
		}
	}
	if image.N != nil {
		if *image.N > 9 {
			addImageLossy(req, FormatKling, "n", fmt.Sprintf("kling image n maximum is 9; clamped %d to 9", *image.N))
		}
		body["n"] = min(max(*image.N, 1), 9)
	}
	if len(image.SourceImages) > 0 {
		ref := image.SourceImages[0]
		if isHTTPImageURL(ref.SourcePath) && len(ref.Inline) == 0 && ref.BodyRef == nil {
			body["image"] = ref.SourcePath
		} else {
			v, err := wireImageBase64("image", ref)
			if err != nil {
				return nil, nil, err
			}
			body["image"] = v
		}
		if len(image.SourceImages) > 1 {
			addImageLossy(req, FormatKling, "image", fmt.Sprintf("kling image generation accepts one reference image; dropped %d more", len(image.SourceImages)-1))
		}
	}
	if req.ClientFormat == canonical.ClientFormat(FormatKling) {
		for k, v := range image.Extras {
			body[k] = json.RawMessage(v)
		}
	}
	recordLossy(req, FormatKling, map[string]bool{"negative_prompt": len(image.SourceImages) == 0, "n": true, "reference_images": true})
	data, err := requestJSON.Marshal(body)
	return data, http.Header{"Content-Type": {"application/json"}}, err
}

type klingEnvelope struct {
	Code      int       `json:"code"`
	Message   string    `json:"message"`
	RequestID string    `json:"request_id"`
	Data      klingTask `json:"data"`
}

type klingTask struct {
	TaskID        string `json:"task_id"`
	TaskStatus    string `json:"task_status"`
	TaskStatusMsg string `json:"task_status_msg,omitempty"`
	CreatedAt     int64  `json:"created_at,omitempty"`
	UpdatedAt     int64  `json:"updated_at,omitempty"`
	TaskResult    *struct {
		Images []struct {
			Index int    `json:"index"`
			URL   string `json:"url"`
		} `json:"images"`
	} `json:"task_result,omitempty"`
}

func (klingCodec) decodeResponse(ep *catgen.Endpoint, body []byte, _ http.Header) (*canonical.Response, error) {
	var raw klingEnvelope
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("kling image decode response: %w", err)
	}
	if raw.Code != 0 {
		return nil, routingerr.New(routingerr.KindUpstreamError, fmt.Sprintf("kling image request failed: %d %s", raw.Code, raw.Message))
	}
	created := raw.Data.CreatedAt / 1000
	var images []canonical.ImageContent
	if raw.Data.TaskResult != nil {
		for _, img := range raw.Data.TaskResult.Images {
			images = append(images, urlImage(img.URL, "png", created, klingResultTTL))
		}
	}
	resp := imageResponse(ep.Operation, "", created, images)
	resp.ID = raw.Data.TaskID
	resp.ProviderResponseID = raw.RequestID
	resp.Resource.ID = raw.Data.TaskID
	resp.Resource.Status = raw.Data.TaskStatus
	resp.Usage = imageUsage(images, "", "")
	if strings.EqualFold(raw.Data.TaskStatus, "failed") && raw.Data.TaskStatusMsg != "" {
		resp.FieldAudit = append(resp.FieldAudit, filteredAudit(ep, "$.data.task_status_msg", raw.Data.TaskStatusMsg))
	}
	return resp, nil
}

func (klingCodec) encodeResponse(_ *catgen.Endpoint, resp *canonical.Response) ([]byte, string, error) {
	out := klingEnvelope{Message: "SUCCEED", RequestID: resp.ProviderResponseID}
	out.Data.TaskID = firstNonEmpty(resp.Resource.ID, resp.ID)
	out.Data.TaskStatus = firstNonEmpty(resp.Resource.Status, "succeed")
	created := responseCreated(resp) * 1000
	out.Data.CreatedAt, out.Data.UpdatedAt = created, created
	if images := responseImages(resp); len(images) > 0 {
		out.Data.TaskStatus = "succeed"
		out.Data.TaskResult = &struct {
			Images []struct {
				Index int    `json:"index"`
				URL   string `json:"url"`
			} `json:"images"`
		}{}
		for i, image := range images {
			out.Data.TaskResult.Images = append(out.Data.TaskResult.Images, struct {
				Index int    `json:"index"`
				URL   string `json:"url"`
			}{Index: i, URL: dashScopeImageValue(image)})
		}
	}
	data, err := sonic.Marshal(out)
	return data, "", err
}

func (klingCodec) encodeError(statusCode int, ce protocol.ClientError) ([]byte, error) {
	code := 1200
	switch {
	case statusCode == http.StatusUnauthorized:
		code = 1000
	case statusCode == http.StatusTooManyRequests:
		code = 1302
	case statusCode >= http.StatusInternalServerError:
		code = 5000
	}
	return sonic.Marshal(map[string]any{"code": code, "message": ce.Message, "request_id": ""})
}
