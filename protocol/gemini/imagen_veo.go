package gemini

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func looksLikeGeminiImagePredictResponse(body []byte) bool {
	trimmed := strings.TrimSpace(string(body))
	if !strings.HasPrefix(trimmed, "{") {
		return false
	}
	var probe struct {
		Predictions []map[string]json.RawMessage `json:"predictions"`
	}
	if err := sonic.Unmarshal(body, &probe); err != nil || len(probe.Predictions) == 0 {
		return false
	}
	for _, pred := range probe.Predictions {
		if _, ok := pred["bytesBase64Encoded"]; ok {
			return true
		}
		if _, ok := pred["mimeType"]; ok {
			return true
		}
		if _, ok := pred["gcsUri"]; ok {
			return true
		}
	}
	return false
}

func extractFirstUserText(messages []canonical.Message) string {
	for _, msg := range messages {
		if msg.Role != canonical.RoleUser {
			continue
		}
		for _, cb := range msg.Content {
			if cb.Type == canonical.ContentTypeText && strings.TrimSpace(cb.Text) != "" {
				return strings.TrimSpace(cb.Text)
			}
		}
	}
	return ""
}

// --- Veo (video.generate sync) ---

type geminiVideoPredictRequest struct {
	Instances  []geminiVideoPredictInstance `json:"instances"`
	Parameters map[string]any               `json:"parameters,omitempty"`
}

type geminiVideoPredictInstance struct {
	Prompt string              `json:"prompt"`
	Image  *geminiPredictImage `json:"image,omitempty"`
	Video  *geminiPredictImage `json:"video,omitempty"`
}

func looksLikeGeminiVeoPath(path string) bool {
	if !strings.Contains(strings.ToLower(path), "veo") {
		return false
	}
	return strings.Contains(path, ":predictLongRunning") ||
		strings.Contains(path, ":generateVideos") ||
		strings.Contains(path, "/predictLongRunning")
}

func decodeGeminiVeoRequest(body []byte, path string) (*canonical.Request, error) {
	var raw geminiVideoPredictRequest
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode gemini veo request: %w", err)
	}
	prompt := ""
	var srcImage *canonical.MediaRef
	var srcVideo *canonical.MediaRef
	if len(raw.Instances) > 0 {
		prompt = raw.Instances[0].Prompt
		if raw.Instances[0].Image != nil {
			srcImage = mediaRefFromPredictImage(*raw.Instances[0].Image, canonical.MediaKindImage)
		}
		if raw.Instances[0].Video != nil {
			srcVideo = mediaRefFromPredictImage(*raw.Instances[0].Video, canonical.MediaKindVideo)
		}
	}
	req := &canonical.Request{
		Operation:            canonical.OperationGenerate,
		OperationID:          "video.generate",
		InboundSDKType:       "google",
		InboundRequestFormat: "Google Gemini Veo",
		InboundEndpointType:  "video",
		InboundOperation:     "video.generate",
		Transport:            "http",
		ClientFormat:         canonical.FormatGemini,
		Model:                modelFromPath(path),
		Video: &canonical.VideoRequest{
			Prompt:      prompt,
			SourceImage: srcImage,
			SourceVideo: srcVideo,
		},
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	req.Resource.OperationID = "video.generate"
	req.MarkExtracted("endpoint.operation", "catalog.video.generate")
	req.MarkExtracted("resource.operation_id", "catalog.video.generate")
	if strings.TrimSpace(prompt) != "" {
		req.MarkPresentValue("content.text", "$.instances[0].prompt", prompt)
		req.Messages = []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: prompt}},
		}}
	}
	if duration, ok := intFromAny(raw.Parameters["durationSeconds"]); ok {
		millis := int64(duration) * 1_000
		req.Video.DurationMillis = &millis
	}
	if aspect, ok := stringFromAny(raw.Parameters["aspectRatio"]); ok {
		req.Video.AspectRatio = aspect
	}
	if fps, ok := intFromAny(raw.Parameters["fps"]); ok {
		req.Video.FPS = &fps
	}
	if resolution, ok := stringFromAny(raw.Parameters["resolution"]); ok {
		req.Video.Resolution = resolution
	}
	if len(raw.Parameters) > 0 {
		req.ProviderScopedFields["provider.google.veo.parameters"] = cloneMap(raw.Parameters)
	}
	return req, nil
}

func encodeGeminiVeoRequest(req *canonical.Request) ([]byte, error) {
	if req == nil || req.Video == nil {
		return nil, fmt.Errorf("encode gemini veo: nil request or missing Video subrequest")
	}
	prompt := strings.TrimSpace(req.Video.Prompt)
	if prompt == "" {
		prompt = extractFirstUserText(req.Messages)
	}
	if prompt == "" {
		return nil, fmt.Errorf("encode gemini veo: missing prompt")
	}
	instance := geminiVideoPredictInstance{Prompt: prompt}
	if req.Video.SourceImage != nil {
		image, err := predictImageFromMediaRef(req.Video.SourceImage)
		if err != nil {
			return nil, fmt.Errorf("encode gemini veo image: %w", err)
		}
		instance.Image = image
	}
	if req.Video.SourceVideo != nil {
		video, err := predictImageFromMediaRef(req.Video.SourceVideo)
		if err != nil {
			return nil, fmt.Errorf("encode gemini veo video: %w", err)
		}
		instance.Video = video
	}
	raw := geminiVideoPredictRequest{
		Instances: []geminiVideoPredictInstance{instance},
	}
	params := map[string]any{}
	if req.Video.DurationMillis != nil && *req.Video.DurationMillis > 0 {

		params["durationSeconds"] = (*req.Video.DurationMillis + 999) / 1_000
	}
	if aspect := strings.TrimSpace(req.Video.AspectRatio); aspect != "" {
		params["aspectRatio"] = aspect
	}
	if req.Video.FPS != nil && *req.Video.FPS > 0 {
		params["fps"] = *req.Video.FPS
	}
	if resolution := strings.TrimSpace(req.Video.Resolution); resolution != "" {
		params["resolution"] = resolution
	}
	if scoped, ok := req.ProviderScopedFields["provider.google.veo.parameters"].(map[string]any); ok {
		if su, ok := stringFromAny(scoped["storageUri"]); ok && strings.TrimSpace(su) != "" {
			params["storageUri"] = strings.TrimSpace(su)
		} else if su, ok := stringFromAny(scoped["gcsOutputDirectory"]); ok && strings.TrimSpace(su) != "" {
			params["storageUri"] = strings.TrimSpace(su)
		}
		for _, k := range []string{"sampleCount", "seed", "negativePrompt", "personGeneration", "enhancePrompt", "generateAudio", "compressionQuality"} {
			if _, exists := params[k]; !exists {
				if v, ok := scoped[k]; ok && v != nil {
					params[k] = v
				}
			}
		}
	}
	if len(params) > 0 {
		raw.Parameters = params
	}

	return geminiSortedSonic.Marshal(raw)
}

func encodeGeminiVeoResponse(resp *canonical.Response) ([]byte, error) {
	if resp == nil {
		return nil, fmt.Errorf("encode gemini veo response: nil")
	}
	type sample struct {
		Video veoVideo `json:"video"`
	}
	samples := []sample{}
	for _, choice := range resp.Choices {
		for _, cb := range choice.Message.Content {
			if cb.Type != canonical.ContentTypeVideo || cb.Video == nil {
				continue
			}
			samples = append(samples, sample{Video: veoVideo{
				URI:                cb.Video.URL,
				BytesBase64Encoded: cb.Video.Data,
				MimeType:           firstNonEmpty(cb.Video.MediaType, "video/mp4"),
			}})
		}
	}
	name := resp.Resource.ID
	if strings.TrimSpace(name) == "" {
		name = resp.ID
	}
	body := map[string]any{"name": name}
	switch {
	case strings.EqualFold(resp.Resource.Status, "failed"):
		body["done"] = true
		body["error"] = map[string]any{"message": "the video generation failed"}
	case strings.EqualFold(resp.Resource.Status, "succeeded") || resp.Resource.Status == "":
		body["done"] = true
		body["response"] = map[string]any{"generateVideoResponse": map[string]any{"generatedSamples": samples}}
	}
	return sonic.Marshal(body)
}

func looksLikeGeminiVeoResponse(body []byte) bool {
	trimmed := strings.TrimSpace(string(body))
	if !strings.HasPrefix(trimmed, "{") {
		return false
	}
	var probe struct {
		Name     string                     `json:"name"`
		Response map[string]json.RawMessage `json:"response"`
	}
	if err := sonic.Unmarshal(body, &probe); err != nil {
		return false
	}
	if !strings.Contains(probe.Name, "operations/") {
		return false
	}
	if len(probe.Response) == 0 {
		return true
	}
	_, gemini := probe.Response["generateVideoResponse"]
	_, vertex := probe.Response["videos"]
	return gemini || vertex
}

type veoVideo struct {
	URI                string `json:"uri"`
	GCSURI             string `json:"gcsUri"`
	BytesBase64Encoded string `json:"bytesBase64Encoded"`
	MimeType           string `json:"mimeType"`
}

func decodeGeminiVeoResponse(body []byte) (*canonical.Response, error) {
	var raw struct {
		Name  string `json:"name"`
		Done  bool   `json:"done"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Response struct {
			GenerateVideoResponse struct {
				GeneratedSamples []struct {
					Video veoVideo `json:"video"`
				} `json:"generatedSamples"`
			} `json:"generateVideoResponse"`
			Videos []veoVideo `json:"videos"`
		} `json:"response"`
	}
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode gemini veo response: %w", err)
	}
	resp := &canonical.Response{
		ID:                 raw.Name,
		ProviderResponseID: raw.Name,
		Resource: canonical.CanonicalResource{
			ID:          raw.Name,
			OperationID: "video.generate",
			Status:      veoStatus(raw.Done, raw.Error != nil),
		},
	}
	videos := raw.Response.Videos
	for _, sample := range raw.Response.GenerateVideoResponse.GeneratedSamples {
		videos = append(videos, sample.Video)
	}
	msg := canonical.Message{Role: canonical.RoleAssistant}
	for _, v := range videos {
		msg.Content = append(msg.Content, canonical.ContentBlock{
			Type: canonical.ContentTypeVideo,
			Video: &canonical.VideoContent{
				URL:       firstNonEmpty(v.URI, v.GCSURI),
				Data:      v.BytesBase64Encoded,
				MediaType: firstNonEmpty(v.MimeType, "video/mp4"),
			},
		})
	}
	resp.Choices = []canonical.Choice{{Index: 0, Message: msg}}
	resp.MarkExtracted("response.video.generated_samples", "$.response.generateVideoResponse.generatedSamples")
	resp.MarkExtracted("response.video.videos", "$.response.videos")
	resp.MarkExtracted("resource.id", "$.name")
	resp.MarkExtracted("resource.status", "$.done")
	return resp, nil
}

func veoStatus(done, failed bool) string {
	switch {
	case !done:
		return "running"
	case failed:
		return "failed"
	}
	return "succeeded"
}

func mediaRefFromPredictImage(predict geminiPredictImage, kind canonical.MediaKind) *canonical.MediaRef {
	out := &canonical.MediaRef{
		Kind:     kind,
		MIMEType: predict.MimeType,
	}
	if data := strings.TrimSpace(predict.BytesBase64Encoded); data != "" {

		out.Inline = []byte(data)
	}
	if path := strings.TrimSpace(predict.GCSURI); path != "" {
		out.SourcePath = path
	}
	return out
}

func predictImageFromMediaRef(ref *canonical.MediaRef) (*geminiPredictImage, error) {
	out := &geminiPredictImage{MimeType: ref.MIMEType}
	if len(ref.Inline) > 0 || ref.BodyRef != nil {
		data, err := ref.ReadBytes()
		if err != nil {
			return nil, err
		}
		out.BytesBase64Encoded = string(data)
	}
	if path := strings.TrimSpace(ref.SourcePath); path != "" {
		out.GCSURI = path
	}
	return out, nil
}

// DispatchNonConversationRequest handles dispatch non conversation request.
func DispatchNonConversationRequest(adapter *Adapter, body []byte, headers http.Header) (*canonical.Request, bool, error) {
	path := headers.Get("X-Gateway-Request-Path")
	if looksLikeGeminiVeoPath(path) {
		req, err := decodeGeminiVeoRequest(body, path)
		return req, true, err
	}

	_ = adapter
	return nil, false, nil
}

// DispatchNonConversationResponse handles dispatch non conversation response.
func DispatchNonConversationResponse(body []byte) (*canonical.Response, bool, error) {
	if looksLikeGeminiVeoResponse(body) {
		resp, err := decodeGeminiVeoResponse(body)
		return resp, true, err
	}
	return nil, false, nil
}
