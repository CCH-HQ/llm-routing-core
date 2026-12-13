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
	if bg := strings.ToLower(strings.TrimSpace(image.Background)); bg != "" {
		entry["background"] = bg
	}
	mediaType := canonical.ImageFormatMediaType(image.OutputFormat)
	mediaSupported := mediaType == interactionsImageMediaTypeJPEG || (!isV1 && mediaType == interactionsImageMediaTypePNG)
	if mediaSupported {
		entry["mimeType"] = mediaType
	}
	if lang.Seed == nil && image.Seed != nil {
		lang.Seed = clonePtr(image.Seed)
	}
	opts := map[string]any{
		"responseFormat": []map[string]any{{"type": "text"}, entry},
	}
	if raw, ok := image.Extras["task"]; ok {
		var task string
		if err := sonic.Unmarshal(raw, &task); err == nil && strings.TrimSpace(task) != "" {
			opts["imageConfig"] = map[string]any{"task": strings.ToLower(strings.TrimSpace(task))}
		}
	}
	lang.ProviderOptions = mergeOptions(lang.ProviderOptions, a.spec.namespace, opts)
	dropped := []struct {
		name string
		set  bool
	}{
		{"negative_prompt", image.NegativePrompt != ""},
		{"quality", image.Quality != ""},
		{"style", image.Style != ""},
		{"partial_images", image.PartialImages != nil},
		{"output_format", mediaType != "" && !mediaSupported},
		{"output_compression", image.OutputCompression != nil},
		{"person_generation", image.PersonGeneration != ""},
	}
	for _, d := range dropped {
		if d.set {
			a.audit(req, "$.image."+d.name, canonical.FieldAuditKindLossy, "google interactions image output has no "+d.name)
		}
	}
}
