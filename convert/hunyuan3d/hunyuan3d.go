// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package hunyuan3d provides hunyuan3d primitives.
package hunyuan3d

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/hunyuan3d."
	codecID   = "hunyuan3d"
	namespace = "hunyuan3d"
)

func rapidEndpoint(endpoint string) bool { return strings.HasSuffix(endpoint, "~rapid") }

var rapidFormats = map[string]string{"obj": "OBJ", "glb": "GLB", "stl": "STL", "usdz": "USDZ", "fbx": "FBX", "mp4": "MP4"}

var multiViews = map[ext.Model3DImageView]string{
	ext.Model3DImageViewLeft:   "left",
	ext.Model3DImageViewRight:  "right",
	ext.Model3DImageViewBack:   "back",
	ext.Model3DImageViewTop:    "top",
	ext.Model3DImageViewBottom: "bottom",
}

var version31Views = map[string]bool{"top": true, "bottom": true}

var proFormats = map[string]string{"stl": "STL", "usdz": "USDZ", "fbx": "FBX"}

const minFaceCount, maxFaceCount = 3000, 1500000

const multiViewOption = "MultiViewImages"

func image(img ext.Model3DImage) (field, value string) {
	if img.URL != nil && *img.URL != "" {
		if _, b64, ok := structure.ParseDataURL(*img.URL); ok {
			return "ImageBase64", b64
		}
		return "ImageUrl", *img.URL
	}
	if img.Data != "" {
		if _, b64, ok := structure.ParseDataURL(img.Data); ok {
			return "ImageBase64", b64
		}
		return "ImageBase64", img.Data
	}
	return "", ""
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
	rapid := rapidEndpoint(x.Call.Endpoint)
	cross := x.Call.ClientCodec != "" && x.Call.ClientCodec != codecID
	body := map[string]any{}
	switch m.Task {
	case ext.Model3DRequestTaskTextToModel, ext.Model3DRequestTaskImageToModel, ext.Model3DRequestTaskMultiviewToModel:
	default:
		return &structure.UnsupportedError{Field: "task", Reason: "Hunyuan 3D generation does not run the " + string(m.Task) + " task"}
	}
	if err := encodeImages(x, m, po, rapid, body); err != nil {
		return err
	}
	if m.Prompt != nil && *m.Prompt != "" {
		maxPrompt := 1024
		if rapid {
			maxPrompt = 200
		}
		if n := utf8.RuneCountInString(*m.Prompt); n > maxPrompt {
			return &structure.UnsupportedError{Field: "prompt", Reason: fmt.Sprintf("Hunyuan 3D takes at most %d characters of Prompt here, got %d", maxPrompt, n)}
		}

		sketch, _ := po.Get("GenerateType")
		_, hasURL := body["ImageUrl"]
		_, hasData := body["ImageBase64"]
		if (hasURL || hasData) && (rapid || sketch.String() != "Sketch") {
			return &structure.UnsupportedError{Field: "prompt", Reason: "Hunyuan 3D takes either a prompt or an input image"}
		}
		body["Prompt"] = *m.Prompt
	}
	if m.Pbr != nil {
		body["EnablePBR"] = *m.Pbr
	}
	if rapid {
		encodeRapid(x, m, body)
	} else {
		encodePro(x, m, po, cross, body)
	}
	if m.NegativePrompt != nil {
		mediaformat.Unsupported(x, "negativePrompt", "Hunyuan 3D takes no negative prompt")
	}
	if m.Seed != nil {
		mediaformat.Unsupported(x, "seed", "Hunyuan 3D takes no seed")
	}
	if m.Symmetry != nil {
		mediaformat.Unsupported(x, "symmetry", "Hunyuan 3D has no symmetry setting")
	}
	if m.TextureQuality != nil {
		mediaformat.Unsupported(x, "textureQuality", "Hunyuan 3D has no texture quality setting")
	}
	po.Each(map[string]bool{multiViewOption: true}, func(key string, raw json.RawMessage) {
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

func encodeImages(x *structure.Exchange, m *composite.Model3DRequest, po mediaformat.Options, rapid bool, body map[string]any) error {
	var views []any
	dropped := 0
	version31 := m.ModelVersion != nil && *m.ModelVersion == "3.1"
	for _, img := range m.Images {
		field, value := image(img)
		if field == "" {
			return &structure.UnsupportedError{Field: "images", Reason: "Hunyuan 3D takes the input image by URL or base64 data"}
		}
		view := ext.Model3DImageViewFront
		if img.View != nil {
			view = *img.View
		}
		if name, side := multiViews[view]; side {
			if rapid {

				dropped++
				continue
			}
			if version31Views[name] && !version31 {
				mediaformat.Unsupported(x, "images", "Hunyuan 3D takes the "+name+" view on model 3.1 only; the image was left out")
				continue
			}
			views = append(views, map[string]string{"ViewType": name, "View" + field: value})
			continue
		}
		_, hasURL := body["ImageUrl"]
		_, hasData := body["ImageBase64"]
		if hasURL || hasData {

			dropped++
			continue
		}
		body[field] = value
	}
	if extra, ok := po.Get(multiViewOption); ok && !rapid {

		for _, v := range extra.Array() {
			views = append(views, json.RawMessage(v.Raw))
		}
	}
	if len(views) > 0 {
		if body["ImageUrl"] == nil && body["ImageBase64"] == nil {
			return &structure.UnsupportedError{Field: "images", Reason: "Hunyuan 3D multi-view generation requires a front primary image"}
		}
		body["MultiViewImages"] = views
	}
	if dropped > 0 {
		mediaformat.ExtraImagesDropped(x, len(m.Images), len(m.Images)-dropped, "this Hunyuan 3D edition")
	}
	return nil
}

func encodePro(x *structure.Exchange, m *composite.Model3DRequest, po mediaformat.Options, cross bool, body map[string]any) {
	if m.ModelVersion != nil && *m.ModelVersion != "" {
		body["Model"] = *m.ModelVersion
	}
	if m.Texture != nil && !*m.Texture {
		body["GenerateType"] = "Geometry"
	}
	faceCount := m.FaceLimit != nil
	switch {
	case m.Topology == nil:
	case !cross:
		body["PolygonType"] = "triangle"
		if *m.Topology == ext.Model3DRequestTopologyQuad {
			body["PolygonType"] = "quadrilateral"
		}
	case *m.Topology != ext.Model3DRequestTopologyQuad:
	case m.ModelVersion != nil && *m.ModelVersion == "3.1":
		mediaformat.Unsupported(x, "topology", "Hunyuan 3D model 3.1 has no LowPoly mode; quad topology was left out")
	case body["GenerateType"] != nil:
		mediaformat.Unsupported(x, "topology", "Hunyuan 3D applies PolygonType in LowPoly mode only, which cannot be combined with an untextured model; quad topology was left out")
	default:
		if _, set := po.Get("GenerateType"); set {
			mediaformat.Unsupported(x, "topology", "Hunyuan 3D applies PolygonType in LowPoly mode only; quad topology was left out")
			break
		}
		body["GenerateType"], body["PolygonType"] = "LowPoly", "quadrilateral"
		if faceCount {
			mediaformat.Unsupported(x, "faceLimit", "Hunyuan 3D ignores FaceCount in LowPoly mode; the face limit was left out")
			faceCount = false
		}
	}
	if faceCount {
		count := *m.FaceLimit
		if clamped := min(max(count, minFaceCount), maxFaceCount); cross && clamped != count {
			mediaformat.Unsupported(x, "faceLimit", fmt.Sprintf("Hunyuan 3D takes a FaceCount from %d to %d; %d was changed to %d", minFaceCount, maxFaceCount, count, clamped))
			count = clamped
		}
		body["FaceCount"] = count
	}
	for i, name := range m.OutputFormats {
		format, ok := proFormats[strings.ToLower(name)]
		switch {
		case ok && body["ResultFormat"] == nil:
			body["ResultFormat"] = format
		case ok:
			mediaformat.Unsupported(x, "outputFormats", "the Hunyuan 3D professional edition outputs one extra format; "+m.OutputFormats[i]+" was left out")
		case !strings.EqualFold(name, "glb") && !strings.EqualFold(name, "obj"):
			mediaformat.Unsupported(x, "outputFormats", "the Hunyuan 3D professional edition does not output "+name)
		}
	}
}

func encodeRapid(x *structure.Exchange, m *composite.Model3DRequest, body map[string]any) {
	if len(m.OutputFormats) > 0 {
		if format, ok := rapidFormats[strings.ToLower(m.OutputFormats[0])]; ok {
			body["ResultFormat"] = format
		} else {
			mediaformat.Unsupported(x, "outputFormats", "the Hunyuan 3D rapid edition does not output "+m.OutputFormats[0])
		}
		if len(m.OutputFormats) > 1 {
			mediaformat.Unsupported(x, "outputFormats", "the Hunyuan 3D rapid edition outputs one format")
		}
	}
	if m.Texture != nil && !*m.Texture {
		body["EnableGeometry"] = true
	}
	for _, f := range []struct {
		feature string
		set     bool
	}{{"faceLimit", m.FaceLimit != nil}, {"topology", m.Topology != nil}, {"modelVersion", m.ModelVersion != nil}} {
		if f.set {
			mediaformat.Unsupported(x, f.feature, "the Hunyuan 3D rapid edition has no such parameter")
		}
	}
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	m := &composite.Model3DRequest{}
	m.Task = ext.Model3DRequestTaskTextToModel
	opts := mediaformat.NewBuilder()
	var decodeErr error
	x.Wire.Get("@this").ForEach(func(k, val gjson.Result) bool {
		switch key := k.String(); key {
		case "Prompt":
			m.Prompt = structure.Ptr(val.String())
		case "ImageUrl":
			m.Images = append(m.Images, ext.Model3DImage{URL: structure.Ptr(val.String())})
			m.Task = ext.Model3DRequestTaskImageToModel
		case "ImageBase64":
			m.Images = append(m.Images, ext.Model3DImage{Data: val.String()})
			m.Task = ext.Model3DRequestTaskImageToModel
		case "MultiViewImages":
			var extra []json.RawMessage
			for _, v := range val.Array() {
				view := ext.Model3DImageView(strings.ToLower(v.Get("ViewType").String()))
				if _, known := multiViews[view]; !known {

					extra = append(extra, json.RawMessage(v.Raw))
					continue
				}
				img := ext.Model3DImage{View: &view}
				if u := v.Get("ViewImageUrl"); u.Exists() {
					img.URL = structure.Ptr(u.String())
				} else {
					img.Data = v.Get("ViewImageBase64").String()
				}
				m.Images = append(m.Images, img)
			}
			if len(extra) > 0 {
				raw, err := json.Marshal(extra)
				if err != nil {
					decodeErr = err
					return false
				}
				opts.SetRaw(multiViewOption, raw)
			}
			m.Task = ext.Model3DRequestTaskMultiviewToModel
		case "Model":
			m.ModelVersion = structure.Ptr(val.String())
		case "EnablePBR":
			m.Pbr = structure.Ptr(val.Bool())
		case "FaceCount":
			m.FaceLimit = structure.Ptr(val.Int())
		case "GenerateType":
			if val.String() == "Geometry" {
				m.Texture = structure.Ptr(false)
			} else {
				opts.SetRaw(key, json.RawMessage(val.Raw))
			}
		case "EnableGeometry":
			if val.Bool() {
				m.Texture = structure.Ptr(false)
			} else {
				opts.SetRaw(key, json.RawMessage(val.Raw))
			}
		case "PolygonType":
			topology := ext.Model3DRequestTopologyTriangle
			if val.String() == "quadrilateral" {
				topology = ext.Model3DRequestTopologyQuad
			}
			m.Topology = &topology
		case "ResultFormat":
			m.OutputFormats = []string{strings.ToLower(val.String())}
		default:
			opts.SetRaw(key, json.RawMessage(val.Raw))
		}
		return true
	})
	if decodeErr != nil {
		return decodeErr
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
