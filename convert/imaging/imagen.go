// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/catalog/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	imagenReferenceRaw     = "REFERENCE_TYPE_RAW"
	imagenReferenceMask    = "REFERENCE_TYPE_MASK"
	imagenMaskUserProvided = "MASK_MODE_USER_PROVIDED"
	imagenEditInpaint      = "EDIT_MODE_INPAINT_INSERTION"
)

type imagenPredictRequest struct {
	Instances  []imagenPredictInstance `json:"instances"`
	Parameters *imagenParameters       `json:"parameters,omitempty"`
}

type imagenPredictInstance struct {
	Prompt          string                 `json:"prompt,omitempty"`
	Image           *imagenImage           `json:"image,omitempty"`
	ReferenceImages []imagenReferenceImage `json:"referenceImages,omitempty"`
}

type imagenReferenceImage struct {
	ReferenceImage  *imagenImage           `json:"referenceImage,omitempty"`
	ReferenceID     int                    `json:"referenceId,omitempty"`
	ReferenceType   string                 `json:"referenceType,omitempty"`
	MaskImageConfig *imagenMaskImageConfig `json:"maskImageConfig,omitempty"`
}

type imagenMaskImageConfig struct {
	MaskMode    string   `json:"maskMode,omitempty"`
	MaskClasses []int    `json:"maskClasses,omitempty"`
	Dilation    *float64 `json:"dilation,omitempty"`
}

type imagenImage struct {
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

type imagenPredictResponse struct {
	Predictions []imagenPrediction `json:"predictions"`
}

type imagenPrediction struct {
	imagenImage
	RaiFilteredReason string `json:"raiFilteredReason,omitempty"`
	Prompt            string `json:"prompt,omitempty"`
}

var imagenExtraParams = []string{"guidanceScale", "safetySetting", "includeRaiReason", "language", "storageUri", "includeSafetyAttributes", "editConfig", "sampleImageStyle", "upscaleConfig"}

type imagenCodec struct{}

func (imagenCodec) decodeRequest(_ *catgen.Endpoint, body []byte, _ http.Header, req *Request) error {
	var raw imagenPredictRequest
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return fmt.Errorf("decode imagen predict request: %w", err)
	}
	if len(raw.Instances) == 0 {
		return errors.New("decode imagen predict request: no instances")
	}
	var probe struct {
		Parameters map[string]any `json:"parameters"`
	}
	if err := sonic.Unmarshal(body, &probe); err != nil {
		return fmt.Errorf("decode imagen predict request: %w", err)
	}
	instance := raw.Instances[0]
	image := req.Image
	image.Prompt = instance.Prompt
	operation := OperationGenerate
	params := raw.Parameters
	switch {
	case instance.Image != nil || (params != nil && params.Mode == "upscale"):
		operation = OperationUpscale
		if instance.Image != nil {
			ref, err := refFromImagen(*instance.Image)
			if err != nil {
				return err
			}
			image.Sources = append(image.Sources, ref)
		}
	case len(instance.ReferenceImages) > 0:
		operation = OperationEdit
		for _, refImage := range instance.ReferenceImages {
			if refImage.ReferenceType == imagenReferenceMask {
				if refImage.MaskImageConfig != nil {
					image.MaskMode = refImage.MaskImageConfig.MaskMode
					if len(refImage.MaskImageConfig.MaskClasses) > 0 || refImage.MaskImageConfig.Dilation != nil {
						if encoded, err := sonic.Marshal(refImage.MaskImageConfig); err == nil {
							if image.Extras == nil {
								image.Extras = map[string]json.RawMessage{}
							}
							image.Extras["maskImageConfig"] = encoded
						}
					}
				}
				if refImage.ReferenceImage != nil {
					ref, err := refFromImagen(*refImage.ReferenceImage)
					if err != nil {
						return err
					}
					image.Mask = &ref
				}
				continue
			}
			if refImage.ReferenceImage == nil {
				continue
			}
			ref, err := refFromImagen(*refImage.ReferenceImage)
			if err != nil {
				return err
			}
			image.Sources = append(image.Sources, ref)
		}
	}
	req.Operation = operation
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
			image.OutputFormat = FormatOf(params.OutputOptions.MimeType)
			image.OutputCompression = params.OutputOptions.CompressionQuality
		}
		if params.UpscaleConfig != nil && params.UpscaleConfig.UpscaleFactor != "" {
			image.Resolution = ""
			factor, err := sonic.Marshal(params.UpscaleConfig.UpscaleFactor)
			if err != nil {
				return err
			}
			image.Extras = map[string]json.RawMessage{"upscaleFactor": factor}
		}
		for _, key := range imagenExtraParams {
			value, ok := probe.Parameters[key]
			if !ok {
				continue
			}
			encoded, err := sonic.Marshal(value)
			if err != nil {
				return err
			}
			if image.Extras == nil {
				image.Extras = map[string]json.RawMessage{}
			}
			image.Extras[key] = encoded
		}
	}
	audit := &req.Audit
	audit.Extracts = append(audit.Extracts, Extract{"endpoint.operation", "catalog." + operation}, Extract{"resource.operation_id", "catalog." + operation})
	audit.DuplicateKeys = jsonfacts.HasDuplicateObjectKeys(body)
	if strings.TrimSpace(image.Prompt) != "" {
		audit.markPresent("content.text", "$.instances[0].prompt", structure.PresenceNonEmptyString)
	}
	if len(image.Sources) > 0 {
		audit.markPresent("media.file", "$.instances[0].referenceImages", structure.PresenceNonZero)
	}
	if req.Model != "" {
		audit.markExtracted("request.model.name", "$.path.model")
	}
	return nil
}

func refFromImagen(image imagenImage) (Ref, error) {
	data := firstNonEmpty(image.BytesBase64Encoded, image.ImageBytes)
	if strings.TrimSpace(data) == "" {
		return Ref{MIMEType: firstNonEmpty(image.MimeType, "image/png"), Source: strings.TrimSpace(image.GCSURI)}, nil
	}
	return RefFromImage("", data, image.MimeType)
}

func imagenImageFromRef(ref Ref) (*imagenImage, error) {
	url, data, mediaType, err := ref.Content()
	if err != nil {
		return nil, fmt.Errorf("imagen reference image: %w", err)
	}
	if url != "" {
		if !strings.HasPrefix(url, "gs://") {
			return nil, fmt.Errorf("imagen reference image: %q is not inline data or a gs:// URI", url)
		}
		return &imagenImage{GCSURI: url, MimeType: mediaType}, nil
	}
	return &imagenImage{BytesBase64Encoded: StripDataURL(data), MimeType: mediaType}, nil
}

func (imagenCodec) encodeRequest(_ *catgen.Endpoint, req *Request, audit Auditor, wire *structure.Wire) error {
	image := req.Image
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
			return &structure.UnsupportedError{Field: "sampleCount", Reason: fmt.Sprintf("imagen sampleCount must be between 1 and 4, got %d", n)}
		}
		if n > 4 {
			audit.AuditLossy("$.image.n", fmt.Sprintf("imagen sampleCount maximum is 4; clamped %d to 4", n))
			n = 4
		}
		params.SampleCount = &n
	} else if req.ClientFormat != "" && req.ClientFormat != ClientGemini {
		one := 1
		params.SampleCount = &one
	}
	if outFmt := strings.ToLower(strings.TrimSpace(image.OutputFormat)); outFmt != "" || image.OutputCompression != nil {
		mt := FormatMediaType(outFmt)
		switch mt {
		case "image/png":
			params.OutputOptions = &imagenOutputOptions{MimeType: mt}
			if image.OutputCompression != nil {
				audit.AuditLossy("$.image.output_compression", "imagen compressionQuality applies only to image/jpeg")
			}
		case "image/jpeg":
			params.OutputOptions = &imagenOutputOptions{MimeType: mt, CompressionQuality: image.OutputCompression}
		case "":
			if image.OutputCompression != nil {
				params.OutputOptions = &imagenOutputOptions{MimeType: "image/jpeg", CompressionQuality: image.OutputCompression}
			}
		default:
			audit.AuditLossy("$.image.output_format", "imagen outputOptions.mimeType supports only image/png or image/jpeg; "+outFmt+" was omitted")
		}
	}
	if err := applyImagenExtras(params, image.Extras); err != nil {
		return err
	}
	if params.Seed != nil {
		if *params.Seed < 1 || *params.Seed > 2147483647 {
			clamped := min(int64(2147483647), max(int64(1), *params.Seed))
			audit.AuditLossy("$.image.seed", fmt.Sprintf("imagen seed range is [1, 2147483647]; clamped %d to %d", *params.Seed, clamped))
			params.Seed = &clamped
		}
		if params.AddWatermark == nil {
			noWatermark := false
			params.AddWatermark = &noWatermark
		} else if *params.AddWatermark {
			params.Seed = nil
			audit.AuditLossy("$.image.seed", "imagen requires addWatermark=false when seed is set; seed omitted because watermark=true")
		}
	}
	instance := imagenPredictInstance{Prompt: strings.TrimSpace(image.Prompt)}
	operation := req.Operation
	if operation == OperationGenerate && len(image.Sources) > 0 {
		operation = OperationEdit
	}
	switch operation {
	case OperationUpscale:
		if len(image.Sources) != 1 {
			return fmt.Errorf("encode imagen upscale: needs exactly one source image, got %d", len(image.Sources))
		}
		src, err := imagenImageFromRef(image.Sources[0])
		if err != nil {
			return err
		}
		factor, err := imagenUpscaleFactor(image)
		if err != nil {
			return err
		}
		instance.Image = src
		params.Mode = "upscale"
		if params.UpscaleConfig == nil {
			params.UpscaleConfig = &imagenUpscaleConfig{}
		}
		params.UpscaleConfig.UpscaleFactor = factor
	case OperationEdit:
		if len(image.Sources) == 0 {
			return errors.New("encode imagen edit: no source image")
		}
		src, err := imagenImageFromRef(image.Sources[0])
		if err != nil {
			return err
		}
		instance.ReferenceImages = append(instance.ReferenceImages, imagenReferenceImage{ReferenceImage: src, ReferenceID: 1, ReferenceType: imagenReferenceRaw})
		if len(image.Sources) > 1 {
			audit.AuditLossy("$.image.image", fmt.Sprintf("imagen edits one raw reference image; dropped %d more", len(image.Sources)-1))
		}
		params.EditMode = image.EditMode
		autoMask := image.Mask == nil && strings.TrimSpace(image.MaskMode) != "" && image.MaskMode != imagenMaskUserProvided
		if image.Mask != nil || autoMask {
			var mask *imagenImage
			if image.Mask != nil {
				var err error
				mask, err = imagenImageFromRef(*image.Mask)
				if err != nil {
					return err
				}
			}
			maskCfg := &imagenMaskImageConfig{MaskMode: firstNonEmpty(image.MaskMode, imagenMaskUserProvided)}
			if rawCfg, ok := image.Extras["maskImageConfig"]; ok && len(rawCfg) > 0 {
				_ = sonic.Unmarshal(rawCfg, maskCfg)
				maskCfg.MaskMode = firstNonEmpty(image.MaskMode, maskCfg.MaskMode, imagenMaskUserProvided)
			}
			instance.ReferenceImages = append(instance.ReferenceImages, imagenReferenceImage{
				ReferenceImage:  mask,
				ReferenceID:     2,
				ReferenceType:   imagenReferenceMask,
				MaskImageConfig: maskCfg,
			})
			params.EditMode = firstNonEmpty(params.EditMode, imagenEditInpaint)
		}
		fallthrough
	default:
		if instance.Prompt == "" && operation == OperationGenerate {
			return errors.New("encode imagen predict: missing prompt")
		}
		ar := strings.TrimSpace(image.AspectRatio)
		w, h, sized := ParseSize(image.Size)
		if ar != "" {
			if slices.Contains(ImagenAspectRatios, ar) {
				params.AspectRatio = ar
			} else if rw, rh, ok := ParseAspectRatio(ar); ok {
				params.AspectRatio = NearestAspectRatio(rw, rh, ImagenAspectRatios)
				audit.AuditLossy("$.image.aspect_ratio", fmt.Sprintf("imagen aspect_ratio %s mapped to %s", ar, params.AspectRatio))
			} else {
				audit.AuditLossy("$.image.aspect_ratio", "imagen unsupported aspect_ratio "+ar+" was omitted")
			}
		} else if sized {
			params.AspectRatio = NearestAspectRatio(w, h, ImagenAspectRatios)
		}
		res := strings.TrimSpace(image.Resolution)
		if res == "" && sized {
			res = ResolutionFor(max(w, h))
		}
		if res != "" {
			ml := strings.ToLower(strings.TrimSpace(req.Model))
			rejectsSize := operation != OperationGenerate || strings.Contains(ml, "imagen-3") || strings.Contains(ml, "fast") || strings.Contains(ml, "capability")
			if rejectsSize {
				if strings.TrimSpace(image.Resolution) != "" {
					audit.AuditLossy("$.image.resolution", "target imagen operation or model does not accept sampleImageSize")
				}
			} else {
				switch strings.ToUpper(res) {
				case "1K", "2K":
					params.SampleImageSize = strings.ToUpper(res)
				case "0.5K":
					params.SampleImageSize = "1K"
					audit.AuditLossy("$.image.resolution", "imagen minimum sampleImageSize is 1K; upgraded 0.5K to 1K")
				case "3K", "4K", "8K":
					params.SampleImageSize = "2K"
					audit.AuditLossy("$.image.resolution", "imagen maximum sampleImageSize is 2K; clamped "+res+" to 2K")
				default:
					audit.AuditLossy("$.image.resolution", "imagen unsupported sampleImageSize "+res+" was omitted")
				}
			}
		}
	}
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
			audit.AuditLossy("$.image."+d.name, "imagen predict has no "+d.name)
		}
	}
	data, err := sonic.Marshal(imagenPredictRequest{Instances: []imagenPredictInstance{instance}, Parameters: params})
	if err != nil {
		return err
	}
	wire.Body = data
	wire.Header.Set("Content-Type", "application/json")
	return nil
}

func imagenUpscaleFactor(image *Params) (string, error) {
	if raw, ok := image.Extras["upscaleFactor"]; ok {
		var factor string
		if err := sonic.Unmarshal(raw, &factor); err != nil {
			return "", fmt.Errorf("imagen upscaleFactor: %w", err)
		}
		return factor, nil
	}
	target := ResolutionLongEdge(image.Resolution)
	if target == 0 {
		return "x2", nil
	}
	data, err := image.Sources[0].Bytes()
	if err != nil {
		return "", fmt.Errorf("imagen upscale: measure source image for resolution %s: %w", image.Resolution, err)
	}
	w, h, ok := DecodeBytesDimensions(data)
	if !ok {
		return "", errors.New("imagen upscale: source image is not a decodable image")
	}
	for _, factor := range []int64{2, 3, 4} {
		if max(w, h)*factor >= target {
			return "x" + strconv.FormatInt(factor, 10), nil
		}
	}
	return "x4", nil
}

func applyImagenExtras(params *imagenParameters, extras map[string]json.RawMessage) error {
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

func (imagenCodec) decodeResponse(ep *catgen.Endpoint, body []byte, _ http.Header) (*Response, error) {
	var raw imagenPredictResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode imagen predict response: %w", err)
	}
	resp := &Response{Operation: ep.Operation}
	firstFilteredReason := ""
	for i, pred := range raw.Predictions {
		data := firstNonEmpty(pred.BytesBase64Encoded, pred.ImageBytes)
		gcsURI := strings.TrimSpace(pred.GCSURI)
		if pred.RaiFilteredReason != "" && data == "" && gcsURI == "" {
			if firstFilteredReason == "" {
				firstFilteredReason = pred.RaiFilteredReason
			}
			resp.Audit = append(resp.Audit, AuditEntry{Kind: AuditLossy, WirePath: fmt.Sprintf("$.predictions[%d].raiFilteredReason", i), WireName: "raiFilteredReason", Reason: pred.RaiFilteredReason})
			continue
		}
		if strings.TrimSpace(data) == "" && gcsURI == "" {
			continue
		}
		image := Image{RevisedPrompt: pred.Prompt}
		if data != "" {
			image.Data = data
			image.MediaType = MediaType(FormatOf(pred.MimeType), data)
			if w, h, ok := DecodeDimensions(data); ok {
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
		image.OutputFormat = FormatOf(image.MediaType)
		resp.Content = append(resp.Content, Content{Image: &image})
		resp.Usage.AddOutput(OutputFact{Count: 1, Width: int64(image.Width), Height: int64(image.Height)})
	}
	if len(resp.Content) == 0 && firstFilteredReason != "" {
		return nil, &UpstreamError{Reason: "vertex imagen blocked all predictions: " + firstFilteredReason}
	}
	resp.Extracts = []Extract{{"response.image.predictions", "$.predictions"}}
	return resp, nil
}

func (imagenCodec) encodeResponse(_ *catgen.Endpoint, resp *Response) ([]byte, string, error) {
	raw := imagenPredictResponse{Predictions: []imagenPrediction{}}
	sawExternalURL := false
	for _, image := range resp.Images() {
		pred := imagenPrediction{Prompt: image.RevisedPrompt}
		pred.MimeType = firstNonEmpty(image.MediaType, "image/png")
		url := strings.TrimSpace(image.URL)
		switch {
		case strings.TrimSpace(image.Data) != "":
			pred.BytesBase64Encoded = StripDataURL(image.Data)
		case strings.HasPrefix(url, "data:"):
			pred.BytesBase64Encoded = StripDataURL(url)
		case strings.HasPrefix(url, "gs://"):
			pred.GCSURI = url
		default:
			sawExternalURL = true
			continue
		}
		raw.Predictions = append(raw.Predictions, pred)
	}
	if len(raw.Predictions) == 0 && sawExternalURL {
		return nil, "", unprocessable("vertex imagen clients receive inline image bytes or gs:// URIs; the upstream returned an image address only")
	}
	data, err := sonic.Marshal(raw)
	return data, "", err
}
