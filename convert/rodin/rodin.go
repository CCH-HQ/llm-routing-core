// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package rodin provides rodin primitives.
package rodin

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/rodin."
	codecID   = "rodin"
	namespace = "rodin"

	maxImages = 5
)

var formats = map[string]bool{"glb": true, "usdz": true, "fbx": true, "obj": true, "stl": true}

var rodinViewLabels = map[ext.Model3DImageView]string{
	ext.Model3DImageViewFront:  "F",
	ext.Model3DImageViewBack:   "B",
	ext.Model3DImageViewLeft:   "L",
	ext.Model3DImageViewRight:  "R",
	ext.Model3DImageViewTop:    "U",
	ext.Model3DImageViewBottom: "D",
}

func rodinSymmetry(sym string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(sym)) {
	case "symmetric", "on", "true":
		return "symmetric", true
	case "balanced", "auto":
		return "balanced", true
	case "asymmetric", "off", "false":
		return "asymmetric", true
	case "unknown":
		return "unknown", true
	}
	return "", false
}

func imageBytes(img ext.Model3DImage) ([]byte, string, error) {
	mt := "image/png"
	if img.MediaType != nil && *img.MediaType != "" {
		mt = *img.MediaType
	}
	data := img.Data
	if data == "" && img.URL != nil {
		dataMT, inline, ok := structure.ParseDataURL(*img.URL)
		if !ok {
			return nil, "", &structure.UnsupportedError{Field: "images", Reason: "Rodin takes the input images as uploaded files; image URLs cannot be converted"}
		}
		mt, data = dataMT, inline
	}
	if data == "" {
		return nil, "", &structure.UnsupportedError{Field: "images", Reason: "Rodin takes the input images as uploaded files"}
	}
	b, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil, "", fmt.Errorf("rodin: decode input image: %w", err)
	}
	return b, mt, nil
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
		return &structure.UnsupportedError{Field: "task", Reason: "Rodin generation does not run the " + string(m.Task) + " task"}
	}
	if len(m.Images) > maxImages {
		return &structure.UnsupportedError{Field: "images", Reason: "Rodin takes at most 5 input images"}
	}
	if len(m.Images) == 0 && (m.Prompt == nil || strings.TrimSpace(*m.Prompt) == "") {
		return &structure.UnsupportedError{Field: "prompt", Reason: "a Rodin text-to-3D task needs a prompt"}
	}
	form := &structure.Form{}
	hasLabeledViews := false
	for _, img := range m.Images {
		if img.View != nil && rodinViewLabels[*img.View] != "" {
			hasLabeledViews = true
			break
		}
	}
	for i, img := range m.Images {
		data, mt, err := imageBytes(img)
		if err != nil {
			return err
		}
		form.AddFile("images", structure.FormFile{Filename: fmt.Sprintf("image-%d", i), MediaType: mt, Data: data})
		if hasLabeledViews {
			lbl := "F"
			if img.View != nil && rodinViewLabels[*img.View] != "" {
				lbl = rodinViewLabels[*img.View]
			}
			form.Add("image_label", lbl)
		}
	}
	if m.Prompt != nil {
		form.Add("prompt", *m.Prompt)
	}
	if m.Seed != nil {
		if *m.Seed >= 0 && *m.Seed <= 65535 {
			form.Add("seed", fmt.Sprint(*m.Seed))
		} else {
			mediaformat.Unsupported(x, "seed", fmt.Sprintf("Rodin seed must be between 0 and 65535; %d was dropped", *m.Seed))
		}
	}
	if len(m.OutputFormats) > 0 {
		if f := strings.ToLower(m.OutputFormats[0]); formats[f] {
			form.Add("geometry_file_format", f)
		} else {
			mediaformat.Unsupported(x, "outputFormats", "Rodin does not output "+m.OutputFormats[0])
		}
		if len(m.OutputFormats) > 1 {
			mediaformat.Unsupported(x, "outputFormats", "Rodin outputs one geometry format")
		}
	}
	switch {
	case m.Texture != nil && !*m.Texture:
		form.Add("material", "None")
	case m.Pbr != nil && *m.Pbr:
		form.Add("material", "PBR")
	case m.Pbr != nil:
		form.Add("material", "Shaded")
	}
	isQuad := false
	if m.Topology != nil {
		if *m.Topology == ext.Model3DRequestTopologyQuad {
			form.Add("mesh_mode", "Quad")
			isQuad = true
		} else {
			form.Add("mesh_mode", "Raw")
		}
	}
	if m.FaceLimit != nil {
		maxFaces := int64(2000000)
		modelLower := strings.ToLower(strings.TrimSpace(x.Call.Model))
		if isQuad || strings.Contains(modelLower, "gen-1") {
			maxFaces = 200000
		}
		faces := *m.FaceLimit
		if clamped := min(max(faces, 500), maxFaces); clamped != faces {
			mediaformat.Unsupported(x, "faceLimit", fmt.Sprintf("Rodin quality_override accepts 500 to %d here; %d was clamped to %d", maxFaces, faces, clamped))
			faces = clamped
		}
		form.Add("quality_override", fmt.Sprint(faces))
	}
	if m.Symmetry != nil {
		if sym, ok := rodinSymmetry(*m.Symmetry); ok {
			form.Add("is_symmetric", sym)
		} else {
			mediaformat.Unsupported(x, "symmetry", "Rodin is_symmetric accepts symmetric, balanced, asymmetric or unknown; "+*m.Symmetry+" was dropped")
		}
	}
	for _, f := range []struct {
		feature string
		set     bool
	}{{"negativePrompt", m.NegativePrompt != nil}, {"textureQuality", m.TextureQuality != nil}} {
		if f.set {
			mediaformat.Unsupported(x, f.feature, "Rodin has no such parameter")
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
		return &structure.UnsupportedError{Field: "body", Reason: "a Rodin request is multipart/form-data"}
	}
	m := &composite.Model3DRequest{}
	opts := mediaformat.NewBuilder()
	for _, f := range form.Files("images") {
		mt := f.MediaType
		if mt == "" || mt == "application/octet-stream" {
			mt = structure.ExtensionToMediaType(f.Filename)
		}
		m.Images = append(m.Images, ext.Model3DImage{Data: base64.StdEncoding.EncodeToString(f.Data), MediaType: structure.Ptr(mt)})
	}
	switch len(m.Images) {
	case 0:
		m.Task = ext.Model3DRequestTaskTextToModel
	case 1:
		m.Task = ext.Model3DRequestTaskImageToModel
	default:
		m.Task = ext.Model3DRequestTaskMultiviewToModel
	}
	for _, fd := range form.Fields {
		if fd.File != nil {
			continue
		}
		switch fd.Name {
		case "tier":
		case "prompt":
			m.Prompt = structure.Ptr(fd.Value)
		case "seed":
			var seed int64
			if _, err := fmt.Sscan(fd.Value, &seed); err != nil {
				x.Tolerate("seed", structure.TolerateDropped)
				continue
			}
			m.Seed = &seed
		case "geometry_file_format":
			m.OutputFormats = []string{fd.Value}
		case "material":
			switch fd.Value {
			case "None":
				m.Texture = structure.Ptr(false)
			case "PBR":
				m.Pbr = structure.Ptr(true)
			case "Shaded":
				m.Pbr = structure.Ptr(false)
			default:
				if err := opts.Set("material", fd.Value); err != nil {
					return err
				}
			}
		case "is_symmetric":
			m.Symmetry = structure.Ptr(fd.Value)
		case "mesh_mode":
			topology := ext.Model3DRequestTopologyTriangle
			if fd.Value == "Quad" {
				topology = ext.Model3DRequestTopologyQuad
			}
			m.Topology = &topology
		case "quality_override":
			var faces int64
			if _, err := fmt.Sscan(fd.Value, &faces); err != nil {
				x.Tolerate("quality_override", structure.TolerateDropped)
				continue
			}
			m.FaceLimit = &faces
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
