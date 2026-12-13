// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaicompat

import (
	"fmt"
	"strconv"
	"time"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

const (
	operationVideoGenerate = "video.generate"
	operationVideoGet      = "video.get"
)

type oaiVideoResource struct {
	ID                 string         `json:"id"`
	Object             string         `json:"object"`
	Model              string         `json:"model"`
	Status             string         `json:"status"`
	Progress           int64          `json:"progress"`
	CreatedAt          int64          `json:"created_at"`
	CompletedAt        *int64         `json:"completed_at"`
	ExpiresAt          *int64         `json:"expires_at"`
	Prompt             *string        `json:"prompt"`
	Size               string         `json:"size"`
	Seconds            string         `json:"seconds"`
	RemixedFromVideoID *string        `json:"remixed_from_video_id"`
	Error              *oaiVideoError `json:"error"`
}

type oaiVideoError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func decodeOpenAIVideoResponse(operationID string, body []byte) (*canonical.Response, error) {
	var raw oaiVideoResource
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("openai video decode response: %w", err)
	}
	video := &canonical.VideoResult{
		Progress:           raw.Progress,
		Seconds:            raw.Seconds,
		Size:               raw.Size,
		Prompt:             raw.Prompt,
		CompletedAt:        raw.CompletedAt,
		ExpiresAt:          raw.ExpiresAt,
		RemixedFromVideoID: raw.RemixedFromVideoID,
	}
	if raw.Error != nil {
		video.Error = &canonical.VideoError{Code: raw.Error.Code, Message: raw.Error.Message}
	}
	resp := &canonical.Response{
		ID:                 raw.ID,
		Model:              raw.Model,
		FinalModel:         raw.Model,
		ProviderResponseID: raw.ID,
		Resource: canonical.CanonicalResource{
			ID:          raw.ID,
			Status:      raw.Status,
			Timestamp:   strconv.FormatInt(raw.CreatedAt, 10),
			OperationID: operationID,
		},
		Video: video,
	}
	resp.MarkExtracted("provider.response.id", "$.id")
	resp.MarkExtracted("response.model.name", "$.model")
	return resp, nil
}

func encodeOpenAIVideoResponse(resp *canonical.Response) ([]byte, error) {
	video := resp.Video
	if video == nil {
		video = &canonical.VideoResult{}
	}
	out := oaiVideoResource{
		ID:                 resp.Resource.ID,
		Object:             "video",
		Model:              resp.Model,
		Status:             resp.Resource.Status,
		Progress:           video.Progress,
		CreatedAt:          time.Now().Unix(),
		CompletedAt:        video.CompletedAt,
		ExpiresAt:          video.ExpiresAt,
		Prompt:             video.Prompt,
		Size:               video.Size,
		Seconds:            video.Seconds,
		RemixedFromVideoID: video.RemixedFromVideoID,
	}
	if out.ID == "" {
		out.ID = resp.ID
	}
	if out.Status == "" {
		out.Status = "queued"
	}
	if ts, err := strconv.ParseInt(resp.Resource.Timestamp, 10, 64); err == nil && ts > 0 {
		out.CreatedAt = ts
	}
	if video.Error != nil {
		out.Error = &oaiVideoError{Code: video.Error.Code, Message: video.Error.Message}
	}
	return sonic.Marshal(out)
}
