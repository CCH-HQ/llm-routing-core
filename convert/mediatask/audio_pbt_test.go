// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"fmt"
	"net/http"
	"testing"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func pbtLookup(t *testing.T, key string) Codec {
	t.Helper()
	c, err := Lookup(key)
	if err != nil {
		t.Fatalf("Lookup(%s): %v", key, err)
	}
	return c
}

func TestPropertyVolcTranscriptionStatusCodes(t *testing.T) {
	c := pbtLookup(t, "volcspeech.audio.transcribe")
	documented := []string{"20000000", "20000001", "20000002", "20000003", "45000001", "45000002", "45000131", "45000132", "45000151", "55000031"}
	rapid.Check(t, func(rt *rapid.T) {
		code := rapid.OneOf(
			rapid.SampledFrom(documented),
			rapid.Map(rapid.IntRange(45000000, 45999999), func(n int) string { return fmt.Sprint(n) }),
			rapid.Map(rapid.IntRange(55000000, 55999999), func(n int) string { return fmt.Sprint(n) }),
			rapid.Map(rapid.IntRange(20000004, 20000999), func(n int) string { return fmt.Sprint(n) }),
		).Draw(rt, "code")
		millis := rapid.IntRange(1, 600000).Draw(rt, "millis")
		header := http.Header{}
		header.Set(volcStatusHeader, code)
		header.Set(volcMessageHeader, "lamp")
		body := []byte(fmt.Sprintf(`{"audio_info":{"duration":%d},"result":{"text":"a lamp","utterances":[]}}`, millis))
		snap, err := c.DecodeStatus(Bound{UpstreamTaskID: "book-1"}, Response{Status: http.StatusOK, Header: header, Body: body})
		if err != nil {
			rt.Fatalf("DecodeStatus(%s): %v", code, err)
		}
		state := snap.Status.State
		switch code {
		case "20000001":
			if state != ext.TaskStatusStateRunning {
				rt.Fatalf("%s is still processing, got %s", code, state)
			}
		case "20000002":
			if state != ext.TaskStatusStateQueued {
				rt.Fatalf("%s is still queued, got %s", code, state)
			}
		case "20000000", "20000003":
			if state != ext.TaskStatusStateSucceeded || len(snap.Assets) != 1 || snap.Assets[0].Role != ext.MediaAssetRoleTranscript {
				rt.Fatalf("%s is a finished task with a result, got %s %+v", code, state, snap.Assets)
			}
			if snap.Usage == nil || snap.Usage.Ext.AudioInputMillis == nil || *snap.Usage.Ext.AudioInputMillis != int64(millis) {
				rt.Fatalf("%s: audio_info.duration is the audio length in milliseconds, got %+v", code, snap.Usage)
			}
		default:
			want := ext.TaskStatusFailureClassUpstreamServerError
			if code[:2] == "45" {
				want = ext.TaskStatusFailureClassInvalidRequest
			}
			if state != ext.TaskStatusStateFailed || snap.Status.FailureClass == nil || *snap.Status.FailureClass != want {
				rt.Fatalf("%s is a failure of class %s, got %s %v", code, want, state, snap.Status.FailureClass)
			}
		}
	})
}

func TestPropertyAssemblyAITranscriptStatus(t *testing.T) {
	c := pbtLookup(t, "assemblyai.audio.transcribe")
	rapid.Check(t, func(rt *rapid.T) {
		status := rapid.SampledFrom([]string{"queued", "processing", "completed", "error"}).Draw(rt, "status")
		reason := rapid.SampledFrom([]string{"Download error, unable to download the teapot recording", "Audio duration is too short", "File does not appear to contain audio"}).Draw(rt, "reason")
		seconds := rapid.IntRange(1, 7200).Draw(rt, "seconds")
		body := fmt.Sprintf(`{"id":"book-1","status":%q,"audio_url":"https://media.example.com/lamp.wav","text":"a lamp","audio_duration":%d,"error":%q}`, status, seconds, reason)
		if status != "error" {
			body = fmt.Sprintf(`{"id":"book-1","status":%q,"audio_url":"https://media.example.com/lamp.wav","text":"a lamp","audio_duration":%d}`, status, seconds)
		}
		snap, err := c.DecodeStatus(Bound{UpstreamTaskID: "book-1"}, Response{Status: http.StatusOK, Body: []byte(body)})
		if err != nil {
			rt.Fatalf("DecodeStatus: %v", err)
		}
		want := map[string]ext.TaskStatusState{"queued": ext.TaskStatusStateQueued, "processing": ext.TaskStatusStateRunning, "completed": ext.TaskStatusStateSucceeded, "error": ext.TaskStatusStateFailed}[status]
		if snap.Status.State != want {
			rt.Fatalf("status %s: state %s, want %s", status, snap.Status.State, want)
		}
		switch status {
		case "error":
			if snap.Status.ErrorMessage == nil || *snap.Status.ErrorMessage != reason {
				rt.Fatalf("the failure reason is the text of error: got %v, want %q", snap.Status.ErrorMessage, reason)
			}
		case "completed":
			if snap.Usage == nil || snap.Usage.Ext.AudioInputMillis == nil || *snap.Usage.Ext.AudioInputMillis != int64(seconds)*1000 {
				rt.Fatalf("audio_duration is seconds: usage %+v for %d s", snap.Usage, seconds)
			}
		}
	})
}

func TestPropertyParaformerSubtaskStatus(t *testing.T) {
	c := pbtLookup(t, "dashscope.audio.transcribe")
	rapid.Check(t, func(rt *rapid.T) {
		subtask := rapid.SampledFrom([]string{"SUCCEEDED", "FAILED"}).Draw(rt, "subtask_status")
		reason := rapid.SampledFrom([]string{"The audio file cannot be downloaded.", "The audio format of the book reading is not supported."}).Draw(rt, "message")
		seconds := rapid.IntRange(1, 3600).Draw(rt, "seconds")
		result := `{"file_url":"https://media.example.com/lamp.wav","transcription_url":"https://dashscope-result.example.com/lamp.json","subtask_status":"SUCCEEDED"}`
		if subtask == "FAILED" {
			result = fmt.Sprintf(`{"file_url":"https://media.example.com/lamp.wav","code":"InvalidFile.DownloadFailed","message":%q,"subtask_status":"FAILED"}`, reason)
		}
		body := fmt.Sprintf(`{"request_id":"r","output":{"task_id":"book-1","task_status":"SUCCEEDED","results":[%s]},"usage":{"duration":%d}}`, result, seconds)
		snap, err := c.DecodeStatus(Bound{UpstreamTaskID: "book-1"}, Response{Status: http.StatusOK, Body: []byte(body)})
		if err != nil {
			rt.Fatalf("DecodeStatus: %v", err)
		}
		if subtask == "SUCCEEDED" {
			if snap.Status.State != ext.TaskStatusStateSucceeded || len(snap.Assets) != 1 || snap.Assets[0].UpstreamURL == nil || *snap.Assets[0].UpstreamURL != "https://dashscope-result.example.com/lamp.json" {
				rt.Fatalf("a succeeded sub-task is a succeeded task with the result address: %s %+v", snap.Status.State, snap.Assets)
			}
			return
		}
		if snap.Status.State != ext.TaskStatusStateFailed || snap.Status.ErrorMessage == nil || *snap.Status.ErrorMessage != reason {
			rt.Fatalf("task_status SUCCEEDED with a failed sub-task must be a failure with its message: %s %v", snap.Status.State, snap.Status.ErrorMessage)
		}
	})
}
