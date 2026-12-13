// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"encoding/base64"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

const vodTaskDetail = `{
  "taskId": "tsk-faikc9dmw8m8saic", "type": "VIDEO_GENERATE", "status": "SUCCESS",
  "createTime": "2025-01-09T02:04:53Z", "finishTime": "2025-01-09T02:06:53Z",
  "videoGenerateTaskInfo": {
    "status": "success", "unitPrice": 1.25,
    "videoGenerateTaskOutput": {"mediaBasicInfos": [{
      "mediaId": "mda-faimzupjdsztt1mx", "mediaType": "video",
      "source": {"sourceType": "GENERATE", "sourceUrl": "http://vod.com/v1/mda-faimzupjdsztt1mx/_src/mda-faimzupjdsztt1mx.mp4", "coverUrl": "http://vod.com/v1/mda-faimzupjdsztt1mx/_output/cover.jpeg"},
      "sourceMetadata": {"fileSizeInByte": 1916539, "type": "video", "durationInSecond": 4, "durationInMillisecond": 3720,
        "video": {"codec": "h264", "heightInPixel": 1280, "widthInPixel": 720, "bitRateInBps": 4118041, "frameRate": 32.0}}
    }]}
  }
}`

func detail(t *testing.T, c Codec, b Bound, snap Snapshot, body string) Snapshot {
	t.Helper()
	r, ok := c.(DetailReader)
	if !ok {
		t.Fatalf("%s has no task detail", c.SubmitEndpoint())
	}
	out, err := r.DecodeDetail(b, snap, Response{Status: http.StatusOK, Body: []byte(body)})
	if err != nil {
		t.Fatalf("DecodeDetail(%s): %v", body, err)
	}
	return out
}

func TestBaiduVODFirstGeneration(t *testing.T) {
	for _, tc := range []struct{ submit, poll, detail string }{
		{"baiduvod.video.generate", "baiduvod.video.get", "baiduvod.video.get~task"},
		{"baiduvod.video.generate~aksk", "baiduvod.video.get~aksk", "baiduvod.video.get~task_aksk"},
	} {
		c := lookup(t, tc.submit)
		id, snap, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"task_id":"tsk-xxxxxxxxxxxxxxxx","base_resp":{"status_code":0,"status_msg":"success"}}`)})
		if err != nil || id != "tsk-xxxxxxxxxxxxxxxx" || snap.Status.State != ext.TaskStatusStateQueued {
			t.Fatalf("%s submit = %q %+v %v", tc.submit, id, snap.Status, err)
		}
		_, _, err = c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"task_id":"","base_resp":{"status_code":2013,"status_msg":"invalid params, model is required"}}`)})
		if !errors.Is(err, ErrSubmitRejected) {
			t.Fatalf("%s: a base_resp error is a rejected submission, got %v", tc.submit, err)
		}
		b := Bound{UpstreamTaskID: id, UpstreamModel: "MiniMax-Hailuo-2.3"}
		call, err := c.EncodeStatus(b)
		if err != nil || call.EndpointKey != tc.poll || call.Query.Get("task_id") != id {
			t.Fatalf("%s status call = %+v %v", tc.submit, call, err)
		}
		for raw, want := range map[string]ext.TaskStatusState{"Preparing": ext.TaskStatusStateQueued, "Queueing": ext.TaskStatusStateQueued, "Processing": ext.TaskStatusStateRunning} {
			wantState(t, status(t, c, b, `{"task_id":"tsk-xxxxxxxxxxxxxxxx","status":"`+raw+`","base_resp":{"status_code":0,"status_msg":"success"}}`), want, "")
		}
		done := status(t, c, b, `{"task_id":"tsk-xxxxxxxxxxxxxxxx","status":"Success","file":{"download_url":"https://example.com/video.mp4"},"base_resp":{"status_code":0,"status_msg":"success"}}`)
		wantState(t, done, ext.TaskStatusStateSucceeded, "")
		if len(done.Assets) != 1 || *done.Assets[0].UpstreamURL != "https://example.com/video.mp4" || done.Usage != nil {
			t.Fatalf("%s success = %+v usage %+v", tc.submit, done.Assets, done.Usage)
		}
		content, err := c.ResolveContent(b, 0, done.Assets[0])
		if err != nil || content.URL != "https://example.com/video.mp4" || content.Authorize {
			t.Fatalf("%s content = %+v %v", tc.submit, content, err)
		}
		wantState(t, status(t, c, b, `{"task_id":"tsk-xxxxxxxxxxxxxxxx","status":"Fail","base_resp":{"status_code":0,"status_msg":"success"}}`), ext.TaskStatusStateFailed, "")
		wantState(t, status(t, c, b, `{"task_id":"tsk-xxxxxxxxxxxxxxxx","status":"","base_resp":{"status_code":2013,"status_msg":"task version mismatch"}}`), ext.TaskStatusStateFailed, ext.TaskStatusFailureClassUpstreamServerError)
		wantState(t, status(t, c, b, `{"task_id":"tsk-xxxxxxxxxxxxxxxx","status":"Success","base_resp":{"status_code":0,"status_msg":"success"}}`), ext.TaskStatusStateFailed, "")
		if _, err := c.EncodeCancel(b); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("%s: the first generation has no cancel, got %v", tc.submit, err)
		}
		reader := c.(DetailReader)
		dcall, err := reader.EncodeDetail(b)
		if err != nil || dcall.EndpointKey != tc.detail || dcall.PathParams["taskId"] != id {
			t.Fatalf("%s detail call = %+v %v", tc.submit, dcall, err)
		}
		filled := detail(t, c, b, done, vodTaskDetail)
		if filled.UpstreamCharge == nil || filled.UpstreamCharge.Amount != "1.25" || filled.UpstreamCharge.Currency != "CNY" {
			t.Fatalf("%s charge = %+v", tc.submit, filled.UpstreamCharge)
		}
		video := filled.Assets[0]
		if *video.DurationMillis != 3720 || *video.Width != 720 || *video.Height != 1280 || *video.Fps != 32 {
			t.Fatalf("%s media metadata = %+v", tc.submit, video)
		}
		if len(filled.Assets) != 2 || filled.Assets[1].Role != ext.MediaAssetRoleThumbnail || *filled.Assets[1].UpstreamURL != "http://vod.com/v1/mda-faimzupjdsztt1mx/_output/cover.jpeg" {
			t.Fatalf("%s cover = %+v", tc.submit, filled.Assets)
		}
	}
}

func TestBaiduVODSecondGeneration(t *testing.T) {
	c := lookup(t, "baiduvod.video.generate~v2")
	id, snap, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"task_id":"tsk-xxxxxxxxxxxxxxxx"}`)})
	if err != nil || id != "tsk-xxxxxxxxxxxxxxxx" || snap.Status.State != ext.TaskStatusStateQueued {
		t.Fatalf("submit = %q %+v %v", id, snap.Status, err)
	}
	b := Bound{UpstreamTaskID: id, UpstreamModel: "MiniMax-H3", SubmittedAt: time.Unix(1785125529, 0)}
	call, err := c.EncodeStatus(b)
	if err != nil || call.EndpointKey != "baiduvod.video.get~v2" || call.PathParams["task_id"] != id {
		t.Fatalf("status call = %+v %v", call, err)
	}
	wantState(t, status(t, c, b, `{"task":{"id":"tsk-xxxxxxxxxxxxxxxx","status":"queued"}}`), ext.TaskStatusStateQueued, "")
	wantState(t, status(t, c, b, `{"task":{"id":"tsk-xxxxxxxxxxxxxxxx","status":"processing"}}`), ext.TaskStatusStateRunning, "")

	done := status(t, c, b, `{"task":{"id":"424010985738629","model":"MiniMax-H3","status":"succeeded","created_at":1785125529,"updated_at":1785125946,
		"content":{"url":"https://cdn.hailuoai.com/prod/hailuo_demo/testsets/h3_promo_eval_ref2va/gallery/sr_v2p26_trio_seed42_20260724/inputs/89f8c0bbee5b_denoise_ids_0_final.mp4"},
		"resolution":"2K","duration":5,"usage":{"total_seconds":5,"input_seconds":0,"output_seconds":5,"input_image_count":0},"ratio":"16:9","task_type":"generation","modality":"video"}}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	wantSegment(t, done, 5000, 2560, 1440)
	wantState(t, status(t, c, b, `{"task":{"id":"tsk-xxxxxxxxxxxxxxxx","status":"failed","error":{"code":"1026","message":"video description contains sensitive content"}}}`), ext.TaskStatusStateFailed, ext.TaskStatusFailureClassContentRejected)
	wantState(t, status(t, c, b, `{"task":{"id":"tsk-xxxxxxxxxxxxxxxx","status":"cancelled"}}`), ext.TaskStatusStateCancelled, ext.TaskStatusFailureClassCancelled)

	cancel, err := c.EncodeCancel(b)
	if err != nil || cancel.EndpointKey != "baiduvod.video.cancel~v2" || cancel.PathParams["task_id"] != id {
		t.Fatalf("cancel = %+v %v", cancel, err)
	}
	failed := detail(t, c, b, status(t, c, b, `{"task":{"id":"tsk-xxxxxxxxxxxxxxxx","status":"failed"}}`),
		`{"taskId":"tsk-xxxxxxxxxxxxxxxx","type":"VIDEO_GENERATE","status":"FAILED","videoGenerateTaskInfo":{"status":"failed","unitPrice":0,"errMsg":"download first_frame_image timeout"}}`)
	wantState(t, failed, ext.TaskStatusStateFailed, ext.TaskStatusFailureClassUpstreamTimeout)
	if *failed.Status.ErrorMessage != "download first_frame_image timeout" || failed.UpstreamCharge.Amount != "0" {
		t.Fatalf("failed detail = %+v %+v", failed.Status, failed.UpstreamCharge)
	}
	kept := detail(t, c, b, done, vodTaskDetail)
	if *kept.Assets[0].DurationMillis != 5000 || *kept.Assets[0].Width != 2560 {
		t.Fatalf("the query's own metadata wins: %+v", kept.Assets[0])
	}
	if _, err := c.(DetailReader).DecodeDetail(b, done, Response{Status: 200, Body: []byte(`{"taskId":"t","videoGenerateTaskInfo":{"unitPrice":"abc"}}`)}); err == nil {
		t.Fatal("a non-numeric unitPrice is an error")
	}

	reconciler := c.(Reconciler)
	list, err := reconciler.EncodeReconcile(b, time.Time{}, time.Time{})
	if err != nil || list.EndpointKey != "baiduvod.video.list~v2" || list.Query.Get("filter.task_type") != "generation" || list.Query.Get("filter.model") != "MiniMax-H3" {
		t.Fatalf("reconcile call = %+v %v", list, err)
	}
	found, ok, err := reconciler.MatchReconcile(b, Response{Status: 200, Body: []byte(`{"items":[
		{"id":"tsk-aaa","model":"MiniMax-H3","status":"queued","created_at":1785125530,"task_type":"generation"},
		{"id":"tsk-bbb","model":"MiniMax-H3","status":"queued","created_at":1785125530,"task_type":"h3_context_ir"},
		{"id":"tsk-ccc","model":"MiniMax-H3","status":"queued","created_at":1785100000,"task_type":"generation"}],"total":3}`)})
	if err != nil || !ok || found != "tsk-aaa" {
		t.Fatalf("reconcile match = %q %v %v", found, ok, err)
	}

	aksk := lookup(t, "baiduvod.video.generate~v2_aksk")
	akskCall, err := aksk.EncodeCancel(b)
	if err != nil || akskCall.EndpointKey != "baiduvod.video.cancel~v2_aksk" {
		t.Fatalf("aksk cancel = %+v %v", akskCall, err)
	}
	akskList, err := aksk.(Reconciler).EncodeReconcile(b, time.Time{}, time.Time{})
	if err != nil || akskList.EndpointKey != "baiduvod.video.list~v2_aksk" {
		t.Fatalf("aksk reconcile = %+v %v", akskList, err)
	}
}

func TestBaiduVODContextPrompt(t *testing.T) {
	for _, key := range []string{"baiduvod.video.prompt", "baiduvod.video.prompt~aksk", "minimax.video.prompt"} {
		c := lookup(t, key)
		b := Bound{UpstreamTaskID: "tsk-ctx", UpstreamModel: "MiniMax-H3"}
		done := status(t, c, b, `{"task":{"id":"tsk-ctx","model":"MiniMax-H3","status":"succeeded","created_at":1785702855,"updated_at":1785702884,
			"content":{"prompt":"integrated_multimodal_description: [Shot 1] Cinematic, wide shot."},"duration":5,
			"usage":{"total_tokens":9090,"prompt_tokens":5664,"completion_tokens":3426},"ratio":"16:9","task_type":"h3_context_ir","modality":"text"}}`)
		wantState(t, done, ext.TaskStatusStateSucceeded, "")
		if len(done.Assets) != 1 || done.Assets[0].Role != ext.MediaAssetRoleText || *done.Assets[0].MIMEType != "text/plain; charset=utf-8" {
			t.Fatalf("%s assets = %+v", key, done.Assets)
		}
		text, err := base64.StdEncoding.DecodeString(done.Assets[0].Data)
		if err != nil || string(text) != "integrated_multimodal_description: [Shot 1] Cinematic, wide shot." {
			t.Fatalf("%s text = %q %v", key, text, err)
		}
		if done.Usage == nil || *done.Usage.Tokens.InputTokens.Total != 5664 || *done.Usage.Tokens.OutputTokens.Total != 3426 {
			t.Fatalf("%s usage = %+v", key, done.Usage)
		}
		wantState(t, status(t, c, b, `{"task":{"id":"tsk-ctx","status":"succeeded","content":{},"task_type":"h3_context_ir"}}`), ext.TaskStatusStateFailed, "")
		if _, ok, err := PredictBodyUsage(key, []byte(`{"model":"MiniMax-H3","duration":5}`), SourceFacts{}); ok || err != nil {
			t.Fatalf("%s: a context task is billed by tokens, not by a video prediction (%v)", key, err)
		}
		list, err := c.(Reconciler).EncodeReconcile(b, time.Time{}, time.Time{})
		if err != nil || list.Query.Get("filter.task_type") != "h3_context_ir" {
			t.Fatalf("%s reconcile = %+v %v", key, list, err)
		}
	}
}

func TestBaiduVODRegeneration(t *testing.T) {
	for _, key := range []string{"baiduvod.video.remix", "baiduvod.video.remix~aksk", "minimax.video.remix"} {
		c := lookup(t, key)
		b := Bound{UpstreamTaskID: "tsk-regen", UpstreamModel: "MiniMax-H3"}
		done := status(t, c, b, `{"task":{"id":"424010985738631","model":"MiniMax-H3","status":"succeeded","created_at":1785126000,"updated_at":1785126300,
			"content":{"url":"https://your-cdn.example.com/h3-regenerated-2k-output.mp4"},"resolution":"2K","duration":5,
			"usage":{"total_seconds":5,"input_seconds":0,"output_seconds":5,"input_image_count":0},"ratio":"","task_type":"regeneration","modality":"video"}}`)
		wantState(t, done, ext.TaskStatusStateSucceeded, "")
		wantSegment(t, done, 5000, 2560, 1440)
		usage, ok, err := PredictBodyUsage(key, []byte(`{"model":"MiniMax-H3","source_task_id":"tsk-xxxxxxxxxxxxxxxx","resolution":"2K"}`), SourceFacts{VideoMillis: 6000})
		if err != nil || !ok || len(usage.Ext.VideoOutputs) != 1 || usage.Ext.VideoOutputs[0].Millis != 6000 || *usage.Ext.VideoOutputs[0].Width != 2560 {
			t.Fatalf("%s prediction = %+v %v %v", key, usage, ok, err)
		}
		usage, _, err = PredictBodyUsage(key, []byte(`{"model":"MiniMax-H3","resolution":"2K","content":[]}`), SourceFacts{})
		if err != nil || usage.Ext.VideoOutputs[0].Millis != 15000 {
			t.Fatalf("%s prediction without a source task = %+v %v", key, usage, err)
		}
	}
}

func TestBaiduVODCallbackIsTaken(t *testing.T) {
	c := lookup(t, "baiduvod.video.generate~v2").(CallbackInjector)
	out, client, err := c.InjectCallback([]byte(`{"model":"MiniMax-H3","callback_url":"https://client.example.com/cb"}`), "https://gw.example.com/v1/cchp/callbacks/x")
	if err != nil || client == nil || client.URL != "https://client.example.com/cb" {
		t.Fatalf("callback = %+v %v", client, err)
	}
	if string(out) != `{"model":"MiniMax-H3"}` {
		t.Fatalf("submit body = %s", out)
	}
}

func TestMiniMaxSecondGenerationCancelAndReconcile(t *testing.T) {
	c := lookup(t, "minimax.video.generate~v2")
	b := Bound{UpstreamTaskID: "424010985738629", UpstreamModel: "MiniMax-H3", SubmittedAt: time.Unix(1785225940, 0)}
	cancel, err := c.EncodeCancel(b)
	if err != nil || cancel.EndpointKey != "minimax.video.cancel~v2" || cancel.PathParams["task_id"] != b.UpstreamTaskID {
		t.Fatalf("cancel = %+v %v", cancel, err)
	}
	found, ok, err := c.(Reconciler).MatchReconcile(b, Response{Status: 200, Body: []byte(`{"items":[
		{"id":"424635601932571","model":"MiniMax-H3","status":"succeeded","created_at":1785225940,"task_type":"generation"},
		{"id":"424635601932588","model":"MiniMax-H3-Max","status":"running","created_at":1785225940,"task_type":"generation"}],"total":2}`)})
	if err != nil || !ok || found != "424635601932571" {
		t.Fatalf("reconcile = %q %v %v", found, ok, err)
	}
}
