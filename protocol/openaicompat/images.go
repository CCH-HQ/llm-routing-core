package openaicompat

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/internal/svgutil"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
)

const (
	operationImageGenerate  = "image.generate"
	operationImageEdit      = "image.edit"
	operationImageVariation = "image.variation"
)

func isImageOperationID(operationID string) bool {
	switch strings.TrimSpace(operationID) {
	case operationImageGenerate, operationImageEdit, operationImageVariation:
		return true
	}
	return false
}

func imageOperationForPath(path string) string {
	switch {
	case strings.Contains(path, "/images/variations"):
		return operationImageVariation
	case strings.Contains(path, "/images/edits"):
		return operationImageEdit
	}
	return operationImageGenerate
}

func imageVerbForOperation(operationID string) string {
	switch operationID {
	case operationImageEdit:
		return canonical.ImageVerbEdit
	case operationImageVariation:
		return canonical.ImageVerbVariation
	}
	return canonical.ImageVerbGenerate
}

type oaiImageSVG struct {
	Model string `json:"model,omitempty"`
}

type oaiImageRequest struct {
	Model             string          `json:"model,omitempty"`
	Prompt            string          `json:"prompt,omitempty"`
	Image             json.RawMessage `json:"image,omitempty"`
	Images            json.RawMessage `json:"images,omitempty"`
	Mask              json.RawMessage `json:"mask,omitempty"`
	Stream            bool            `json:"stream,omitempty"`
	N                 *int            `json:"n,omitempty"`
	Size              string          `json:"size,omitempty"`
	Quality           string          `json:"quality,omitempty"`
	Style             string          `json:"style,omitempty"`
	Background        string          `json:"background,omitempty"`
	OutputFormat      string          `json:"output_format,omitempty"`
	OutputCompression *int            `json:"output_compression,omitempty"`
	ResponseFormat    string          `json:"response_format,omitempty"`
	Moderation        string          `json:"moderation,omitempty"`
	InputFidelity     string          `json:"input_fidelity,omitempty"`
	PartialImages     *int            `json:"partial_images,omitempty"`
	User              string          `json:"user,omitempty"`
	SafetyIdentifier  string          `json:"safety_identifier,omitempty"`
	Complexity        string          `json:"complexity,omitempty"`
	FrameCount        *int            `json:"frame_count,omitempty"`
	FrameDurationMs   *int            `json:"frame_duration_ms,omitempty"`
	SVG               *oaiImageSVG    `json:"svg,omitempty"`
}

var knownOpenAIImageRequestKeys = map[string]bool{
	"model": true, "prompt": true, "image": true, "images": true, "mask": true, "stream": true, "n": true,
	"size": true, "quality": true, "style": true, "background": true, "output_format": true,
	"output_compression": true, "response_format": true, "moderation": true, "input_fidelity": true,
	"partial_images": true, "user": true, "safety_identifier": true,
	"complexity": true, "frame_count": true, "frame_duration_ms": true, "svg": true,
}

type parsedOAIImageRequest struct {
	Raw            oaiImageRequest
	Probe          map[string]json.RawMessage
	Images         []canonical.MediaRef
	Mask           *canonical.MediaRef
	ProviderFields map[string]any
	Unknown        map[string]json.RawMessage
	Multipart      bool
}

func (a *Adapter) decodeImageRequest(body []byte, headers http.Header, path string) (*canonical.Request, error) {
	if ep, ok := isXAIImageEndpoint(a.endpoint); ok {
		return decodeXAIImageRequest(ep, body, headers)
	}
	operationID := imageOperationForPath(path)
	parsed, err := parseOpenAIImageRequest(body, headers)
	if err != nil {
		return nil, err
	}
	raw := parsed.Raw
	user := raw.User
	var extras canonical.Extras
	if strings.TrimSpace(raw.SafetyIdentifier) != "" {
		user = raw.SafetyIdentifier
		extras = canonical.Extras{"safety_identifier": json.RawMessage("true")}
		if strings.TrimSpace(raw.User) != "" {
			if rawUser, err := json.Marshal(raw.User); err == nil {
				extras["user"] = rawUser
			}
		}
	}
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
		Stream:               raw.Stream,
		Image: &canonical.ImageRequest{
			Verb:              imageVerbForOperation(operationID),
			Prompt:            raw.Prompt,
			N:                 raw.N,
			Size:              raw.Size,
			Quality:           raw.Quality,
			Style:             raw.Style,
			ResponseFormat:    raw.ResponseFormat,
			Background:        raw.Background,
			OutputFormat:      raw.OutputFormat,
			OutputCompression: raw.OutputCompression,
			Moderation:        raw.Moderation,
			User:              user,
			InputFidelity:     raw.InputFidelity,
			PartialImages:     raw.PartialImages,
			Complexity:        raw.Complexity,
			FrameCount:        raw.FrameCount,
			FrameDurationMs:   raw.FrameDurationMs,
			SVGModel:          oaiImageSVGModel(raw.SVG),
			SourceImages:      parsed.Images,
			Mask:              parsed.Mask,
			Extras:            extras,
		},
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	req.Resource.OperationID = operationID
	req.MarkExtracted("endpoint.operation", "catalog."+operationID)
	req.MarkExtracted("resource.operation_id", "catalog."+operationID)
	jsonfacts.ApplyDuplicateKeyFacts(req, body)

	content := make([]canonical.ContentBlock, 0, 1+len(parsed.Images))
	if strings.TrimSpace(raw.Prompt) != "" {
		content = append(content, canonical.ContentBlock{Type: canonical.ContentTypeText, Text: raw.Prompt})
	}
	for _, ref := range parsed.Images {
		if len(ref.Inline) == 0 && !canonical.IsRemoteImageURL(ref.SourcePath) {
			continue
		}
		image, err := ref.ImageContent()
		if err != nil {
			return nil, fmt.Errorf("openai image reference: %w", err)
		}
		content = append(content, canonical.ContentBlock{Type: canonical.ContentTypeImage, Image: &image})
	}
	if len(content) > 0 {
		req.Messages = []canonical.Message{{Role: canonical.RoleUser, Content: content}}
	}

	if parsed.Multipart {
		markImageMultipartPresence(req, parsed)
	} else {
		jsonfacts.MarkRequestMappings(req, parsed.Probe, "$", []jsonfacts.RequestMapping{
			{Key: "model", Mapping: "request.model.name"},
			{Key: "stream", Mapping: "stream.enabled"},
			{Key: "prompt", Mapping: "content.text"},
			{Key: "image", Mapping: "media.file"},
			{Key: "images", Mapping: "media.file"},
			{Key: "mask", Mapping: "media.file"},
		})
	}
	for key, value := range parsed.ProviderFields {
		req.ProviderScopedFields[key] = value
	}
	jsonfacts.AddUnknownFields(req, imageUnknownSpecs(parsed.Unknown))
	return req, nil
}

func markImageMultipartPresence(req *canonical.Request, parsed parsedOAIImageRequest) {
	raw := parsed.Raw
	if raw.Model != "" {
		req.MarkPresentValue("request.model.name", "$multipart.model", raw.Model)
	}
	if raw.Prompt != "" {
		req.MarkPresentValue("content.text", "$multipart.prompt", raw.Prompt)
	}
	if len(parsed.Images) > 0 {
		req.MarkPresentValue("media.file", "$multipart.image", len(parsed.Images))
	}
	if parsed.Mask != nil {
		req.MarkPresentValue("media.file", "$multipart.mask", "mask")
	}
}

func parseOpenAIImageRequest(body []byte, headers http.Header) (parsedOAIImageRequest, error) {
	if strings.HasPrefix(strings.ToLower(headers.Get("Content-Type")), "multipart/") {
		return parseOpenAIImageMultipart(body, headers)
	}
	if err := structure.CheckUTF8("request body", body); err != nil {
		return parsedOAIImageRequest{}, err
	}
	if err := structure.CheckJSON("request body", body); err != nil {
		return parsedOAIImageRequest{}, err
	}
	var raw oaiImageRequest
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return parsedOAIImageRequest{}, fmt.Errorf("openai image decode: %w", err)
	}
	var probe map[string]json.RawMessage
	if err := sonic.Unmarshal(body, &probe); err != nil {
		return parsedOAIImageRequest{}, fmt.Errorf("openai image decode: %w", err)
	}
	parsed := parsedOAIImageRequest{Raw: raw, Probe: probe, ProviderFields: map[string]any{}, Unknown: map[string]json.RawMessage{}}
	for key, value := range probe {
		if !knownOpenAIImageRequestKeys[key] {
			parsed.Unknown[key] = value
		}
	}
	images, err := imageRefsFromJSON(raw.Image)
	if err != nil {
		return parsedOAIImageRequest{}, err
	}
	more, err := imageRefsFromJSON(raw.Images)
	if err != nil {
		return parsedOAIImageRequest{}, err
	}
	parsed.Images = append(images, more...)
	masks, err := imageRefsFromJSON(raw.Mask)
	if err != nil {
		return parsedOAIImageRequest{}, err
	}
	if len(masks) > 0 {
		parsed.Mask = &masks[0]
	}
	return parsed, nil
}

func imageRefsFromJSON(raw json.RawMessage) ([]canonical.MediaRef, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var value any
	if err := sonic.Unmarshal(raw, &value); err != nil {
		return nil, fmt.Errorf("openai image reference: %w", err)
	}
	return imageRefsFromValue(value)
}

func imageRefsFromValue(value any) ([]canonical.MediaRef, error) {
	switch v := value.(type) {
	case string:
		if strings.TrimSpace(v) == "" {
			return nil, nil
		}
		ref, err := canonical.MediaRefFromImage(canonical.ImageContent{Data: v})
		if err != nil {
			return nil, err
		}
		return []canonical.MediaRef{ref}, nil
	case []any:
		var out []canonical.MediaRef
		for _, item := range v {
			refs, err := imageRefsFromValue(item)
			if err != nil {
				return nil, err
			}
			out = append(out, refs...)
		}
		return out, nil
	case map[string]any:
		_, hasImageURL := v["image_url"]
		_, hasDirectURL := v["url"]
		if (hasImageURL || hasDirectURL) && v["file_id"] != nil {

			return nil, errors.New("openai image reference: provide exactly one of image_url or file_id")
		}
		if id, ok := v["file_id"].(string); ok && strings.TrimSpace(id) != "" {
			return []canonical.MediaRef{{Kind: canonical.MediaKindImage, SourcePath: strings.TrimSpace(id)}}, nil
		}
		if url, ok := v["image_url"].(string); ok {
			return imageRefsFromValue(url)
		}
		if url, ok := v["url"].(string); ok {
			return imageRefsFromValue(url)
		}
	}
	return nil, fmt.Errorf("openai image reference: unsupported value %T", value)
}

func imageUnknownSpecs(fields map[string]json.RawMessage) []jsonfacts.UnknownSpec {
	out := make([]jsonfacts.UnknownSpec, 0, len(fields))
	for key, raw := range fields {
		out = append(out, jsonfacts.UnknownSpec{
			WireLocation: "json_body",
			WirePath:     "$." + key,
			WireName:     key,
			Reason:       "sdk_unknown",
			Value:        jsonfacts.DecodeRawValue(raw),
		})
	}
	return out
}

func parseOpenAIImageMultipart(body []byte, headers http.Header) (parsedOAIImageRequest, error) {
	_, params, err := mime.ParseMediaType(headers.Get("Content-Type"))
	if err != nil {
		return parsedOAIImageRequest{}, fmt.Errorf("openai image multipart content type: %w", err)
	}
	boundary := params["boundary"]
	if boundary == "" {
		return parsedOAIImageRequest{}, errors.New("openai image multipart missing boundary")
	}
	reader := multipart.NewReader(bytes.NewReader(body), boundary)
	parsed := parsedOAIImageRequest{ProviderFields: map[string]any{}, Multipart: true}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return parsedOAIImageRequest{}, fmt.Errorf("openai image multipart part: %w", err)
		}
		name := part.FormName()
		if name == "" {
			continue
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return parsedOAIImageRequest{}, fmt.Errorf("openai image multipart read %s: %w", name, err)
		}
		text := ""
		if part.FileName() == "" {
			text = string(data)
		}
		if err := structure.CheckFormUTF8("request body", name, part.FileName(), part.Header.Get("Content-Type"), text); err != nil {
			return parsedOAIImageRequest{}, err
		}
		if part.FileName() != "" {
			ref := canonical.MediaRef{
				Kind:      canonical.MediaKindImage,
				MIMEType:  openAIImageMultipartMediaType(part, data),
				Filename:  part.FileName(),
				SizeBytes: int64(len(data)),
				Inline:    data,
			}
			switch {
			case name == "mask":
				parsed.Mask = &ref
			case name == "image" || strings.HasPrefix(name, "image["):
				parsed.Images = append(parsed.Images, ref)
			default:
				parsed.ProviderFields["provider.openai.multipart."+name] = map[string]any{
					"filename":     part.FileName(),
					"content_type": part.Header.Get("Content-Type"),
					"bytes":        len(data),
				}
			}
			continue
		}
		if err := applyImageFormField(&parsed, name, strings.TrimSpace(string(data))); err != nil {
			return parsedOAIImageRequest{}, err
		}
	}
	return parsed, nil
}

func applyImageFormField(parsed *parsedOAIImageRequest, name, value string) error {
	raw := &parsed.Raw
	intField := func() (*int, error) {
		n, err := strconv.Atoi(value)
		if err != nil {
			return nil, fmt.Errorf("openai image multipart field %s: %w", name, err)
		}
		return &n, nil
	}
	var err error
	switch name {
	case "model":
		raw.Model = value
	case "prompt":
		raw.Prompt = value
	case "stream":
		raw.Stream, err = strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("openai image multipart field stream: %w", err)
		}
	case "n":
		raw.N, err = intField()
	case "size":
		raw.Size = value
	case "quality":
		raw.Quality = value
	case "style":
		raw.Style = value
	case "background":
		raw.Background = value
	case "output_format":
		raw.OutputFormat = value
	case "output_compression":
		raw.OutputCompression, err = intField()
	case "response_format":
		raw.ResponseFormat = value
	case "moderation":
		raw.Moderation = value
	case "input_fidelity":
		raw.InputFidelity = value
	case "partial_images":
		raw.PartialImages, err = intField()
	case "user":
		raw.User = value
	case "safety_identifier":
		raw.SafetyIdentifier = value
	case "complexity":
		raw.Complexity = value
	case "frame_count":
		raw.FrameCount, err = intField()
	case "frame_duration_ms":
		raw.FrameDurationMs, err = intField()
	case "svg":
		if strings.TrimSpace(value) != "" {
			var cfg oaiImageSVG
			if jsonErr := sonic.Unmarshal([]byte(value), &cfg); jsonErr == nil {
				raw.SVG = &cfg
			} else {
				raw.SVG = &oaiImageSVG{Model: value}
			}
		}
	case "svg[model]", "svg.model":
		if strings.TrimSpace(value) != "" {
			raw.SVG = &oaiImageSVG{Model: value}
		}
	default:
		parsed.ProviderFields["provider.openai.multipart."+name] = value
	}
	return err
}

func oaiImageSVGModel(cfg *oaiImageSVG) string {
	if cfg == nil {
		return ""
	}
	return cfg.Model
}

func openAIImageMultipartMediaType(part *multipart.Part, data []byte) string {
	if mediaType := strings.TrimSpace(part.Header.Get("Content-Type")); strings.HasPrefix(mediaType, "image/") {
		return mediaType
	}
	if ext := strings.ToLower(filepath.Ext(part.FileName())); ext != "" {
		if ext == ".svg" {
			return "image/svg+xml"
		}
		if inferred := mime.TypeByExtension(ext); strings.HasPrefix(inferred, "image/") {
			return inferred
		}
	}
	if svgutil.IsSVG(data) {
		return "image/svg+xml"
	}
	if sniffed := http.DetectContentType(data); strings.HasPrefix(sniffed, "image/") {
		return sniffed
	}
	return "image/png"
}

func shouldEncodeOpenAIImageRequest(req *canonical.Request) bool {
	return req != nil && (isImageOperationID(req.OperationID) || req.InboundEndpointType == "image")
}

func outboundImageOperation(req *canonical.Request) string {
	if req.OperationID == operationImageVariation {
		return operationImageVariation
	}
	if req.OperationID == operationImageEdit || (req.Image != nil && (len(req.Image.SourceImages) > 0 || req.Image.Mask != nil)) {
		return operationImageEdit
	}
	return operationImageGenerate
}

func imagePrompt(req *canonical.Request) string {
	if req.Image != nil && strings.TrimSpace(req.Image.Prompt) != "" {
		return strings.TrimSpace(req.Image.Prompt)
	}
	parts := make([]string, 0, 4)
	for _, msg := range req.Messages {
		for _, block := range msg.Content {
			if block.Type == canonical.ContentTypeText && strings.TrimSpace(block.Text) != "" {
				parts = append(parts, strings.TrimSpace(block.Text))
			}
		}
	}
	return strings.Join(parts, "\n")
}

func encodeOpenAIImageRequest(endpointKey string, req *canonical.Request) ([]byte, error) {
	if req.Image == nil {
		req.Image = &canonical.ImageRequest{}
	}
	if ep, ok := isXAIImageEndpoint(endpointKey); ok {
		return encodeXAIImageRequest(ep, req)
	}
	ep, _ := catalog.EndpointByID(endpointKey)
	azureDated := ep != nil && ep.Provider == "azure" && ep.Variant == "dated"
	outFmt := strings.ToLower(strings.TrimSpace(req.Image.OutputFormat))
	op := outboundImageOperation(req)
	if azureDated {
		if req.Stream {
			return nil, &structure.UnsupportedError{Field: "stream", Reason: "Azure OpenAI deployment-path image endpoints do not support streaming; use the v1 image endpoint"}
		}
		if req.Image.PartialImages != nil {
			return nil, &structure.UnsupportedError{Field: "partial_images", Reason: "Azure OpenAI deployment-path image endpoints do not support partial_images; use the v1 image endpoint"}
		}
		if outFmt == "webp" || outFmt == "gif" || outFmt == "svg" {
			return nil, &structure.UnsupportedError{Field: "output_format", Reason: "Azure OpenAI deployment-path image endpoints only accept png or jpeg output_format"}
		}
		if strings.TrimSpace(req.Image.Moderation) != "" {
			req.AddFieldAudit(canonical.FieldAuditEntry{
				Direction:     "request",
				SDKType:       "openai",
				RequestFormat: "OpenAI Compatible",
				EndpointType:  "image",
				Operation:     op,
				WireLocation:  "json_body",
				WirePath:      "$.image.moderation",
				WireName:      "moderation",
				Kind:          "lossy",
				Reason:        "azure deployment-path images api does not declare moderation",
			})
		}
		if strings.TrimSpace(req.Image.Complexity) != "" {
			req.AddFieldAudit(canonical.FieldAuditEntry{
				Direction:     "request",
				SDKType:       "openai",
				RequestFormat: "OpenAI Compatible",
				EndpointType:  "image",
				Operation:     op,
				WireLocation:  "json_body",
				WirePath:      "$.image.complexity",
				WireName:      "complexity",
				Kind:          "lossy",
				Reason:        "azure deployment-path images api does not declare complexity",
			})
		}
		if len(req.Image.Extras["safety_identifier"]) > 0 && len(req.Image.Extras["user"]) > 0 && req.ClientFormat == canonical.FormatOpenAI {
			req.AddFieldAudit(canonical.FieldAuditEntry{
				Direction:     "request",
				SDKType:       "openai",
				RequestFormat: "OpenAI Compatible",
				EndpointType:  "image",
				Operation:     op,
				WireLocation:  "json_body",
				WirePath:      "$.image.safety_identifier",
				WireName:      "safety_identifier",
				Kind:          "lossy",
				Reason:        "azure deployment-path images api does not declare safety_identifier",
			})
		}
	}
	if (outFmt == "gif" || outFmt == "svg") && op != operationImageGenerate {
		return nil, &structure.UnsupportedError{Field: "output_format", Reason: "openai images api supports output_format=" + outFmt + " only for generation (not edits or variations)"}
	}
	recordOpenAIImageLossy(req, azureDated)
	switch op {
	case operationImageVariation:
		return encodeOpenAIImageMultipart(req, operationImageVariation, !azureDated)
	case operationImageEdit:
		if imageRefsReadable(req.Image) {
			return encodeOpenAIImageMultipart(req, operationImageEdit, !azureDated)
		}
		if ep != nil && ep.RequestBodyKind == catgen.EndpointRequestBodyKindMultipart {
			return nil, &structure.UnsupportedError{Field: "image", Reason: ep.Key + " requires uploaded image bytes (multipart/form-data)"}
		}
		return encodeOpenAIImageEditJSON(req)
	}
	body := map[string]any{"prompt": imagePrompt(req)}
	if !azureDated {
		body["model"] = req.Model
	}
	for key, value := range openAIImageOptions(req, operationImageGenerate, azureDated) {
		if azureDated && (key == "moderation" || key == "stream" || key == "partial_images" || key == "complexity") {
			continue
		}
		body[key] = value
	}

	if endpointKey == "together.image.generate" && body["response_format"] == "b64_json" {
		body["response_format"] = "base64"
	}
	return jsonfacts.Encode.Marshal(body)
}

func imageRefsReadable(image *canonical.ImageRequest) bool {
	refs := image.SourceImages
	if image.Mask != nil {
		refs = append(append([]canonical.MediaRef(nil), refs...), *image.Mask)
	}
	for _, ref := range refs {
		if len(ref.Inline) == 0 && (ref.BodyRef == nil || ref.BodyRef.SpoolPath == "") {
			return false
		}
	}
	return true
}

var openAIImageOptionKeys = map[string][]string{
	operationImageGenerate:  {"stream", "n", "size", "quality", "style", "background", "output_format", "output_compression", "response_format", "moderation", "partial_images", "user", "safety_identifier", "complexity", "frame_count", "frame_duration_ms", "svg"},
	operationImageEdit:      {"stream", "n", "size", "quality", "background", "output_format", "output_compression", "response_format", "moderation", "input_fidelity", "partial_images", "user", "safety_identifier", "complexity"},
	operationImageVariation: {"n", "size", "response_format", "user", "safety_identifier"},
}

func normalizeOpenAIGIFFrameCount(n int) (int, bool) {
	if n < 2 {
		return 2, true
	}
	if n > 16 {
		return 16, true
	}
	return n, false
}

func normalizeOpenAIGIFFrameDurationMs(ms int) (int, bool) {
	clamped := ms
	if clamped < 20 {
		clamped = 20
	} else if clamped > 2000 {
		clamped = 2000
	}
	rounded := ((clamped + 5) / 10) * 10
	if rounded < 20 {
		rounded = 20
	} else if rounded > 2000 {
		rounded = 2000
	}
	return rounded, rounded != ms
}

func addOpenAIImageLossy(req *canonical.Request, op, name, reason string) {
	req.AddFieldAudit(canonical.FieldAuditEntry{
		Direction:     "request",
		SDKType:       "openai",
		RequestFormat: "OpenAI Compatible",
		EndpointType:  "image",
		Operation:     op,
		WireLocation:  "json_body",
		WirePath:      "$.image." + name,
		WireName:      name,
		Kind:          "lossy",
		Reason:        reason,
	})
}

func openAIImageOptions(req *canonical.Request, operationID string, azureDated bool) map[string]any {
	image := req.Image
	all := map[string]any{}
	outFmt := strings.ToLower(strings.TrimSpace(image.OutputFormat))
	isGIF := outFmt == "gif"
	isSVG := outFmt == "svg"

	if isGIF || isSVG {
		if req.Stream {
			addOpenAIImageLossy(req, operationID, "stream", "openai images api does not support stream with output_format="+outFmt)
		}
		if image.PartialImages != nil {
			addOpenAIImageLossy(req, operationID, "partial_images", "openai images api does not support partial_images with output_format="+outFmt)
		}
		if image.OutputCompression != nil {
			addOpenAIImageLossy(req, operationID, "output_compression", "openai images api does not support output_compression with output_format="+outFmt)
		}
	} else {
		if req.Stream || req.Presence.ContainsKind("stream.enabled", canonical.PresenceKindFalse) {
			all["stream"] = req.Stream
		}
		if image.OutputCompression != nil {
			all["output_compression"] = *image.OutputCompression
		}
		if image.PartialImages != nil {
			all["partial_images"] = *image.PartialImages
		}
	}

	if image.N != nil {
		if isSVG && *image.N != 1 {
			all["n"] = 1
			addOpenAIImageLossy(req, operationID, "n", "openai images api requires n=1 for output_format=svg")
		} else {
			all["n"] = *image.N
		}
	}
	if size := openAIImageSize(req.Model, image); size != "" {
		all["size"] = size
	}
	setString := func(key, value string) {
		if strings.TrimSpace(value) != "" {
			all[key] = strings.TrimSpace(value)
		}
	}
	setString("quality", image.Quality)
	if !isGPTImageModel(req.Model) && !isDallE2Model(req.Model) {
		setString("style", image.Style)
	}
	bg := strings.ToLower(strings.TrimSpace(image.Background))
	if bg == "transparent" && (outFmt == "jpeg" || outFmt == "jpg" || outFmt == "gif") {
		addOpenAIImageLossy(req, operationID, "background", "openai images api only supports background=transparent with png or webp output_format")
	} else {
		setString("background", image.Background)
	}
	setString("output_format", image.OutputFormat)
	setString("moderation", image.Moderation)
	setString("input_fidelity", image.InputFidelity)
	if !azureDated {
		setString("complexity", image.Complexity)
	}

	if isGIF {
		if image.FrameCount != nil {
			fc, adjusted := normalizeOpenAIGIFFrameCount(*image.FrameCount)
			all["frame_count"] = fc
			if adjusted {
				addOpenAIImageLossy(req, operationID, "frame_count", "openai gif frame_count clamped to 2..16")
			}
		}
		if image.FrameDurationMs != nil {
			fd, adjusted := normalizeOpenAIGIFFrameDurationMs(*image.FrameDurationMs)
			all["frame_duration_ms"] = fd
			if adjusted {
				addOpenAIImageLossy(req, operationID, "frame_duration_ms", "openai gif frame_duration_ms clamped to 20..2000 and rounded to 10ms increments")
			}
		}
	} else {
		if image.FrameCount != nil {
			addOpenAIImageLossy(req, operationID, "frame_count", "openai images api frame_count applies only when output_format=gif")
		}
		if image.FrameDurationMs != nil {
			addOpenAIImageLossy(req, operationID, "frame_duration_ms", "openai images api frame_duration_ms applies only when output_format=gif")
		}
	}

	if isSVG {
		if m := strings.TrimSpace(image.SVGModel); m != "" {
			all["svg"] = map[string]any{"model": m}
		}
	} else if strings.TrimSpace(image.SVGModel) != "" {
		addOpenAIImageLossy(req, operationID, "svg", "openai images api svg.model applies only when output_format=svg")
	}

	if len(image.Extras["safety_identifier"]) > 0 && req.ClientFormat == canonical.FormatOpenAI {
		var origUser string
		if len(image.Extras["user"]) > 0 {
			_ = json.Unmarshal(image.Extras["user"], &origUser)
		}
		if azureDated {
			if strings.TrimSpace(origUser) != "" {
				setString("user", origUser)
			} else {
				setString("user", image.User)
			}
		} else {
			setString("safety_identifier", image.User)
			setString("user", origUser)
		}
	} else {
		setString("user", image.User)
	}
	if !isGPTImageModel(req.Model) {
		responseFormat := image.ResponseFormat

		if responseFormat != "" && responseFormat != "url" {
			responseFormat = "b64_json"
		}

		openAIImagesClient := req.InboundEndpointType == "image" && req.ClientFormat == canonical.FormatOpenAI
		if responseFormat == "" && !openAIImagesClient {
			responseFormat = "b64_json"
		}
		setString("response_format", responseFormat)
	}
	out := map[string]any{}
	for _, key := range openAIImageOptionKeys[operationID] {
		if value, ok := all[key]; ok {
			out[key] = value
		}
	}
	return out
}

func isGPTImageModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.HasPrefix(m, "gpt-image-") || strings.HasPrefix(m, "chatgpt-image-")
}

func isDallE2Model(model string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "dall-e-2")
}

var openAIFixedSizes = []struct {
	prefix string
	sizes  []string
}{
	{"dall-e-2", []string{"256x256", "512x512", "1024x1024"}},
	{"dall-e-3", []string{"1024x1024", "1792x1024", "1024x1792"}},
	{"gpt-image-1", []string{"1024x1024", "1536x1024", "1024x1536"}},
	{"chatgpt-image-", []string{"1024x1024", "1536x1024", "1024x1536"}},
}

func openAIImageSize(model string, image *canonical.ImageRequest) string {
	if strings.TrimSpace(image.Size) != "" {
		return strings.TrimSpace(image.Size)
	}
	w, h := canonical.ImageRequestDimensions(image)
	if w <= 0 || h <= 0 {
		return ""
	}
	m := strings.ToLower(strings.TrimSpace(model))
	for _, family := range openAIFixedSizes {
		if strings.HasPrefix(m, family.prefix) {
			return nearestFixedSize(w, h, family.sizes)
		}
	}
	w, h = clampOpenAIFreeFormDimensions(w, h)
	return strconv.FormatInt(w, 10) + "x" + strconv.FormatInt(h, 10)
}

func clampOpenAIFreeFormDimensions(w, h int64) (int64, int64) {
	const maxEdge, step = int64(3840), int64(16)
	const minPixels, maxPixels = int64(655_360), int64(8_294_400)
	fw, fh := float64(w), float64(h)
	if fw > 3*fh {
		fw = 3 * fh
	} else if fh > 3*fw {
		fh = 3 * fw
	}
	area := fw * fh
	if area < float64(minPixels) {
		scale := math.Sqrt(float64(minPixels) / area)
		fw, fh = fw*scale, fh*scale
	} else if area > float64(maxPixels) {
		scale := math.Sqrt(float64(maxPixels) / area)
		fw, fh = fw*scale, fh*scale
	}
	if longest := max(fw, fh); longest > float64(maxEdge) {
		scale := float64(maxEdge) / longest
		fw, fh = fw*scale, fh*scale
	}
	rw := max(step, int64(math.Round(fw/float64(step)))*step)
	rh := max(step, int64(math.Round(fh/float64(step)))*step)
	for rw*rh < minPixels && max(rw, rh)+step <= maxEdge {
		if rw <= rh && (rw+step) <= 3*rh {
			rw += step
		} else {
			rh += step
		}
	}
	for rw*rh > maxPixels && min(rw, rh) > step {
		if rw >= rh {
			rw -= step
		} else {
			rh -= step
		}
	}
	switch {
	case rw > 3*rh:
		rw = 3 * rh
	case rh > 3*rw:
		rh = 3 * rw
	}
	return rw, rh
}

func nearestFixedSize(w, h int64, sizes []string) string {
	ratios := make([]string, 0, len(sizes))
	byRatio := map[string][]string{}
	for _, size := range sizes {
		sw, sh, _ := canonical.ParseImageSize(size)
		g := gcd(sw, sh)
		ratio := strconv.FormatInt(sw/g, 10) + ":" + strconv.FormatInt(sh/g, 10)
		if _, ok := byRatio[ratio]; !ok {
			ratios = append(ratios, ratio)
		}
		byRatio[ratio] = append(byRatio[ratio], size)
	}
	candidates, ok := byRatio[canonical.NearestAspectRatio(w, h, ratios)]
	if !ok || len(candidates) == 0 {
		panic("openaicompat: nearestFixedSize called without fixed sizes")
	}
	want := max(w, h)
	best := candidates[len(candidates)-1]
	for _, size := range candidates {
		sw, sh, _ := canonical.ParseImageSize(size)
		if max(sw, sh) >= want {
			return size
		}
		best = size
	}
	return best
}

func gcd(a, b int64) int64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func recordOpenAIImageLossy(req *canonical.Request, _ bool) {
	image := req.Image
	op := outboundImageOperation(req)
	jsonEdit := op == operationImageEdit && !imageRefsReadable(image)
	dropped := map[string]bool{
		"negative_prompt":        image.NegativePrompt != "",
		"seed":                   image.Seed != nil,
		"watermark":              image.Watermark != nil,
		"prompt_extend":          image.PromptExtend != nil,
		"mask_mode":              image.MaskMode != "",
		"edit_mode":              image.EditMode != "",
		"person_generation":      image.PersonGeneration != "",
		"task":                   image.Task != "",
		"layer_decomposition":    image.LayerDecomposition != nil,
		"layer_max_images":       image.LayerMaxImages != nil,
		"layer_text_recognition": image.LayerTextRecognition != nil,
		"style":                  strings.TrimSpace(image.Style) != "" && (op != operationImageGenerate || isGPTImageModel(req.Model) || isDallE2Model(req.Model)),
		"response_format":        strings.EqualFold(strings.TrimSpace(image.ResponseFormat), "url") && (isGPTImageModel(req.Model) || jsonEdit),
	}
	for _, name := range []string{"negative_prompt", "seed", "watermark", "prompt_extend", "mask_mode", "edit_mode", "person_generation", "task", "layer_decomposition", "layer_max_images", "layer_text_recognition", "style", "response_format"} {
		if !dropped[name] {
			continue
		}
		addOpenAIImageLossy(req, op, name, "openai images api target does not support "+name)
	}
}

func encodeOpenAIImageMultipart(req *canonical.Request, operationID string, writeModel bool) ([]byte, error) {
	buf := bytes.NewBuffer(nil)
	writer := multipart.NewWriter(buf)
	if writeModel {
		if err := writer.WriteField("model", req.Model); err != nil {
			return nil, err
		}
	}
	if operationID == operationImageEdit {
		if err := writer.WriteField("prompt", imagePrompt(req)); err != nil {
			return nil, err
		}
	}
	options := openAIImageOptions(req, operationID, !writeModel)
	for _, key := range openAIImageOptionKeys[operationID] {
		if !writeModel && (key == "moderation" || key == "stream" || key == "partial_images" || key == "complexity") {
			continue
		}
		value, ok := options[key]
		if !ok {
			continue
		}
		if err := writer.WriteField(key, fmt.Sprint(value)); err != nil {
			return nil, err
		}
	}
	images := req.Image.SourceImages
	if operationID == operationImageVariation && len(images) != 1 {
		return nil, fmt.Errorf("openai image variation needs exactly one source image, got %d", len(images))
	}
	field := "image"
	if operationID == operationImageEdit && len(images) > 1 {
		field = "image[]"
	}
	for i, ref := range images {
		if err := writeMultipartImage(writer, field, fmt.Sprintf("image-%d", i+1), ref); err != nil {
			return nil, err
		}
	}
	if req.Image.Mask != nil {
		if operationID == operationImageVariation {
			return nil, errors.New("openai image variation does not accept a mask")
		}
		if err := writeMultipartImage(writer, "mask", "mask", *req.Image.Mask); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	if req.ProviderScopedFields == nil {
		req.ProviderScopedFields = map[string]any{}
	}
	req.ProviderScopedFields["provider.openai.multipart_content_type"] = writer.FormDataContentType()
	return buf.Bytes(), nil
}

func writeMultipartImage(writer *multipart.Writer, fieldName, baseName string, ref canonical.MediaRef) error {
	data, err := ref.ReadBytes()
	if err != nil {
		return fmt.Errorf("openai image %s: %w", fieldName, err)
	}
	mediaType := ref.MIMEType
	if mediaType == "" {
		if svgutil.IsSVG(data) {
			mediaType = "image/svg+xml"
		} else {
			mediaType = http.DetectContentType(data)
		}
	}
	filename := ref.Filename
	if filename == "" {
		filename = baseName + extensionForMediaType(mediaType)
	}
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, fieldName, filename))
	header.Set("Content-Type", mediaType)
	part, err := writer.CreatePart(header)
	if err != nil {
		return err
	}
	_, err = part.Write(data)
	return err
}

func extensionForMediaType(mediaType string) string {
	switch canonical.ImageFormatOf(mediaType) {
	case "jpeg":
		return ".jpg"
	case "webp":
		return ".webp"
	case "gif":
		return ".gif"
	case "svg":
		return ".svg"
	}
	return ".png"
}

func encodeOpenAIImageEditJSON(req *canonical.Request) ([]byte, error) {
	body := map[string]any{"model": req.Model, "prompt": imagePrompt(req)}
	for key, value := range openAIImageOptions(req, operationImageEdit, false) {
		if key == "response_format" {
			continue
		}
		body[key] = value
	}
	images := make([]map[string]any, 0, len(req.Image.SourceImages))
	for _, ref := range req.Image.SourceImages {
		item, err := openAIImageReference(ref)
		if err != nil {
			return nil, err
		}
		images = append(images, item)
	}
	body["images"] = images
	if req.Image.Mask != nil {
		mask, err := openAIImageReference(*req.Image.Mask)
		if err != nil {
			return nil, err
		}
		body["mask"] = mask
	}
	return jsonfacts.Encode.Marshal(body)
}

func openAIImageReference(ref canonical.MediaRef) (map[string]any, error) {
	if len(ref.Inline) == 0 && ref.BodyRef == nil && !canonical.IsRemoteImageURL(ref.SourcePath) && strings.HasPrefix(ref.SourcePath, "file-") {
		return map[string]any{"file_id": ref.SourcePath}, nil
	}
	ic, err := ref.ImageContent()
	if err != nil {
		return nil, fmt.Errorf("openai image reference: %w", err)
	}
	return map[string]any{"image_url": firstNonEmptyString(ic.URL, ic.Data)}, nil
}

type oaiImagesResponse struct {
	Created             int64             `json:"created"`
	Background          string            `json:"background,omitempty"`
	Data                []oaiImagePayload `json:"data"`
	OutputFormat        string            `json:"output_format,omitempty"`
	Quality             string            `json:"quality,omitempty"`
	Size                string            `json:"size,omitempty"`
	SafetyIdentifier    string            `json:"safety_identifier,omitempty"`
	PromptFilterResults json.RawMessage   `json:"prompt_filter_results,omitempty"`
	Usage               *oaiImageUsage    `json:"usage,omitempty"`
}

type oaiImagePayload struct {
	B64JSON              string          `json:"b64_json,omitempty"`
	URL                  string          `json:"url,omitempty"`
	RevisedPrompt        string          `json:"revised_prompt,omitempty"`
	ContentFilterResults json.RawMessage `json:"content_filter_results,omitempty"`
}

type oaiImageUsage struct {
	InputTokens         int                   `json:"input_tokens"`
	OutputTokens        int                   `json:"output_tokens"`
	TotalTokens         int                   `json:"total_tokens"`
	InputTokensDetails  *oaiImageTokenDetails `json:"input_tokens_details,omitempty"`
	OutputTokensDetails *oaiImageTokenDetails `json:"output_tokens_details,omitempty"`

	CostInUSDTicks *int64 `json:"cost_in_usd_ticks,omitempty"`
}

type oaiImageTokenDetails struct {
	TextTokens  int `json:"text_tokens"`
	ImageTokens int `json:"image_tokens"`
}

func decodeOpenAIImagesResponse(operationID string, body []byte) (*canonical.Response, error) {
	if err := structure.CheckUTF8("response body", body); err != nil {
		return nil, err
	}
	var raw oaiImagesResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("openai image decode response: %w", err)
	}
	resp := &canonical.Response{
		Resource: canonical.CanonicalResource{OperationID: operationID, Timestamp: strconv.FormatInt(raw.Created, 10)},
	}
	if raw.SafetyIdentifier != "" || (len(raw.PromptFilterResults) > 0 && string(raw.PromptFilterResults) != "null") {
		resp.ProviderScopedFields = map[string]any{}
		if raw.SafetyIdentifier != "" {
			resp.ProviderScopedFields["provider.openai.image.safety_identifier"] = raw.SafetyIdentifier
		}
		if len(raw.PromptFilterResults) > 0 && string(raw.PromptFilterResults) != "null" {
			resp.ProviderScopedFields["provider.openai.image.prompt_filter_results"] = append(json.RawMessage(nil), raw.PromptFilterResults...)
		}
	}
	message := canonical.Message{Role: canonical.RoleAssistant}
	for _, item := range raw.Data {
		image := canonical.ImageContent{
			RevisedPrompt: item.RevisedPrompt,
			Quality:       raw.Quality,
			Size:          raw.Size,
			Background:    raw.Background,
			OutputFormat:  raw.OutputFormat,
		}
		switch {
		case strings.TrimSpace(item.B64JSON) != "":
			image.Data = item.B64JSON
			image.MediaType = canonical.ImageMediaType(raw.OutputFormat, item.B64JSON)
			if w, h, ok := canonical.DecodeImageDimensions(item.B64JSON); ok {
				image.Width, image.Height = int(w), int(h)
			}
		case strings.TrimSpace(item.URL) != "":
			image.URL = item.URL
			image.MediaType = canonical.ImageMediaType(raw.OutputFormat, "")

			expires := time.Unix(raw.Created, 0).Add(time.Hour).UTC()
			image.ExpiresAt = &expires
		default:
			continue
		}
		block := canonical.ContentBlock{Type: canonical.ContentTypeImage, Image: &image}
		if len(item.ContentFilterResults) > 0 && string(item.ContentFilterResults) != "null" {
			block.ProviderScopedFields = map[string]any{
				"provider.openai.image.content_filter_results": append(json.RawMessage(nil), item.ContentFilterResults...),
			}
		}
		message.Content = append(message.Content, block)
	}
	resp.Choices = []canonical.Choice{{Index: 0, Message: message}}
	resp.Usage = canonicalImageUsage(raw.Usage, imageBlocksOf(message), raw.Size, raw.Quality)
	if raw.Usage != nil && raw.Usage.CostInUSDTicks != nil {
		resp.UnbilledUsage = map[string]int64{"cost_in_usd_ticks": *raw.Usage.CostInUSDTicks}
	}
	resp.MarkExtracted("media.file", "$.data")
	resp.MarkExtracted("usage.input_tokens", "$.usage.input_tokens")
	resp.MarkExtracted("usage.output_tokens", "$.usage.output_tokens")
	resp.MarkExtracted("usage.total_tokens", "$.usage.total_tokens")
	return resp, nil
}

func validOpenAIResponseQuality(q string) string {
	switch strings.ToLower(strings.TrimSpace(q)) {
	case "low", "medium", "high", "xhigh", "max":
		return strings.ToLower(strings.TrimSpace(q))
	}
	return ""
}

func validOpenAIResponseBackground(bg string) string {
	switch strings.ToLower(strings.TrimSpace(bg)) {
	case "transparent", "opaque", "auto":
		return strings.ToLower(strings.TrimSpace(bg))
	}
	return ""
}

func encodeOpenAIImagesResponse(resp *canonical.Response) ([]byte, error) {
	raw := oaiImagesResponse{Created: time.Now().Unix(), Usage: encodeOpenAIImageUsage(resp.Usage)}
	if ts, err := strconv.ParseInt(resp.Resource.Timestamp, 10, 64); err == nil && ts > 0 {
		raw.Created = ts
	}
	if len(resp.ProviderScopedFields) > 0 {
		if si, ok := resp.ProviderScopedFields["provider.openai.image.safety_identifier"].(string); ok {
			raw.SafetyIdentifier = si
		}
		raw.PromptFilterResults = rawProviderScopedJSON(resp.ProviderScopedFields["provider.openai.image.prompt_filter_results"])
	}
	pending := ""
	for _, choice := range resp.Choices {
		for _, block := range choice.Message.Content {
			switch block.Type {
			case canonical.ContentTypeText:
				text := strings.TrimSpace(block.Text)
				if text == "" {
					continue
				}
				if len(raw.Data) > 0 {
					raw.Data[len(raw.Data)-1].RevisedPrompt = joinRevisedPrompt(raw.Data[len(raw.Data)-1].RevisedPrompt, text)
				} else {
					pending = joinRevisedPrompt(pending, text)
				}
			case canonical.ContentTypeImage:
				if block.Image == nil {
					continue
				}
				image := block.Image
				item := oaiImagePayload{RevisedPrompt: joinRevisedPrompt(pending, image.RevisedPrompt)}
				pending = ""
				if strings.TrimSpace(image.Data) != "" {
					item.B64JSON = canonical.StripDataURL(image.Data)
				} else {
					item.URL = strings.TrimSpace(image.URL)
				}
				if len(block.ProviderScopedFields) > 0 {
					item.ContentFilterResults = rawProviderScopedJSON(block.ProviderScopedFields["provider.openai.image.content_filter_results"])
				}
				raw.Data = append(raw.Data, item)
				if raw.Quality == "" {
					raw.Quality = validOpenAIResponseQuality(image.Quality)
				}
				if raw.Size == "" {
					raw.Size = firstNonEmptyString(image.Size, imageSizeOf(*image))
				}
				if raw.Background == "" {
					raw.Background = validOpenAIResponseBackground(image.Background)
				}
				if raw.OutputFormat == "" {
					raw.OutputFormat = firstNonEmptyString(image.OutputFormat, canonical.ImageFormatOf(image.MediaType))
				}
			}
		}
	}
	if raw.Data == nil {
		raw.Data = []oaiImagePayload{}
	}
	if pending != "" && len(raw.Data) > 0 {
		raw.Data[len(raw.Data)-1].RevisedPrompt = joinRevisedPrompt(raw.Data[len(raw.Data)-1].RevisedPrompt, pending)
	}
	return sonic.Marshal(raw)
}

func imageSizeOf(image canonical.ImageContent) string {
	if image.Width <= 0 || image.Height <= 0 {
		return ""
	}
	return strconv.Itoa(image.Width) + "x" + strconv.Itoa(image.Height)
}

func encodeOpenAIImageUsage(u canonical.Usage) *oaiImageUsage {
	out := &oaiImageUsage{
		InputTokens:  int(u.InputTokens),
		OutputTokens: int(u.OutputTokens),
		TotalTokens:  int(u.InputTokens + u.OutputTokens),
	}

	out.InputTokensDetails = &oaiImageTokenDetails{ImageTokens: int(u.ImageInputTokens), TextTokens: int(max(0, u.InputTokens-u.ImageInputTokens))}
	if u.ImageOutputTokens > 0 {
		out.OutputTokensDetails = &oaiImageTokenDetails{ImageTokens: int(u.ImageOutputTokens), TextTokens: int(max(0, u.OutputTokens-u.ImageOutputTokens))}
	}
	return out
}

func joinRevisedPrompt(current, next string) string {
	current, next = strings.TrimSpace(current), strings.TrimSpace(next)
	switch {
	case current == "":
		return next
	case next == "":
		return current
	}
	return current + "\n" + next
}

type oaiImageStreamEvent struct {
	Type              string         `json:"type"`
	B64JSON           string         `json:"b64_json"`
	PartialImageIndex *int           `json:"partial_image_index"`
	Size              string         `json:"size"`
	Quality           string         `json:"quality"`
	Background        string         `json:"background"`
	OutputFormat      string         `json:"output_format"`
	CreatedAt         int64          `json:"created_at"`
	Usage             *oaiImageUsage `json:"usage"`
}

const (
	imageGenerationStreamEventPrefix = "image_generation."
	imageEditStreamEventPrefix       = "image_edit."
	imageStreamCompletedSuffix       = ".completed"
	imageStreamPartialSuffix         = ".partial_image"
)

func isOpenAIImageStreamEventType(eventType string) bool {
	return strings.HasPrefix(eventType, imageGenerationStreamEventPrefix) ||
		strings.HasPrefix(eventType, imageEditStreamEventPrefix)
}

func decodeOpenAIImageStreamFrame(eventType string, data []byte) ([]*canonical.StreamEvent, bool, error) {
	kind := eventType
	if t := gjson.GetBytes(data, "type"); t.Type == gjson.String && t.Str != "" {
		kind = t.Str
	}
	if !isOpenAIImageStreamEventType(kind) {
		return nil, false, nil
	}
	var raw oaiImageStreamEvent
	if err := sonic.Unmarshal(data, &raw); err != nil {
		return nil, false, fmt.Errorf("openai decode image stream: %w", err)
	}
	evt := &canonical.StreamEvent{RawEventType: eventType, RawData: data, Type: canonical.StreamEventPing}
	switch {
	case strings.HasSuffix(kind, imageStreamPartialSuffix):
		evt.UsageDelta = canonical.Usage{ImagePartialCount: 1}
	case strings.HasSuffix(kind, imageStreamCompletedSuffix):
		image := canonical.ImageContent{
			Data:         raw.B64JSON,
			MediaType:    canonical.ImageMediaType(raw.OutputFormat, raw.B64JSON),
			Quality:      raw.Quality,
			Size:         raw.Size,
			Background:   raw.Background,
			OutputFormat: raw.OutputFormat,
		}
		if w, h, ok := canonical.DecodeImageDimensions(raw.B64JSON); ok {
			image.Width, image.Height = int(w), int(h)
		}
		usage := canonicalImageUsage(raw.Usage, []canonical.ImageContent{image}, raw.Size, raw.Quality)
		evt.Type = canonical.StreamEventDelta
		evt.Usage = &usage
		if raw.B64JSON != "" {
			evt.MediaDelta = []canonical.ContentBlock{{Type: canonical.ContentTypeImage, Image: &image}}
		}
		evt.MarkExtracted("usage.input_tokens", "$.usage.input_tokens")
		evt.MarkExtracted("usage.output_tokens", "$.usage.output_tokens")
		evt.MarkExtracted("usage.total_tokens", "$.usage.total_tokens")
	}
	return []*canonical.StreamEvent{evt}, true, nil
}

func chatMessageImageBlocks(images []oaiMessageImage) []canonical.ContentBlock {
	out := make([]canonical.ContentBlock, 0, len(images))
	for _, item := range images {
		url := strings.TrimSpace(item.ImageURL.URL)
		if url == "" {
			continue
		}
		image := canonical.ImageContent{MediaType: canonical.ImageMediaType("", url)}
		if strings.HasPrefix(url, "data:") {
			image.Data = url
			if mt := canonical.DataURLMediaType(url); mt != "" {
				image.MediaType = mt
			}
		} else {
			image.URL = url
		}
		out = append(out, canonical.ContentBlock{Type: canonical.ContentTypeImage, Image: &image})
	}
	return out
}

func chatMessageImage(image canonical.ImageContent) oaiMessageImage {
	item := oaiMessageImage{Type: "image_url"}
	item.ImageURL.URL = imageDataURL(image)
	return item
}

func appendChatImageText(text string, image canonical.ImageContent) string {
	for _, part := range []string{strings.TrimSpace(image.RevisedPrompt), imageMarkdown(image)} {
		if part == "" {
			continue
		}
		if text != "" {
			text += "\n"
		}
		text += part
	}
	return text
}

func imageDataURL(image canonical.ImageContent) string {
	if strings.TrimSpace(image.Data) == "" {
		return strings.TrimSpace(image.URL)
	}
	if strings.HasPrefix(strings.TrimSpace(image.Data), "data:") {
		return strings.TrimSpace(image.Data)
	}
	return "data:" + firstNonEmptyString(image.MediaType, "image/png") + ";base64," + strings.TrimSpace(image.Data)
}

func imageMarkdown(image canonical.ImageContent) string {
	url := imageDataURL(image)
	if url == "" {
		return ""
	}
	return "![generated image](" + url + ")"
}
