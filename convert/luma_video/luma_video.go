// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package lumavideo provides lumavideo primitives.
package lumavideo

import (
	"encoding/json"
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
	pkgPath   = "pkg/convert/luma_video."
	codecID   = "luma_video"
	namespace = "luma"
)

var (
	lumaSeconds = map[int64]bool{5: true, 9: true, 10: true}
	lumaTiers   = map[string]bool{"540p": true, "720p": true, "1080p": true, "4k": true}
)

func keyframe(x *structure.Exchange, f v4.VideoModelFile, feature string) map[string]string {
	if f.Type != v4.VideoModelFileTypeURL || f.URL == nil {
		mediaformat.Unsupported(x, feature, "Luma takes keyframe images by URL; the inline image was dropped")
		return nil
	}
	return map[string]string{"type": "image", "url": *f.URL}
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
	body := map[string]any{}
	if v.Prompt != nil {
		body["prompt"] = *v.Prompt
	}
	if v.AspectRatio != nil {
		body["aspect_ratio"] = *v.AspectRatio
	} else if w, h, ok := mediaformat.StatedSize(v); ok && cross {
		body["aspect_ratio"] = mediashape.AspectOf(w, h)
	}
	encodeResolution(x, v, body, cross)
	if v.Duration != nil && !cross {
		body["duration"] = string(*v.Duration) + "s"
	} else if s, whole, ok := mediaformat.WholeSeconds(v); ok {
		if whole && lumaSeconds[s] {
			body["duration"] = strconv.FormatInt(s, 10) + "s"
		} else {
			mediaformat.Unsupported(x, "duration", "Luma takes 5s or 9s; the duration "+mediaformat.DurationText(v)+" was dropped")
		}
	}
	if o := mediashape.Options(v); o != nil && o.Loop != nil {
		body["loop"] = *o.Loop
	}
	frames := map[string]any{}
	if raw := po.Raw("keyframes"); raw != nil {
		gjson.ParseBytes(raw).ForEach(func(k, val gjson.Result) bool {
			frames[k.String()] = json.RawMessage(val.Raw)
			return true
		})
	}
	if start := mediaformat.StartImage(v); start != nil {
		if kf := keyframe(x, *start, "image"); kf != nil {
			frames["frame0"] = kf
		}
	}
	if last := mediaformat.LastFrame(v); last != nil {
		if kf := keyframe(x, *last, "frameImages.last_frame"); kf != nil {
			frames["frame1"] = kf
		}
	}
	if len(frames) > 0 {
		body["keyframes"] = frames
	}
	po.Each(map[string]bool{"keyframes": true}, func(key string, raw json.RawMessage) {
		body[key] = raw
	})
	mediaformat.UnsupportedCommon(x, v, "seed", "fps", "n", "generateAudio", "inputReferences")
	mediaformat.UnsupportedOptions(x, v, mediaformat.OptLoop)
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
	feature, tier := "resolution", ""
	opts := mediashape.Options(v)
	switch {
	case v.Resolution != nil:
		w, h, ok := mediashape.ParseSize(*v.Resolution)
		if !ok {
			body["resolution"] = *v.Resolution
			return
		}
		tier = mediashape.Tier(w, h)
	case opts != nil && opts.ResolutionTier != nil:
		feature, tier = "ext.VideoGenerationOptions.resolutionTier", string(*opts.ResolutionTier)
	default:
		return
	}
	if !lumaTiers[tier] && cross {
		mediaformat.Unsupported(x, feature, "Luma takes 540p, 720p, 1080p or 4k; the resolution "+tier+" was dropped")
		return
	}
	body["resolution"] = tier
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	v := &composite.VideoRequest{}
	v.N = 1
	opts := mediaformat.NewBuilder()
	var first, last *v4.VideoModelFile
	var setErr error
	x.Wire.Get("@this").ForEach(func(k, val gjson.Result) bool {
		switch key := k.String(); key {
		case "model":
		case "prompt":
			v.Prompt = structure.Ptr(val.String())
		case "aspect_ratio":
			v.AspectRatio = structure.Ptr(val.String())
		case "resolution":
			mediaformat.SetResolutionTier(v, val.String())
		case "duration":
			n := json.Number(strings.TrimSuffix(strings.TrimSpace(val.String()), "s"))
			v.Duration = &n
		case "loop":
			mediaformat.GenerationOptions(v).Loop = structure.Ptr(val.Bool())
		case "keyframes":
			others := map[string]json.RawMessage{}
			val.ForEach(func(name, frame gjson.Result) bool {
				if frame.Get("type").String() != "image" {
					others[name.String()] = json.RawMessage(frame.Raw)
					return true
				}
				f := mediaformat.FileOf(frame.Get("url").String(), "")
				switch name.String() {
				case "frame0":
					first = &f
				case "frame1":
					last = &f
				default:
					others[name.String()] = json.RawMessage(frame.Raw)
				}
				return true
			})
			if len(others) > 0 {
				setErr = opts.Set("keyframes", others)
			}
		case "callback_url":
			mediaformat.SetClientCallback(mediaformat.Ext(v), val.String(), "callback_url")
		default:
			opts.SetRaw(key, json.RawMessage(val.Raw))
		}
		return setErr == nil
	})
	if setErr != nil {
		return setErr
	}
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
