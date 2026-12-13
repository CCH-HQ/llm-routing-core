// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package falvideo provides falvideo primitives.
package falvideo

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/fal_video."
	codecID   = "fal_video"
	namespace = "fal"
)

var renamedOptions = map[string]string{
	"loop":            "loop",
	"motionStrength":  "motion_strength",
	"resolution":      "resolution",
	"negativePrompt":  "negative_prompt",
	"promptOptimizer": "prompt_optimizer",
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
	if start := mediaformat.StartImage(v); start != nil {
		body["image_url"] = mediaformat.FileURL(*start)
	}
	if v.AspectRatio != nil && *v.AspectRatio != "" {
		body["aspect_ratio"] = *v.AspectRatio
	}
	if s, whole, present := mediaformat.WholeSeconds(v); present {
		if whole {
			body["duration"] = strconv.FormatInt(s, 10) + "s"
		} else {
			mediaformat.Unsupported(x, "duration", "fal video models take whole seconds")
		}
	}
	if v.Seed != nil && *v.Seed != 0 {
		body["seed"] = *v.Seed
	}
	handled := map[string]bool{}
	for from, to := range renamedOptions {
		if raw := po.Raw(from); raw != nil {
			body[to] = raw
			handled[from] = true
		}
	}
	po.Each(handled, func(key string, raw json.RawMessage) {
		if _, ok := body[key]; !ok {
			body[key] = raw
		}
	})
	if cross {
		o := mediashape.Options(v)
		if o != nil && o.NegativePrompt != nil && body["negative_prompt"] == nil {
			body["negative_prompt"] = *o.NegativePrompt
		}
		if o != nil && o.Loop != nil && body["loop"] == nil {
			body["loop"] = *o.Loop
		}
		if tier := mediaformat.Tier(v); tier != "" && body["resolution"] == nil {
			body["resolution"] = strings.ToLower(tier)
		}
		mediaformat.UnsupportedOptions(x, v, mediaformat.OptNegativePrompt, mediaformat.OptLoop)
		mediaformat.ForeignOptions(x, v.ProviderOptions, namespace)
	}
	mediaformat.UnsupportedCommon(x, v, "fps", "n", "generateAudio", "inputReferences", "frameImages.last_frame")
	for k, val := range body {
		if err := x.Wire.Set(k, val); err != nil {
			return err
		}
	}
	return nil
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	v := &composite.VideoRequest{}
	v.N = 1
	opts := mediaformat.NewBuilder()
	wireToOption := map[string]string{}
	for from, to := range renamedOptions {
		wireToOption[to] = from
	}
	x.Wire.Get("@this").ForEach(func(k, val gjson.Result) bool {
		switch key := k.String(); key {
		case "prompt":
			v.Prompt = structure.Ptr(val.String())
		case "image_url":
			f := mediaformat.FileOf(val.String(), "")
			v.Image = &f
		case "aspect_ratio":
			v.AspectRatio = structure.Ptr(val.String())
		case "duration":
			n := json.Number(strings.TrimSuffix(strings.TrimSpace(val.String()), "s"))
			v.Duration = &n
		case "seed":
			v.Seed = structure.Ptr(val.Int())
		default:
			if option, ok := wireToOption[key]; ok {
				opts.SetRaw(option, json.RawMessage(val.Raw))
			} else {
				opts.SetRaw(key, json.RawMessage(val.Raw))
			}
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
