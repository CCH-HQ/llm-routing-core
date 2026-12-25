// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/bytedance/sonic"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/catalog/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const maxXAIEditSources = 5

type xaiImageRequest struct {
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
	SyncMode       *bool           `json:"sync_mode,omitempty"`
}

var knownXAIImageRequestKeys = map[string]bool{
	"model": true, "prompt": true, "n": true, "response_format": true, "aspect_ratio": true,
	"resolution": true, "quality": true, "user": true, "image": true, "images": true,
	"deferred": true, "output": true, "storage_options": true, "sync_mode": true,
}

var xaiImageMappings = []struct{ key, mapping string }{
	{"model", "request.model.name"},
	{"prompt", "content.text"},
	{"image", "media.file"},
	{"images", "media.file"},
}

var (
	xaiNumericAspectRatios20 = []string{
		"1:1", "3:4", "4:3", "9:16", "16:9", "2:3", "3:2",
		"9:19.5", "19.5:9", "9:20", "20:9", "1:2", "2:1",
		"21:9", "5:2",
	}
	xaiNumericAspectRatiosV1 = []string{
		"1:1", "3:4", "4:3", "9:16", "16:9", "2:3", "3:2",
		"9:19.5", "19.5:9", "9:20", "20:9", "1:2", "2:1",
	}
	xaiResolutions = map[string]string{"1k": "1k", "1.5k": "1.5k", "2k": "2k"}
	xaiQualities   = map[string]bool{"low": true, "medium": true, "auto": true}
)

type xaiCodec struct{}

func (xaiCodec) decodeRequest(ep *catgen.Endpoint, body []byte, headers http.Header, req *Request) error {
	if strings.HasPrefix(strings.ToLower(headers.Get("Content-Type")), "multipart/") {
		return unprocessable("xai image endpoints require application/json, not multipart/form-data")
	}
	var raw xaiImageRequest
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return fmt.Errorf("xai image decode: %w", err)
	}
	var probe map[string]json.RawMessage
	if err := sonic.Unmarshal(body, &probe); err != nil {
		return fmt.Errorf("xai image decode: %w", err)
	}
	hasImage := len(raw.Image) > 0 && string(raw.Image) != "null"
	hasImages := len(raw.Images) > 0 && string(raw.Images) != "null"
	if hasImage && hasImages {
		return unprocessable("xai image request cannot specify both image and images")
	}
	audit := &req.Audit
	audit.Extracts = append(audit.Extracts, Extract{"endpoint.operation", "catalog." + ep.Operation}, Extract{"resource.operation_id", "catalog." + ep.Operation})
	audit.DuplicateKeys = jsonfacts.HasDuplicateObjectKeys(body)
	image := req.Image
	image.Prompt = raw.Prompt
	image.N = raw.N
	image.ResponseFormat = raw.ResponseFormat
	image.AspectRatio = raw.AspectRatio
	image.Resolution = raw.Resolution
	image.Quality = raw.Quality
	image.User = raw.User
	for _, k := range []string{"deferred", "output", "storage_options", "sync_mode"} {
		if v, ok := probe[k]; ok && len(v) > 0 && string(v) != "null" {
			if image.Extras == nil {
				image.Extras = map[string]json.RawMessage{}
			}
			image.Extras[k] = append(json.RawMessage(nil), v...)
		}
	}
	for _, field := range []json.RawMessage{raw.Image, raw.Images} {
		refs, err := imageRefsFromJSON(field)
		if err != nil {
			return err
		}
		image.Sources = append(image.Sources, refs...)
	}
	for _, m := range xaiImageMappings {
		if v, ok := probe[m.key]; ok {
			audit.markPresent(m.mapping, "$."+m.key, structure.PresenceKind(v))
		}
	}
	for key, value := range probe {
		if knownXAIImageRequestKeys[key] {
			continue
		}
		normalized, err := normalizeRaw(value)
		if err != nil {
			return fmt.Errorf("xai image decode: %w", err)
		}
		audit.UnknownFields = append(audit.UnknownFields, UnknownField{WirePath: strings.TrimSpace("$." + key), WireName: strings.TrimSpace(key), Value: normalized})
	}
	return nil
}

type xaiAuditor interface {
	Auditor
	Unsupported(feature, details string)
}

func (xaiCodec) encodeRequest(ep *catgen.Endpoint, req *Request, audit Auditor, wire *structure.Wire) error {
	image := req.Image
	if ep.Operation == OperationGenerate && (len(image.Sources) > 0 || image.Mask != nil) {
		return unprocessable(ep.Key + " takes no reference images; requests with images go to xai.image.edit")
	}
	if ep.Operation == OperationEdit && len(image.Sources) == 0 {
		return unprocessable(ep.Key + " needs at least one reference image")
	}
	if ep.Operation == OperationEdit && len(image.Sources) > maxXAIEditSources {
		return unprocessable(fmt.Sprintf("%s accepts at most %d reference images, got %d", ep.Key, maxXAIEditSources, len(image.Sources)))
	}
	unsupported := func(feature, details string) {
		if a, ok := audit.(xaiAuditor); ok {
			a.Unsupported(feature, details)
			return
		}
		audit.AuditLossy("$.image."+feature, details)
	}
	if image.Seed != nil {
		unsupported("seed", "")
	}
	if image.Mask != nil {
		unsupported("mask", "")
	}

	effectiveN := image.OutputCount()
	if image.N != nil && *image.N < 1 {
		return unprocessable(fmt.Sprintf("xai image n must be between 1 and 10, got %d", *image.N))
	}
	if effectiveN > 10 {
		audit.AuditLossy("$.image.n", fmt.Sprintf("xai image n maximum is 10; %d was clamped to 10", effectiveN))
		effectiveN = 10
	}

	body := map[string]any{"model": req.Model, "prompt": image.Prompt, "n": effectiveN}
	deferred, hasOutput, err := applyXAIExtrasCodec(body, image.Extras, effectiveN)
	if err != nil {
		return err
	}

	rf := strings.TrimSpace(image.ResponseFormat)
	if deferred || hasOutput {
		if rf != "" && !strings.EqualFold(rf, "url") {
			return unprocessable("xai deferred or output.upload_urls image requests only support response_format \"url\"")
		}
		if rf != "" {
			body["response_format"] = "url"
		}
	} else {
		switch {
		case strings.EqualFold(rf, "url"):
			body["response_format"] = "url"
		default:
			body["response_format"] = "b64_json"
		}
	}

	v1Only := strings.EqualFold(strings.TrimSpace(req.Model), "grok-imagine-image")
	numericAllowed := xaiNumericAspectRatios20
	if v1Only {
		numericAllowed = xaiNumericAspectRatiosV1
	}
	singleEdit := ep.Operation == OperationEdit && len(image.Sources) == 1
	var outAspect, derivedRes string
	ar := strings.TrimSpace(image.AspectRatio)
	sz := strings.TrimSpace(image.Size)
	if singleEdit {
		if ar != "" {
			audit.AuditLossy("$.image.aspect_ratio", "xai single-image edit auto-detects aspect ratio and forbids setting aspect_ratio")
		}
		if sz != "" {
			unsupported("size", "This model does not support the `size` option. Use `aspectRatio` instead.")
		}
	} else {
		if ar != "" {
			if ar == "auto" {
				outAspect = "auto"
			} else if slices.Contains(numericAllowed, ar) {
				outAspect = ar
			} else if w, h, ok := ParseAspectRatio(ar); ok {
				outAspect = NearestAspectRatio(w, h, numericAllowed)
				audit.AuditLossy("$.image.aspect_ratio", fmt.Sprintf("xai aspect_ratio %s was mapped to %s", ar, outAspect))
			} else {
				audit.AuditLossy("$.image.aspect_ratio", "xai unsupported aspect_ratio "+ar+" was dropped")
			}
		}
		if sz != "" {
			unsupported("size", "This model does not support the `size` option. Use `aspectRatio` instead.")
			if _, isAISDK := audit.(xaiAuditor); !isAISDK {
				if w, h, ok := ParseSize(sz); ok {
					if outAspect == "" {
						outAspect = NearestAspectRatio(w, h, numericAllowed)
					}
					if strings.TrimSpace(image.Resolution) == "" && max(w, h) >= 1536 {
						derivedRes = "2k"
					}
				}
			}
		}
	}
	if outAspect != "" {
		body["aspect_ratio"] = outAspect
	}

	resInput := strings.TrimSpace(image.Resolution)
	if resInput == "" {
		resInput = derivedRes
	}
	if resInput != "" {
		if r, ok := xaiResolutions[strings.ToLower(resInput)]; ok {
			if r == "1.5k" && v1Only {
				audit.AuditLossy("$.image.resolution", "grok-imagine-image does not support 1.5k resolution")
			} else {
				body["resolution"] = r
			}
		} else {
			audit.AuditLossy("$.image.resolution", "xai takes the 1k, 1.5k or 2k resolution; "+resInput+" was dropped")
		}
	}

	if q := strings.TrimSpace(image.Quality); q != "" {
		ql := strings.ToLower(q)
		if xaiQualities[ql] && !v1Only {
			body["quality"] = ql
		} else {
			audit.AuditLossy("$.image.quality", "xai REST takes low, medium or auto quality on grok-imagine-image-2.0; "+q+" was dropped")
		}
	}
	if image.User != "" {
		body["user"] = image.User
		if req.ClientFormat == ClientOpenAI && len(image.Extras["safety_identifier"]) > 0 && len(image.Extras["user"]) > 0 {
			audit.AuditLossy("$.image.user", "xai images api accepts only one user identifier; safety_identifier took precedence over user")
		}
	}
	urls := make([]map[string]any, 0, len(image.Sources))
	for _, ref := range image.Sources {
		refObj, err := xaiCodecImageRef(ref)
		if err != nil {
			return err
		}
		urls = append(urls, refObj)
	}
	switch len(urls) {
	case 0:
	case 1:
		body["image"] = urls[0]
	default:
		body["images"] = urls
	}
	for _, d := range []struct {
		name string
		set  bool
	}{
		{"negative_prompt", image.NegativePrompt != ""},
		{"style", image.Style != ""},
		{"background", image.Background != ""},
		{"output_format", image.OutputFormat != ""},
		{"moderation", image.Moderation != ""},
		{"input_fidelity", image.InputFidelity != ""},
		{"partial_images", image.PartialImages != nil},
		{"output_compression", image.OutputCompression != nil},
		{"person_generation", image.PersonGeneration != ""},
		{"watermark", image.Watermark != nil},
		{"prompt_extend", image.PromptExtend != nil},
		{"task", image.Task != ""},
		{"complexity", image.Complexity != ""},
		{"frame_count", image.FrameCount != nil},
		{"frame_duration_ms", image.FrameDurationMs != nil},
		{"svg_model", image.SVGModel != ""},
		{"layer_decomposition", image.LayerDecomposition != nil},
		{"layer_max_images", image.LayerMaxImages != nil},
		{"layer_text_recognition", image.LayerTextRecognition != nil},
		{"stream", req.Stream},
	} {
		if d.set {
			audit.AuditLossy("$.image."+d.name, "xai has no "+d.name+" parameter")
		}
	}
	data, err := requestJSON.Marshal(body)
	if err != nil {
		return err
	}
	wire.Body = data
	wire.Header.Set("Content-Type", "application/json")
	return nil
}

func applyXAIExtrasCodec(body map[string]any, extras map[string]json.RawMessage, effectiveN int) (deferred bool, hasOutput bool, err error) {
	if len(extras) == 0 {
		return false, false, nil
	}
	if raw, ok := extras["sync_mode"]; ok && len(raw) > 0 && string(raw) != "null" {
		body["sync_mode"] = json.RawMessage(raw)
	}
	if raw, ok := extras["deferred"]; ok && len(raw) > 0 && string(raw) != "null" {
		var d bool
		if err := sonic.Unmarshal(raw, &d); err != nil {
			return false, false, unprocessable("xai deferred must be a boolean")
		}
		deferred = d
		body["deferred"] = d
	}
	if raw, ok := extras["output"]; ok && len(raw) > 0 && string(raw) != "null" {
		var outSpec struct {
			UploadURLs []string `json:"upload_urls"`
		}
		if err := sonic.Unmarshal(raw, &outSpec); err != nil || len(outSpec.UploadURLs) != effectiveN {
			return false, false, unprocessable(fmt.Sprintf("xai output.upload_urls length must equal n (%d)", effectiveN))
		}
		hasOutput = true
		body["output"] = json.RawMessage(raw)
	}
	if raw, ok := extras["storage_options"]; ok && len(raw) > 0 && string(raw) != "null" {
		var opt struct {
			Filename     string          `json:"filename"`
			ExpiresAfter *int64          `json:"expires_after"`
			PublicURL    json.RawMessage `json:"public_url"`
		}
		if err := sonic.Unmarshal(raw, &opt); err != nil || strings.TrimSpace(opt.Filename) == "" {
			return false, false, unprocessable("xai storage_options requires a non-empty filename")
		}
		const minExpiry, maxExpiry = int64(3600), int64(2592000)
		if opt.ExpiresAfter != nil && (*opt.ExpiresAfter < minExpiry || *opt.ExpiresAfter > maxExpiry) {
			return false, false, unprocessable("xai storage_options.expires_after must be in 3600..2592000")
		}
		pubRaw := strings.TrimSpace(string(opt.PublicURL))
		if pubRaw != "" && pubRaw != "null" {
			if pubRaw[0] == '{' {
				var pub struct {
					ExpiresAfter *int64 `json:"expires_after"`
				}
				if err := sonic.Unmarshal(opt.PublicURL, &pub); err != nil {
					return false, false, unprocessable("xai storage_options.public_url must be boolean or object")
				}
				if pub.ExpiresAfter != nil && (*pub.ExpiresAfter < minExpiry || *pub.ExpiresAfter > maxExpiry || (opt.ExpiresAfter != nil && *pub.ExpiresAfter > *opt.ExpiresAfter)) {
					return false, false, unprocessable("xai storage_options.public_url.expires_after out of bounds")
				}
			} else {
				var b bool
				if err := sonic.Unmarshal(opt.PublicURL, &b); err != nil {
					return false, false, unprocessable("xai storage_options.public_url must be boolean or object")
				}
			}
		}
		body["storage_options"] = json.RawMessage(raw)
	}
	return deferred, hasOutput, nil
}

func xaiCodecImageRef(ref Ref) (map[string]any, error) {
	if len(ref.Data) == 0 {
		src := strings.TrimSpace(ref.Source)
		if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
			return map[string]any{"url": src, "type": "image_url"}, nil
		}
		if src == "" || strings.Contains(src, "://") || strings.HasPrefix(src, "data:") {
			return nil, unprocessable("xai image reference requires an http(s) URL, data URL, or file_id")
		}
		return map[string]any{"file_id": src}, nil
	}
	v, err := wireImageValue(ref)
	if err != nil {
		return nil, err
	}
	return map[string]any{"url": v, "type": "image_url"}, nil
}

type xaiImagesResponse struct {
	RequestID string            `json:"request_id,omitempty"`
	Status    string            `json:"status,omitempty"`
	Error     *xaiDeferredError `json:"error,omitempty"`
	Data      []xaiImagePayload `json:"data,omitempty"`
	Usage     *oaiImageUsage    `json:"usage,omitempty"`
}

type xaiDeferredError struct {
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

type xaiImagePayload struct {
	B64JSON           string          `json:"b64_json,omitempty"`
	URL               string          `json:"url,omitempty"`
	MIMEType          string          `json:"mime_type,omitempty"`
	RevisedPrompt     string          `json:"revised_prompt,omitempty"`
	RespectModeration *bool           `json:"respect_moderation,omitempty"`
	FileOutput        json.RawMessage `json:"file_output,omitempty"`
	StorageError      json.RawMessage `json:"storage_error,omitempty"`
}

func (xaiCodec) decodeResponse(ep *catgen.Endpoint, body []byte, _ http.Header) (*Response, error) {
	var raw xaiImagesResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("xai image decode response: %w", err)
	}
	if strings.EqualFold(raw.Status, "failed") || (raw.Error != nil && (raw.Error.Code != "" || raw.Error.Message != "")) {
		reason := "xai deferred image generation failed"
		if raw.Error != nil && strings.TrimSpace(raw.Error.Message) != "" {
			reason = strings.TrimSpace(raw.Error.Message)
		}
		return nil, &UpstreamError{Reason: reason}
	}
	var images []Image
	for _, item := range raw.Data {
		if item.RespectModeration != nil && !*item.RespectModeration {
			return nil, &UpstreamError{Reason: "image generation was blocked due to a content policy violation"}
		}
		hasFileOutput := len(item.FileOutput) > 0 && string(item.FileOutput) != "null"
		hasStorageError := len(item.StorageError) > 0 && string(item.StorageError) != "null"
		var image Image
		switch {
		case item.B64JSON != "":
			clean := StripDataURL(item.B64JSON)
			image = base64Image(clean, "")
			if strings.TrimSpace(item.MIMEType) != "" {
				image.MediaType = strings.TrimSpace(item.MIMEType)
			}
		case item.URL != "":
			mt := strings.TrimSpace(item.MIMEType)
			if mt == "" {
				mt = "image/jpeg"
			}
			image = urlImage(item.URL, "", 0, 0)
			image.MediaType = mt
		case hasFileOutput || hasStorageError:
			image.MediaType = strings.TrimSpace(item.MIMEType)
		default:
			continue
		}
		image.RevisedPrompt = item.RevisedPrompt
		if hasFileOutput {
			image.FileOutput = append(json.RawMessage(nil), item.FileOutput...)
		}
		if hasStorageError {
			image.StorageError = append(json.RawMessage(nil), item.StorageError...)
		}
		images = append(images, image)
	}
	resp := imageResponse(ep.Operation, raw.RequestID, 0, images)
	resp.Resource.ID = raw.RequestID
	resp.Resource.Status = raw.Status
	resp.Usage = openAIImageUsage(raw.Usage, images, "", "")
	if raw.Usage != nil && raw.Usage.CostInUSDTicks != nil {
		resp.Unbilled = map[string]int64{"cost_in_usd_ticks": *raw.Usage.CostInUSDTicks}
	}
	metadata, err := openAIProviderMetadata(FormatXAI, body)
	if err != nil {
		return nil, err
	}
	resp.ProviderMetadata = metadata
	return resp, nil
}

func (xaiCodec) encodeResponse(_ *catgen.Endpoint, resp *Response) ([]byte, string, error) {
	out := xaiImagesResponse{
		RequestID: resp.Resource.ID,
		Status:    resp.Resource.Status,
	}
	if out.RequestID == "" {
		out.RequestID = resp.ID
	}
	for _, image := range resp.Images() {
		item := xaiImagePayload{
			MIMEType:      image.MediaType,
			RevisedPrompt: image.RevisedPrompt,
			FileOutput:    image.FileOutput,
			StorageError:  image.StorageError,
		}
		if image.Data != "" {
			item.B64JSON = StripDataURL(image.Data)
		} else if image.URL != "" {
			item.URL = image.URL
		}
		out.Data = append(out.Data, item)
	}
	if out.Data == nil && out.RequestID == "" {
		out.Data = []xaiImagePayload{}
	}
	var usage *oaiImageUsage
	if resp.Usage.InputTokens > 0 || resp.Usage.OutputTokens > 0 || resp.Usage.TotalTokens > 0 {
		usage = encodeOpenAIImageUsage(resp.Usage)
	}
	if cost, ok := resp.Unbilled["cost_in_usd_ticks"]; ok {
		if usage == nil {
			usage = &oaiImageUsage{}
		}
		c := cost
		usage.CostInUSDTicks = &c
	}
	out.Usage = usage
	data, err := sonic.Marshal(out)
	return data, "", err
}
