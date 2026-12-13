// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"net/http"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
)

func init() {
	RegisterClient(arkVideoClient{clientEndpoint{"ark.video.generate"}})
}

type arkVideoClient struct{ clientEndpoint }

// ClientTaskID handles client task ID.
func (c arkVideoClient) ClientTaskID(publicID, _ string) string { return publicID }

// EncodeTask encodes task into wire format.
func (c arkVideoClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	switch role {
	case AnswerSubmit:
		return jsonAnswer(http.StatusOK, map[string]any{"id": links.TaskID})
	case AnswerCancel:
		return jsonAnswer(http.StatusOK, map[string]any{})
	case AnswerGet:
		obj, err := c.task(t, links)
		if err != nil {
			return ClientAnswer{}, err
		}
		return jsonAnswer(http.StatusOK, obj)
	}
	return ClientAnswer{}, ErrUnsupported
}

// EncodeCallback encodes callback into wire format.
func (c arkVideoClient) EncodeCallback(t composite.MediaTask, links ClientLinks) (ClientCallbackMessage, error) {
	if !terminalState(t.Status.State) {
		return ClientCallbackMessage{}, errNotTerminal
	}
	if err := requireTaskID(c.key, links); err != nil {
		return ClientCallbackMessage{}, err
	}
	obj, err := c.task(t, links)
	if err != nil {
		return ClientCallbackMessage{}, err
	}
	return jsonCallback("", false, obj)
}

func (c arkVideoClient) task(t composite.MediaTask, links ClientLinks) (map[string]any, error) {
	updated := t.Task.CompletedAt
	if updated == nil {
		updated = t.Task.CreatedAt
	}
	obj := map[string]any{
		"id":         links.TaskID,
		"model":      textOf(t.Task.Model),
		"status":     arkStatus(t.Status.State),
		"error":      nil,
		"created_at": unixSeconds(t.Task.CreatedAt),
		"updated_at": unixSeconds(updated),
	}
	if w, h := videoSize(t); w > 0 {
		obj["resolution"] = mediashape.Tier(w, h)
		obj["ratio"] = mediashape.AspectOf(w, h)
	}
	if s := wholeSeconds(videoMillis(t)); s > 0 {
		obj["duration"] = s
	}
	switch t.Status.State {
	case ext.TaskStatusStateSucceeded:
		results := resultAssets(t)
		if len(results) == 0 {
			return nil, &clientError{key: c.key, msg: "a succeeded task has no result file"}
		}
		obj["content"] = map[string]any{"video_url": contentURL(links, results[0].index)}
	case ext.TaskStatusStateFailed, ext.TaskStatusStateExpired:
		obj["error"] = map[string]any{"code": "InternalServiceError", "message": errorMessage(t)}
	}
	return obj, nil
}

func arkStatus(s ext.TaskStatusState) string {
	switch s {
	case ext.TaskStatusStateQueued:
		return "queued"
	case ext.TaskStatusStateSucceeded:
		return "succeeded"
	case ext.TaskStatusStateFailed:
		return "failed"
	case ext.TaskStatusStateCancelled:
		return "cancelled"
	case ext.TaskStatusStateExpired:
		return "expired"
	}
	return "running"
}
