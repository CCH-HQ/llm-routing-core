// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"github.com/tidwall/gjson"
)

var imageContentKeys = []string{"promptText", "negative_prompt", "images", "image_url", "input_image", "referenceImages", "promptImage", "mask"}

func imageRequest(root gjson.Result, base string) []Block {
	var out []Block
	for _, key := range []string{"prompt", "promptText"} {
		if v := root.Get(key); v.Type == gjson.String {
			out = append(out, Block{Type: BlockUserInput, Role: "user", Text: v.Str, Path: at(base, key)})
		}
	}
	if v := root.Get("negative_prompt"); v.Type == gjson.String {
		out = append(out, Block{Type: BlockParameters, Meta: map[string]any{"negative_prompt": v.Str}, Path: at(base, "negative_prompt")})
	}
	for _, key := range []string{"image", "images", "image_url", "input_image", "mask"} {
		out = append(out, imageRefs(root.Get(key), at(base, key))...)
	}
	each(root.Get("referenceImages"), func(i int, ref gjson.Result) {
		out = append(out, Block{Type: BlockImage, Role: "user", Meta: mediaMeta(ref.Get("uri").String(), 0), Path: at(base, "referenceImages", i)})
	})
	if v := root.Get("promptImage"); v.Exists() {
		out = append(out, imageRefs(v, at(base, "promptImage"))...)
	}

	input := root.Get("input")
	if input.IsObject() {
		if v := input.Get("prompt"); v.Type == gjson.String {
			out = append(out, Block{Type: BlockUserInput, Role: "user", Text: v.Str, Path: at(base, "input", "prompt")})
		}
		each(input.Get("messages"), func(i int, msg gjson.Result) {
			each(msg.Get("content"), func(j int, part gjson.Result) {
				p := at(base, "input", "messages", i, "content", j)
				if text := part.Get("text"); text.Type == gjson.String {
					out = append(out, Block{Type: BlockUserInput, Role: "user", Text: text.Str, Path: p})
				}
				if img := part.Get("image"); img.Type == gjson.String {
					out = append(out, Block{Type: BlockImage, Role: "user", Meta: mediaMeta(img.Str, 0), Path: p})
				}
			})
		})

		for _, key := range []string{"image", "input_image", "input_images"} {
			out = append(out, imageRefs(input.Get(key), at(base, "input", key))...)
		}
	}
	return out
}

func imageRefs(v gjson.Result, path string) []Block {
	var out []Block
	switch {
	case v.Type == gjson.String:
		out = append(out, Block{Type: BlockImage, Role: "user", Meta: mediaMeta(v.Str, 0), Path: path})
	case v.IsArray():
		each(v, func(i int, item gjson.Result) {
			url := item.String()
			if item.IsObject() {
				url = item.Get("url").String()
				if url == "" {
					url = item.Get("image_url").String()
				}
			}
			out = append(out, Block{Type: BlockImage, Role: "user", Meta: mediaMeta(url, 0), Path: at(path, i)})
		})
	case v.IsObject():
		out = append(out, Block{Type: BlockImage, Role: "user", Meta: mediaMeta(v.Get("url").String(), 0), Path: path})
	}
	return out
}

func imageResponse(root gjson.Result) ([]Block, *Usage) {
	var out []Block
	assistantImage := func(text, mediaType, url string, base64Len int, path string, extra map[string]any) {
		meta := mediaMeta(url, base64Len)
		for k, v := range extra {
			meta[k] = v
		}
		out = append(out, Block{Type: BlockImage, Role: "assistant", Text: text, MediaType: mediaType, Meta: meta, Path: path})
	}

	each(root.Get("predictions"), func(i int, p gjson.Result) {
		extra := map[string]any{}
		if reason := p.Get("raiFilteredReason"); reason.Exists() {
			extra["filtered"] = reason.String()
		}
		assistantImage(p.Get("prompt").String(), p.Get("mimeType").String(), "", len(p.Get("bytesBase64Encoded").String()), at("response", "predictions", i), extra)
	})
	data := root.Get("data")

	each(data, func(i int, item gjson.Result) {
		mt := ""
		if format := root.Get("output_format").String(); format != "" {
			mt = "image/" + format
		}
		extra := map[string]any{}
		if size := item.Get("size").String(); size != "" {
			extra["size"] = size
		}
		if code := item.Get("error.code").String(); code != "" {
			extra["error"] = code
		}
		assistantImage(item.Get("revised_prompt").String(), mt, item.Get("url").String(), len(item.Get("b64_json").String()), at("response", "data", i), extra)
	})
	if data.IsObject() {

		each(data.Get("image_urls"), func(i int, url gjson.Result) {
			assistantImage("", "", url.String(), 0, at("response", "data", "image_urls", i), nil)
		})
		each(data.Get("image_base64"), func(i int, b64 gjson.Result) {
			assistantImage("", "", "", len(b64.String()), at("response", "data", "image_base64", i), nil)
		})

		each(data.Get("task_result.images"), func(i int, img gjson.Result) {
			assistantImage("", "", img.Get("url").String(), 0, at("response", "data", "task_result", "images", i), nil)
		})
		if status := data.Get("task_status"); status.Exists() {
			out = append(out, Block{Type: BlockParameters, ID: data.Get("task_id").String(), Meta: map[string]any{"status": status.String()}, Path: "response.data"})
		}
	}
	output := root.Get("output")
	switch {
	case output.IsObject():

		each(output.Get("choices"), func(i int, choice gjson.Result) {
			each(choice.Get("message.content"), func(j int, part gjson.Result) {
				if img := part.Get("image"); img.Exists() {
					assistantImage("", "", img.String(), 0, at("response", "output", "choices", i, "message", "content", j), nil)
				}
			})
		})
		each(output.Get("results"), func(i int, r gjson.Result) {
			extra := map[string]any{}
			if code := r.Get("code").String(); code != "" {
				extra["error"] = code
			}
			assistantImage(r.Get("actual_prompt").String(), "", r.Get("url").String(), 0, at("response", "output", "results", i), extra)
		})
		if status := output.Get("task_status"); status.Exists() {
			out = append(out, Block{Type: BlockParameters, ID: output.Get("task_id").String(), Meta: map[string]any{"status": status.String()}, Path: "response.output"})
		}
	case output.Type == gjson.String:

		assistantImage("", "", output.Str, 0, "response.output", nil)
	case output.IsArray():

		each(output, func(i int, url gjson.Result) {
			assistantImage("", "", url.String(), 0, at("response", "output", i), nil)
		})
	}

	each(root.Get("images"), func(i int, img gjson.Result) {
		extra := map[string]any{}
		if w, h := img.Get("width").Int(), img.Get("height").Int(); w > 0 && h > 0 {
			extra["width"], extra["height"] = w, h
		}
		assistantImage("", img.Get("content_type").String(), img.Get("url").String(), 0, at("response", "images", i), extra)
	})

	if img := root.Get("image"); img.Type == gjson.String {
		extra := map[string]any{}
		if reason := root.Get("finish_reason").String(); reason != "" {
			extra["finish_reason"] = reason
		}
		assistantImage("", "", "", len(img.Str), "response.image", extra)
	}

	if status := root.Get("status"); status.Type == gjson.String && !data.Exists() {
		id := root.Get("id").String()
		if id == "" {
			id = root.Get("request_id").String()
		}
		out = append(out, Block{Type: BlockParameters, ID: id, Meta: map[string]any{"status": status.Str}, Path: "response"})
	}

	counts := map[string]any{}
	for key, path := range map[string]string{
		"image_count":      "usage.image_count",
		"generated_images": "usage.generated_images",
		"success_count":    "metadata.success_count",
		"failed_count":     "metadata.failed_count",
	} {
		if v := root.Get(path); v.Exists() {
			counts[key] = v.Int()
		}
	}
	if len(counts) > 0 {
		out = append(out, Block{Type: BlockParameters, Meta: counts, Path: "response.usage"})
	}
	var usage *Usage
	if u := root.Get("usage"); u.Get("input_tokens").Exists() || u.Get("output_tokens").Exists() {
		usage = &Usage{InputTokens: u.Get("input_tokens").Int(), OutputTokens: u.Get("output_tokens").Int(), TotalTokens: u.Get("total_tokens").Int()}
	}
	return out, usage
}
