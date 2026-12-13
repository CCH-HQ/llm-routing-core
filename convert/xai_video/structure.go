// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package xaivideo provides xaivideo primitives.
package xaivideo

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/xai_video."
	codecID   = "xai_video"
	namespace = "xai"

	versionWithFrames = "grok-imagine-video-1.5"
)

var frameModelAliases = []string{"grok-imagine-video-1.5-preview", "grok-imagine-video-1.5-2026-05-30"}

func supportsFrames(model string) bool {
	return model == versionWithFrames || slices.Contains(frameModelAliases, model)
}

const (
	minSeconds, maxSeconds             = 1, 15
	minExtendSeconds, maxExtendSeconds = 2, 10
	maxReferenceImages                 = 14
	maxClassicReferenceImages          = 7
	maxClassicReferenceSeconds         = 10
)

var resolutions = map[string]string{"1920x1080": "1080p", "1280x720": "720p", "854x480": "480p", "640x480": "480p"}

var tiers = map[string]bool{"480p": true, "720p": true, "1080p": true}

func fileURL(f gjson.Result) string {
	if f.Get("type").String() == string(v4.VideoModelFileTypeURL) {
		return f.Get("url").String()
	}
	return structure.DataURL(f.Get("mediaType").String(), f.Get("data").String())
}

func mediaKind(f gjson.Result) string {
	return structure.TopLevelMediaType(f.Get("mediaType").String())
}

func frame(c *structure.Doc, typ string) gjson.Result {
	for _, f := range c.Get("frameImages").Array() {
		if f.Get("frameType").String() == typ {
			return f.Get("image")
		}
	}
	return gjson.Result{}
}

func mode(c *structure.Doc, po gjson.Result) string {
	if m := po.Get("mode").String(); m != "" {
		return m
	}
	if po.Get("videoUrl").Exists() || po.Get("videoFileId").Exists() {
		return "edit-video"
	}
	for _, r := range c.Get("inputReferences").Array() {
		if k := mediaKind(r); k == "image" || k == "audio" {
			return "reference-to-video"
		}
	}
	if len(po.Get("referenceImageUrls").Array()) > 0 || len(po.Get("referenceImages").Array()) > 0 {
		return "reference-to-video"
	}
	return ""
}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)
	m := mode(c, po)
	edit, extend, reference := m == "edit-video", m == "extend-video", m == "reference-to-video"
	warn := func(feature, details string) {
		x.Warn(structure.Warning{Type: "unsupported", Feature: feature, Details: details})
	}
	if c.Get("fps").Exists() {
		warn("fps", "")
	}
	if c.Get("seed").Exists() {
		warn("seed", "")
	}
	if c.Get("n").Int() > 1 {
		warn("n", "xAI video generation produces one video per request.")
	}
	cross := x.Call.ClientCodec != "" && x.Call.ClientCodec != codecID
	v, err := mediaformat.Video(x)
	if err != nil {
		return err
	}
	body := map[string]any{"prompt": c.Get("prompt").String()}
	if d := c.Get("duration"); d.Exists() {
		if edit {
			warn("duration", "xAI video editing does not support custom duration.")
		} else {
			body["duration"] = json.RawMessage(d.Raw)
		}
	} else if s, whole, ok := mediaformat.WholeSeconds(v); ok && whole && !edit {

		body["duration"] = s
	}
	if cross && !edit {

		lo, hi := int64(minSeconds), int64(maxSeconds)
		if extend {
			lo, hi = minExtendSeconds, maxExtendSeconds
		} else if reference && !supportsFrames(x.Call.Model) {
			hi = maxClassicReferenceSeconds
		}
		if s, whole, ok := mediaformat.WholeSeconds(v); ok && (!whole || s < lo || s > hi) {
			clamped := min(max(s, lo), hi)
			warn("duration", fmt.Sprintf("xAI takes %d to %d seconds here. The duration was changed to %d.", lo, hi, clamped))
			body["duration"] = clamped
		}
	}
	if ar := c.Get("aspectRatio"); ar.Exists() {
		if edit || extend {
			warn("aspectRatio", "xAI video editing and extension do not support a custom aspect ratio.")
		} else {
			body["aspect_ratio"] = ar.String()
		}
	}
	res := po.Get("resolution").String()
	if res == "" {
		if r := c.Get("resolution"); r.Exists() {
			mapped, ok := resolutions[r.String()]
			if !ok && cross {

				if w, h, isSize := mediashape.ParseSize(r.String()); isSize && tiers[mediashape.Tier(w, h)] {
					mapped, ok = mediashape.Tier(w, h), true
					if !c.Get("aspectRatio").Exists() && !edit && !extend {
						body["aspect_ratio"] = mediashape.AspectOf(w, h)
					}
				}
			}
			if !ok {
				warn("resolution", "Unrecognized resolution \""+r.String()+"\". Use providerOptions.xai.resolution with \"480p\", \"720p\", or \"1080p\".")
			}
			res = mapped
		} else if o := mediashape.Options(v); o != nil && o.ResolutionTier != nil {
			if tier := string(*o.ResolutionTier); tiers[tier] {
				res = tier
			} else {
				warn("ext.VideoGenerationOptions.resolutionTier", "xAI takes 480p, 720p or 1080p; the tier "+tier+" was dropped.")
			}
		}
	}
	if cross {
		mediaformat.UnsupportedOptions(x, v)
		mediaformat.ForeignOptions(x, v.ProviderOptions, namespace)
	}
	if res != "" {
		if edit || extend {
			warn("resolution", "xAI video editing and extension do not support custom resolution.")
		} else {
			body["resolution"] = res
		}
	}
	if ga := c.Get("generateAudio"); ga.Exists() {
		if edit || extend {
			warn("generateAudio", "xAI video editing and extension do not support generateAudio.")
		} else {
			body["generate_audio"] = ga.Bool()
		}
	}
	if edit || extend {
		if id := po.Get("videoFileId"); id.Exists() {
			body["video"] = map[string]string{"file_id": id.String()}
		} else {
			body["video"] = map[string]string{"url": po.Get("videoUrl").String()}
		}
	}
	start := frame(c, "first_frame")
	if !start.Exists() {
		start = c.Get("image")
	}
	if start.IsObject() {
		if mediaKind(start) == "video" {
			warn("image", "xAI accepts an image start frame only. The video was ignored.")
		} else {
			body["image"] = map[string]string{"url": fileURL(start)}
		}
	} else if id := po.Get("imageFileId"); id.Exists() {
		body["image"] = map[string]string{"file_id": id.String()}
	}
	last, lastID := frame(c, "last_frame"), po.Get("lastFrameFileId")
	if last.IsObject() || lastID.Exists() {
		if !supportsFrames(x.Call.Model) || edit || extend || mediaKind(last) == "video" {
			warn("frameImages", "xAI only supports an image last_frame with \""+versionWithFrames+"\" video generation. The last frame was ignored.")
		} else if last.IsObject() {
			body["last_frame"] = map[string]string{"url": fileURL(last)}
		} else {
			body["last_frame"] = map[string]string{"file_id": lastID.String()}
		}
	}
	if kf := po.Get("keyframes"); kf.IsArray() && len(kf.Array()) > 0 {
		if !supportsFrames(x.Call.Model) || edit || extend {
			warn("keyframes", "xAI only supports keyframes with \""+versionWithFrames+"\" video generation.")
		} else {
			var out []map[string]any
			for _, k := range kf.Array() {
				image := map[string]string{"url": k.Get("imageUrl").String()}
				if id := k.Get("imageFileId"); id.Exists() {
					image = map[string]string{"file_id": id.String()}
				}
				out = append(out, map[string]any{"image": image, "timestamp_s": json.RawMessage(k.Get("timestampSeconds").Raw)})
			}
			body["keyframes"] = out
		}
	}
	if reference {
		var images, audios []map[string]string
		for _, r := range c.Get("inputReferences").Array() {
			switch mediaKind(r) {
			case "image":
				images = append(images, map[string]string{"url": fileURL(r)})
			case "audio":
				audios = append(audios, map[string]string{"url": fileURL(r)})
			default:
				warn("inputReferences", "xAI reference-to-video does not accept video references. The video reference was ignored.")
			}
		}
		if refs := po.Get("referenceImages").Array(); len(refs) > 0 {

			images = images[:0]
			for _, r := range refs {
				if id := r.Get("fileId"); id.Exists() {
					images = append(images, map[string]string{"file_id": id.String()})
				} else {
					images = append(images, map[string]string{"url": r.Get("url").String()})
				}
			}
		}
		if len(images) == 0 {
			for _, u := range po.Get("referenceImageUrls").Array() {
				images = append(images, map[string]string{"url": u.String()})
			}
		}
		if limit := referenceImageLimit(x.Call.Model); cross && len(images) > limit {
			warn("inputReferences", fmt.Sprintf("xAI accepts at most %d reference images for this model. Extra references were ignored.", limit))
			images = images[:limit]
		}
		if len(images) > 0 {
			body["reference_images"] = images
		}
		for _, v := range po.Get("referenceVoiceIds").Array() {
			audios = append(audios, map[string]string{"voice_id": v.String()})
		}
		if len(audios) > 3 {
			warn("inputReferences", "xAI accepts at most three audio references. Extra references were ignored.")
			audios = audios[:3]
		}
		if len(audios) > 0 {
			body["reference_audios"] = audios
		}
		if body["resolution"] == "1080p" {
			warn("resolution", "xAI reference-to-video supports up to 720p. The resolution was lowered to 720p.")
			body["resolution"] = "720p"
		}
	}
	if so := po.Get("storageOptions"); so.IsObject() {
		storage := map[string]any{"filename": so.Get("filename").String()}
		if v := so.Get("expiresAfter"); v.Exists() {
			storage["expires_after"] = json.RawMessage(v.Raw)
		}
		if pu := so.Get("publicUrl"); pu.Exists() {
			if pu.IsBool() {
				storage["public_url"] = pu.Bool()
			} else {
				inner := map[string]any{}
				if v := pu.Get("expiresAfter"); v.Exists() {
					inner["expires_after"] = json.RawMessage(v.Raw)
				}
				storage["public_url"] = inner
			}
		}
		body["storage_options"] = storage
	}
	if o := po.Get("output"); o.IsObject() {
		body["output"] = json.RawMessage(o.Raw)
	}

	if u := po.Get("user"); u.Exists() && !extend {
		body["user"] = u.String()
	}
	for k, v := range body {
		if err := x.Wire.Set(k, v); err != nil {
			return err
		}
	}
	return nil
}

func referenceImageLimit(model string) int {
	if supportsFrames(model) {
		return maxReferenceImages
	}
	return maxClassicReferenceImages
}

func refOf(r gjson.Result) (url, fileID string) {
	url = r.Get("url").String()
	if url == "" {
		url = r.Get("image_url").String()
	}
	return url, r.Get("file_id").String()
}

func fileOf(url string) v4.VideoModelFile {
	if mt, data, ok := structure.ParseDataURL(url); ok {
		return v4.VideoModelFile{Type: v4.VideoModelFileTypeFile, Data: data, MediaType: structure.Ptr(mt)}
	}
	return v4.VideoModelFile{Type: v4.VideoModelFileTypeURL, URL: structure.Ptr(url)}
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	w := x.Wire
	req := v4.VideoModelCallOptions{N: 1, ProviderOptions: map[string]json.RawMessage{}}
	opts := map[string]any{}
	if p := w.Get("prompt"); p.Exists() {
		req.Prompt = structure.Ptr(p.String())
	}

	d := w.Get("duration")
	if !d.Exists() {
		d = w.Get("seconds")
	}
	if d.Exists() {
		text := strings.TrimSpace(d.String())
		if _, err := strconv.ParseFloat(text, 64); err != nil {
			x.Tolerate("duration", structure.TolerateDropped)
		} else {
			n := json.Number(text)
			req.Duration = &n
		}
	}
	if v := w.Get("aspect_ratio"); v.Exists() {
		req.AspectRatio = structure.Ptr(v.String())
	}
	tier := ""
	if v := w.Get("resolution"); v.Exists() {
		if _, ok := mediashape.NormalizeTier(v.String()); ok {
			tier = v.String()
		} else {
			opts["resolution"] = v.String()
		}
	}
	if v := w.Get("generate_audio"); v.Exists() {
		req.GenerateAudio = structure.Ptr(v.Bool())
	}
	if v := w.Get("video"); v.IsObject() {
		if url, id := refOf(v); id != "" {
			opts["videoFileId"] = id
		} else {
			opts["videoUrl"] = url
		}
		opts["mode"] = "edit-video"
		if strings.HasSuffix(x.Call.Endpoint, ".extend") || strings.Contains(x.Call.Endpoint, "extension") {
			opts["mode"] = "extend-video"
		}
	}

	image := w.Get("image")
	if !image.Exists() {
		image = w.Get("input_reference")
	}
	if image.IsObject() {
		if url, id := refOf(image); id != "" {
			opts["imageFileId"] = id
		} else if url != "" {
			f := fileOf(url)
			req.Image = &f
		}
	}
	if v := w.Get("last_frame"); v.IsObject() {
		if url, id := refOf(v); id != "" {
			opts["lastFrameFileId"] = id
		} else if url != "" {
			frames := []v4.VideoModelFrameImage{{FrameType: v4.VideoModelFrameTypeLastFrame, Image: fileOf(url)}}
			if req.Image != nil {
				frames = append([]v4.VideoModelFrameImage{{FrameType: v4.VideoModelFrameTypeFirstFrame, Image: *req.Image}}, frames...)
				req.Image = nil
			}
			req.FrameImages = frames
		}
	}

	var references []map[string]string
	fileReferences := false
	for _, r := range w.Get("reference_images").Array() {
		url, id := refOf(r)
		if id != "" {
			fileReferences = true
			references = append(references, map[string]string{"fileId": id})
			continue
		}
		references = append(references, map[string]string{"url": url})
		req.InputReferences = append(req.InputReferences, fileOf(url))
	}
	if fileReferences {
		opts["referenceImages"] = references
	}
	var voices []string
	for _, a := range w.Get("reference_audios").Array() {
		if id := a.Get("voice_id"); id.Exists() {
			voices = append(voices, id.String())
			continue
		}
		f := fileOf(a.Get("url").String())
		if f.MediaType == nil {

			mt := structure.ExtensionToMediaType(strings.TrimSuffix(a.Get("url").String(), "/"))
			if structure.TopLevelMediaType(mt) != "audio" {
				mt = "audio/*"
			}
			f.MediaType = &mt
		}
		req.InputReferences = append(req.InputReferences, f)
	}
	if len(voices) > 0 {
		opts["referenceVoiceIds"] = voices
	}
	if kf := w.Get("keyframes"); kf.IsArray() {
		var out []map[string]any
		for _, k := range kf.Array() {
			entry := map[string]any{"timestampSeconds": json.RawMessage(k.Get("timestamp_s").Raw)}
			if url, id := refOf(k.Get("image")); id != "" {
				entry["imageFileId"] = id
			} else {
				entry["imageUrl"] = url
			}
			out = append(out, entry)
		}
		opts["keyframes"] = out
	}
	if so := w.Get("storage_options"); so.IsObject() {
		storage := map[string]any{"filename": so.Get("filename").String()}
		if v := so.Get("expires_after"); v.Exists() {
			storage["expiresAfter"] = json.RawMessage(v.Raw)
		}
		if pu := so.Get("public_url"); pu.Exists() {
			if pu.IsBool() {
				storage["publicUrl"] = pu.Bool()
			} else {
				inner := map[string]any{}
				if v := pu.Get("expires_after"); v.Exists() {
					inner["expiresAfter"] = json.RawMessage(v.Raw)
				}
				storage["publicUrl"] = inner
			}
		}
		opts["storageOptions"] = storage
	}
	if u := w.Get("user"); u.Exists() {
		opts["user"] = u.String()
	}
	if o := w.Get("output"); o.IsObject() {
		opts["output"] = json.RawMessage(o.Raw)
	}
	if len(opts) > 0 {
		raw, err := structure.MarshalRaw(opts)
		if err != nil {
			return err
		}
		req.ProviderOptions[namespace] = raw
	}
	cv := &composite.VideoRequest{VideoModelCallOptions: req}
	if tier != "" {
		mediaformat.SetResolutionTier(cv, tier)
	}
	return mediaformat.StoreVideo(x, cv)
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
}
