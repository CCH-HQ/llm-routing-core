// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package replicatevideo provides replicatevideo primitives.
package replicatevideo

import (
	"encoding/json"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/replicate_video."
	codecID   = "replicate_video"
	namespace = "replicate"
)

var pollOptions = map[string]bool{"pollIntervalMs": true, "pollTimeoutMs": true, "maxWaitTimeInSeconds": true}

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
	input := map[string]any{}
	if v.Prompt != nil {
		input["prompt"] = *v.Prompt
	}
	if start := mediaformat.StartImage(v); start != nil {
		input["image"] = mediaformat.FileURL(*start)
	}
	if v.AspectRatio != nil && *v.AspectRatio != "" {
		input["aspect_ratio"] = *v.AspectRatio
	}
	if v.Resolution != nil && *v.Resolution != "" {
		input["size"] = *v.Resolution
	} else if w, h, ok := mediaformat.StatedSize(v); ok && cross {
		input["size"] = mediashape.FormatSize(w, h, "x")
	}
	if v.Duration != nil {
		if _, positive := mediashape.Number(v.Duration); positive {
			input["duration"] = json.RawMessage(*v.Duration)
		}
	} else if s, whole, ok := mediaformat.WholeSeconds(v); ok && whole {
		input["duration"] = s
	}
	if v.Fps != nil {
		if _, positive := mediashape.Number(v.Fps); positive {
			input["fps"] = json.RawMessage(*v.Fps)
		}
	}
	if v.Seed != nil && *v.Seed != 0 {
		input["seed"] = *v.Seed
	}
	po.Each(pollOptions, func(key string, raw json.RawMessage) {
		input[key] = raw
	})
	mediaformat.UnsupportedCommon(x, v, "n", "generateAudio", "inputReferences", "frameImages.last_frame")
	mediaformat.UnsupportedOptions(x, v)
	if cross {
		mediaformat.ForeignOptions(x, v.ProviderOptions, namespace)
	}
	return x.Wire.Set("input", input)
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	v := &composite.VideoRequest{}
	v.N = 1
	opts := mediaformat.NewBuilder()
	x.Wire.Get("input").ForEach(func(k, val gjson.Result) bool {
		switch key := k.String(); key {
		case "prompt":
			v.Prompt = structure.Ptr(val.String())
		case "image":
			f := mediaformat.FileOf(val.String(), "")
			v.Image = &f
		case "aspect_ratio":
			v.AspectRatio = structure.Ptr(val.String())
		case "size":
			mediaformat.SetResolutionTier(v, val.String())
		case "duration":
			n := json.Number(val.Raw)
			v.Duration = &n
		case "fps":
			n := json.Number(val.Raw)
			v.Fps = &n
		case "seed":
			v.Seed = structure.Ptr(val.Int())
		default:
			opts.SetRaw(key, json.RawMessage(val.Raw))
		}
		return true
	})
	if hook := x.Wire.Get("webhook"); hook.Exists() {
		mediaformat.SetClientCallback(mediaformat.Ext(v), hook.String(), "webhook")
	}
	if x.Wire.Get("webhook_events_filter").Exists() {
		x.Tolerate("webhook_events_filter", structure.TolerateDropped)
	}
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
