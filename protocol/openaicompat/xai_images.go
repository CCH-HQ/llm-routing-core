// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaicompat

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
)

const maxXAIEditImages = 5
const maxXAIInlineImageBytes = 10 << 20

var knownXAIImageRequestKeys = map[string]bool{
	"model": true, "prompt": true, "n": true, "response_format": true,
	"aspect_ratio": true, "resolution": true, "quality": true, "user": true,
	"image": true, "images": true,
	"deferred": true, "output": true, "storage_options": true,
}

var xaiNumericAspectRatios20 = []string{
	"1:1", "3:4", "4:3", "9:16", "16:9", "2:3", "3:2",
	"9:19.5", "19.5:9", "9:20", "20:9", "1:2", "2:1",
	"21:9", "5:2",
}

var xaiNumericAspectRatiosV1 = []string{
	"1:1", "3:4", "4:3", "9:16", "16:9", "2:3", "3:2",
	"9:19.5", "19.5:9", "9:20", "20:9", "1:2", "2:1",
}

var (
	xaiResolutions = map[string]string{"1k": "1k", "1.5k": "1.5k", "2k": "2k"}
	xaiQualities   = map[string]bool{"low": true, "medium": true, "auto": true}
)

type xaiWireImageRequest struct {
	Model          string          `json:"model,omitempty"`
	Prompt         string          `json:"prompt,omitempty"`
	N              *int            `json:"n,omitempty"`
	ResponseFormat string          `json:"response_format,omitempty"`
	AspectRatio    string          `json:"aspect_ratio,omitempty"`
	Resolution     string          `json:"resolution,omitempty"`
	Quality        string          `json:"quality,omitempty"`
	User           string          `json:"user,omitempty"`
	Image          json.RawMessage `json:"image,omitempty"`
	Images         json.RawMessage `json:"images,omitempty"`
	Deferred       *bool           `json:"deferred,omitempty"`
	Output         json.RawMessage `json:"output,omitempty"`
	StorageOptions json.RawMessage `json:"storage_options,omitempty"`
}

func isXAIImageEndpoint(endpointKey string) (*catgen.Endpoint, bool) {
	ep, ok := catalog.EndpointByID(endpointKey)
	if !ok || ep == nil || ep.Format != "xai" {
		return nil, false
	}
	return ep, true
}

func isXAIGrokImagineV1Only(model string) bool {
	return strings.EqualFold(strings.TrimSpace(model), "grok-imagine-image")
}

func decodeXAIImageRequest(ep *catgen.Endpoint, body []byte, headers http.Header) (*canonical.Request, error) {
	if strings.HasPrefix(strings.ToLower(headers.Get("Content-Type")), "multipart/") {
		return nil, errors.New("xai image decode: multipart/form-data is not supported; send application/json")
	}
	if err := structure.CheckUTF8("request body", body); err != nil {
		return nil, err
	}
	if err := structure.CheckJSON("request body", body); err != nil {
		return nil, err
	}
	var raw xaiWireImageRequest
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("xai image decode: %w", err)
	}
	var probe map[string]json.RawMessage
	if err := sonic.Unmarshal(body, &probe); err != nil {
		return nil, fmt.Errorf("xai image decode: %w", err)
	}
	hasImage := len(raw.Image) > 0 && string(raw.Image) != "null"
	hasImages := len(raw.Images) > 0 && string(raw.Images) != "null"
	if hasImage && hasImages {
		return nil, errors.New("xai image decode: image and images are mutually exclusive")
	}
	var sources []canonical.MediaRef
	for _, field := range []json.RawMessage{raw.Image, raw.Images} {
		refs, err := imageRefsFromJSON(field)
		if err != nil {
			return nil, err
		}
		sources = append(sources, refs...)
	}
	extras := map[string]json.RawMessage{}
	for _, k := range []string{"deferred", "output", "storage_options"} {
		if v, ok := probe[k]; ok && len(v) > 0 && string(v) != "null" {
			extras[k] = append(json.RawMessage(nil), v...)
		}
	}
	var extrasOut map[string]json.RawMessage
	if len(extras) > 0 {
		extrasOut = extras
	}

	operationID := ep.Operation
	req := &canonical.Request{
		Operation:            canonical.OperationGenerate,
		OperationID:          operationID,
		InboundSDKType:       "openai",
		InboundRequestFormat: "OpenAI Compatible",
		InboundEndpointType:  "image",
		InboundOperation:     operationID,
		Transport:            "http",
		ClientFormat:         canonical.FormatOpenAI,
		Model:                raw.Model,
		Image: &canonical.ImageRequest{
			Verb:           imageVerbForOperation(operationID),
			Prompt:         raw.Prompt,
			N:              raw.N,
			AspectRatio:    raw.AspectRatio,
			Resolution:     raw.Resolution,
			Quality:        raw.Quality,
			ResponseFormat: raw.ResponseFormat,
			User:           raw.User,
			SourceImages:   sources,
			Extras:         extrasOut,
		},
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	req.Resource.OperationID = operationID
	req.MarkExtracted("endpoint.operation", "catalog."+operationID)
	req.MarkExtracted("resource.operation_id", "catalog."+operationID)
	jsonfacts.ApplyDuplicateKeyFacts(req, body)

	content := make([]canonical.ContentBlock, 0, 1+len(sources))
	if strings.TrimSpace(raw.Prompt) != "" {
		content = append(content, canonical.ContentBlock{Type: canonical.ContentTypeText, Text: raw.Prompt})
	}
	for _, ref := range sources {
		if len(ref.Inline) == 0 && !canonical.IsRemoteImageURL(ref.SourcePath) {
			continue
		}
		image, err := ref.ImageContent()
		if err != nil {
			return nil, fmt.Errorf("xai image reference: %w", err)
		}
		content = append(content, canonical.ContentBlock{Type: canonical.ContentTypeImage, Image: &image})
	}
	if len(content) > 0 {
		req.Messages = []canonical.Message{{Role: canonical.RoleUser, Content: content}}
	}

	jsonfacts.MarkRequestMappings(req, probe, "$", []jsonfacts.RequestMapping{
		{Key: "model", Mapping: "request.model.name"},
		{Key: "prompt", Mapping: "content.text"},
		{Key: "image", Mapping: "media.file"},
		{Key: "images", Mapping: "media.file"},
	})
	unknown := map[string]json.RawMessage{}
	for key, value := range probe {
		if !knownXAIImageRequestKeys[key] {
			unknown[key] = value
		}
	}
	jsonfacts.AddUnknownFields(req, imageUnknownSpecs(unknown))
	return req, nil
}

func addXAIImageLossy(req *canonical.Request, op, wireName, reason string) {
	req.AddFieldAudit(canonical.FieldAuditEntry{
		Direction:     "request",
		SDKType:       "xai",
		RequestFormat: "xai",
		EndpointType:  "image",
		Operation:     op,
		WireLocation:  "json_body",
		WirePath:      "$.image." + wireName,
		WireName:      wireName,
		Kind:          "lossy",
		Reason:        reason,
	})
}

func encodeXAIImageRequest(ep *catgen.Endpoint, req *canonical.Request) ([]byte, error) {
	image := req.Image
	op := ep.Operation
	switch op {
	case operationImageVariation:
		return nil, &structure.UnsupportedError{Field: "operation", Reason: "xai has no image variation endpoint"}
	case operationImageGenerate:
		if len(image.SourceImages) > 0 || image.Mask != nil {
			return nil, &structure.UnsupportedError{Field: "image", Reason: ep.Key + " takes no reference images; requests with images go to xai.image.edit"}
		}
	case operationImageEdit:
		if len(image.SourceImages) == 0 {
			return nil, &structure.UnsupportedError{Field: "image", Reason: ep.Key + " needs at least one reference image"}
		}
		if len(image.SourceImages) > maxXAIEditImages {
			return nil, &structure.UnsupportedError{Field: "images", Reason: fmt.Sprintf("xai.image.edit accepts at most %d reference images, got %d", maxXAIEditImages, len(image.SourceImages))}
		}
	}

	body := map[string]any{
		"model":  req.Model,
		"prompt": imagePrompt(req),
	}

	effectiveN := 1
	if image.N != nil {
		n := *image.N
		if n < 1 {
			return nil, &structure.UnsupportedError{Field: "n", Reason: fmt.Sprintf("xai image n must be between 1 and 10, got %d", n)}
		}
		if n > 10 {
			addXAIImageLossy(req, op, "n", fmt.Sprintf("xai image n maximum is 10; %d was clamped to 10", n))
			n = 10
		}
		effectiveN = n
		body["n"] = n
	}

	deferred, hasOutput, err := applyXAIImageExtras(body, image.Extras, effectiveN)
	if err != nil {
		return nil, err
	}

	rf := strings.TrimSpace(image.ResponseFormat)
	if deferred || hasOutput {
		if rf != "" && !strings.EqualFold(rf, "url") {
			return nil, &structure.UnsupportedError{Field: "response_format", Reason: "xai deferred or output.upload_urls image requests only support response_format \"url\""}
		}
		if rf != "" {
			body["response_format"] = "url"
		}
	} else {
		switch {
		case strings.EqualFold(rf, "url"):
			body["response_format"] = "url"
		case rf != "":
			body["response_format"] = "b64_json"
		default:
			nativeOrOpenAIImages := req.ClientFormat == "xai" || (req.InboundEndpointType == "image" && req.ClientFormat == canonical.FormatOpenAI)
			if !nativeOrOpenAIImages {
				body["response_format"] = "b64_json"
			}
		}
	}

	singleEdit := op == operationImageEdit && len(image.SourceImages) == 1
	aspect, derivedRes := resolveXAIImageAspectAndResolution(req, op, image, singleEdit)
	if aspect != "" {
		body["aspect_ratio"] = aspect
	}

	resInput := strings.TrimSpace(image.Resolution)
	if resInput == "" {
		resInput = derivedRes
	}
	if resInput != "" {
		if r, ok := xaiResolutions[strings.ToLower(resInput)]; ok {
			if r == "1.5k" && isXAIGrokImagineV1Only(req.Model) {
				addXAIImageLossy(req, op, "resolution", "grok-imagine-image does not support 1.5k resolution")
			} else {
				body["resolution"] = r
			}
		} else {
			addXAIImageLossy(req, op, "resolution", "xai takes 1k, 1.5k or 2k resolution; "+resInput+" was dropped")
		}
	}

	if q := strings.TrimSpace(image.Quality); q != "" {
		ql := strings.ToLower(q)
		if xaiQualities[ql] && !isXAIGrokImagineV1Only(req.Model) {
			body["quality"] = ql
		} else {
			addXAIImageLossy(req, op, "quality", "xai REST images only support low, medium or auto quality on grok-imagine-image-2.0; "+q+" was dropped")
		}
	}

	if strings.TrimSpace(image.User) != "" {
		body["user"] = strings.TrimSpace(image.User)
	}

	if op == operationImageEdit {
		refs := make([]map[string]any, 0, len(image.SourceImages))
		for _, src := range image.SourceImages {
			refObj, err := xaiWireImageRef(src)
			if err != nil {
				return nil, err
			}
			refs = append(refs, refObj)
		}
		if len(refs) == 1 {
			body["image"] = refs[0]
		} else {
			body["images"] = refs
		}
	}

	for _, d := range []struct {
		name string
		set  bool
	}{
		{"mask", image.Mask != nil},
		{"seed", image.Seed != nil},
		{"negative_prompt", strings.TrimSpace(image.NegativePrompt) != ""},
		{"style", strings.TrimSpace(image.Style) != ""},
		{"background", strings.TrimSpace(image.Background) != ""},
		{"output_format", strings.TrimSpace(image.OutputFormat) != ""},
		{"output_compression", image.OutputCompression != nil},
		{"moderation", strings.TrimSpace(image.Moderation) != ""},
		{"input_fidelity", strings.TrimSpace(image.InputFidelity) != ""},
		{"partial_images", image.PartialImages != nil},
		{"stream", req.Stream},
		{"person_generation", strings.TrimSpace(image.PersonGeneration) != ""},
		{"watermark", image.Watermark != nil},
		{"user", req.ClientFormat == canonical.FormatOpenAI && len(image.Extras["safety_identifier"]) > 0 && len(image.Extras["user"]) > 0},
		{"prompt_extend", image.PromptExtend != nil},
		{"mask_mode", strings.TrimSpace(image.MaskMode) != ""},
		{"edit_mode", strings.TrimSpace(image.EditMode) != ""},
		{"task", strings.TrimSpace(image.Task) != ""},
		{"complexity", strings.TrimSpace(image.Complexity) != ""},
		{"frame_count", image.FrameCount != nil},
		{"frame_duration_ms", image.FrameDurationMs != nil},
		{"svg_model", strings.TrimSpace(image.SVGModel) != ""},
		{"layer_decomposition", image.LayerDecomposition != nil},
		{"layer_max_images", image.LayerMaxImages != nil},
		{"layer_text_recognition", image.LayerTextRecognition != nil},
	} {
		if d.set {
			addXAIImageLossy(req, op, d.name, "xai images api does not support "+d.name)
		}
	}

	return jsonfacts.Encode.Marshal(body)
}

// XAIImageSentFields 按出站编码把 req 写成 endpointKey(xAI 图像端点)的请求，返回写进请求的 resolution 与
// quality(没有写入的字段不在结果里)。xAI 按请求的这两个字段计价(resolution 省略时 1k),计费价格档据此
// 判定从其他格式转换来的请求;req 不被修改(不记录字段审计)。不是 xAI 图像端点或编码失败时返回 false。
func XAIImageSentFields(endpointKey string, req *canonical.Request) (map[string]string, bool) {
	ep, ok := isXAIImageEndpoint(endpointKey)
	if !ok || req == nil || req.Image == nil {
		return nil, false
	}
	probe := *req
	probe.FieldAudit = nil
	body, err := encodeXAIImageRequest(ep, &probe)
	if err != nil {
		return nil, false
	}
	var sent struct {
		Resolution *string `json:"resolution"`
		Quality    *string `json:"quality"`
	}
	if err := sonic.Unmarshal(body, &sent); err != nil {
		return nil, false
	}
	out := map[string]string{}
	if sent.Resolution != nil {
		out["resolution"] = *sent.Resolution
	}
	if sent.Quality != nil {
		out["quality"] = *sent.Quality
	}
	return out, true
}

func resolveXAIImageAspectAndResolution(req *canonical.Request, op string, image *canonical.ImageRequest, singleEdit bool) (string, string) {
	ar := strings.TrimSpace(image.AspectRatio)
	sz := strings.TrimSpace(image.Size)
	if singleEdit {
		if ar != "" {
			addXAIImageLossy(req, op, "aspect_ratio", "xai single-image edit auto-detects aspect ratio and forbids setting aspect_ratio")
		}
		if sz != "" {
			addXAIImageLossy(req, op, "size", "xai has no size parameter and single-image edit auto-detects aspect ratio")
		}
		return "", ""
	}
	numericAllowed := xaiNumericAspectRatios20
	if isXAIGrokImagineV1Only(req.Model) {
		numericAllowed = xaiNumericAspectRatiosV1
	}
	var outAspect, derivedRes string
	if ar != "" {
		if ar == "auto" {
			outAspect = "auto"
		} else if slices.Contains(numericAllowed, ar) {
			outAspect = ar
		} else if w, h, ok := canonical.ParseAspectRatio(ar); ok {
			outAspect = canonical.NearestAspectRatio(w, h, numericAllowed)
			addXAIImageLossy(req, op, "aspect_ratio", fmt.Sprintf("xai aspect_ratio %s was mapped to %s", ar, outAspect))
		} else {
			addXAIImageLossy(req, op, "aspect_ratio", "xai unsupported aspect_ratio "+ar+" was dropped")
		}
	}
	if sz != "" {
		addXAIImageLossy(req, op, "size", "xai does not support pixel size; mapped to aspect_ratio/resolution where possible")
		if w, h, ok := canonical.ParseImageSize(sz); ok {
			if outAspect == "" {
				outAspect = canonical.NearestAspectRatio(w, h, numericAllowed)
			}
			if strings.TrimSpace(image.Resolution) == "" && max(w, h) >= 1536 {
				derivedRes = "2k"
			}
		}
	}
	return outAspect, derivedRes
}

func applyXAIImageExtras(body map[string]any, extras map[string]json.RawMessage, effectiveN int) (deferred bool, hasOutput bool, err error) {
	if len(extras) == 0 {
		return false, false, nil
	}
	if raw, ok := extras["deferred"]; ok && len(raw) > 0 && string(raw) != "null" {
		var d bool
		if err := sonic.Unmarshal(raw, &d); err != nil {
			return false, false, &structure.UnsupportedError{Field: "deferred", Reason: "xai deferred must be a boolean"}
		}
		deferred = d
		body["deferred"] = d
	}
	if raw, ok := extras["output"]; ok && len(raw) > 0 && string(raw) != "null" {
		var outSpec struct {
			UploadURLs []string `json:"upload_urls"`
		}
		if err := sonic.Unmarshal(raw, &outSpec); err != nil {
			return false, false, &structure.UnsupportedError{Field: "output", Reason: "xai output must be an object with upload_urls"}
		}
		if len(outSpec.UploadURLs) != effectiveN {
			return false, false, &structure.UnsupportedError{Field: "output.upload_urls", Reason: fmt.Sprintf("xai output.upload_urls length (%d) must equal n (%d)", len(outSpec.UploadURLs), effectiveN)}
		}
		hasOutput = true
		body["output"] = json.RawMessage(raw)
	}
	if raw, ok := extras["storage_options"]; ok && len(raw) > 0 && string(raw) != "null" {
		if err := validateXAIStorageOptions(raw); err != nil {
			return false, false, err
		}
		body["storage_options"] = json.RawMessage(raw)
	}
	return deferred, hasOutput, nil
}

func validateXAIStorageOptions(raw json.RawMessage) error {
	var opt struct {
		Filename     string          `json:"filename"`
		ExpiresAfter *int64          `json:"expires_after"`
		PublicURL    json.RawMessage `json:"public_url"`
	}
	if err := sonic.Unmarshal(raw, &opt); err != nil {
		return &structure.UnsupportedError{Field: "storage_options", Reason: "xai storage_options must be an object"}
	}
	if strings.TrimSpace(opt.Filename) == "" {
		return &structure.UnsupportedError{Field: "storage_options.filename", Reason: "xai storage_options.filename is required"}
	}
	const minExpiry, maxExpiry = int64(3600), int64(2592000)
	if opt.ExpiresAfter != nil && (*opt.ExpiresAfter < minExpiry || *opt.ExpiresAfter > maxExpiry) {
		return &structure.UnsupportedError{Field: "storage_options.expires_after", Reason: "xai storage_options.expires_after must be between 3600 and 2592000 seconds"}
	}
	pubRaw := strings.TrimSpace(string(opt.PublicURL))
	if pubRaw != "" && pubRaw != "null" {
		if pubRaw[0] == '{' {
			var pub struct {
				ExpiresAfter *int64 `json:"expires_after"`
			}
			if err := sonic.Unmarshal(opt.PublicURL, &pub); err != nil {
				return &structure.UnsupportedError{Field: "storage_options.public_url", Reason: "xai storage_options.public_url must be a boolean or object"}
			}
			if pub.ExpiresAfter != nil {
				if *pub.ExpiresAfter < minExpiry || *pub.ExpiresAfter > maxExpiry {
					return &structure.UnsupportedError{Field: "storage_options.public_url.expires_after", Reason: "xai storage_options.public_url.expires_after must be between 3600 and 2592000 seconds"}
				}
				if opt.ExpiresAfter != nil && *pub.ExpiresAfter > *opt.ExpiresAfter {
					return &structure.UnsupportedError{Field: "storage_options.public_url.expires_after", Reason: "xai storage_options.public_url.expires_after must not exceed storage_options.expires_after"}
				}
			}
		} else {
			var b bool
			if err := sonic.Unmarshal(opt.PublicURL, &b); err != nil {
				return &structure.UnsupportedError{Field: "storage_options.public_url", Reason: "xai storage_options.public_url must be a boolean or object"}
			}
		}
	}
	return nil
}

func isXAIHTTPImageURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

func xaiWireImageRef(ref canonical.MediaRef) (map[string]any, error) {
	if len(ref.Inline) == 0 && (ref.BodyRef == nil || ref.BodyRef.SpoolPath == "") {
		src := strings.TrimSpace(ref.SourcePath)
		if isXAIHTTPImageURL(src) {
			return map[string]any{"url": src, "type": "image_url"}, nil
		}
		if src == "" || strings.Contains(src, "://") || strings.HasPrefix(src, "data:") {
			return nil, &structure.UnsupportedError{Field: "image", Reason: "xai image reference requires an http(s) URL, data URL, or file_id"}
		}
		return map[string]any{"file_id": src}, nil
	}
	data, err := ref.ReadBytes()
	if err != nil {
		return nil, fmt.Errorf("xai image reference: %w", err)
	}
	if len(data) > maxXAIInlineImageBytes {
		return nil, &structure.UnsupportedError{Field: "image", Reason: fmt.Sprintf("xai inline reference image exceeds 10 MiB (%d bytes)", len(data))}
	}
	mt := strings.ToLower(strings.TrimSpace(ref.MIMEType))
	if mt == "" {
		mt = strings.ToLower(http.DetectContentType(data))
	}
	if semi := strings.IndexByte(mt, ';'); semi >= 0 {
		mt = strings.TrimSpace(mt[:semi])
	}
	switch mt {
	case "image/png", "image/jpeg", "image/webp":
	default:
		return nil, &structure.UnsupportedError{Field: "image", Reason: "xai inline reference images must be image/jpeg, image/png, or image/webp, got " + mt}
	}
	return map[string]any{
		"url":  "data:" + mt + ";base64," + base64.StdEncoding.EncodeToString(data),
		"type": "image_url",
	}, nil
}

type xaiWireImagesResponse struct {
	RequestID string                `json:"request_id,omitempty"`
	Status    string                `json:"status,omitempty"`
	Error     *xaiDeferredTaskError `json:"error,omitempty"`
	Data      []xaiWireImagePayload `json:"data,omitempty"`
	Usage     *oaiImageUsage        `json:"usage,omitempty"`
}

type xaiDeferredTaskError struct {
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

type xaiWireImagePayload struct {
	B64JSON           string          `json:"b64_json,omitempty"`
	URL               string          `json:"url,omitempty"`
	MIMEType          string          `json:"mime_type,omitempty"`
	RevisedPrompt     string          `json:"revised_prompt,omitempty"`
	RespectModeration *bool           `json:"respect_moderation,omitempty"`
	FileOutput        json.RawMessage `json:"file_output,omitempty"`
	StorageError      json.RawMessage `json:"storage_error,omitempty"`
}

func decodeXAIImagesResponse(operationID string, body []byte) (*canonical.Response, error) {
	if err := structure.CheckUTF8("response body", body); err != nil {
		return nil, err
	}
	var raw xaiWireImagesResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("xai image decode response: %w", err)
	}
	if strings.EqualFold(raw.Status, "failed") || (raw.Error != nil && (raw.Error.Code != "" || raw.Error.Message != "")) {
		code, msg := "", "xai deferred image generation failed"
		if raw.Error != nil {
			code = strings.TrimSpace(raw.Error.Code)
			if strings.TrimSpace(raw.Error.Message) != "" {
				msg = strings.TrimSpace(raw.Error.Message)
			}
		}
		if code != "" {
			return nil, fmt.Errorf("xai image error (%s): %s", code, msg)
		}
		return nil, errors.New(msg)
	}
	resp := &canonical.Response{
		ID:       raw.RequestID,
		Resource: canonical.CanonicalResource{ID: raw.RequestID, OperationID: operationID},
	}
	if strings.TrimSpace(raw.Status) != "" {
		resp.Resource.Status = strings.TrimSpace(raw.Status)
	}
	message := canonical.Message{Role: canonical.RoleAssistant}
	for _, item := range raw.Data {
		if item.RespectModeration != nil && !*item.RespectModeration {
			return nil, errors.New("image generation was blocked due to a content policy violation")
		}
		hasFileOutput := len(item.FileOutput) > 0 && string(item.FileOutput) != "null"
		hasStorageError := len(item.StorageError) > 0 && string(item.StorageError) != "null"
		image := canonical.ImageContent{
			RevisedPrompt: item.RevisedPrompt,
		}
		switch {
		case strings.TrimSpace(item.B64JSON) != "":
			clean := canonical.StripDataURL(item.B64JSON)
			image.Data = clean
			if strings.TrimSpace(item.MIMEType) != "" {
				image.MediaType = strings.TrimSpace(item.MIMEType)
			} else {
				image.MediaType = canonical.ImageMediaType("", clean)
			}
			if w, h, ok := canonical.DecodeImageDimensions(clean); ok {
				image.Width, image.Height = int(w), int(h)
			}
		case strings.TrimSpace(item.URL) != "":
			image.URL = strings.TrimSpace(item.URL)
			if strings.TrimSpace(item.MIMEType) != "" {
				image.MediaType = strings.TrimSpace(item.MIMEType)
			} else {
				image.MediaType = "image/jpeg"
			}
		case hasFileOutput || hasStorageError:
			if strings.TrimSpace(item.MIMEType) != "" {
				image.MediaType = strings.TrimSpace(item.MIMEType)
			}
		default:
			continue
		}
		block := canonical.ContentBlock{Type: canonical.ContentTypeImage, Image: &image}
		if hasFileOutput || hasStorageError {
			block.ProviderScopedFields = map[string]any{}
			if hasFileOutput {
				block.ProviderScopedFields["provider.xai.image.file_output"] = append(json.RawMessage(nil), item.FileOutput...)
			}
			if hasStorageError {
				block.ProviderScopedFields["provider.xai.image.storage_error"] = append(json.RawMessage(nil), item.StorageError...)
			}
		}
		message.Content = append(message.Content, block)
	}
	resp.Choices = []canonical.Choice{{Index: 0, Message: message}}
	resp.Usage = canonicalImageUsage(raw.Usage, imageBlocksOf(message), "", "")
	if raw.Usage != nil && raw.Usage.CostInUSDTicks != nil {
		resp.UnbilledUsage = map[string]int64{"cost_in_usd_ticks": *raw.Usage.CostInUSDTicks}
	}
	if len(raw.Data) > 0 {
		resp.MarkExtracted("media.file", "$.data")
	}
	if raw.Usage != nil {
		resp.MarkExtracted("usage.input_tokens", "$.usage.input_tokens")
		resp.MarkExtracted("usage.output_tokens", "$.usage.output_tokens")
		resp.MarkExtracted("usage.total_tokens", "$.usage.total_tokens")
	}
	return resp, nil
}

func rawProviderScopedJSON(v any) json.RawMessage {
	switch x := v.(type) {
	case nil:
		return nil
	case json.RawMessage:
		if len(x) == 0 || string(x) == "null" {
			return nil
		}
		return x
	case []byte:
		if len(x) == 0 || string(x) == "null" {
			return nil
		}
		return json.RawMessage(x)
	default:
		b, err := sonic.Marshal(x)
		if err != nil || len(b) == 0 || string(b) == "null" {
			return nil
		}
		return json.RawMessage(b)
	}
}

func encodeXAIImagesResponse(resp *canonical.Response) ([]byte, error) {
	out := xaiWireImagesResponse{
		RequestID: resp.Resource.ID,
		Status:    resp.Resource.Status,
	}
	if out.RequestID == "" {
		out.RequestID = resp.ID
	}
	for _, choice := range resp.Choices {
		for _, block := range choice.Message.Content {
			if block.Type != canonical.ContentTypeImage || block.Image == nil {
				continue
			}
			image := block.Image
			item := xaiWireImagePayload{
				MIMEType:      image.MediaType,
				RevisedPrompt: image.RevisedPrompt,
			}
			if strings.TrimSpace(image.Data) != "" {
				item.B64JSON = canonical.StripDataURL(image.Data)
			} else if strings.TrimSpace(image.URL) != "" {
				item.URL = strings.TrimSpace(image.URL)
			}
			if len(block.ProviderScopedFields) > 0 {
				item.FileOutput = rawProviderScopedJSON(block.ProviderScopedFields["provider.xai.image.file_output"])
				item.StorageError = rawProviderScopedJSON(block.ProviderScopedFields["provider.xai.image.storage_error"])
			}
			out.Data = append(out.Data, item)
		}
	}
	if out.Data == nil && out.RequestID == "" {
		out.Data = []xaiWireImagePayload{}
	}
	var usage *oaiImageUsage
	if resp.Usage.InputTokens > 0 || resp.Usage.OutputTokens > 0 || resp.Usage.TotalTokens > 0 {
		usage = encodeOpenAIImageUsage(resp.Usage)
	}
	if cost, ok := resp.UnbilledUsage["cost_in_usd_ticks"]; ok {
		if usage == nil {
			usage = &oaiImageUsage{}
		}
		c := cost
		usage.CostInUSDTicks = &c
	}
	out.Usage = usage
	return sonic.Marshal(out)
}
