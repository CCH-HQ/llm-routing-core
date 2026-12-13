// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imagegen

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

const aliyunYikeResultTTL = 24 * time.Hour

var aliyunYikeImageRatios = []string{"1:1", "16:9", "9:16", "4:3", "3:4", "21:9", "4:5", "5:4", "2:3", "3:2"}

type aliyunYikeCodec struct{}

type aliyunYikeInput struct {
	Prompt string            `json:"Prompt,omitempty"`
	Medias []aliyunYikeMedia `json:"Medias,omitempty"`
}

type aliyunYikeMedia struct {
	Type    string `json:"Type"`
	URL     string `json:"URL,omitempty"`
	MediaId string `json:"MediaId,omitempty"`
}

func (aliyunYikeCodec) decodeRequest(_ *catgen.Endpoint, body []byte, _ http.Header, req *canonical.Request) error {
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil
	}
	doc, err := decodeJSONObject("aliyun_yike image request", body)
	if err != nil {
		return err
	}
	image := req.Image
	if p, err := stringField(doc, "Prompt"); err != nil {
		return err
	} else if p != "" {
		image.Prompt = p
	}
	for i, m := range doc.Get("Medias").Array() {
		link := strings.TrimSpace(m.Get("URL").String())
		if link == "" {
			link = strings.TrimSpace(m.Get("Url").String())
		}
		if link == "" {
			continue
		}
		r, err := refFromWire(link)
		if err != nil {
			return routingerr.Wrap(routingerr.KindInvalidParam, fmt.Sprintf("Medias[%d].URL", i), err)
		}
		image.SourceImages = append(image.SourceImages, r)
	}
	if len(image.SourceImages) > 0 {
		image.Verb = "edit"
	}
	return nil
}

func (c aliyunYikeCodec) encodeRequest(ep *catgen.Endpoint, req *canonical.Request) ([]byte, http.Header, error) {
	body, header, _, err := c.encodeRequestQuery(ep, req)
	return body, header, err
}

func (aliyunYikeCodec) encodeRequestQuery(_ *catgen.Endpoint, req *canonical.Request) ([]byte, http.Header, url.Values, error) {
	image := req.Image
	q := url.Values{}
	if req.Model != "" {
		q.Set("Model", req.Model)
	}

	jobType := "text_to_image"
	var medias []aliyunYikeMedia
	if len(image.SourceImages) > 0 {
		jobType = "image_to_image"
		limit := len(image.SourceImages)
		if limit > 9 {
			addImageLossy(req, FormatAliyunYike, "image", fmt.Sprintf("aliyun_yike image_to_image accepts up to 9 reference images; dropped %d more", limit-9))
			limit = 9
		}
		for i := range limit {
			link := strings.TrimSpace(image.SourceImages[i].SourcePath)
			if !isAliyunYikeMediaURL(link) {
				return nil, nil, nil, routingerr.New(routingerr.KindUnprocessable, "aliyun_yike image_to_image passes Input in the URL query and requires remote http(s) or oss image URLs; inline image bytes are not supported")
			}
			medias = append(medias, aliyunYikeMedia{Type: "image", URL: link})
		}
	}

	var extras canonical.Extras
	if req.ClientFormat == canonical.ClientFormat(FormatAliyunYike) {
		extras = image.Extras
	}
	if raw, ok := extras["job_type"]; ok {
		var jt string
		if json.Unmarshal(raw, &jt) == nil && strings.TrimSpace(jt) != "" {
			jobType = strings.TrimSpace(jt)
		}
	}
	q.Set("JobType", jobType)

	inBytes, err := requestJSON.Marshal(aliyunYikeInput{
		Prompt: image.Prompt,
		Medias: medias,
	})
	if err != nil {
		return nil, nil, nil, err
	}
	q.Set("Input", string(inBytes))

	if ratio := requestAspectRatio(image, aliyunYikeImageRatios); ratio != "" {
		q.Set("AspectRatio", ratio)
	}
	if res := aliyunYikeImageResolution(image); res != "" {
		q.Set("Resolution", res)
	}
	if image.N != nil && *image.N > 0 {
		q.Set("N", strconv.Itoa(*image.N))
	}

	if raw, ok := extras["scene"]; ok {
		var s string
		if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" {
			q.Set("Scene", strings.TrimSpace(s))
		}
	}
	if raw, ok := extras["user_data"]; ok {
		q.Set("UserData", rawStringOrJSON(raw))
	}
	if raw, ok := extras["client_token"]; ok {
		var s string
		if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" {
			q.Set("ClientToken", strings.TrimSpace(s))
		}
	}

	jobParams := map[string]any{}
	if image.PromptExtend != nil {
		jobParams["PromptExtend"] = *image.PromptExtend
	}
	if raw, ok := extras["prompt_extend_mode"]; ok {
		var s string
		if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" {
			jobParams["PromptExtendMode"] = strings.TrimSpace(s)
		}
	}
	if len(jobParams) > 0 {
		jpBytes, err := requestJSON.Marshal(jobParams)
		if err != nil {
			return nil, nil, nil, err
		}
		q.Set("JobParameters", string(jpBytes))
	}

	recordLossy(req, FormatAliyunYike, map[string]bool{
		"prompt_extend": true, "n": true, "reference_images": true,
	})
	return nil, http.Header{}, q, nil
}

func isAliyunYikeMediaURL(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "oss://")
}

func aliyunYikeImageResolution(image *canonical.ImageRequest) string {
	switch strings.ToUpper(strings.TrimSpace(image.Resolution)) {
	case "1K", "2K", "4K":
		return strings.ToUpper(strings.TrimSpace(image.Resolution))
	}
	w, h := imageDims(image)
	longEdge := max(w, h)
	switch {
	case longEdge >= 3072:
		return "4K"
	case longEdge >= 1600:
		return "2K"
	case longEdge > 0:
		return "1K"
	default:
		return ""
	}
}

func rawStringOrJSON(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

type aliyunYikeImageResponse struct {
	RequestId          string            `json:"RequestId,omitempty"`
	JobId              string            `json:"JobId,omitempty"`
	Code               string            `json:"Code,omitempty"`
	Message            string            `json:"Message,omitempty"`
	ImageGenerationJob *aliyunYikeImgJob `json:"ImageGenerationJob,omitempty"`
}

type aliyunYikeImgJob struct {
	JobId        string `json:"JobId,omitempty"`
	Status       string `json:"Status,omitempty"`
	Model        string `json:"Model,omitempty"`
	Output       any    `json:"Output,omitempty"`
	Resolution   string `json:"Resolution,omitempty"`
	AspectRatio  string `json:"AspectRatio,omitempty"`
	ErrorMessage string `json:"ErrorMessage,omitempty"`
}

func (aliyunYikeCodec) decodeResponse(ep *catgen.Endpoint, body []byte, _ http.Header) (*canonical.Response, error) {
	var raw aliyunYikeImageResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("aliyun_yike image decode response: %w", err)
	}
	if raw.Code != "" && raw.JobId == "" && raw.ImageGenerationJob == nil {
		return nil, routingerr.New(routingerr.KindUpstreamError, fmt.Sprintf("aliyun_yike image generation failed: %s %s", raw.Code, raw.Message))
	}

	created := time.Now().Unix()
	var images []canonical.ImageContent
	jobID := raw.JobId
	status := "Created"
	model := ""

	if job := raw.ImageGenerationJob; job != nil {
		if job.JobId != "" {
			jobID = job.JobId
		}
		if job.Status != "" {
			status = job.Status
		}
		model = job.Model
		for _, link := range parseYikeOutputURLs(gjson.GetBytes(body, "ImageGenerationJob.Output")) {
			images = append(images, urlImage(link, "png", created, aliyunYikeResultTTL))
		}
	}

	resp := imageResponse(ep.Operation, model, created, images)
	resp.ID = jobID
	resp.ProviderResponseID = raw.RequestId
	resp.Resource.ID = jobID
	resp.Resource.Status = status
	resp.Usage = imageUsage(images, "", "")
	return resp, nil
}

func parseYikeOutputURLs(output gjson.Result) []string {
	if !output.Exists() || output.Type == gjson.Null {
		return nil
	}
	doc := output
	if output.Type == gjson.String {
		s := strings.TrimSpace(output.Str)
		if s == "" || !gjson.Valid(s) {
			return nil
		}
		doc = gjson.Parse(s)
	}
	var urls []string
	for _, m := range doc.Get("Medias").Array() {
		link := strings.TrimSpace(m.Get("OutputUrl").String())
		if link == "" {
			link = strings.TrimSpace(m.Get("Url").String())
		}
		if link == "" {
			link = strings.TrimSpace(m.Get("URL").String())
		}
		if link != "" {
			urls = append(urls, link)
		}
	}
	return urls
}

func (aliyunYikeCodec) encodeResponse(_ *catgen.Endpoint, resp *canonical.Response) ([]byte, string, error) {
	images := responseImages(resp)
	medias := make([]map[string]string, 0, len(images))
	for _, img := range images {
		link := img.URL
		if link == "" && img.Data != "" {
			link = "data:" + firstNonEmpty(img.MediaType, "image/png") + ";base64," + img.Data
		}
		if link != "" {
			medias = append(medias, map[string]string{"OutputUrl": link})
		}
	}
	outJSON, err := sonic.Marshal(map[string]any{"Medias": medias})
	if err != nil {
		return nil, "", err
	}
	jobID := firstNonEmpty(resp.Resource.ID, resp.ID)
	payload := aliyunYikeImageResponse{
		RequestId: resp.ProviderResponseID,
		ImageGenerationJob: &aliyunYikeImgJob{
			JobId:  jobID,
			Status: firstNonEmpty(resp.Resource.Status, "Finished"),
			Model:  resp.Model,
			Output: string(outJSON),
		},
	}
	data, err := sonic.Marshal(payload)
	return data, "", err
}

type aliyunYikeErrorEnvelope struct {
	Code      string `json:"Code"`
	Message   string `json:"Message"`
	RequestId string `json:"RequestId"`
}

func (aliyunYikeCodec) encodeError(statusCode int, ce protocol.ClientError) ([]byte, error) {
	code := ce.Code
	if code == "" {
		switch {
		case statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden:
			code = "InvalidAccessKeyId.NotFound"
		case statusCode == http.StatusTooManyRequests:
			code = "Throttling"
		case statusCode >= http.StatusInternalServerError:
			code = "InternalError"
		default:
			code = "InvalidParameter"
		}
	}
	return json.Marshal(aliyunYikeErrorEnvelope{Code: code, Message: ce.Message})
}
