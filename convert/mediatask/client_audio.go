// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"encoding/base64"
	"encoding/json"
	"math"
	"net/http"
	"unicode"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func init() {
	RegisterClient(assemblyAIAudioClient{clientEndpoint{"assemblyai.audio.transcribe"}})
	RegisterClient(dashscopeAudioClient{clientEndpoint{"dashscope.audio.transcribe"}})
	RegisterClient(volcAudioClient{clientEndpoint{"volcspeech.audio.transcribe"}})
	RegisterClient(minimaxSpeechAsyncClient{clientEndpoint{"minimax.audio.speech~async"}})
}

const assemblyAIDefaultModel = "assemblyai_default"

type assemblyAIAudioClient struct{ clientEndpoint }

func (c assemblyAIAudioClient) ClientTaskID(publicID, _ string) string { return publicID }

func (c assemblyAIAudioClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	switch role {
	case AnswerSubmit:
		return jsonAnswer(http.StatusOK, assemblyAITranscriptObject(t, links, true))
	case AnswerGet:
		return jsonAnswer(http.StatusOK, assemblyAITranscriptObject(t, links, false))
	}
	return ClientAnswer{}, ErrUnsupported
}

func (c assemblyAIAudioClient) EncodeCallback(t composite.MediaTask, links ClientLinks) (ClientCallbackMessage, error) {
	if !terminalState(t.Status.State) {
		return ClientCallbackMessage{}, errNotTerminal
	}
	if err := requireTaskID(c.key, links); err != nil {
		return ClientCallbackMessage{}, err
	}
	status := "completed"
	if failedState(t.Status.State) {
		status = "error"
	}
	return jsonCallback("", false, map[string]any{
		"transcript_id": links.TaskID,
		"status":        status,
	})
}

func assemblyAITranscriptObject(t composite.MediaTask, links ClientLinks, submit bool) map[string]any {
	status := "queued"
	if !submit {
		status = assemblyAIStatus(t.Status.State)
	}
	var speechModel any
	model := textOf(t.Task.Model)
	if model == "best" {
		speechModel = model
	}
	var confidenceThreshold any
	if v, ok := floatParam(t.Params, "language_confidence_threshold"); ok {
		confidenceThreshold = v
	}
	obj := map[string]any{
		"id":                            links.TaskID,
		"speech_model":                  speechModel,
		"language_model":                assemblyAIDefaultModel,
		"acoustic_model":                assemblyAIDefaultModel,
		"status":                        status,
		"audio_url":                     stringParam(t.Params, "audio_url"),
		"webhook_auth":                  boolParam(t.Params, "webhook_auth"),
		"auto_highlights":               boolParam(t.Params, "auto_highlights"),
		"redact_pii":                    boolParam(t.Params, "redact_pii"),
		"summarization":                 boolParam(t.Params, "summarization"),
		"language_confidence_threshold": confidenceThreshold,
		"language_confidence":           nil,
	}
	if model != "" && model != "best" {
		obj["speech_models"] = []string{model}
	}
	switch status {
	case "completed":
		if raw := inlineTranscriptBytes(t); len(raw) > 0 {
			var decoded map[string]any
			if err := json.Unmarshal(raw, &decoded); err == nil {
				for k, v := range decoded {
					switch k {
					case "id", "status", "audio_url", "webhook_auth", "auto_highlights", "redact_pii", "summarization", "language_confidence_threshold":
						continue
					}
					obj[k] = v
				}
			}
		}
		if _, ok := obj["text"]; !ok {
			obj["text"] = ""
		}
		if _, ok := obj["words"]; !ok {
			obj["words"] = []any{}
		}
	case "error":
		obj["error"] = errorMessage(t)
	}
	return obj
}

func assemblyAIStatus(s ext.TaskStatusState) string {
	switch s {
	case ext.TaskStatusStateQueued:
		return "queued"
	case ext.TaskStatusStateSucceeded:
		return "completed"
	case ext.TaskStatusStateFailed, ext.TaskStatusStateCancelled, ext.TaskStatusStateExpired:
		return "error"
	}
	return "processing"
}

type dashscopeAudioClient struct{ clientEndpoint }

func (c dashscopeAudioClient) ClientTaskID(publicID, _ string) string { return publicID }

func (c dashscopeAudioClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	switch role {
	case AnswerSubmit:
		return jsonAnswer(http.StatusOK, map[string]any{
			"request_id": links.TaskID,
			"output":     map[string]any{"task_id": links.TaskID, "task_status": "PENDING"},
		})
	case AnswerCancel:
		return jsonAnswer(http.StatusOK, map[string]any{"request_id": links.TaskID})
	case AnswerGet:
	default:
		return ClientAnswer{}, ErrUnsupported
	}
	output := map[string]any{"task_id": links.TaskID, "task_status": dashscopeStatus(t.Status.State)}
	if t.Task.CreatedAt != nil {
		formatted := t.Task.CreatedAt.In(dashscopeZone).Format(dashscopeTimeLayout)
		output["submit_time"] = formatted
		output["scheduled_time"] = formatted
	}
	if t.Task.CompletedAt != nil {
		output["end_time"] = t.Task.CompletedAt.In(dashscopeZone).Format(dashscopeTimeLayout)
	}
	fileURL := stringParam(t.Params, "audio_url")
	obj := map[string]any{"request_id": links.TaskID, "output": output}
	switch {
	case t.Status.State == ext.TaskStatusStateSucceeded:
		results := resultAssets(t)
		if len(results) == 0 {
			return ClientAnswer{}, &clientError{key: c.key, msg: "a succeeded transcription task has no result file"}
		}
		var durationMillis int64
		if raw := inlineTranscriptBytes(t); len(raw) > 0 {
			doc := gjson.ParseBytes(raw)
			if fileURL == "" {
				fileURL = doc.Get("file_url").String()
			}
			durationMillis = doc.Get("properties.original_duration_in_milliseconds").Int()
		}
		output["results"] = []map[string]any{{
			"file_url":          fileURL,
			"transcription_url": contentURL(links, results[0].index),
			"subtask_status":    "SUCCEEDED",
		}}
		output["task_metrics"] = map[string]any{"TOTAL": 1, "SUCCEEDED": 1, "FAILED": 0}
		if secs := wholeSeconds(durationMillis); secs > 0 {
			obj["usage"] = map[string]any{"duration": secs}
		}
	case failedState(t.Status.State):
		code := dashscopeErrorCode(t.Status.State)
		msg := errorMessage(t)
		output["code"] = code
		output["message"] = msg
		output["results"] = []map[string]any{{
			"file_url":       fileURL,
			"code":           code,
			"message":        msg,
			"subtask_status": "FAILED",
		}}
		output["task_metrics"] = map[string]any{"TOTAL": 1, "SUCCEEDED": 0, "FAILED": 1}
	}
	return jsonAnswer(http.StatusOK, obj)
}

func (c dashscopeAudioClient) EncodeCallback(composite.MediaTask, ClientLinks) (ClientCallbackMessage, error) {
	return ClientCallbackMessage{}, ErrUnsupported
}

type volcAudioClient struct{ clientEndpoint }

func (c volcAudioClient) ClientTaskID(publicID, _ string) string { return publicID }

func (c volcAudioClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	switch role {
	case AnswerSubmit:
		ans, err := jsonAnswer(http.StatusOK, map[string]any{"task_id": links.TaskID})
		if err != nil {
			return ClientAnswer{}, err
		}
		ans.Header.Set(volcStatusHeader, volcStatusOK)
		ans.Header.Set(volcMessageHeader, "OK")
		return ans, nil
	case AnswerGet:
		return volcQueryAnswer(t)
	}
	return ClientAnswer{}, ErrUnsupported
}

func (c volcAudioClient) EncodeCallback(t composite.MediaTask, links ClientLinks) (ClientCallbackMessage, error) {
	if !terminalState(t.Status.State) {
		return ClientCallbackMessage{}, errNotTerminal
	}
	if err := requireTaskID(c.key, links); err != nil {
		return ClientCallbackMessage{}, err
	}
	ans, err := volcQueryAnswer(t)
	if err != nil {
		return ClientCallbackMessage{}, err
	}
	ans.Header.Set("X-Api-Request-Id", links.TaskID)
	return ClientCallbackMessage{Header: ans.Header, Body: ans.Body}, nil
}

func volcQueryAnswer(t composite.MediaTask) (ClientAnswer, error) {
	header := http.Header{"Content-Type": {"application/json"}}
	switch {
	case t.Status.State == ext.TaskStatusStateQueued:
		header.Set(volcStatusHeader, volcStatusQueued)
		header.Set(volcMessageHeader, "in queue")
		return ClientAnswer{Status: http.StatusOK, Header: header, Body: []byte("{}")}, nil
	case t.Status.State == ext.TaskStatusStateSucceeded:
		body := inlineTranscriptBytes(t)
		if len(body) == 0 || !gjson.ValidBytes(body) {
			body = []byte(`{"audio_info":{"duration":0},"result":{"text":"","utterances":[]}}`)
		}
		header.Set(volcStatusHeader, volcStatusOK)
		header.Set(volcMessageHeader, "OK")
		return ClientAnswer{Status: http.StatusOK, Header: header, Body: body}, nil
	case failedState(t.Status.State):
		header.Set(volcStatusHeader, "55000000")
		header.Set(volcMessageHeader, errorMessage(t))
		return ClientAnswer{Status: http.StatusOK, Header: header, Body: []byte("{}")}, nil
	default:
		header.Set(volcStatusHeader, volcStatusProcessing)
		header.Set(volcMessageHeader, "processing")
		return ClientAnswer{Status: http.StatusOK, Header: header, Body: []byte("{}")}, nil
	}
}

type minimaxSpeechAsyncClient struct{ clientEndpoint }

func (c minimaxSpeechAsyncClient) ClientTaskID(publicID, _ string) string { return publicID }

func (c minimaxSpeechAsyncClient) EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error) {
	if err := requireTaskID(c.key, links); err != nil {
		return ClientAnswer{}, err
	}
	switch role {
	case AnswerSubmit:
		chars := minimaxBillableChars(textOf(t.Task.Prompt))
		if v, ok := floatParam(t.Params, "usage_characters"); ok && v > 0 && !math.IsInf(v, 0) {
			if rounded := math.Round(v); rounded < float64(math.MaxInt64) {
				chars = int64(rounded)
			} else {
				chars = math.MaxInt64
			}
		}
		return jsonAnswer(http.StatusOK, map[string]any{
			"task_id":          links.TaskID,
			"file_id":          links.TaskID,
			"task_token":       links.TaskID,
			"usage_characters": chars,
			"base_resp":        minimaxOK,
		})
	case AnswerGet:
		switch t.Status.State {
		case ext.TaskStatusStateSucceeded:
			return jsonAnswer(http.StatusOK, map[string]any{
				"task_id":   links.TaskID,
				"status":    "Success",
				"file_id":   links.TaskID,
				"base_resp": minimaxOK,
			})
		case ext.TaskStatusStateExpired:
			return jsonAnswer(http.StatusOK, map[string]any{
				"task_id":   links.TaskID,
				"status":    "Expired",
				"base_resp": map[string]any{"status_code": 1000, "status_msg": errorMessage(t)},
			})
		case ext.TaskStatusStateFailed, ext.TaskStatusStateCancelled:
			return jsonAnswer(http.StatusOK, map[string]any{
				"task_id":   links.TaskID,
				"status":    "Failed",
				"base_resp": map[string]any{"status_code": 1000, "status_msg": errorMessage(t)},
			})
		default:
			return jsonAnswer(http.StatusOK, map[string]any{
				"task_id":   links.TaskID,
				"status":    "Processing",
				"file_id":   links.TaskID,
				"base_resp": minimaxOK,
			})
		}
	case AnswerContent:
		results := resultAssets(t)
		if t.Status.State != ext.TaskStatusStateSucceeded || len(results) == 0 {
			return ClientAnswer{}, &clientError{key: c.key, msg: "the speech task has no result file to retrieve"}
		}
		file := map[string]any{
			"file_id":      links.TaskID,
			"filename":     fileNameOf(textOf(t.Task.TaskID), results[0]),
			"purpose":      "t2a_async_input",
			"created_at":   unixSeconds(t.Task.CompletedAt),
			"download_url": contentURL(links, results[0].index),
		}
		if results[0].asset.SizeBytes != nil {
			file["bytes"] = *results[0].asset.SizeBytes
		}
		return jsonAnswer(http.StatusOK, map[string]any{"file": file, "base_resp": minimaxOK})
	}
	return ClientAnswer{}, ErrUnsupported
}

func (c minimaxSpeechAsyncClient) EncodeCallback(composite.MediaTask, ClientLinks) (ClientCallbackMessage, error) {
	return ClientCallbackMessage{}, ErrUnsupported
}

func inlineTranscriptBytes(t composite.MediaTask) []byte {
	for _, r := range resultAssets(t) {
		if r.asset.Data == "" {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(r.asset.Data)
		if err == nil && len(raw) > 0 {
			return raw
		}
	}
	return nil
}

func stringParam(params map[string]any, key string) string {
	if params == nil {
		return ""
	}
	s, _ := params[key].(string)
	return s
}

func boolParam(params map[string]any, key string) bool {
	if params == nil {
		return false
	}
	b, _ := params[key].(bool)
	return b
}

func floatParam(params map[string]any, key string) (float64, bool) {
	if params == nil {
		return 0, false
	}
	switch v := params[key].(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	}
	return 0, false
}

func minimaxBillableChars(s string) int64 {
	var n int64
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			n += 2
		} else {
			n++
		}
	}
	return n
}
