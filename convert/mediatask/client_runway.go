// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"net/http"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func init() {
	RegisterClient(runwayVideoClient{clientEndpoint{"runway.video.generate"}})
}

type runwayVideoClient struct{ clientEndpoint }

// ClientTaskID handles client task ID.
func (c runwayVideoClient) ClientTaskID(publicID, _ string) string { return publicID }

// EncodeTask encodes task into wire format.
func (c runwayVideoClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	switch role {
	case AnswerSubmit:
		return jsonAnswer(http.StatusOK, map[string]any{"id": links.TaskID})
	case AnswerCancel:
		return emptyAnswer(http.StatusNoContent), nil
	case AnswerGet:
	default:
		return ClientAnswer{}, ErrUnsupported
	}
	obj := map[string]any{
		"id":        links.TaskID,
		"status":    runwayStatus(t.Status.State),
		"createdAt": rfc3339Of(t.Task.CreatedAt),
	}
	switch t.Status.State {
	case ext.TaskStatusStateSucceeded:
		results := resultAssets(t)
		if len(results) == 0 {
			return ClientAnswer{}, &clientError{key: c.key, msg: "a succeeded task has no result file"}
		}
		output := make([]string, 0, len(results))
		for _, r := range results {
			output = append(output, contentURL(links, r.index))
		}
		obj["output"] = output
	case ext.TaskStatusStateFailed, ext.TaskStatusStateExpired:
		obj["failure"] = errorMessage(t)
		obj["failureCode"] = "INTERNAL"
	case ext.TaskStatusStateRunning:
		obj["progress"] = float64(progressPercent(t)) / 100
	}
	return jsonAnswer(http.StatusOK, obj)
}

// EncodeCallback encodes callback into wire format.
func (c runwayVideoClient) EncodeCallback(composite.MediaTask, ClientLinks) (ClientCallbackMessage, error) {
	return ClientCallbackMessage{}, ErrUnsupported
}

func runwayStatus(s ext.TaskStatusState) string {
	switch s {
	case ext.TaskStatusStateQueued:
		return "PENDING"
	case ext.TaskStatusStateSucceeded:
		return "SUCCEEDED"
	case ext.TaskStatusStateFailed, ext.TaskStatusStateExpired:
		return "FAILED"
	case ext.TaskStatusStateCancelled:
		return "CANCELLED"
	}
	return "RUNNING"
}
