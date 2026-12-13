// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"encoding/base64"
	"net/http"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert"
	taskcodec "github.com/CCH-HQ/llm-routing-core/convert/mediatask"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func taskResponse(endpoint string, in Input, root gjson.Result) ([]Block, bool) {
	te, ok, err := taskcodec.ForEndpoint(endpoint)
	if err != nil {
		return []Block{{Type: BlockUnknown, Text: err.Error(), Output: previewRaw(root), Path: "response"}}, true
	}
	if !ok {
		return nil, false
	}
	status := in.StatusCode
	if status == 0 {
		status = http.StatusOK
	}
	resp := taskcodec.Response{Status: status, Header: http.Header{"Content-Type": {in.ResponseContentType}}, Body: in.Response}
	async := te.Submit.AsyncTask
	var (
		snap taskcodec.Snapshot
		id   string
	)
	switch te.Role {
	case taskcodec.RoleSubmit:
		id, snap, err = te.Codec.DecodeSubmit(resp)
	case taskcodec.RoleStatus:
		snap, err = te.Codec.DecodeStatus(taskcodec.Bound{}, resp)
		id = scalarString(root.Get(async.TaskIDPath.GJSON))
	case taskcodec.RoleResult:
		snap, err = te.Codec.(taskcodec.ResultFetcher).DecodeResult(taskcodec.Bound{}, resp)
	case taskcodec.RoleDetail:
		snap, err = te.Codec.(taskcodec.DetailReader).DecodeDetail(taskcodec.Bound{}, taskcodec.Snapshot{}, resp)
		id = scalarString(root.Get("taskId"))
	}
	if err != nil {
		return []Block{{Type: BlockUnknown, Text: "the task answer cannot be read: " + err.Error(), Output: previewRaw(root), Path: "response"}}, true
	}

	statusPath := "response"
	for _, p := range []catgen.Path{async.StatusPath, async.TaskIDPath} {
		if p.GJSON != "" && root.Get(p.GJSON).Exists() {
			statusPath = "response." + p.Path
			break
		}
	}
	out := []Block{taskStatusBlock(te, resp, snap, id, statusPath)}
	for _, a := range snap.Assets {
		if a.Role == ext.MediaAssetRoleText {
			out = append(out, textAssetBlock(root, a))
			continue
		}
		out = append(out, assetBlock(root, a))
	}
	return out, true
}

func scalarString(v gjson.Result) string {
	if v.Type == gjson.String || v.Type == gjson.Number {
		return v.String()
	}
	return ""
}

func taskStatusBlock(te taskcodec.TaskEndpoint, resp taskcodec.Response, snap taskcodec.Snapshot, id, path string) Block {
	st := snap.Status
	meta := map[string]any{"state": string(st.State)}
	if snap.UpstreamStatus != "" {
		meta["upstreamStatus"] = snap.UpstreamStatus
	}
	if st.ProgressPpm != nil {
		meta["progress"] = float64(*st.ProgressPpm) / 10_000
	}
	if st.FailureClass != nil {
		meta["failureClass"] = string(*st.FailureClass)
	}
	if st.ErrorMessage != nil && *st.ErrorMessage != "" {
		meta["error"] = *st.ErrorMessage
	}
	if st.UpstreamExpiresAt != nil {
		meta["expiresAt"] = st.UpstreamExpiresAt.UTC().Format(time.RFC3339)
	}
	if snap.FilteredAssets > 0 {
		meta["filtered"] = snap.FilteredAssets
	}
	if c := snap.UpstreamCharge; c != nil {
		meta["upstreamCharge"] = map[string]any{"amount": c.Amount, "currency": c.Currency}
	}
	if snap.Usage != nil {
		if micros, ok := snap.Usage.UpstreamReportedCost(); ok {
			meta["upstreamCostMicros"] = micros
		}
		if credits := snap.Usage.Ext.Model3dCreditsMilli; credits != nil {
			meta["credits"] = float64(*credits) / 1000
		}
	}
	if reader, ok := te.Codec.(taskcodec.ElapsedReader); ok {
		elapsed := reader.UpstreamElapsed(resp)
		for key, v := range map[string]*int64{"queueMillis": elapsed.QueueMillis, "runMillis": elapsed.RunMillis, "totalMillis": elapsed.TotalMillis} {
			if v != nil {
				meta[key] = *v
			}
		}
	}
	return Block{Type: BlockTaskStatus, Role: "assistant", ID: id, Name: string(st.State), Meta: meta, Path: path}
}

func textAssetBlock(root gjson.Result, a ext.MediaAsset) Block {
	raw, err := base64.StdEncoding.DecodeString(a.Data)
	if err != nil {
		return Block{Type: BlockUnknown, Text: "the text result is not base64: " + err.Error(), Path: "response"}
	}
	text := string(raw)
	path, ok := locateString(root, "response", text)
	if !ok {
		path = "response"
	}
	return Block{Type: BlockAssistantText, Role: "assistant", Text: text, Path: path}
}

func assetBlock(root gjson.Result, a ext.MediaAsset) Block {
	link := ""
	if a.UpstreamURL != nil {
		link = *a.UpstreamURL
	}
	meta := mediaMeta(link, len(a.Data))
	path := "response"
	for _, v := range []string{link, a.Data} {
		if p, ok := locateString(root, "response", v); ok {
			path = p
			break
		}
	}
	mime := ""
	if a.MIMEType != nil {
		mime = *a.MIMEType
	}
	format := ""
	if a.Format != nil {
		format = *a.Format
		meta["format"] = format
	}
	if a.UpstreamFileID != nil {
		meta["fileId"] = *a.UpstreamFileID
	}
	if a.UpstreamExpiresAt != nil {
		meta["expiresAt"] = a.UpstreamExpiresAt.UTC().Format(time.RFC3339)
	}
	if a.SizeBytes != nil {
		meta["bytes"] = *a.SizeBytes
	}
	if a.Role != ext.MediaAssetRoleVideo && a.Role != ext.MediaAssetRoleMesh {
		meta["role"] = string(a.Role)
	}
	for key, v := range map[string]*int64{"durationMillis": a.DurationMillis, "width": a.Width, "height": a.Height, "fps": a.Fps, "faceCount": a.FaceCount} {
		if v != nil {
			meta[key] = *v
		}
	}
	if a.HasAudio != nil {
		meta["hasAudio"] = *a.HasAudio
	}
	b := Block{Role: "assistant", MediaType: mime, Meta: meta, Path: path}
	switch a.Role {
	case ext.MediaAssetRoleVideo, ext.MediaAssetRolePreviewVideo:
		b.Type = BlockVideo
	case ext.MediaAssetRoleMesh, ext.MediaAssetRoleRiggedMesh, ext.MediaAssetRoleAnimation:
		b.Type, b.Name = BlockModel3D, format
	case ext.MediaAssetRoleAudio:
		b.Type = BlockAudio
	default:
		b.Type = BlockImage
	}
	return b
}

func locateString(v gjson.Result, base, value string) (string, bool) {
	if value == "" {
		return "", false
	}
	switch {
	case v.Type == gjson.String:
		return base, v.Str == value
	case v.IsArray():
		i := 0
		found, path := false, ""
		v.ForEach(func(_, item gjson.Result) bool {
			path, found = locateString(item, at(base, i), value)
			i++
			return !found
		})
		return path, found
	case v.IsObject():
		found, path := false, ""
		v.ForEach(func(key, item gjson.Result) bool {
			path, found = locateString(item, at(base, key.String()), value)
			return !found
		})
		return path, found
	}
	return "", false
}

func model3DRequestBlocks(endpoint string, root gjson.Result, body []byte) []Block {
	content, extra := model3DRequest(endpoint, root, body)
	params := parametersBlock(root, "request", contentTopKeys(content, "request")...)
	if len(extra) > 0 {
		if len(params) == 0 {
			params = []Block{{Type: BlockParameters, Meta: map[string]any{}, Path: "request"}}
		}
		for k, v := range extra {
			params[0].Meta[k] = v
		}
	}
	return append(params, content...)
}

func model3DRequest(endpoint string, root gjson.Result, body []byte) ([]Block, map[string]any) {
	codec, err := convert.Default().CodecForEndpoint(endpoint)
	if err != nil {
		return defaultPromptBlocks(root, "request"), nil
	}
	req, _, err := codec.DecodeRequest(structure.Call{Endpoint: endpoint, Model: root.Get("model").String()}, &structure.Wire{Body: body})
	if err != nil {
		return []Block{{Type: BlockUnknown, Text: "the 3D generation request cannot be read: " + err.Error(), Output: previewRaw(root), Path: "request"}}, nil
	}
	if req.Model3D == nil {
		return defaultPromptBlocks(root, "request"), nil
	}
	m := req.Model3D
	extra := map[string]any{}
	if m.Task != "" {
		extra["task"] = string(m.Task)
	}
	if m.Ext != nil && m.Ext.TaskRef != nil && m.Ext.TaskRef.TaskID != "" {
		extra["sourceTask"] = m.Ext.TaskRef.TaskID
	}
	var out []Block
	text := func(name string, value *string) {
		if value == nil || *value == "" {
			return
		}
		path, ok := locateString(root, "request", *value)
		if !ok {
			path = "request"
		}
		b := Block{Type: BlockUserInput, Role: "user", Text: *value, Path: path}
		if name != "" {
			b.Meta = map[string]any{"field": name}
		}
		out = append(out, b)
	}
	text("", m.Prompt)
	text("negativePrompt", m.NegativePrompt)
	for i, img := range m.Images {
		link := ""
		if img.URL != nil {
			link = *img.URL
		}
		meta := mediaMeta(link, len(img.Data))
		if img.View != nil {
			meta["view"] = string(*img.View)
		}
		if img.FileID != nil {
			meta["fileId"] = *img.FileID
		}
		if img.TaskID != nil {
			meta["taskId"] = *img.TaskID
		}
		mime := ""
		if img.MediaType != nil {
			mime = *img.MediaType
		}
		path := at("request", "images", i)
		for _, v := range []string{link, img.Data} {
			if p, ok := locateString(root, "request", v); ok {
				path = p
				break
			}
		}
		out = append(out, Block{Type: BlockImage, Role: "user", MediaType: mime, Meta: meta, Path: path})
	}
	return out, extra
}

func contentTopKeys(blocks []Block, base string) []string {
	var keys []string
	for _, b := range blocks {
		rest, ok := strings.CutPrefix(b.Path, base+".")
		if !ok {
			continue
		}
		if i := strings.IndexAny(rest, ".["); i >= 0 {
			rest = rest[:i]
		}
		keys = append(keys, rest)
	}
	return keys
}

func defaultPromptBlocks(root gjson.Result, base string) []Block {
	var out []Block
	for _, key := range []string{"prompt", "input", "text", "Prompt"} {
		if v := root.Get(key); v.Type == gjson.String {
			out = append(out, Block{Type: BlockUserInput, Role: "user", Text: v.Str, Path: at(base, key)})
		}
	}
	return out
}
