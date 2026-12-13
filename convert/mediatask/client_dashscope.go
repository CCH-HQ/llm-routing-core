// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"net/http"
	"time"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
)

const dashscopeTimeLayout = "2006-01-02 15:04:05.000"

var dashscopeZone = time.FixedZone("CST", 8*3600)

func init() {
	RegisterClient(dashscopeVideoClient{clientEndpoint{"dashscope.video.generate"}})
	RegisterClient(dashscopeVideoClient{clientEndpoint{"dashscope.video.generate~kf2v"}})
}

type dashscopeVideoClient struct{ clientEndpoint }

// ClientTaskID handles client task ID.
func (c dashscopeVideoClient) ClientTaskID(publicID, _ string) string { return publicID }

// EncodeTask encodes task into wire format.
func (c dashscopeVideoClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	switch role {
	case AnswerSubmit:
		return jsonAnswer(http.StatusOK, map[string]any{
			"request_id": links.TaskID,
			"output":     map[string]any{"task_id": links.TaskID, "task_status": dashscopeStatus(t.Status.State)},
		})
	case AnswerCancel:
		return jsonAnswer(http.StatusOK, map[string]any{"request_id": links.TaskID})
	case AnswerGet:
	default:
		return ClientAnswer{}, ErrUnsupported
	}
	output := map[string]any{"task_id": links.TaskID, "task_status": dashscopeStatus(t.Status.State)}
	if t.Task.CreatedAt != nil {
		output["submit_time"] = t.Task.CreatedAt.In(dashscopeZone).Format(dashscopeTimeLayout)
	}
	if t.Task.CompletedAt != nil {
		output["end_time"] = t.Task.CompletedAt.In(dashscopeZone).Format(dashscopeTimeLayout)
	}
	if t.Task.Prompt != nil {
		output["orig_prompt"] = *t.Task.Prompt
	}
	obj := map[string]any{"request_id": links.TaskID, "output": output}
	switch {
	case t.Status.State == ext.TaskStatusStateSucceeded:
		results := resultAssets(t)
		if len(results) == 0 {
			return ClientAnswer{}, &clientError{key: c.key, msg: "a succeeded task has no result file"}
		}
		output["video_url"] = contentURL(links, results[0].index)
		usage := map[string]any{"video_count": len(results)}
		if s := wholeSeconds(videoMillis(t)); s > 0 {
			usage["video_duration"] = s
		}
		if w, h := videoSize(t); w > 0 {
			usage["video_ratio"] = mediashape.FormatSize(w, h, "*")
		}
		obj["usage"] = usage
	case failedState(t.Status.State):
		output["code"] = dashscopeErrorCode(t.Status.State)
		output["message"] = errorMessage(t)
	}
	return jsonAnswer(http.StatusOK, obj)
}

// EncodeCallback encodes callback into wire format.
func (c dashscopeVideoClient) EncodeCallback(composite.MediaTask, ClientLinks) (ClientCallbackMessage, error) {
	return ClientCallbackMessage{}, ErrUnsupported
}

func dashscopeStatus(s ext.TaskStatusState) string {
	switch s {
	case ext.TaskStatusStateQueued:
		return "PENDING"
	case ext.TaskStatusStateSucceeded:
		return "SUCCEEDED"
	case ext.TaskStatusStateFailed:
		return "FAILED"
	case ext.TaskStatusStateCancelled:
		return "CANCELED"
	case ext.TaskStatusStateExpired:
		return "UNKNOWN"
	}
	return "RUNNING"
}

func dashscopeErrorCode(s ext.TaskStatusState) string {
	switch s {
	case ext.TaskStatusStateCancelled:
		return "TaskCanceled"
	case ext.TaskStatusStateExpired:
		return "TaskExpired"
	}
	return "InternalError"
}
