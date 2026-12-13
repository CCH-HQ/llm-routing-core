// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"net/http"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func init() {
	for _, key := range []string{
		"fal.video.generate", "fal.video.generate~app", "fal.video.generate~app4", "fal.video.generate~app5",
	} {
		RegisterClient(falClient{clientEndpoint: clientEndpoint{key}})
	}
	for _, key := range []string{
		"fal.model3d.generate", "fal.model3d.generate~app", "fal.model3d.generate~app4",
	} {
		RegisterClient(falClient{clientEndpoint: clientEndpoint{key}, model3d: true})
	}
}

type falClient struct {
	clientEndpoint
	model3d bool
}

// ClientTaskID handles client task ID.
func (c falClient) ClientTaskID(publicID, _ string) string { return publicID }

// EncodeCallback encodes callback into wire format.
func (c falClient) EncodeCallback(composite.MediaTask, ClientLinks) (ClientCallbackMessage, error) {
	return ClientCallbackMessage{}, ErrUnsupported
}

// EncodeTask encodes task into wire format.
func (c falClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	prefix := "/" + falClientApp(textOf(t.Task.Model), c.model3d) + "/requests/" + links.TaskID
	if base := gatewayBase(links); base != "" {
		prefix = base + prefix
	}
	switch role {
	case AnswerSubmit:
		return jsonAnswer(http.StatusOK, map[string]any{
			"request_id":   links.TaskID,
			"status":       falClientStatus(t.Status.State),
			"response_url": prefix,
			"status_url":   prefix + "/status",
			"cancel_url":   prefix + "/cancel",
		})
	case AnswerCancel:
		return falCancelAnswer(links.TaskID, t.Status.State)
	case AnswerGet:
	default:
		return ClientAnswer{}, ErrUnsupported
	}
	obj := map[string]any{
		"request_id":   links.TaskID,
		"status":       falClientStatus(t.Status.State),
		"response_url": prefix,
		"status_url":   prefix + "/status",
		"cancel_url":   prefix + "/cancel",
	}
	switch {
	case t.Status.State == ext.TaskStatusStateSucceeded:
		results := resultAssets(t)
		if len(results) == 0 {
			return ClientAnswer{}, &clientError{key: c.key, msg: "a succeeded task has no result file"}
		}
		if c.model3d {
			primary := falClientFile(t, links, results[0])
			obj["model_mesh"] = primary
			if meshFormatOf(results[0].asset) == "glb" {
				obj["model_glb"] = primary
			}
			urls := map[string]any{}
			for _, r := range results {
				if r.asset.Role == ext.MediaAssetRoleImage || textOf(r.asset.Quality) == "low_poly" {
					continue
				}
				format := meshFormatOf(r.asset)
				if _, seen := urls[format]; !seen {
					urls[format] = falClientFile(t, links, r)
				}
			}
			obj["model_urls"] = urls
			if thumb := firstPreview(t, links); thumb != "" {
				obj["thumbnail"] = map[string]any{"url": thumb}
			}
		} else {
			video := falClientFile(t, links, results[0])
			if w, h := videoSize(t); w > 0 && h > 0 {
				video["width"], video["height"] = w, h
			}
			if ms := videoMillis(t); ms > 0 {
				video["duration"] = float64(ms) / 1000
			}
			if results[0].asset.Fps != nil && *results[0].asset.Fps > 0 {
				video["fps"] = *results[0].asset.Fps
			}
			obj["video"] = video
		}
	case failedState(t.Status.State):
		obj["error"] = errorMessage(t)
	}
	return jsonAnswer(http.StatusOK, obj)
}

func falClientFile(t composite.MediaTask, links ClientLinks, r clientAsset) map[string]any {
	f := map[string]any{
		"url":       contentURL(links, r.index),
		"file_name": fileNameOf(textOf(t.Task.TaskID), r),
	}
	if r.asset.MIMEType != nil && *r.asset.MIMEType != "" {
		f["content_type"] = *r.asset.MIMEType
	}
	if r.asset.SizeBytes != nil {
		f["file_size"] = *r.asset.SizeBytes
	}
	return f
}

func falClientApp(model string, model3d bool) string {
	trimmed := strings.Trim(strings.TrimSpace(model), "/")
	if idx := strings.IndexByte(trimmed, ':'); idx >= 0 {
		trimmed = trimmed[:idx]
	}
	parts := strings.Split(trimmed, "/")
	if len(parts) >= 2 && parts[0] != "" && parts[1] != "" && parts[0] != "projects" {
		return parts[0] + "/" + parts[1]
	}
	if len(parts) >= 1 && parts[0] != "" && parts[0] != "projects" {
		return "fal-ai/" + parts[0]
	}
	if model3d {
		return "fal-ai/model3d"
	}
	return "fal-ai/video"
}

func falCancelAnswer(taskID string, s ext.TaskStatusState) (ClientAnswer, error) {
	switch s {
	case ext.TaskStatusStateQueued:
		return jsonAnswer(http.StatusOK, map[string]any{"request_id": taskID, "status": "OK"})
	case ext.TaskStatusStateRunning, ext.TaskStatusStateCancelled:
		return jsonAnswer(http.StatusAccepted, map[string]any{"request_id": taskID, "status": "CANCELLATION_REQUESTED"})
	default:
		return jsonAnswer(http.StatusBadRequest, map[string]any{"request_id": taskID, "status": "ALREADY_COMPLETED"})
	}
}

func falClientStatus(s ext.TaskStatusState) string {
	switch s {
	case ext.TaskStatusStateQueued:
		return "IN_QUEUE"
	case ext.TaskStatusStateSucceeded, ext.TaskStatusStateFailed, ext.TaskStatusStateCancelled, ext.TaskStatusStateExpired:
		return "COMPLETED"
	}
	return "IN_PROGRESS"
}
