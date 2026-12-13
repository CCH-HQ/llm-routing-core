// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"net/http"
	"strconv"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
)

func init() {
	RegisterClient(lumaVideoClient{clientEndpoint{"luma.video.generate"}})
}

type lumaVideoClient struct{ clientEndpoint }

// ClientTaskID handles client task ID.
func (c lumaVideoClient) ClientTaskID(publicID, _ string) string { return publicID }

// EncodeTask encodes task into wire format.
func (c lumaVideoClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	switch role {
	case AnswerSubmit, AnswerGet:
		obj, err := c.generation(t, links)
		if err != nil {
			return ClientAnswer{}, err
		}
		status := http.StatusOK
		if role == AnswerSubmit {
			status = http.StatusCreated
		}
		return jsonAnswer(status, obj)
	case AnswerDelete:
		return emptyAnswer(http.StatusNoContent), nil
	}
	return ClientAnswer{}, ErrUnsupported
}

// EncodeCallback encodes callback into wire format.
func (c lumaVideoClient) EncodeCallback(t composite.MediaTask, links ClientLinks) (ClientCallbackMessage, error) {
	if !terminalState(t.Status.State) {
		return ClientCallbackMessage{}, errNotTerminal
	}
	if err := requireTaskID(c.key, links); err != nil {
		return ClientCallbackMessage{}, err
	}
	obj, err := c.generation(t, links)
	if err != nil {
		return ClientCallbackMessage{}, err
	}
	return jsonCallback("", false, obj)
}

func (c lumaVideoClient) generation(t composite.MediaTask, links ClientLinks) (map[string]any, error) {
	request := map[string]any{"generation_type": "video"}
	if t.Task.Prompt != nil {
		request["prompt"] = *t.Task.Prompt
	}
	if t.Task.Model != nil {
		request["model"] = *t.Task.Model
	}
	if w, h := videoSize(t); w > 0 {
		request["resolution"] = mediashape.Tier(w, h)
		request["aspect_ratio"] = mediashape.AspectOf(w, h)
	}
	if s := wholeSeconds(videoMillis(t)); s > 0 {
		request["duration"] = formatLumaDuration(s)
	}
	obj := map[string]any{
		"id":              links.TaskID,
		"generation_type": "video",
		"state":           lumaState(t.Status.State),
		"failure_reason":  nil,
		"created_at":      rfc3339Of(t.Task.CreatedAt),
		"assets":          nil,
		"model":           textOf(t.Task.Model),
		"request":         request,
	}
	switch {
	case t.Status.State == ext.TaskStatusStateSucceeded:
		results := resultAssets(t)
		if len(results) == 0 {
			return nil, &clientError{key: c.key, msg: "a succeeded task has no result file"}
		}
		assets := map[string]any{"video": contentURL(links, results[0].index)}
		if image := previewURL(links, results[0].index); image != "" {
			assets["image"] = image
		}
		obj["assets"] = assets
	case failedState(t.Status.State):
		obj["failure_reason"] = errorMessage(t)
	}
	return obj, nil
}

func formatLumaDuration(seconds int64) string {
	return strconv.FormatInt(seconds, 10) + "s"
}

func lumaState(s ext.TaskStatusState) string {
	switch s {
	case ext.TaskStatusStateQueued:
		return "queued"
	case ext.TaskStatusStateSucceeded:
		return "completed"
	case ext.TaskStatusStateFailed, ext.TaskStatusStateCancelled, ext.TaskStatusStateExpired:
		return "failed"
	}
	return "dreaming"
}
