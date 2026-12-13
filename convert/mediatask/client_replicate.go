// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"net/http"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func init() {
	RegisterClient(replicateClient{clientEndpoint{"replicate.video.generate"}})
	RegisterClient(replicateClient{clientEndpoint{"replicate.model3d.generate"}})
}

type replicateClient struct{ clientEndpoint }

// ClientTaskID handles client task ID.
func (c replicateClient) ClientTaskID(publicID, _ string) string { return publicID }

// EncodeTask encodes task into wire format.
func (c replicateClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	status := http.StatusOK
	switch role {
	case AnswerSubmit:
		status = http.StatusCreated
	case AnswerGet, AnswerCancel:
	default:
		return ClientAnswer{}, ErrUnsupported
	}
	obj, err := c.prediction(t, links)
	if err != nil {
		return ClientAnswer{}, err
	}
	return jsonAnswer(status, obj)
}

// EncodeCallback encodes callback into wire format.
func (c replicateClient) EncodeCallback(t composite.MediaTask, links ClientLinks) (ClientCallbackMessage, error) {
	if !terminalState(t.Status.State) {
		return ClientCallbackMessage{}, errNotTerminal
	}
	if err := requireTaskID(c.key, links); err != nil {
		return ClientCallbackMessage{}, err
	}
	obj, err := c.prediction(t, links)
	if err != nil {
		return ClientCallbackMessage{}, err
	}
	return jsonCallback("", true, obj)
}

func (c replicateClient) prediction(t composite.MediaTask, links ClientLinks) (map[string]any, error) {
	input := map[string]any{}
	if t.Task.Prompt != nil {
		input["prompt"] = *t.Task.Prompt
	}
	urls := map[string]any{}
	if base := gatewayBase(links); base != "" {
		urls["get"] = base + "/v1/predictions/" + links.TaskID
		urls["cancel"] = base + "/v1/predictions/" + links.TaskID + "/cancel"
	}
	obj := map[string]any{
		"id":           links.TaskID,
		"model":        textOf(t.Task.Model),
		"version":      "hidden",
		"input":        input,
		"logs":         "",
		"output":       nil,
		"data_removed": false,
		"error":        nil,
		"status":       replicateStatus(t.Status.State),
		"created_at":   rfc3339Of(t.Task.CreatedAt),
		"urls":         urls,
		"metrics":      map[string]any{},
	}
	if t.Task.CompletedAt != nil {
		obj["completed_at"] = rfc3339Of(t.Task.CompletedAt)
	}
	switch t.Status.State {
	case ext.TaskStatusStateSucceeded:
		results := resultAssets(t)
		switch len(results) {
		case 0:
			return nil, &clientError{key: c.key, msg: "a succeeded task has no result file"}
		case 1:
			obj["output"] = contentURL(links, results[0].index)
		default:
			output := make([]string, 0, len(results))
			for _, r := range results {
				output = append(output, contentURL(links, r.index))
			}
			obj["output"] = output
		}
	case ext.TaskStatusStateFailed, ext.TaskStatusStateExpired:
		obj["error"] = errorMessage(t)
	}
	return obj, nil
}

func replicateStatus(s ext.TaskStatusState) string {
	switch s {
	case ext.TaskStatusStateQueued:
		return "starting"
	case ext.TaskStatusStateSucceeded:
		return "succeeded"
	case ext.TaskStatusStateFailed:
		return "failed"
	case ext.TaskStatusStateCancelled:
		return "canceled"
	case ext.TaskStatusStateExpired:
		return "aborted"
	}
	return "processing"
}
