// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tidwall/gjson"

	taskcodec "github.com/CCH-HQ/llm-routing-core/convert/mediatask"
)

var contentKeys = map[string]struct{}{
	"messages": {}, "input": {}, "contents": {}, "system": {}, "systemInstruction": {}, "system_instruction": {},
	"instructions": {}, "tools": {}, "prompt": {}, "content": {}, "requests": {}, "config": {}, "file": {}, "image": {},
	"instances": {}, "parameters": {},
}

var fullValueParams = map[string]struct{}{
	"output_config": {}, "thinking": {}, "context_management": {}, "safeguards": {},
}

func parametersBlock(root gjson.Result, base string, extraContent ...string) []Block {
	if !root.IsObject() {
		return nil
	}
	params := map[string]any{}
	root.ForEach(func(key, value gjson.Result) bool {
		name := key.String()
		if _, skip := contentKeys[name]; skip || slices.Contains(extraContent, name) {
			return true
		}
		_, full := fullValueParams[name]
		if !full && (value.IsObject() || value.IsArray()) && len(value.Raw) > 1024 {
			params[name] = "(omitted)"
			return true
		}
		params[name] = value.Value()
		return true
	})
	if cfg := root.Get("config"); cfg.IsObject() {
		cfg.ForEach(func(key, value gjson.Result) bool {
			name := key.String()
			if name == "systemInstruction" || name == "tools" || (value.IsObject() && len(value.Raw) > 1024) {
				return true
			}
			params["config."+name] = value.Value()
			return true
		})
	}
	if len(params) == 0 {
		return nil
	}
	return []Block{{Type: BlockParameters, Meta: params, Path: base}}
}

type multipartPart struct {
	name, filename, contentType string
	data                        []byte
}

func parseMultipart(contentType string, body []byte) ([]multipartPart, bool) {
	media, params, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.HasPrefix(media, "multipart/") || params["boundary"] == "" {
		return nil, false
	}
	reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	var out []multipartPart
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			return out, true
		}
		if err != nil {
			return out, len(out) > 0
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return out, len(out) > 0
		}
		out = append(out, multipartPart{name: part.FormName(), filename: part.FileName(), contentType: part.Header.Get("Content-Type"), data: data})
	}
}

func multipartRequest(in Input, base string) []Block {
	parts, ok := parseMultipart(in.RequestContentType, in.Request)
	if !ok {
		return nil
	}
	var out []Block
	params := map[string]any{}
	for i, p := range parts {
		path := at(base, "multipart", i)
		if p.filename != "" {
			mt := p.contentType
			if mt == "" || mt == "application/octet-stream" {
				if guessed := mime.TypeByExtension(filepath.Ext(p.filename)); guessed != "" {
					mt = guessed
				}
			}
			out = append(out, Block{Type: mediaBlockType(mt), Name: p.filename, MediaType: mt, Meta: map[string]any{"field": p.name, "bytes": len(p.data)}, Path: path})
			continue
		}
		if p.name == "prompt" || p.name == "input" || p.name == "text" {
			out = append(out, Block{Type: BlockUserInput, Role: "user", Text: string(p.data), Meta: map[string]any{"field": p.name}, Path: path})
			continue
		}
		params[p.name] = preview(string(p.data), 256)
	}
	if len(params) > 0 {
		out = append(out, Block{Type: BlockParameters, Meta: params, Path: at(base, "multipart")})
	}
	return out
}

func structuredRequest(kind, endpoint string, in Input, format string) ([]Block, error) {
	if len(in.Request) == 0 {
		return nil, nil
	}
	if strings.HasPrefix(mediaTypeOf(in.RequestContentType), "multipart/") {
		return multipartRequest(in, "request"), nil
	}
	if !gjson.ValidBytes(in.Request) {
		return []Block{{Type: BlockUnknown, Text: preview(string(in.Request), 512), Path: "request"}}, nil
	}
	root := gjson.ParseBytes(in.Request)
	if kind == kindModel3D {
		return model3DRequestBlocks(endpoint, root, in.Request), nil
	}
	var extraContent []string
	switch kind {
	case kindEvaluation:
		extraContent = evaluationContentKeys
	case kindEmbedding:
		extraContent = embeddingContentKeys
	case kindRerank:
		extraContent = rerankContentKeys
	case kindImage:
		extraContent = imageContentKeys
	}
	out := parametersBlock(root, "request", extraContent...)

	each(root.Get("instances"), func(i int, inst gjson.Result) {
		p := at("request", "instances", i)
		if prompt := inst.Get("prompt"); prompt.Exists() {
			out = append(out, Block{Type: BlockUserInput, Role: "user", Text: prompt.String(), Path: at(p, "prompt")})
		}
		if content := inst.Get("content"); content.Type == gjson.String {
			out = append(out, Block{Type: BlockUserInput, Role: "user", Text: content.Str, Path: at(p, "content")})
		}
		for _, key := range []string{"image", "video", "referenceImages"} {
			if media := inst.Get(key); media.Exists() {
				blockType := BlockImage
				if key == "video" {
					blockType = BlockVideo
				}
				out = append(out, Block{Type: blockType, Role: "user", MediaType: media.Get("mimeType").String(), Meta: map[string]any{"field": key, "base64Bytes": len(media.Get("bytesBase64Encoded").String()), "uri": media.Get("gcsUri").String()}, Path: at(p, key)})
			}
		}
	})
	if params := root.Get("parameters"); params.IsObject() && root.Get("instances").Exists() {
		out = append(out, Block{Type: BlockParameters, Output: raw(params), Path: "request.parameters"})
	}
	switch kind {
	case kindTokenCount:
		return append(out, conversationRequest(format, root, "request")...), nil
	case kindEmbedding:
		out = append(out, embeddingRequest(root, "request")...)
	case kindRerank:
		out = append(out, rerankRequest(root, "request")...)
	case kindModeration:
		input := root.Get("input")
		if input.Type == gjson.String {
			out = append(out, Block{Type: BlockUserInput, Role: "user", Text: input.Str, Path: "request.input"})
		}
		each(input, func(i int, item gjson.Result) {
			p := at("request", "input", i)
			switch {
			case item.Type == gjson.String:
				out = append(out, Block{Type: BlockUserInput, Role: "user", Text: item.Str, Path: p})
			case item.Get("type").String() == "image_url":
				url := item.Get("image_url.url").String()
				mt, _, _ := dataURLMedia(url)
				out = append(out, Block{Type: BlockImage, Role: "user", MediaType: mt, Meta: mediaMeta(url, 0), Path: p})
			default:
				out = append(out, Block{Type: BlockUserInput, Role: "user", Text: item.Get("text").String(), Path: p})
			}
		})
	case kindModerationChat:
		out = append(out, moderationChatRequest(root.Get("input"), "request.input")...)
	case kindImage:
		out = append(out, imageRequest(root, "request")...)
	case kindEvaluation:
		out = append(out, evaluationRequest(root, "request")...)
	case kindVideo:
		if format == formatInteractions {

			out = append(out, interactionsRequest(root, "request")...)
		} else {
			out = append(out, promptBlocks(root)...)
		}
	default:
		out = append(out, promptBlocks(root)...)
	}
	return out, nil
}

func promptBlocks(root gjson.Result) []Block {
	var out []Block
	for _, key := range []string{"prompt", "input", "text"} {
		if v := root.Get(key); v.Type == gjson.String {
			out = append(out, Block{Type: BlockUserInput, Role: "user", Text: v.Str, Path: at("request", key)})
		}
	}
	if ins := root.Get("instructions"); ins.Type == gjson.String {
		out = append(out, Block{Type: BlockSystem, Role: "system", Text: ins.Str, Path: "request.instructions"})
	}
	return out
}

func structuredResponse(kind, endpoint string, in Input) ([]Block, *Usage) {
	body := in.Response
	if len(body) == 0 {
		return nil, nil
	}
	media := mediaTypeOf(in.ResponseContentType)
	if !gjson.ValidBytes(body) {
		if kind == kindSpeech || strings.HasPrefix(media, "audio/") {
			return []Block{{Type: BlockAudio, Role: "assistant", MediaType: media, Meta: map[string]any{"bytes": len(body)}, Path: "response"}}, nil
		}
		if format := taskcodec.MeshFormat(media); format != "" {

			return []Block{{Type: BlockModel3D, Role: "assistant", Name: format, MediaType: media, Meta: map[string]any{"bytes": len(body), "format": format}, Path: "response"}}, nil
		}
		if strings.HasPrefix(media, "text/") {
			return []Block{{Type: BlockAssistantText, Role: "assistant", Text: string(body), Path: "response"}}, nil
		}
		return []Block{{Type: mediaBlockType(media), Role: "assistant", MediaType: media, Meta: map[string]any{"bytes": len(body)}, Path: "response"}}, nil
	}
	root := gjson.ParseBytes(body)
	if errObj := root.Get("error"); present(errObj) && !root.Get("name").Exists() {
		block := openAIError(errObj, "response.error")
		if status := errObj.Get("status"); status.Exists() {
			block.Name = status.String()
		}
		return []Block{block}, nil
	}
	if errObj := root.Get("type"); errObj.String() == "error" {
		return []Block{{Type: BlockError, Name: root.Get("error.type").String(), Text: root.Get("error.message").String(), Output: raw(root.Get("error")), Path: "response.error"}}, nil
	}
	var out []Block
	var usage *Usage
	switch kind {
	case kindEmbedding:
		out, usage = embeddingResponse(root)
	case kindRerank:
		if block, ok := detailError(root, in.StatusCode); ok {
			out = append(out, block)
			break
		}
		out, usage = rerankResponse(root)
	case kindImage:
		out, usage = imageResponse(root)
	case kindTranscription:
		out = append(out, Block{Type: BlockAssistantText, Role: "assistant", Text: root.Get("text").String(), Meta: map[string]any{"language": root.Get("language").String(), "duration": root.Get("duration").Value(), "segments": len(root.Get("segments").Array())}, Path: "response.text"})
		if u := root.Get("usage"); u.Exists() {
			usage = &Usage{InputTokens: u.Get("input_tokens").Int(), OutputTokens: u.Get("output_tokens").Int(), TotalTokens: u.Get("total_tokens").Int()}
		}
	case kindVideo, kindModel3D:

		blocks, ok := taskResponse(endpoint, in, root)
		if !ok {
			blocks = []Block{{Type: BlockUnknown, Role: "assistant", Output: previewRaw(root), Path: "response"}}
		}
		out = append(out, blocks...)
	case kindTokenCount:
		n := root.Get("input_tokens").Int()
		if n == 0 {
			n = root.Get("totalTokens").Int()
		}
		if n == 0 {
			root.Get("tokensInfo").ForEach(func(_, info gjson.Result) bool {
				n += int64(len(info.Get("tokenIds").Array()))
				return true
			})
		}
		usage = &Usage{InputTokens: n, TotalTokens: n}
		out = append(out, Block{Type: BlockParameters, Meta: map[string]any{"inputTokens": n}, Path: "response"})
	case kindModeration, kindModerationChat:
		if block, ok := detailError(root, in.StatusCode); ok {
			out = append(out, block)
			break
		}
		out = append(out, moderationResults(root, "response")...)
	case kindEvaluation:
		if block, ok := detailError(root, in.StatusCode); ok {
			out = append(out, block)
			break
		}
		var request gjson.Result
		if gjson.ValidBytes(in.Request) {
			request = gjson.ParseBytes(in.Request)
		}
		out = append(out, evaluationResponse(root, request, "response")...)
		usage = evaluationUsage(root)
	default:
		out = append(out, Block{Type: BlockUnknown, Role: "assistant", Output: previewRaw(root), Path: "response"})
	}
	switch kind {
	case kindModeration, kindModerationChat, kindEvaluation:

		if in.StatusCode >= 400 && !hasErrorBlock(out) {
			out = append(out, Block{Type: BlockError, Text: root.Get("message").String(), Output: previewRaw(root), Meta: map[string]any{"status": in.StatusCode}, Path: "response"})
		}
	}
	return out, usage
}

func embeddingBlock(vec gjson.Result, path string) Block {
	meta := map[string]any{}
	switch {
	case vec.IsObject():

		var types []string
		vec.ForEach(func(key, values gjson.Result) bool {
			if len(types) == 0 {
				meta["dimensions"] = len(values.Array())
			}
			types = append(types, key.String())
			return true
		})
		meta["valueTypes"] = types
	case vec.Type == gjson.String:
		meta["encoding"] = "base64"
		meta["base64Bytes"] = len(vec.Str)
	default:
		values := vec.Array()
		meta["dimensions"] = len(values)
		var head []float64
		for i := 0; i < len(values) && i < 5; i++ {
			head = append(head, values[i].Float())
		}
		meta["preview"] = head
	}
	return Block{Type: BlockEmbedding, Role: "assistant", Meta: meta, Path: path}
}

func mediaTypeOf(contentType string) string {
	if contentType == "" {
		return ""
	}
	media, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	}
	return strings.ToLower(media)
}
