// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package runwayvideo provides runwayvideo primitives.
package runwayvideo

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
	pkgPath   = "pkg/convert/runway_video."
	codecID   = "runway_video"
	namespace = "runway"
)

var (
	genRatios = []string{"1280:720", "720:1280", "1104:832", "832:1104", "960:960", "1584:672"}
	veoRatios = []string{"1280:720", "720:1280", "1080:1920", "1920:1080"}
)

func veoModel(model string) bool { return strings.HasPrefix(model, "veo") }

func ratiosOf(model string) []string {
	if veoModel(model) {
		return veoRatios
	}
	return genRatios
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
	start := mediaformat.StartImage(v)
	if start == nil || mediaformat.MediaKind(*start) != "image" {
		return &structure.UnsupportedError{Field: "image", Reason: "the Runway image_to_video endpoint needs a start image"}
	}
	body := map[string]any{}
	if last := mediaformat.LastFrame(v); last != nil {
		if veoModel(model) || !cross {
			body["promptImage"] = []map[string]string{
				{"uri": mediaformat.FileURL(*start), "position": "first"},
				{"uri": mediaformat.FileURL(*last), "position": "last"},
			}
		} else {
			mediaformat.Unsupported(x, "frameImages.last_frame", "Runway "+model+" takes a first frame only; the last frame was dropped")
			body["promptImage"] = mediaformat.FileURL(*start)
		}
	} else {
		body["promptImage"] = mediaformat.FileURL(*start)
	}
	if v.Prompt != nil {
		body["promptText"] = *v.Prompt
	}
	encodeRatio(x, v, body, model, cross)
	if s, whole, ok := mediaformat.WholeSeconds(v); ok {
		valid := whole && s >= 2 && s <= 10
		if veoModel(model) {
			valid = whole && (s == 4 || s == 6 || s == 8)
		}
		if valid || (!cross && whole) {
			body["duration"] = s
		} else {
			mediaformat.Unsupported(x, "duration", "Runway "+model+" does not take the duration "+mediaformat.DurationText(v)+"; it was dropped")
		}
	}
	if v.Seed != nil {
		body["seed"] = *v.Seed
	}
	opts := mediashape.Options(v)
	handledOpts := []string{}
	if veoModel(model) || !cross {
		if v.GenerateAudio != nil {
			body["audio"] = *v.GenerateAudio
		}
		if opts != nil && opts.NegativePrompt != nil {
			body["negativePrompt"] = *opts.NegativePrompt
		}
		handledOpts = append(handledOpts, mediaformat.OptNegativePrompt)
	} else if v.GenerateAudio != nil {
		mediaformat.Unsupported(x, "generateAudio", "Runway "+model+" has no audio switch")
	}
	po.Each(nil, func(key string, raw json.RawMessage) {
		body[key] = raw
	})
	mediaformat.UnsupportedCommon(x, v, "fps", "n", "inputReferences")
	mediaformat.UnsupportedOptions(x, v, handledOpts...)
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

func encodeRatio(x *structure.Exchange, v *composite.VideoRequest, body map[string]any, model string, cross bool) {
	w, h, hasSize := mediaformat.Size(v)
	if !cross {
		if hasSize {
			body["ratio"] = mediashape.FormatSize(w, h, ":")
		} else if v.AspectRatio != nil {
			body["ratio"] = *v.AspectRatio
		}
		return
	}
	aspect := mediaformat.Aspect(v)
	if !hasSize && aspect == "" {
		return
	}
	allowed := ratiosOf(model)
	if hasSize {
		exact := mediashape.FormatSize(w, h, ":")
		for _, r := range allowed {
			if r == exact {
				body["ratio"] = r
				return
			}
		}
	}
	short := int64(1 << 30)
	if hasSize {
		short = min(w, h)
	}

	best, bestEdge, bestFits := "", int64(0), false
	for _, r := range allowed {
		rw, rh, _ := mediashape.ParseSize(r)
		if mediashape.AspectOf(rw, rh) != aspect {
			continue
		}
		edge := min(rw, rh)
		fits := edge <= short
		switch {
		case best == "",
			fits && !bestFits,
			fits && bestFits && edge > bestEdge,
			!fits && !bestFits && edge < bestEdge:
			best, bestEdge, bestFits = r, edge, fits
		}
	}
	if best == "" {
		mediaformat.Unsupported(x, "aspectRatio", "Runway "+model+" does not take the aspect ratio "+aspect+"; the ratio was dropped")
		return
	}
	body["ratio"] = best
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	v := &composite.VideoRequest{}
	v.N = 1
	opts := mediaformat.NewBuilder()
	var first, last *v4.VideoModelFile
	x.Wire.Get("@this").ForEach(func(k, val gjson.Result) bool {
		switch key := k.String(); key {
		case "model":
		case "promptText":
			v.Prompt = structure.Ptr(val.String())
		case "promptImage":
			if val.IsArray() {
				for _, item := range val.Array() {
					f := mediaformat.FileOf(item.Get("uri").String(), "")
					if item.Get("position").String() == "last" {
						last = &f
					} else {
						first = &f
					}
				}
			} else {
				f := mediaformat.FileOf(val.String(), "")
				first = &f
			}
		case "ratio":
			mediaformat.SetResolutionTier(v, val.String())
		case "duration":
			n := json.Number(val.Raw)
			v.Duration = &n
		case "seed":
			v.Seed = structure.Ptr(val.Int())
		case "audio":
			v.GenerateAudio = structure.Ptr(val.Bool())
		case "negativePrompt":
			mediaformat.GenerationOptions(v).NegativePrompt = structure.Ptr(val.String())
		default:
			opts.SetRaw(key, json.RawMessage(val.Raw))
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
