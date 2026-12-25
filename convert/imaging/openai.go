// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging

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
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/catalog/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/internal/svgutil"
)

const (
	OperationGenerate  = "image.generate"
	OperationEdit      = "image.edit"
	OperationVariation = "image.variation"
	OperationUpscale   = "image.upscale"
)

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

var openAIImageMappings = []struct{ key, mapping string }{
	{"model", "request.model.name"},
	{"stream", "stream.enabled"},
	{"prompt", "content.text"},
	{"image", "media.file"},
	{"images", "media.file"},
	{"mask", "media.file"},
}

type openAICodec struct{}

func (openAICodec) decodeRequest(ep *catgen.Endpoint, body []byte, header http.Header, req *Request) error {
	operation := ep.Operation
	image := req.Image
	audit := &req.Audit
	audit.Extracts = append(audit.Extracts, Extract{"endpoint.operation", "catalog." + operation}, Extract{"resource.operation_id", "catalog." + operation})
	if strings.HasPrefix(strings.ToLower(header.Get("Content-Type")), "multipart/") {
		raw, err := decodeOpenAIImageMultipart(body, header, req)
		if err != nil {
			return err
		}
		req.Stream = raw.Stream
		applyOpenAIImageFields(image, raw)
		markOpenAIImageMultipartPresence(req, raw)
		return nil
	}
	var raw oaiImageRequest
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return fmt.Errorf("openai image decode: %w", err)
	}
	var probe map[string]json.RawMessage
	if err := sonic.Unmarshal(body, &probe); err != nil {
		return fmt.Errorf("openai image decode: %w", err)
	}
	audit.DuplicateKeys = jsonfacts.HasDuplicateObjectKeys(body)
	images, err := imageRefsFromJSON(raw.Image)
	if err != nil {
		return err
	}
	more, err := imageRefsFromJSON(raw.Images)
	if err != nil {
		return err
	}
	image.Sources = append(images, more...)
	masks, err := imageRefsFromJSON(raw.Mask)
	if err != nil {
		return err
	}
	if len(masks) > 0 {
		image.Mask = &masks[0]
	}
	req.Stream = raw.Stream
	applyOpenAIImageFields(image, raw)
	for _, m := range openAIImageMappings {
		if v, ok := probe[m.key]; ok {
			audit.markPresent(m.mapping, "$."+m.key, structure.PresenceKind(v))
		}
	}
	for key, value := range probe {
		if knownOpenAIImageRequestKeys[key] {
			continue
		}
		normalized, err := normalizeRaw(value)
		if err != nil {
			return fmt.Errorf("openai image decode: %w", err)
		}

		audit.UnknownFields = append(audit.UnknownFields, UnknownField{WirePath: strings.TrimSpace("$." + key), WireName: strings.TrimSpace(key), Value: normalized})
	}
	return nil
}

func normalizeRaw(raw json.RawMessage) (json.RawMessage, error) {
	dec := sonic.ConfigDefault.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

func applyOpenAIImageFields(image *Params, raw oaiImageRequest) {
	image.Prompt = raw.Prompt
	image.N = raw.N
	image.Size = raw.Size
	image.Quality = raw.Quality
	image.Style = raw.Style
	image.ResponseFormat = raw.ResponseFormat
	image.Background = raw.Background
	image.OutputFormat = raw.OutputFormat
	image.OutputCompression = raw.OutputCompression
	image.Moderation = raw.Moderation
	image.User = raw.User
	if strings.TrimSpace(raw.SafetyIdentifier) != "" {
		image.User = raw.SafetyIdentifier
		if image.Extras == nil {
			image.Extras = map[string]json.RawMessage{}
		}
		image.Extras["safety_identifier"] = json.RawMessage("true")
		if strings.TrimSpace(raw.User) != "" {
			if rawUser, err := json.Marshal(raw.User); err == nil {
				image.Extras["user"] = rawUser
			}
		}
	}
	image.InputFidelity = raw.InputFidelity
	image.PartialImages = raw.PartialImages
	image.Complexity = raw.Complexity
	image.FrameCount = raw.FrameCount
	image.FrameDurationMs = raw.FrameDurationMs
	if raw.SVG != nil {
		image.SVGModel = raw.SVG.Model
	}
}

func (a *DecodeAudit) markPresent(mapping, wirePath, kind string) {
	a.markExtracted(mapping, wirePath)
	fact := PresenceFact{Mapping: mapping, WirePath: wirePath, Kind: kind}
	for _, existing := range a.Presence {
		if existing == fact {
			return
		}
	}
	a.Presence = append(a.Presence, fact)
}

func (a *DecodeAudit) markExtracted(mapping, wirePath string) {
	for _, e := range a.Extracts {
		if e.Mapping == mapping {
			return
		}
	}
	a.Extracts = append(a.Extracts, Extract{Mapping: mapping, WirePath: wirePath})
}

func (a *DecodeAudit) providerScoped(key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if a.ProviderScoped == nil {
		a.ProviderScoped = map[string]json.RawMessage{}
	}
	a.ProviderScoped[key] = raw
	return nil
}

func markOpenAIImageMultipartPresence(req *Request, raw oaiImageRequest) {
	audit := &req.Audit
	if raw.Model != "" {
		audit.markPresent("request.model.name", "$multipart.model", structure.PresenceNonEmptyString)
	}
	if raw.Prompt != "" {
		audit.markPresent("content.text", "$multipart.prompt", structure.PresenceNonEmptyString)
	}
	if len(req.Image.Sources) > 0 {
		audit.markPresent("media.file", "$multipart.image", structure.PresenceNonZero)
	}
	if req.Image.Mask != nil {
		audit.markPresent("media.file", "$multipart.mask", structure.PresenceNonEmptyString)
	}
}

func imageRefsFromJSON(raw json.RawMessage) ([]Ref, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var value any
	if err := sonic.Unmarshal(raw, &value); err != nil {
		return nil, fmt.Errorf("openai image reference: %w", err)
	}
	return imageRefsFromValue(value)
}

func imageRefsFromValue(value any) ([]Ref, error) {
	switch v := value.(type) {
	case string:
		if strings.TrimSpace(v) == "" {
			return nil, nil
		}
		ref, err := RefFromImage("", v, "")
		if err != nil {
			return nil, err
		}
		return []Ref{ref}, nil
	case []any:
		var out []Ref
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
			return []Ref{{Source: strings.TrimSpace(id)}}, nil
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

func decodeOpenAIImageMultipart(body []byte, header http.Header, req *Request) (oaiImageRequest, error) {
	var raw oaiImageRequest
	_, params, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil {
		return raw, fmt.Errorf("openai image multipart content type: %w", err)
	}
	boundary := params["boundary"]
	if boundary == "" {
		return raw, errors.New("openai image multipart missing boundary")
	}
	image := req.Image
	reader := multipart.NewReader(bytes.NewReader(body), boundary)
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return raw, fmt.Errorf("openai image multipart part: %w", err)
		}
		name := part.FormName()
		if name == "" {
			continue
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return raw, fmt.Errorf("openai image multipart read %s: %w", name, err)
		}
		if err := checkPartUTF8(part, data); err != nil {
			return raw, err
		}
		if part.FileName() != "" {
			ref := Ref{MIMEType: openAIImageMultipartMediaType(part, data), Filename: part.FileName(), Data: data}
			switch {
			case name == "mask":
				image.Mask = &ref
			case name == "image" || strings.HasPrefix(name, "image["):
				image.Sources = append(image.Sources, ref)
			default:
				if err := req.Audit.providerScoped("provider.openai.multipart."+name, map[string]any{
					"filename":     part.FileName(),
					"content_type": part.Header.Get("Content-Type"),
					"bytes":        len(data),
				}); err != nil {
					return raw, err
				}
			}
			continue
		}
		if err := applyImageFormField(&raw, req, name, strings.TrimSpace(string(data))); err != nil {
			return raw, err
		}
	}
	return raw, nil
}

func applyImageFormField(raw *oaiImageRequest, req *Request, name, value string) error {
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
		err = req.Audit.providerScoped("provider.openai.multipart."+name, value)
	}
	return err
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

func outboundOpenAIOperation(req *Request) string {
	if req.Operation == OperationVariation {
		return OperationVariation
	}
	if req.Operation == OperationEdit || len(req.Image.Sources) > 0 || req.Image.Mask != nil {
		return OperationEdit
	}
	return OperationGenerate
}

func imagePrompt(req *Request) string {
	return strings.TrimSpace(req.Image.Prompt)
}

func isAzureDatedImageEndpoint(ep *catgen.Endpoint) bool {
	return ep != nil && ep.Provider == "azure" && ep.Variant == "dated"
}

func (openAICodec) encodeRequest(ep *catgen.Endpoint, req *Request, audit Auditor, wire *structure.Wire) error {
	azureDated := isAzureDatedImageEndpoint(ep)
	outFmt := strings.ToLower(strings.TrimSpace(req.Image.OutputFormat))
	op := outboundOpenAIOperation(req)
	if azureDated {
		if req.Stream {
			return &structure.UnsupportedError{Field: "stream", Reason: "Azure OpenAI deployment-path image endpoints do not support streaming; use the v1 image endpoint"}
		}
		if req.Image.PartialImages != nil {
			return &structure.UnsupportedError{Field: "partial_images", Reason: "Azure OpenAI deployment-path image endpoints do not support partial_images; use the v1 image endpoint"}
		}
		if outFmt == "webp" || outFmt == "gif" || outFmt == "svg" {
			return &structure.UnsupportedError{Field: "output_format", Reason: "Azure OpenAI deployment-path image endpoints only accept png or jpeg output_format"}
		}
		if strings.TrimSpace(req.Image.Moderation) != "" {
			audit.AuditLossy("$.image.moderation", "azure deployment-path images api does not declare moderation")
		}
		if strings.TrimSpace(req.Image.Complexity) != "" {
			audit.AuditLossy("$.image.complexity", "azure deployment-path images api does not declare complexity")
		}
		if len(req.Image.Extras["safety_identifier"]) > 0 && len(req.Image.Extras["user"]) > 0 && req.ClientFormat == ClientOpenAI {
			audit.AuditLossy("$.image.safety_identifier", "azure deployment-path images api does not declare safety_identifier")
		}
	}
	if (outFmt == "gif" || outFmt == "svg") && op != OperationGenerate {
		return &structure.UnsupportedError{Field: "output_format", Reason: "openai images api supports output_format=" + outFmt + " only for generation (not edits or variations)"}
	}
	recordOpenAIImageLossy(req, audit, azureDated)
	switch op {
	case OperationVariation:
		return encodeOpenAIImageMultipart(req, OperationVariation, !azureDated, audit, wire)
	case OperationEdit:
		if refsReadable(req.Image) {
			return encodeOpenAIImageMultipart(req, OperationEdit, !azureDated, audit, wire)
		}
		if ep != nil && ep.RequestBodyKind == catgen.EndpointRequestBodyKindMultipart {
			return &structure.UnsupportedError{Field: "image", Reason: ep.Key + " requires uploaded image bytes (multipart/form-data)"}
		}
		return encodeOpenAIImageEditJSON(req, audit, wire)
	}
	body := map[string]any{"prompt": imagePrompt(req)}
	if !azureDated {
		body["model"] = req.Model
	}
	for key, value := range openAIImageOptions(req, OperationGenerate, azureDated, audit) {
		if azureDated && (key == "moderation" || key == "stream" || key == "partial_images" || key == "complexity") {
			continue
		}
		body[key] = value
	}
	if ep != nil && ep.Key == "together.image.generate" && body["response_format"] == "b64_json" {
		body["response_format"] = "base64"
	}
	data, err := requestJSON.Marshal(body)
	if err != nil {
		return err
	}
	wire.Body = data
	wire.Header.Set("Content-Type", "application/json")
	return nil
}

func refsReadable(image *Params) bool {
	refs := image.Sources
	if image.Mask != nil {
		refs = append(append([]Ref(nil), refs...), *image.Mask)
	}
	for _, ref := range refs {
		if len(ref.Data) == 0 {
			return false
		}
	}
	return true
}

var openAIImageOptionKeys = map[string][]string{
	OperationGenerate:  {"stream", "n", "size", "quality", "style", "background", "output_format", "output_compression", "response_format", "moderation", "partial_images", "user", "safety_identifier", "complexity", "frame_count", "frame_duration_ms", "svg"},
	OperationEdit:      {"stream", "n", "size", "quality", "background", "output_format", "output_compression", "response_format", "moderation", "input_fidelity", "partial_images", "user", "safety_identifier", "complexity"},
	OperationVariation: {"n", "size", "response_format", "user", "safety_identifier"},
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

func openAIImageOptions(req *Request, operation string, azureDated bool, audit Auditor) map[string]any {
	image := req.Image
	all := map[string]any{}
	outFmt := strings.ToLower(strings.TrimSpace(image.OutputFormat))
	isGIF := outFmt == "gif"
	isSVG := outFmt == "svg"

	if isGIF || isSVG {
		if req.Stream && audit != nil {
			audit.AuditLossy("$.image.stream", "openai images api does not support stream with output_format="+outFmt)
		}
		if image.PartialImages != nil && audit != nil {
			audit.AuditLossy("$.image.partial_images", "openai images api does not support partial_images with output_format="+outFmt)
		}
		if image.OutputCompression != nil && audit != nil {
			audit.AuditLossy("$.image.output_compression", "openai images api does not support output_compression with output_format="+outFmt)
		}
	} else {
		if req.Stream || req.StreamFalse {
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
			if audit != nil {
				audit.AuditLossy("$.image.n", "openai images api requires n=1 for output_format=svg")
			}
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
		if audit != nil {
			audit.AuditLossy("$.image.background", "openai images api only supports background=transparent with png or webp output_format")
		}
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
			if adjusted && audit != nil {
				audit.AuditLossy("$.image.frame_count", "openai gif frame_count clamped to 2..16")
			}
		}
		if image.FrameDurationMs != nil {
			fd, adjusted := normalizeOpenAIGIFFrameDurationMs(*image.FrameDurationMs)
			all["frame_duration_ms"] = fd
			if adjusted && audit != nil {
				audit.AuditLossy("$.image.frame_duration_ms", "openai gif frame_duration_ms clamped to 20..2000 and rounded to 10ms increments")
			}
		}
	} else {
		if image.FrameCount != nil && audit != nil {
			audit.AuditLossy("$.image.frame_count", "openai images api frame_count applies only when output_format=gif")
		}
		if image.FrameDurationMs != nil && audit != nil {
			audit.AuditLossy("$.image.frame_duration_ms", "openai images api frame_duration_ms applies only when output_format=gif")
		}
	}

	if isSVG {
		if m := strings.TrimSpace(image.SVGModel); m != "" {
			all["svg"] = map[string]any{"model": m}
		}
	} else if strings.TrimSpace(image.SVGModel) != "" && audit != nil {
		audit.AuditLossy("$.image.svg", "openai images api svg.model applies only when output_format=svg")
	}

	if len(image.Extras["safety_identifier"]) > 0 && req.ClientFormat == ClientOpenAI {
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

		if responseFormat == "" && req.ClientFormat != ClientOpenAI {
			responseFormat = "b64_json"
		}
		setString("response_format", responseFormat)
	}
	out := map[string]any{}
	for _, key := range openAIImageOptionKeys[operation] {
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

func openAIImageSize(model string, image *Params) string {
	if strings.TrimSpace(image.Size) != "" {
		return strings.TrimSpace(image.Size)
	}
	w, h := image.Dimensions()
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
		sw, sh, _ := ParseSize(size)
		g := gcd(sw, sh)
		ratio := strconv.FormatInt(sw/g, 10) + ":" + strconv.FormatInt(sh/g, 10)
		if _, ok := byRatio[ratio]; !ok {
			ratios = append(ratios, ratio)
		}
		byRatio[ratio] = append(byRatio[ratio], size)
	}
	candidates, ok := byRatio[NearestAspectRatio(w, h, ratios)]
	if !ok || len(candidates) == 0 {
		panic("imaging: nearestFixedSize called without fixed sizes")
	}
	want := max(w, h)
	best := candidates[len(candidates)-1]
	for _, size := range candidates {
		sw, sh, _ := ParseSize(size)
		if max(sw, sh) >= want {
			return size
		}
		best = size
	}
	return best
}

func recordOpenAIImageLossy(req *Request, audit Auditor, _ bool) {
	image := req.Image
	op := outboundOpenAIOperation(req)
	jsonEdit := op == OperationEdit && !refsReadable(image)
	for _, d := range []struct {
		name    string
		dropped bool
	}{
		{"negative_prompt", image.NegativePrompt != ""},
		{"seed", image.Seed != nil},
		{"watermark", image.Watermark != nil},
		{"prompt_extend", image.PromptExtend != nil},
		{"mask_mode", image.MaskMode != ""},
		{"edit_mode", image.EditMode != ""},
		{"person_generation", image.PersonGeneration != ""},
		{"task", image.Task != ""},
		{"layer_decomposition", image.LayerDecomposition != nil},
		{"layer_max_images", image.LayerMaxImages != nil},
		{"layer_text_recognition", image.LayerTextRecognition != nil},
		{"style", strings.TrimSpace(image.Style) != "" && (op != OperationGenerate || isGPTImageModel(req.Model) || isDallE2Model(req.Model))},
		{"response_format", strings.EqualFold(strings.TrimSpace(image.ResponseFormat), "url") && (isGPTImageModel(req.Model) || jsonEdit)},
	} {
		if d.dropped {
			audit.AuditLossy("$.image."+d.name, "openai images api target does not support "+d.name)
		}
	}
}

func encodeOpenAIImageMultipart(req *Request, operation string, writeModel bool, audit Auditor, wire *structure.Wire) error {
	form := &structure.Form{}
	if writeModel {
		form.Add("model", req.Model)
	}
	if operation == OperationEdit {
		form.Add("prompt", imagePrompt(req))
	}
	options := openAIImageOptions(req, operation, !writeModel, audit)
	for _, key := range openAIImageOptionKeys[operation] {
		if !writeModel && (key == "moderation" || key == "stream" || key == "partial_images" || key == "complexity") {
			continue
		}
		value, ok := options[key]
		if !ok {
			continue
		}
		form.Add(key, fmt.Sprint(value))
	}
	images := req.Image.Sources
	if operation == OperationVariation && len(images) != 1 {
		return fmt.Errorf("openai image variation needs exactly one source image, got %d", len(images))
	}
	field := "image"
	if operation == OperationEdit && len(images) > 1 {
		field = "image[]"
	}
	for i, ref := range images {
		if err := openAIFormFile(form, field, fmt.Sprintf("image-%d", i+1), ref); err != nil {
			return err
		}
	}
	if req.Image.Mask != nil {
		if operation == OperationVariation {
			return errors.New("openai image variation does not accept a mask")
		}
		if err := openAIFormFile(form, "mask", "mask", *req.Image.Mask); err != nil {
			return err
		}
	}
	wire.Form = form
	return nil
}

func openAIFormFile(form *structure.Form, field, baseName string, ref Ref) error {
	data, err := ref.Bytes()
	if err != nil {
		return fmt.Errorf("openai image %s: %w", field, err)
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
		filename = baseName + extensionFor(mediaType)
	}
	form.AddFile(field, structure.FormFile{Filename: filename, MediaType: mediaType, Data: data})
	return nil
}

func encodeOpenAIImageEditJSON(req *Request, audit Auditor, wire *structure.Wire) error {
	body := map[string]any{"model": req.Model, "prompt": imagePrompt(req)}
	for key, value := range openAIImageOptions(req, OperationEdit, false, audit) {
		if key == "response_format" {
			continue
		}
		body[key] = value
	}
	images := make([]map[string]any, 0, len(req.Image.Sources))
	for _, ref := range req.Image.Sources {
		item, err := openAIImageReference(ref)
		if err != nil {
			return err
		}
		images = append(images, item)
	}
	body["images"] = images
	if req.Image.Mask != nil {
		mask, err := openAIImageReference(*req.Image.Mask)
		if err != nil {
			return err
		}
		body["mask"] = mask
	}
	data, err := requestJSON.Marshal(body)
	if err != nil {
		return err
	}
	wire.Body = data
	wire.Header.Set("Content-Type", "application/json")
	return nil
}

func openAIImageReference(ref Ref) (map[string]any, error) {
	if len(ref.Data) == 0 && !IsRemoteURL(ref.Source) && strings.HasPrefix(ref.Source, "file-") {
		return map[string]any{"file_id": ref.Source}, nil
	}
	url, data, _, err := ref.Content()
	if err != nil {
		return nil, fmt.Errorf("openai image reference: %w", err)
	}
	return map[string]any{"image_url": firstNonEmpty(url, data)}, nil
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

func (openAICodec) decodeResponse(ep *catgen.Endpoint, body []byte, _ http.Header) (*Response, error) {
	var raw oaiImagesResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("openai image decode response: %w", err)
	}
	resp := &Response{Operation: ep.Operation, Created: raw.Created, SafetyIdentifier: raw.SafetyIdentifier}
	if len(raw.PromptFilterResults) > 0 && string(raw.PromptFilterResults) != "null" {
		resp.PromptFilterResults = append(json.RawMessage(nil), raw.PromptFilterResults...)
	}
	var images []Image
	for _, item := range raw.Data {
		image := Image{RevisedPrompt: item.RevisedPrompt, Quality: raw.Quality, Size: raw.Size, Background: raw.Background, OutputFormat: raw.OutputFormat}
		if len(item.ContentFilterResults) > 0 && string(item.ContentFilterResults) != "null" {
			image.ContentFilterResults = append(json.RawMessage(nil), item.ContentFilterResults...)
		}
		switch {
		case strings.TrimSpace(item.B64JSON) != "":
			image.Data = item.B64JSON
			image.MediaType = MediaType(raw.OutputFormat, item.B64JSON)
			if w, h, ok := DecodeDimensions(item.B64JSON); ok {
				image.Width, image.Height = int(w), int(h)
			}
		case strings.TrimSpace(item.URL) != "":
			image.URL = item.URL
			image.MediaType = MediaType(raw.OutputFormat, "")

			expires := time.Unix(raw.Created, 0).Add(time.Hour).UTC()
			image.ExpiresAt = &expires
		default:
			continue
		}
		images = append(images, image)
		resp.Content = append(resp.Content, Content{Image: &images[len(images)-1]})
	}
	resp.Usage = openAIImageUsage(raw.Usage, images, raw.Size, raw.Quality)
	if raw.Usage != nil && raw.Usage.CostInUSDTicks != nil {
		resp.Unbilled = map[string]int64{"cost_in_usd_ticks": *raw.Usage.CostInUSDTicks}
	}
	metadata, err := openAIProviderMetadata(ep.Format, body)
	if err != nil {
		return nil, err
	}
	resp.ProviderMetadata = metadata
	resp.Extracts = []Extract{{"media.file", "$.data"}, {"usage.input_tokens", "$.usage.input_tokens"}, {"usage.output_tokens", "$.usage.output_tokens"}, {"usage.total_tokens", "$.usage.total_tokens"}}
	return resp, nil
}

func openAIProviderMetadata(format string, body []byte) (json.RawMessage, error) {
	w := gjson.ParseBytes(body)
	data := w.Get("data").Array()
	images := make([]structure.Object, 0, len(data))
	for i, d := range data {
		o := structure.Object{}
		if rp := d.Get("revised_prompt").String(); rp != "" {
			o = append(o, structure.Field{Key: "revisedPrompt", Value: rp})
		}
		if format == FormatXAI {
			for _, k := range []string{"file_output", "storage_error"} {
				if v := d.Get(k); v.Exists() && v.Type != gjson.Null {
					o = append(o, structure.Field{Key: k, Value: v})
				}
			}
		}
		if format == FormatOpenAI {
			for _, p := range [][2]string{{"created", "created"}, {"size", "size"}, {"quality", "quality"}, {"background", "background"}, {"output_format", "outputFormat"}} {
				if v := w.Get(p[0]); v.Exists() && v.Type != gjson.Null {
					o = append(o, structure.Field{Key: p[1], Value: v})
				}
			}
			if cfr := d.Get("content_filter_results"); cfr.Exists() && cfr.Type != gjson.Null {
				o = append(o, structure.Field{Key: "contentFilterResults", Value: cfr})
			}
			details := w.Get("usage.input_tokens_details")
			for _, p := range [][2]string{{"image_tokens", "imageTokens"}, {"text_tokens", "textTokens"}} {
				if v := details.Get(p[0]); v.Type == gjson.Number {
					o = append(o, structure.Field{Key: p[1], Value: shareTokens(v.Int(), i, len(data))})
				}
			}
		}
		images = append(images, o)
	}
	namespace := structure.Object{{Key: "images", Value: images}}
	if format == FormatOpenAI {
		if si := w.Get("safety_identifier"); si.Type == gjson.String && si.Str != "" {
			namespace = append(namespace, structure.Field{Key: "safetyIdentifier", Value: si.Str})
		}
		if pfr := w.Get("prompt_filter_results"); pfr.Exists() && pfr.Type != gjson.Null {
			namespace = append(namespace, structure.Field{Key: "promptFilterResults", Value: pfr})
		}
	}
	if format == FormatXAI {
		if v := w.Get("usage.cost_in_usd_ticks"); v.Type == gjson.Number {
			namespace = append(namespace, structure.Field{Key: "costInUsdTicks", Value: v})
		}
	}
	key := "openai"
	if format == FormatXAI {
		key = "xai"
	}
	raw, err := structure.JSONStringify(structure.Object{{Key: key, Value: namespace}})
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

func shareTokens(tokens int64, index, total int) int64 {
	base := tokens / int64(total)
	if index == total-1 {
		return tokens - base*int64(total-1)
	}
	return base
}

func openAIImageUsage(usage *oaiImageUsage, images []Image, size, quality string) Usage {
	var out Usage
	if usage != nil {
		out.InputTokens = int64(usage.InputTokens)
		out.OutputTokens = int64(usage.OutputTokens)
		out.TotalTokens = int64(usage.TotalTokens)
		out.ImageOutputTokens = int64(usage.OutputTokens)
		if usage.OutputTokensDetails != nil {
			out.ImageOutputTokens = int64(usage.OutputTokensDetails.ImageTokens)
		}
		if usage.InputTokensDetails != nil {
			out.ImageInputTokens = int64(usage.InputTokensDetails.ImageTokens)
		}
	}
	for _, image := range images {
		out.AddOutput(imageFact(image, size, quality))
	}
	return out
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

func (openAICodec) encodeResponse(_ *catgen.Endpoint, resp *Response) ([]byte, string, error) {
	raw := oaiImagesResponse{
		Created:             responseCreated(resp),
		SafetyIdentifier:    resp.SafetyIdentifier,
		PromptFilterResults: resp.PromptFilterResults,
		Usage:               encodeOpenAIImageUsage(resp.Usage),
	}
	pending := ""
	for _, c := range resp.Content {
		if c.Image == nil {
			text := strings.TrimSpace(c.Text)
			if text == "" {
				continue
			}
			if len(raw.Data) > 0 {
				raw.Data[len(raw.Data)-1].RevisedPrompt = joinRevisedPrompt(raw.Data[len(raw.Data)-1].RevisedPrompt, text)
			} else {
				pending = joinRevisedPrompt(pending, text)
			}
			continue
		}
		image := c.Image
		item := oaiImagePayload{
			RevisedPrompt:        joinRevisedPrompt(pending, image.RevisedPrompt),
			ContentFilterResults: image.ContentFilterResults,
		}
		pending = ""
		if strings.TrimSpace(image.Data) != "" {
			item.B64JSON = StripDataURL(image.Data)
		} else {
			item.URL = strings.TrimSpace(image.URL)
		}
		raw.Data = append(raw.Data, item)
		if raw.Quality == "" {
			raw.Quality = validOpenAIResponseQuality(image.Quality)
		}
		if raw.Size == "" {
			raw.Size = firstNonEmpty(image.Size, sizeOf(*image))
		}
		if raw.Background == "" {
			raw.Background = validOpenAIResponseBackground(image.Background)
		}
		if raw.OutputFormat == "" {
			raw.OutputFormat = firstNonEmpty(image.OutputFormat, FormatOf(image.MediaType))
		}
	}
	if raw.Data == nil {
		raw.Data = []oaiImagePayload{}
	}
	if pending != "" && len(raw.Data) > 0 {
		raw.Data[len(raw.Data)-1].RevisedPrompt = joinRevisedPrompt(raw.Data[len(raw.Data)-1].RevisedPrompt, pending)
	}
	data, err := sonic.Marshal(raw)
	return data, "", err
}

func encodeOpenAIImageUsage(u Usage) *oaiImageUsage {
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
