// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"net/http"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func init() {
	RegisterClient(dashscopeImageClient{clientEndpoint{"dashscope.image.generate~async"}})
	RegisterClient(klingImageClient{clientEndpoint{"kling.image.generate"}})
	RegisterClient(runwayImageClient{clientEndpoint{"runway.image.generate"}})
	RegisterClient(replicateImageClient{clientEndpoint{"replicate.image.generate"}})
	RegisterClient(stabilityImageClient{clientEndpoint{"stability.image.upscale~creative"}})
	for _, key := range []string{"fal.image.generate", "fal.image.generate~app", "fal.image.generate~app4"} {
		RegisterClient(falImageClient{clientEndpoint: clientEndpoint{key}})
	}
}

type dashscopeImageClient struct{ clientEndpoint }

func (c dashscopeImageClient) ClientTaskID(publicID, _ string) string { return publicID }

func (c dashscopeImageClient) EncodeCallback(composite.MediaTask, ClientLinks) (ClientCallbackMessage, error) {
	return ClientCallbackMessage{}, ErrUnsupported
}

func (c dashscopeImageClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	obj := map[string]any{
		"request_id": links.TaskID,
		"output":     map[string]any{"task_id": links.TaskID},
	}
	switch role {
	case AnswerSubmit:
		obj["output"].(map[string]any)["task_status"] = "PENDING"
		return jsonAnswer(http.StatusOK, obj)
	case AnswerCancel:
		return jsonAnswer(http.StatusOK, map[string]any{"request_id": links.TaskID})
	case AnswerGet:
	default:
		return ClientAnswer{}, ErrUnsupported
	}

	output := obj["output"].(map[string]any)
	switch t.Status.State {
	case ext.TaskStatusStateQueued:
		output["task_status"] = "PENDING"
	case ext.TaskStatusStateRunning:
		output["task_status"] = "RUNNING"
	case ext.TaskStatusStateSucceeded:
		output["task_status"] = "SUCCEEDED"
		var results []map[string]any
		for _, r := range resultAssets(t) {
			results = append(results, map[string]any{"url": contentURL(links, r.index)})
		}
		if len(results) == 0 {
			return ClientAnswer{}, &clientError{key: c.key, msg: "a succeeded task has no result"}
		}
		output["results"] = results
	case ext.TaskStatusStateFailed:
		output["task_status"] = "FAILED"
		output["message"] = errorMessage(t)
	case ext.TaskStatusStateCancelled:
		output["task_status"] = "CANCELED"
	case ext.TaskStatusStateExpired:
		output["task_status"] = "UNKNOWN"
	default:
		output["task_status"] = "RUNNING"
	}
	return jsonAnswer(http.StatusOK, obj)
}

type klingImageClient struct{ clientEndpoint }

func (c klingImageClient) ClientTaskID(publicID, _ string) string { return publicID }

func (c klingImageClient) EncodeCallback(composite.MediaTask, ClientLinks) (ClientCallbackMessage, error) {
	return ClientCallbackMessage{}, ErrUnsupported
}

func (c klingImageClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	data := map[string]any{"task_id": links.TaskID}
	switch role {
	case AnswerSubmit:
		data["task_status"] = "submitted"
		return jsonAnswer(http.StatusOK, map[string]any{"code": 0, "message": "", "data": data})
	case AnswerGet:
	default:
		return ClientAnswer{}, ErrUnsupported
	}

	switch t.Status.State {
	case ext.TaskStatusStateQueued:
		data["task_status"] = "submitted"
	case ext.TaskStatusStateRunning:
		data["task_status"] = "processing"
	case ext.TaskStatusStateSucceeded:
		data["task_status"] = "succeed"
		var images []map[string]any
		for i, r := range resultAssets(t) {
			images = append(images, map[string]any{
				"index": i,
				"url":   contentURL(links, r.index),
			})
		}
		if len(images) == 0 {
			return ClientAnswer{}, &clientError{key: c.key, msg: "a succeeded task has no result"}
		}
		data["task_result"] = map[string]any{"images": images}
	case ext.TaskStatusStateFailed, ext.TaskStatusStateCancelled, ext.TaskStatusStateExpired:
		data["task_status"] = "failed"
		data["task_status_msg"] = errorMessage(t)
	default:
		data["task_status"] = "processing"
	}
	return jsonAnswer(http.StatusOK, map[string]any{"code": 0, "message": "", "data": data})
}

type runwayImageClient struct{ clientEndpoint }

func (c runwayImageClient) ClientTaskID(publicID, _ string) string { return publicID }

func (c runwayImageClient) EncodeCallback(composite.MediaTask, ClientLinks) (ClientCallbackMessage, error) {
	return ClientCallbackMessage{}, ErrUnsupported
}

func (c runwayImageClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	obj := map[string]any{"id": links.TaskID}
	switch role {
	case AnswerSubmit:
		obj["status"] = "PENDING"
		return jsonAnswer(http.StatusOK, obj)
	case AnswerGet:
	case AnswerCancel:
		obj["status"] = "CANCELLED"
		return jsonAnswer(http.StatusOK, obj)
	default:
		return ClientAnswer{}, ErrUnsupported
	}

	switch t.Status.State {
	case ext.TaskStatusStateQueued:
		obj["status"] = "PENDING"
	case ext.TaskStatusStateRunning:
		obj["status"] = "RUNNING"
		if t.Status.ProgressPpm != nil {
			obj["progress"] = float64(*t.Status.ProgressPpm) / 1_000_000
		}
	case ext.TaskStatusStateSucceeded:
		obj["status"] = "SUCCEEDED"
		var output []string
		for _, r := range resultAssets(t) {
			output = append(output, contentURL(links, r.index))
		}
		if len(output) == 0 {
			return ClientAnswer{}, &clientError{key: c.key, msg: "a succeeded task has no result"}
		}
		obj["output"] = output
	case ext.TaskStatusStateFailed:
		obj["status"] = "FAILED"
		obj["failure"] = errorMessage(t)
	case ext.TaskStatusStateCancelled:
		obj["status"] = "CANCELLED"
	case ext.TaskStatusStateExpired:
		obj["status"] = "FAILED"
		obj["failure"] = errorMessage(t)
	default:
		obj["status"] = "RUNNING"
	}
	return jsonAnswer(http.StatusOK, obj)
}

type replicateImageClient struct{ clientEndpoint }

func (c replicateImageClient) ClientTaskID(publicID, _ string) string { return publicID }

func (c replicateImageClient) EncodeCallback(t composite.MediaTask, links ClientLinks) (ClientCallbackMessage, error) {
	if !terminalState(t.Status.State) {
		return ClientCallbackMessage{}, errNotTerminal
	}
	if err := requireTaskID(c.key, links); err != nil {
		return ClientCallbackMessage{}, err
	}
	obj := map[string]any{"id": links.TaskID}
	switch t.Status.State {
	case ext.TaskStatusStateSucceeded:
		obj["status"] = "succeeded"
		var output []string
		for _, r := range resultAssets(t) {
			output = append(output, contentURL(links, r.index))
		}
		obj["output"] = output
	case ext.TaskStatusStateFailed, ext.TaskStatusStateExpired:
		obj["status"] = "failed"
		obj["error"] = errorMessage(t)
	case ext.TaskStatusStateCancelled:
		obj["status"] = "canceled"
	}
	if t.Task.CreatedAt != nil {
		obj["created_at"] = t.Task.CreatedAt.Format("2006-01-02T15:04:05.999999Z")
	}
	if t.Task.CompletedAt != nil {
		obj["completed_at"] = t.Task.CompletedAt.Format("2006-01-02T15:04:05.999999Z")
	}
	return jsonCallback("", false, obj)
}

func (c replicateImageClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	obj := map[string]any{"id": links.TaskID}
	switch role {
	case AnswerSubmit, AnswerGet:
	case AnswerCancel:
		obj["status"] = "canceled"
		return jsonAnswer(http.StatusOK, obj)
	default:
		return ClientAnswer{}, ErrUnsupported
	}

	switch t.Status.State {
	case ext.TaskStatusStateQueued:
		obj["status"] = "starting"
	case ext.TaskStatusStateRunning:
		obj["status"] = "processing"
	case ext.TaskStatusStateSucceeded:
		obj["status"] = "succeeded"
		var output []string
		for _, r := range resultAssets(t) {
			output = append(output, contentURL(links, r.index))
		}
		if len(output) == 0 {
			return ClientAnswer{}, &clientError{key: c.key, msg: "a succeeded task has no result"}
		}
		obj["output"] = output
	case ext.TaskStatusStateFailed, ext.TaskStatusStateExpired:
		obj["status"] = "failed"
		obj["error"] = errorMessage(t)
	case ext.TaskStatusStateCancelled:
		obj["status"] = "canceled"
	default:
		obj["status"] = "processing"
	}
	if t.Task.CreatedAt != nil {
		obj["created_at"] = t.Task.CreatedAt.Format("2006-01-02T15:04:05.999999Z")
	}
	if t.Task.CompletedAt != nil {
		obj["completed_at"] = t.Task.CompletedAt.Format("2006-01-02T15:04:05.999999Z")
	}
	return jsonAnswer(http.StatusOK, obj)
}

type stabilityImageClient struct{ clientEndpoint }

func (c stabilityImageClient) ClientTaskID(publicID, _ string) string { return publicID }

func (c stabilityImageClient) EncodeCallback(composite.MediaTask, ClientLinks) (ClientCallbackMessage, error) {
	return ClientCallbackMessage{}, ErrUnsupported
}

func (c stabilityImageClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	switch role {
	case AnswerSubmit:
		return jsonAnswer(http.StatusOK, map[string]any{"id": links.TaskID})
	case AnswerGet:
	default:
		return ClientAnswer{}, ErrUnsupported
	}

	switch t.Status.State {
	case ext.TaskStatusStateQueued, ext.TaskStatusStateRunning:
		return jsonAnswer(http.StatusAccepted, map[string]any{"id": links.TaskID, "status": "in-progress"})
	case ext.TaskStatusStateSucceeded:
		results := resultAssets(t)
		if len(results) == 0 || results[0].asset.Data == "" {
			return ClientAnswer{}, &clientError{key: c.key, msg: "a succeeded task has no inline image data"}
		}
		return jsonAnswer(http.StatusOK, map[string]any{
			"id":            links.TaskID,
			"image":         results[0].asset.Data,
			"finish_reason": "SUCCESS",
		})
	case ext.TaskStatusStateFailed, ext.TaskStatusStateCancelled, ext.TaskStatusStateExpired:
		return jsonAnswer(http.StatusOK, map[string]any{
			"id":     links.TaskID,
			"name":   "processing_failed",
			"errors": []string{errorMessage(t)},
		})
	}
	return jsonAnswer(http.StatusAccepted, map[string]any{"id": links.TaskID, "status": "in-progress"})
}

type falImageClient struct{ clientEndpoint }

func (c falImageClient) ClientTaskID(publicID, _ string) string { return publicID }

func (c falImageClient) EncodeCallback(composite.MediaTask, ClientLinks) (ClientCallbackMessage, error) {
	return ClientCallbackMessage{}, ErrUnsupported
}

func (c falImageClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	prefix := "/" + falClientApp(textOf(t.Task.Model), false) + "/requests/" + links.TaskID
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
			return ClientAnswer{}, &clientError{key: c.key, msg: "a succeeded task has no result"}
		}
		var images []map[string]any
		for _, r := range results {
			img := map[string]any{"url": contentURL(links, r.index)}
			if r.asset.MIMEType != nil && *r.asset.MIMEType != "" {
				img["content_type"] = *r.asset.MIMEType
			}
			if r.asset.Width != nil && *r.asset.Width > 0 {
				img["width"] = *r.asset.Width
			}
			if r.asset.Height != nil && *r.asset.Height > 0 {
				img["height"] = *r.asset.Height
			}
			images = append(images, img)
		}
		obj["images"] = images
	case failedState(t.Status.State):
		obj["error"] = errorMessage(t)
	}
	return jsonAnswer(http.StatusOK, obj)
}
