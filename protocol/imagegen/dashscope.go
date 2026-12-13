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

const dashScopeResultTTL = 24 * time.Hour

var dashScopeKnownParameters = map[string]bool{
	"negative_prompt": true, "size": true, "n": true, "seed": true, "prompt_extend": true, "watermark": true,
}

type dashScopeCodec struct{}

func dashScopeAsync(ep *catgen.Endpoint) bool {
	return ep.AsyncTask != nil
}

func (dashScopeCodec) decodeRequest(ep *catgen.Endpoint, body []byte, _ http.Header, req *canonical.Request) error {
	doc, err := decodeJSONObject("dashscope image request", body)
	if err != nil {
		return err
	}
	image := req.Image
	if req.Model, err = stringField(doc, "model"); err != nil {
		return err
	}
	if dashScopeAsync(ep) {
		if image.Prompt, err = stringField(doc, "input.prompt"); err != nil {
			return err
		}
		if image.NegativePrompt, err = stringField(doc, "input.negative_prompt"); err != nil {
			return err
		}
		if ref := doc.Get("input.ref_img"); ref.Exists() {
			r, err := refFromWire(ref.String())
			if err != nil {
				return routingerr.Wrap(routingerr.KindInvalidParam, "input.ref_img", err)
			}
			image.SourceImages = append(image.SourceImages, r)
		}
	} else {
		for _, msg := range doc.Get("input.messages").Array() {
			for i, part := range msg.Get("content").Array() {
				switch {
				case part.Get("text").Exists():
					image.Prompt = strings.TrimSpace(image.Prompt + "\n" + part.Get("text").String())
				case part.Get("image").Exists():
					r, err := refFromWire(part.Get("image").String())
					if err != nil {
						return routingerr.Wrap(routingerr.KindInvalidParam, fmt.Sprintf("input.messages[].content[%d].image", i), err)
					}
					image.SourceImages = append(image.SourceImages, r)
				}
			}
		}
		if len(image.SourceImages) > 0 {
			image.Verb = "edit"
		}
	}
	params := doc.Get("parameters")
	if neg, err := stringField(params, "negative_prompt"); err != nil {
		return err
	} else if neg != "" {
		image.NegativePrompt = neg
	}
	size, err := stringField(params, "size")
	if err != nil {
		return err
	}
	if tier := arkResolution(size); tier != "" {
		image.Resolution = tier
	} else {
		image.Size = strings.ReplaceAll(size, "*", "x")
	}
	if image.N, err = intPtr(params, "n"); err != nil {
		return err
	}
	if image.Seed, err = int64Ptr(params, "seed"); err != nil {
		return err
	}
	if image.PromptExtend, err = boolPtr(params, "prompt_extend"); err != nil {
		return err
	}
	if image.Watermark, err = boolPtr(params, "watermark"); err != nil {
		return err
	}
	if extras := extrasOf(params, dashScopeKnownParameters); extras != nil {
		image.Extras = extras
	}
	return nil
}

func dashScopeSupportsTierSize(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.HasPrefix(m, "wan2.6") || strings.HasPrefix(m, "wan2.7")
}

func (dashScopeCodec) encodeRequest(ep *catgen.Endpoint, req *canonical.Request) ([]byte, http.Header, error) {
	image := req.Image
	params := map[string]any{}
	if pw, ph, ok := canonical.ParseImageSize(image.Size); ok {
		params["size"] = fmt.Sprintf("%d*%d", pw, ph)
	} else if image.Resolution != "" && image.AspectRatio == "" && dashScopeSupportsTierSize(req.Model) {
		params["size"] = arkResolutionOrDefault(image.Resolution)
	} else if w, h := imageDims(image); w > 0 && h > 0 {
		params["size"] = fmt.Sprintf("%d*%d", w, h)
	}
	if image.N != nil {
		params["n"] = *image.N
	}
	if image.Seed != nil {
		params["seed"] = *image.Seed
	}
	if image.PromptExtend != nil {
		params["prompt_extend"] = *image.PromptExtend
	}
	if image.Watermark != nil {
		params["watermark"] = *image.Watermark
	}
	async := dashScopeAsync(ep)
	if image.NegativePrompt != "" && !async {
		params["negative_prompt"] = image.NegativePrompt
	}
	if req.ClientFormat == canonical.ClientFormat(FormatDashScope) {
		for k, v := range image.Extras {
			params[k] = json.RawMessage(v)
		}
	}
	body := map[string]any{"model": req.Model}
	header := http.Header{"Content-Type": {"application/json"}}
	if async {
		input := map[string]any{"prompt": image.Prompt}
		if image.NegativePrompt != "" {
			input["negative_prompt"] = image.NegativePrompt
		}
		if len(image.SourceImages) > 0 {
			v, err := wireImageValue(image.SourceImages[0])
			if err != nil {
				return nil, nil, err
			}
			input["ref_img"] = v
			if len(image.SourceImages) > 1 {
				addImageLossy(req, FormatDashScope, "image", fmt.Sprintf("dashscope async image synthesis accepts one ref_img; dropped %d more", len(image.SourceImages)-1))
			}
		}
		body["input"] = input
		header.Set("X-DashScope-Async", "enable")
	} else {
		content := make([]map[string]any, 0, 1+len(image.SourceImages))
		for _, ref := range image.SourceImages {
			v, err := wireImageValue(ref)
			if err != nil {
				return nil, nil, err
			}
			content = append(content, map[string]any{"image": v})
		}
		content = append(content, map[string]any{"text": image.Prompt})
		body["input"] = map[string]any{"messages": []map[string]any{{"role": "user", "content": content}}}
	}
	if len(params) > 0 {
		body["parameters"] = params
	}
	recordLossy(req, FormatDashScope, map[string]bool{"negative_prompt": true, "seed": true, "watermark": true, "prompt_extend": true, "n": true, "reference_images": true})
	data, err := requestJSON.Marshal(body)
	return data, header, err
}

type dashScopeResponse struct {
	RequestID string          `json:"request_id"`
	Code      string          `json:"code,omitempty"`
	Message   string          `json:"message,omitempty"`
	Output    dashScopeOutput `json:"output"`
	Usage     *dashScopeUsage `json:"usage,omitempty"`
}

type dashScopeOutput struct {
	TaskID     string            `json:"task_id,omitempty"`
	TaskStatus string            `json:"task_status,omitempty"`
	Choices    []dashScopeChoice `json:"choices,omitempty"`
	Results    []dashScopeResult `json:"results,omitempty"`
	Code       string            `json:"code,omitempty"`
	Message    string            `json:"message,omitempty"`
}

type dashScopeChoice struct {
	FinishReason string `json:"finish_reason,omitempty"`
	Message      struct {
		Role    string                 `json:"role"`
		Content []dashScopeContentPart `json:"content"`
	} `json:"message"`
}

type dashScopeContentPart struct {
	Image string `json:"image,omitempty"`
	Text  string `json:"text,omitempty"`
}

type dashScopeResult struct {
	URL          string `json:"url,omitempty"`
	OrigPrompt   string `json:"orig_prompt,omitempty"`
	ActualPrompt string `json:"actual_prompt,omitempty"`
	Code         string `json:"code,omitempty"`
	Message      string `json:"message,omitempty"`
}

type dashScopeUsage struct {
	Width            int64  `json:"width,omitempty"`
	Height           int64  `json:"height,omitempty"`
	OutputWidth      int64  `json:"output_width,omitempty"`
	OutputHeight     int64  `json:"output_height,omitempty"`
	Size             string `json:"size,omitempty"`
	ImageCount       int64  `json:"image_count"`
	OutputImageCount int64  `json:"output_image_count,omitempty"`
}

func (dashScopeCodec) decodeResponse(ep *catgen.Endpoint, body []byte, _ http.Header) (*canonical.Response, error) {
	var raw dashScopeResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("dashscope image decode response: %w", err)
	}
	if errCode := firstNonEmpty(raw.Code, raw.Output.Code); errCode != "" && len(raw.Output.Choices) == 0 && len(raw.Output.Results) == 0 && raw.Output.TaskID == "" {
		return nil, routingerr.New(routingerr.KindUpstreamError, fmt.Sprintf("dashscope image generation failed: %s %s", errCode, firstNonEmpty(raw.Message, raw.Output.Message)))
	}
	created := time.Now().Unix()
	var images []canonical.ImageContent
	var audit []canonical.FieldAuditEntry
	size := ""
	if raw.Usage != nil {
		switch {
		case raw.Usage.Width > 0 && raw.Usage.Height > 0:
			size = fmt.Sprintf("%dx%d", raw.Usage.Width, raw.Usage.Height)
		case raw.Usage.OutputWidth > 0 && raw.Usage.OutputHeight > 0:
			size = fmt.Sprintf("%dx%d", raw.Usage.OutputWidth, raw.Usage.OutputHeight)
		case strings.TrimSpace(raw.Usage.Size) != "":
			size = strings.ReplaceAll(strings.TrimSpace(raw.Usage.Size), "*", "x")
		}
	}
	for _, choice := range raw.Output.Choices {
		for _, part := range choice.Message.Content {
			if part.Image != "" {
				img := urlImage(part.Image, "png", created, dashScopeResultTTL)
				img.Size = size
				images = append(images, img)
			}
		}
	}
	for i, result := range raw.Output.Results {
		if result.URL == "" {
			audit = append(audit, filteredAudit(ep, fmt.Sprintf("$.output.results[%d]", i), result.Code+": "+result.Message))
			continue
		}
		img := urlImage(result.URL, "png", created, dashScopeResultTTL)
		img.RevisedPrompt = result.ActualPrompt
		img.Size = size
		images = append(images, img)
	}
	resp := imageResponse(ep.Operation, "", created, images)
	resp.ID = raw.Output.TaskID
	resp.ProviderResponseID = raw.RequestID
	resp.Resource.ID = raw.Output.TaskID
	resp.Resource.Status = raw.Output.TaskStatus
	resp.Usage = imageUsage(images, size, "")
	if raw.Usage != nil {
		reported := raw.Usage.ImageCount
		if reported == 0 {
			reported = raw.Usage.OutputImageCount
		}
		if reported != 0 && reported != resp.Usage.ImageOutputCount && len(images) > 0 {
			resp.Usage.ImageOutputCount = reported
		}
	}
	resp.FieldAudit = audit
	return resp, nil
}

func (dashScopeCodec) encodeResponse(ep *catgen.Endpoint, resp *canonical.Response) ([]byte, string, error) {
	images := responseImages(resp)
	out := dashScopeResponse{RequestID: resp.ProviderResponseID, Usage: &dashScopeUsage{ImageCount: int64(len(images))}}
	if len(images) > 0 {
		if w, h, ok := canonical.ParseImageSize(pixelSize(images[0])); ok {
			out.Usage.Width, out.Usage.Height = w, h
		}
	}
	if dashScopeAsync(ep) {
		out.Output.TaskID = firstNonEmpty(resp.Resource.ID, resp.ID)
		out.Output.TaskStatus = firstNonEmpty(resp.Resource.Status, "SUCCEEDED")
		for _, image := range images {
			out.Output.Results = append(out.Output.Results, dashScopeResult{URL: dashScopeImageValue(image), ActualPrompt: image.RevisedPrompt})
		}
	} else {
		choice := dashScopeChoice{FinishReason: "stop"}
		choice.Message.Role = "assistant"

		choice.Message.Content = []dashScopeContentPart{}
		for _, image := range images {
			choice.Message.Content = append(choice.Message.Content, dashScopeContentPart{Image: dashScopeImageValue(image)})
		}
		out.Output.Choices = []dashScopeChoice{choice}
	}
	data, err := sonic.Marshal(out)
	return data, "", err
}

func dashScopeImageValue(image canonical.ImageContent) string {
	if image.URL != "" {
		return image.URL
	}
	if strings.HasPrefix(image.Data, "data:") {
		return image.Data
	}
	return "data:" + firstNonEmpty(image.MediaType, "image/png") + ";base64," + image.Data
}

func (dashScopeCodec) encodeError(statusCode int, ce protocol.ClientError) ([]byte, error) {
	code := ce.Code
	if code == "" {
		switch {
		case statusCode == http.StatusUnauthorized:
			code = "InvalidApiKey"
		case statusCode == http.StatusTooManyRequests:
			code = "Throttling"
		case statusCode >= http.StatusInternalServerError:
			code = "InternalError"
		default:
			code = "InvalidParameter"
		}
	}
	return sonic.Marshal(map[string]string{"code": code, "message": ce.Message, "request_id": ""})
}
