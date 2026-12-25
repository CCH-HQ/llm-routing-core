package gemini

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

const (
	operationImageGenerate = "image.generate"
	operationImageEdit     = "image.edit"
	operationImageUpscale  = "image.upscale"
)

const (
	imagenReferenceRaw     = "REFERENCE_TYPE_RAW"
	imagenReferenceMask    = "REFERENCE_TYPE_MASK"
	imagenMaskUserProvided = "MASK_MODE_USER_PROVIDED"
	imagenEditInpaint      = "EDIT_MODE_INPAINT_INSERTION"
)

type geminiImagePredictRequest struct {
	Instances  []geminiImagePredictInstance `json:"instances"`
	Parameters *imagenParameters            `json:"parameters,omitempty"`
}

type geminiImagePredictInstance struct {
	Prompt          string                 `json:"prompt,omitempty"`
	Image           *geminiPredictImage    `json:"image,omitempty"`
	ReferenceImages []geminiReferenceImage `json:"referenceImages,omitempty"`
}

type geminiReferenceImage struct {
	ReferenceImage  *geminiPredictImage    `json:"referenceImage,omitempty"`
	ReferenceID     int                    `json:"referenceId,omitempty"`
	ReferenceType   string                 `json:"referenceType,omitempty"`
	MaskImageConfig *imagenMaskImageConfig `json:"maskImageConfig,omitempty"`
}

type imagenMaskImageConfig struct {
	MaskMode    string   `json:"maskMode,omitempty"`
	MaskClasses []int    `json:"maskClasses,omitempty"`
	Dilation    *float64 `json:"dilation,omitempty"`
}

type geminiPredictImage struct {
	ImageBytes         string `json:"imageBytes,omitempty"`
	BytesBase64Encoded string `json:"bytesBase64Encoded,omitempty"`
	MimeType           string `json:"mimeType,omitempty"`
	GCSURI             string `json:"gcsUri,omitempty"`
}

type imagenParameters struct {
	SampleCount       *int                 `json:"sampleCount,omitempty"`
	AspectRatio       string               `json:"aspectRatio,omitempty"`
	SampleImageSize   string               `json:"sampleImageSize,omitempty"`
	SampleImageStyle  string               `json:"sampleImageStyle,omitempty"`
	GuidanceScale     *float64             `json:"guidanceScale,omitempty"`
	Seed              *int64               `json:"seed,omitempty"`
	NegativePrompt    string               `json:"negativePrompt,omitempty"`
	SafetySetting     string               `json:"safetySetting,omitempty"`
	PersonGeneration  string               `json:"personGeneration,omitempty"`
	IncludeRaiReason  *bool                `json:"includeRaiReason,omitempty"`
	Language          string               `json:"language,omitempty"`
	OutputOptions     *imagenOutputOptions `json:"outputOptions,omitempty"`
	AddWatermark      *bool                `json:"addWatermark,omitempty"`
	EnhancePrompt     *bool                `json:"enhancePrompt,omitempty"`
	StorageURI        string               `json:"storageUri,omitempty"`
	EditMode          string               `json:"editMode,omitempty"`
	EditConfig        json.RawMessage      `json:"editConfig,omitempty"`
	Mode              string               `json:"mode,omitempty"`
	UpscaleConfig     *imagenUpscaleConfig `json:"upscaleConfig,omitempty"`
	IncludeSafetyAttr *bool                `json:"includeSafetyAttributes,omitempty"`
}

type imagenOutputOptions struct {
	MimeType           string `json:"mimeType,omitempty"`
	CompressionQuality *int   `json:"compressionQuality,omitempty"`
}

type imagenUpscaleConfig struct {
	UpscaleFactor           string   `json:"upscaleFactor,omitempty"`
	EnhanceInputImage       *bool    `json:"enhanceInputImage,omitempty"`
	ImagePreservationFactor *float64 `json:"imagePreservationFactor,omitempty"`
}

type geminiImagePredictResponse struct {
	Predictions []imagenPrediction `json:"predictions"`
}

type imagenPrediction struct {
	geminiPredictImage
	RaiFilteredReason string `json:"raiFilteredReason,omitempty"`
	Prompt            string `json:"prompt,omitempty"`
}

var imagenExtraParams = []string{"guidanceScale", "safetySetting", "includeRaiReason", "language", "storageUri", "includeSafetyAttributes", "editConfig", "sampleImageStyle", "upscaleConfig"}

func (a *Adapter) decodeImagePredictRequest(body []byte, path string) (*canonical.Request, error) {
	if err := structure.CheckUTF8("request body", body); err != nil {
		return nil, err
	}
	if err := structure.CheckJSON("request body", body); err != nil {
		return nil, err
	}
	var raw geminiImagePredictRequest
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode imagen predict request: %w", err)
	}
	if len(raw.Instances) == 0 {
		return nil, errors.New("decode imagen predict request: no instances")
	}
	var rawParams map[string]any
	var probe struct {
		Parameters map[string]any `json:"parameters"`
	}
	if err := sonic.Unmarshal(body, &probe); err != nil {
		return nil, fmt.Errorf("decode imagen predict request: %w", err)
	}
	rawParams = probe.Parameters
	instance := raw.Instances[0]
	image := &canonical.ImageRequest{Verb: canonical.ImageVerbGenerate, Prompt: instance.Prompt}
	operationID := operationImageGenerate
	params := raw.Parameters
	switch {
	case instance.Image != nil || (params != nil && params.Mode == "upscale"):
		operationID = operationImageUpscale
		image.Verb = canonical.ImageVerbEdit
		if instance.Image != nil {
			ref, err := mediaRefFromImagen(*instance.Image)
			if err != nil {
				return nil, err
			}
			image.SourceImages = append(image.SourceImages, ref)
		}
	case len(instance.ReferenceImages) > 0:
		operationID = operationImageEdit
		image.Verb = canonical.ImageVerbEdit
		for _, refImage := range instance.ReferenceImages {
			if refImage.ReferenceType == imagenReferenceMask {
				if refImage.MaskImageConfig != nil {
					image.MaskMode = refImage.MaskImageConfig.MaskMode
					if len(refImage.MaskImageConfig.MaskClasses) > 0 || refImage.MaskImageConfig.Dilation != nil {
						if encoded, err := sonic.Marshal(refImage.MaskImageConfig); err == nil {
							if image.Extras == nil {
								image.Extras = canonical.Extras{}
							}
							image.Extras["maskImageConfig"] = encoded
						}
					}
				}
				if refImage.ReferenceImage != nil {
					ref, err := mediaRefFromImagen(*refImage.ReferenceImage)
					if err != nil {
						return nil, err
					}
					image.Mask = &ref
				}
				continue
			}
			if refImage.ReferenceImage == nil {
				continue
			}
			ref, err := mediaRefFromImagen(*refImage.ReferenceImage)
			if err != nil {
				return nil, err
			}
			image.SourceImages = append(image.SourceImages, ref)
		}
	}
	if params != nil {
		image.N = params.SampleCount
		image.AspectRatio = params.AspectRatio
		image.Resolution = params.SampleImageSize
		image.Seed = params.Seed
		image.NegativePrompt = params.NegativePrompt
		image.PersonGeneration = params.PersonGeneration
		image.Watermark = params.AddWatermark
		image.PromptExtend = params.EnhancePrompt
		image.EditMode = params.EditMode
		if params.OutputOptions != nil {
			image.OutputFormat = canonical.ImageFormatOf(params.OutputOptions.MimeType)
			image.OutputCompression = params.OutputOptions.CompressionQuality
		}
		if params.UpscaleConfig != nil && params.UpscaleConfig.UpscaleFactor != "" {
			image.Resolution = ""
			factor, err := sonic.Marshal(params.UpscaleConfig.UpscaleFactor)
			if err != nil {
				return nil, err
			}
			image.Extras = canonical.Extras{"upscaleFactor": factor}
		}
		for _, key := range imagenExtraParams {
			value, ok := rawParams[key]
			if !ok {
				continue
			}
			encoded, err := sonic.Marshal(value)
			if err != nil {
				return nil, err
			}
			if image.Extras == nil {
				image.Extras = canonical.Extras{}
			}
			image.Extras[key] = encoded
		}
	}
	req := &canonical.Request{
		Operation:            canonical.OperationGenerate,
		OperationID:          operationID,
		InboundSDKType:       "google",
		InboundRequestFormat: "Google Gemini",
		InboundEndpointType:  "image",
		InboundOperation:     operationID,
		Transport:            "http",
		ClientFormat:         canonical.FormatGemini,
		Model:                modelFromPath(path),
		Image:                image,
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	req.Resource.OperationID = operationID
	req.MarkExtracted("endpoint.operation", "catalog."+operationID)
	req.MarkExtracted("resource.operation_id", "catalog."+operationID)
	jsonfacts.ApplyDuplicateKeyFacts(req, body)
	msg, err := messageFromImageRequest(image)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(image.Prompt) != "" {
		req.MarkPresentValue("content.text", "$.instances[0].prompt", image.Prompt)
	}
	if len(image.SourceImages) > 0 {
		req.MarkPresentValue("media.file", "$.instances[0].referenceImages", len(image.SourceImages))
	}
	if req.Model != "" {
		req.MarkExtracted("request.model.name", "$.path.model")
	}
	if len(msg.Content) > 0 {
		req.Messages = []canonical.Message{msg}
	}
	return req, nil
}

func mediaRefFromImagen(image geminiPredictImage) (canonical.MediaRef, error) {
	data := firstNonEmpty(image.BytesBase64Encoded, image.ImageBytes)
	if strings.TrimSpace(data) == "" {
		return canonical.MediaRef{Kind: canonical.MediaKindImage, MIMEType: firstNonEmpty(image.MimeType, "image/png"), SourcePath: strings.TrimSpace(image.GCSURI)}, nil
	}
	return canonical.MediaRefFromImage(canonical.ImageContent{Data: data, MediaType: image.MimeType})
}

func imagenImageFromRef(ref canonical.MediaRef) (*geminiPredictImage, error) {
	ic, err := ref.ImageContent()
	if err != nil {
		return nil, fmt.Errorf("imagen reference image: %w", err)
	}
	if ic.URL != "" {
		if !strings.HasPrefix(ic.URL, "gs://") {
			return nil, fmt.Errorf("imagen reference image: %q is not inline data or a gs:// URI", ic.URL)
		}
		return &geminiPredictImage{GCSURI: ic.URL, MimeType: ic.MediaType}, nil
	}
	return &geminiPredictImage{BytesBase64Encoded: canonical.StripDataURL(ic.Data), MimeType: ic.MediaType}, nil
}

func encodeGeminiImagePredictRequest(req *canonical.Request) ([]byte, error) {
	image := req.Image
	if image == nil {
		return nil, errors.New("encode imagen predict: request has no image semantics")
	}
	params := &imagenParameters{
		Seed:             image.Seed,
		NegativePrompt:   image.NegativePrompt,
		PersonGeneration: image.PersonGeneration,
		AddWatermark:     image.Watermark,
		EnhancePrompt:    image.PromptExtend,
	}
	if image.N != nil {
		n := *image.N
		if n < 1 {
			return nil, &structure.UnsupportedError{Field: "sampleCount", Reason: fmt.Sprintf("imagen sampleCount must be between 1 and 4, got %d", n)}
		}
		if n > 4 {
			addImagenLossy(req, "n", fmt.Sprintf("imagen sampleCount maximum is 4; clamped %d to 4", n))
			n = 4
		}
		params.SampleCount = &n
	} else if req.ClientFormat != "" && req.ClientFormat != canonical.FormatGemini {
		one := 1
		params.SampleCount = &one
	}
	if outFmt := strings.ToLower(strings.TrimSpace(image.OutputFormat)); outFmt != "" || image.OutputCompression != nil {
		mt := canonical.ImageFormatMediaType(outFmt)
		switch mt {
		case "image/png":
			params.OutputOptions = &imagenOutputOptions{MimeType: mt}
			if image.OutputCompression != nil {
				addImagenLossy(req, "output_compression", "imagen compressionQuality applies only to image/jpeg")
			}
		case "image/jpeg":
			params.OutputOptions = &imagenOutputOptions{MimeType: mt, CompressionQuality: image.OutputCompression}
		case "":
			if image.OutputCompression != nil {
				params.OutputOptions = &imagenOutputOptions{MimeType: "image/jpeg", CompressionQuality: image.OutputCompression}
			}
		default:
			addImagenLossy(req, "output_format", "imagen outputOptions.mimeType supports only image/png or image/jpeg; "+outFmt+" was omitted")
		}
	}
	if err := applyImagenExtras(params, image.Extras); err != nil {
		return nil, err
	}
	if params.Seed != nil {
		if *params.Seed < 1 || *params.Seed > 2147483647 {
			clamped := min(int64(2147483647), max(int64(1), *params.Seed))
			addImagenLossy(req, "seed", fmt.Sprintf("imagen seed range is [1, 2147483647]; clamped %d to %d", *params.Seed, clamped))
			params.Seed = &clamped
		}
		if params.AddWatermark == nil {
			noWatermark := false
			params.AddWatermark = &noWatermark
		} else if *params.AddWatermark {
			params.Seed = nil
			addImagenLossy(req, "seed", "imagen requires addWatermark=false when seed is set; seed omitted because watermark=true")
		}
	}
	instance := geminiImagePredictInstance{Prompt: strings.TrimSpace(image.Prompt)}
	operationID := req.OperationID
	if operationID == operationImageGenerate && len(image.SourceImages) > 0 {
		operationID = operationImageEdit
	}
	switch operationID {
	case operationImageUpscale:
		if len(image.SourceImages) != 1 {
			return nil, fmt.Errorf("encode imagen upscale: needs exactly one source image, got %d", len(image.SourceImages))
		}
		src, err := imagenImageFromRef(image.SourceImages[0])
		if err != nil {
			return nil, err
		}
		factor, err := imagenUpscaleFactor(image)
		if err != nil {
			return nil, err
		}
		instance.Image = src
		params.Mode = "upscale"
		if params.UpscaleConfig == nil {
			params.UpscaleConfig = &imagenUpscaleConfig{}
		}
		params.UpscaleConfig.UpscaleFactor = factor
	case operationImageEdit:
		if len(image.SourceImages) == 0 {
			return nil, errors.New("encode imagen edit: no source image")
		}
		for i, ref := range image.SourceImages[:1] {
			src, err := imagenImageFromRef(ref)
			if err != nil {
				return nil, err
			}
			instance.ReferenceImages = append(instance.ReferenceImages, geminiReferenceImage{ReferenceImage: src, ReferenceID: i + 1, ReferenceType: imagenReferenceRaw})
		}
		if len(image.SourceImages) > 1 {
			addImagenLossy(req, "image", fmt.Sprintf("imagen edits one raw reference image; dropped %d more", len(image.SourceImages)-1))
		}
		params.EditMode = image.EditMode
		autoMask := image.Mask == nil && strings.TrimSpace(image.MaskMode) != "" && image.MaskMode != imagenMaskUserProvided
		if image.Mask != nil || autoMask {
			var mask *geminiPredictImage
			if image.Mask != nil {
				var err error
				mask, err = imagenImageFromRef(*image.Mask)
				if err != nil {
					return nil, err
				}
			}
			maskCfg := &imagenMaskImageConfig{MaskMode: firstNonEmpty(image.MaskMode, imagenMaskUserProvided)}
			if rawCfg, ok := image.Extras["maskImageConfig"]; ok && len(rawCfg) > 0 {
				_ = sonic.Unmarshal(rawCfg, maskCfg)
				maskCfg.MaskMode = firstNonEmpty(image.MaskMode, maskCfg.MaskMode, imagenMaskUserProvided)
			}
			instance.ReferenceImages = append(instance.ReferenceImages, geminiReferenceImage{
				ReferenceImage:  mask,
				ReferenceID:     2,
				ReferenceType:   imagenReferenceMask,
				MaskImageConfig: maskCfg,
			})
			params.EditMode = firstNonEmpty(params.EditMode, imagenEditInpaint)
		}
		fallthrough
	default:
		if instance.Prompt == "" && operationID == operationImageGenerate {
			return nil, errors.New("encode imagen predict: missing prompt")
		}
		ar := strings.TrimSpace(image.AspectRatio)
		w, h, sized := canonical.ParseImageSize(image.Size)
		if ar != "" {
			if slices.Contains(canonical.ImagenAspectRatios, ar) {
				params.AspectRatio = ar
			} else if rw, rh, ok := canonical.ParseAspectRatio(ar); ok {
				params.AspectRatio = canonical.NearestAspectRatio(rw, rh, canonical.ImagenAspectRatios)
				addImagenLossy(req, "aspect_ratio", fmt.Sprintf("imagen aspect_ratio %s mapped to %s", ar, params.AspectRatio))
			} else {
				addImagenLossy(req, "aspect_ratio", "imagen unsupported aspect_ratio "+ar+" was omitted")
			}
		} else if sized {
			params.AspectRatio = canonical.NearestAspectRatio(w, h, canonical.ImagenAspectRatios)
		}
		res := strings.TrimSpace(image.Resolution)
		if res == "" && sized {
			res = canonical.ImageResolutionFor(max(w, h))
		}
		if res != "" {
			ml := strings.ToLower(strings.TrimSpace(req.Model))
			rejectsSize := operationID != operationImageGenerate || strings.Contains(ml, "imagen-3") || strings.Contains(ml, "fast") || strings.Contains(ml, "capability")
			if rejectsSize {
				if strings.TrimSpace(image.Resolution) != "" {
					addImagenLossy(req, "resolution", "target imagen operation or model does not accept sampleImageSize")
				}
			} else {
				switch strings.ToUpper(res) {
				case "1K", "2K":
					params.SampleImageSize = strings.ToUpper(res)
				case "0.5K":
					params.SampleImageSize = "1K"
					addImagenLossy(req, "resolution", "imagen minimum sampleImageSize is 1K; upgraded 0.5K to 1K")
				case "3K", "4K", "8K":
					params.SampleImageSize = "2K"
					addImagenLossy(req, "resolution", "imagen maximum sampleImageSize is 2K; clamped "+res+" to 2K")
				default:
					addImagenLossy(req, "resolution", "imagen unsupported sampleImageSize "+res+" was omitted")
				}
			}
		}
	}
	recordImagenLossy(req)
	return sonic.Marshal(geminiImagePredictRequest{Instances: []geminiImagePredictInstance{instance}, Parameters: params})
}

func imagenUpscaleFactor(image *canonical.ImageRequest) (string, error) {
	if raw, ok := image.Extras["upscaleFactor"]; ok {
		var factor string
		if err := sonic.Unmarshal(raw, &factor); err != nil {
			return "", fmt.Errorf("imagen upscaleFactor: %w", err)
		}
		return factor, nil
	}
	target := canonical.ImageResolutionLongEdge(image.Resolution)
	if target == 0 {
		return "x2", nil
	}
	data, err := image.SourceImages[0].ReadBytes()
	if err != nil {
		return "", fmt.Errorf("imagen upscale: measure source image for resolution %s: %w", image.Resolution, err)
	}
	w, h, ok := canonical.DecodeImageBytesDimensions(data)
	if !ok {
		return "", fmt.Errorf("imagen upscale: source image is not a decodable image")
	}
	for _, factor := range []int64{2, 3, 4} {
		if max(w, h)*factor >= target {
			return "x" + strconv.FormatInt(factor, 10), nil
		}
	}
	return "x4", nil
}

func applyImagenExtras(params *imagenParameters, extras canonical.Extras) error {
	if len(extras) == 0 {
		return nil
	}
	merged := map[string]any{}
	for _, key := range imagenExtraParams {
		raw, ok := extras[key]
		if !ok {
			continue
		}
		var value any
		if err := sonic.Unmarshal(raw, &value); err != nil {
			return fmt.Errorf("imagen parameter %s: %w", key, err)
		}
		merged[key] = value
	}
	if len(merged) == 0 {
		return nil
	}
	encoded, err := sonic.Marshal(merged)
	if err != nil {
		return err
	}
	return sonic.Unmarshal(encoded, params)
}

func recordImagenLossy(req *canonical.Request) {
	image := req.Image
	for _, d := range []struct {
		name string
		set  bool
	}{
		{"quality", image.Quality != ""},
		{"style", image.Style != ""},
		{"background", image.Background != ""},
		{"input_fidelity", image.InputFidelity != ""},
		{"partial_images", image.PartialImages != nil},
		{"task", image.Task != ""},
		{"complexity", image.Complexity != ""},
		{"frame_count", image.FrameCount != nil},
		{"frame_duration_ms", image.FrameDurationMs != nil},
		{"svg_model", image.SVGModel != ""},
		{"layer_decomposition", image.LayerDecomposition != nil},
		{"layer_max_images", image.LayerMaxImages != nil},
		{"layer_text_recognition", image.LayerTextRecognition != nil},
	} {
		if d.set {
			addImagenLossy(req, d.name, "imagen predict has no "+d.name)
		}
	}
}

func addImagenLossy(req *canonical.Request, name, reason string) {
	req.AddFieldAudit(canonical.FieldAuditEntry{
		Direction:     "request",
		SDKType:       "google",
		RequestFormat: "Google Vertex Imagen",
		EndpointType:  "image",
		Operation:     req.OperationID,
		WireLocation:  "json_body",
		WirePath:      "$.image." + name,
		WireName:      name,
		Kind:          "lossy",
		Reason:        reason,
	})
}

var _ protocol.OperationResponseDecoder = (*Adapter)(nil)

// DecodeOperationResponse decodes operation response from wire format.
func (a *Adapter) DecodeOperationResponse(operationID string, body []byte, headers http.Header) (*canonical.Response, error) {
	if isGeminiImageOperation(operationID) {
		return decodeImagenResponse(operationID, body)
	}
	if strings.HasPrefix(strings.TrimSpace(operationID), "video.") {
		return decodeLongRunningOperation(operationID, body, headers)
	}
	return a.DecodeResponse(body, headers)
}

func decodeLongRunningOperation(operationID string, body []byte, headers http.Header) (*canonical.Response, error) {
	root := gjson.ParseBytes(body)
	if !gjson.ValidBytes(body) || !root.IsObject() || root.Get("name").String() == "" {
		return nil, fmt.Errorf("gemini %s decode response: body is not a long-running operation", operationID)
	}
	return &canonical.Response{
		Shallow:    true,
		Resource:   canonical.CanonicalResource{OperationID: operationID},
		RawHeaders: headers.Clone(),
	}, nil
}

func decodeImagenResponse(operationID string, body []byte) (*canonical.Response, error) {
	if err := structure.CheckUTF8("response body", body); err != nil {
		return nil, err
	}
	var raw geminiImagePredictResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode imagen predict response: %w", err)
	}
	resp := &canonical.Response{Resource: canonical.CanonicalResource{OperationID: operationID}}
	msg := canonical.Message{Role: canonical.RoleAssistant}
	firstFilteredReason := ""
	for i, pred := range raw.Predictions {
		data := firstNonEmpty(pred.BytesBase64Encoded, pred.ImageBytes)
		gcsURI := strings.TrimSpace(pred.GCSURI)
		if pred.RaiFilteredReason != "" && data == "" && gcsURI == "" {
			if firstFilteredReason == "" {
				firstFilteredReason = pred.RaiFilteredReason
			}
			resp.AddFieldAudit(canonical.FieldAuditEntry{
				Direction:     "response",
				SDKType:       "google",
				RequestFormat: "Google Vertex Imagen",
				EndpointType:  "image",
				Operation:     operationID,
				WireLocation:  "json_body",
				WirePath:      fmt.Sprintf("$.predictions[%d].raiFilteredReason", i),
				WireName:      "raiFilteredReason",
				Kind:          "lossy",
				Reason:        pred.RaiFilteredReason,
			})
			continue
		}
		if strings.TrimSpace(data) == "" && gcsURI == "" {
			continue
		}
		image := canonical.ImageContent{RevisedPrompt: pred.Prompt}
		if data != "" {
			image.Data = data
			image.MediaType = canonical.ImageMediaType(canonical.ImageFormatOf(pred.MimeType), data)
			if w, h, ok := canonical.DecodeImageDimensions(data); ok {
				image.Width, image.Height = int(w), int(h)
				image.Size = strconv.FormatInt(w, 10) + "x" + strconv.FormatInt(h, 10)
			}
		} else {
			if !strings.HasPrefix(gcsURI, "gs://") {
				return nil, fmt.Errorf("decode imagen predict response: predictions[%d].gcsUri %q is not a gs:// URI", i, gcsURI)
			}
			image.URL = gcsURI
			image.MediaType = firstNonEmpty(pred.MimeType, "image/png")
		}
		image.OutputFormat = canonical.ImageFormatOf(image.MediaType)
		msg.Content = append(msg.Content, canonical.ContentBlock{Type: canonical.ContentTypeImage, Image: &image})
		resp.Usage.AddImageOutput(canonical.ImageOutputFact{Count: 1, Width: int64(image.Width), Height: int64(image.Height)})
	}
	if len(msg.Content) == 0 && firstFilteredReason != "" {
		return nil, routingerr.New(routingerr.KindUpstreamError, "vertex imagen blocked all predictions: "+firstFilteredReason)
	}
	resp.Choices = []canonical.Choice{{Index: 0, Message: msg}}
	resp.MarkExtracted("response.image.predictions", "$.predictions")
	return resp, nil
}

func encodeGeminiImagePredictResponse(resp *canonical.Response) ([]byte, error) {
	raw := geminiImagePredictResponse{Predictions: []imagenPrediction{}}
	sawExternalURL := false
	for _, choice := range resp.Choices {
		for _, block := range choice.Message.Content {
			if block.Type != canonical.ContentTypeImage || block.Image == nil {
				continue
			}
			pred := imagenPrediction{Prompt: block.Image.RevisedPrompt}
			pred.MimeType = firstNonEmpty(block.Image.MediaType, "image/png")
			url := strings.TrimSpace(block.Image.URL)
			switch {
			case strings.TrimSpace(block.Image.Data) != "":
				pred.BytesBase64Encoded = canonical.StripDataURL(block.Image.Data)
			case strings.HasPrefix(url, "data:"):
				pred.BytesBase64Encoded = canonical.StripDataURL(url)
			case strings.HasPrefix(url, "gs://"):
				pred.GCSURI = url
			default:
				sawExternalURL = true
				continue
			}
			raw.Predictions = append(raw.Predictions, pred)
		}
	}
	if len(raw.Predictions) == 0 && sawExternalURL {
		return nil, routingerr.New(routingerr.KindUnprocessable, "vertex imagen clients receive inline image bytes or gs:// URIs; the upstream returned an image address only")
	}
	return sonic.Marshal(raw)
}
