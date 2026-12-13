// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package tripomodel3d provides tripomodel3d primitives.
package tripomodel3d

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
	pkgPath   = "pkg/convert/tripo_model3d."
	codecID   = "tripo_model3d"
	namespace = "tripo"
)

var multiviewOrder = []ext.Model3DImageView{ext.Model3DImageViewFront, ext.Model3DImageViewLeft, ext.Model3DImageViewBack, ext.Model3DImageViewRight}

func fileType(img ext.Model3DImage) string {
	mt := ""
	if img.MediaType != nil {
		mt = *img.MediaType
	}
	switch mt {
	case "image/png":
		return "png"
	case "image/webp":
		return "webp"
	}
	return "jpg"
}

func fileObject(img ext.Model3DImage) (map[string]string, error) {
	out := map[string]string{"type": fileType(img)}
	switch {
	case img.URL != nil && *img.URL != "":
		if _, _, isData := structure.ParseDataURL(*img.URL); isData {
			return nil, mediaformat.InlineUnsupported("images", "Tripo takes input images by URL or file token; data URLs cannot be sent")
		}
		out["url"] = *img.URL
	case img.FileID != nil && *img.FileID != "":
		out["file_token"] = *img.FileID
	default:
		return nil, mediaformat.InlineUnsupported("images", "Tripo takes input images by URL or file token; inline image data cannot be sent")
	}
	return out, nil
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
	cross := x.Call.ClientCodec != "" && x.Call.ClientCodec != codecID
	body := map[string]any{}
	takesPrompt := m.Task == ext.Model3DRequestTaskTextToModel
	switch m.Task {
	case ext.Model3DRequestTaskTextToModel:
		if m.Prompt == nil || strings.TrimSpace(*m.Prompt) == "" {
			return &structure.UnsupportedError{Field: "prompt", Reason: "a Tripo text-to-model task needs a prompt"}
		}
		body["type"] = "text_to_model"
		if len(m.Images) > 0 {
			mediaformat.Unsupported(x, "images", "a Tripo text-to-model task takes no image; the images were dropped")
		}
	case ext.Model3DRequestTaskImageToModel:
		if len(m.Images) == 0 {
			return &structure.UnsupportedError{Field: "images", Reason: "a Tripo image-to-model task needs an image"}
		}
		file, err := fileObject(m.Images[0])
		if err != nil {
			return err
		}
		body["type"], body["file"] = "image_to_model", file
		if len(m.Images) > 1 {
			mediaformat.Unsupported(x, "images", "a Tripo image-to-model task takes one image; the others were dropped")
		}
	case ext.Model3DRequestTaskMultiviewToModel:
		files := make([]map[string]string, len(multiviewOrder))
		for i := range files {
			files[i] = map[string]string{}
		}
		for i, img := range m.Images {
			slot := i
			if img.View != nil {
				slot = -1
				for j, view := range multiviewOrder {
					if view == *img.View {
						slot = j
					}
				}
			}
			if slot < 0 || slot >= len(files) {
				mediaformat.Unsupported(x, "images.view", "Tripo multiview takes the front, left, back and right views; a view was dropped")
				continue
			}
			file, err := fileObject(img)
			if err != nil {
				return err
			}
			files[slot] = file
		}
		if len(files[0]) == 0 {
			return &structure.UnsupportedError{Field: "images", Reason: "a Tripo multiview task needs the front view"}
		}
		nonEmpty := 0
		for _, slot := range files {
			if len(slot) > 0 {
				nonEmpty++
			}
		}
		if nonEmpty < 2 {
			return &structure.UnsupportedError{Field: "images", Reason: "a Tripo multiview task needs at least two views including front"}
		}
		body["type"], body["files"] = "multiview_to_model", files
	default:

		if _, native := po.Get("type"); !native || cross {
			return &structure.UnsupportedError{Field: "task", Reason: "the Tripo endpoint does not run the " + string(m.Task) + " task"}
		}
		takesPrompt = true
	}
	p1Model := strings.HasPrefix(strings.ToUpper(strings.TrimSpace(x.Call.Model)), "P1")
	if m.Prompt != nil && takesPrompt {
		if n := utf8.RuneCountInString(*m.Prompt); n > 1024 {
			return &structure.UnsupportedError{Field: "prompt", Reason: fmt.Sprintf("Tripo prompt accepts at most 1024 characters, got %d", n)}
		}
		body["prompt"] = *m.Prompt
	} else if m.Prompt != nil {
		mediaformat.Unsupported(x, "prompt", "a Tripo image task takes no prompt; the prompt was dropped")
	}
	if m.NegativePrompt != nil {
		if takesPrompt {
			if n := utf8.RuneCountInString(*m.NegativePrompt); n > 255 {
				return &structure.UnsupportedError{Field: "negativePrompt", Reason: fmt.Sprintf("Tripo negative_prompt accepts at most 255 characters, got %d", n)}
			}
			body["negative_prompt"] = *m.NegativePrompt
		} else {
			mediaformat.Unsupported(x, "negativePrompt", "a Tripo image task takes no negative prompt")
		}
	}
	if m.FaceLimit != nil {
		body["face_limit"] = *m.FaceLimit
	}
	if m.Texture != nil {
		body["texture"] = *m.Texture
	}
	if m.Pbr != nil {
		if p1Model {
			mediaformat.Unsupported(x, "pbr", "Tripo P1 models do not support pbr")
		} else {
			body["pbr"] = *m.Pbr
		}
	}
	if m.TextureQuality != nil {
		tq := strings.ToLower(strings.TrimSpace(*m.TextureQuality))
		if slices.Contains([]string{"fast", "standard", "detailed", "extreme"}, tq) {
			body["texture_quality"] = tq
		} else {
			mediaformat.Unsupported(x, "textureQuality", "Tripo texture_quality accepts fast, standard, detailed or extreme; "+*m.TextureQuality+" was dropped")
		}
	}
	if m.Topology != nil {
		if p1Model {
			mediaformat.Unsupported(x, "topology", "Tripo P1 models do not support quad")
		} else {
			body["quad"] = *m.Topology == ext.Model3DRequestTopologyQuad
		}
	}
	if m.Seed != nil {
		body["model_seed"] = *m.Seed
	}
	if m.Symmetry != nil {
		mediaformat.Unsupported(x, "symmetry", "Tripo has no symmetry parameter")
	}
	if len(m.OutputFormats) > 1 || len(m.OutputFormats) == 1 && !strings.EqualFold(m.OutputFormats[0], "glb") {
		mediaformat.Unsupported(x, "outputFormats", "a Tripo generation task outputs GLB; other formats need a conversion task")
	}
	if m.ModelVersion != nil && cross {
		mediaformat.Unsupported(x, "modelVersion", "the Tripo model version follows the routed model")
	}
	p1Forbidden := map[string]bool{"quad": true, "smart_low_poly": true, "generate_parts": true, "geometry_quality": true}
	po.Each(nil, func(key string, raw json.RawMessage) {
		if p1Model && p1Forbidden[key] {
			mediaformat.Unsupported(x, "providerOptions.tripo."+key, "Tripo P1 models reject "+key)
			return
		}
		body[key] = raw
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

func imageOf(f gjson.Result) (ext.Model3DImage, bool) {
	var img ext.Model3DImage
	switch {
	case f.Get("url").Exists():
		img = mediaformat.ImageOf(f.Get("url").String())
	case f.Get("file_token").Exists():
		img = ext.Model3DImage{FileID: structure.Ptr(f.Get("file_token").String())}
	default:
		return img, false
	}
	switch strings.ToLower(f.Get("type").String()) {
	case "png":
		img.MediaType = structure.Ptr("image/png")
	case "webp":
		img.MediaType = structure.Ptr("image/webp")
	case "jpg", "jpeg":
		img.MediaType = structure.Ptr("image/jpeg")
	}
	return img, true
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	w := x.Wire
	m := &composite.Model3DRequest{}
	opts := mediaformat.NewBuilder()
	switch t := w.Get("type").String(); t {
	case "text_to_model":
		m.Task = ext.Model3DRequestTaskTextToModel
	case "image_to_model":
		m.Task = ext.Model3DRequestTaskImageToModel
		if img, ok := imageOf(w.Get("file")); ok {
			m.Images = append(m.Images, img)
		}
	case "multiview_to_model":
		m.Task = ext.Model3DRequestTaskMultiviewToModel
		for i, f := range w.Get("files").Array() {
			img, ok := imageOf(f)
			if !ok || i >= len(multiviewOrder) {
				continue
			}
			view := multiviewOrder[i]
			img.View = &view
			m.Images = append(m.Images, img)
		}
	default:
		m.Task = derivedTask(t)
		opts.SetRaw("type", json.RawMessage(w.Get("type").Raw))
	}
	w.Get("@this").ForEach(func(k, val gjson.Result) bool {
		switch key := k.String(); key {
		case "type", "file", "files", "model_version":
		case "prompt":
			m.Prompt = structure.Ptr(val.String())
		case "negative_prompt":
			m.NegativePrompt = structure.Ptr(val.String())
		case "face_limit":
			m.FaceLimit = structure.Ptr(val.Int())
		case "texture":
			m.Texture = structure.Ptr(val.Bool())
		case "pbr":
			m.Pbr = structure.Ptr(val.Bool())
		case "texture_quality":
			m.TextureQuality = structure.Ptr(val.String())
		case "quad":
			topology := ext.Model3DRequestTopologyTriangle
			if val.Bool() {
				topology = ext.Model3DRequestTopologyQuad
			}
			m.Topology = &topology
		case "model_seed":
			m.Seed = structure.Ptr(val.Int())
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

func derivedTask(t string) ext.Model3DRequestTask {
	switch {
	case strings.HasPrefix(t, "texture"):
		return ext.Model3DRequestTaskTexture
	case strings.HasPrefix(t, "refine"):
		return ext.Model3DRequestTaskRefine
	case strings.Contains(t, "rig"):
		return ext.Model3DRequestTaskRig
	case strings.HasPrefix(t, "animate"):
		return ext.Model3DRequestTaskAnimate
	case strings.Contains(t, "mesh"):
		return ext.Model3DRequestTaskRemesh
	}
	return ext.Model3DRequestTaskConvert
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
}
