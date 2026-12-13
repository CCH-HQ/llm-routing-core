// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"math"
	"net/http"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func init() {
	RegisterClient(xaiVideoClient{clientEndpoint{"xai.video.generate"}})
}

type xaiVideoClient struct{ clientEndpoint }

// ClientTaskID handles client task ID.
func (c xaiVideoClient) ClientTaskID(publicID, _ string) string { return publicID }

// EncodeTask encodes task into wire format.
func (c xaiVideoClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	switch role {
	case AnswerSubmit:
		return jsonAnswer(http.StatusOK, map[string]any{"request_id": links.TaskID})
	case AnswerGet:
	default:
		return ClientAnswer{}, ErrUnsupported
	}
	obj := map[string]any{}
	switch t.Status.State {
	case ext.TaskStatusStateSucceeded:
		results := resultAssets(t)
		if len(results) == 0 {
			return ClientAnswer{}, &clientError{key: c.key, msg: "a succeeded task has no result file"}
		}
		obj["status"] = "done"
		obj["progress"] = 100
		obj["model"] = textOf(t.Task.Model)
		obj["video"] = map[string]any{
			"url":                contentURL(links, results[0].index),
			"duration":           wholeSeconds(videoMillis(t)),
			"respect_moderation": true,
		}
		ticks := int64(0)
		if v, ok := floatParam(t.Params, "cost_in_usd_ticks"); ok && v >= 0 {
			ticks = int64(math.Round(v))
		}
		obj["usage"] = map[string]any{"cost_in_usd_ticks": ticks}
	case ext.TaskStatusStateExpired:
		obj["status"] = "expired"
	case ext.TaskStatusStateFailed, ext.TaskStatusStateCancelled:
		obj["status"] = "failed"
		obj["error"] = map[string]any{"code": xaiVideoErrorCode(t), "message": errorMessage(t)}
	default:

		obj["status"] = "pending"
		obj["progress"] = progressPercent(t)
		obj["model"] = textOf(t.Task.Model)
		return jsonAnswer(http.StatusAccepted, obj)
	}
	return jsonAnswer(http.StatusOK, obj)
}

// EncodeCallback encodes callback into wire format.
func (c xaiVideoClient) EncodeCallback(composite.MediaTask, ClientLinks) (ClientCallbackMessage, error) {
	return ClientCallbackMessage{}, ErrUnsupported
}

func xaiVideoErrorCode(t composite.MediaTask) string {
	if t.Status.State == ext.TaskStatusStateCancelled {
		return "aborted"
	}
	if t.Status.FailureClass == nil {
		return "internal_error"
	}
	switch *t.Status.FailureClass {
	case ext.TaskStatusFailureClassContentRejected, ext.TaskStatusFailureClassInvalidRequest:
		return "invalid_argument"
	case ext.TaskStatusFailureClassUpstreamQuota:
		return "resource_exhausted"
	case ext.TaskStatusFailureClassUpstreamTimeout:
		return "deadline_exceeded"
	case ext.TaskStatusFailureClassCancelled:
		return "aborted"
	case ext.TaskStatusFailureClassUpstreamExpired:
		return "not_found"
	default:
		return "internal_error"
	}
}
