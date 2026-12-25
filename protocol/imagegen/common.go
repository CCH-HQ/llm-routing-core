// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imagegen

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

var requestJSON = jsonfacts.Encode

func projectPromptMessage(req *canonical.Request) error {
	image := req.Image
	content := make([]canonical.ContentBlock, 0, 1+len(image.SourceImages))
	if strings.TrimSpace(image.Prompt) != "" {
		content = append(content, canonical.ContentBlock{Type: canonical.ContentTypeText, Text: image.Prompt})
	}
	for _, ref := range image.SourceImages {
		if len(ref.Inline) == 0 && ref.BodyRef == nil && !canonical.IsRemoteImageURL(ref.SourcePath) {
			continue
		}
		ic, err := ref.ImageContent()
		if err != nil {
			return fmt.Errorf("image reference: %w", err)
		}
		content = append(content, canonical.ContentBlock{Type: canonical.ContentTypeImage, Image: &ic})
	}
	if len(content) > 0 {
		req.Messages = []canonical.Message{{Role: canonical.RoleUser, Content: content}}
	}
	return nil
}

func refFromWire(value string) (canonical.MediaRef, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return canonical.MediaRef{}, fmt.Errorf("empty image reference")
	}
	if canonical.IsRemoteImageURL(value) {
		return canonical.MediaRef{Kind: canonical.MediaKindImage, SourcePath: value, MIMEType: "image/png"}, nil
	}
	return canonical.MediaRefFromImage(canonical.ImageContent{Data: value})
}

func isHTTPImageURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

func wireImageValue(ref canonical.MediaRef) (string, error) {
	ic, err := ref.ImageContent()
	if err != nil {
		return "", err
	}
	if ic.URL != "" {
		if !isHTTPImageURL(ic.URL) {
			return "", routingerr.New(routingerr.KindUnprocessable, "target image endpoint requires an http(s) URL or inline image bytes")
		}
		return ic.URL, nil
	}
	return ic.Data, nil
}

func wireImageBase64(field string, ref canonical.MediaRef) (string, error) {
	data, err := ref.ReadBytes()
	if err != nil {
		return "", routingerr.Wrap(routingerr.KindUnprocessable, field+" needs the image bytes; a remote image address cannot be converted", err)
	}
	return base64.StdEncoding.EncodeToString(data), nil
}

func imageResponse(operationID, model string, created int64, images []canonical.ImageContent) *canonical.Response {
	message := canonical.Message{Role: canonical.RoleAssistant}
	for i := range images {
		image := images[i]
		message.Content = append(message.Content, canonical.ContentBlock{Type: canonical.ContentTypeImage, Image: &image})
	}
	resp := &canonical.Response{
		Model:      model,
		Choices:    []canonical.Choice{{Index: 0, Message: message}},
		StopReason: canonical.StopReasonEnd,
		Resource:   canonical.CanonicalResource{OperationID: operationID},
	}
	if created > 0 {
		resp.Resource.Timestamp = strconv.FormatInt(created, 10)
	}
	return resp
}

func responseImages(resp *canonical.Response) []canonical.ImageContent {
	var out []canonical.ImageContent
	for _, choice := range resp.Choices {
		for _, block := range choice.Message.Content {
			if block.Type == canonical.ContentTypeImage && block.Image != nil {
				out = append(out, *block.Image)
			}
		}
	}
	return out
}

func responseCreated(resp *canonical.Response) int64 {
	if ts, err := strconv.ParseInt(resp.Resource.Timestamp, 10, 64); err == nil && ts > 0 {
		return ts
	}
	return time.Now().Unix()
}

func urlImage(url, outputFormat string, created int64, ttl time.Duration) canonical.ImageContent {
	image := canonical.ImageContent{URL: url, MediaType: canonical.ImageMediaType(outputFormat, ""), OutputFormat: outputFormat}
	if ttl > 0 {
		base := time.Now()
		if created > 0 {
			base = time.Unix(created, 0)
		}
		expires := base.Add(ttl).UTC()
		image.ExpiresAt = &expires
	}
	return image
}

func base64Image(data, outputFormat string) canonical.ImageContent {
	image := canonical.ImageContent{Data: data, MediaType: canonical.ImageMediaType(outputFormat, data), OutputFormat: outputFormat}
	if w, h, ok := canonical.DecodeImageDimensions(data); ok {
		image.Width, image.Height = int(w), int(h)
	}
	return image
}

func imageUsage(images []canonical.ImageContent, size, quality string) canonical.Usage {
	var u canonical.Usage
	for _, image := range images {
		fact := canonical.ImageOutputFact{Count: 1, Width: int64(image.Width), Height: int64(image.Height), Quality: firstNonEmpty(image.Quality, quality)}
		if fact.Width <= 0 || fact.Height <= 0 {
			fact.Width, fact.Height, _ = canonical.ParseImageSize(firstNonEmpty(image.Size, size))
		}
		u.AddImageOutput(fact)
	}
	return u
}

func filteredAudit(ep *catgen.Endpoint, wirePath, reason string) canonical.FieldAuditEntry {
	return canonical.FieldAuditEntry{
		Direction:     "response",
		SDKType:       ep.Provider,
		RequestFormat: ep.Format,
		EndpointType:  ep.EndpointType,
		Operation:     ep.Operation,
		EndpointID:    ep.Key,
		WireLocation:  "body",
		WirePath:      wirePath,
		Kind:          canonical.FieldAuditKindImageNotDelivered,
		Reason:        reason,
	}
}

func decodeJSONObject(what string, body []byte) (gjson.Result, error) {
	if !gjson.ValidBytes(body) {
		return gjson.Result{}, routingerr.New(routingerr.KindInvalidParam, what+" is not valid JSON")
	}
	doc := gjson.ParseBytes(body)
	if !doc.IsObject() {
		return gjson.Result{}, routingerr.New(routingerr.KindInvalidParam, what+" must be a JSON object")
	}
	return doc, nil
}

func intPtr(doc gjson.Result, path string) (*int, error) {
	v := doc.Get(path)
	if !v.Exists() || v.Type == gjson.Null {
		return nil, nil
	}
	if v.Type != gjson.Number {
		return nil, routingerr.New(routingerr.KindInvalidParam, path+" must be a number")
	}
	n := int(v.Int())
	return &n, nil
}

func int64Ptr(doc gjson.Result, path string) (*int64, error) {
	v := doc.Get(path)
	if !v.Exists() || v.Type == gjson.Null {
		return nil, nil
	}
	if v.Type != gjson.Number {
		return nil, routingerr.New(routingerr.KindInvalidParam, path+" must be a number")
	}
	n := v.Int()
	return &n, nil
}

func boolPtr(doc gjson.Result, path string) (*bool, error) {
	v := doc.Get(path)
	if !v.Exists() || v.Type == gjson.Null {
		return nil, nil
	}
	if v.Type != gjson.True && v.Type != gjson.False {
		return nil, routingerr.New(routingerr.KindInvalidParam, path+" must be a boolean")
	}
	b := v.Bool()
	return &b, nil
}

func stringField(doc gjson.Result, path string) (string, error) {
	v := doc.Get(path)
	if !v.Exists() || v.Type == gjson.Null {
		return "", nil
	}
	if v.Type != gjson.String {
		return "", routingerr.New(routingerr.KindInvalidParam, path+" must be a string")
	}
	return v.String(), nil
}

func extrasOf(doc gjson.Result, known map[string]bool) canonical.Extras {
	var out canonical.Extras
	doc.ForEach(func(key, value gjson.Result) bool {
		if known[key.String()] {
			return true
		}
		if out == nil {
			out = canonical.Extras{}
		}
		out[key.String()] = json.RawMessage(value.Raw)
		return true
	})
	return out
}

func imageDims(image *canonical.ImageRequest) (int64, int64) {
	return canonical.ImageRequestDimensions(image)
}

func requestAspectRatio(image *canonical.ImageRequest, allowed []string) string {
	if image.AspectRatio != "" {
		if len(allowed) == 0 {
			return image.AspectRatio
		}
		if w, h, ok := canonical.ParseAspectRatio(image.AspectRatio); ok {
			return canonical.NearestAspectRatio(w, h, allowed)
		}
	}
	w, h := imageDims(image)
	if w <= 0 || h <= 0 {
		return ""
	}
	if len(allowed) == 0 {
		g := gcd(w, h)
		return strconv.FormatInt(w/g, 10) + ":" + strconv.FormatInt(h/g, 10)
	}
	return canonical.NearestAspectRatio(w, h, allowed)
}

func gcd(a, b int64) int64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func addImageLossy(req *canonical.Request, format, wireName, reason string) {
	req.FieldAudit = append(req.FieldAudit, canonical.FieldAuditEntry{
		Direction:     "request",
		RequestFormat: format,
		EndpointType:  "image",
		WireLocation:  "body",
		WirePath:      "$.image." + wireName,
		WireName:      wireName,
		Kind:          canonical.FieldAuditKindLossy,
		Reason:        reason,
	})
}

func recordLossy(req *canonical.Request, format string, fields map[string]bool) {
	image := req.Image
	check := func(name string, present bool) {
		if present && !fields[name] {
			req.FieldAudit = append(req.FieldAudit, canonical.FieldAuditEntry{
				Direction:     "request",
				RequestFormat: format,
				EndpointType:  "image",
				WireLocation:  "body",
				WirePath:      "$.image." + name,
				WireName:      name,
				Kind:          canonical.FieldAuditKindLossy,
				Reason:        format + " has no " + name + " parameter",
			})
		}
	}
	check("negative_prompt", image.NegativePrompt != "")
	check("seed", image.Seed != nil)
	check("mask", image.Mask != nil)
	check("quality", image.Quality != "")
	check("style", image.Style != "")
	check("background", image.Background != "")
	check("watermark", image.Watermark != nil)
	check("prompt_extend", image.PromptExtend != nil)
	check("n", image.N != nil && *image.N > 1)
	check("reference_images", len(image.SourceImages) > 0)
	check("output_format", image.OutputFormat != "")
	check("output_compression", image.OutputCompression != nil)
	check("task", image.Task != "")
	check("complexity", image.Complexity != "")
	check("frame_count", image.FrameCount != nil)
	check("frame_duration_ms", image.FrameDurationMs != nil)
	check("svg_model", image.SVGModel != "")
	check("layer_decomposition", image.LayerDecomposition != nil)
	check("layer_max_images", image.LayerMaxImages != nil)
	check("layer_text_recognition", image.LayerTextRecognition != nil)
	check("user", req.ClientFormat == canonical.FormatOpenAI && len(image.Extras["safety_identifier"]) > 0 && len(image.Extras["user"]) > 0)
}
