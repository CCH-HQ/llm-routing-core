// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package stabilitymodel3d provides stabilitymodel3d primitives.
package stabilitymodel3d

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/imaging"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/stability_model3d."
	codecID   = "stability_model3d"
	namespace = "stability"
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
	if m.Task != ext.Model3DRequestTaskImageToModel && m.Task != ext.Model3DRequestTaskMultiviewToModel || len(m.Images) == 0 {
		return &structure.UnsupportedError{Field: "images", Reason: "Stable Fast 3D turns one image into a model"}
	}

	img := m.Images[mediaformat.MainImage(m.Images)]
	if len(m.Images) > 1 {
		mediaformat.ExtraImagesDropped(x, len(m.Images), 1, "Stable Fast 3D")
	}
	mt := "image/png"
	if img.MediaType != nil && *img.MediaType != "" {
		mt = *img.MediaType
	}
	data := img.Data
	if data == "" && img.URL != nil {
		dataMT, inline, ok := structure.ParseDataURL(*img.URL)
		if !ok {
			return &structure.UnsupportedError{Field: "images", Reason: "Stable Fast 3D takes the image as an uploaded file; image URLs cannot be converted"}
		}
		mt, data = dataMT, inline
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(raw) == 0 {
		return &structure.UnsupportedError{Field: "images", Reason: "Stable Fast 3D needs the image bytes"}
	}
	if len(raw) > 10<<20 {
		return &structure.UnsupportedError{Field: "images", Reason: "Stable Fast 3D image exceeds 10 MiB"}
	}
	if w, h, ok := imaging.DecodeBytesDimensions(raw); ok {
		pixels := w * h
		if w < 64 || h < 64 || pixels < 4096 || pixels > 4194304 {
			return &structure.UnsupportedError{Field: "images", Reason: fmt.Sprintf("Stable Fast 3D image dimensions %dx%d must have each side >= 64 and total pixels in 4096..4194304", w, h)}
		}
	}
	cross := x.Call.ClientCodec != "" && x.Call.ClientCodec != codecID
	form := &structure.Form{}
	form.AddFile("image", structure.FormFile{Filename: "image", MediaType: mt, Data: raw})
	if m.TextureQuality != nil {
		tq := strings.TrimSpace(*m.TextureQuality)
		if slices.Contains([]string{"512", "1024", "2048"}, tq) {
			form.Add("texture_resolution", tq)
		} else {
			mediaformat.Unsupported(x, "textureQuality", "Stable Fast 3D texture_resolution accepts 512, 1024 or 2048; "+*m.TextureQuality+" was dropped")
		}
	}
	if m.Topology != nil {
		form.Add("remesh", string(*m.Topology))
	}
	if m.FaceLimit != nil {
		if cross {
			mediaformat.Unsupported(x, "faceLimit", "Stable Fast 3D takes vertex_count (-1..20000), not polygon faceLimit")
		} else if *m.FaceLimit >= -1 && *m.FaceLimit <= 20000 {
			form.Add("vertex_count", fmt.Sprint(*m.FaceLimit))
		} else {
			mediaformat.Unsupported(x, "faceLimit", fmt.Sprintf("Stable Fast 3D vertex_count must be between -1 and 20000; %d was dropped", *m.FaceLimit))
		}
	}
	for _, f := range []struct {
		feature string
		set     bool
	}{
		{"prompt", m.Prompt != nil}, {"negativePrompt", m.NegativePrompt != nil}, {"seed", m.Seed != nil},
		{"pbr", m.Pbr != nil}, {"texture", m.Texture != nil}, {"symmetry", m.Symmetry != nil},
		{"outputFormats", len(m.OutputFormats) > 1 || len(m.OutputFormats) == 1 && m.OutputFormats[0] != "glb"},
	} {
		if f.set {
			mediaformat.Unsupported(x, f.feature, "Stable Fast 3D has no such parameter")
		}
	}
	po.Each(nil, func(key string, raw json.RawMessage) {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			form.Add(key, s)
			return
		}
		form.Add(key, string(raw))
	})
	if x.Call.ClientCodec != "" && x.Call.ClientCodec != codecID {
		mediaformat.ForeignOptions(x, all, namespace)
	}
	x.Wire.Form = form
	return nil
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	form := x.Wire.Form
	if form == nil {
		return &structure.UnsupportedError{Field: "body", Reason: "a Stable Fast 3D request is multipart/form-data"}
	}
	m := &composite.Model3DRequest{}
	m.Task = ext.Model3DRequestTaskImageToModel
	m.OutputFormats = []string{"glb"}
	opts := mediaformat.NewBuilder()
	for _, f := range form.Files("image") {
		mt := f.MediaType
		if mt == "" || mt == "application/octet-stream" {
			mt = structure.ExtensionToMediaType(f.Filename)
		}
		m.Images = append(m.Images, ext.Model3DImage{Data: base64.StdEncoding.EncodeToString(f.Data), MediaType: structure.Ptr(mt)})
	}
	for _, fd := range form.Fields {
		if fd.File != nil {
			continue
		}
		switch fd.Name {
		case "texture_resolution":
			m.TextureQuality = structure.Ptr(fd.Value)
		case "remesh":
			if fd.Value == "none" {
				continue
			}
			topology := ext.Model3DRequestTopology(fd.Value)
			if fd.Value == "quad" {
				topology = ext.Model3DRequestTopologyQuad
			}
			m.Topology = &topology
		case "vertex_count":
			var n int64
			if _, err := fmt.Sscan(fd.Value, &n); err != nil {
				x.Tolerate("vertex_count", structure.TolerateDropped)
				continue
			}
			m.FaceLimit = &n
		default:
			if err := opts.Set(fd.Name, fd.Value); err != nil {
				return err
			}
		}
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
