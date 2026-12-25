// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var requestJSON = sonic.Config{SortMapKeys: true}.Froze()

type InvalidRequestError struct {
	Reason string
	Err    error
}

func (e *InvalidRequestError) Error() string {
	if e.Err != nil {
		return e.Reason + ": " + e.Err.Error()
	}
	return e.Reason
}

func (e *InvalidRequestError) Unwrap() error { return e.Err }

func invalid(reason string) error { return &InvalidRequestError{Reason: reason} }

func invalidWrap(reason string, err error) error {
	return &InvalidRequestError{Reason: reason, Err: err}
}

type UpstreamError struct {
	Reason string
	Err    error
}

func (e *UpstreamError) Error() string {
	if e.Err != nil {
		return e.Reason + ": " + e.Err.Error()
	}
	return e.Reason
}

func (e *UpstreamError) Unwrap() error { return e.Err }

func unprocessable(reason string) error {
	return &structure.UnprocessableError{Reason: reason}
}

func refFromWire(value string) (Ref, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return Ref{}, fmt.Errorf("empty image reference")
	}
	if IsRemoteURL(value) {
		return Ref{Source: value, MIMEType: "image/png"}, nil
	}
	return RefFromImage("", value, "")
}

func isHTTPImageURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

func wireImageValue(ref Ref) (string, error) {
	url, data, _, err := ref.Content()
	if err != nil {
		return "", err
	}
	if url != "" {
		if !isHTTPImageURL(url) {
			return "", unprocessable("target image endpoint requires an http(s) URL or inline image bytes")
		}
		return url, nil
	}
	return data, nil
}

func wireImageBase64(field string, ref Ref) (string, error) {
	data, err := ref.Bytes()
	if err != nil {
		return "", unprocessable(field + " needs the image bytes; a remote image address cannot be converted")
	}
	return base64.StdEncoding.EncodeToString(data), nil
}

func imageResponse(operation, model string, created int64, images []Image) *Response {
	resp := &Response{Model: model, Operation: operation, Created: max(created, 0)}
	for i := range images {
		image := images[i]
		resp.Content = append(resp.Content, Content{Image: &image})
	}
	return resp
}

func responseCreated(resp *Response) int64 {
	if resp.Created > 0 {
		return resp.Created
	}
	return time.Now().Unix()
}

func urlImage(url, outputFormat string, created int64, ttl time.Duration) Image {
	image := Image{URL: url, MediaType: MediaType(outputFormat, ""), OutputFormat: outputFormat}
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

func base64Image(data, outputFormat string) Image {
	image := Image{Data: data, MediaType: MediaType(outputFormat, data), OutputFormat: outputFormat}
	if w, h, ok := DecodeDimensions(data); ok {
		image.Width, image.Height = int(w), int(h)
	}
	return image
}

func filteredAudit(wirePath, reason string) AuditEntry {
	return AuditEntry{Kind: AuditImageNotDelivered, WirePath: wirePath, Reason: reason}
}

func decodeJSONObject(what string, body []byte) (gjson.Result, error) {
	if !gjson.ValidBytes(body) {
		return gjson.Result{}, invalid(what + " is not valid JSON")
	}
	doc := gjson.ParseBytes(body)
	if !doc.IsObject() {
		return gjson.Result{}, invalid(what + " must be a JSON object")
	}
	return doc, nil
}

func intPtr(doc gjson.Result, path string) (*int, error) {
	v := doc.Get(path)
	if !v.Exists() || v.Type == gjson.Null {
		return nil, nil
	}
	if v.Type != gjson.Number {
		return nil, invalid(path + " must be a number")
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
		return nil, invalid(path + " must be a number")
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
		return nil, invalid(path + " must be a boolean")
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
		return "", invalid(path + " must be a string")
	}
	return v.String(), nil
}

func extrasOf(doc gjson.Result, known map[string]bool) map[string]json.RawMessage {
	var out map[string]json.RawMessage
	doc.ForEach(func(key, value gjson.Result) bool {
		if known[key.String()] {
			return true
		}
		if out == nil {
			out = map[string]json.RawMessage{}
		}
		out[key.String()] = json.RawMessage(value.Raw)
		return true
	})
	return out
}

func requestAspectRatio(image *Params, allowed []string) string {
	if image.AspectRatio != "" {
		if len(allowed) == 0 {
			return image.AspectRatio
		}
		if w, h, ok := ParseAspectRatio(image.AspectRatio); ok {
			return NearestAspectRatio(w, h, allowed)
		}
	}
	w, h := image.Dimensions()
	if w <= 0 || h <= 0 {
		return ""
	}
	if len(allowed) == 0 {
		g := gcd(w, h)
		return strconv.FormatInt(w/g, 10) + ":" + strconv.FormatInt(h/g, 10)
	}
	return NearestAspectRatio(w, h, allowed)
}

func recordLossy(audit Auditor, image *Params, format string, fields map[string]bool) {
	check := func(name string, present bool) {
		if present && !fields[name] {
			audit.AuditLossy("$.image."+name, format+" has no "+name+" parameter")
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
	check("reference_images", len(image.Sources) > 0)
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
	check("user", len(image.Extras["safety_identifier"]) > 0 && len(image.Extras["user"]) > 0)
}

func ownExtras(req *Request, format string) map[string]json.RawMessage {
	if req.ClientFormat != format {
		return nil
	}
	return req.Image.Extras
}

func endpointAsync(ep *catgen.Endpoint) bool { return ep.AsyncTask != nil }
