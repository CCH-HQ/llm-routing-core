// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/bytedance/sonic"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var klingAspectRatios = []string{"16:9", "9:16", "1:1", "4:3", "3:4", "3:2", "2:3", "21:9"}

const klingResultTTL = 30 * 24 * time.Hour

var klingKnownKeys = map[string]bool{
	"model_name": true, "model": true, "prompt": true, "negative_prompt": true, "image": true, "resolution": true,
	"n": true, "aspect_ratio": true, "callback_url": true,
}

type klingCodec struct{}

func (klingCodec) decodeRequest(ep *catgen.Endpoint, body []byte, _ http.Header, req *Request) error {
	if ep.RequestBodyKind == catgen.EndpointRequestBodyKindNone {
		return nil
	}
	doc, err := decodeJSONObject("kling image request", body)
	if err != nil {
		return err
	}
	image := req.Image
	m, err := stringField(doc, "model_name")
	if err != nil {
		return err
	}
	legacyModel, err := stringField(doc, "model")
	if err != nil {
		return err
	}
	if req.Model == "" {
		if m != "" {
			req.Model = m
		} else if legacyModel != "" {
			req.Model = legacyModel
		}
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
			return invalidWrap("image", err)
		}
		image.Sources = append(image.Sources, ref)
	}
	image.Extras = extrasOf(doc, klingKnownKeys)
	return nil
}

func (klingCodec) encodeRequest(_ *catgen.Endpoint, req *Request, audit Auditor, wire *structure.Wire) error {
	image := req.Image
	body := map[string]any{"model_name": req.Model, "prompt": image.Prompt}
	if image.NegativePrompt != "" && len(image.Sources) == 0 {
		body["negative_prompt"] = image.NegativePrompt
	}
	if ratio := requestAspectRatio(image, klingAspectRatios); ratio != "" {
		body["aspect_ratio"] = ratio
	}
	switch r := image.Resolution; {
	case r == Resolution4K || r == Resolution8K:
		audit.AuditLossy("$.image.resolution", fmt.Sprintf("kling image resolution maximum is 2k; %s downgraded to 2k", r))
		body["resolution"] = "2k"
	case r == Resolution2K:
		body["resolution"] = "2k"
	case r == "0.5K":
		audit.AuditLossy("$.image.resolution", "kling image resolution minimum is 1k; 0.5K upgraded to 1k")
		body["resolution"] = "1k"
	case r != "":
		body["resolution"] = "1k"
	default:
		if w, h := image.Dimensions(); max(w, h) > 1024 {
			body["resolution"] = "2k"
		}
	}
	if image.N != nil {
		if *image.N > 9 {
			audit.AuditLossy("$.image.n", fmt.Sprintf("kling image n maximum is 9; clamped %d to 9", *image.N))
		}
		body["n"] = min(max(*image.N, 1), 9)
	}
	if len(image.Sources) > 0 {
		ref := image.Sources[0]
		if isHTTPImageURL(ref.Source) && len(ref.Data) == 0 {
			body["image"] = ref.Source
		} else {
			v, err := wireImageBase64("image", ref)
			if err != nil {
				return err
			}
			body["image"] = v
		}
		if len(image.Sources) > 1 {
			audit.AuditLossy("$.image.image", fmt.Sprintf("kling image generation accepts one reference image; dropped %d more", len(image.Sources)-1))
		}
	}
	for k, v := range ownExtras(req, FormatKling) {
		body[k] = json.RawMessage(v)
	}
	recordLossy(audit, image, FormatKling, map[string]bool{"negative_prompt": len(image.Sources) == 0, "n": true, "reference_images": true})
	data, err := requestJSON.Marshal(body)
	if err != nil {
		return err
	}
	wire.Body = data
	wire.Header.Set("Content-Type", "application/json")
	return nil
}

type klingImage struct {
	Index int    `json:"index"`
	URL   string `json:"url"`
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
		Images []klingImage `json:"images"`
	} `json:"task_result,omitempty"`
}

func (klingCodec) decodeResponse(ep *catgen.Endpoint, body []byte, _ http.Header) (*Response, error) {
	var raw klingEnvelope
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("kling image decode response: %w", err)
	}
	if raw.Code != 0 {
		return nil, &UpstreamError{Reason: fmt.Sprintf("kling image request failed: %d %s", raw.Code, raw.Message)}
	}
	created := raw.Data.CreatedAt / 1000
	var images []Image
	if raw.Data.TaskResult != nil {
		for _, img := range raw.Data.TaskResult.Images {
			images = append(images, urlImage(img.URL, "png", created, klingResultTTL))
		}
	}
	resp := imageResponse(ep.Operation, "", created, images)
	resp.ID = raw.Data.TaskID
	resp.ProviderResponseID = raw.RequestID
	resp.Resource = Resource{ID: raw.Data.TaskID, Status: raw.Data.TaskStatus}
	resp.Usage = imagesUsage(images, "", "")
	if strings.EqualFold(raw.Data.TaskStatus, "failed") && raw.Data.TaskStatusMsg != "" {
		resp.Audit = append(resp.Audit, filteredAudit("$.data.task_status_msg", raw.Data.TaskStatusMsg))
	}
	return resp, nil
}

func (klingCodec) encodeResponse(_ *catgen.Endpoint, resp *Response) ([]byte, string, error) {
	out := klingEnvelope{Message: "SUCCEED", RequestID: resp.ProviderResponseID}
	out.Data.TaskID = firstNonEmpty(resp.Resource.ID, resp.ID)
	out.Data.TaskStatus = firstNonEmpty(resp.Resource.Status, "succeed")
	created := responseCreated(resp) * 1000
	out.Data.CreatedAt, out.Data.UpdatedAt = created, created
	if images := resp.Images(); len(images) > 0 {
		out.Data.TaskStatus = "succeed"
		out.Data.TaskResult = &struct {
			Images []klingImage `json:"images"`
		}{}
		for i, image := range images {
			out.Data.TaskResult.Images = append(out.Data.TaskResult.Images, klingImage{Index: i, URL: imageValue(image)})
		}
	}
	data, err := sonic.Marshal(out)
	return data, "", err
}
