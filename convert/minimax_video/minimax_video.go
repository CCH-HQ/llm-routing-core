// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package minimaxvideo provides minimaxvideo primitives.
package minimaxvideo

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/minimax_video."
	codecID   = "minimax_video"
	namespace = "minimax"
)

var (
	v1Seconds     = []int64{6, 10}
	v1Resolutions = []string{"512P", "720P", "768P", "1080P"}
)

var optionWire = map[string]string{"fastPretreatment": "fast_pretreatment", "subjectReference": "subject_reference"}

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
	opts := mediashape.Options(v)
	if opts != nil && opts.EnhancePrompt != nil {
		body["prompt_optimizer"] = *opts.EnhancePrompt
	} else if optimizer, ok := po.Get("promptOptimizer"); ok {
		body["prompt_optimizer"] = optimizer.Bool()
	}
	encodeResolution(x, v, body, cross)
	encodeDuration(x, v, body, cross)
	if start := mediaformat.StartImage(v); start != nil {
		if mediaformat.MediaKind(*start) != "image" {
			mediaformat.Unsupported(x, "image", "MiniMax takes an image as the first frame; the "+mediaformat.MediaKind(*start)+" was ignored")
		} else {
			body["first_frame_image"] = mediaformat.FileURL(*start)
		}
	}
	if last := mediaformat.LastFrame(v); last != nil {
		if mediaformat.MediaKind(*last) != "image" {
			mediaformat.Unsupported(x, "frameImages.last_frame", "MiniMax takes an image as the last frame; it was ignored")
		} else {
			body["last_frame_image"] = mediaformat.FileURL(*last)
		}
	}
	if opts != nil && opts.Watermark != nil {
		body["aigc_watermark"] = *opts.Watermark
	} else if wm, ok := po.Get("aigcWatermark"); ok {
		body["aigc_watermark"] = wm.Bool()
	}
	for key, wire := range optionWire {
		if raw := po.Raw(key); raw != nil {
			body[wire] = raw
		}
	}
	handled := map[string]bool{"promptOptimizer": true, "aigcWatermark": true, "fastPretreatment": true, "subjectReference": true}
	po.Each(handled, func(key string, raw json.RawMessage) {
		if cross {

			mediaformat.Unsupported(x, "providerOptions.minimax."+key, "the first-generation MiniMax video API has no such parameter")
			return
		}
		body[key] = raw
	})
	if len(v.InputReferences) > 0 {
		mediaformat.Unsupported(x, "inputReferences", "MiniMax first-generation video takes subject references only through providerOptions.minimax.subjectReference; the references were ignored")
	}
	if v.GenerateAudio != nil {
		mediaformat.Unsupported(x, "generateAudio", "The MiniMax video API does not expose an audio parameter.")
	}
	mediaformat.UnsupportedCommon(x, v, "seed", "fps", "n", "aspectRatio")
	mediaformat.UnsupportedOptions(x, v, mediaformat.OptEnhancePrompt, mediaformat.OptWatermark)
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

func encodeDuration(x *structure.Exchange, v *composite.VideoRequest, body map[string]any, cross bool) {
	if !cross {
		if s, whole, ok := mediaformat.WholeSeconds(v); ok && whole {
			body["duration"] = s
		} else if ok {
			mediaformat.Unsupported(x, "duration", "MiniMax takes 6 or 10 seconds; the duration "+mediaformat.DurationText(v)+" was dropped")
		}
		return
	}
	seconds, exact, ok := mediaformat.NearestSeconds(v, v1Seconds)
	if !ok {
		return
	}
	if body["resolution"] == "1080P" && seconds != 6 {
		seconds, exact = 6, false
	}
	if !exact {
		mediaformat.Unsupported(x, "duration", fmt.Sprintf("MiniMax takes 6 or 10 seconds (6 at 1080P); the duration %s was changed to %d", mediaformat.DurationText(v), seconds))
	}
	body["duration"] = seconds
}

func encodeResolution(x *structure.Exchange, v *composite.VideoRequest, body map[string]any, cross bool) {
	feature, tier := "resolution", ""
	opts := mediashape.Options(v)
	switch {
	case v.Resolution != nil:
		if w, h, ok := mediashape.ParseSize(*v.Resolution); ok {
			tier = mediashape.Tier(w, h)
		} else if t, ok := mediashape.NormalizeTier(*v.Resolution); ok {
			tier = t
		} else if !cross {
			body["resolution"] = *v.Resolution
			return
		}
	case opts != nil && opts.ResolutionTier != nil:
		feature, tier = "ext.VideoGenerationOptions.resolutionTier", string(*opts.ResolutionTier)
	default:
		return
	}
	name := strings.ToUpper(tier)
	if slices.Contains(v1Resolutions, name) {
		body["resolution"] = name
		return
	}
	nearest, ok := mediaformat.NearestTier(name, v1Resolutions)
	if !ok || !cross {
		mediaformat.Unsupported(x, feature, "MiniMax takes 512P, 720P, 768P or 1080P; the resolution "+name+" was dropped")
		return
	}
	mediaformat.Unsupported(x, feature, "MiniMax takes 512P, 720P, 768P or 1080P; the resolution "+name+" was changed to "+nearest)
	body["resolution"] = nearest
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	v := &composite.VideoRequest{}
	v.N = 1
	opts := mediaformat.NewBuilder()
	wireOption := map[string]string{}
	for k, w := range optionWire {
		wireOption[w] = k
	}
	startURL, lastURL := "", ""
	x.Wire.Get("@this").ForEach(func(k, val gjson.Result) bool {
		switch key := k.String(); key {
		case "model":
		case "prompt":
			v.Prompt = structure.Ptr(val.String())
		case "prompt_optimizer":
			mediaformat.GenerationOptions(v).EnhancePrompt = structure.Ptr(val.Bool())
		case "duration":
			n := json.Number(val.Raw)
			v.Duration = &n
		case "resolution":
			mediaformat.SetResolutionTier(v, val.String())
		case "first_frame_image":
			startURL = val.String()
		case "last_frame_image":
			lastURL = val.String()
		case "aigc_watermark":
			mediaformat.GenerationOptions(v).Watermark = structure.Ptr(val.Bool())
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
	if startURL != "" || lastURL != "" {
		start := fileOrNil(startURL)
		end := fileOrNil(lastURL)
		mediaformat.SetFrames(v, start, end)
	}
	v.ProviderOptions = map[string]json.RawMessage{}
	if err := opts.Apply(v.ProviderOptions, namespace); err != nil {
		return err
	}
	return mediaformat.StoreVideo(x, v)
}

func fileOrNil(link string) *v4.VideoModelFile {
	if link == "" {
		return nil
	}
	f := mediaformat.FileOf(link, "")
	return &f
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
}
