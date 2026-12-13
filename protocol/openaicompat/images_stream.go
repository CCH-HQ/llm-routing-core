package openaicompat

import (
	"errors"
	"time"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func streamImages(evt *canonical.StreamEvent) []canonical.ImageContent {
	var out []canonical.ImageContent
	for _, blocks := range [][]canonical.ContentBlock{evt.MediaDelta, evt.ContentDelta} {
		for _, block := range blocks {
			if block.Type == canonical.ContentTypeImage && block.Image != nil {
				out = append(out, *block.Image)
			}
		}
	}
	return out
}

const NoImageGeneratedMessage = "the upstream model returned no image"

func imagesStreamEvent(evt *canonical.StreamEvent) bool {
	kind := evt.RawEventType
	if kind == "" {
		kind = gjson.GetBytes(evt.RawData, "type").Str
	}
	return isOpenAIImageStreamEventType(kind)
}

type imagesStreamCompletedOut struct {
	Type         string         `json:"type"`
	B64JSON      string         `json:"b64_json"`
	CreatedAt    int64          `json:"created_at"`
	Size         string         `json:"size"`
	Quality      string         `json:"quality"`
	Background   string         `json:"background"`
	OutputFormat string         `json:"output_format"`
	Usage        *oaiImageUsage `json:"usage"`
}

func (e *chatStreamEncoder) encodeImages(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	if evt == nil {
		return nil, nil
	}

	if evt.SourceProtocol == e.adapter.Name() && imagesStreamEvent(evt) {
		e.imagesRelayed = true
		return e.adapter.EncodeStreamEvents(evt)
	}
	if evt.Type == canonical.StreamEventError {
		return encodeOpenAIImagesStreamError(evt)
	}
	if e.finished || e.imagesRelayed {
		return nil, nil
	}
	for _, image := range streamImages(evt) {
		if canonical.StripDataURL(image.Data) == "" {
			return nil, errors.New("imaging: OpenAI image streams require base64 image data")
		}
		e.images = append(e.images, image)
	}
	if evt.Usage != nil {
		e.imagesUsage = canonical.MaxUsage(e.imagesUsage, *evt.Usage)
	}
	if evt.Type != canonical.StreamEventDone {
		return nil, nil
	}
	e.finished = true
	if len(e.images) == 0 {

		return encodeOpenAIImagesStreamError(&canonical.StreamEvent{
			Type:  canonical.StreamEventError,
			Error: &canonical.StreamError{Type: "upstream_error", Message: NoImageGeneratedMessage},
		})
	}
	kind := imageGenerationStreamEventPrefix + "completed"
	if e.imagesOperation == operationImageEdit {
		kind = imageEditStreamEventPrefix + "completed"
	}
	out := make([]protocol.EncodedStreamEvent, 0, len(e.images))
	now := time.Now().Unix()
	for i, image := range e.images {

		completed := imagesStreamCompletedOut{
			Type:         kind,
			B64JSON:      canonical.StripDataURL(image.Data),
			CreatedAt:    now,
			Size:         firstNonEmptyString(image.Size, imageSizeOf(image), "auto"),
			Quality:      firstNonEmptyString(image.Quality, "auto"),
			Background:   firstNonEmptyString(image.Background, "auto"),
			OutputFormat: firstNonEmptyString(image.OutputFormat, canonical.ImageFormatOf(image.MediaType), "png"),
			Usage:        encodeOpenAIImageUsage(canonical.Usage{}),
		}
		if i == len(e.images)-1 {
			completed.Usage = encodeOpenAIImageUsage(e.imagesUsage)
		}
		data, err := sonic.Marshal(completed)
		if err != nil {
			return nil, err
		}
		out = append(out, protocol.EncodedStreamEvent{EventName: kind, Data: data})
	}
	return out, nil
}

func encodeOpenAIImagesStreamError(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	msg, errType := "stream failed", "api_error"
	var code, param any
	if evt != nil && evt.Error != nil {
		if evt.Error.Message != "" {
			msg = evt.Error.Message
		}
		if evt.Error.Type != "" {
			errType = evt.Error.Type
		}
		if evt.Error.Code != "" {
			code = evt.Error.Code
		}
	}
	data, err := sonic.Marshal(map[string]any{
		"error": map[string]any{
			"code":    code,
			"message": msg,
			"param":   param,
			"type":    errType,
		},
	})
	if err != nil {
		return nil, err
	}
	return []protocol.EncodedStreamEvent{{EventName: "error", Data: data}}, nil
}
