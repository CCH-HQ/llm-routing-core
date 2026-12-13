// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"path"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func init() {
	for _, key := range []string{
		"fal.video.generate", "fal.video.generate~app", "fal.video.generate~app4", "fal.video.generate~app5",
		"fal.model3d.generate", "fal.model3d.generate~app", "fal.model3d.generate~app4",
	} {
		Register(&falQueue{Declarative: vendorDeclarative(key)})
	}
}

func falVideoResult(doc gjson.Result) Snapshot {
	video := doc.Get("video")
	link := video.Get("url").String()
	if link == "" {
		return failedSnapshot("COMPLETED", "", "the upstream finished the request without a video")
	}
	var fps *int64
	if f, ok := scaled(video.Get("fps"), 1); ok && f > 0 {
		fps = &f
	}
	a := videoAsset(link, secondsMillis(video.Get("duration")), video.Get("width").Int(), video.Get("height").Int(), fps, nil)
	if mime := video.Get("content_type").String(); mime != "" {
		a.MIMEType = &mime
	}
	assets := []ext.MediaAsset{a}
	return succeededSnapshot("COMPLETED", assets, videoUsage(segmentsOf(assets)...))
}

var falMeshKeys = []string{"model_mesh", "model_glb", "model_glb_pbr", "pbr_model", "base_model", "model_obj"}

var falPreviewKeys = []string{"thumbnail", "thumbnail_url", "preview", "rendered_image"}

var falMeshFormats = map[string]bool{"glb": true, "gltf": true, "obj": true, "fbx": true, "usdz": true, "stl": true, "ply": true, "3mf": true}

func falModel3DResult(doc gjson.Result) Snapshot {
	var assets []ext.MediaAsset
	seen := map[string]bool{}
	add := func(file gjson.Result, format string) {
		link := file.Get("url").String()
		if link == "" || seen[link] {
			return
		}
		seen[link] = true
		if format == "" {
			format = falFileFormat(file)
		}
		a := meshAsset(ext.MediaAssetRoleMesh, link, format)
		if a.MIMEType == nil {
			if mime := file.Get("content_type").String(); mime != "" && mime != "application/octet-stream" {
				a.MIMEType = &mime
			}
		}
		assets = append(assets, a)
	}
	for _, key := range falMeshKeys {
		add(doc.Get(key), "")
	}
	urls := doc.Get("model_urls")
	for _, format := range meshyFormats {
		add(urls.Get(format), format)
	}
	doc.ForEach(func(_, value gjson.Result) bool {
		files := []gjson.Result{value}
		if value.IsArray() {
			files = value.Array()
		}
		for _, file := range files {
			if file.IsObject() && falMeshFormats[falFileFormat(file)] {
				add(file, "")
			}
		}
		return true
	})
	if len(assets) == 0 {
		return failedSnapshot("COMPLETED", "", "the upstream finished the request without a model")
	}
	for _, field := range falPreviewKeys {
		thumb := doc.Get(field)
		link := thumb.String()
		if thumb.IsObject() {
			link = thumb.Get("url").String()
		}
		if link != "" {
			assets = append(assets, imageAsset(ext.MediaAssetRoleThumbnail, link, ""))
			break
		}
	}
	return succeededSnapshot("COMPLETED", assets, creditsUsage(1, gjson.Result{}))
}

func falFileFormat(file gjson.Result) string {
	if name := file.Get("file_name").String(); name != "" {
		return strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
	}
	return urlExtension(file.Get("url").String())
}

func urlExtension(link string) string {
	if i := strings.IndexAny(link, "?#"); i >= 0 {
		link = link[:i]
	}
	return strings.TrimPrefix(strings.ToLower(path.Ext(link)), ".")
}
