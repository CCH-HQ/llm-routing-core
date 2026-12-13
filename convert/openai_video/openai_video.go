// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package openaivideo provides openaivideo primitives.
package openaivideo

import (
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/openai_video."
	namespace = "openai"

	fileIDOption = "inputReferenceFileId"

	charactersOption = "characters"
)

var seconds = map[int64]bool{4: true, 8: true, 12: true}

var sizes = map[string]bool{"720x1280": true, "1280x720": true, "1024x1792": true, "1792x1024": true}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	v, err := mediaformat.Video(x)
	if err != nil {
		return err
	}
	body := map[string]any{}
	if v.Prompt != nil {
		body["prompt"] = *v.Prompt
	}
	if s, whole, present := mediaformat.WholeSeconds(v); present {
		if whole && seconds[s] {
			body["seconds"] = strconv.FormatInt(s, 10)
		} else {
			mediaformat.Unsupported(x, "duration", "Sora takes 4, 8 or 12 seconds; the duration "+mediaformat.DurationText(v)+" was dropped")
		}
	}
	if size, ok := soraSize(v); ok {
		if sizes[size] {
			body["size"] = size
		} else {
			mediaformat.Unsupported(x, "resolution", "Sora takes 720x1280, 1280x720, 1024x1792 or 1792x1024; the size "+size+" was dropped")
		}
	}
	po, err := mediaformat.NamespaceOptions(v.ProviderOptions, namespace)
	if err != nil {
		return err
	}
	if start := mediaformat.StartImage(v); start != nil {
		if mediaformat.MediaKind(*start) != "image" {
			mediaformat.Unsupported(x, "image", "Sora takes an image as the input reference; the "+mediaformat.MediaKind(*start)+" was dropped")
		} else {
			body["input_reference"] = map[string]string{"image_url": mediaformat.FileURL(*start)}
		}
	} else if id, ok := po.Get(fileIDOption); ok {
		body["input_reference"] = map[string]string{"file_id": id.String()}
	}
	if chars, ok := po.Get(charactersOption); ok && chars.IsArray() {
		body["characters"] = json.RawMessage(chars.Raw)
	}
	if v.GenerateAudio != nil && !*v.GenerateAudio {
		mediaformat.Unsupported(x, "generateAudio", "Sora always generates audio")
	}
	mediaformat.UnsupportedCommon(x, v, "seed", "fps", "n", "inputReferences", "frameImages.last_frame")
	mediaformat.UnsupportedOptions(x, v)
	mediaformat.ForeignOptions(x, v.ProviderOptions, namespace)
	po.Each(map[string]bool{fileIDOption: true, charactersOption: true}, func(key string, _ json.RawMessage) {
		mediaformat.Unsupported(x, "providerOptions.openai."+key, "Sora has no such parameter")
	})
	for k, val := range body {
		if err := x.Wire.Set(k, val); err != nil {
			return err
		}
	}
	return nil
}

func soraSize(v *composite.VideoRequest) (string, bool) {
	if w, h, ok := mediaformat.Size(v); ok {
		return mediashape.FormatSize(w, h, "x"), true
	}
	if v.AspectRatio != nil {
		w, h := mediashape.SizeFromShortEdge(720, *v.AspectRatio)
		return mediashape.FormatSize(w, h, "x"), true
	}
	return "", false
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	v := &composite.VideoRequest{}
	v.N = 1
	opts := mediaformat.NewBuilder()
	var prompt, secs, size string
	var hasPrompt, hasSecs, hasSize bool
	if form := x.Wire.Form; form != nil {
		prompt, hasPrompt = form.Value("prompt")
		secs, hasSecs = form.Value("seconds")
		size, hasSize = form.Value("size")
		if files := form.Files("input_reference"); len(files) > 0 {
			f := files[0]
			mt := f.MediaType
			if mt == "" || mt == "application/octet-stream" {
				mt = structure.ExtensionToMediaType(f.Filename)
			}
			v.Image = &v4.VideoModelFile{Type: v4.VideoModelFileTypeFile, Data: base64.StdEncoding.EncodeToString(f.Data), MediaType: structure.Ptr(mt)}
		} else if link, ok := form.Value("input_reference[image_url]"); ok {
			file := mediaformat.FileOf(link, "")
			v.Image = &file
		} else if id, ok := form.Value("input_reference[file_id]"); ok {
			if err := opts.Set(fileIDOption, id); err != nil {
				return err
			}
		}
		if rawChars, ok := form.Value("characters"); ok && json.Valid([]byte(rawChars)) {
			opts.SetRaw(charactersOption, json.RawMessage(rawChars))
		} else if ids := form.Values("characters[][id]"); len(ids) > 0 {
			items := make([]map[string]string, 0, len(ids))
			for _, id := range ids {
				items = append(items, map[string]string{"id": id})
			}
			if err := opts.Set(charactersOption, items); err != nil {
				return err
			}
		}
	} else {
		w := x.Wire
		if p := w.Get("prompt"); p.Exists() {
			prompt, hasPrompt = p.String(), true
		}
		if s := w.Get("seconds"); s.Exists() {
			secs, hasSecs = s.String(), true
		}
		if s := w.Get("size"); s.Exists() {
			size, hasSize = s.String(), true
		}
		ref := w.Get("input_reference")
		if link := ref.Get("image_url"); link.Exists() {
			file := mediaformat.FileOf(link.String(), "")
			v.Image = &file
		} else if id := ref.Get("file_id"); id.Exists() {
			if err := opts.Set(fileIDOption, id.String()); err != nil {
				return err
			}
		}
		if chars := w.Get("characters"); chars.IsArray() {
			opts.SetRaw(charactersOption, json.RawMessage(chars.Raw))
		}
	}
	if hasPrompt {
		v.Prompt = &prompt
	}
	if hasSecs {
		if n, err := strconv.ParseInt(strings.TrimSpace(secs), 10, 64); err == nil {
			v.Duration = mediashape.Seconds(n)
		} else {
			x.Tolerate("seconds", structure.TolerateDropped)
		}
	}
	if hasSize {
		mediaformat.SetResolutionTier(v, size)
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
