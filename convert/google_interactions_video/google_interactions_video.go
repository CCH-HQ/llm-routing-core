// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package googleinteractionsvideo provides googleinteractionsvideo primitives.
package googleinteractionsvideo

import (
	"encoding/json"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/google_interactions_video."
	codecID   = "google_interactions_video"
	namespace = "google"
)

const (
	taskImageToVideo     = "image_to_video"
	taskReferenceToVideo = "reference_to_video"
)

var tiers = []string{"360p", "720p", "1080p", "4k"}

var handledOptions = map[string]bool{"videoConfig": true}

func mediaBlock(f v4.VideoModelFile) map[string]any {
	kind := mediaformat.MediaKind(f)
	block := map[string]any{"type": kind}
	mt := mediaformat.Str(f.MediaType)
	if f.Type == v4.VideoModelFileTypeURL {
		link := mediaformat.Str(f.URL)
		if dataMT, data, ok := structure.ParseDataURL(link); ok {
			block["data"] = data
			if dataMT != "" {
				mt = dataMT
			}
		} else {
			block["uri"] = link
		}
	} else {
		block["data"] = f.Data
	}
	if mt != "" {
		block["mime_type"] = mt
	}
	return block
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
	var blocks []any
	first, last := mediaformat.StartImage(v), mediaformat.LastFrame(v)
	for _, f := range []*v4.VideoModelFile{first, last} {
		if f != nil {
			blocks = append(blocks, mediaBlock(*f))
		}
	}
	references := 0
	for _, ref := range v.InputReferences {
		if mediaformat.MediaKind(ref) == "audio" {
			mediaformat.Unsupported(x, "inputReferences", "Gemini Omni does not take audio references; the audio reference was dropped")
			continue
		}
		blocks = append(blocks, mediaBlock(ref))
		references++
	}
	prompt := mediaformat.Str(v.Prompt)
	if prompt == "" && len(blocks) == 0 {
		return &structure.UnsupportedError{Field: "prompt", Reason: "Gemini Omni needs a prompt or input media to generate a video"}
	}
	body := map[string]any{"background": true}
	if len(blocks) == 0 {
		body["input"] = prompt
	} else {
		if prompt != "" {
			blocks = append(blocks, map[string]any{"type": "text", "text": prompt})
		}
		body["input"] = blocks
	}
	format := map[string]any{"type": "video"}
	encodeAspect(x, v, format, cross)
	encodeResolution(x, v, format, cross)
	if v.Duration != nil {
		format["duration"] = string(*v.Duration) + "s"
	} else if s, whole, present := mediaformat.WholeSeconds(v); present && whole {
		format["duration"] = mediashape.Seconds(s).String() + "s"
	}
	body["response_format"] = format
	task := ""
	if t, ok := po.Get("videoConfig"); ok {
		task = t.Get("task").String()
	}
	if task == "" && cross {
		switch {
		case first != nil && references == 0:
			task = taskImageToVideo
		case first == nil && references > 0:
			task = taskReferenceToVideo
		}
	}
	if task != "" {
		body["generation_config"] = map[string]any{"video_config": map[string]any{"task": task}}
	}
	if prev := previousInteraction(v); prev != "" {

		body["previous_interaction_id"] = prev
	}
	if gen, ok := mediaformat.Bool(v.GenerateAudio); ok && !gen {
		mediaformat.Unsupported(x, "generateAudio", "Gemini Omni always generates the video with sound")
	}
	mediaformat.UnsupportedCommon(x, v, "seed", "fps", "n")
	mediaformat.UnsupportedOptions(x, v)
	if cross {
		mediaformat.ForeignOptions(x, v.ProviderOptions, namespace)
		po.Each(handledOptions, func(key string, _ json.RawMessage) {
			mediaformat.Unsupported(x, "providerOptions."+namespace+"."+key, "Gemini Omni does not read this option of another Google video format")
		})
	} else {
		po.Each(handledOptions, func(key string, raw json.RawMessage) {
			body[key] = raw
		})
	}
	for k, val := range body {
		if err := x.Wire.Set(k, val); err != nil {
			return err
		}
	}
	return nil
}

func encodeAspect(x *structure.Exchange, v *composite.VideoRequest, format map[string]any, cross bool) {
	aspect := mediaformat.Aspect(v)
	if aspect == "" {
		return
	}
	if aspect == "16:9" || aspect == "9:16" || !cross {
		format["aspect_ratio"] = aspect
		return
	}
	w, h, ok := mediashape.ParseAspect(aspect)
	switch {
	case ok && w > h:
		format["aspect_ratio"] = "16:9"
	case ok && h > w:
		format["aspect_ratio"] = "9:16"
	default:
		mediaformat.Unsupported(x, "aspectRatio", "Gemini Omni generates 16:9 or 9:16 videos; the aspect ratio "+aspect+" was dropped")
		return
	}
	x.Warn(structure.Warning{Type: "compatibility", Feature: "aspectRatio", Details: "Gemini Omni generates 16:9 or 9:16 videos; the aspect ratio " + aspect + " was written as " + format["aspect_ratio"].(string)})
}

func encodeResolution(x *structure.Exchange, v *composite.VideoRequest, format map[string]any, cross bool) {
	tier := mediaformat.Tier(v)
	if tier == "" {
		return
	}
	if !cross {
		format["resolution"] = tier
		return
	}
	want, _ := mediashape.TierEdge(tier)
	chosen := tiers[len(tiers)-1]
	for _, t := range tiers {
		if edge, _ := mediashape.TierEdge(t); edge >= want {
			chosen = t
			break
		}
	}
	format["resolution"] = chosen
	if chosen != tier {
		x.Warn(structure.Warning{Type: "compatibility", Feature: "resolution", Details: "Gemini Omni outputs 360p, 720p, 1080p or 4k; the resolution " + tier + " was written as " + chosen})
	}
}

func previousInteraction(v *composite.VideoRequest) string {
	if v.Ext == nil || v.Ext.SessionFacts == nil {
		return ""
	}
	return mediaformat.Str(v.Ext.SessionFacts.PreviousResponseID)
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	v := &composite.VideoRequest{}
	v.N = 1
	opts := mediaformat.NewBuilder()
	doc := x.Wire.Get("@this")
	task := doc.Get("generation_config.video_config.task").String()
	var texts []string
	var media []v4.VideoModelFile
	readBlock := func(b gjson.Result) {
		switch b.Get("type").String() {
		case "text":
			if t := b.Get("text").String(); t != "" {
				texts = append(texts, t)
			}
		case "image", "video":
			link := b.Get("uri").String()
			if data := b.Get("data").String(); data != "" {
				link = structure.DataURL(b.Get("mime_type").String(), data)
			}
			media = append(media, mediaformat.FileOf(link, b.Get("mime_type").String()))
		default:
			x.Tolerate("input[].type", structure.TolerateDropped)
		}
	}
	doc.ForEach(func(k, val gjson.Result) bool {
		switch key := k.String(); key {
		case "model", "background":
		case "input":
			switch {
			case val.Type == gjson.String:
				texts = append(texts, val.Str)
			case val.IsArray():
				for _, item := range val.Array() {
					if item.Get("type").String() == "user_input" {
						for _, b := range item.Get("content").Array() {
							readBlock(b)
						}
						continue
					}
					readBlock(item)
				}
			case val.IsObject():
				readBlock(val)
			}
		case "response_format":
			entries := []gjson.Result{val}
			if val.IsArray() {
				entries = val.Array()
			}
			for _, e := range entries {
				if e.Get("type").String() != "video" {
					continue
				}
				if a := e.Get("aspect_ratio").String(); a != "" {
					v.AspectRatio = structure.Ptr(a)
				}
				if r := e.Get("resolution").String(); r != "" {
					mediaformat.SetResolutionTier(v, r)
				}
				if d := strings.TrimSuffix(e.Get("duration").String(), "s"); d != "" {
					n := json.Number(d)
					v.Duration = &n
				}
			}
		case "generation_config":
			if t := val.Get("video_config"); t.Exists() {
				opts.SetRaw("videoConfig", json.RawMessage(t.Raw))
			}
		case "previous_interaction_id":
			if val.Type == gjson.String && val.Str != "" {
				v.Ext = &composite.RequestExt{SessionFacts: &ext.SessionFacts{PreviousResponseID: structure.Ptr(val.Str)}}
			}
		default:
			opts.SetRaw(key, json.RawMessage(val.Raw))
		}
		return true
	})
	if len(texts) > 0 {
		v.Prompt = structure.Ptr(strings.Join(texts, "\n"))
	}
	var images, refs []v4.VideoModelFile
	for _, f := range media {
		if mediaformat.MediaKind(f) == "image" {
			images = append(images, f)
		} else {
			refs = append(refs, f)
		}
	}
	var references []v4.VideoModelFile
	if task == taskImageToVideo && len(images) > 0 {
		var last *v4.VideoModelFile
		if len(images) > 1 {
			last = &images[1]
			references = append(references, images[2:]...)
		}
		mediaformat.SetFrames(v, &images[0], last)
	} else {
		references = append(references, images...)
	}
	v.InputReferences = append(references, refs...)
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
