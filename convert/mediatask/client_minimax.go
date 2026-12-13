// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"encoding/base64"
	"net/http"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func init() {
	RegisterClient(minimaxV1Client{clientEndpoint{"minimax.video.generate"}})
	for _, key := range []string{"minimax.video.generate~v2", "minimax.video.prompt", "minimax.video.remix"} {
		RegisterClient(minimaxV2Client{clientEndpoint{key}})
	}
}

var minimaxOK = map[string]any{"status_code": 0, "status_msg": "success"}

type minimaxV1Client struct{ clientEndpoint }

// ClientTaskID handles client task ID.
func (c minimaxV1Client) ClientTaskID(publicID, _ string) string { return publicID }

// EncodeTask encodes task into wire format.
func (c minimaxV1Client) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	switch role {
	case AnswerSubmit:
		return jsonAnswer(http.StatusOK, map[string]any{"task_id": links.TaskID, "base_resp": minimaxOK})
	case AnswerGet:
		obj := map[string]any{"task_id": links.TaskID, "status": minimaxV1Status(t.Status.State), "file_id": "", "base_resp": minimaxOK}
		if t.Status.State == ext.TaskStatusStateSucceeded {
			obj["file_id"] = links.TaskID
			if w, h := videoSize(t); w > 0 {
				obj["video_width"], obj["video_height"] = w, h
			}
		}
		return jsonAnswer(http.StatusOK, obj)
	case AnswerContent:
		results := resultAssets(t)
		if t.Status.State != ext.TaskStatusStateSucceeded || len(results) == 0 {
			return ClientAnswer{}, &clientError{key: c.key, msg: "the task has no result file to retrieve"}
		}
		file := map[string]any{
			"file_id":      links.TaskID,
			"filename":     fileNameOf(textOf(t.Task.TaskID), results[0]),
			"purpose":      "video_generation",
			"created_at":   unixSeconds(t.Task.CompletedAt),
			"download_url": contentURL(links, results[0].index),
		}
		if results[0].asset.SizeBytes != nil {
			file["bytes"] = *results[0].asset.SizeBytes
		}
		return jsonAnswer(http.StatusOK, map[string]any{"file": file, "base_resp": minimaxOK})
	}
	return ClientAnswer{}, ErrUnsupported
}

// EncodeCallback encodes callback into wire format.
func (c minimaxV1Client) EncodeCallback(t composite.MediaTask, links ClientLinks) (ClientCallbackMessage, error) {
	if !terminalState(t.Status.State) {
		return ClientCallbackMessage{}, errNotTerminal
	}
	if err := requireTaskID(c.key, links); err != nil {
		return ClientCallbackMessage{}, err
	}
	body := map[string]any{"task_id": links.TaskID, "status": "success", "file_id": links.TaskID, "base_resp": minimaxOK}
	if failedState(t.Status.State) {
		body["status"], body["file_id"] = "failed", ""
		body["base_resp"] = map[string]any{"status_code": 1000, "status_msg": errorMessage(t)}
	}
	return jsonCallback("", false, body)
}

func minimaxV1Status(s ext.TaskStatusState) string {
	switch s {
	case ext.TaskStatusStateQueued:
		return "Queueing"
	case ext.TaskStatusStateSucceeded:
		return "Success"
	case ext.TaskStatusStateFailed, ext.TaskStatusStateCancelled, ext.TaskStatusStateExpired:
		return "Fail"
	}
	return "Processing"
}

type minimaxV2Client struct{ clientEndpoint }

// ClientTaskID handles client task ID.
func (c minimaxV2Client) ClientTaskID(publicID, _ string) string { return publicID }

// EncodeTask encodes task into wire format.
func (c minimaxV2Client) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	switch role {
	case AnswerSubmit:
		return jsonAnswer(http.StatusOK, map[string]any{"task_id": links.TaskID})
	case AnswerGet:
		task, err := c.task(t, links)
		if err != nil {
			return ClientAnswer{}, err
		}
		return jsonAnswer(http.StatusOK, map[string]any{"task": task})
	case AnswerCancel:
		return jsonAnswer(http.StatusOK, map[string]any{"task_id": links.TaskID, "action": "cancelled", "status": "cancelled"})
	}
	return ClientAnswer{}, ErrUnsupported
}

// EncodeCallback encodes callback into wire format.
func (c minimaxV2Client) EncodeCallback(t composite.MediaTask, links ClientLinks) (ClientCallbackMessage, error) {
	if !terminalState(t.Status.State) {
		return ClientCallbackMessage{}, errNotTerminal
	}
	if err := requireTaskID(c.key, links); err != nil {
		return ClientCallbackMessage{}, err
	}
	task, err := c.task(t, links)
	if err != nil {
		return ClientCallbackMessage{}, err
	}
	return jsonCallback("", false, map[string]any{"task": task})
}

func (c minimaxV2Client) task(t composite.MediaTask, links ClientLinks) (map[string]any, error) {
	updated := t.Task.CompletedAt
	if updated == nil {
		updated = t.Task.CreatedAt
	}
	operation := textOf(t.Task.Operation)
	modality := "video"
	if operation == "video.prompt" {
		modality = "text"
	}
	task := map[string]any{
		"id":         links.TaskID,
		"model":      textOf(t.Task.Model),
		"status":     minimaxV2Status(t.Status.State),
		"created_at": unixSeconds(t.Task.CreatedAt),
		"updated_at": unixSeconds(updated),
		"ratio":      "",
		"task_type":  v2TaskType(operation),
		"modality":   modality,
	}
	if w, h := videoSize(t); w > 0 {
		task["resolution"] = upperTier(w, h)
	}
	if s := wholeSeconds(videoMillis(t)); s > 0 {
		task["duration"] = s
	}
	switch t.Status.State {
	case ext.TaskStatusStateSucceeded:
		if operation == "video.prompt" {
			prompt, err := c.prompt(t)
			if err != nil {
				return nil, err
			}
			task["content"] = map[string]any{"prompt": prompt}
			break
		}
		results := resultAssets(t)
		if len(results) == 0 {
			return nil, &clientError{key: c.key, msg: "a succeeded task has no result file"}
		}
		task["content"] = map[string]any{"url": contentURL(links, results[0].index)}
	case ext.TaskStatusStateFailed, ext.TaskStatusStateExpired:
		task["error"] = map[string]any{"code": "internal_error", "message": errorMessage(t)}
	}
	return task, nil
}

func (c minimaxV2Client) prompt(t composite.MediaTask) (string, error) {
	for _, a := range t.Assets {
		if a.Role != ext.MediaAssetRoleText || a.Data == "" {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(a.Data)
		if err != nil {
			return "", &clientError{key: c.key, msg: "the text result is not base64: " + err.Error()}
		}
		return string(raw), nil
	}
	return "", &clientError{key: c.key, msg: "a succeeded context task has no text result"}
}

func minimaxV2Status(s ext.TaskStatusState) string {
	switch s {
	case ext.TaskStatusStateQueued:
		return "queued"
	case ext.TaskStatusStateSucceeded:
		return "succeeded"
	case ext.TaskStatusStateFailed, ext.TaskStatusStateExpired:
		return "failed"
	case ext.TaskStatusStateCancelled:
		return "cancelled"
	}
	return "running"
}
