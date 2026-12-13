// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"net/http"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func init() {
	RegisterClient(tripoClient{clientEndpoint{"tripo.model3d.generate"}})
	RegisterClient(meshyClient{clientEndpoint: clientEndpoint{"meshy.model3d.generate"}, taskType: "text-to-3d-preview"})
	RegisterClient(meshyClient{clientEndpoint: clientEndpoint{"meshy.model3d.generate~image"}, taskType: "image-to-3d"})
}

type tripoClient struct{ clientEndpoint }

// ClientTaskID handles client task ID.
func (c tripoClient) ClientTaskID(publicID, _ string) string { return publicID }

// EncodeTask encodes task into wire format.
func (c tripoClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	switch role {
	case AnswerSubmit:
		return jsonAnswer(http.StatusOK, map[string]any{"code": 0, "data": map[string]any{"task_id": links.TaskID}})
	case AnswerGet:
	default:
		return ClientAnswer{}, ErrUnsupported
	}
	taskType := "image_to_model"
	if t.Task.Prompt != nil && *t.Task.Prompt != "" {
		taskType = "text_to_model"
	}
	data := map[string]any{
		"task_id":     links.TaskID,
		"type":        taskType,
		"status":      tripoStatus(t.Status.State),
		"progress":    progressPercent(t),
		"create_time": unixSeconds(t.Task.CreatedAt),
		"input":       map[string]any{},
		"output":      map[string]any{},
	}
	if t.Task.Prompt != nil {
		data["input"] = map[string]any{"prompt": *t.Task.Prompt}
	}
	if t.Status.State == ext.TaskStatusStateSucceeded {
		results := resultAssets(t)
		if len(results) == 0 {
			return ClientAnswer{}, &clientError{key: c.key, msg: "a succeeded task has no result file"}
		}
		output := map[string]any{"model": contentURL(links, results[0].index)}
		if image := previewURL(links, results[0].index); image != "" {
			output["rendered_image"] = image
		}
		data["output"] = output
	}
	return jsonAnswer(http.StatusOK, map[string]any{"code": 0, "data": data})
}

// EncodeCallback encodes callback into wire format.
func (c tripoClient) EncodeCallback(composite.MediaTask, ClientLinks) (ClientCallbackMessage, error) {
	return ClientCallbackMessage{}, ErrUnsupported
}

func tripoStatus(s ext.TaskStatusState) string {
	switch s {
	case ext.TaskStatusStateQueued:
		return "queued"
	case ext.TaskStatusStateSucceeded:
		return "success"
	case ext.TaskStatusStateFailed:
		return "failed"
	case ext.TaskStatusStateCancelled:
		return "cancelled"
	case ext.TaskStatusStateExpired:
		return "expired"
	}
	return "running"
}

type meshyClient struct {
	clientEndpoint

	taskType string
}

// ClientTaskID handles client task ID.
func (c meshyClient) ClientTaskID(publicID, _ string) string { return publicID }

// EncodeTask encodes task into wire format.
func (c meshyClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	switch role {
	case AnswerSubmit:
		return jsonAnswer(http.StatusAccepted, map[string]any{"result": links.TaskID})
	case AnswerGet:
	default:
		return ClientAnswer{}, ErrUnsupported
	}
	obj := map[string]any{
		"id":            links.TaskID,
		"type":          c.taskType,
		"status":        meshyStatus(t.Status.State),
		"progress":      progressPercent(t),
		"model_urls":    map[string]any{},
		"thumbnail_url": "",
		"texture_urls":  []any{},
		"task_error":    nil,
		"created_at":    unixMillis(t.Task.CreatedAt),
		"started_at":    unixMillis(t.Task.CreatedAt),
		"finished_at":   unixMillis(t.Task.CompletedAt),
	}
	if t.Task.Prompt != nil {
		obj["prompt"] = *t.Task.Prompt
	}
	switch {
	case t.Status.State == ext.TaskStatusStateSucceeded:
		results := resultAssets(t)
		if len(results) == 0 {
			return ClientAnswer{}, &clientError{key: c.key, msg: "a succeeded task has no result file"}
		}
		urls := map[string]any{}
		lowURLs := map[string]string{}
		var lowThumbnail *string
		for _, r := range results {
			if r.asset.Role == ext.MediaAssetRoleImage {
				switch textOf(r.asset.Quality) {
				case "low_poly":
					lowThumbnail = text(contentURL(links, r.index))
				case "depth_map":
					if c.taskType == "image-to-3d" {
						obj["depth_map_url"] = contentURL(links, r.index)
					}
				}
			}
			if r.asset.Role != ext.MediaAssetRoleMesh && r.asset.Role != ext.MediaAssetRoleRiggedMesh {
				continue
			}
			format := meshFormatOf(r.asset)
			if textOf(r.asset.Quality) == "low_poly" {
				lowURLs[format] = contentURL(links, r.index)
				continue
			}
			if c.taskType == "image-to-3d" && r.asset.FaceCount != nil {
				obj["target_polycount"] = *r.asset.FaceCount
			}
			if _, seen := urls[format]; !seen {
				urls[format] = contentURL(links, r.index)
			}
		}
		if len(lowURLs) > 0 {
			obj["low_poly"] = map[string]any{"id": nil, "status": "SUCCEEDED", "model_urls": lowURLs, "thumbnail_url": lowThumbnail, "task_error": nil}
		} else if t.LowPolyFailed {
			obj["low_poly"] = map[string]any{"id": nil, "status": "FAILED", "model_urls": nil, "thumbnail_url": nil, "task_error": map[string]string{"message": "The low-poly model could not be generated."}}
		}
		obj["model_urls"] = urls
		obj["thumbnail_url"] = firstPreview(t, links)
	case failedState(t.Status.State):
		obj["task_error"] = map[string]any{"message": errorMessage(t)}
	}
	return jsonAnswer(http.StatusOK, obj)
}

// EncodeCallback encodes callback into wire format.
func (c meshyClient) EncodeCallback(composite.MediaTask, ClientLinks) (ClientCallbackMessage, error) {
	return ClientCallbackMessage{}, ErrUnsupported
}

func meshyStatus(s ext.TaskStatusState) string {
	switch s {
	case ext.TaskStatusStateQueued:
		return "PENDING"
	case ext.TaskStatusStateSucceeded:
		return "SUCCEEDED"
	case ext.TaskStatusStateFailed, ext.TaskStatusStateExpired:
		return "FAILED"
	case ext.TaskStatusStateCancelled:
		return "CANCELED"
	}
	return "IN_PROGRESS"
}
