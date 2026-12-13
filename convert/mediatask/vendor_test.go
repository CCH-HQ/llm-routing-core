// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"bytes"
	"errors"
	"fmt"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"net/http"
	"testing"
	"time"
)

func lookup(t *testing.T, key string) Codec {
	t.Helper()
	c, err := Lookup(key)
	if err != nil {
		t.Fatalf("Lookup(%s): %v", key, err)
	}
	return c
}

func status(t *testing.T, c Codec, b Bound, body string) Snapshot {
	t.Helper()
	snap, err := c.DecodeStatus(b, Response{Status: http.StatusOK, Body: []byte(body)})
	if err != nil {
		t.Fatalf("DecodeStatus(%s): %v", body, err)
	}
	return snap
}

func wantState(t *testing.T, snap Snapshot, want ext.TaskStatusState, class ext.TaskStatusFailureClass) {
	t.Helper()
	if snap.Status.State != want {
		t.Fatalf("state = %s, want %s (snapshot %+v)", snap.Status.State, want, snap.Status)
	}
	if class != "" && (snap.Status.FailureClass == nil || *snap.Status.FailureClass != class) {
		t.Fatalf("failure class = %v, want %s", snap.Status.FailureClass, class)
	}
}

func wantSegment(t *testing.T, snap Snapshot, millis, width, height int64) {
	t.Helper()
	if snap.Usage == nil || len(snap.Usage.Ext.VideoOutputs) == 0 {
		t.Fatalf("usage has no video segment: %+v", snap.Usage)
	}
	seg := snap.Usage.Ext.VideoOutputs[0]
	if seg.Millis != millis || seg.Width == nil || *seg.Width != width || seg.Height == nil || *seg.Height != height {
		t.Fatalf("segment = millis %d width %v height %v, want %d %dx%d", seg.Millis, seg.Width, seg.Height, millis, width, height)
	}
}

func TestEveryAsyncSubmitEndpointHasVendorCodec(t *testing.T) {
	for i := range gen.Endpoints {
		ep := &gen.Endpoints[i]
		if ep.AsyncTask == nil || ep.EndpointType != "video" && ep.EndpointType != "model3d" {
			continue
		}
		c := lookup(t, ep.Key)
		if _, declarative := c.(*Declarative); declarative {
			t.Errorf("%s has no vendor codec", ep.Key)
		}
		if c.SubmitEndpoint() != ep.Key {
			t.Errorf("codec for %s reports submit endpoint %s", ep.Key, c.SubmitEndpoint())
		}
	}
}

func TestOpenAIVideo(t *testing.T) {
	c := lookup(t, "openai.video.generate")
	id, snap, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"id":"video_abc","object":"video","status":"queued","progress":0,"model":"sora-2"}`)})
	if err != nil || id != "video_abc" || snap.Status.State != ext.TaskStatusStateQueued {
		t.Fatalf("submit = %q %+v %v", id, snap.Status, err)
	}
	b := Bound{PublicID: testPublicID, SubmitEndpoint: "openai.video.generate", UpstreamTaskID: id}
	running := status(t, c, b, `{"id":"video_abc","status":"in_progress","progress":42}`)
	wantState(t, running, ext.TaskStatusStateRunning, "")
	if *running.Status.ProgressPpm != 420000 {
		t.Fatalf("progress = %d", *running.Status.ProgressPpm)
	}
	done := status(t, c, b, `{"id":"video_abc","status":"completed","progress":100,"seconds":"8","size":"1792x1024","expires_at":1760003700}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	if len(done.Assets) != 2 || done.Assets[0].Role != ext.MediaAssetRoleVideo || done.Assets[1].Role != ext.MediaAssetRoleThumbnail {
		t.Fatalf("assets = %+v", done.Assets)
	}
	wantSegment(t, done, 8000, 1792, 1024)
	for i, variant := range []string{"video", "thumbnail"} {
		call, err := c.ResolveContent(b, i, done.Assets[i])
		if err != nil || call.EndpointKey != "openai.video.content" || call.Query.Get("variant") != variant || call.PathParams["video_id"] != "video_abc" {
			t.Fatalf("content %d = %+v %v", i, call, err)
		}
	}
	failed := status(t, c, b, `{"id":"video_abc","status":"failed","error":{"code":"moderation_blocked","message":"Your request was blocked by our moderation system."}}`)
	wantState(t, failed, ext.TaskStatusStateFailed, ext.TaskStatusFailureClassContentRejected)
	for _, key := range []string{"openai.video.remix", "openai.video.edit", "openai.video.extend"} {
		if _, ok := lookup(t, key).(*openAIVideo); !ok {
			t.Fatalf("%s is not served by the OpenAI video codec", key)
		}
	}
}

func TestOpenAIVideoReconcile(t *testing.T) {
	c := lookup(t, "openai.video.generate").(Reconciler)
	submitted := time.Unix(1_760_000_000, 0)
	b := Bound{SubmittedAt: submitted, PromptSHA256: PromptDigest("a  wave")}
	call, err := c.EncodeReconcile(b, submitted, submitted)
	if err != nil || call.EndpointKey != "openai.video.list" || call.Query.Get("order") != "desc" {
		t.Fatalf("reconcile call = %+v %v", call, err)
	}
	body := `{"data":[
		{"id":"video_old","created_at":1759990000,"prompt":"a wave"},
		{"id":"video_other","created_at":1760000030,"prompt":"a cat"},
		{"id":"video_hit","created_at":1760000010,"prompt":"a wave"}]}`
	id, found, err := c.MatchReconcile(b, Response{Status: 200, Body: []byte(body)})
	if err != nil || !found || id != "video_hit" {
		t.Fatalf("match = %q %v %v", id, found, err)
	}
	twice := `{"data":[{"id":"a","created_at":1760000010,"prompt":"a wave"},{"id":"b","created_at":1760000020,"prompt":"a wave"}]}`
	if _, found, _ := c.MatchReconcile(b, Response{Status: 200, Body: []byte(twice)}); found {
		t.Fatal("two candidates must not bind")
	}
}

func TestGeminiVeo(t *testing.T) {
	c := lookup(t, "google.video.generate")
	name := "models/veo-3.1-generate-preview/operations/op123"
	id, snap, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"name":"` + name + `"}`)})
	if err != nil || id != name || snap.Status.State != ext.TaskStatusStateQueued {
		t.Fatalf("submit = %q %+v %v", id, snap.Status, err)
	}
	if got := c.ClientTaskID(id, testPublicID); got != "models/veo-3.1-generate-preview/operations/"+testPublicID {
		t.Fatalf("client id = %q", got)
	}
	b := Bound{PublicID: testPublicID, UpstreamTaskID: id, UpstreamModel: "veo-3.1-generate-preview"}
	call, err := c.EncodeStatus(b)
	if err != nil || call.EndpointKey != "google.video.get" || call.PathParams["name"] != name {
		t.Fatalf("status call = %+v %v", call, err)
	}
	wantState(t, status(t, c, b, `{"name":"`+name+`"}`), ext.TaskStatusStateRunning, "")
	uri := "https://generativelanguage.googleapis.com/v1beta/files/abc:download?alt=media"
	done := status(t, c, b, `{"name":"`+name+`","done":true,"response":{"@type":"type.googleapis.com/google.ai.generativelanguage.v1beta.PredictLongRunningResponse","generateVideoResponse":{"generatedSamples":[{"video":{"uri":"`+uri+`"}}]}}}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	if done.Usage != nil {
		t.Fatalf("Veo reports no usage, got %+v", done.Usage)
	}
	content, err := c.ResolveContent(b, 0, done.Assets[0])
	if err != nil || content.URL != uri || !content.Authorize {
		t.Fatalf("content = %+v %v", content, err)
	}
	foreign := ext.MediaAsset{Role: ext.MediaAssetRoleVideo, UpstreamURL: text("https://cdn.example.com/v.mp4")}
	if content, _ := c.ResolveContent(b, 0, foreign); content.Authorize {
		t.Fatal("the API key must not go to a foreign host")
	}
	filtered := status(t, c, b, `{"name":"`+name+`","done":true,"response":{"generateVideoResponse":{"raiMediaFilteredCount":1,"raiMediaFilteredReasons":["child safety"]}}}`)
	wantState(t, filtered, ext.TaskStatusStateFailed, ext.TaskStatusFailureClassContentRejected)
	failed := status(t, c, b, `{"name":"`+name+`","done":true,"error":{"code":8,"status":"RESOURCE_EXHAUSTED","message":"Quota exceeded"}}`)
	wantState(t, failed, ext.TaskStatusStateFailed, ext.TaskStatusFailureClassUpstreamQuota)
	injected, client, err := c.(CallbackInjector).InjectCallback([]byte(`{"instances":[{"prompt":"x"}],"webhookConfig":{"uris":["https://client.example/veo"],"user_metadata":{"k":"v"}}}`), "https://gw.example.com/cb")
	if err != nil || gjson.GetBytes(injected, "webhookConfig.uris.0").String() != "https://gw.example.com/cb" ||
		gjson.GetBytes(injected, "webhookConfig.user_metadata").Exists() || client == nil || client.URL != "https://client.example/veo" {
		t.Fatalf("injected = %s %+v %v", injected, client, err)
	}
	stripped, client, err := c.(CallbackInjector).InjectCallback([]byte(`{"instances":[{"prompt":"x"}],"webhook_config":{"uris":["https://client.example/snake"]}}`), "")
	if err != nil || gjson.GetBytes(stripped, "webhook_config").Exists() || gjson.GetBytes(stripped, "webhookConfig").Exists() ||
		client == nil || client.URL != "https://client.example/snake" || *client.WireField != "webhook_config.uris" {
		t.Fatalf("stripped = %s %+v %v", stripped, client, err)
	}
}

func TestVertexVeo(t *testing.T) {
	c := lookup(t, "google.video.generate~vertex")
	name := "projects/p1/locations/us-central1/publishers/google/models/veo-3.1-fast-generate-001/operations/op9"
	b := Bound{PublicID: testPublicID, UpstreamTaskID: name, UpstreamModel: "veo-3.1-fast-generate-001"}
	call, err := c.EncodeStatus(b)
	if err != nil || call.EndpointKey != "google.video.get~vertex" || gjson.GetBytes(call.Body, "operationName").String() != name ||
		call.PathParams["project"] != "p1" || call.PathParams["location"] != "us-central1" || call.PathParams["model"] != "veo-3.1-fast-generate-001" {
		t.Fatalf("status call = %+v %v", call, err)
	}
	done := status(t, c, b, `{"name":"`+name+`","done":true,"response":{"videos":[{"gcsUri":"gs://bucket/out/sample_0.mp4","mimeType":"video/mp4"},{"bytesBase64Encoded":"AAAA","mimeType":"video/mp4"}]}}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	if len(done.Assets) != 2 || done.Assets[1].Data != "AAAA" {
		t.Fatalf("assets = %+v", done.Assets)
	}
	content, err := c.ResolveContent(b, 0, done.Assets[0])
	if err != nil || content.URL != "https://storage.googleapis.com/bucket/out/sample_0.mp4" || !content.Authorize {
		t.Fatalf("content = %+v %v", content, err)
	}
	filtered := status(t, c, b, `{"name":"`+name+`","done":true,"response":{"raiMediaFilteredCount":2}}`)
	wantState(t, filtered, ext.TaskStatusStateFailed, ext.TaskStatusFailureClassContentRejected)
}

func TestXAIVideo(t *testing.T) {
	c := lookup(t, "xai.video.generate")
	id, _, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"request_id":"req-1"}`)})
	if err != nil || id != "req-1" {
		t.Fatalf("submit = %q %v", id, err)
	}
	b := Bound{UpstreamTaskID: id}
	pending, err := c.DecodeStatus(b, Response{Status: http.StatusAccepted})
	if err != nil || pending.Status.State != ext.TaskStatusStateRunning {
		t.Fatalf("202 = %+v %v", pending.Status, err)
	}
	done := status(t, c, b, `{"status":"done","model":"grok-imagine-video","video":{"url":"https://vidgen.x.ai/v.mp4","duration":6},"usage":{"cost_in_usd_ticks":4800000000}}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")

	if *done.Assets[0].DurationMillis != 6000 || done.Usage == nil || !done.Usage.IsZero() {
		t.Fatalf("done = %+v usage %+v", done.Assets[0], done.Usage)
	}
	if micros, ok := done.Usage.UpstreamReportedCost(); !ok || micros != 480_000 {
		t.Fatalf("reported cost = %d %v, want 480000 micros", micros, ok)
	}
	unreported := status(t, c, b, `{"status":"done","video":{"url":"https://vidgen.x.ai/v.mp4","duration":6}}`)
	if unreported.Usage != nil {
		t.Fatalf("no usage object must give no usage: %+v", unreported.Usage)
	}
	wantState(t, status(t, c, b, `{"status":"done","video":{"url":"https://vidgen.x.ai/v.mp4","respect_moderation":false}}`), ext.TaskStatusStateFailed, ext.TaskStatusFailureClassContentRejected)
	wantState(t, status(t, c, b, `{"status":"expired"}`), ext.TaskStatusStateExpired, ext.TaskStatusFailureClassUpstreamExpired)
	wantState(t, status(t, c, b, `{"status":"failed","error":{"code":"internal_error","message":"boom"}}`), ext.TaskStatusStateFailed, ext.TaskStatusFailureClassUpstreamServerError)
	running := status(t, c, b, `{"status":"pending","progress":30}`)
	if *running.Status.ProgressPpm != 300000 {
		t.Fatalf("progress = %d", *running.Status.ProgressPpm)
	}
}

func TestDashScopeVideo(t *testing.T) {
	c := lookup(t, "dashscope.video.generate")
	id, snap, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"output":{"task_status":"PENDING","task_id":"t-1"},"request_id":"r"}`)})
	if err != nil || id != "t-1" || snap.Status.State != ext.TaskStatusStateQueued {
		t.Fatalf("submit = %q %+v %v", id, snap.Status, err)
	}
	b := Bound{UpstreamTaskID: id}
	wantState(t, status(t, c, b, `{"output":{"task_id":"t-1","task_status":"RUNNING"}}`), ext.TaskStatusStateRunning, "")
	done := status(t, c, b, `{"output":{"task_id":"t-1","task_status":"SUCCEEDED","video_url":"https://dashscope-result.oss.example/v.mp4"},"usage":{"duration":5,"output_video_duration":5,"SR":1080,"ratio":"9:16","video_count":1}}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	wantSegment(t, done, 5000, 1080, 1920)
	sized := status(t, c, b, `{"output":{"task_status":"SUCCEEDED","video_url":"https://x/v.mp4"},"usage":{"duration":4,"size":"1280*720","video_count":2}}`)
	wantSegment(t, sized, 4000, 1280, 720)
	if len(sized.Usage.Ext.VideoOutputs) != 2 {
		t.Fatalf("two videos must give two segments: %+v", sized.Usage.Ext.VideoOutputs)
	}
	wantState(t, status(t, c, b, `{"output":{"task_status":"FAILED","code":"DataInspectionFailed","message":"Input data may contain inappropriate content."}}`), ext.TaskStatusStateFailed, ext.TaskStatusFailureClassContentRejected)
	wantState(t, status(t, c, b, `{"output":{"task_status":"CANCELED"}}`), ext.TaskStatusStateCancelled, ext.TaskStatusFailureClassCancelled)
	wantState(t, status(t, c, b, `{"output":{"task_status":"UNKNOWN"}}`), ext.TaskStatusStateExpired, ext.TaskStatusFailureClassUpstreamExpired)
	cancel, err := c.EncodeCancel(b)
	if err != nil || cancel.EndpointKey != "dashscope.video.cancel" || cancel.PathParams["task_id"] != "t-1" {
		t.Fatalf("cancel = %+v %v", cancel, err)
	}
}

func TestDashScopeVideoReconcile(t *testing.T) {
	r := lookup(t, "dashscope.video.generate").(Reconciler)
	b := Bound{UpstreamModel: "wan2.7-t2v", SubmittedAt: time.Date(2026, 10, 20, 4, 0, 0, 0, time.UTC)}
	from, to := ReconcileWindow(b)
	call, err := r.EncodeReconcile(b, from, to)
	if err != nil || call.EndpointKey != "dashscope.video.list" {
		t.Fatalf("reconcile call = %+v %v", call, err)
	}
	if call.Query.Get("start_time") != "20261020115900" || call.Query.Get("end_time") != "20261020120500" || call.Query.Get("model_name") != "wan2.7-t2v" || call.Query.Get("page_size") != "100" {
		t.Fatalf("reconcile query = %v", call.Query)
	}
	submitted := b.SubmittedAt.UnixMilli()
	list := func(items string) Response {
		return Response{Status: 200, Body: []byte(`{"request_id":"r","data":[` + items + `],"total":2,"total_page":1,"page_no":1,"page_size":100}`)}
	}
	found, ok, err := r.MatchReconcile(b, list(fmt.Sprintf(`{"task_id":"t-old","model_name":"wan2.7-t2v","gmt_create":%d,"status":"SUCCEEDED"},{"task_id":"t-1","model_name":"wan2.7-t2v","gmt_create":%d,"status":"RUNNING"}`, submitted-time.Hour.Milliseconds(), submitted+2000)))
	if err != nil || !ok || found != "t-1" {
		t.Fatalf("reconcile = %q %v %v", found, ok, err)
	}
	if _, ok, _ := r.MatchReconcile(b, list(fmt.Sprintf(`{"task_id":"t-1","model_name":"wan2.7-t2v","gmt_create":%d},{"task_id":"t-2","model_name":"wan2.7-t2v","gmt_create":%d}`, submitted+1000, submitted+3000))); ok {
		t.Fatal("two candidates in the window must not be claimed")
	}
	if _, ok, _ := r.MatchReconcile(b, list(fmt.Sprintf(`{"task_id":"t-9","model_name":"wan2.2-t2v","gmt_create":%d}`, submitted+1000))); ok {
		t.Fatal("a task of another model must not be claimed")
	}
}

func TestArkVideo(t *testing.T) {
	c := lookup(t, "ark.video.generate")
	id, _, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"id":"cgt-1"}`)})
	if err != nil || id != "cgt-1" {
		t.Fatalf("submit = %q %v", id, err)
	}
	b := Bound{UpstreamTaskID: id, UpstreamModel: "doubao-seedance-1-0-pro-250528"}
	done := status(t, c, b, `{"id":"cgt-1","model":"doubao-seedance-1-0-pro-250528","status":"succeeded","content":{"video_url":"https://ark.example/v.mp4","last_frame_url":"https://ark.example/l.png"},"usage":{"completion_tokens":246840,"total_tokens":246840},"created_at":1760000000,"resolution":"1080p","ratio":"16:9","duration":5,"framespersecond":24}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")

	if done.Usage == nil || *done.Usage.Ext.VideoOutputTokens != 246840 || done.Usage.OutputTokens() != 246840 || done.Usage.InputTokens() != 0 {
		t.Fatalf("usage = %+v", done.Usage)
	}
	withPrompt := status(t, c, b, `{"id":"cgt-1","status":"succeeded","content":{"video_url":"https://ark.example/v.mp4"},"usage":{"completion_tokens":1000,"total_tokens":1200}}`)
	if withPrompt.Usage == nil || withPrompt.Usage.OutputTokens() != 1000 || withPrompt.Usage.InputTokens() != 200 {
		t.Fatalf("usage with input tokens = %+v", withPrompt.Usage)
	}

	if got := done.Usage.OutputTokens(); got != 246840 {
		t.Fatalf("output tokens = %d, want the video tokens", got)
	}
	wantSegment(t, done, 5000, 1920, 1080)
	if len(done.Assets) != 2 || done.Assets[1].Role != ext.MediaAssetRoleImage {
		t.Fatalf("assets = %+v", done.Assets)
	}
	for raw, want := range map[string]ext.TaskStatusState{"queued": ext.TaskStatusStateQueued, "running": ext.TaskStatusStateRunning, "cancelled": ext.TaskStatusStateCancelled, "expired": ext.TaskStatusStateExpired} {
		wantState(t, status(t, c, b, `{"id":"cgt-1","status":"`+raw+`"}`), want, "")
	}
	wantState(t, status(t, c, b, `{"id":"cgt-1","status":"failed","error":{"code":"OutputVideoSensitiveContentDetected","message":"The output video may contain sensitive information."}}`), ext.TaskStatusStateFailed, ext.TaskStatusFailureClassContentRejected)
	injected, client, err := c.(CallbackInjector).InjectCallback([]byte(`{"model":"m","callback_url":"https://client.example/cb"}`), "https://gw.example.com/cb")
	if err != nil || gjson.GetBytes(injected, "callback_url").String() != "https://gw.example.com/cb" || client == nil || client.URL != "https://client.example/cb" {
		t.Fatalf("injected = %s %+v %v", injected, client, err)
	}
	stripped, client, err := c.(CallbackInjector).InjectCallback([]byte(`{"model":"m","callback_url":"https://client.example/cb"}`), "")
	if err != nil || gjson.GetBytes(stripped, "callback_url").Exists() || client == nil || *client.WireField != "callback_url" {
		t.Fatalf("stripped = %s %+v %v", stripped, client, err)
	}
	if _, client, err := c.(CallbackInjector).InjectCallback([]byte(`{"model":"m"}`), "https://gw.example.com/cb"); err != nil || client != nil {
		t.Fatalf("no client callback = %+v %v", client, err)
	}
	if id, ok := c.(CallbackBinder).CallbackUpstreamTaskID(nil, []byte(`{"id":"cgt-1","status":"succeeded"}`)); !ok || id != "cgt-1" {
		t.Fatalf("callback id = %q %v", id, ok)
	}
	r := c.(Reconciler)
	b.SubmittedAt = time.Unix(1_760_000_000, 0)
	call, err := r.EncodeReconcile(b, time.Time{}, time.Time{})
	if err != nil || call.EndpointKey != "ark.video.list" || call.Query.Get("filter.model") != b.UpstreamModel {
		t.Fatalf("reconcile call = %+v %v", call, err)
	}
	found, ok, err := r.MatchReconcile(b, Response{Status: 200, Body: []byte(`{"items":[{"id":"cgt-old","model":"doubao-seedance-1-0-pro-250528","created_at":1759000000},{"id":"cgt-1","model":"doubao-seedance-1-0-pro-250528","created_at":1760000003}],"total":2}`)})
	if err != nil || !ok || found != "cgt-1" {
		t.Fatalf("reconcile = %q %v %v", found, ok, err)
	}
}

func TestKlingVideo(t *testing.T) {
	c := lookup(t, "kling.video.generate~image2video")
	id, _, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"code":0,"message":"SUCCEED","request_id":"r","data":{"task_id":"k-1","task_status":"submitted","created_at":1760000000000}}`)})
	if err != nil || id != "k-1" {
		t.Fatalf("submit = %q %v", id, err)
	}
	b := Bound{UpstreamTaskID: id}
	call, err := c.EncodeStatus(b)
	if err != nil || call.EndpointKey != "kling.video.get~image2video" || call.PathParams["task_id"] != "k-1" {
		t.Fatalf("status call = %+v %v", call, err)
	}
	wantState(t, status(t, c, b, `{"code":0,"data":{"task_id":"k-1","task_status":"processing"}}`), ext.TaskStatusStateRunning, "")
	done := status(t, c, b, `{"code":0,"data":{"task_id":"k-1","task_status":"succeed","final_unit_deduction":"2.5","task_result":{"videos":[{"id":"v","url":"https://kling.example/v.mp4","duration":"5.1"}]}}}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	if *done.Assets[0].DurationMillis != 5100 {
		t.Fatalf("duration = %d", *done.Assets[0].DurationMillis)
	}
	wantState(t, status(t, c, b, `{"code":0,"data":{"task_id":"k-1","task_status":"failed","task_status_msg":"Failure to pass the risk control system"}}`), ext.TaskStatusStateFailed, ext.TaskStatusFailureClassContentRejected)
	if id, ok := c.(CallbackBinder).CallbackUpstreamTaskID(nil, []byte(`{"task_id":"k-1","task_status":"succeed"}`)); !ok || id != "k-1" {
		t.Fatalf("callback id = %q %v", id, ok)
	}
}

func TestMiniMaxV1(t *testing.T) {
	c := lookup(t, "minimax.video.generate")
	id, _, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"task_id":"106916112212032","base_resp":{"status_code":0,"status_msg":"success"}}`)})
	if err != nil || id != "106916112212032" {
		t.Fatalf("submit = %q %v", id, err)
	}
	if _, _, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"task_id":"","base_resp":{"status_code":1008,"status_msg":"insufficient balance"}}`)}); err == nil {
		t.Fatal("a rejected submission must fail")
	}
	b := Bound{UpstreamTaskID: id}
	call, err := c.EncodeStatus(b)
	if err != nil || call.EndpointKey != "minimax.video.get" || call.Query.Get("task_id") != id {
		t.Fatalf("status call = %+v %v", call, err)
	}
	for _, raw := range []string{"Preparing", "Queueing"} {
		wantState(t, status(t, c, b, `{"task_id":"x","status":"`+raw+`","base_resp":{"status_code":0}}`), ext.TaskStatusStateQueued, "")
	}
	wantState(t, status(t, c, b, `{"status":"Processing","base_resp":{"status_code":0}}`), ext.TaskStatusStateRunning, "")
	done := status(t, c, b, `{"task_id":"x","status":"Success","file_id":"205258526306433","video_width":1366,"video_height":768,"base_resp":{"status_code":0,"status_msg":"success"}}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	if done.Usage != nil || *done.Assets[0].UpstreamFileID != "205258526306433" || *done.Assets[0].Width != 1366 {
		t.Fatalf("done = %+v usage %+v", done.Assets[0], done.Usage)
	}
	content, err := c.ResolveContent(b, 0, done.Assets[0])
	if err != nil || content.EndpointKey != "minimax.video.content" || content.Query.Get("file_id") != "205258526306433" {
		t.Fatalf("content = %+v %v", content, err)
	}
	located, err := c.(ContentLocator).LocateContent(b, 0, done.Assets[0], Response{Status: 200, Body: []byte(`{"file":{"file_id":205258526306433,"bytes":5896337,"download_url":"https://minimax-cdn.example/v.mp4"},"base_resp":{"status_code":0}}`)})
	if err != nil || located.URL != "https://minimax-cdn.example/v.mp4" || located.Authorize {
		t.Fatalf("located = %+v %v", located, err)
	}
	wantState(t, status(t, c, b, `{"status":"Fail","base_resp":{"status_code":0}}`), ext.TaskStatusStateFailed, "")
	answer, contentType, ok := c.(CallbackAnswerer).CallbackAnswer(nil, []byte(`{"challenge":"abc"}`))
	if !ok || contentType != "application/json" || !bytes.Equal(answer, []byte(`{"challenge":"abc"}`)) {
		t.Fatalf("challenge answer = %s %s %v", answer, contentType, ok)
	}
	if _, _, ok := c.(CallbackAnswerer).CallbackAnswer(nil, []byte(`{"task_id":"x","status":"success"}`)); ok {
		t.Fatal("a status callback is not a challenge")
	}
}

func TestMiniMaxV2(t *testing.T) {
	c := lookup(t, "minimax.video.generate~v2")
	b := Bound{UpstreamTaskID: "t2"}
	call, err := c.EncodeStatus(b)
	if err != nil || call.EndpointKey != "minimax.video.get~v2" || call.PathParams["task_id"] != "t2" {
		t.Fatalf("status call = %+v %v", call, err)
	}
	done := status(t, c, b, `{"task":{"id":"t2","status":"succeeded","content":{"url":"https://minimax.example/v.mp4"},"resolution":"768P","duration":6,"ratio":"16:9","usage":{"total_seconds":6,"output_seconds":6}}}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	wantSegment(t, done, 6000, 1366, 768)
	wantState(t, status(t, c, b, `{"task":{"id":"t2","status":"failed","error":{"code":1026,"message":"video description contains sensitive content"}}}`), ext.TaskStatusStateFailed, ext.TaskStatusFailureClassContentRejected)
	wantState(t, status(t, c, b, `{"task":{"id":"t2","status":"cancelled"}}`), ext.TaskStatusStateCancelled, "")
}

func TestRunwayVideo(t *testing.T) {
	c := lookup(t, "runway.video.generate")
	b := Bound{UpstreamTaskID: "17f20503-6c24-4c16-946b-35dbbce2af2f"}
	wantState(t, status(t, c, b, `{"id":"x","status":"THROTTLED"}`), ext.TaskStatusStateQueued, "")
	running := status(t, c, b, `{"id":"x","status":"RUNNING","progress":0.25}`)
	if *running.Status.ProgressPpm != 250000 {
		t.Fatalf("progress = %d", *running.Status.ProgressPpm)
	}
	done := status(t, c, b, `{"id":"x","status":"SUCCEEDED","output":["https://dnznrvs05pmza.cloudfront.net/v.mp4"],"estimatedCost":{"credits":60},"cost":{"credits":50}}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")

	if micros, ok := done.Usage.UpstreamReportedCost(); !ok || micros != 500_000 || !done.Usage.IsZero() {
		t.Fatalf("reported cost = %d %v usage %+v, want 500000 micros only", micros, ok, done.Usage)
	}
	if bare := status(t, c, b, `{"id":"x","status":"SUCCEEDED","output":["https://dnznrvs05pmza.cloudfront.net/v.mp4"]}`); bare.Usage != nil {
		t.Fatalf("no cost object must give no usage: %+v", bare.Usage)
	}
	wantState(t, status(t, c, b, `{"id":"x","status":"FAILED","failure":"Content moderation","failureCode":"SAFETY.INPUT.IMAGE"}`), ext.TaskStatusStateFailed, ext.TaskStatusFailureClassContentRejected)
	wantState(t, status(t, c, b, `{"id":"x","status":"FAILED","failure":"internal","failureCode":"INTERNAL.BAD_OUTPUT.CODE01"}`), ext.TaskStatusStateFailed, ext.TaskStatusFailureClassUpstreamServerError)
	wantState(t, status(t, c, b, `{"id":"x","status":"CANCELLED"}`), ext.TaskStatusStateCancelled, "")
}

func TestLumaVideo(t *testing.T) {
	c := lookup(t, "luma.video.generate")
	id, snap, err := c.DecodeSubmit(Response{Status: 201, Body: []byte(`{"id":"g-1","state":"queued","created_at":"2026-10-08T12:00:00Z"}`)})
	if err != nil || id != "g-1" || snap.Status.State != ext.TaskStatusStateQueued {
		t.Fatalf("submit = %q %+v %v", id, snap.Status, err)
	}
	b := Bound{UpstreamTaskID: id}
	wantState(t, status(t, c, b, `{"id":"g-1","state":"dreaming"}`), ext.TaskStatusStateRunning, "")
	done := status(t, c, b, `{"id":"g-1","state":"completed","assets":{"video":"https://storage.cdn-luma.com/v.mp4","image":"https://storage.cdn-luma.com/i.jpg"},"request":{"model":"ray-2","resolution":"720p","duration":"5s","aspect_ratio":"16:9"}}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	wantSegment(t, done, 5000, 1280, 720)
	wantState(t, status(t, c, b, `{"id":"g-1","state":"failed","failure_reason":"Prompt not allowed because it contains sensitive content"}`), ext.TaskStatusStateFailed, ext.TaskStatusFailureClassContentRejected)
}

func TestReplicatePrediction(t *testing.T) {
	c := lookup(t, "replicate.video.generate")
	id, snap, err := c.DecodeSubmit(Response{Status: 201, Body: []byte(`{"id":"rp-1","model":"wavespeedai/wan-2.1-i2v-480p","status":"starting","created_at":"2026-10-08T12:00:01Z"}`)})
	if err != nil || id != "rp-1" || snap.Status.State != ext.TaskStatusStateQueued {
		t.Fatalf("submit = %q %+v %v", id, snap.Status, err)
	}
	b := Bound{UpstreamTaskID: id, UpstreamModel: "wavespeedai/wan-2.1-i2v-480p", SubmittedAt: time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC), PromptSHA256: PromptDigest("a dog")}
	done := status(t, c, b, `{"id":"rp-1","status":"succeeded","output":"https://replicate.delivery/v.mp4","metrics":{"predict_time":42.1}}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	if len(done.Assets) != 1 || done.Assets[0].Role != ext.MediaAssetRoleVideo {
		t.Fatalf("assets = %+v", done.Assets)
	}
	many := status(t, c, b, `{"id":"rp-1","status":"succeeded","output":["https://replicate.delivery/a.mp4","https://replicate.delivery/b.mp4"]}`)
	if len(many.Assets) != 2 || *many.Assets[1].Index != 1 {
		t.Fatalf("assets = %+v", many.Assets)
	}
	wantState(t, status(t, c, b, `{"id":"rp-1","status":"aborted"}`), ext.TaskStatusStateFailed, "")
	wantState(t, status(t, c, b, `{"id":"rp-1","status":"canceled"}`), ext.TaskStatusStateCancelled, "")
	injected, client, err := c.(CallbackInjector).InjectCallback([]byte(`{"version":"m","input":{},"webhook":"https://client.example","webhook_events_filter":["start","completed"]}`), "https://gw.example.com/cb")
	if err != nil || gjson.GetBytes(injected, "webhook").String() != "https://gw.example.com/cb" || gjson.GetBytes(injected, "webhook_events_filter.#").Int() != 1 ||
		gjson.GetBytes(injected, "webhook_events_filter.0").String() != "completed" || client == nil || client.URL != "https://client.example" {
		t.Fatalf("injected = %s %+v %v", injected, client, err)
	}
	stripped, _, err := c.(CallbackInjector).InjectCallback([]byte(`{"version":"m","input":{},"webhook":"https://client.example","webhook_events_filter":["completed"]}`), "")
	if err != nil || gjson.GetBytes(stripped, "webhook").Exists() || gjson.GetBytes(stripped, "webhook_events_filter").Exists() {
		t.Fatalf("stripped = %s %v", stripped, err)
	}
	found, ok, err := c.(Reconciler).MatchReconcile(b, Response{Status: 200, Body: []byte(`{"results":[
		{"id":"other-model","model":"someone/else","created_at":"2026-10-08T12:00:02Z","input":{"prompt":"a dog"}},
		{"id":"rp-1","model":"wavespeedai/wan-2.1-i2v-480p","created_at":"2026-10-08T12:00:01Z","input":{"prompt":"a dog"}}]}`)})
	if err != nil || !ok || found != "rp-1" {
		t.Fatalf("reconcile = %q %v %v", found, ok, err)
	}
}

func TestReplicateModel3D(t *testing.T) {
	c := lookup(t, "replicate.model3d.generate")
	b := Bound{UpstreamTaskID: "rp-3d", UpstreamModel: "firtoz/trellis"}
	done := status(t, c, b, `{"id":"rp-3d","status":"succeeded","output":{"color_video":"https://replicate.delivery/c.mp4","model_file":"https://replicate.delivery/m.glb?x=1","no_background_images":["https://replicate.delivery/p.png"]}}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	if len(done.Assets) != 3 || done.Assets[0].Role != ext.MediaAssetRoleMesh || *done.Assets[0].Format != "glb" || *done.Assets[0].MIMEType != "model/gltf-binary" ||
		done.Assets[1].Role != ext.MediaAssetRolePreviewVideo || done.Assets[2].Role != ext.MediaAssetRoleThumbnail {
		t.Fatalf("assets = %+v", done.Assets)
	}
	if done.Usage == nil || *done.Usage.Ext.Model3dOutputCount != 1 {
		t.Fatalf("usage = %+v", done.Usage)
	}
}

func TestTripoModel3D(t *testing.T) {
	c := lookup(t, "tripo.model3d.generate")
	id, _, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"code":0,"data":{"task_id":"tp-1"}}`)})
	if err != nil || id != "tp-1" {
		t.Fatalf("submit = %q %v", id, err)
	}
	b := Bound{UpstreamTaskID: id}
	running := status(t, c, b, `{"code":0,"data":{"task_id":"tp-1","status":"running","progress":60}}`)
	if *running.Status.ProgressPpm != 600000 {
		t.Fatalf("progress = %d", *running.Status.ProgressPpm)
	}
	done := status(t, c, b, `{"code":0,"data":{"task_id":"tp-1","status":"success","progress":100,"credits_consumed":20,"output":{"pbr_model":"https://tripo.example/p.glb","rendered_image":"https://tripo.example/r.webp"}}}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	if len(done.Assets) != 2 || done.Assets[0].Role != ext.MediaAssetRoleMesh || *done.Assets[0].MIMEType != "model/gltf-binary" || done.Assets[1].Role != ext.MediaAssetRoleThumbnail {
		t.Fatalf("assets = %+v", done.Assets)
	}
	if done.Usage == nil || *done.Usage.Ext.Model3dCreditsMilli != 20000 || *done.Usage.Ext.Model3dOutputCount != 1 {
		t.Fatalf("usage = %+v", done.Usage)
	}
	wantState(t, status(t, c, b, `{"code":0,"data":{"task_id":"tp-1","status":"banned"}}`), ext.TaskStatusStateFailed, ext.TaskStatusFailureClassContentRejected)
	wantState(t, status(t, c, b, `{"code":0,"data":{"task_id":"tp-1","status":"expired"}}`), ext.TaskStatusStateExpired, "")
	wantState(t, status(t, c, b, `{"code":0,"data":{"task_id":"tp-1","status":"cancelled"}}`), ext.TaskStatusStateCancelled, "")
}

func TestMeshyModel3D(t *testing.T) {
	c := lookup(t, "meshy.model3d.generate~image")
	id, _, err := c.DecodeSubmit(Response{Status: 202, Body: []byte(`{"result":"0193bfc5-ee4f-73f8-8525-44b398884ce9"}`)})
	if err != nil || id != "0193bfc5-ee4f-73f8-8525-44b398884ce9" {
		t.Fatalf("submit = %q %v", id, err)
	}
	b := Bound{UpstreamTaskID: id}
	call, err := c.EncodeStatus(b)
	if err != nil || call.EndpointKey != "meshy.model3d.get~image" || call.PathParams["id"] != id {
		t.Fatalf("status call = %+v %v", call, err)
	}
	done := status(t, c, b, `{"id":"`+id+`","status":"SUCCEEDED","progress":100,"consumed_credits":30,"model_urls":{"glb":"https://assets.meshy.ai/m.glb","fbx":"https://assets.meshy.ai/m.fbx","usdz":"https://assets.meshy.ai/m.usdz"},"thumbnail_url":"https://assets.meshy.ai/t.png"}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	if len(done.Assets) != 4 || *done.Assets[0].Format != "glb" || *done.Assets[1].Format != "fbx" || done.Assets[3].Role != ext.MediaAssetRoleThumbnail {
		t.Fatalf("assets = %+v", done.Assets)
	}
	if *done.Usage.Ext.Model3dCreditsMilli != 30000 {
		t.Fatalf("usage = %+v", done.Usage)
	}
	wantState(t, status(t, c, b, `{"id":"x","status":"FAILED","task_error":{"message":"The input image is not supported"}}`), ext.TaskStatusStateFailed, ext.TaskStatusFailureClassInvalidRequest)
	wantState(t, status(t, c, b, `{"id":"x","status":"CANCELED"}`), ext.TaskStatusStateCancelled, "")
}

func TestMeshyModel3DReconcile(t *testing.T) {
	submitted := time.Date(2026, 10, 20, 4, 0, 0, 0, time.UTC)
	text := lookup(t, "meshy.model3d.generate").(Reconciler)
	b := Bound{SubmittedAt: submitted, PromptSHA256: PromptDigest("a small wooden chair")}
	call, err := text.EncodeReconcile(b, time.Time{}, time.Time{})
	if err != nil || call.EndpointKey != "meshy.model3d.list" || call.Query.Get("sort_by") != "-created_at" || call.Query.Get("page_size") != "100" {
		t.Fatalf("reconcile call = %+v %v", call, err)
	}
	at := submitted.UnixMilli()
	body := fmt.Sprintf(`[{"id":"m-2","prompt":"a red car","created_at":%d,"status":"IN_PROGRESS"},{"id":"m-1","prompt":"a small wooden chair","created_at":%d,"status":"IN_PROGRESS"},{"id":"m-old","prompt":"a small wooden chair","created_at":%d,"status":"SUCCEEDED"}]`, at+1500, at+1000, at-time.Hour.Milliseconds())
	found, ok, err := text.MatchReconcile(b, Response{Status: 200, Body: []byte(body)})
	if err != nil || !ok || found != "m-1" {
		t.Fatalf("reconcile = %q %v %v", found, ok, err)
	}
	if _, _, err := text.MatchReconcile(b, Response{Status: 200, Body: []byte(`{"message":"Unauthorized"}`)}); err == nil {
		t.Fatal("a list answer that is not an array must be an error")
	}

	image := lookup(t, "meshy.model3d.generate~image").(Reconciler)
	call, err = image.EncodeReconcile(b, time.Time{}, time.Time{})
	if err != nil || call.EndpointKey != "meshy.model3d.list~image" {
		t.Fatalf("image reconcile call = %+v %v", call, err)
	}

	found, ok, err = image.MatchReconcile(b, Response{Status: 200, Body: []byte(fmt.Sprintf(`[{"id":"i-1","created_at":%d}]`, at+800))})
	if err != nil || !ok || found != "i-1" {
		t.Fatalf("image reconcile = %q %v %v", found, ok, err)
	}
}

func TestVendorAnswersThatAreNotJSON(t *testing.T) {
	for _, key := range []string{"openai.video.generate", "google.video.generate", "dashscope.video.generate", "ark.video.generate", "kling.video.generate", "minimax.video.generate", "runway.video.generate", "luma.video.generate", "replicate.video.generate", "tripo.model3d.generate", "meshy.model3d.generate"} {
		c := lookup(t, key)
		if _, err := c.DecodeStatus(Bound{UpstreamTaskID: "x"}, Response{Status: 200, Body: []byte("<html>")}); err == nil {
			t.Errorf("%s accepted a non-JSON status answer", key)
		}
		if _, _, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{}`)}); err == nil {
			t.Errorf("%s accepted a submit answer without a task id", key)
		}
	}
}

func TestClassifyFailure(t *testing.T) {
	cases := map[[2]string]ext.TaskStatusFailureClass{
		{"", "Rate limit exceeded"}:               ext.TaskStatusFailureClassUpstreamQuota,
		{"InvalidParameter", "duration is wrong"}: ext.TaskStatusFailureClassInvalidRequest,
		{"", "request timed out"}:                 ext.TaskStatusFailureClassUpstreamTimeout,
		{"", "something broke"}:                   ext.TaskStatusFailureClassUpstreamServerError,
		{"SAFETY.INPUT.TEXT", ""}:                 ext.TaskStatusFailureClassContentRejected,
	}
	for in, want := range cases {
		if got := ClassifyFailure(in[0], in[1]); got != want {
			t.Errorf("ClassifyFailure(%q, %q) = %s, want %s", in[0], in[1], got, want)
		}
	}
}

func TestErrorsAreCodecErrors(t *testing.T) {
	_, _, err := lookup(t, "ark.video.generate").DecodeSubmit(Response{Status: 200, Body: []byte(`{}`)})
	var ce *codecError
	if !errors.As(err, &ce) {
		t.Fatalf("err = %v", err)
	}
}

func TestTripoUnknownNonTerminalConsumedCreditAndFBXFormat(t *testing.T) {
	t.Parallel()
	tripo := lookup(t, "tripo.model3d.generate")

	snap, err := tripo.DecodeStatus(Bound{}, Response{Status: http.StatusOK, Body: []byte(`{"code":0,"data":{"status":"unknown","progress":15}}`)})
	require.NoError(t, err)
	require.Equal(t, ext.TaskStatusStateRunning, snap.Status.State)

	snap, err = tripo.DecodeStatus(Bound{}, Response{
		Status: http.StatusOK,
		Body:   []byte(`{"code":0,"data":{"status":"success","consumed_credit":35,"output":{"model_url":"https://cdn.tripo3d.ai/out/mesh.fbx?sig=1","rendered_image_url":"https://cdn.tripo3d.ai/out/preview.png"}}}`),
	})
	require.NoError(t, err)
	require.Equal(t, ext.TaskStatusStateSucceeded, snap.Status.State)
	require.NotNil(t, snap.Usage)
	require.EqualValues(t, 35_000, *snap.Usage.Ext.Model3dCreditsMilli)
	require.Len(t, snap.Assets, 2)
	require.Equal(t, "fbx", *snap.Assets[0].Format)
	require.Equal(t, ext.MediaAssetRoleThumbnail, snap.Assets[1].Role)

	snap, err = tripo.DecodeStatus(Bound{}, Response{
		Status: http.StatusOK,
		Body:   []byte(`{"code":0,"data":{"status":"failed","error_code":2008,"error_message":"unsafe input"}}`),
	})
	require.NoError(t, err)
	require.Equal(t, ext.TaskStatusStateFailed, snap.Status.State)
	require.NotNil(t, snap.Status.FailureClass)
	require.Equal(t, ext.TaskStatusFailureClassContentRejected, *snap.Status.FailureClass)
}

func TestFalClientAppPreservesOwnerAndCancelStatuses(t *testing.T) {
	t.Parallel()

	require.Equal(t, "tripo3d/tripo", falClientApp("tripo3d/tripo/v2.5/image-to-3d", true))
	require.Equal(t, "meshy/v6", falClientApp("meshy/v6/text-to-3d", true))
	require.Equal(t, "xai/grok-imagine-image", falClientApp("xai/grok-imagine-image/edit", false))
	require.Equal(t, "fal-ai/trellis", falClientApp("fal-ai/trellis", true))

	c := clientFor(t, "fal.model3d.generate")
	links := goldenLinks("cchp_01JAKQ9V4G8E2N6X5W7Y3Z1T0R")

	qAns, err := c.EncodeTask(AnswerCancel, goldenTask(true, ext.TaskStatusStateQueued), links)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, qAns.Status)
	require.Equal(t, "OK", gjson.GetBytes(qAns.Body, "status").String())

	rAns, err := c.EncodeTask(AnswerCancel, goldenTask(true, ext.TaskStatusStateRunning), links)
	require.NoError(t, err)
	require.Equal(t, http.StatusAccepted, rAns.Status)
	require.Equal(t, "CANCELLATION_REQUESTED", gjson.GetBytes(rAns.Body, "status").String())
}

func TestReplicateAbortedAndDataURIAndDashScopeCancelled(t *testing.T) {
	t.Parallel()
	rep := lookup(t, "replicate.model3d.generate")

	snap, err := rep.DecodeStatus(Bound{}, Response{Status: http.StatusOK, Body: []byte(`{"id":"p1","status":"aborted"}`)})
	require.NoError(t, err)
	require.Equal(t, ext.TaskStatusStateFailed, snap.Status.State)

	snap, err = rep.DecodeStatus(Bound{}, Response{
		Status: http.StatusOK,
		Body:   []byte(`{"id":"p1","status":"succeeded","output":"data:model/gltf-binary;base64,Z2xi"}`),
	})
	require.NoError(t, err)
	require.Equal(t, ext.TaskStatusStateSucceeded, snap.Status.State)
	require.Len(t, snap.Assets, 1)
	require.Equal(t, "Z2xi", snap.Assets[0].Data)
	require.Nil(t, snap.Assets[0].UpstreamURL)

	ds := lookup(t, "dashscope.video.generate")
	snap, err = ds.DecodeStatus(Bound{}, Response{Status: http.StatusOK, Body: []byte(`{"output":{"task_id":"t1","task_status":"CANCELLED"}}`)})
	require.NoError(t, err)
	require.Equal(t, ext.TaskStatusStateCancelled, snap.Status.State)
}

func TestXAIClientVideoCostTicksAndContentPolicyCode(t *testing.T) {
	t.Parallel()
	c := clientFor(t, "xai.video.generate")
	links := goldenLinks("cchp_01JAKQ9V4G8E2N6X5W7Y3Z1T0R")

	defaultDone := goldenTask(false, ext.TaskStatusStateSucceeded)
	ans, err := c.EncodeTask(AnswerGet, defaultDone, links)
	require.NoError(t, err)
	require.True(t, gjson.GetBytes(ans.Body, "usage.cost_in_usd_ticks").Exists())
	require.EqualValues(t, 0, gjson.GetBytes(ans.Body, "usage.cost_in_usd_ticks").Int())

	doneTask := goldenTask(false, ext.TaskStatusStateSucceeded)
	doneTask.Params = map[string]any{"cost_in_usd_ticks": float64(500_000_000)}
	ans, err = c.EncodeTask(AnswerGet, doneTask, links)
	require.NoError(t, err)
	require.EqualValues(t, 500_000_000, gjson.GetBytes(ans.Body, "usage.cost_in_usd_ticks").Int())

	modTask := goldenTask(false, ext.TaskStatusStateFailed)
	rej := ext.TaskStatusFailureClassContentRejected
	modTask.Status.FailureClass = &rej
	ans, err = c.EncodeTask(AnswerGet, modTask, links)
	require.NoError(t, err)
	require.Equal(t, "invalid_argument", gjson.GetBytes(ans.Body, "error.code").String())

	xaiUpstream := lookup(t, "xai.video.generate")
	byosSnap, err := xaiUpstream.DecodeStatus(Bound{UpstreamTaskID: "req_byos"}, Response{
		Status: http.StatusOK,
		Body:   []byte(`{"status":"done","video":{"duration":6,"respect_moderation":true},"usage":{"cost_in_usd_ticks":4800000000}}`),
	})
	require.NoError(t, err)
	require.Equal(t, ext.TaskStatusStateSucceeded, byosSnap.Status.State)

	lumaUpstream := lookup(t, "luma.video.generate")
	lumaSnap, err := lumaUpstream.DecodeStatus(Bound{UpstreamTaskID: "gen_1"}, Response{
		Status: http.StatusOK,
		Body:   []byte(`{"id":"gen_1","state":"failed","failure_reason":"Frame moderation failed"}`),
	})
	require.NoError(t, err)
	require.Equal(t, ext.TaskStatusStateFailed, lumaSnap.Status.State)
	require.NotNil(t, lumaSnap.Status.FailureClass)
	require.Equal(t, ext.TaskStatusFailureClassContentRejected, *lumaSnap.Status.FailureClass)

	falImg := lookup(t, "fal.image.generate")
	fetcher, ok := falImg.(ResultFetcher)
	require.True(t, ok)
	falSnap, err := fetcher.DecodeResult(Bound{UpstreamTaskID: "r1"}, Response{
		Status: http.StatusOK,
		Body:   []byte(`{"image":{"url":"https://fal.media/files/single.png","content_type":"image/png","width":1024,"height":1024}}`),
	})
	require.NoError(t, err)
	require.Equal(t, ext.TaskStatusStateSucceeded, falSnap.Status.State)
	require.Len(t, falSnap.Assets, 1)
}
