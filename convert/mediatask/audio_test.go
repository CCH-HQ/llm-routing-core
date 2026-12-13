// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"encoding/base64"
	"errors"
	"net/http"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func inlineData(t *testing.T, asset ext.MediaAsset) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(asset.Data)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func wantAudioMillis(t *testing.T, snap Snapshot, millis int64) {
	t.Helper()
	if snap.Usage == nil || snap.Usage.Ext.AudioInputMillis == nil || *snap.Usage.Ext.AudioInputMillis != millis {
		t.Fatalf("usage = %+v, want %d audio input millis", snap.Usage, millis)
	}
}

func TestDashScopeTranscriptionTask(t *testing.T) {
	c := lookup(t, "dashscope.audio.transcribe")
	id, snap, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"output":{"task_status":"PENDING","task_id":"c2e5d63b-96e1-4607-bb91-a8a3c2d5f9cd"},"request_id":"r"}`)})
	if err != nil || id != "c2e5d63b-96e1-4607-bb91-a8a3c2d5f9cd" || snap.Status.State != ext.TaskStatusStateQueued {
		t.Fatalf("submit = %q %+v %v", id, snap.Status, err)
	}
	b := Bound{UpstreamTaskID: id}
	call, err := c.EncodeStatus(b)
	if err != nil || call.EndpointKey != "dashscope.video.get" || call.PathParams["task_id"] != id {
		t.Fatalf("status call = %+v %v", call, err)
	}
	wantState(t, status(t, c, b, `{"output":{"task_id":"x","task_status":"RUNNING"}}`), ext.TaskStatusStateRunning, "")
	done := status(t, c, b, `{"request_id":"r","output":{"task_id":"x","task_status":"SUCCEEDED","results":[{"file_url":"https://a/b.wav","transcription_url":"https://dashscope-result.oss.example/t.json","subtask_status":"SUCCEEDED"}],"task_metrics":{"TOTAL":1,"SUCCEEDED":1,"FAILED":0}},"usage":{"duration":9}}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	wantAudioMillis(t, done, 9000)
	if len(done.Assets) != 1 || done.Assets[0].Role != ext.MediaAssetRoleTranscript || *done.Assets[0].UpstreamURL != "https://dashscope-result.oss.example/t.json" {
		t.Fatalf("assets = %+v", done.Assets)
	}

	sub := status(t, c, b, `{"output":{"task_status":"SUCCEEDED","results":[{"file_url":"https://a/b.wav","code":"InvalidFile.DownloadFailed","message":"The audio file cannot be downloaded.","subtask_status":"FAILED"}]}}`)
	wantState(t, sub, ext.TaskStatusStateFailed, "")
	if sub.Status.ErrorMessage == nil || *sub.Status.ErrorMessage != "The audio file cannot be downloaded." {
		t.Fatalf("sub-task failure message = %v", sub.Status.ErrorMessage)
	}
	wantState(t, status(t, c, b, `{"output":{"task_status":"FAILED","code":"InvalidParameter","message":"bad"}}`), ext.TaskStatusStateFailed, "")
	wantState(t, status(t, c, b, `{"output":{"task_status":"CANCELED"}}`), ext.TaskStatusStateCancelled, ext.TaskStatusFailureClassCancelled)
	wantState(t, status(t, c, b, `{"output":{"task_status":"UNKNOWN"}}`), ext.TaskStatusStateExpired, ext.TaskStatusFailureClassUpstreamExpired)
	cancel, err := c.EncodeCancel(b)
	if err != nil || cancel.EndpointKey != "dashscope.video.cancel" || cancel.PathParams["task_id"] != id {
		t.Fatalf("cancel = %+v %v", cancel, err)
	}
}

func TestVolcTranscriptionTask(t *testing.T) {
	c := lookup(t, "volcspeech.audio.transcribe")
	accepted := http.Header{"X-Api-Status-Code": {"20000000"}, "X-Api-Message": {"OK"}}
	request := http.Header{"X-Api-Request-Id": {"67ee89ba-7050-4c04-a3d7-ac61a63499b3"}}
	id, snap, err := c.DecodeSubmit(Response{Status: 200, Header: accepted, Request: request})
	if err != nil || id != "67ee89ba-7050-4c04-a3d7-ac61a63499b3" || snap.Status.State != ext.TaskStatusStateQueued {
		t.Fatalf("submit = %q %+v %v", id, snap.Status, err)
	}

	_, _, err = c.DecodeSubmit(Response{Status: 200, Header: http.Header{"X-Api-Status-Code": {"45000001"}, "X-Api-Message": {"invalid request"}}, Request: request})
	if !errors.Is(err, ErrSubmitRejected) {
		t.Fatalf("rejected submit error = %v", err)
	}

	if _, _, err := c.DecodeSubmit(Response{Status: 200, Header: accepted, Request: http.Header{}}); err == nil || errors.Is(err, ErrSubmitRejected) {
		t.Fatalf("missing task id error = %v", err)
	}
	b := Bound{UpstreamTaskID: id, UpstreamModel: "volc.bigasr.auc"}
	call, err := c.EncodeStatus(b)
	if err != nil || call.EndpointKey != "volcspeech.audio.get" || call.Header.Get("X-Api-Request-Id") != id || call.Header.Get("X-Api-Resource-Id") != "volc.bigasr.auc" || string(call.Body) != "{}" {
		t.Fatalf("status call = %+v %v", call, err)
	}
	header := func(code string) Response {
		return Response{Status: 200, Header: http.Header{"X-Api-Status-Code": {code}, "X-Api-Message": {"m"}}}
	}
	queued, err := c.DecodeStatus(b, header("20000002"))
	if err != nil {
		t.Fatal(err)
	}
	wantState(t, queued, ext.TaskStatusStateQueued, "")
	running, _ := c.DecodeStatus(b, header("20000001"))
	wantState(t, running, ext.TaskStatusStateRunning, "")
	done := header("20000000")
	done.Body = []byte(`{"audio_info":{"duration":3696},"result":{"text":"这是字节跳动,今日头条母公司。","utterances":[{"definite":true,"end_time":1705,"start_time":0,"text":"这是字节跳动,","words":[{"blank_duration":0,"end_time":860,"start_time":740,"text":"这"}]}]}}`)
	finished, err := c.DecodeStatus(b, done)
	if err != nil {
		t.Fatal(err)
	}
	wantState(t, finished, ext.TaskStatusStateSucceeded, "")
	wantAudioMillis(t, finished, 3696)
	if len(finished.Assets) != 1 || finished.Assets[0].Role != ext.MediaAssetRoleTranscript || gjson.GetBytes(inlineData(t, finished.Assets[0]), "result.text").String() != "这是字节跳动,今日头条母公司。" {
		t.Fatalf("assets = %+v", finished.Assets)
	}
	silent, _ := c.DecodeStatus(b, header("20000003"))
	wantState(t, silent, ext.TaskStatusStateSucceeded, "")
	invalid, _ := c.DecodeStatus(b, header("45000151"))
	wantState(t, invalid, ext.TaskStatusStateFailed, ext.TaskStatusFailureClassInvalidRequest)
	busy, _ := c.DecodeStatus(b, header("55000031"))
	wantState(t, busy, ext.TaskStatusStateFailed, ext.TaskStatusFailureClassUpstreamServerError)
	if _, err := c.DecodeStatus(b, Response{Status: 200}); err == nil {
		t.Fatal("a query answer without a status header must fail")
	}

	out, client, err := c.(CallbackInjector).InjectCallback([]byte(`{"audio":{"url":"https://a/b.wav"},"callback":"https://client.example/hook"}`), "https://gw.example/v1/cchp/tasks/callbacks/x/y?t=z")
	if err != nil || gjson.GetBytes(out, "callback").String() != "https://gw.example/v1/cchp/tasks/callbacks/x/y?t=z" || client == nil {
		t.Fatalf("inject = %s %+v %v", out, client, err)
	}
}

func TestVolcTranscriptionTaskIDFromSubmitAnswer(t *testing.T) {
	c := lookup(t, "volcspeech.audio.transcribe")
	accepted := http.Header{"X-Api-Status-Code": {"20000000"}, "X-Api-Message": {"OK"}}
	const sent, issued = "550e8400-e29b-41d4-a716-446655440000", "df05f566-48e4-42f8-b5fa-d5200ec9e2a4"
	request := http.Header{"X-Api-Request-Id": {sent}}
	for _, tc := range []struct {
		name, body, want string
	}{
		{"the answer carries a task id", `{"task_id":"` + issued + `"}`, issued},
		{"empty body", ``, sent},
		{"empty object", `{}`, sent},
		{"empty task id", `{"task_id":""}`, sent},
		{"body is not JSON", `OK`, sent},
	} {
		id, snap, err := c.DecodeSubmit(Response{Status: 200, Header: accepted, Body: []byte(tc.body), Request: request})
		if err != nil || id != tc.want || snap.Status.State != ext.TaskStatusStateQueued {
			t.Fatalf("%s: submit = %q %+v %v, want task id %q", tc.name, id, snap.Status, err, tc.want)
		}
		call, err := c.EncodeStatus(Bound{UpstreamTaskID: id, UpstreamModel: "volc.seedasr.auc"})
		if err != nil || call.Header.Get("X-Api-Request-Id") != tc.want {
			t.Fatalf("%s: the query is addressed to %q, want %q (%v)", tc.name, call.Header.Get("X-Api-Request-Id"), tc.want, err)
		}
	}
	out, err := c.RewriteResponse("volcspeech.audio.transcribe", []byte(`{"task_id":"`+issued+`"}`), issued, "cchp_01TEAPOT")
	if err != nil || gjson.GetBytes(out, "task_id").String() != "cchp_01TEAPOT" {
		t.Fatalf("rewritten submit answer = %s %v", out, err)
	}

	for _, body := range []string{``, `{}`, `{"task_id":"another-task"}`} {
		out, err := c.RewriteResponse("volcspeech.audio.transcribe", []byte(body), issued, "cchp_01TEAPOT")
		if err != nil || string(out) != body {
			t.Fatalf("rewrite of %q = %q %v, want it unchanged", body, out, err)
		}
	}
}

func TestAssemblyAITranscriptionTask(t *testing.T) {
	c := lookup(t, "assemblyai.audio.transcribe")
	id, snap, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"id":"9ea68fd3-f953-42c1-9742-976c447fb463","status":"queued","audio_url":"https://a/b.mp3"}`)})
	if err != nil || id != "9ea68fd3-f953-42c1-9742-976c447fb463" || snap.Status.State == ext.TaskStatusStateFailed {
		t.Fatalf("submit = %q %+v %v", id, snap.Status, err)
	}
	b := Bound{UpstreamTaskID: id}
	call, err := c.EncodeStatus(b)
	if err != nil || call.EndpointKey != "assemblyai.audio.get" || call.PathParams["transcript_id"] != id {
		t.Fatalf("status call = %+v %v", call, err)
	}
	wantState(t, status(t, c, b, `{"id":"x","status":"queued"}`), ext.TaskStatusStateQueued, "")
	wantState(t, status(t, c, b, `{"id":"x","status":"processing"}`), ext.TaskStatusStateRunning, "")
	done := status(t, c, b, `{"id":"x","status":"completed","text":"hello","audio_duration":12.5,"words":[]}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	wantAudioMillis(t, done, 12500)
	if len(done.Assets) != 1 || gjson.GetBytes(inlineData(t, done.Assets[0]), "text").String() != "hello" {
		t.Fatalf("assets = %+v", done.Assets)
	}
	failed := status(t, c, b, `{"id":"x","status":"error","error":"Download error, unable to download https://a/b.mp3"}`)
	wantState(t, failed, ext.TaskStatusStateFailed, "")

	out, client, err := c.(CallbackInjector).InjectCallback([]byte(`{"audio_url":"https://a/b.mp3","webhook_url":"https://client.example/hook","webhook_auth_header_name":"X-Secret","webhook_auth_header_value":"s"}`), "https://gw.example/cb")
	if err != nil || gjson.GetBytes(out, "webhook_url").String() != "https://gw.example/cb" || gjson.GetBytes(out, "webhook_auth_header_name").Exists() || client == nil {
		t.Fatalf("inject = %s %+v %v", out, client, err)
	}
	if got, ok := c.(CallbackBinder).CallbackUpstreamTaskID(nil, []byte(`{"transcript_id":"9ea68fd3","status":"completed"}`)); !ok || got != "9ea68fd3" {
		t.Fatalf("callback task id = %q %v", got, ok)
	}
}

func TestMiniMaxSpeechAsyncTask(t *testing.T) {
	c := lookup(t, "minimax.audio.speech~async")
	id, _, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"task_id":95157322514444,"task_token":"eyJhbGciOi","file_id":95157322514444,"usage_characters":101,"base_resp":{"status_code":0,"status_msg":"success"}}`)})
	if err != nil || id != "95157322514444" {
		t.Fatalf("submit = %q %v", id, err)
	}
	_, _, err = c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"task_id":0,"base_resp":{"status_code":1008,"status_msg":"insufficient balance"}}`)})
	if !errors.Is(err, ErrSubmitRejected) {
		t.Fatalf("rejected submit error = %v", err)
	}
	b := Bound{UpstreamTaskID: id}
	call, err := c.EncodeStatus(b)
	if err != nil || call.EndpointKey != "minimax.audio.get" || call.Query.Get("task_id") != id {
		t.Fatalf("status call = %+v %v", call, err)
	}
	wantState(t, status(t, c, b, `{"task_id":95157322514444,"status":"Processing","file_id":95157322514444,"base_resp":{"status_code":0}}`), ext.TaskStatusStateRunning, "")
	done := status(t, c, b, `{"task_id":95157322514444,"status":"Success","file_id":95157322514496,"base_resp":{"status_code":0,"status_msg":"success"}}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	if len(done.Assets) != 1 || *done.Assets[0].UpstreamFileID != "95157322514496" || done.Assets[0].Role != ext.MediaAssetRoleAudio {
		t.Fatalf("assets = %+v", done.Assets)
	}
	content, err := c.ResolveContent(b, 0, done.Assets[0])
	if err != nil || content.EndpointKey != "minimax.video.content" || content.Query.Get("file_id") != "95157322514496" {
		t.Fatalf("content = %+v %v", content, err)
	}
	located, err := c.(ContentLocator).LocateContent(b, 0, done.Assets[0], Response{Status: 200, Body: []byte(`{"file":{"file_id":95157322514496,"bytes":0,"filename":"output.tar","purpose":"t2a_async","download_url":"https://minimax-cdn.example/output.tar"},"base_resp":{"status_code":0}}`)})
	if err != nil || located.URL != "https://minimax-cdn.example/output.tar" {
		t.Fatalf("located = %+v %v", located, err)
	}
	wantState(t, status(t, c, b, `{"status":"Failed","base_resp":{"status_code":0}}`), ext.TaskStatusStateFailed, "")
	wantState(t, status(t, c, b, `{"status":"Expired","base_resp":{"status_code":0}}`), ext.TaskStatusStateExpired, ext.TaskStatusFailureClassUpstreamExpired)
}
