// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"encoding/base64"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func TestAudioClientCodecsSubmitPollContentAndCallback(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	links := ClientLinks{
		TaskID: "cchp_01AUDIOTASK",
		ContentURL: func(index int) string {
			return "https://gw.example.com/v1/cchp/tasks/cchp_01AUDIOTASK/files/0/content"
		},
	}

	t.Run("assemblyai_required_fields_and_webhook", func(t *testing.T) {
		codec, err := LookupClient("assemblyai.audio.transcribe")
		require.NoError(t, err)
		publicID := "cchp_01AUDIOTASK"
		model := "universal-3-pro"
		task := composite.MediaTask{
			Task:   ext.MediaTask{TaskID: &publicID, Model: &model, CreatedAt: &now, CompletedAt: &now},
			Status: ext.TaskStatus{State: ext.TaskStatusStateQueued},
			Params: map[string]any{
				"audio_url":                     "https://cdn.example.com/in.wav",
				"webhook_auth":                  true,
				"auto_highlights":               true,
				"language_confidence_threshold": 0.7,
			},
		}
		submit, err := codec.EncodeTask(AnswerSubmit, task, links)
		require.NoError(t, err)
		for _, field := range []string{
			"id", "speech_model", "language_model", "acoustic_model", "status", "audio_url",
			"webhook_auth", "auto_highlights", "redact_pii", "summarization",
			"language_confidence_threshold", "language_confidence",
		} {
			require.True(t, gjson.GetBytes(submit.Body, field).Exists(), "missing required Transcript field %s in %s", field, submit.Body)
		}
		require.Equal(t, "queued", gjson.GetBytes(submit.Body, "status").String())
		require.Equal(t, "https://cdn.example.com/in.wav", gjson.GetBytes(submit.Body, "audio_url").String())
		require.True(t, gjson.GetBytes(submit.Body, "webhook_auth").Bool())
		require.True(t, gjson.GetBytes(submit.Body, "auto_highlights").Bool())
		require.False(t, gjson.GetBytes(submit.Body, "redact_pii").Bool())

		task.Status.State = ext.TaskStatusStateSucceeded
		task.Assets = []ext.MediaAsset{{
			Role: ext.MediaAssetRoleTranscript,
			Data: base64.StdEncoding.EncodeToString([]byte(`{"status":"completed","text":"hello world","audio_duration":4,"words":[{"text":"hello","start":0,"end":500}]}`)),
		}}
		getAns, err := codec.EncodeTask(AnswerGet, task, links)
		require.NoError(t, err)
		require.Equal(t, "completed", gjson.GetBytes(getAns.Body, "status").String())
		require.Equal(t, "hello world", gjson.GetBytes(getAns.Body, "text").String())
		require.Equal(t, int64(4), gjson.GetBytes(getAns.Body, "audio_duration").Int())

		cb, err := codec.EncodeCallback(task, links)
		require.NoError(t, err)
		require.Equal(t, "cchp_01AUDIOTASK", gjson.GetBytes(cb.Body, "transcript_id").String())
		require.Equal(t, "completed", gjson.GetBytes(cb.Body, "status").String())
	})

	t.Run("dashscope_paraformer_submit_get_cancel", func(t *testing.T) {
		codec, err := LookupClient("dashscope.audio.transcribe")
		require.NoError(t, err)
		publicID := "cchp_01AUDIOTASK"
		task := composite.MediaTask{
			Task:   ext.MediaTask{TaskID: &publicID, CreatedAt: &now, CompletedAt: &now},
			Status: ext.TaskStatus{State: ext.TaskStatusStateSucceeded},
			Params: map[string]any{"audio_url": "https://cdn.example.com/in.wav"},
			Assets: []ext.MediaAsset{{
				Role: ext.MediaAssetRoleTranscript,
				Data: base64.StdEncoding.EncodeToString([]byte(`{"file_url":"https://cdn.example.com/in.wav","properties":{"original_duration_in_milliseconds":2400},"transcripts":[{"text":"teapot"}]}`)),
			}},
		}
		submit, err := codec.EncodeTask(AnswerSubmit, task, links)
		require.NoError(t, err)
		require.Equal(t, "PENDING", gjson.GetBytes(submit.Body, "output.task_status").String())

		getAns, err := codec.EncodeTask(AnswerGet, task, links)
		require.NoError(t, err)
		require.Equal(t, "SUCCEEDED", gjson.GetBytes(getAns.Body, "output.task_status").String())
		require.Equal(t, "https://gw.example.com/v1/cchp/tasks/cchp_01AUDIOTASK/files/0/content", gjson.GetBytes(getAns.Body, "output.results.0.transcription_url").String())
		require.Equal(t, int64(3), gjson.GetBytes(getAns.Body, "usage.duration").Int())

		cancelAns, err := codec.EncodeTask(AnswerCancel, task, links)
		require.NoError(t, err)
		require.Equal(t, "cchp_01AUDIOTASK", gjson.GetBytes(cancelAns.Body, "request_id").String())
	})

	t.Run("volcspeech_standard_headers_and_callback", func(t *testing.T) {
		codec, err := LookupClient("volcspeech.audio.transcribe")
		require.NoError(t, err)
		publicID := "cchp_01AUDIOTASK"
		task := composite.MediaTask{
			Task:   ext.MediaTask{TaskID: &publicID, CreatedAt: &now, CompletedAt: &now},
			Status: ext.TaskStatus{State: ext.TaskStatusStateQueued},
		}
		submit, err := codec.EncodeTask(AnswerSubmit, task, links)
		require.NoError(t, err)
		require.Equal(t, "20000000", submit.Header.Get("X-Api-Status-Code"))
		require.Equal(t, "cchp_01AUDIOTASK", gjson.GetBytes(submit.Body, "task_id").String())

		queued, err := codec.EncodeTask(AnswerGet, task, links)
		require.NoError(t, err)
		require.Equal(t, "20000002", queued.Header.Get("X-Api-Status-Code"))

		task.Status.State = ext.TaskStatusStateSucceeded
		task.Assets = []ext.MediaAsset{{
			Role: ext.MediaAssetRoleTranscript,
			Data: base64.StdEncoding.EncodeToString([]byte(`{"audio_info":{"duration":1000},"result":{"text":"lamp","utterances":[]}}`)),
		}}
		done, err := codec.EncodeTask(AnswerGet, task, links)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, done.Status)
		require.Equal(t, "20000000", done.Header.Get("X-Api-Status-Code"))
		require.Equal(t, "lamp", gjson.GetBytes(done.Body, "result.text").String())

		cb, err := codec.EncodeCallback(task, links)
		require.NoError(t, err)
		require.Equal(t, "cchp_01AUDIOTASK", cb.Header.Get("X-Api-Request-Id"))
		require.Equal(t, "20000000", cb.Header.Get("X-Api-Status-Code"))
	})

	t.Run("minimax_speech_async_submit_get_and_retrieve", func(t *testing.T) {
		codec, err := LookupClient("minimax.audio.speech~async")
		require.NoError(t, err)
		publicID := "cchp_01AUDIOTASK"
		prompt := "茶壶 warm"
		size := int64(4096)
		mime := "audio/mpeg"
		task := composite.MediaTask{
			Task:   ext.MediaTask{TaskID: &publicID, Prompt: &prompt, CreatedAt: &now, CompletedAt: &now},
			Status: ext.TaskStatus{State: ext.TaskStatusStateSucceeded},
			Assets: []ext.MediaAsset{{Role: ext.MediaAssetRoleAudio, MIMEType: &mime, SizeBytes: &size}},
		}
		submit, err := codec.EncodeTask(AnswerSubmit, task, links)
		require.NoError(t, err)
		require.Equal(t, "cchp_01AUDIOTASK", gjson.GetBytes(submit.Body, "task_id").String())
		require.Equal(t, "cchp_01AUDIOTASK", gjson.GetBytes(submit.Body, "file_id").String())
		require.Equal(t, int64(9), gjson.GetBytes(submit.Body, "usage_characters").Int(), "2 Hanzi * 2 + 5 ASCII = 9")

		getAns, err := codec.EncodeTask(AnswerGet, task, links)
		require.NoError(t, err)
		require.Equal(t, "Success", gjson.GetBytes(getAns.Body, "status").String())
		require.Equal(t, "cchp_01AUDIOTASK", gjson.GetBytes(getAns.Body, "file_id").String())

		retrieve, err := codec.EncodeTask(AnswerContent, task, links)
		require.NoError(t, err)
		require.Equal(t, "https://gw.example.com/v1/cchp/tasks/cchp_01AUDIOTASK/files/0/content", gjson.GetBytes(retrieve.Body, "file.download_url").String())
		require.Equal(t, int64(4096), gjson.GetBytes(retrieve.Body, "file.bytes").Int())
	})
}
