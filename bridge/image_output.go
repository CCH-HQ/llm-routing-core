// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"strings"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
)

var interactionsImageSizes = map[string]string{
	canonical.ImageResolution05K: "512",
	canonical.ImageResolution1K:  "1K",
	canonical.ImageResolution2K:  "2K",
	canonical.ImageResolution4K:  "4K",
	canonical.ImageResolution8K:  "8K",
}

const interactionsImageMediaTypeJPEG = "image/jpeg"
const interactionsImageMediaTypePNG = "image/png"

func (a *Adapter) imageOutput(req *canonical.Request, lang *composite.LanguageRequest) {
	image := req.Image
	isV1 := strings.HasSuffix(a.endpoint, "~v1")
	entry := map[string]any{"type": "image"}
	aspect := strings.TrimSpace(image.AspectRatio)
	w, h, sized := canonical.ParseImageSize(image.Size)
	if aspect == "" && sized {
		aspect = canonical.NearestAspectRatio(w, h, canonical.GeminiImageAspectRatios)
	}
	if aspect != "" {
		entry["aspectRatio"] = aspect
	}
	resolution := strings.TrimSpace(image.Resolution)
	if resolution == "" && sized {
		resolution = canonical.ImageResolutionFor(max(w, h))
	}
	if resolution != "" {
		if size, ok := interactionsImageSizes[resolution]; ok {
			entry["imageSize"] = size
		} else {
			entry["imageSize"] = resolution
		}
	}
	bg := strings.ToLower(strings.TrimSpace(image.Background))
	bgDropped := false
	if bg != "" {
		if bg == "transparent" && isV1 {
			bgDropped = true
		} else {
			entry["background"] = bg
		}
	}
	mediaType := canonical.ImageFormatMediaType(image.OutputFormat)
	mediaSupported := mediaType == interactionsImageMediaTypeJPEG || (!isV1 && mediaType == interactionsImageMediaTypePNG)
	jpegCoerced := false
	if bg == "transparent" && !isV1 {
		if mediaType == interactionsImageMediaTypeJPEG {
			jpegCoerced = true
		}
		entry["mimeType"] = interactionsImageMediaTypePNG
	} else if mediaSupported {
		entry["mimeType"] = mediaType
	}
	if lang.Seed == nil && image.Seed != nil {
		lang.Seed = clonePtr(image.Seed)
	}
	opts := map[string]any{
		"responseFormat": []map[string]any{{"type": "text"}, entry},
	}
	task := strings.TrimSpace(image.Task)
	if task == "" {
		if raw, ok := image.Extras["task"]; ok {
			var t string
			if err := sonic.Unmarshal(raw, &t); err == nil {
				task = strings.TrimSpace(t)
			}
		}
	}
	if task != "" {
		opts["imageConfig"] = map[string]any{"task": strings.ToLower(task)}
	}
	lang.ProviderOptions = mergeOptions(lang.ProviderOptions, a.spec.namespace, opts)
	formatReason := ""
	switch {
	case strings.EqualFold(strings.TrimSpace(image.OutputFormat), "gif"):
		formatReason = "google interactions api does not support gif output_format"
	case mediaType != "" && !mediaSupported:
		formatReason = "google interactions image output does not support " + strings.ToLower(strings.TrimSpace(image.OutputFormat))
	case jpegCoerced:
		formatReason = "google interactions background=transparent requires image/png; coerced image/jpeg to image/png"
	}
	dropped := []struct {
		name   string
		set    bool
		reason string
	}{
		{"negative_prompt", image.NegativePrompt != "", ""},
		{"quality", image.Quality != "", ""},
		{"style", image.Style != "", ""},
		{"background", bgDropped, "google interactions v1 does not support background=transparent (requires image/png)"},
		{"partial_images", image.PartialImages != nil, ""},
		{"output_format", formatReason != "", formatReason},
		{"output_compression", image.OutputCompression != nil, ""},
		{"person_generation", image.PersonGeneration != "", ""},
		{"complexity", image.Complexity != "", ""},
		{"frame_count", image.FrameCount != nil, ""},
		{"frame_duration_ms", image.FrameDurationMs != nil, ""},
		{"svg_model", image.SVGModel != "", ""},
		{"layer_decomposition", image.LayerDecomposition != nil, ""},
		{"layer_max_images", image.LayerMaxImages != nil, ""},
		{"layer_text_recognition", image.LayerTextRecognition != nil, ""},
	}
	for _, d := range dropped {
		if d.set {
			reason := d.reason
			if reason == "" {
				reason = "google interactions image output has no " + d.name
			}
			a.audit(req, "$.image."+d.name, canonical.FieldAuditKindLossy, reason)
		}
	}
}
