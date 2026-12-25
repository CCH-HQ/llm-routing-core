package gemini

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
)

type geminiImageConfig struct {
	AspectRatio              string                   `json:"aspectRatio,omitempty"`
	ImageSize                string                   `json:"imageSize,omitempty"`
	Background               string                   `json:"background,omitempty"`
	Task                     string                   `json:"task,omitempty"`
	PersonGeneration         string                   `json:"personGeneration,omitempty"`
	ProminentPeople          string                   `json:"prominentPeople,omitempty"`
	OutputMimeType           string                   `json:"outputMimeType,omitempty"`
	OutputCompressionQuality *int                     `json:"outputCompressionQuality,omitempty"`
	ImageOutputOptions       *geminiImageOutputOption `json:"imageOutputOptions,omitempty"`
}

type geminiImageOutputOption struct {
	MimeType           string `json:"mimeType,omitempty"`
	CompressionQuality *int   `json:"compressionQuality,omitempty"`
}

type geminiImageResponseFormat struct {
	MimeType    string `json:"mimeType,omitempty"`
	Delivery    string `json:"delivery,omitempty"`
	AspectRatio string `json:"aspectRatio,omitempty"`
	ImageSize   string `json:"imageSize,omitempty"`
}

const (
	geminiExtraDelivery                = "delivery"
	geminiExtraResponseFormatRaw       = "geminiResponseFormatRaw"
	geminiExtraResponseFormatImageOnly = "geminiResponseFormatImageOnly"
	geminiExtraHasImageConfig          = "geminiHasImageConfig"
)

var geminiImageSizeWire = map[string]string{
	canonical.ImageResolution05K: "512",
	canonical.ImageResolution1K:  "1K",
	canonical.ImageResolution2K:  "2K",
	canonical.ImageResolution4K:  "4K",
	canonical.ImageResolution8K:  "8K",
}

var geminiResponseFormatImageSizes = map[string]string{
	"IMAGE_SIZE_FIVE_TWELVE": canonical.ImageResolution05K,
	"IMAGE_SIZE_ONE_K":       canonical.ImageResolution1K,
	"IMAGE_SIZE_TWO_K":       canonical.ImageResolution2K,
	"IMAGE_SIZE_FOUR_K":      canonical.ImageResolution4K,
	"IMAGE_SIZE_EIGHT_K":     canonical.ImageResolution8K,
}

var geminiResponseFormatImageSizeWire = map[string]string{
	canonical.ImageResolution05K: "IMAGE_SIZE_FIVE_TWELVE",
	canonical.ImageResolution1K:  "IMAGE_SIZE_ONE_K",
	canonical.ImageResolution2K:  "IMAGE_SIZE_TWO_K",
	canonical.ImageResolution4K:  "IMAGE_SIZE_FOUR_K",
	canonical.ImageResolution8K:  "IMAGE_SIZE_EIGHT_K",
}

var geminiResponseFormatAspectRatios = map[string]string{
	"ASPECT_RATIO_ONE_BY_ONE":         "1:1",
	"ASPECT_RATIO_ONE_BY_FOUR":        "1:4",
	"ASPECT_RATIO_FOUR_BY_ONE":        "4:1",
	"ASPECT_RATIO_ONE_BY_EIGHT":       "1:8",
	"ASPECT_RATIO_EIGHT_BY_ONE":       "8:1",
	"ASPECT_RATIO_TWO_BY_THREE":       "2:3",
	"ASPECT_RATIO_THREE_BY_TWO":       "3:2",
	"ASPECT_RATIO_THREE_BY_FOUR":      "3:4",
	"ASPECT_RATIO_FOUR_BY_THREE":      "4:3",
	"ASPECT_RATIO_FOUR_BY_FIVE":       "4:5",
	"ASPECT_RATIO_FIVE_BY_FOUR":       "5:4",
	"ASPECT_RATIO_NINE_BY_SIXTEEN":    "9:16",
	"ASPECT_RATIO_SIXTEEN_BY_NINE":    "16:9",
	"ASPECT_RATIO_TWENTY_ONE_BY_NINE": "21:9",
}

var geminiResponseFormatAspectRatioWire = func() map[string]string {
	m := make(map[string]string, len(geminiResponseFormatAspectRatios))
	for k, v := range geminiResponseFormatAspectRatios {
		m[v] = k
	}
	return m
}()

func geminiResolutionFromWire(size string) string {
	v := strings.ToUpper(strings.TrimSpace(size))
	if res, ok := geminiResponseFormatImageSizes[v]; ok {
		return res
	}
	for resolution, wire := range geminiImageSizeWire {
		if v == strings.ToUpper(wire) {
			return resolution
		}
	}
	return strings.TrimSpace(size)
}

func geminiAspectRatioFromWire(ratio string) string {
	v := strings.TrimSpace(ratio)
	if mapped, ok := geminiResponseFormatAspectRatios[strings.ToUpper(v)]; ok {
		return mapped
	}
	return v
}

func geminiFormatFromImageResponseMimeType(mime string) string {
	switch strings.ToUpper(strings.TrimSpace(mime)) {
	case "IMAGE_PNG":
		return "png"
	case "IMAGE_JPEG":
		return "jpeg"
	default:
		return canonical.ImageFormatOf(mime)
	}
}

func geminiImageResponseMimeTypeForFormat(format string) string {
	switch canonical.ImageFormatMediaType(format) {
	case "image/png":
		return "IMAGE_PNG"
	case "image/jpeg":
		return "IMAGE_JPEG"
	default:
		return ""
	}
}

func geminiVertexImageOutputMimeType(format string) string {
	switch canonical.ImageFormatMediaType(format) {
	case "image/png":
		return "image/png"
	case "image/jpeg":
		return "image/jpeg"
	case "image/webp":
		return "image/webp"
	default:
		return ""
	}
}

func isGeminiImageOperation(operationID string) bool {
	switch strings.TrimSpace(operationID) {
	case operationImageGenerate, operationImageEdit, operationImageUpscale:
		return true
	}
	return false
}

func geminiResponseModalitiesWantImage(cfg *geminiGenerationConfig) bool {
	return geminiResponseModalitiesWant(cfg, "IMAGE")
}

func geminiGenerationConfigWantsImage(cfg *geminiGenerationConfig) bool {
	if cfg == nil {
		return false
	}
	return geminiResponseModalitiesWantImage(cfg) || cfg.ImageConfig != nil || geminiResponseFormatImage(cfg) != nil
}

func geminiResponseModalitiesWant(cfg *geminiGenerationConfig, modality string) bool {
	if cfg == nil {
		return false
	}
	for _, m := range cfg.ResponseModalities {
		if strings.EqualFold(strings.TrimSpace(m), modality) {
			return true
		}
	}
	return false
}

func geminiResponseFormatImage(cfg *geminiGenerationConfig) *geminiImageResponseFormat {
	if cfg == nil || len(cfg.ResponseFormat) == 0 {
		return nil
	}
	rf := gjson.ParseBytes(cfg.ResponseFormat)
	var img gjson.Result
	switch {
	case rf.IsObject():
		img = rf.Get("image")
	case rf.IsArray():
		for _, item := range rf.Array() {
			if candidate := item.Get("image"); candidate.IsObject() {
				img = candidate
				break
			}
		}
	}
	if !img.IsObject() {
		return nil
	}
	out := &geminiImageResponseFormat{
		MimeType:    firstNonEmpty(img.Get("mimeType").String(), img.Get("mime_type").String()),
		Delivery:    img.Get("delivery").String(),
		AspectRatio: firstNonEmpty(img.Get("aspectRatio").String(), img.Get("aspect_ratio").String()),
		ImageSize:   firstNonEmpty(img.Get("imageSize").String(), img.Get("image_size").String()),
	}
	if *out == (geminiImageResponseFormat{}) {
		return &geminiImageResponseFormat{}
	}
	return out
}

func geminiWantsImageOutput(req *canonical.Request) bool {
	return req != nil && (req.Image != nil || req.WantsImageOutput())
}

func geminiExplicitResponseModalities(req *canonical.Request) []string {
	if req == nil || req.ProviderScopedFields == nil {
		return nil
	}
	raw, ok := req.ProviderScopedFields["provider.google.response_modalities"]
	if !ok {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		if len(v) > 0 {
			return append([]string(nil), v...)
		}
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

func geminiOmitDefaultResponseModalities(req *canonical.Request) bool {
	if req == nil || req.ClientFormat != canonical.FormatGemini || req.Image == nil {
		return false
	}
	if len(req.Image.Extras) == 0 {
		return false
	}
	if _, ok := req.Image.Extras[geminiExtraHasImageConfig]; ok {
		return true
	}
	if _, ok := req.Image.Extras[geminiExtraResponseFormatImageOnly]; ok {
		return true
	}
	return false
}

func setImageExtra(req *canonical.ImageRequest, key string, value any) error {
	raw, err := sonic.Marshal(value)
	if err != nil {
		return err
	}
	if req.Extras == nil {
		req.Extras = canonical.Extras{}
	}
	req.Extras[key] = raw
	return nil
}

func imageRequestFromGeminiConfig(messages []canonical.Message, cfg *geminiGenerationConfig) (*canonical.ImageRequest, error) {
	req := &canonical.ImageRequest{Verb: canonical.ImageVerbGenerate}
	for _, msg := range messages {
		for _, block := range msg.Content {
			switch block.Type {
			case canonical.ContentTypeText:
				if text := strings.TrimSpace(block.Text); text != "" {
					if req.Prompt != "" {
						req.Prompt += "\n"
					}
					req.Prompt += text
				}
			case canonical.ContentTypeImage:
				if block.Image == nil {
					continue
				}
				ref, err := canonical.MediaRefFromImage(*block.Image)
				if err != nil {
					return nil, err
				}
				req.SourceImages = append(req.SourceImages, ref)
			}
		}
	}
	if len(req.SourceImages) > 0 {
		req.Verb = canonical.ImageVerbEdit
	}
	if cfg == nil {
		return req, nil
	}
	if cfg.CandidateCount != nil {
		n := *cfg.CandidateCount
		req.N = &n
	}
	if cfg.Seed != nil {
		seed := *cfg.Seed
		req.Seed = &seed
	}
	imgFmt := geminiResponseFormatImage(cfg)
	if len(cfg.ResponseFormat) > 0 {
		if req.Extras == nil {
			req.Extras = canonical.Extras{}
		}
		req.Extras[geminiExtraResponseFormatRaw] = append(json.RawMessage(nil), cfg.ResponseFormat...)
	}
	if imgFmt != nil {
		req.AspectRatio = geminiAspectRatioFromWire(imgFmt.AspectRatio)
		req.Resolution = geminiResolutionFromWire(imgFmt.ImageSize)
		req.OutputFormat = geminiFormatFromImageResponseMimeType(imgFmt.MimeType)
		if strings.TrimSpace(imgFmt.Delivery) != "" {
			if err := setImageExtra(req, geminiExtraDelivery, strings.TrimSpace(imgFmt.Delivery)); err != nil {
				return nil, err
			}
		}
		if cfg.ImageConfig == nil {
			if err := setImageExtra(req, geminiExtraResponseFormatImageOnly, true); err != nil {
				return nil, err
			}
		}
	}
	if ic := cfg.ImageConfig; ic != nil {
		if err := setImageExtra(req, geminiExtraHasImageConfig, true); err != nil {
			return nil, err
		}
		req.AspectRatio = firstNonEmpty(ic.AspectRatio, req.AspectRatio)
		if ic.ImageSize != "" {
			req.Resolution = geminiResolutionFromWire(ic.ImageSize)
		}
		req.Background = strings.ToLower(strings.TrimSpace(ic.Background))
		req.PersonGeneration = ic.PersonGeneration
		mime := ic.OutputMimeType
		compression := ic.OutputCompressionQuality
		if ic.ImageOutputOptions != nil {
			mime = firstNonEmpty(mime, ic.ImageOutputOptions.MimeType)
			if compression == nil {
				compression = ic.ImageOutputOptions.CompressionQuality
			}
		}
		if fmtFromIC := canonical.ImageFormatOf(mime); fmtFromIC != "" {
			req.OutputFormat = fmtFromIC
		}
		req.OutputCompression = compression
		if ic.ProminentPeople != "" {
			if err := setImageExtra(req, "prominentPeople", ic.ProminentPeople); err != nil {
				return nil, err
			}
		}
		if ic.Task != "" {
			req.Task = strings.ToLower(strings.TrimSpace(ic.Task))
			if err := setImageExtra(req, "task", ic.Task); err != nil {
				return nil, err
			}
		}
	}
	return req, nil
}

func imageExtraString(image *canonical.ImageRequest, key string) string {
	if image == nil {
		return ""
	}
	raw, ok := image.Extras[key]
	if !ok {
		return ""
	}
	var value string
	if err := sonic.Unmarshal(raw, &value); err == nil {
		return strings.TrimSpace(value)
	}
	return ""
}

func imageExtraBool(image *canonical.ImageRequest, key string) bool {
	if image == nil {
		return false
	}
	raw, ok := image.Extras[key]
	if !ok {
		return false
	}
	var value bool
	return sonic.Unmarshal(raw, &value) == nil && value
}

func encodeGeminiImageOutputConfig(image *canonical.ImageRequest, vertex bool) (*geminiImageConfig, json.RawMessage, error) {
	if image == nil {
		return nil, nil, nil
	}
	aspect := strings.TrimSpace(image.AspectRatio)
	w, h, sized := canonical.ParseImageSize(image.Size)
	if aspect == "" && sized {
		aspect = canonical.NearestAspectRatio(w, h, canonical.GeminiImageAspectRatios)
	}
	resolution := strings.TrimSpace(image.Resolution)
	if resolution == "" && sized {
		resolution = canonical.ImageResolutionFor(max(w, h))
	}
	imageSize := ""
	if resolution != "" {
		imageSize = firstNonEmpty(geminiImageSizeWire[resolution], resolution)
	}
	bg := strings.ToUpper(strings.TrimSpace(image.Background))
	task := strings.ToUpper(firstNonEmpty(strings.TrimSpace(image.Task), imageExtraString(image, "task")))
	delivery := strings.ToUpper(imageExtraString(image, geminiExtraDelivery))

	if vertex {
		cfg := &geminiImageConfig{
			AspectRatio:      aspect,
			ImageSize:        imageSize,
			Background:       bg,
			Task:             task,
			PersonGeneration: image.PersonGeneration,
			ProminentPeople:  imageExtraString(image, "prominentPeople"),
		}
		mt := geminiVertexImageOutputMimeType(image.OutputFormat)
		if bg == "TRANSPARENT" && (mt == "" || mt == "image/jpeg") {
			mt = "image/png"
		}
		if mt != "" || image.OutputCompression != nil {
			cfg.ImageOutputOptions = &geminiImageOutputOption{
				MimeType:           mt,
				CompressionQuality: image.OutputCompression,
			}
		}
		if *cfg == (geminiImageConfig{}) {
			cfg = nil
		}
		return cfg, nil, nil
	}

	// Gemini Developer API v1beta:
	// - generationConfig.imageConfig only carries {aspectRatio, imageSize, background, task}.
	// - Image output MIME type (IMAGE_PNG / IMAGE_JPEG) and delivery (INLINE / URI) are carried
	//   on generationConfig.responseFormat.image (ResponseFormatConfig.image: ImageResponseFormat).
	rfImageOnly := imageExtraBool(image, geminiExtraResponseFormatImageOnly) && bg == "" && task == ""
	mimeType := geminiImageResponseMimeTypeForFormat(image.OutputFormat)
	if bg == "TRANSPARENT" && (mimeType == "" || mimeType == "IMAGE_JPEG") {
		mimeType = "IMAGE_PNG"
	}
	imgFmt := &geminiImageResponseFormat{
		MimeType: mimeType,
		Delivery: delivery,
	}
	var cfg *geminiImageConfig
	if rfImageOnly {
		if arWire, ok := geminiResponseFormatAspectRatioWire[aspect]; ok {
			imgFmt.AspectRatio = arWire
			aspect = ""
		}
		if szWire, ok := geminiResponseFormatImageSizeWire[resolution]; ok {
			imgFmt.ImageSize = szWire
			imageSize = ""
		}
	}
	if aspect != "" || imageSize != "" || bg != "" || task != "" {
		cfg = &geminiImageConfig{
			AspectRatio: aspect,
			ImageSize:   imageSize,
			Background:  bg,
			Task:        task,
		}
	}
	rfRaw, err := buildGeminiResponseFormatRaw(image.Extras[geminiExtraResponseFormatRaw], imgFmt)
	if err != nil {
		return nil, nil, err
	}
	return cfg, rfRaw, nil
}

func buildGeminiResponseFormatRaw(existing json.RawMessage, imgFmt *geminiImageResponseFormat) (json.RawMessage, error) {
	hasImg := imgFmt != nil && *imgFmt != (geminiImageResponseFormat{})
	obj := map[string]json.RawMessage{}
	if len(existing) > 0 {
		parsed := gjson.ParseBytes(existing)
		if parsed.IsObject() {
			parsed.ForEach(func(k, v gjson.Result) bool {
				obj[k.String()] = json.RawMessage(v.Raw)
				return true
			})
		}
	}
	if hasImg {
		rawImg, err := jsonfacts.Encode.Marshal(imgFmt)
		if err != nil {
			return nil, err
		}
		obj["image"] = rawImg
	}
	if len(obj) == 0 {
		return nil, nil
	}
	return jsonfacts.Encode.Marshal(obj)
}

func recordGeminiImageLossy(req *canonical.Request, vertex bool) {
	image := req.Image
	if image == nil {
		return
	}
	outFmt := strings.ToLower(strings.TrimSpace(image.OutputFormat))
	bg := strings.ToUpper(strings.TrimSpace(image.Background))
	formatReason := ""
	switch {
	case outFmt == "gif":
		formatReason = "gemini generateContent api does not support gif output_format"
	case !vertex && outFmt != "" && geminiImageResponseMimeTypeForFormat(outFmt) == "":
		formatReason = "gemini developer api responseFormat.image.mimeType only supports png or jpeg (dropped " + outFmt + ")"
	case vertex && outFmt != "" && geminiVertexImageOutputMimeType(outFmt) == "":
		formatReason = "vertex gemini imageOutputOptions.mimeType only supports png, jpeg, or webp (dropped " + outFmt + ")"
	case bg == "TRANSPARENT" && canonical.ImageFormatMediaType(outFmt) == "image/jpeg":
		formatReason = "gemini background=TRANSPARENT requires image/png; coerced image/jpeg to image/png"
	}
	dropped := []struct {
		name   string
		set    bool
		reason string
	}{
		{"mask", image.Mask != nil, ""},
		{"negative_prompt", image.NegativePrompt != "", ""},
		{"quality", image.Quality != "", ""},
		{"style", image.Style != "", ""},
		{"partial_images", image.PartialImages != nil, ""},
		{"output_format", formatReason != "", formatReason},
		{"output_compression", !vertex && image.OutputCompression != nil, ""},
		{"person_generation", !vertex && image.PersonGeneration != "", ""},
		{"prominent_people", !vertex && imageExtraString(image, "prominentPeople") != "", ""},
		{"complexity", image.Complexity != "", ""},
		{"frame_count", image.FrameCount != nil, ""},
		{"frame_duration_ms", image.FrameDurationMs != nil, ""},
		{"svg_model", image.SVGModel != "", ""},
		{"layer_decomposition", image.LayerDecomposition != nil, ""},
		{"layer_max_images", image.LayerMaxImages != nil, ""},
		{"layer_text_recognition", image.LayerTextRecognition != nil, ""},
	}
	for _, d := range dropped {
		if !d.set {
			continue
		}
		reason := d.reason
		if reason == "" {
			reason = "gemini generateContent image output has no " + d.name
		}
		req.AddFieldAudit(canonical.FieldAuditEntry{
			Direction:     "request",
			SDKType:       "google",
			RequestFormat: "Google Gemini",
			EndpointType:  "conversation",
			Operation:     req.OperationID,
			WireLocation:  "json_body",
			WirePath:      "$.image." + d.name,
			WireName:      d.name,
			Kind:          "lossy",
			Reason:        reason,
		})
	}
}

func messageFromImageRequest(image *canonical.ImageRequest) (canonical.Message, error) {
	msg := canonical.Message{Role: canonical.RoleUser}
	if image == nil {
		return msg, nil
	}
	if strings.TrimSpace(image.Prompt) != "" {
		msg.Content = append(msg.Content, canonical.ContentBlock{Type: canonical.ContentTypeText, Text: strings.TrimSpace(image.Prompt)})
	}
	for _, ref := range image.SourceImages {
		ic, err := ref.ImageContent()
		if err != nil {
			return canonical.Message{}, fmt.Errorf("gemini image reference: %w", err)
		}
		msg.Content = append(msg.Content, canonical.ContentBlock{Type: canonical.ContentTypeImage, Image: &ic})
	}
	return msg, nil
}

func geminiImageBlock(blob *geminiBlob) canonical.ContentBlock {
	image := canonical.ImageContent{
		Data:      blob.Data,
		MediaType: canonical.ImageMediaType(canonical.ImageFormatOf(blob.MimeType), blob.Data),
	}
	if w, h, ok := canonical.DecodeImageDimensions(blob.Data); ok {
		image.Width, image.Height = int(w), int(h)
		image.Size = strconv.FormatInt(w, 10) + "x" + strconv.FormatInt(h, 10)
	}
	return canonical.ContentBlock{Type: canonical.ContentTypeImage, Image: &image}
}
