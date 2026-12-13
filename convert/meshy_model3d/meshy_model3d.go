// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package meshymodel3d provides meshymodel3d primitives.
package meshymodel3d

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/meshy_model3d."
	codecID   = "meshy_model3d"
	namespace = "meshy"
)

func imageEndpoint(endpoint string) bool { return strings.HasSuffix(endpoint, "~image") }

var meshyFormats = map[string]bool{"glb": true, "obj": true, "fbx": true, "stl": true, "usdz": true, "3mf": true}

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
	cross := x.Call.ClientCodec != "" && x.Call.ClientCodec != codecID
	body := map[string]any{}
	isImage := imageEndpoint(x.Call.Endpoint)
	modelLower := strings.ToLower(strings.TrimSpace(x.Call.Model))
	isT2 := strings.HasPrefix(modelLower, "meshy-t2")
	if isImage {
		if err := encodeImage(x, m, po, body); err != nil {
			return err
		}
	} else if err := encodeText(x, m, body); err != nil {
		return err
	}
	if m.Topology != nil {
		if isT2 && *m.Topology == ext.Model3DRequestTopologyQuad {
			mediaformat.Unsupported(x, "topology", "Meshy t2 models do not support quad topology; topology was dropped")
		} else {
			body["topology"] = string(*m.Topology)
		}
	}
	if m.FaceLimit != nil {
		maxFaces := int64(300000)
		switch {
		case strings.HasPrefix(modelLower, "meshy-t2.5"):
			maxFaces = 30000
		case isT2:
			maxFaces = 15000
		case modelLower == "meshy-t3-preview":
			maxFaces = 15000
			if m.Topology != nil && *m.Topology == ext.Model3DRequestTopologyTriangle {
				maxFaces = 30000
			}
		}
		if *m.FaceLimit < 100 || *m.FaceLimit > maxFaces {
			return &structure.UnsupportedError{Field: "faceLimit", Reason: fmt.Sprintf("Meshy target_polycount must be between 100 and %d, got %d", maxFaces, *m.FaceLimit)}
		}
		body["target_polycount"] = *m.FaceLimit
	}
	if strings.Contains(modelLower, "standard") && (body["topology"] != nil || body["target_polycount"] != nil) {
		body["should_remesh"] = true
	}
	if m.Symmetry != nil {
		body["symmetry_mode"] = *m.Symmetry
	}
	if m.Pbr != nil {
		body["enable_pbr"] = *m.Pbr
	}
	if m.Seed != nil {
		mediaformat.Unsupported(x, "seed", "Meshy does not accept a generation seed")
	}
	if len(m.OutputFormats) > 0 {
		var formats []string
		for _, f := range m.OutputFormats {
			if meshyFormats[strings.ToLower(f)] {
				formats = append(formats, strings.ToLower(f))
			} else {
				mediaformat.Unsupported(x, "outputFormats", "Meshy does not output "+f)
			}
		}
		if len(formats) > 0 {
			body["target_formats"] = formats
		}
	}
	if m.TextureQuality != nil {
		tq := strings.ToLower(strings.TrimSpace(*m.TextureQuality))
		supportsTexRes := isImage || m.Task == ext.Model3DRequestTaskRefine || m.Task == ext.Model3DRequestTaskTexture
		if supportsTexRes && slices.Contains([]string{"2k", "4k", "8k"}, tq) {
			body["texture_resolution"] = tq
		} else {
			mediaformat.Unsupported(x, "textureQuality", "Meshy texture_resolution accepts 2k, 4k or 8k on refine/image tasks; the texture quality was dropped")
		}
	}
	if m.ModelVersion != nil && cross {
		mediaformat.Unsupported(x, "modelVersion", "the Meshy model follows the routed model")
	}
	po.Each(nil, func(key string, raw json.RawMessage) {
		if !isImage && (key == "count" || key == "model_id" || key == "seed") {
			mediaformat.Unsupported(x, key, "the Meshy text-to-3d endpoint no longer accepts this parameter")
			return
		}
		body[key] = raw
	})
	if pipeline, ok := po.Get("model_type"); ok && pipeline.Str == "lowpoly" {
		return &structure.UnsupportedError{Field: "model_type", Reason: "Meshy removed the lowpoly pipeline; add_low_poly requests an additional model"}
	}
	if modelLower == "meshy-t3-preview" && (isImage || m.Task == ext.Model3DRequestTaskTextToModel) {
		body["model_type"] = "smart-topology"
	}
	if _, hasTexImg := body["texture_image_url"]; hasTexImg && body["texture_prompt"] != nil {
		delete(body, "texture_prompt")
		mediaformat.Unsupported(x, "prompt", "Meshy cannot combine texture_prompt with texture_image_url; texture_prompt was omitted")
	}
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

func encodeText(x *structure.Exchange, m *composite.Model3DRequest, body map[string]any) error {
	if len(m.Images) > 0 {
		return &structure.UnsupportedError{Field: "images", Reason: "the Meshy text-to-3d endpoint takes no image; the request needs the image-to-3d endpoint"}
	}
	switch m.Task {
	case ext.Model3DRequestTaskTextToModel:
		if m.Prompt == nil || strings.TrimSpace(*m.Prompt) == "" {
			return &structure.UnsupportedError{Field: "prompt", Reason: "a Meshy preview task needs a prompt"}
		}
		if n := utf8.RuneCountInString(*m.Prompt); n > 800 {
			return &structure.UnsupportedError{Field: "prompt", Reason: fmt.Sprintf("Meshy preview prompt accepts at most 800 characters, got %d", n)}
		}
		body["mode"] = "preview"
		body["prompt"] = *m.Prompt
		if m.Texture != nil && *m.Texture {
			mediaformat.Unsupported(x, "texture", "a Meshy preview task generates geometry only; texturing is a separate refine task")
		}
	case ext.Model3DRequestTaskRefine, ext.Model3DRequestTaskTexture:
		if m.Ext == nil || m.Ext.TaskRef == nil || m.Ext.TaskRef.TaskID == "" {
			return &structure.UnsupportedError{Field: "task", Reason: "a Meshy refine task needs the preview task it textures"}
		}
		body["mode"] = "refine"
		body["preview_task_id"] = m.Ext.TaskRef.TaskID
		if m.Prompt != nil {
			body["texture_prompt"] = *m.Prompt
		}
	default:
		return &structure.UnsupportedError{Field: "task", Reason: "the Meshy text-to-3d endpoint does not run the " + string(m.Task) + " task"}
	}
	if m.NegativePrompt != nil {
		body["negative_prompt"] = *m.NegativePrompt
	}
	return nil
}

func encodeImage(x *structure.Exchange, m *composite.Model3DRequest, po mediaformat.Options, body map[string]any) error {
	switch m.Task {
	case ext.Model3DRequestTaskImageToModel, ext.Model3DRequestTaskMultiviewToModel:
	default:
		return &structure.UnsupportedError{Field: "task", Reason: "the Meshy image-to-3d endpoint does not run the " + string(m.Task) + " task"}
	}
	_, hasInputTask := po.Get("input_task_id")
	if len(m.Images) == 0 && !hasInputTask {
		return &structure.UnsupportedError{Field: "images", Reason: "the Meshy image-to-3d endpoint needs an image"}
	}
	if len(m.Images) > 0 && hasInputTask {
		return &structure.UnsupportedError{Field: "images", Reason: "Meshy image-to-3d accepts either image_url or input_task_id, not both"}
	}
	if len(m.Images) > 0 {

		if len(m.Images) > 1 {
			mediaformat.ExtraImagesDropped(x, len(m.Images), 1, "the Meshy image-to-3d endpoint")
		}
		link := mediaformat.ImageURL(m.Images[mediaformat.MainImage(m.Images)])
		if link == "" {
			return &structure.UnsupportedError{Field: "images", Reason: "Meshy takes the input image by URL or data URL"}
		}
		body["image_url"] = link
	}
	if m.Texture != nil {
		body["should_texture"] = *m.Texture
	}
	if m.Prompt != nil {
		body["texture_prompt"] = *m.Prompt
	}
	if m.NegativePrompt != nil {
		mediaformat.Unsupported(x, "negativePrompt", "the Meshy image-to-3d endpoint takes no negative prompt")
	}
	return nil
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	w := x.Wire
	m := &composite.Model3DRequest{}
	opts := mediaformat.NewBuilder()
	image := imageEndpoint(x.Call.Endpoint)
	refine := !image && w.Get("mode").String() == "refine"
	switch {
	case image:
		m.Task = ext.Model3DRequestTaskImageToModel
	case refine:
		m.Task = ext.Model3DRequestTaskRefine
	default:
		m.Task = ext.Model3DRequestTaskTextToModel
	}
	w.Get("@this").ForEach(func(k, val gjson.Result) bool {
		switch key := k.String(); key {
		case "mode", "ai_model":
		case "prompt":
			m.Prompt = structure.Ptr(val.String())
		case "texture_prompt":
			if refine || image {
				m.Prompt = structure.Ptr(val.String())
			} else {
				opts.SetRaw(key, json.RawMessage(val.Raw))
			}
		case "negative_prompt":
			m.NegativePrompt = structure.Ptr(val.String())
		case "preview_task_id":
			if m.Ext == nil {
				m.Ext = &composite.RequestExt{}
			}
			m.Ext.TaskRef = &ext.TaskRef{TaskID: val.String()}
		case "image_url":
			m.Images = append(m.Images, mediaformat.ImageOf(val.String()))
		case "should_texture":
			if image {
				m.Texture = structure.Ptr(val.Bool())
			} else {
				opts.SetRaw(key, json.RawMessage(val.Raw))
			}
		case "topology":
			topology := ext.Model3DRequestTopology(val.String())
			m.Topology = &topology
		case "target_polycount":
			m.FaceLimit = structure.Ptr(val.Int())
		case "symmetry_mode":
			m.Symmetry = structure.Ptr(val.String())
		case "enable_pbr":
			m.Pbr = structure.Ptr(val.Bool())
		case "seed":
			m.Seed = structure.Ptr(val.Int())
		case "texture_resolution":
			m.TextureQuality = structure.Ptr(val.String())
		case "target_formats":
			for _, f := range val.Array() {
				m.OutputFormats = append(m.OutputFormats, f.String())
			}
		default:
			opts.SetRaw(key, json.RawMessage(val.Raw))
		}
		return true
	})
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
