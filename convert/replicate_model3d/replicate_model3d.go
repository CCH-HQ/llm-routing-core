// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package replicatemodel3d provides replicatemodel3d primitives.
package replicatemodel3d

import (
	"encoding/json"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/replicate_model3d."
	codecID   = "replicate_model3d"
	namespace = "replicate"
)

type replicateModelShape struct {
	singleImageKey string
	multiViews     bool
	seedKey        string
	trellisDefault bool
}

func replicateShapeOf(model string) replicateModelShape {
	m := strings.ToLower(strings.TrimSpace(model))
	if idx := strings.IndexByte(m, ':'); idx >= 0 {
		m = m[:idx]
	}
	switch {
	case strings.HasPrefix(m, "tencent/hunyuan3d-2mv"):
		return replicateModelShape{multiViews: true, seedKey: "seed"}
	case strings.HasPrefix(m, "prunaai/hunyuan3d-2"):
		return replicateModelShape{singleImageKey: "image_path", seedKey: "generator_seed"}
	case strings.HasPrefix(m, "adirik/wonder3d"):
		return replicateModelShape{singleImageKey: "image", seedKey: "random_seed"}
	case strings.HasPrefix(m, "tencent/hunyuan-3d-"),
		strings.HasPrefix(m, "tencent/hunyuan3d-2"),
		strings.HasPrefix(m, "ndreca/hunyuan3d-"),
		strings.HasPrefix(m, "cjwbw/shap-e"):
		return replicateModelShape{singleImageKey: "image", seedKey: "seed"}
	case strings.HasPrefix(m, "firtoz/trellis"):
		return replicateModelShape{seedKey: "seed", trellisDefault: true}
	default:
		return replicateModelShape{seedKey: "seed"}
	}
}

var replicateViewFields = map[ext.Model3DImageView]string{
	ext.Model3DImageViewFront: "front_image",
	ext.Model3DImageViewBack:  "back_image",
	ext.Model3DImageViewLeft:  "left_image",
	ext.Model3DImageViewRight: "right_image",
}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	m, err := mediaformat.Model3D(x)
	if err != nil {
		return err
	}
	all, err := mediaformat.Model3DProviderOptions(m)
	if err != nil {
		return err
	}
	po, err := mediaformat.NamespaceOptions(all, namespace)
	if err != nil {
		return err
	}
	switch m.Task {
	case ext.Model3DRequestTaskTextToModel, ext.Model3DRequestTaskImageToModel, ext.Model3DRequestTaskMultiviewToModel:
	default:
		return &structure.UnsupportedError{Field: "task", Reason: "Replicate 3D predictions do not run the " + string(m.Task) + " task"}
	}
	sh := replicateShapeOf(x.Call.Model)
	input := map[string]any{}
	if len(m.Images) > 0 {
		links := make([]string, len(m.Images))
		for i, img := range m.Images {
			link := mediaformat.ImageURL(img)
			if link == "" {
				return &structure.UnsupportedError{Field: "images", Reason: "Replicate takes the input images by URL or data URL"}
			}
			links[i] = link
		}
		switch {
		case sh.multiViews:
			dropped := 0
			for i, img := range m.Images {
				view := ext.Model3DImageViewFront
				if img.View != nil {
					view = *img.View
				}
				field, ok := replicateViewFields[view]
				if !ok || input[field] != nil {
					dropped++
					continue
				}
				input[field] = links[i]
			}
			if dropped > 0 {
				mediaformat.ExtraImagesDropped(x, len(m.Images), len(m.Images)-dropped, x.Call.Model)
			}
		case sh.singleImageKey != "":
			main := mediaformat.MainImage(m.Images)
			input[sh.singleImageKey] = links[main]
			if len(m.Images) > 1 {
				mediaformat.ExtraImagesDropped(x, len(m.Images), 1, x.Call.Model)
			}
		default:
			input["images"] = links
		}
	}
	if m.Prompt != nil {
		input["prompt"] = *m.Prompt
	}
	if m.Seed != nil && sh.seedKey != "" {
		input[sh.seedKey] = *m.Seed
	}
	if sh.trellisDefault {
		if _, set := po.Get("generate_model"); !set {
			input["generate_model"] = true
		}
	}
	cross := x.Call.ClientCodec != "" && x.Call.ClientCodec != codecID
	for _, f := range []struct {
		feature string
		set     bool
	}{
		{"negativePrompt", m.NegativePrompt != nil}, {"faceLimit", m.FaceLimit != nil}, {"pbr", m.Pbr != nil},
		{"texture", m.Texture != nil}, {"topology", m.Topology != nil}, {"symmetry", m.Symmetry != nil},
		{"textureQuality", m.TextureQuality != nil}, {"outputFormats", len(m.OutputFormats) > 0},
		{"modelVersion", m.ModelVersion != nil && cross},
	} {
		if f.set {
			mediaformat.Unsupported(x, f.feature, "Replicate 3D models take model-specific inputs through providerOptions.replicate")
		}
	}
	po.Each(nil, func(key string, raw json.RawMessage) {
		if _, ok := input[key]; !ok {
			input[key] = raw
		}
	})
	if cross {
		mediaformat.ForeignOptions(x, all, namespace)
	}
	return x.Wire.Set("input", input)
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	m := &composite.Model3DRequest{}
	opts := mediaformat.NewBuilder()
	addView := func(v ext.Model3DImageView, s string) {
		img := mediaformat.ImageOf(s)
		img.View = &v
		m.Images = append(m.Images, img)
	}
	x.Wire.Get("input").ForEach(func(k, val gjson.Result) bool {
		switch key := k.String(); key {
		case "images":
			for _, img := range val.Array() {
				m.Images = append(m.Images, mediaformat.ImageOf(img.String()))
			}
		case "image", "image_path":
			m.Images = append(m.Images, mediaformat.ImageOf(val.String()))
		case "front_image":
			addView(ext.Model3DImageViewFront, val.String())
		case "back_image":
			addView(ext.Model3DImageViewBack, val.String())
		case "left_image":
			addView(ext.Model3DImageViewLeft, val.String())
		case "right_image":
			addView(ext.Model3DImageViewRight, val.String())
		case "prompt":
			m.Prompt = structure.Ptr(val.String())
		case "seed", "random_seed", "generator_seed":
			m.Seed = structure.Ptr(val.Int())
		default:
			opts.SetRaw(key, json.RawMessage(val.Raw))
		}
		return true
	})
	switch len(m.Images) {
	case 0:
		m.Task = ext.Model3DRequestTaskTextToModel
	case 1:
		m.Task = ext.Model3DRequestTaskImageToModel
	default:
		m.Task = ext.Model3DRequestTaskMultiviewToModel
	}
	if hook := x.Wire.Get("webhook"); hook.Exists() {
		m.Ext = &composite.RequestExt{}
		mediaformat.SetClientCallback(m.Ext, hook.String(), "webhook")
	}
	if x.Wire.Get("webhook_events_filter").Exists() {
		x.Tolerate("webhook_events_filter", structure.TolerateDropped)
	}
	if err := mediaformat.SetModel3DOptions(m, opts, namespace); err != nil {
		return err
	}
	return mediaformat.StoreModel3D(x, m)
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
}
