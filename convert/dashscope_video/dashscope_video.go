// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package dashscopevideo provides dashscopevideo primitives.
package dashscopevideo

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
	pkgPath   = "pkg/convert/dashscope_video."
	namespace = "alibaba"
)

var resolutionTiers = map[string]string{
	"1280x720": "720P", "720x1280": "720P", "960x960": "720P", "1088x832": "720P", "832x1088": "720P",
	"1920x1080": "1080P", "1080x1920": "1080P", "1440x1440": "1080P", "1632x1248": "1080P", "1248x1632": "1080P",
	"832x480": "480P", "480x832": "480P", "624x624": "480P",
}

var supportedRatios = map[string]bool{"16:9": true, "9:16": true, "1:1": true, "4:3": true, "3:4": true}

var handledOptions = map[string]bool{
	"negativePrompt": true, "audioUrl": true, "promptExtend": true, "shotType": true, "watermark": true, "audio": true,
	"referenceUrls": true, "media": true, "ratio": true, "pollIntervalMs": true, "pollTimeoutMs": true,
}

type protocol int

const (
	legacy protocol = iota
	wan27
	wan3
)

func protocolOf(model string) protocol {
	switch {
	case strings.HasPrefix(model, "wan3"):
		return wan3
	case strings.HasPrefix(model, "wan2.7"):
		return wan27
	}
	return legacy
}

func modeOf(model string) string {
	switch {
	case strings.Contains(model, "-i2v"):
		return "i2v"
	case strings.Contains(model, "-r2v"):
		return "r2v"
	}
	return "t2v"
}

func imageString(f v4.VideoModelFile) string {
	if f.Type == v4.VideoModelFileTypeURL {
		return mediaformat.Str(f.URL)
	}
	return f.Data
}

func isVideoURL(link string) bool {
	p := strings.ToLower(link)
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	return strings.HasSuffix(p, ".mp4") || strings.HasSuffix(p, ".mov")
}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	v, err := mediaformat.Video(x)
	if err != nil {
		return err
	}
	po, err := mediaformat.NamespaceOptions(v.ProviderOptions, namespace)
	if err != nil {
		return err
	}
	model := x.Call.Model
	mode, proto := modeOf(model), protocolOf(model)
	tiered := proto == wan27 || proto == wan3
	supportsRatio := proto == wan3 || (proto == wan27 && mode != "i2v")
	kf2v := strings.Contains(model, "kf2v") || x.Call.Endpoint == "dashscope.video.generate~kf2v"
	opts := mediashape.Options(v)
	input := map[string]any{}
	if v.Prompt != nil {
		input["prompt"] = *v.Prompt
	}
	switch {
	case opts != nil && opts.NegativePrompt != nil:
		input["negative_prompt"] = *opts.NegativePrompt
	default:
		if np, ok := po.Get("negativePrompt"); ok {
			input["negative_prompt"] = np.String()
		}
	}
	if a, ok := po.Get("audioUrl"); ok {
		input["audio_url"] = a.String()
	}
	start, last := mediaformat.StartImage(v), mediaformat.LastFrame(v)
	switch {
	case tiered && po.Raw("media") != nil:

		input["media"] = resolveMedia(x, v, po, nil, nil)
	case kf2v:
		if start != nil {
			input["first_frame_url"] = mediaformat.FileURL(*start)
		}
		if last != nil {
			input["last_frame_url"] = mediaformat.FileURL(*last)
		}
	case proto == wan3:
		if media := resolveMedia(x, v, po, start, last); media != nil {
			input["media"] = media
		}
	case mode == "i2v" && start != nil:
		input["img_url"] = imageString(*start)
	case mode == "r2v" && proto == wan27:
		if media := resolveMedia(x, v, po, mediaformat.StartImage(v), nil); media != nil {
			input["media"] = media
		}
	case mode == "r2v":
		if urls := referenceURLs(x, v, po); len(urls) > 0 {
			input["reference_urls"] = urls
		}
	}
	if last != nil && proto != wan3 && !kf2v {
		mediaformat.Unsupported(x, "frameImages.last_frame", "This model does not support last_frame. The last frame image was ignored.")
	}
	if start != nil && mode == "t2v" && proto != wan3 && !kf2v {
		mediaformat.Unsupported(x, "image", "This text-to-video model does not take an image. The start image was ignored.")
	}
	if len(v.InputReferences) > 0 && mode != "r2v" && proto != wan3 {
		mediaformat.Unsupported(x, "inputReferences", "Alibaba only supports inputReferences (reference-to-video) on reference-to-video models. The reference images were ignored.")
	}

	params := map[string]any{}
	if v.Duration != nil {
		params["duration"] = json.RawMessage(*v.Duration)
	} else if s, whole, ok := mediaformat.WholeSeconds(v); ok && whole {
		params["duration"] = s
	}
	if v.Seed != nil {
		params["seed"] = *v.Seed
	}
	encodeResolution(x, v, params, mode, proto, tiered || kf2v, kf2v)
	if supportsRatio {
		switch {
		case po.Raw("ratio") != nil:
			params["ratio"] = po.Raw("ratio")
		case v.AspectRatio != nil:
			params["ratio"] = *v.AspectRatio
		default:
			if w, h, ok := mediaformat.StatedSize(v); ok {
				if r := mediashape.AspectOf(w, h); supportedRatios[r] {
					params["ratio"] = r
				}
			}
		}
	} else if v.AspectRatio != nil {
		mediaformat.Unsupported(x, "aspectRatio", "Alibaba video models use explicit size/resolution dimensions. Use the resolution option or providerOptions.alibaba for size control.")
	}
	switch {
	case opts != nil && opts.EnhancePrompt != nil:
		params["prompt_extend"] = *opts.EnhancePrompt
	default:
		if pe, ok := po.Get("promptExtend"); ok {
			params["prompt_extend"] = pe.Bool()
		}
	}
	if st, ok := po.Get("shotType"); ok {
		if tiered {
			mediaformat.Unsupported(x, "providerOptions.alibaba.shotType", "wan2.7 and wan3 models do not support the shotType option. Describe the shot structure in the prompt instead.")
		} else {
			params["shot_type"] = st.String()
		}
	}
	switch {
	case opts != nil && opts.Watermark != nil:
		params["watermark"] = *opts.Watermark
	default:
		if wm, ok := po.Get("watermark"); ok {
			params["watermark"] = wm.Bool()
		}
	}
	audio, hasAudio := mediaformat.Bool(v.GenerateAudio)
	if !hasAudio {
		if a, ok := po.Get("audio"); ok {
			audio, hasAudio = a.Bool(), true
		}
	}
	if hasAudio {
		if proto == wan27 {
			mediaformat.Unsupported(x, "generateAudio", "wan2.7 models always generate audio. The audio option was ignored.")
		} else {
			params["audio"] = audio
		}
	}
	po.Each(handledOptions, func(key string, raw json.RawMessage) {
		params[key] = raw
	})
	mediaformat.UnsupportedCommon(x, v, "fps", "n")
	mediaformat.UnsupportedOptions(x, v, mediaformat.OptNegativePrompt, mediaformat.OptEnhancePrompt, mediaformat.OptWatermark)
	mediaformat.ForeignOptions(x, v.ProviderOptions, namespace)
	if err := x.Wire.Set("input", input); err != nil {
		return err
	}
	return x.Wire.Set("parameters", params)
}

func encodeResolution(x *structure.Exchange, v *composite.VideoRequest, params map[string]any, mode string, proto protocol, tiered, kf2v bool) {
	supported := []string{"720P", "1080P"}
	if proto == wan3 || kf2v {
		supported = []string{"480P", "720P", "1080P"}
	}
	byTier := mode == "i2v" || tiered
	if v.Resolution != nil {
		res := *v.Resolution
		if !byTier {
			params["size"] = strings.Replace(res, "x", "*", 1)
			return
		}
		tier := resolutionTiers[res]
		if tier == "" {
			if w, h, ok := mediashape.ParseSize(res); ok {
				tier = strings.ToUpper(mediashape.Tier(w, h))
			} else {
				tier = res
			}
		}
		if tiered && !contains(supported, tier) {
			mediaformat.Unsupported(x, "resolution", "This model only supports the "+strings.Join(supported, ", ")+" resolution tiers. The resolution \""+res+"\" was ignored.")
			return
		}
		params["resolution"] = tier
		return
	}
	o := mediashape.Options(v)
	if o == nil || o.ResolutionTier == nil {
		return
	}
	tier := strings.ToUpper(string(*o.ResolutionTier))
	if !byTier {
		w, h, _ := mediaformat.Size(v)
		params["size"] = mediashape.FormatSize(w, h, "*")
		return
	}
	if tiered && !contains(supported, tier) {
		mediaformat.Unsupported(x, "ext.VideoGenerationOptions.resolutionTier", "This model only supports the "+strings.Join(supported, ", ")+" resolution tiers. The tier \""+tier+"\" was ignored.")
		return
	}
	params["resolution"] = tier
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func resolveMedia(x *structure.Exchange, v *composite.VideoRequest, po mediaformat.Options, first, last *v4.VideoModelFile) []map[string]any {
	if media, ok := po.Get("media"); ok && len(media.Array()) > 0 {
		var out []map[string]any
		for _, item := range media.Array() {
			entry := map[string]any{"type": item.Get("type").String(), "url": item.Get("url").String()}
			if rv := item.Get("referenceVoice"); rv.Exists() && rv.Type != gjson.Null {
				entry["reference_voice"] = rv.String()
			}
			out = append(out, entry)
		}
		return out
	}
	var out []map[string]any
	for _, ref := range v.InputReferences {
		switch {
		case ref.Type == v4.VideoModelFileTypeURL:
			typ := "reference_image"
			if isVideoURL(mediaformat.Str(ref.URL)) || mediaformat.MediaKind(ref) == "video" {
				typ = "reference_video"
			} else if mediaformat.MediaKind(ref) == "audio" {
				typ = "reference_audio"
			}
			out = append(out, map[string]any{"type": typ, "url": *ref.URL})
		case mediaformat.MediaKind(ref) == "image":
			out = append(out, map[string]any{"type": "reference_image", "url": mediaformat.FileURL(ref)})
		default:
			mediaformat.Unsupported(x, "inputReferences", "Alibaba reference-to-video requires URL references for videos. Non-URL video reference was skipped.")
		}
	}
	if first != nil {
		out = append(out, map[string]any{"type": "first_frame", "url": mediaformat.FileURL(*first)})
	}
	if last != nil {
		out = append(out, map[string]any{"type": "last_frame", "url": mediaformat.FileURL(*last)})
	}
	return out
}

func referenceURLs(x *structure.Exchange, v *composite.VideoRequest, po mediaformat.Options) []string {
	if len(v.FrameImages) > 0 {
		return nil
	}
	if len(v.InputReferences) > 0 {
		var urls []string
		for _, ref := range v.InputReferences {
			if ref.Type == v4.VideoModelFileTypeURL {
				urls = append(urls, *ref.URL)
			} else {
				mediaformat.Unsupported(x, "inputReferences", "Alibaba reference-to-video requires URL references. Non-URL reference was skipped.")
			}
		}
		return urls
	}
	var urls []string
	if refs, ok := po.Get("referenceUrls"); ok {
		for _, u := range refs.Array() {
			urls = append(urls, u.String())
		}
	}
	return urls
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	in := x.Wire.Get("input")
	params := x.Wire.Get("parameters")
	v := &composite.VideoRequest{}
	v.N = 1
	opts := mediaformat.NewBuilder()
	if p := in.Get("prompt"); p.Exists() {
		v.Prompt = structure.Ptr(p.String())
	}
	if np := in.Get("negative_prompt"); np.Exists() {
		mediaformat.GenerationOptions(v).NegativePrompt = structure.Ptr(np.String())
	}
	if a := in.Get("audio_url"); a.Exists() {
		if err := opts.Set("audioUrl", a.String()); err != nil {
			return err
		}
	}
	var first, last *v4.VideoModelFile
	if img := in.Get("img_url"); img.Exists() {
		f := imageFile(img.String())
		first = &f
	}
	if img := in.Get("first_frame_url"); img.Exists() {
		f := mediaformat.FileOf(img.String(), "")
		first = &f
	}
	if img := in.Get("last_frame_url"); img.Exists() {
		f := mediaformat.FileOf(img.String(), "")
		last = &f
	}
	if media := in.Get("media"); media.IsArray() {
		known := true
		for _, item := range media.Array() {
			switch item.Get("type").String() {
			case "first_frame", "last_frame", "reference_image", "reference_video", "reference_audio":
				if item.Get("reference_voice").Exists() {
					known = false
				}
			default:
				known = false
			}
		}
		if known {
			for _, item := range media.Array() {
				link := item.Get("url").String()
				switch item.Get("type").String() {
				case "first_frame":
					f := mediaformat.FileOf(link, "")
					first = &f
				case "last_frame":
					f := mediaformat.FileOf(link, "")
					last = &f
				case "reference_image":
					v.InputReferences = append(v.InputReferences, mediaformat.FileOf(link, defaultType(link, "image/png")))
				case "reference_video":
					v.InputReferences = append(v.InputReferences, mediaformat.FileOf(link, defaultType(link, "video/mp4")))
				case "reference_audio":
					v.InputReferences = append(v.InputReferences, mediaformat.FileOf(link, defaultType(link, "audio/mpeg")))
				}
			}
		} else {
			var out []map[string]any
			for _, item := range media.Array() {
				entry := map[string]any{"type": item.Get("type").String(), "url": item.Get("url").String()}
				if rv := item.Get("reference_voice"); rv.Exists() {
					entry["referenceVoice"] = rv.String()
				}
				out = append(out, entry)
			}
			if err := opts.Set("media", out); err != nil {
				return err
			}
		}
	}
	for _, u := range in.Get("reference_urls").Array() {
		v.InputReferences = append(v.InputReferences, mediaformat.FileOf(u.String(), ""))
	}
	mediaformat.SetFrames(v, first, last)
	var setErr error
	params.ForEach(func(k, val gjson.Result) bool {
		switch k.String() {
		case "duration":
			n := json.Number(val.Raw)
			v.Duration = &n
		case "seed":
			v.Seed = structure.Ptr(val.Int())
		case "size":
			mediaformat.SetResolutionTier(v, val.String())
		case "resolution":
			mediaformat.SetResolutionTier(v, val.String())
		case "ratio":
			v.AspectRatio = structure.Ptr(val.String())
		case "prompt_extend":
			mediaformat.GenerationOptions(v).EnhancePrompt = structure.Ptr(val.Bool())
		case "watermark":
			mediaformat.GenerationOptions(v).Watermark = structure.Ptr(val.Bool())
		case "audio":
			v.GenerateAudio = structure.Ptr(val.Bool())
		case "shot_type":
			setErr = opts.Set("shotType", val.String())
		default:
			opts.SetRaw(k.String(), json.RawMessage(val.Raw))
		}
		return setErr == nil
	})
	if setErr != nil {
		return setErr
	}
	v.ProviderOptions = map[string]json.RawMessage{}
	if err := opts.Apply(v.ProviderOptions, namespace); err != nil {
		return err
	}
	return mediaformat.StoreVideo(x, v)
}

func imageFile(s string) v4.VideoModelFile {
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "data:") || strings.HasPrefix(s, "oss://") {
		return mediaformat.FileOf(s, "")
	}
	return v4.VideoModelFile{Type: v4.VideoModelFileTypeFile, Data: s, MediaType: structure.Ptr("image/png")}
}

func defaultType(link, fallback string) string {
	if f := mediaformat.FileOf(link, ""); f.MediaType != nil {
		return ""
	}
	return fallback
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
}
