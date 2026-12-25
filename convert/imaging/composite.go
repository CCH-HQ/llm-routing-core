// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/internal/base64util"
)

// RequestToComposite handles request to composite.
func RequestToComposite(req *Request, endpoint string) (*composite.Request, error) {
	p := req.Image
	call := v4.ImageModelCallOptions{N: 1, ProviderOptions: map[string]json.RawMessage{}, Size: strPtr(p.Size), AspectRatio: strPtr(p.AspectRatio), Seed: clonePtr(p.Seed)}
	if p.Prompt != "" {
		call.Prompt = strPtr(p.Prompt)
	}
	if p.N != nil {
		call.N = int64(*p.N)
	}
	var names []string
	for _, ref := range p.Sources {
		call.Files = append(call.Files, fileOf(ref))
		names = append(names, ref.Filename)
	}
	opts := &ext.ImageGenerationOptions{
		N:                 int64PtrOf(p.N),
		NegativePrompt:    strPtr(p.NegativePrompt),
		Resolution:        strPtr(p.Resolution),
		Quality:           strPtr(p.Quality),
		Style:             strPtr(p.Style),
		ResponseFormat:    strPtr(p.ResponseFormat),
		Background:        strPtr(p.Background),
		OutputFormat:      strPtr(p.OutputFormat),
		OutputCompression: int64PtrOf(p.OutputCompression),
		Moderation:        strPtr(p.Moderation),
		User:              strPtr(p.User),
		InputFidelity:     strPtr(p.InputFidelity),
		PartialImages:     int64PtrOf(p.PartialImages),
		PersonGeneration:  strPtr(p.PersonGeneration),
		MaskMode:          strPtr(p.MaskMode),
		EditMode:          strPtr(p.EditMode),
		Watermark:         clonePtr(p.Watermark),
		PromptExtend:      clonePtr(p.PromptExtend),
	}
	if op := strings.TrimPrefix(req.Operation, "image."); op != "" && op != req.Operation {
		o := ext.ImageGenerationOptionsOperation(op)
		if !o.Valid() {
			return nil, fmt.Errorf("imaging: operation %s has no image request form", req.Operation)
		}
		opts.Operation = &o
	}
	for _, name := range names {
		if name != "" {
			opts.SourceFilenames = names
			break
		}
	}
	if p.Mask != nil {
		m := fileOf(*p.Mask)
		call.Mask = &m
		opts.MaskFilename = strPtr(p.Mask.Filename)
	}
	if len(p.Extras) > 0 || hasExtendedImageParams(p) {
		extras := make(map[string]json.RawMessage, len(p.Extras)+1)
		for k, v := range p.Extras {
			extras[k] = v
		}
		if hasExtendedImageParams(p) {
			extRaw, err := json.Marshal(compositeImageParamsExt{
				Task:                 p.Task,
				Complexity:           p.Complexity,
				FrameCount:           clonePtr(p.FrameCount),
				FrameDurationMs:      clonePtr(p.FrameDurationMs),
				SVGModel:             p.SVGModel,
				LayerDecomposition:   clonePtr(p.LayerDecomposition),
				LayerMaxImages:       clonePtr(p.LayerMaxImages),
				LayerTextRecognition: clonePtr(p.LayerTextRecognition),
			})
			if err != nil {
				return nil, err
			}
			extras[compositeImageParamsExtraKey] = extRaw
		}
		raw, err := json.Marshal(extras)
		if err != nil {
			return nil, err
		}
		opts.Extras = raw
	}
	x := &composite.RequestExt{ImageGenerationOptions: opts, Audit: auditOf(&req.Audit, endpoint)}
	return &composite.Request{Kind: composite.KindImage, Model: req.Model, Image: &composite.ImageRequest{ImageModelCallOptions: call, Ext: x}}, nil
}

func fileOf(ref Ref) v4.ImageModelFile {
	if len(ref.Data) == 0 {
		return v4.ImageModelFile{Type: v4.ImageModelFileTypeURL, URL: &ref.Source, MediaType: strPtr(ref.MIMEType)}
	}
	return v4.ImageModelFile{Type: v4.ImageModelFileTypeFile, Data: base64.StdEncoding.EncodeToString(ref.Data), MediaType: strPtr(ref.MIMEType)}
}

func refOf(f v4.ImageModelFile, filename string) (Ref, error) {
	ref := Ref{MIMEType: str(f.MediaType), Filename: filename}
	if f.Type == v4.ImageModelFileTypeURL {
		ref.Source = str(f.URL)
		if mt, data, ok := structure.ParseDataURL(ref.Source); ok {
			b, err := base64util.Decode(data)
			if err != nil {
				return Ref{}, fmt.Errorf("imaging: decode a data URL image: %w", err)
			}
			return Ref{MIMEType: firstNonEmpty(ref.MIMEType, mt), Filename: filename, Data: b}, nil
		}
		return ref, nil
	}
	if f.DataRef != nil {
		return Ref{}, fmt.Errorf("imaging: image files held by reference are not supported")
	}
	b, err := base64util.Decode(f.Data)
	if err != nil {
		return Ref{}, fmt.Errorf("imaging: decode an inline image: %w", err)
	}
	ref.Data = b
	return ref, nil
}

func auditOf(a *DecodeAudit, endpoint string) *ext.Audit {
	if a == nil || (len(a.UnknownFields) == 0 && len(a.Presence) == 0 && len(a.Extracts) == 0 && len(a.ProviderScoped) == 0 && !a.DuplicateKeys) {
		return nil
	}
	out := &ext.Audit{}
	for _, f := range a.UnknownFields {
		out.UnknownFields = append(out.UnknownFields, ext.AuditUnknownFields{
			EndpointKey: strPtr(endpoint),
			Surface:     strPtr("request"),
			WirePath:    f.WirePath,
			WireName:    strPtr(f.WireName),
			Reason:      strPtr("sdk_unknown"),
			Value:       f.Value,
		})
	}
	for _, p := range a.Presence {
		out.Presence = append(out.Presence, ext.AuditPresence{SemanticField: p.Mapping, WirePath: p.WirePath, Kind: ext.AuditPresenceKind(p.Kind)})
	}
	for _, e := range a.Extracts {
		out.ExtractedMappings = append(out.ExtractedMappings, ext.AuditExtractedMappings{SemanticField: e.Mapping, WirePath: e.WirePath})
	}
	if len(a.ProviderScoped) > 0 {
		raw, err := json.Marshal(a.ProviderScoped)
		if err != nil {
			panic(fmt.Sprintf("imaging: marshal provider-scoped fields: %v", err))
		}
		out.ProviderScopedFields = raw
	}
	if a.DuplicateKeys {
		out.UnsafeReplayReasons = []ext.AuditUnsafeReplayReasons{ext.AuditUnsafeReplayReasonsReplayUnsafeDuplicateJSONKey}
	}
	return out
}

// RequestFromComposite handles request from composite.
func RequestFromComposite(req *composite.Request, namespace, clientFormat string, streaming bool) (*Request, error) {
	if req.Kind != composite.KindImage || req.Image == nil {
		return nil, fmt.Errorf("imaging: request kind %s carries no image payload", req.Kind)
	}
	p := req.Image
	out := &Request{Model: req.Model, Stream: streaming, Operation: OperationGenerate, ClientFormat: clientFormat, Image: &Params{
		Prompt:      str(p.Prompt),
		Size:        str(p.Size),
		AspectRatio: str(p.AspectRatio),
		Seed:        clonePtr(p.Seed),
	}}
	image := out.Image
	var o *ext.ImageGenerationOptions
	if p.Ext != nil {
		o = p.Ext.ImageGenerationOptions
		if a := p.Ext.Audit; a != nil {
			for _, fact := range a.Presence {
				if fact.SemanticField == "stream.enabled" && fact.Kind == ext.AuditPresenceKindFalse {
					out.StreamFalse = true
				}
			}
		}
	}
	var names []string
	var maskName string
	if o != nil {
		names, maskName = o.SourceFilenames, str(o.MaskFilename)
		if len(names) > 0 && len(names) != len(p.Files) {
			return nil, fmt.Errorf("imaging: ext.ImageGenerationOptions has %d file names for %d files", len(names), len(p.Files))
		}
	}
	for i, f := range p.Files {
		name := ""
		if names != nil {
			name = names[i]
		}
		ref, err := refOf(f, name)
		if err != nil {
			return nil, err
		}
		image.Sources = append(image.Sources, ref)
	}
	if p.Mask != nil {
		ref, err := refOf(*p.Mask, maskName)
		if err != nil {
			return nil, err
		}
		image.Mask = &ref
	}
	if o == nil {

		n := int(p.N)
		image.N = &n
		return out, providerImageOptions(image, p.ProviderOptions, namespace)
	}
	if o.Operation != nil {
		out.Operation = "image." + string(*o.Operation)
	}
	image.N = intPtrOf(o.N)
	image.NegativePrompt = str(o.NegativePrompt)
	image.Resolution = str(o.Resolution)
	image.Quality = str(o.Quality)
	image.Style = str(o.Style)
	image.ResponseFormat = str(o.ResponseFormat)
	image.Background = str(o.Background)
	image.OutputFormat = str(o.OutputFormat)
	image.OutputCompression = intPtrOf(o.OutputCompression)
	image.Moderation = str(o.Moderation)
	image.User = str(o.User)
	image.InputFidelity = str(o.InputFidelity)
	image.PartialImages = intPtrOf(o.PartialImages)
	image.PersonGeneration = str(o.PersonGeneration)
	image.MaskMode = str(o.MaskMode)
	image.EditMode = str(o.EditMode)
	image.Watermark = clonePtr(o.Watermark)
	image.PromptExtend = clonePtr(o.PromptExtend)
	if len(o.Extras) > 0 {
		if err := json.Unmarshal(o.Extras, &image.Extras); err != nil {
			return nil, fmt.Errorf("imaging: ext.ImageGenerationOptions.extras: %w", err)
		}
		if raw, ok := image.Extras[compositeImageParamsExtraKey]; ok {
			var extParams compositeImageParamsExt
			if err := json.Unmarshal(raw, &extParams); err != nil {
				return nil, fmt.Errorf("imaging: ext.ImageGenerationOptions.extras.%s: %w", compositeImageParamsExtraKey, err)
			}
			image.Task = extParams.Task
			image.Complexity = extParams.Complexity
			image.FrameCount = extParams.FrameCount
			image.FrameDurationMs = extParams.FrameDurationMs
			image.SVGModel = extParams.SVGModel
			image.LayerDecomposition = extParams.LayerDecomposition
			image.LayerMaxImages = extParams.LayerMaxImages
			image.LayerTextRecognition = extParams.LayerTextRecognition
			delete(image.Extras, compositeImageParamsExtraKey)
			if len(image.Extras) == 0 {
				image.Extras = nil
			}
		}
	}
	return out, nil
}

func providerImageOptions(image *Params, po map[string]json.RawMessage, namespace string) error {
	raw, ok := po[namespace]
	if !ok {
		return nil
	}
	o := gjson.ParseBytes(raw)
	if !o.IsObject() {
		return fmt.Errorf("imaging: providerOptions.%s is not an object", namespace)
	}
	text := func(key string) string { return o.Get(key).String() }
	number := func(key string) *int {
		if v := o.Get(key); v.Type == gjson.Number {
			n := int(v.Int())
			return &n
		}
		return nil
	}
	switch namespace {
	case "openai":
		image.Quality = text("quality")
		image.Style = text("style")
		image.Background = text("background")
		image.Moderation = text("moderation")
		image.OutputFormat = text("outputFormat")
		image.OutputCompression = number("outputCompression")
		image.InputFidelity = text("inputFidelity")
		image.User = text("user")
		image.PartialImages = number("partialImages")
		image.ResponseFormat = text("responseFormat")
		image.Complexity = text("complexity")
		image.FrameCount = number("frame_count")
		if image.FrameCount == nil {
			image.FrameCount = number("frameCount")
		}
		image.FrameDurationMs = number("frame_duration_ms")
		if image.FrameDurationMs == nil {
			image.FrameDurationMs = number("frameDurationMs")
		}
		if m := o.Get("svg.model").String(); m != "" {
			image.SVGModel = m
		}
	case "xai":
		if image.AspectRatio == "" {
			image.AspectRatio = text("aspect_ratio")
		}
		image.OutputFormat = text("output_format")
		image.Resolution = text("resolution")
		image.Quality = text("quality")
		image.User = text("user")
		if v := o.Get("sync_mode"); v.Exists() {
			image.Extras = map[string]json.RawMessage{"sync_mode": json.RawMessage(v.Raw)}
		}
	}
	return nil
}

// ResponseToComposite handles response to composite.
func ResponseToComposite(resp *Response) (*composite.Response, error) {
	var data []string
	var assets []ext.MediaAsset
	var texts []ext.ImageResponseText
	var layers []compositeImageLayerMeta
	hasLayerMeta := false
	count := int64(0)
	for _, c := range resp.Content {
		if c.Image == nil {
			texts = append(texts, ext.ImageResponseText{Text: c.Text, ImagesBefore: count})
			continue
		}
		image := c.Image
		asset := ext.MediaAsset{
			Role:              ext.MediaAssetRoleImage,
			MIMEType:          strPtr(image.MediaType),
			Format:            strPtr(image.OutputFormat),
			UpstreamURL:       strPtr(image.URL),
			UpstreamExpiresAt: clonePtr(image.ExpiresAt),
			RevisedPrompt:     strPtr(image.RevisedPrompt),
			Quality:           strPtr(image.Quality),
			Size:              strPtr(image.Size),
			Background:        strPtr(image.Background),
			Action:            strPtr(image.Action),
		}
		if image.Width > 0 {
			asset.Width = ptr(int64(image.Width))
		}
		if image.Height > 0 {
			asset.Height = ptr(int64(image.Height))
		}
		if image.URL == "" {
			data = append(data, image.Data)
		}
		lm := compositeImageLayerMeta{
			ZIndex:          clonePtr(image.ZIndex),
			LayerRole:       image.LayerRole,
			BoundingBox:     image.BoundingBox,
			TextRecognition: image.TextRecognition,
		}
		if lm.ZIndex != nil || lm.LayerRole != "" || len(lm.BoundingBox) > 0 || len(lm.TextRecognition) > 0 {
			hasLayerMeta = true
		}
		layers = append(layers, lm)
		assets = append(assets, asset)
		count++
	}
	if data == nil {
		data = []string{}
	}
	images, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	providerMeta := resp.ProviderMetadata
	if hasLayerMeta {
		merged, err := attachCompositeImageLayers(providerMeta, layers)
		if err != nil {
			return nil, err
		}
		providerMeta = merged
	}
	result := v4.ImageModelResult{Images: images, Warnings: []v4.SharedWarning{}, Response: v4.ImageModelResultResponse{ModelID: resp.Model}, ProviderMetadata: providerMeta}
	if resp.Created > 0 {
		result.Response.Timestamp = time.Unix(resp.Created, 0).UTC()
	}
	out := &composite.Response{Kind: composite.KindImage, Image: &composite.ImageResponse{ImageModelResult: result}}
	usage := resp.Usage.Composite()
	usage.Tokens = v4.LanguageModelUsage{
		InputTokens:  v4.LanguageModelUsageInputTokens{Total: usage.Tokens.InputTokens.Total},
		OutputTokens: v4.LanguageModelUsageOutputTokens{Total: usage.Tokens.OutputTokens.Total},
	}
	if resp.Unbilled != nil {
		usage.Ext.Unbilled = resp.Unbilled
	}
	if err := out.SetUsage(usage); err != nil {
		return nil, err
	}

	if resp.Usage.InputTokens == 0 && resp.Usage.OutputTokens == 0 && resp.Usage.TotalTokens == 0 {
		out.Image.Usage = nil
	} else {
		out.Image.Usage.TotalTokens = ptr(resp.Usage.TotalTokens)
	}
	x, err := out.Ext()
	if err != nil {
		return nil, err
	}
	x.MediaAsset = assets
	x.ImageResponseText = texts
	if resp.ID != "" || resp.ProviderResponseID != "" {
		x.ResponseFacts = &ext.ResponseFacts{ResponseID: strPtr(resp.ID), ProviderResponseID: strPtr(resp.ProviderResponseID)}
	}
	if resp.Resource != (Resource{}) || resp.Operation != "" {
		x.GatewayFacts = &ext.GatewayFacts{Resource: &ext.GatewayFactsResource{ID: strPtr(resp.Resource.ID), Status: strPtr(resp.Resource.Status), OperationID: strPtr(resp.Operation)}}
	}
	if len(resp.Audit) > 0 || len(resp.Extracts) > 0 {
		a := &ext.Audit{}
		for _, e := range resp.Audit {
			a.FieldAudit = append(a.FieldAudit, ext.AuditFieldAudit{Direction: strPtr("response"), Kind: strPtr(e.Kind), WirePath: e.WirePath, WireName: strPtr(e.WireName), Reason: strPtr(e.Reason)})
		}
		for _, e := range resp.Extracts {
			a.ExtractedMappings = append(a.ExtractedMappings, ext.AuditExtractedMappings{SemanticField: e.Mapping, WirePath: e.WirePath})
		}
		x.Audit = a
	}
	return out, nil
}

// ResponseFromComposite handles response from composite.
func ResponseFromComposite(resp *composite.Response, request []byte) (*Response, error) {
	if resp.Kind != composite.KindImage || resp.Image == nil {
		return nil, fmt.Errorf("imaging: response kind %s carries no image payload", resp.Kind)
	}
	p := resp.Image
	var data []string
	if len(p.Images) > 0 {
		if err := json.Unmarshal(p.Images, &data); err != nil {
			return nil, fmt.Errorf("imaging: the V4 images are not base64 strings: %w", err)
		}
	}
	out := &Response{Model: p.Response.ModelID}
	if !p.Response.Timestamp.IsZero() {
		out.Created = p.Response.Timestamp.Unix()
	}
	u, err := resp.Usage()
	if err != nil {
		return nil, err
	}
	out.Usage = usageFromComposite(u)
	if p.Usage != nil && p.Usage.TotalTokens != nil {
		out.Usage.TotalTokens = *p.Usage.TotalTokens
	}
	out.Unbilled = u.Ext.Unbilled
	var x composite.ResponseExt
	if p.Ext != nil {
		x = *p.Ext
	}
	if f := x.ResponseFacts; f != nil {
		out.ID, out.ProviderResponseID = str(f.ResponseID), str(f.ProviderResponseID)
	}
	if g := x.GatewayFacts; g != nil && g.Resource != nil {
		out.Resource = Resource{ID: str(g.Resource.ID), Status: str(g.Resource.Status)}
		out.Operation = str(g.Resource.OperationID)
	}
	if a := x.Audit; a != nil {
		for _, e := range a.FieldAudit {
			out.Audit = append(out.Audit, AuditEntry{Kind: str(e.Kind), WirePath: e.WirePath, WireName: str(e.WireName), Reason: str(e.Reason)})
		}
		for _, e := range a.ExtractedMappings {
			out.Extracts = append(out.Extracts, Extract{Mapping: e.SemanticField, WirePath: e.WirePath})
		}
	}
	var images []Image
	if x.MediaAsset == nil {
		for _, d := range data {
			images = append(images, base64Image(d, ""))
		}
	} else {
		next := 0
		for _, a := range x.MediaAsset {
			if a.Role != ext.MediaAssetRoleImage {
				return nil, fmt.Errorf("imaging: an image response carries a %s asset", a.Role)
			}
			image := Image{
				URL:           str(a.UpstreamURL),
				MediaType:     str(a.MIMEType),
				Width:         int(deref(a.Width)),
				Height:        int(deref(a.Height)),
				RevisedPrompt: str(a.RevisedPrompt),
				Quality:       str(a.Quality),
				Size:          str(a.Size),
				Background:    str(a.Background),
				OutputFormat:  str(a.Format),
				Action:        str(a.Action),
				ExpiresAt:     clonePtr(a.UpstreamExpiresAt),
			}
			if image.URL == "" {
				if next >= len(data) {
					return nil, fmt.Errorf("imaging: %d image assets without an address for %d V4 images", next+1, len(data))
				}
				image.Data = data[next]
				next++
			}
			images = append(images, image)
		}
		if next != len(data) {
			return nil, fmt.Errorf("imaging: %d V4 images for %d image assets without an address", len(data), next)
		}
	}
	if len(p.ProviderMetadata) > 0 {
		xaiImages := gjson.GetBytes(p.ProviderMetadata, "xai.images").Array()
		for i := 0; i < len(images) && i < len(xaiImages); i++ {
			if fo := xaiImages[i].Get("file_output"); fo.Exists() && fo.Type != gjson.Null {
				images[i].FileOutput = json.RawMessage(fo.Raw)
			}
			if se := xaiImages[i].Get("storage_error"); se.Exists() && se.Type != gjson.Null {
				images[i].StorageError = json.RawMessage(se.Raw)
			}
		}
		if si := gjson.GetBytes(p.ProviderMetadata, "openai.safetyIdentifier"); si.Type == gjson.String {
			out.SafetyIdentifier = si.Str
		}
		if pfr := gjson.GetBytes(p.ProviderMetadata, "openai.promptFilterResults"); pfr.Exists() && pfr.Type != gjson.Null {
			out.PromptFilterResults = json.RawMessage(pfr.Raw)
		}
		oaiImages := gjson.GetBytes(p.ProviderMetadata, "openai.images").Array()
		for i := 0; i < len(images) && i < len(oaiImages); i++ {
			if cfr := oaiImages[i].Get("contentFilterResults"); cfr.Exists() && cfr.Type != gjson.Null {
				images[i].ContentFilterResults = json.RawMessage(cfr.Raw)
			}
		}
		if layersRaw := gjson.GetBytes(p.ProviderMetadata, compositeImageLayersMetaKey); layersRaw.IsArray() {
			var layers []compositeImageLayerMeta
			if err := json.Unmarshal([]byte(layersRaw.Raw), &layers); err == nil {
				for i := 0; i < len(images) && i < len(layers); i++ {
					images[i].ZIndex = clonePtr(layers[i].ZIndex)
					images[i].LayerRole = layers[i].LayerRole
					images[i].BoundingBox = layers[i].BoundingBox
					images[i].TextRecognition = layers[i].TextRecognition
				}
			}
		}
	}
	texts := append([]ext.ImageResponseText(nil), x.ImageResponseText...)
	sort.SliceStable(texts, func(i, j int) bool { return texts[i].ImagesBefore < texts[j].ImagesBefore })
	t := 0
	for i := range images {
		for ; t < len(texts) && texts[t].ImagesBefore <= int64(i); t++ {
			out.Content = append(out.Content, Content{Text: texts[t].Text})
		}
		out.Content = append(out.Content, Content{Image: &images[i]})
	}
	for ; t < len(texts); t++ {
		out.Content = append(out.Content, Content{Text: texts[t].Text})
	}
	if len(request) > 0 {
		out.ResponseFormat = gjson.GetBytes(request, "ext.ImageGenerationOptions.responseFormat").String()
	}
	return out, nil
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func int64PtrOf(p *int) *int64 {
	if p == nil {
		return nil
	}
	v := int64(*p)
	return &v
}

func intPtrOf(p *int64) *int {
	if p == nil {
		return nil
	}
	v := int(*p)
	return &v
}

const (
	compositeImageParamsExtraKey = "__cchp_image_ext"
	compositeImageLayersMetaKey  = "cchp_layers"
)

type compositeImageParamsExt struct {
	Task                 string `json:"task,omitempty"`
	Complexity           string `json:"complexity,omitempty"`
	FrameCount           *int   `json:"frame_count,omitempty"`
	FrameDurationMs      *int   `json:"frame_duration_ms,omitempty"`
	SVGModel             string `json:"svg_model,omitempty"`
	LayerDecomposition   *bool  `json:"layer_decomposition,omitempty"`
	LayerMaxImages       *int   `json:"layer_max_images,omitempty"`
	LayerTextRecognition *bool  `json:"layer_text_recognition,omitempty"`
}

type compositeImageLayerMeta struct {
	ZIndex          *int            `json:"z_index,omitempty"`
	LayerRole       string          `json:"layer_role,omitempty"`
	BoundingBox     json.RawMessage `json:"bounding_box,omitempty"`
	TextRecognition json.RawMessage `json:"text_recognition,omitempty"`
}

func hasExtendedImageParams(p *Params) bool {
	if p == nil {
		return false
	}
	return p.Task != "" ||
		p.Complexity != "" ||
		p.FrameCount != nil ||
		p.FrameDurationMs != nil ||
		p.SVGModel != "" ||
		p.LayerDecomposition != nil ||
		p.LayerMaxImages != nil ||
		p.LayerTextRecognition != nil
}

func attachCompositeImageLayers(existing json.RawMessage, layers []compositeImageLayerMeta) (json.RawMessage, error) {
	obj := map[string]json.RawMessage{}
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &obj)
	}
	rawLayers, err := json.Marshal(layers)
	if err != nil {
		return nil, err
	}
	obj[compositeImageLayersMetaKey] = rawLayers
	return json.Marshal(obj)
}
