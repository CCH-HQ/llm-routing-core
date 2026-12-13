// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
)

func init() {
	for _, key := range openAIVideoSubmitEndpoints {
		RegisterClient(openAIVideoClient{clientEndpoint{key}})
	}
}

type openAIVideoClient struct{ clientEndpoint }

// ClientTaskID handles client task ID.
func (c openAIVideoClient) ClientTaskID(publicID, _ string) string {
	return "video_" + publicID
}

// EncodeTask encodes task into wire format.
func (c openAIVideoClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	switch role {
	case AnswerSubmit, AnswerGet:
		return jsonAnswer(http.StatusOK, openAIVideoObject(t, links))
	case AnswerDelete:
		return jsonAnswer(http.StatusOK, map[string]any{"id": links.TaskID, "object": "video.deleted", "deleted": true})
	}
	return ClientAnswer{}, ErrUnsupported
}

// EncodeCallback encodes callback into wire format.
func (c openAIVideoClient) EncodeCallback(t composite.MediaTask, links ClientLinks) (ClientCallbackMessage, error) {
	if !terminalState(t.Status.State) {
		return ClientCallbackMessage{}, errNotTerminal
	}
	if err := requireTaskID(c.key, links); err != nil {
		return ClientCallbackMessage{}, err
	}
	if t.Task.CompletedAt == nil {
		return ClientCallbackMessage{}, &clientError{key: c.key, msg: "a terminal task has no completion time"}
	}
	event := "video.completed"
	if failedState(t.Status.State) {
		event = "video.failed"
	}
	return jsonCallback(event, true, map[string]any{
		"id":         "evt_" + strings.TrimPrefix(textOf(t.Task.TaskID), "cchp_"),
		"object":     "event",
		"created_at": t.Task.CompletedAt.Unix(),
		"type":       event,
		"data":       map[string]any{"id": links.TaskID},
	})
}

func openAIVideoObject(t composite.MediaTask, links ClientLinks) map[string]any {
	obj := map[string]any{
		"id":                    links.TaskID,
		"object":                "video",
		"status":                openAIVideoStatus(t.Status.State),
		"progress":              progressPercent(t),
		"model":                 textOf(t.Task.Model),
		"created_at":            unixSeconds(t.Task.CreatedAt),
		"completed_at":          nullableUnix(t.Task.CompletedAt),
		"expires_at":            nullableUnix(t.Task.FilesExpireAt),
		"remixed_from_video_id": nil,
		"error":                 nil,
	}
	if t.Task.Prompt != nil {
		obj["prompt"] = *t.Task.Prompt
	} else {
		obj["prompt"] = nil
	}
	if s := wholeSeconds(videoMillis(t)); s > 0 {
		obj["seconds"] = strconv.FormatInt(s, 10)
	}
	if w, h := videoSize(t); w > 0 {
		obj["size"] = mediashape.FormatSize(w, h, "x")
	}
	if failedState(t.Status.State) {
		obj["error"] = map[string]any{"code": openAIVideoErrorCode(t.Status.State), "message": errorMessage(t)}
	}
	return obj
}

func openAIVideoStatus(s ext.TaskStatusState) string {
	switch s {
	case ext.TaskStatusStateQueued:
		return "queued"
	case ext.TaskStatusStateSucceeded:
		return "completed"
	case ext.TaskStatusStateFailed, ext.TaskStatusStateCancelled, ext.TaskStatusStateExpired:
		return "failed"
	}
	return "in_progress"
}

func openAIVideoErrorCode(s ext.TaskStatusState) string {
	switch s {
	case ext.TaskStatusStateCancelled:
		return "cancelled"
	case ext.TaskStatusStateExpired:
		return "expired"
	}
	return "video_generation_failed"
}
