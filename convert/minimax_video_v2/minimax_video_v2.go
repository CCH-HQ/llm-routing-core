// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package minimaxvideov2 provides minimaxvideov2 primitives.
package minimaxvideov2

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/minimax_video_v2."
	codecID   = "minimax_video_v2"
	namespace = "minimax"

	defaultResolution  = "2K"
	defaultAspectRatio = "16:9"
	defaultDuration    = 5
	maxDuration        = 15
	maxImages          = 9
	maxVideos          = 3
	maxAudios          = 3
)

var allowedRatios = map[string]bool{"adaptive": true, "21:9": true, "16:9": true, "4:3": true, "1:1": true, "3:4": true, "9:16": true}

var allowedResolutions = []string{"480P", "768P", "2K"}

var handledOptions = map[string]bool{
	"resolution": true, "ratio": true, "referenceAudioUrls": true, "aigcWatermark": true, "pollIntervalMs": true, "pollTimeoutMs": true,
}

var modelResolutions = map[string]struct {
	supported []string
	fallback  string
}{
	"MiniMax-H3":     {supported: []string{"768P", "2K"}, fallback: defaultResolution},
	"MiniMax-H3-Max": {supported: []string{"480P", "768P"}, fallback: "768P"},
}

var resolutionMap = map[string]string{
	"480x480": "480P", "1120x480": "480P", "854x480": "480P", "640x480": "480P", "480x854": "480P", "480x640": "480P",
	"768x768": "768P", "1792x768": "768P", "1366x768": "768P", "1024x768": "768P", "768x1366": "768P", "768x1024": "768P",
	"2048x2048": "2K", "2560x1080": "2K", "2560x1440": "2K", "2048x1536": "2K", "1440x2560": "2K", "1536x2048": "2K",
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func topLevelResolution(res string, cross bool) string {
	named := strings.ToUpper(res)
	if contains(allowedResolutions, named) {
		return named
	}
	if mapped, ok := resolutionMap[res]; ok {
		return mapped
	}
	if !cross {
		return ""
	}
	if w, h, ok := mediashape.ParseSize(res); ok {
		return tierName(mediashape.Tier(w, h))
	}
	if tier, ok := mediashape.NormalizeTier(res); ok {
		return tierName(tier)
	}
	return ""
}

func tierName(tier string) string {
	return strings.ToUpper(tier)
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
	cross := x.Call.ClientCodec != "" && x.Call.ClientCodec != codecID
	model := x.Call.Model
	if v.Fps != nil {
		mediaformat.Unsupported(x, "fps", model+" does not support a custom frame rate.")
	}
	if v.Seed != nil {
		mediaformat.Unsupported(x, "seed", model+" does not support a seed.")
	}
	if v.N > 1 {
		mediaformat.Unsupported(x, "n", model+" generates a single video per call. Only 1 video will be generated.")
	}
	if v.GenerateAudio != nil {
		mediaformat.Unsupported(x, "generateAudio", "The "+model+" API does not expose an audio parameter. The generateAudio option was ignored.")
	}
	settings, known := modelResolutions[model]
	supported := allowedResolutions
	fallback := defaultResolution
	if known {
		supported, fallback = settings.supported, settings.fallback
	}
	resolution := ""
	if r, ok := po.Get("resolution"); ok {
		resolution = r.String()
		if !contains(supported, resolution) {
			mediaformat.Unsupported(x, "resolution", fmt.Sprintf("%s supports %s. The provider resolution %q was ignored.", model, strings.Join(supported, " or "), resolution))
			resolution = ""
		}
	}
	top, topFeature := "", "resolution"
	if v.Resolution != nil {
		top = *v.Resolution
	} else if o := mediashape.Options(v); o != nil && o.ResolutionTier != nil {
		top, topFeature = string(*o.ResolutionTier), "ext.VideoGenerationOptions.resolutionTier"
	}
	if top != "" {
		mapped := topLevelResolution(top, cross)
		switch {
		case resolution != "" && mapped != resolution:
			mediaformat.Unsupported(x, topFeature, fmt.Sprintf("The resolution %q was ignored; providerOptions.minimax.resolution (%q) was used instead.", top, resolution))
		case resolution != "":
		case mapped != "" && contains(supported, mapped):
			resolution = mapped
		case cross && mapped != "":

			if nearest, ok := mediaformat.NearestTier(mapped, supported); ok {
				mediaformat.Unsupported(x, topFeature, fmt.Sprintf("%s supports %s. The resolution %q was changed to %s.", model, strings.Join(supported, " or "), top, nearest))
				resolution = nearest
			}
		default:
			mediaformat.Unsupported(x, topFeature, fmt.Sprintf("%s supports %s. The resolution %q was ignored.", model, strings.Join(supported, " or "), top))
		}
	}
	if resolution == "" {
		resolution = fallback
	}

	items := []map[string]any{{"type": "text", "text": mediaformat.Str(v.Prompt)}}
	first, last := mediaformat.StartImage(v), mediaformat.LastFrame(v)
	if first != nil && mediaformat.MediaKind(*first) != "image" {
		mediaformat.Unsupported(x, "image", model+" only accepts an image as a frame image; it was ignored.")
		first = nil
	}
	if last != nil {
		switch {
		case first == nil:
			mediaformat.Unsupported(x, "frameImages.last_frame", model+" requires a first_frame when a last_frame is provided. The last_frame was ignored.")
			last = nil
		case mediaformat.MediaKind(*last) != "image":
			mediaformat.Unsupported(x, "frameImages.last_frame", model+" only accepts an image as a frame image; the last_frame was ignored.")
			last = nil
		}
	}
	framed := first != nil || last != nil
	var audioURLs []string
	if a, ok := po.Get("referenceAudioUrls"); ok {
		for _, u := range a.Array() {
			audioURLs = append(audioURLs, u.String())
		}
	}
	supportsRefs := model != "MiniMax-H3-Max"
	if !supportsRefs && len(v.InputReferences) > 0 {
		mediaformat.Unsupported(x, "inputReferences", "MiniMax-H3-Max does not support reference-to-video inputs. The references were ignored.")
	}
	usesRefs := supportsRefs && (len(v.InputReferences) > 0 || len(audioURLs) > 0)
	switch {
	case framed:
		if first != nil {
			items = append(items, image(mediaformat.FileURL(*first), "first_frame"))
		}
		if last != nil {
			items = append(items, image(mediaformat.FileURL(*last), "last_frame"))
		}
		if usesRefs {
			mediaformat.Unsupported(x, "inputReferences", model+" cannot combine frame images with reference inputs. The references were ignored.")
		}
	case usesRefs:
		var images, videos, audios []string
		for _, ref := range v.InputReferences {
			switch {
			case ref.MediaType == nil:
				mediaformat.Unsupported(x, "inputReferences", model+" requires an explicit mediaType to route URL references as video or image. The reference was treated as an image.")
				images = append(images, mediaformat.FileURL(ref))
			case structure.TopLevelMediaType(*ref.MediaType) == "video":
				videos = append(videos, mediaformat.FileURL(ref))
			case structure.TopLevelMediaType(*ref.MediaType) == "image":
				images = append(images, mediaformat.FileURL(ref))
			case structure.TopLevelMediaType(*ref.MediaType) == "audio" && ref.Type == v4.VideoModelFileTypeURL:
				audios = append(audios, *ref.URL)
			default:
				mediaformat.Unsupported(x, "inputReferences", model+" only accepts image and video references; the reference was ignored.")
			}
		}
		audios = append(audios, audioURLs...)
		for i, u := range images {
			if i >= maxImages {
				mediaformat.Unsupported(x, "inputReferences", fmt.Sprintf("%s accepts at most %d reference images. Extra images were ignored.", model, maxImages))
				break
			}
			items = append(items, image(u, "reference_image"))
		}
		for i, u := range videos {
			if i >= maxVideos {
				mediaformat.Unsupported(x, "inputReferences", fmt.Sprintf("%s accepts at most %d reference videos. Extra videos were ignored.", model, maxVideos))
				break
			}
			items = append(items, map[string]any{"type": "video_url", "video_url": map[string]string{"url": u}, "role": "reference_video"})
		}
		if len(audios) > 0 {
			if len(images) == 0 && len(videos) == 0 {
				mediaformat.Unsupported(x, "providerOptions.minimax.referenceAudioUrls", model+" reference audio must be paired with at least one reference image or video. The audio was ignored.")
			} else {
				for i, u := range audios {
					if i >= maxAudios {
						mediaformat.Unsupported(x, "providerOptions.minimax.referenceAudioUrls", fmt.Sprintf("%s accepts at most %d reference audios. Extra audios were ignored.", model, maxAudios))
						break
					}
					items = append(items, map[string]any{"type": "audio_url", "audio_url": map[string]string{"url": u}, "role": "reference_audio"})
				}
			}
		}
	}

	textOnly := len(items) == 1
	ratio := ""
	if r, ok := po.Get("ratio"); ok {
		ratio = r.String()
	} else if aspect := mediaformat.Aspect(v); aspect != "" && (v.AspectRatio != nil || cross) {
		if allowedRatios[aspect] {
			ratio = aspect
		} else {
			mediaformat.Unsupported(x, "aspectRatio", model+" does not support the aspect ratio \""+aspect+"\".")
			if textOnly {
				ratio = defaultAspectRatio
			}
		}
	}
	if ratio == "adaptive" && textOnly {
		mediaformat.Unsupported(x, "aspectRatio", model+" text-to-video does not support the adaptive aspect ratio. Using the default (16:9).")
		ratio = defaultAspectRatio
	}
	if framed && ratio != "" {
		mediaformat.Unsupported(x, "aspectRatio", model+" derives the aspect ratio from the frame image; the requested ratio was ignored.")
		ratio = ""
	}
	if ratio == "" && textOnly {
		ratio = defaultAspectRatio
	}

	minDuration := 5.0
	if model == "MiniMax-H3" {
		minDuration = 4
	}
	duration := float64(defaultDuration)
	if spec := mediashape.SpecOf(v); spec.DurationMillis > 0 {
		requested := float64(spec.DurationMillis) / 1000
		duration = math.Round(requested)
		if duration != requested {
			mediaformat.Unsupported(x, "duration", fmt.Sprintf("%s requires a whole number of seconds. The requested duration of %v was rounded to %v.", model, requested, duration))
		}
		if duration > maxDuration {
			mediaformat.Unsupported(x, "duration", fmt.Sprintf("%s supports at most %d seconds. The requested duration was clamped to %d.", model, maxDuration, maxDuration))
			duration = maxDuration
		} else if duration < minDuration {
			mediaformat.Unsupported(x, "duration", fmt.Sprintf("%s requires at least %v seconds. The requested duration was clamped to %v.", model, minDuration, minDuration))
			duration = minDuration
		}
	}
	body := map[string]any{"content": items, "resolution": resolution, "duration": int64(duration)}
	if ratio != "" {
		body["ratio"] = ratio
	}
	if o := mediashape.Options(v); o != nil && o.Watermark != nil {
		body["aigc_watermark"] = *o.Watermark
	} else if wm, ok := po.Get("aigcWatermark"); ok {
		body["aigc_watermark"] = wm.Bool()
	}
	po.Each(handledOptions, func(key string, _ json.RawMessage) {
		mediaformat.Unsupported(x, "providerOptions.minimax."+key, "the MiniMax video API has no such parameter")
	})
	mediaformat.UnsupportedOptions(x, v, mediaformat.OptWatermark)
	if cross {
		mediaformat.ForeignOptions(x, v.ProviderOptions, namespace)
	}
	for k, val := range body {
		if err := x.Wire.Set(k, val); err != nil {
			return err
		}
	}
	return nil
}

func image(url, role string) map[string]any {
	return map[string]any{"type": "image_url", "image_url": map[string]string{"url": url}, "role": role}
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	w := x.Wire
	v := &composite.VideoRequest{}
	v.N = 1
	opts := mediaformat.NewBuilder()
	var first, last *v4.VideoModelFile
	var texts, audios []string
	for _, item := range w.Get("content").Array() {
		switch item.Get("type").String() {
		case "text":
			texts = append(texts, item.Get("text").String())
		case "image_url":
			f := mediaformat.FileOf(item.Get("image_url.url").String(), "")
			switch item.Get("role").String() {
			case "last_frame":
				last = &f
			case "reference_image":
				if f.MediaType == nil {
					f.MediaType = structure.Ptr("image/png")
				}
				v.InputReferences = append(v.InputReferences, f)
			default:
				first = &f
			}
		case "video_url":
			f := mediaformat.FileOf(item.Get("video_url.url").String(), "")
			if f.MediaType == nil {
				f.MediaType = structure.Ptr("video/mp4")
			}
			v.InputReferences = append(v.InputReferences, f)
		case "audio_url":
			audios = append(audios, item.Get("audio_url.url").String())
		default:
			x.Tolerate("content[]", structure.TolerateDropped)
		}
	}
	if len(texts) > 0 {
		prompt := strings.Join(texts, "\n")
		v.Prompt = &prompt
	}
	mediaformat.SetFrames(v, first, last)
	if len(audios) > 0 {
		if err := opts.Set("referenceAudioUrls", audios); err != nil {
			return err
		}
	}
	w.Get("@this").ForEach(func(k, val gjson.Result) bool {
		switch key := k.String(); key {
		case "content", "model":
		case "resolution":
			mediaformat.SetResolutionTier(v, val.String())
		case "duration":
			n := json.Number(val.Raw)
			v.Duration = &n
		case "ratio":
			v.AspectRatio = structure.Ptr(val.String())
		case "aigc_watermark":
			mediaformat.GenerationOptions(v).Watermark = structure.Ptr(val.Bool())
		case "callback_url":
			mediaformat.SetClientCallback(mediaformat.Ext(v), val.String(), "callback_url")
		default:
			opts.SetRaw(key, json.RawMessage(val.Raw))
		}
		return true
	})
	v.ProviderOptions = map[string]json.RawMessage{}
	if err := opts.Apply(v.ProviderOptions, namespace); err != nil {
		return err
	}
	return mediaformat.StoreVideo(x, v)
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
}
