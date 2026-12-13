// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package klingvideo provides klingvideo primitives.
package klingvideo

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/kling_video."
	codecID   = "kling_video"
	namespace = "klingai"
)

var klingSeconds = map[int64]bool{5: true, 10: true}

var handledOptions = map[string]bool{
	"mode": true, "pollIntervalMs": true, "pollTimeoutMs": true, "negativePrompt": true, "sound": true, "cfgScale": true,
	"cameraControl": true, "multiShot": true, "shotType": true, "multiPrompt": true, "elementList": true, "voiceList": true,
	"imageTail": true, "staticMask": true, "dynamicMasks": true, "videoUrl": true, "characterOrientation": true,
	"keepOriginalSound": true, "watermarkEnabled": true,
}

var optionWire = map[string]string{
	"cfgScale": "cfg_scale", "cameraControl": "camera_control", "multiShot": "multi_shot", "shotType": "shot_type",
	"multiPrompt": "multi_prompt", "voiceList": "voice_list",
}

var i2vOnlyWire = map[string]string{"staticMask": "static_mask", "dynamicMasks": "dynamic_masks", "elementList": "element_list"}

func imageToVideo(endpoint string) bool { return strings.HasSuffix(endpoint, "~image2video") }

func imageString(f v4.VideoModelFile) string {
	if f.Type == v4.VideoModelFileTypeURL {
		return mediaformat.Str(f.URL)
	}
	return f.Data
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
	i2v := imageToVideo(x.Call.Endpoint)
	start := mediaformat.StartImage(v)
	if start != nil && mediaformat.MediaKind(*start) == "video" {
		mediaformat.Unsupported(x, "image", "KlingAI does not accept video as a frame image; it was ignored.")
		start = nil
	}
	switch {
	case !i2v && start != nil:
		return &structure.UnsupportedError{Field: "image", Reason: "the Kling text-to-video endpoint takes no image; the request needs the image-to-video endpoint"}
	case i2v && start == nil:
		return &structure.UnsupportedError{Field: "image", Reason: "the Kling image-to-video endpoint needs a start image"}
	}
	body := map[string]any{}
	if v.Prompt != nil {
		body["prompt"] = *v.Prompt
	}
	opts := mediashape.Options(v)
	if opts != nil && opts.NegativePrompt != nil {
		body["negative_prompt"] = *opts.NegativePrompt
	} else if np, ok := po.Get("negativePrompt"); ok {
		body["negative_prompt"] = np.String()
	}
	if v.GenerateAudio != nil {
		body["sound"] = map[bool]string{true: "on", false: "off"}[*v.GenerateAudio]
	} else if s, ok := po.Get("sound"); ok {
		body["sound"] = s.String()
	}
	encodeMode(x, v, po, body, cross)
	for key, wire := range optionWire {
		if raw := po.Raw(key); raw != nil {
			body[wire] = raw
		}
	}
	for key, wire := range i2vOnlyWire {
		if raw := po.Raw(key); raw != nil {
			if i2v {
				body[wire] = raw
			} else {
				mediaformat.Unsupported(x, "providerOptions.klingai."+key, "KlingAI text-to-video does not take "+key)
			}
		}
	}
	if opts != nil && opts.Watermark != nil {
		body["watermark_info"] = map[string]bool{"enabled": *opts.Watermark}
	} else if wm, ok := po.Get("watermarkEnabled"); ok {
		body["watermark_info"] = map[string]bool{"enabled": wm.Bool()}
	}
	encodeDuration(x, v, body, cross)
	if i2v && start != nil {
		body["image"] = imageString(*start)
		if last := mediaformat.LastFrame(v); last != nil {
			if mediaformat.MediaKind(*last) == "video" {
				mediaformat.Unsupported(x, "frameImages.last_frame", "KlingAI does not accept video as a frame image; it was ignored.")
			} else {
				body["image_tail"] = imageString(*last)
			}
		} else if tail, ok := po.Get("imageTail"); ok {
			body["image_tail"] = tail.String()
		}
		if v.AspectRatio != nil {
			mediaformat.Unsupported(x, "aspectRatio", "KlingAI image-to-video does not support aspectRatio. The output dimensions are determined by the input image.")
		}
	} else {
		if v.AspectRatio != nil {
			body["aspect_ratio"] = *v.AspectRatio
		} else if w, h, ok := mediaformat.StatedSize(v); ok && cross {
			body["aspect_ratio"] = mediashape.AspectOf(w, h)
		}
		if mediaformat.LastFrame(v) != nil {
			mediaformat.Unsupported(x, "frameImages.last_frame", "KlingAI text-to-video does not take a last frame.")
		}
	}
	if len(v.InputReferences) > 0 {
		mediaformat.Unsupported(x, "inputReferences", "KlingAI only supports inputReferences (reference-to-video) on multi-image models. The reference images were ignored.")
	}
	po.Each(handledOptions, func(key string, raw json.RawMessage) {
		body[key] = raw
	})
	mediaformat.UnsupportedCommon(x, v, "seed", "fps", "n")
	mediaformat.UnsupportedOptions(x, v, mediaformat.OptNegativePrompt, mediaformat.OptWatermark, mediaformat.OptMode)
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

func encodeMode(x *structure.Exchange, v *composite.VideoRequest, po mediaformat.Options, body map[string]any, cross bool) {
	opts := mediashape.Options(v)
	switch {
	case opts != nil && opts.Mode != nil && (*opts.Mode == ext.VideoGenerationOptionsModeStd || *opts.Mode == ext.VideoGenerationOptionsModePro):
		body["mode"] = string(*opts.Mode)
	case opts != nil && opts.Mode != nil:
		mediaformat.Unsupported(x, "ext.VideoGenerationOptions.mode", "KlingAI takes the std or pro mode; the mode "+string(*opts.Mode)+" was dropped")
	default:
		if m, ok := po.Get("mode"); ok {
			body["mode"] = m.String()
		}
	}
	tier := mediaformat.Tier(v)
	if tier == "" {
		return
	}
	if _, set := body["mode"]; !set && cross {
		edge, _ := mediashape.TierEdge(tier)
		body["mode"] = map[bool]string{true: "std", false: "pro"}[edge <= 720]
		return
	}
	if v.Resolution != nil {
		mediaformat.Unsupported(x, "resolution", "KlingAI video models do not support the resolution option.")
	} else {
		mediaformat.Unsupported(x, "ext.VideoGenerationOptions.resolutionTier", "KlingAI video models do not support the resolution option.")
	}
}

func encodeDuration(x *structure.Exchange, v *composite.VideoRequest, body map[string]any, cross bool) {
	if v.Duration != nil && !cross {
		body["duration"] = string(*v.Duration)
		return
	}
	s, whole, ok := mediaformat.WholeSeconds(v)
	if !ok {
		return
	}
	if !whole || !klingSeconds[s] {
		mediaformat.Unsupported(x, "duration", "KlingAI takes 5 or 10 seconds; the duration "+mediaformat.DurationText(v)+" was dropped")
		return
	}
	body["duration"] = strconv.FormatInt(s, 10)
}

func imageFile(s string) v4.VideoModelFile {
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "data:") {
		return mediaformat.FileOf(s, "")
	}
	return v4.VideoModelFile{Type: v4.VideoModelFileTypeFile, Data: s, MediaType: structure.Ptr("image/png")}
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	v := &composite.VideoRequest{}
	v.N = 1
	opts := mediaformat.NewBuilder()
	var first, last *v4.VideoModelFile
	wireOption := map[string]string{}
	for k, w := range optionWire {
		wireOption[w] = k
	}
	for k, w := range i2vOnlyWire {
		wireOption[w] = k
	}
	x.Wire.Get("@this").ForEach(func(k, val gjson.Result) bool {
		key := k.String()
		switch key {
		case "model_name", "model":
		case "prompt":
			v.Prompt = structure.Ptr(val.String())
		case "negative_prompt":
			mediaformat.GenerationOptions(v).NegativePrompt = structure.Ptr(val.String())
		case "sound":
			v.GenerateAudio = structure.Ptr(val.String() == "on")
		case "mode":
			mode := ext.VideoGenerationOptionsMode(val.String())
			if mode.Valid() {
				mediaformat.GenerationOptions(v).Mode = &mode
			} else {
				opts.SetRaw("mode", json.RawMessage(val.Raw))
			}
		case "aspect_ratio":
			v.AspectRatio = structure.Ptr(val.String())
		case "duration":
			n := json.Number(strings.Trim(val.Raw, `"`))
			v.Duration = &n
		case "image":
			f := imageFile(val.String())
			first = &f
		case "image_tail":
			f := imageFile(val.String())
			last = &f
		case "watermark_info":
			if e := val.Get("enabled"); e.Exists() {
				mediaformat.GenerationOptions(v).Watermark = structure.Ptr(e.Bool())
			}
		case "callback_url":
			mediaformat.SetClientCallback(mediaformat.Ext(v), val.String(), "callback_url")
		default:
			if name, ok := wireOption[key]; ok {
				opts.SetRaw(name, json.RawMessage(val.Raw))
			} else {
				opts.SetRaw(key, json.RawMessage(val.Raw))
			}
		}
		return true
	})
	mediaformat.SetFrames(v, first, last)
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
