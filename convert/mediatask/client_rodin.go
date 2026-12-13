// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"net/http"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func init() {
	RegisterClient(rodinClient{clientEndpoint{"rodin.model3d.generate"}})
}

type rodinClient struct{ clientEndpoint }

// ClientTaskID handles client task ID.
func (c rodinClient) ClientTaskID(publicID, _ string) string { return publicID }

// EncodeCallback encodes callback into wire format.
func (c rodinClient) EncodeCallback(composite.MediaTask, ClientLinks) (ClientCallbackMessage, error) {
	return ClientCallbackMessage{}, ErrUnsupported
}

// EncodeTask encodes task into wire format.
func (c rodinClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	switch role {
	case AnswerSubmit:
		return jsonAnswer(http.StatusCreated, map[string]any{
			"message":  "Submitted.",
			"consumed": 0,
			"uuid":     links.TaskID,
			"jobs": map[string]any{
				"uuids":            []string{links.TaskID},
				"subscription_key": links.TaskID,
			},
		})
	case AnswerGet:
		obj := map[string]any{
			"uuid": links.TaskID,
			"jobs": []map[string]any{{
				"uuid":   links.TaskID,
				"status": rodinStatus(t.Status.State),
			}},
		}
		if failedState(t.Status.State) {
			obj["error"] = errorMessage(t)
		}
		if t.Status.State == ext.TaskStatusStateSucceeded {
			list, err := c.fileList(t, links)
			if err != nil {
				return ClientAnswer{}, err
			}
			obj["list"] = list
		}
		return jsonAnswer(http.StatusCreated, obj)
	case AnswerContent:
		if t.Status.State != ext.TaskStatusStateSucceeded {
			return ClientAnswer{}, &clientError{key: c.key, msg: "the task has no result file to download"}
		}
		list, err := c.fileList(t, links)
		if err != nil {
			return ClientAnswer{}, err
		}
		return jsonAnswer(http.StatusCreated, map[string]any{
			"list": list,
		})
	}
	return ClientAnswer{}, ErrUnsupported
}

func (c rodinClient) fileList(t composite.MediaTask, links ClientLinks) ([]map[string]any, error) {
	results := resultAssets(t)
	if len(results) == 0 {
		return nil, &clientError{key: c.key, msg: "a succeeded task has no result file"}
	}
	list := make([]map[string]any, 0, len(results)+1)
	for _, r := range results {
		list = append(list, map[string]any{
			"name": fileNameOf(textOf(t.Task.TaskID), r),
			"url":  contentURL(links, r.index),
		})
	}
	if preview := firstPreview(t, links); preview != "" {
		list = append(list, map[string]any{
			"name": textOf(t.Task.TaskID) + "-preview.png",
			"url":  preview,
		})
	}
	return list, nil
}

func rodinStatus(s ext.TaskStatusState) string {
	switch s {
	case ext.TaskStatusStateQueued:
		return "Waiting"
	case ext.TaskStatusStateSucceeded:
		return "Done"
	case ext.TaskStatusStateFailed, ext.TaskStatusStateCancelled, ext.TaskStatusStateExpired:
		return "Failed"
	}
	return "Generating"
}
