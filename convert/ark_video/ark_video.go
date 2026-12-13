// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package arkvideo provides arkvideo primitives.
package arkvideo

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
	pkgPath   = "pkg/convert/ark_video."
	codecID   = "ark_video"
	namespace = "bytedance"
)

var resolutions = map[string]string{
	"864x496": "480p", "496x864": "480p", "752x560": "480p", "560x752": "480p", "640x640": "480p", "992x432": "480p",
	"432x992": "480p", "864x480": "480p", "480x864": "480p", "736x544": "480p", "544x736": "480p", "960x416": "480p",
	"416x960": "480p", "832x480": "480p", "480x832": "480p", "624x624": "480p",
	"1280x720": "720p", "720x1280": "720p", "1112x834": "720p", "834x1112": "720p", "960x960": "720p", "1470x630": "720p",
	"630x1470": "720p", "1248x704": "720p", "704x1248": "720p", "1120x832": "720p", "832x1120": "720p", "1504x640": "720p",
	"640x1504":  "720p",
	"1920x1080": "1080p", "1080x1920": "1080p", "1664x1248": "1080p", "1248x1664": "1080p", "1440x1440": "1080p",
	"2206x946": "1080p", "946x2206": "1080p", "1920x1088": "1080p", "1088x1920": "1080p", "2176x928": "1080p", "928x2176": "1080p",
}

var tiers = map[string]bool{"480p": true, "720p": true, "1080p": true}

var handledOptions = map[string]bool{
	"watermark": true, "generateAudio": true, "cameraFixed": true, "returnLastFrame": true, "serviceTier": true, "draft": true,
	"lastFrameImage": true, "referenceImages": true, "referenceVideos": true, "referenceAudio": true,
	"pollIntervalMs": true, "pollTimeoutMs": true, "draftTaskId": true,
}

func content(typ, field, url, role string) map[string]any {
	item := map[string]any{"type": typ, field: map[string]string{"url": url}}
	if role != "" {
		item["role"] = role
	}
	return item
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
	var items []map[string]any
	if v.Prompt != nil {
		items = append(items, map[string]any{"type": "text", "text": *v.Prompt})
	}
	start := mediaformat.StartImage(v)
	lastURL := ""
	if last := mediaformat.LastFrame(v); last != nil {
		lastURL = mediaformat.FileURL(*last)
	} else if lf, ok := po.Get("lastFrameImage"); ok {
		lastURL = lf.String()
	}
	refs := referenceContent(x, v, po)
	if start != nil {
		role := ""
		switch {
		case lastURL != "":
			role = "first_frame"
		case len(refs) > 0:
			role = "reference_image"
		}
		items = append(items, content("image_url", "image_url", mediaformat.FileURL(*start), role))
	}
	if lastURL != "" {
		items = append(items, content("image_url", "image_url", lastURL, "last_frame"))
	}
	items = append(items, refs...)
	if audios, ok := po.Get("referenceAudio"); ok {
		for _, a := range audios.Array() {
			items = append(items, content("audio_url", "audio_url", a.String(), "reference_audio"))
		}
	}
	if id, ok := po.Get("draftTaskId"); ok {
		items = append(items, map[string]any{"type": "draft_task", "draft_task": map[string]string{"id": id.String()}})
	}
	body := map[string]any{"content": items}
	if v.AspectRatio != nil && *v.AspectRatio != "" {
		body["ratio"] = *v.AspectRatio
	}
	if v.Duration != nil {
		if _, positive := mediashape.Number(v.Duration); positive {
			body["duration"] = json.RawMessage(*v.Duration)
		}
	} else if o := mediashape.Options(v); o != nil && o.Frames != nil {
		body["frames"] = *o.Frames
	}
	if v.Seed != nil && *v.Seed != 0 {
		body["seed"] = *v.Seed
	}
	encodeResolution(x, v, body, cross)
	audio, hasAudio := mediaformat.Bool(v.GenerateAudio)
	if !hasAudio {
		if a, ok := po.Get("generateAudio"); ok {
			audio, hasAudio = a.Bool(), true
		}
	}
	if hasAudio {
		body["generate_audio"] = audio
	}
	opts := mediashape.Options(v)
	if opts != nil && opts.Watermark != nil {
		body["watermark"] = *opts.Watermark
	} else if wm, ok := po.Get("watermark"); ok {
		body["watermark"] = wm.Bool()
	}
	if opts != nil && opts.CameraFixed != nil {
		body["camera_fixed"] = *opts.CameraFixed
	} else if cf, ok := po.Get("cameraFixed"); ok {
		body["camera_fixed"] = cf.Bool()
	}
	for key, wire := range map[string]string{"returnLastFrame": "return_last_frame", "serviceTier": "service_tier", "draft": "draft"} {
		if raw := po.Raw(key); raw != nil {
			body[wire] = raw
		}
	}
	po.Each(handledOptions, func(key string, raw json.RawMessage) {
		body[key] = raw
	})
	mediaformat.UnsupportedCommon(x, v, "fps", "n")
	mediaformat.UnsupportedOptions(x, v, mediaformat.OptWatermark, mediaformat.OptCameraFixed)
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

func encodeResolution(x *structure.Exchange, v *composite.VideoRequest, body map[string]any, cross bool) {
	if v.Resolution != nil {
		res := *v.Resolution
		if mapped, ok := resolutions[res]; ok {
			body["resolution"] = mapped
			return
		}
		w, h, isSize := mediashape.ParseSize(res)
		if !cross || !isSize {
			body["resolution"] = res
			return
		}
		tier := mediashape.Tier(w, h)
		if !tiers[tier] {
			mediaformat.Unsupported(x, "resolution", "Seedance takes 480p, 720p or 1080p; the size "+res+" was dropped")
			return
		}
		body["resolution"] = tier
		if v.AspectRatio == nil {
			body["ratio"] = mediashape.AspectOf(w, h)
		}
		return
	}
	if o := mediashape.Options(v); o != nil && o.ResolutionTier != nil {
		tier := string(*o.ResolutionTier)
		if tiers[tier] {
			body["resolution"] = tier
		} else {
			mediaformat.Unsupported(x, "ext.VideoGenerationOptions.resolutionTier", "Seedance takes 480p, 720p or 1080p; the tier "+tier+" was dropped")
		}
	}
}

func referenceContent(x *structure.Exchange, v *composite.VideoRequest, po mediaformat.Options) []map[string]any {
	if len(v.FrameImages) > 0 {
		return nil
	}
	var out []map[string]any
	if len(v.InputReferences) > 0 {
		for _, ref := range v.InputReferences {
			if ref.Type == v4.VideoModelFileTypeURL && ref.MediaType == nil {
				mediaformat.Unsupported(x, "inputReferences", "ByteDance requires an explicit mediaType to route URL references as video or image. The reference was treated as an image.")
			}
			url := mediaformat.FileURL(ref)
			switch {
			case ref.MediaType != nil && structure.TopLevelMediaType(*ref.MediaType) == "video":
				out = append(out, content("video_url", "video_url", url, "reference_video"))
			case ref.MediaType != nil && structure.TopLevelMediaType(*ref.MediaType) == "audio":
				out = append(out, content("audio_url", "audio_url", url, "reference_audio"))
			default:
				out = append(out, content("image_url", "image_url", url, "reference_image"))
			}
		}
		return out
	}
	if imgs, ok := po.Get("referenceImages"); ok {
		for _, u := range imgs.Array() {
			out = append(out, content("image_url", "image_url", u.String(), "reference_image"))
		}
	}
	if vids, ok := po.Get("referenceVideos"); ok {
		for _, u := range vids.Array() {
			out = append(out, content("video_url", "video_url", u.String(), "reference_video"))
		}
	}
	return out
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	w := x.Wire
	v := &composite.VideoRequest{}
	v.N = 1
	opts := mediaformat.NewBuilder()
	var first, last *v4.VideoModelFile
	var texts []string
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
				v.InputReferences = append(v.InputReferences, withType(f, "image/png"))
			default:
				first = &f
			}
		case "video_url":
			v.InputReferences = append(v.InputReferences, withType(mediaformat.FileOf(item.Get("video_url.url").String(), ""), "video/mp4"))
		case "audio_url":
			v.InputReferences = append(v.InputReferences, withType(mediaformat.FileOf(item.Get("audio_url.url").String(), ""), "audio/mpeg"))
		case "draft_task":
			if err := opts.Set("draftTaskId", item.Get("draft_task.id").String()); err != nil {
				return err
			}
		default:
			x.Tolerate("content[]", structure.TolerateDropped)
		}
	}
	if len(texts) > 0 {
		prompt := strings.Join(texts, "\n")
		v.Prompt = &prompt
	}
	mediaformat.SetFrames(v, first, last)
	w.Get("@this").ForEach(func(k, val gjson.Result) bool {
		key := k.String()
		switch key {
		case "content", "model":
		case "ratio":
			v.AspectRatio = structure.Ptr(val.String())
		case "duration":
			n := json.Number(val.Raw)
			v.Duration = &n
		case "frames":
			mediaformat.GenerationOptions(v).Frames = structure.Ptr(val.Int())
		case "seed":
			v.Seed = structure.Ptr(val.Int())
		case "resolution":
			mediaformat.SetResolutionTier(v, val.String())
		case "generate_audio":
			v.GenerateAudio = structure.Ptr(val.Bool())
		case "watermark":
			mediaformat.GenerationOptions(v).Watermark = structure.Ptr(val.Bool())
		case "camera_fixed":
			mediaformat.GenerationOptions(v).CameraFixed = structure.Ptr(val.Bool())
		case "return_last_frame":
			opts.SetRaw("returnLastFrame", json.RawMessage(val.Raw))
		case "service_tier":
			opts.SetRaw("serviceTier", json.RawMessage(val.Raw))
		case "draft":
			opts.SetRaw("draft", json.RawMessage(val.Raw))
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

func withType(f v4.VideoModelFile, fallback string) v4.VideoModelFile {
	if f.MediaType == nil || *f.MediaType == "" {
		f.MediaType = structure.Ptr(fallback)
	}
	return f
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
}
