// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"net/http"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

const (
	geminiVideoResponseType = "type.googleapis.com/google.ai.generativelanguage.v1beta.PredictLongRunningResponse"
	vertexVideoResponseType = "type.googleapis.com/cloud.ai.large_models.vision.GenerateVideoResponse"
)

func init() {
	RegisterClient(geminiVeoClient{clientEndpoint{"google.video.generate"}})
	RegisterClient(vertexVeoClient{clientEndpoint{"google.video.generate~vertex"}})
}

type geminiVeoClient struct{ clientEndpoint }

// ClientTaskID handles client task ID.
func (c geminiVeoClient) ClientTaskID(publicID, model string) string {
	return "models/" + strings.TrimPrefix(model, "models/") + "/operations/" + publicID
}

// EncodeTask encodes task into wire format.
func (c geminiVeoClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	if role != AnswerSubmit && role != AnswerGet {
		return ClientAnswer{}, ErrUnsupported
	}
	var samples []any
	for _, r := range resultAssets(t) {
		samples = append(samples, map[string]any{"video": map[string]any{"uri": contentURL(links, r.index)}})
	}
	return jsonAnswer(http.StatusOK, operationObject(t, links, map[string]any{
		"@type":                 geminiVideoResponseType,
		"generateVideoResponse": map[string]any{"generatedSamples": samples},
	}))
}

// EncodeCallback encodes callback into wire format.
func (c geminiVeoClient) EncodeCallback(t composite.MediaTask, links ClientLinks) (ClientCallbackMessage, error) {
	if !terminalState(t.Status.State) {
		return ClientCallbackMessage{}, errNotTerminal
	}
	if err := requireTaskID(c.key, links); err != nil {
		return ClientCallbackMessage{}, err
	}
	if t.Task.CompletedAt == nil {
		return ClientCallbackMessage{}, &clientError{key: c.key, msg: "a terminal task has no completion time"}
	}
	timestamp := rfc3339Of(t.Task.CompletedAt)
	if failedState(t.Status.State) {
		code := googleRPCStatus(t.Status.State)
		return jsonCallback("video.failed", true, map[string]any{
			"type": "video.failed", "version": "v1", "timestamp": timestamp,
			"data": map[string]any{"id": links.TaskID, "error_code": code.status, "error_message": errorMessage(t)},
		})
	}
	results := resultAssets(t)
	if len(results) == 0 {
		return ClientCallbackMessage{}, &clientError{key: c.key, msg: "a succeeded task has no result file"}
	}
	return jsonCallback("video.generated", true, map[string]any{
		"type": "video.generated", "version": "v1", "timestamp": timestamp,
		"data": map[string]any{
			"id":              links.TaskID,
			"output_file_uri": contentURL(links, results[0].index),
			"file_name":       fileNameOf(textOf(t.Task.TaskID), results[0]),
		},
	})
}

type vertexVeoClient struct{ clientEndpoint }

// ClientTaskID handles client task ID.
func (c vertexVeoClient) ClientTaskID(publicID, model string) string {
	if strings.HasPrefix(model, "projects/") {
		return strings.TrimSuffix(model, "/") + "/operations/" + publicID
	}
	model = strings.TrimPrefix(model, "publishers/google/models/")
	return "projects/-/locations/-/publishers/google/models/" + model + "/operations/" + publicID
}

// EncodeTask encodes task into wire format.
func (c vertexVeoClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	if role != AnswerSubmit && role != AnswerGet {
		return ClientAnswer{}, ErrUnsupported
	}
	var videos []any
	for _, r := range resultAssets(t) {
		mime := textOf(r.asset.MIMEType)
		if mime == "" {
			mime = "video/mp4"
		}
		videos = append(videos, map[string]any{"gcsUri": contentURL(links, r.index), "mimeType": mime})
	}
	return jsonAnswer(http.StatusOK, operationObject(t, links, map[string]any{
		"@type":  vertexVideoResponseType,
		"videos": videos,
	}))
}

// EncodeCallback encodes callback into wire format.
func (c vertexVeoClient) EncodeCallback(composite.MediaTask, ClientLinks) (ClientCallbackMessage, error) {
	return ClientCallbackMessage{}, ErrUnsupported
}

func operationObject(t composite.MediaTask, links ClientLinks, response map[string]any) map[string]any {
	op := map[string]any{"name": links.TaskID, "done": terminalState(t.Status.State)}
	switch {
	case failedState(t.Status.State):
		code := googleRPCStatus(t.Status.State)
		op["error"] = map[string]any{"code": code.code, "message": errorMessage(t), "status": code.status}
	case t.Status.State == ext.TaskStatusStateSucceeded:
		op["response"] = response
	}
	return op
}

type rpcStatus struct {
	code   int
	status string
}

func googleRPCStatus(s ext.TaskStatusState) rpcStatus {
	switch s {
	case ext.TaskStatusStateCancelled:
		return rpcStatus{code: 1, status: "CANCELLED"}
	case ext.TaskStatusStateExpired:
		return rpcStatus{code: 4, status: "DEADLINE_EXCEEDED"}
	}
	return rpcStatus{code: 13, status: "INTERNAL"}
}
