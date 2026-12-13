// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package googlevideo provides googlevideo primitives.
package googlevideo

import (
	"encoding/json"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath = "pkg/convert/google_video."
	codecID = "google_video"
)

var resolutions = map[string]string{"1280x720": "720p", "1920x1080": "1080p", "3840x2160": "4k"}

var tiers = map[string]bool{"720p": true, "1080p": true, "4k": true}

var veoSeconds = map[int64]bool{4: true, 6: true, 8: true}

var skippedOptions = map[string]bool{
	"pollIntervalMs": true, "pollTimeoutMs": true, "personGeneration": true, "negativePrompt": true, "referenceImages": true,
	"enhancePrompt": true, "generateAudio": true, "video": true, "gcsOutputDirectory": true,
}

func vertex(endpoint string) bool { return strings.HasSuffix(endpoint, "~vertex") }

func namespaces(endpoint string) []string {
	if vertex(endpoint) {
		return []string{"googleVertex", "vertex"}
	}
	return []string{"google"}
}

func googleImage(x *structure.Exchange, f v4.VideoModelFile, feature string) map[string]any {
	if f.Type == v4.VideoModelFileTypeURL {
		url := mediaformat.Str(f.URL)
		if strings.HasPrefix(url, "gs://") {
			return map[string]any{"gcsUri": url, "mimeType": "image/png"}
		}
		mediaformat.Unsupported(x, feature, "Veo requires base64-encoded images or GCS URIs; the URL "+url+" was ignored")
		return nil
	}
	mt := mediaformat.Str(f.MediaType)
	if mt == "" {
		mt = "image/png"
	}
	return map[string]any{"bytesBase64Encoded": f.Data, "mimeType": mt}
}

func options(v *composite.VideoRequest, endpoint string) (map[string]json.RawMessage, error) {
	out := map[string]json.RawMessage{}
	nss := namespaces(endpoint)
	for i := len(nss) - 1; i >= 0; i-- {
		raw, ok := v.ProviderOptions[nss[i]]
		if !ok || string(raw) == "null" {
			continue
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, err
		}
		for k, val := range m {
			out[k] = val
		}
	}
	return out, nil
}

func present(raw json.RawMessage) bool { return len(raw) > 0 && string(raw) != "null" }

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	v, err := mediaformat.Video(x)
	if err != nil {
		return err
	}
	endpoint := x.Call.Endpoint
	cross := x.Call.ClientCodec != "" && x.Call.ClientCodec != codecID
	po, err := options(v, endpoint)
	if err != nil {
		return err
	}
	instance := map[string]any{}
	if v.Prompt != nil {
		instance["prompt"] = *v.Prompt
	}
	if start := mediaformat.StartImage(v); start != nil {
		if img := googleImage(x, *start, "image"); img != nil {
			instance["image"] = img
		}
	}
	if last := mediaformat.LastFrame(v); last != nil {
		if img := googleImage(x, *last, "frameImages.last_frame"); img != nil {
			instance["lastFrame"] = img
		}
	}
	if len(v.FrameImages) == 0 && len(v.InputReferences) > 0 {
		var out []map[string]any
		for _, r := range v.InputReferences {
			if mediaformat.MediaKind(r) != "image" {
				mediaformat.Unsupported(x, "inputReferences", "Veo takes image references only; a "+mediaformat.MediaKind(r)+" reference was ignored")
				continue
			}
			if img := googleImage(x, r, "inputReferences"); img != nil {
				out = append(out, map[string]any{"image": img, "referenceType": "asset"})
			}
		}
		if len(out) > 0 {
			instance["referenceImages"] = out
		}
	} else if raw := po["referenceImages"]; present(raw) {
		var out []any
		for _, r := range gjson.ParseBytes(raw).Array() {
			switch {
			case r.Get("bytesBase64Encoded").Exists():
				out = append(out, map[string]any{"image": map[string]any{"bytesBase64Encoded": r.Get("bytesBase64Encoded").String(), "mimeType": "image/png"}, "referenceType": "asset"})
			case r.Get("gcsUri").Exists():
				out = append(out, map[string]any{"image": map[string]any{"gcsUri": r.Get("gcsUri").String(), "mimeType": "image/png"}, "referenceType": "asset"})
			default:
				out = append(out, json.RawMessage(r.Raw))
			}
		}
		instance["referenceImages"] = out
	}
	if raw := po["video"]; present(raw) {

		instance["video"] = raw
	}
	params := map[string]any{"sampleCount": v.N}
	if v.AspectRatio != nil {
		params["aspectRatio"] = *v.AspectRatio
	}
	encodeResolution(x, v, params)
	if v.Duration != nil {
		_, positive := mediashape.Number(v.Duration)
		s, whole := mediashape.WholeSeconds(v.Duration)
		switch {
		case cross && (!whole || !veoSeconds[s]):
			mediaformat.Unsupported(x, "duration", "Veo takes 4, 6 or 8 seconds; the duration "+string(*v.Duration)+" was dropped")
		case positive:
			params["durationSeconds"] = json.RawMessage(*v.Duration)
		}
	} else if s, whole, ok := mediaformat.WholeSeconds(v); ok {
		if whole && veoSeconds[s] {
			params["durationSeconds"] = s
		} else {
			mediaformat.Unsupported(x, "ext.VideoGenerationOptions.frames", "Veo takes 4, 6 or 8 seconds; the frame count was dropped")
		}
	}
	if v.Seed != nil && *v.Seed != 0 {
		params["seed"] = *v.Seed
	}
	opts := mediashape.Options(v)
	handled := []string{mediaformat.OptNegativePrompt, mediaformat.OptPersonGeneration, mediaformat.OptEnhancePrompt}
	setOption(params, "negativePrompt", po, func() any {
		if opts != nil && opts.NegativePrompt != nil {
			return *opts.NegativePrompt
		}
		return nil
	})
	setOption(params, "personGeneration", po, func() any {
		if opts != nil && opts.PersonGeneration != nil {
			return *opts.PersonGeneration
		}
		return nil
	})
	setOption(params, "enhancePrompt", po, func() any {
		if opts != nil && opts.EnhancePrompt != nil {
			return *opts.EnhancePrompt
		}
		return nil
	})
	switch {
	case vertex(endpoint):
		setOption(params, "generateAudio", po, func() any {
			if v.GenerateAudio != nil {
				return *v.GenerateAudio
			}
			return nil
		})
		if raw, ok := po["gcsOutputDirectory"]; ok && present(raw) && !present(po["storageUri"]) {
			params["storageUri"] = raw
		}
	case v.GenerateAudio != nil && !*v.GenerateAudio:
		mediaformat.Unsupported(x, "generateAudio", "Veo on the Gemini API always generates audio")
	}
	for k, raw := range po {
		if !skippedOptions[k] && present(raw) {
			params[k] = raw
		}
	}
	if cross {
		mediaformat.UnsupportedCommon(x, v, "fps")
		mediaformat.UnsupportedOptions(x, v, handled...)
		foreign := map[string]json.RawMessage{}
		for ns, raw := range v.ProviderOptions {
			if !contains(namespaces(endpoint), ns) {
				foreign[ns] = raw
			}
		}
		mediaformat.ForeignOptions(x, foreign, "")
	}
	if err := x.Wire.Set("instances", []map[string]any{instance}); err != nil {
		return err
	}
	return x.Wire.Set("parameters", params)
}

func encodeResolution(x *structure.Exchange, v *composite.VideoRequest, params map[string]any) {
	if v.Resolution != nil {
		res := *v.Resolution
		if mapped, ok := resolutions[res]; ok {
			params["resolution"] = mapped
			return
		}
		w, h, ok := mediashape.ParseSize(res)
		if !ok {
			params["resolution"] = res
			return
		}
		tier := mediashape.Tier(w, h)
		if !tiers[tier] {
			mediaformat.Unsupported(x, "resolution", "Veo takes 720p, 1080p or 4k; the size "+res+" was dropped")
			return
		}
		params["resolution"] = tier
		if v.AspectRatio == nil {
			aspect := mediashape.AspectOf(w, h)
			if aspect == "16:9" || aspect == "9:16" {
				params["aspectRatio"] = aspect
			} else {
				mediaformat.Unsupported(x, "aspectRatio", "Veo takes 16:9 or 9:16; the aspect ratio "+aspect+" of "+res+" was dropped")
			}
		}
		return
	}
	if o := mediashape.Options(v); o != nil && o.ResolutionTier != nil {
		tier := string(*o.ResolutionTier)
		if tiers[tier] {
			params["resolution"] = tier
		} else {
			mediaformat.Unsupported(x, "ext.VideoGenerationOptions.resolutionTier", "Veo takes 720p, 1080p or 4k; the tier "+tier+" was dropped")
		}
	}
}

func setOption(params map[string]any, key string, po map[string]json.RawMessage, fromExt func() any) {
	if v := fromExt(); v != nil {
		params[key] = v
		return
	}
	if raw := po[key]; present(raw) {
		params[key] = raw
	}
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func fileOf(img gjson.Result) v4.VideoModelFile {
	if uri := img.Get("gcsUri"); uri.Exists() {
		return v4.VideoModelFile{Type: v4.VideoModelFileTypeURL, URL: structure.Ptr(uri.String()), MediaType: structure.Ptr(img.Get("mimeType").String())}
	}
	mt := img.Get("mimeType").String()
	if mt == "" {
		mt = "image/png"
	}
	return v4.VideoModelFile{Type: v4.VideoModelFileTypeFile, Data: img.Get("bytesBase64Encoded").String(), MediaType: structure.Ptr(mt)}
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	inst := x.Wire.Get("instances.0")
	params := x.Wire.Get("parameters")
	v := &composite.VideoRequest{}
	v.N = 1
	if p := inst.Get("prompt"); p.Exists() {
		v.Prompt = structure.Ptr(p.String())
	}
	var first, last *v4.VideoModelFile
	if img := inst.Get("image"); img.IsObject() {
		f := fileOf(img)
		first = &f
	}
	if img := inst.Get("lastFrame"); img.IsObject() {
		f := fileOf(img)
		last = &f
	}
	mediaformat.SetFrames(v, first, last)
	for _, r := range inst.Get("referenceImages").Array() {
		v.InputReferences = append(v.InputReferences, fileOf(r.Get("image")))
	}
	opts := mediaformat.NewBuilder()
	if vid := inst.Get("video"); vid.Exists() {
		opts.SetRaw("video", json.RawMessage(vid.Raw))
	}
	params.ForEach(func(k, val gjson.Result) bool {
		switch k.String() {
		case "sampleCount":
			v.N = val.Int()
		case "aspectRatio":
			v.AspectRatio = structure.Ptr(val.String())
		case "resolution":
			mediaformat.SetResolutionTier(v, val.String())
		case "durationSeconds":
			n := json.Number(strings.Trim(val.Raw, `"`))
			v.Duration = &n
		case "seed":
			v.Seed = structure.Ptr(val.Int())
		case "negativePrompt":
			mediaformat.GenerationOptions(v).NegativePrompt = structure.Ptr(val.String())
		case "personGeneration":
			mediaformat.GenerationOptions(v).PersonGeneration = structure.Ptr(val.String())
		case "enhancePrompt":
			mediaformat.GenerationOptions(v).EnhancePrompt = structure.Ptr(val.Bool())
		case "generateAudio":
			v.GenerateAudio = structure.Ptr(val.Bool())
		default:
			opts.SetRaw(k.String(), json.RawMessage(val.Raw))
		}
		return true
	})
	for _, field := range []string{"webhookConfig", "webhook_config"} {
		if uri := x.Wire.Get(field + ".uris.0"); uri.Exists() {
			mediaformat.SetClientCallback(mediaformat.Ext(v), uri.String(), field+".uris")
			break
		}
	}
	v.ProviderOptions = map[string]json.RawMessage{}
	if err := opts.Apply(v.ProviderOptions, namespaces(x.Call.Endpoint)[0]); err != nil {
		return err
	}
	return mediaformat.StoreVideo(x, v)
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
}
