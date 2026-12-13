// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package falmodel3d provides falmodel3d primitives.
package falmodel3d

import (
	"encoding/json"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/fal_model3d."
	codecID   = "fal_model3d"
	namespace = "fal"
)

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
	case ext.Model3DRequestTaskImageToModel, ext.Model3DRequestTaskTextToModel, ext.Model3DRequestTaskMultiviewToModel:
	default:
		return &structure.UnsupportedError{Field: "task", Reason: "fal 3D models run text-to-model or image-to-model, not " + string(m.Task)}
	}
	sh := shapeOf(x.Call.Model)
	body := map[string]any{}
	if err := encodeImages(x, m, sh, body); err != nil {
		return err
	}
	if m.Prompt != nil {
		body["prompt"] = *m.Prompt
	}
	cross := x.Call.ClientCodec != "" && x.Call.ClientCodec != codecID
	missing := func(feature string) {
		mediaformat.Unsupported(x, feature, "the fal model "+x.Call.Model+" has no such parameter; model-specific parameters go through providerOptions.fal")
	}
	if m.Seed != nil {
		if sh.seed != "" {
			body[sh.seed] = *m.Seed
		} else {
			missing("seed")
		}
	}
	if m.Texture != nil {
		switch {
		case sh.texture != "" && sh.textureNames[0] != "":
			body[sh.texture] = sh.textureNames[1]
			if !*m.Texture {
				body[sh.texture] = sh.textureNames[0]
			}
		case sh.texture != "":
			body[sh.texture] = *m.Texture
		case sh.untextured[0] != "" && !*m.Texture && sh.untextured[1] == "true":
			body[sh.untextured[0]] = true
		case sh.untextured[0] != "" && !*m.Texture:
			body[sh.untextured[0]] = sh.untextured[1]
		case sh.untextured[0] != "":

		default:
			missing("texture")
		}
	}
	if m.Pbr != nil {
		if sh.pbr != "" {
			body[sh.pbr] = *m.Pbr
		} else {
			missing("pbr")
		}
	}
	if m.FaceLimit != nil {
		if sh.faceLimit != "" {
			body[sh.faceLimit] = *m.FaceLimit
		} else {
			missing("faceLimit")
		}
	}
	if m.Topology != nil {
		switch {
		case sh.quad != "":
			body[sh.quad] = *m.Topology == ext.Model3DRequestTopologyQuad
		case sh.topology != "":
			body[sh.topology] = string(*m.Topology)
		default:
			missing("topology")
		}
	}
	for _, f := range []struct {
		feature string
		set     bool
	}{
		{"negativePrompt", m.NegativePrompt != nil}, {"symmetry", m.Symmetry != nil}, {"textureQuality", m.TextureQuality != nil},
		{"outputFormats", len(m.OutputFormats) > 0}, {"modelVersion", m.ModelVersion != nil && cross},
	} {
		if f.set {
			missing(f.feature)
		}
	}
	po.Each(nil, func(key string, raw json.RawMessage) {
		if _, ok := body[key]; !ok {
			body[key] = raw
		}
	})
	if cross {
		mediaformat.ForeignOptions(x, all, namespace)
	}
	for k, val := range body {
		if err := x.Wire.Set(k, val); err != nil {
			return err
		}
	}
	return nil
}

func encodeImages(x *structure.Exchange, m *composite.Model3DRequest, sh shape, body map[string]any) error {
	if len(m.Images) == 0 {
		if m.Task != ext.Model3DRequestTaskTextToModel {
			return &structure.UnsupportedError{Field: "images", Reason: "a fal image-to-3D model needs an input image"}
		}
		return nil
	}
	links := make([]string, len(m.Images))
	for i, img := range m.Images {
		if links[i] = mediaformat.ImageURL(img); links[i] == "" {
			return &structure.UnsupportedError{Field: "images", Reason: "fal takes the input image by URL or data URL"}
		}
	}
	switch {
	case sh.views != nil:
		main := mediaformat.MainImage(m.Images)
		dropped := 0
		for i, img := range m.Images {
			view := ext.Model3DImageViewFront
			if img.View != nil {
				view = *img.View
			}
			field, ok := sh.views[view]
			if view == ext.Model3DImageViewFront && sh.image != "" && i == main {
				field, ok = sh.image, true
			}
			if _, taken := body[field]; !ok || taken {
				dropped++
				continue
			}
			body[field] = links[i]
		}
		for _, view := range sh.required {
			if _, ok := body[sh.views[view]]; !ok {
				return &structure.UnsupportedError{Field: "images", Reason: "the fal model " + x.Call.Model + " needs the " + string(view) + " view"}
			}
		}
		if sh.image != "" {
			if _, ok := body[sh.image]; !ok {
				return &structure.UnsupportedError{Field: "images", Reason: "the fal model " + x.Call.Model + " needs a front image"}
			}
		}
		if dropped > 0 {
			mediaformat.ExtraImagesDropped(x, len(links), len(links)-dropped, "the fal model "+x.Call.Model)
		}
	case sh.images != "" && (sh.image == "" || len(links) > 1):
		body[sh.images] = links
	case sh.image != "":
		body[sh.image] = links[mediaformat.MainImage(m.Images)]
		if len(links) > 1 {
			mediaformat.ExtraImagesDropped(x, len(links), 1, "the fal model "+x.Call.Model)
		}
	default:
		return &structure.UnsupportedError{Field: "images", Reason: "the fal model " + x.Call.Model + " takes no input image"}
	}
	return nil
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	m := &composite.Model3DRequest{}
	m.Task = ext.Model3DRequestTaskTextToModel
	sh := shapeOf(x.Call.Model)
	viewOf := map[string]ext.Model3DImageView{}
	for view, field := range sh.views {
		viewOf[field] = view
	}
	opts := mediaformat.NewBuilder()
	var front *ext.Model3DImage
	x.Wire.Get("@this").ForEach(func(k, val gjson.Result) bool {
		key := k.String()
		view, isView := viewOf[key]
		switch {
		case key == "prompt":
			m.Prompt = structure.Ptr(val.String())
		case key == sh.image && val.Type == gjson.String:
			img := mediaformat.ImageOf(val.String())
			front = &img
		case key == sh.images && val.IsArray():
			for _, v := range val.Array() {
				m.Images = append(m.Images, mediaformat.ImageOf(v.String()))
			}
		case isView && val.Type == gjson.String:
			img := mediaformat.ImageOf(val.String())
			img.View = &view
			m.Images = append(m.Images, img)
		case key == sh.seed && val.Type == gjson.Number:
			m.Seed = structure.Ptr(val.Int())
		case key == sh.texture && sh.textureNames[0] == "" && val.IsBool():
			m.Texture = structure.Ptr(val.Bool())
		case key == sh.texture && val.String() == sh.textureNames[0]:
			m.Texture = structure.Ptr(false)
		case key == sh.texture && val.String() == sh.textureNames[1]:
			m.Texture = structure.Ptr(true)
		case key == sh.pbr && val.IsBool():
			m.Pbr = structure.Ptr(val.Bool())
		case key == sh.faceLimit && val.Type == gjson.Number:
			m.FaceLimit = structure.Ptr(val.Int())
		case key == sh.quad && val.IsBool():
			topology := ext.Model3DRequestTopologyTriangle
			if val.Bool() {
				topology = ext.Model3DRequestTopologyQuad
			}
			m.Topology = &topology
		case key == sh.topology && ext.Model3DRequestTopology(val.String()).Valid():
			topology := ext.Model3DRequestTopology(val.String())
			m.Topology = &topology
		default:
			opts.SetRaw(key, json.RawMessage(val.Raw))
		}
		return true
	})
	if front != nil {

		if len(m.Images) > 0 {
			view := ext.Model3DImageViewFront
			front.View = &view
		}
		m.Images = append([]ext.Model3DImage{*front}, m.Images...)
	}
	switch {
	case len(m.Images) > 1:
		m.Task = ext.Model3DRequestTaskMultiviewToModel
	case len(m.Images) == 1:
		m.Task = ext.Model3DRequestTaskImageToModel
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
