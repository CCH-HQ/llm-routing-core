// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"net/http"
	"strconv"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func init() {
	RegisterClient(klingVideoClient{clientEndpoint{"kling.video.generate"}})
	RegisterClient(klingVideoClient{clientEndpoint{"kling.video.generate~image2video"}})
}

type klingVideoClient struct{ clientEndpoint }

// ClientTaskID handles client task ID.
func (c klingVideoClient) ClientTaskID(publicID, _ string) string { return publicID }

// EncodeTask encodes task into wire format.
func (c klingVideoClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	if role != AnswerSubmit && role != AnswerGet {
		return ClientAnswer{}, ErrUnsupported
	}
	data, err := c.data(t, links)
	if err != nil {
		return ClientAnswer{}, err
	}
	return jsonAnswer(http.StatusOK, map[string]any{"code": 0, "message": "SUCCEED", "request_id": links.TaskID, "data": data})
}

// EncodeCallback encodes callback into wire format.
func (c klingVideoClient) EncodeCallback(t composite.MediaTask, links ClientLinks) (ClientCallbackMessage, error) {
	if !terminalState(t.Status.State) {
		return ClientCallbackMessage{}, errNotTerminal
	}
	if err := requireTaskID(c.key, links); err != nil {
		return ClientCallbackMessage{}, err
	}
	data, err := c.data(t, links)
	if err != nil {
		return ClientCallbackMessage{}, err
	}
	return jsonCallback("", false, data)
}

func (c klingVideoClient) data(t composite.MediaTask, links ClientLinks) (map[string]any, error) {
	updated := t.Task.CompletedAt
	if updated == nil {
		updated = t.Task.CreatedAt
	}
	data := map[string]any{
		"task_id":         links.TaskID,
		"task_status":     klingStatus(t.Status.State),
		"task_status_msg": "",
		"task_info":       map[string]any{},
		"created_at":      unixMillis(t.Task.CreatedAt),
		"updated_at":      unixMillis(updated),
	}
	switch {
	case t.Status.State == ext.TaskStatusStateSucceeded:
		results := resultAssets(t)
		if len(results) == 0 {
			return nil, &clientError{key: c.key, msg: "a succeeded task has no result file"}
		}
		videos := make([]any, 0, len(results))
		for _, r := range results {
			video := map[string]any{"id": links.TaskID + "-" + strconv.Itoa(r.index), "url": contentURL(links, r.index)}
			millis := videoMillis(t)
			if r.asset.DurationMillis != nil {
				millis = *r.asset.DurationMillis
			}
			if s := wholeSeconds(millis); s > 0 {
				video["duration"] = strconv.FormatInt(s, 10)
			}
			videos = append(videos, video)
		}
		data["task_result"] = map[string]any{"videos": videos}
	case failedState(t.Status.State):
		data["task_status_msg"] = errorMessage(t)
	}
	return data, nil
}

func klingStatus(s ext.TaskStatusState) string {
	switch s {
	case ext.TaskStatusStateQueued:
		return "submitted"
	case ext.TaskStatusStateSucceeded:
		return "succeed"
	case ext.TaskStatusStateFailed, ext.TaskStatusStateCancelled, ext.TaskStatusStateExpired:
		return "failed"
	}
	return "processing"
}
