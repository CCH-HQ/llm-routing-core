// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

const testPublicID = "cchp_01K7A0B1C2D3E4F5G6H7J8K9MN"

func mustDeclarative(t *testing.T, key string) *Declarative {
	t.Helper()
	d, err := NewDeclarative(key)
	if err != nil {
		t.Fatalf("NewDeclarative(%s): %v", key, err)
	}
	return d
}

func TestDeclarativeOpenAIVideo(t *testing.T) {
	d := mustDeclarative(t, "openai.video.generate")
	id, snap, err := d.DecodeSubmit(Response{Status: 200, Body: []byte(`{"id":"video_abc","object":"video","status":"queued","progress":0}`)})
	if err != nil {
		t.Fatal(err)
	}
	if id != "video_abc" || snap.Status.State != ext.TaskStatusStateRunning || snap.UpstreamStatus != "queued" {
		t.Fatalf("submit: id=%q state=%s raw=%q", id, snap.Status.State, snap.UpstreamStatus)
	}
	client := d.ClientTaskID(id, testPublicID)
	if client != "video_"+testPublicID {
		t.Fatalf("client id = %q", client)
	}
	rewritten, err := d.RewriteResponse("openai.video.generate", []byte(`{"id":"video_abc","status":"queued"}`), id, client)
	if err != nil {
		t.Fatal(err)
	}
	if string(rewritten) != `{"id":"video_`+testPublicID+`","status":"queued"}` {
		t.Fatalf("rewritten = %s", rewritten)
	}

	b := Bound{PublicID: testPublicID, SubmitEndpoint: "openai.video.generate", UpstreamTaskID: id, UpstreamModel: "sora-2"}
	call, err := d.EncodeStatus(b)
	if err != nil {
		t.Fatal(err)
	}
	if call.EndpointKey != "openai.video.get" || call.PathParams["video_id"] != "video_abc" {
		t.Fatalf("status call = %+v", call)
	}
	running, err := d.DecodeStatus(b, Response{Status: 200, Body: []byte(`{"id":"video_abc","status":"in_progress","progress":42}`)})
	if err != nil {
		t.Fatal(err)
	}
	if running.Status.State != ext.TaskStatusStateRunning || running.Status.ProgressPpm == nil || *running.Status.ProgressPpm != 420000 {
		t.Fatalf("running = %+v", running.Status)
	}
	done, err := d.DecodeStatus(b, Response{Status: 200, Body: []byte(`{"id":"video_abc","status":"completed","progress":100}`)})
	if err != nil {
		t.Fatal(err)
	}
	if done.Status.State != ext.TaskStatusStateSucceeded || len(done.Assets) != 1 || done.Assets[0].Role != ext.MediaAssetRoleVideo || done.Assets[0].UpstreamURL != nil {
		t.Fatalf("done = %+v assets=%+v", done.Status, done.Assets)
	}
	content, err := d.ResolveContent(b, 0, done.Assets[0])
	if err != nil {
		t.Fatal(err)
	}
	if content.EndpointKey != "openai.video.content" || content.PathParams["video_id"] != "video_abc" {
		t.Fatalf("content call = %+v", content)
	}
	if _, err := d.ResolveContent(b, 1, done.Assets[0]); err == nil {
		t.Fatal("asset 1 of a single-result endpoint must fail")
	}
	failed, err := d.DecodeStatus(b, Response{Status: 200, Body: []byte(`{"id":"video_abc","status":"failed","error":{"message":"moderation"}}`)})
	if err != nil {
		t.Fatal(err)
	}
	if failed.Status.State != ext.TaskStatusStateFailed || failed.Status.FailureClass != nil || failed.Status.ErrorMessage == nil || *failed.Status.ErrorMessage != "moderation" {
		t.Fatalf("failed = %+v", failed.Status)
	}
	if _, err := d.EncodeCancel(b); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("cancel err = %v, want ErrUnsupported", err)
	}
	if d.PollInterval() != 5*time.Second {
		t.Fatalf("poll interval = %s", d.PollInterval())
	}
}

func TestDeclarativeArkVideo(t *testing.T) {
	d := mustDeclarative(t, "ark.video.generate")
	id, snap, err := d.DecodeSubmit(Response{Status: 200, Body: []byte(`{"id":"cgt-2026"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if id != "cgt-2026" || snap.Status.State != ext.TaskStatusStateQueued {
		t.Fatalf("submit: id=%q state=%s", id, snap.Status.State)
	}
	if got := d.ClientTaskID(id, testPublicID); got != testPublicID {
		t.Fatalf("client id = %q", got)
	}
	b := Bound{PublicID: testPublicID, SubmitEndpoint: "ark.video.generate", UpstreamTaskID: id}
	cancel, err := d.EncodeCancel(b)
	if err != nil {
		t.Fatal(err)
	}
	if cancel.EndpointKey != "ark.video.cancel" || cancel.PathParams["id"] != id {
		t.Fatalf("cancel call = %+v", cancel)
	}
	done, err := d.DecodeStatus(b, Response{Status: 200, Body: []byte(`{"id":"cgt-2026","status":"succeeded","content":{"video_url":"https://tos.example/v.mp4?sig=1"}}`)})
	if err != nil {
		t.Fatal(err)
	}
	if done.Status.State != ext.TaskStatusStateSucceeded || len(done.Assets) != 1 || *done.Assets[0].UpstreamURL != "https://tos.example/v.mp4?sig=1" {
		t.Fatalf("done = %+v %+v", done.Status, done.Assets)
	}
	content, err := d.ResolveContent(b, 0, done.Assets[0])
	if err != nil {
		t.Fatal(err)
	}
	if content.EndpointKey != "" || content.URL != "https://tos.example/v.mp4?sig=1" || content.Authorize {
		t.Fatalf("content call = %+v", content)
	}
	expired, err := d.DecodeStatus(b, Response{Status: 200, Body: []byte(`{"id":"cgt-2026","status":"expired"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if expired.Status.State != ext.TaskStatusStateExpired || *expired.Status.FailureClass != ext.TaskStatusFailureClassUpstreamExpired {
		t.Fatalf("expired = %+v", expired.Status)
	}
	cancelled, err := d.DecodeStatus(b, Response{Status: 200, Body: []byte(`{"id":"cgt-2026","status":"cancelled"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.Status.State != ext.TaskStatusStateCancelled || !cancelled.Terminal() {
		t.Fatalf("cancelled = %+v", cancelled.Status)
	}
	if _, err := d.DecodeStatus(b, Response{Status: 200, Body: []byte(`{"id":"cgt-2026"}`)}); err == nil {
		t.Fatal("a status answer without the status field must fail")
	}
}

func TestDeclarativeGeminiVeo(t *testing.T) {
	d := mustDeclarative(t, "google.video.generate")
	upstream := "models/veo-3.1-generate-preview/operations/op123"
	id, _, err := d.DecodeSubmit(Response{Status: 200, Body: []byte(`{"name":"` + upstream + `"}`)})
	if err != nil {
		t.Fatal(err)
	}
	client := d.ClientTaskID(id, testPublicID)
	if client != "models/veo-3.1-generate-preview/operations/"+testPublicID {
		t.Fatalf("client id = %q", client)
	}
	if got, ok := ParseTaskID(client); !ok || got != testPublicID {
		t.Fatalf("ParseTaskID(%q) = %q %v", client, got, ok)
	}
	b := Bound{PublicID: testPublicID, SubmitEndpoint: "google.video.generate", UpstreamTaskID: id}
	call, err := d.EncodeStatus(b)
	if err != nil {
		t.Fatal(err)
	}
	ep, err := Endpoint(call.EndpointKey)
	if err != nil {
		t.Fatal(err)
	}
	path, err := RenderPath(ep, call.PathParams, call.Query)
	if err != nil {
		t.Fatal(err)
	}
	if path != "/v1beta/"+upstream {
		t.Fatalf("status path = %q", path)
	}
	failed, err := d.DecodeStatus(b, Response{Status: 200, Body: []byte(`{"name":"` + upstream + `","done":true,"error":{"code":13,"message":"internal"}}`)})
	if err != nil {
		t.Fatal(err)
	}
	if failed.Status.State != ext.TaskStatusStateFailed {
		t.Fatalf("done with error = %s", failed.Status.State)
	}
	done, err := d.DecodeStatus(b, Response{Status: 200, Body: []byte(`{"name":"` + upstream + `","done":true,"response":{"generateVideoResponse":{"generatedSamples":[{"video":{"uri":"https://g.example/a"}},{"video":{"uri":"https://g.example/b"}}]}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	if done.Status.State != ext.TaskStatusStateSucceeded || len(done.Assets) != 2 || *done.Assets[1].Index != 1 || *done.Assets[1].UpstreamURL != "https://g.example/b" {
		t.Fatalf("done = %+v", done.Assets)
	}
	running, err := d.DecodeStatus(b, Response{Status: 200, Body: []byte(`{"name":"` + upstream + `","done":false}`)})
	if err != nil {
		t.Fatal(err)
	}
	if running.Status.State != ext.TaskStatusStateRunning {
		t.Fatalf("running = %s", running.Status.State)
	}
}

func TestDeclarativeVertexBodyBinding(t *testing.T) {
	d := mustDeclarative(t, "google.video.generate~vertex")
	upstream := "projects/p1/locations/us-central1/publishers/google/models/veo-3.1-fast-generate-001/operations/op9"
	b := Bound{PublicID: testPublicID, SubmitEndpoint: "google.video.generate~vertex", UpstreamTaskID: upstream, UpstreamModel: "veo-3.1-fast-generate-001"}
	call, err := d.EncodeStatus(b)
	if err != nil {
		t.Fatal(err)
	}
	if string(call.Body) != `{"operationName":"`+upstream+`"}` {
		t.Fatalf("status body = %s", call.Body)
	}
	ep, err := Endpoint(call.EndpointKey)
	if err != nil {
		t.Fatal(err)
	}
	path, err := RenderPath(ep, call.PathParams, call.Query)
	if err != nil {
		t.Fatal(err)
	}
	want := "/v1beta1/projects/p1/locations/us-central1/publishers/google/models/veo-3.1-fast-generate-001:fetchPredictOperation"
	if path != want {
		t.Fatalf("status path = %q, want %q", path, want)
	}
}

func TestRenderPathQueryAndErrors(t *testing.T) {
	ep, err := Endpoint("openai.video.content")
	if err != nil {
		t.Fatal(err)
	}
	path, err := RenderPath(ep, map[string]string{"video_id": "video a/b"}, url.Values{"variant": {"thumbnail"}})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/v1/videos/video%20a%2Fb/content?variant=thumbnail" {
		t.Fatalf("path = %q", path)
	}
	if _, err := RenderPath(ep, nil, nil); err == nil {
		t.Fatal("a missing path parameter must fail")
	}
	get, err := Endpoint("google.video.get")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RenderPath(get, map[string]string{"name": "models/x/operations"}, nil); err == nil {
		t.Fatal("a resource name with the wrong shape must fail")
	}
}

func TestLookupLegacyIDAndRegistry(t *testing.T) {
	c, err := Lookup("openai.video_generate")
	if err != nil {
		t.Fatal(err)
	}
	if c.SubmitEndpoint() != "openai.video.generate" {
		t.Fatalf("legacy lookup = %s", c.SubmitEndpoint())
	}
	again, err := Lookup("openai.video.generate")
	if err != nil {
		t.Fatal(err)
	}
	if again != c {
		t.Fatal("Lookup must return the same declarative codec")
	}
	if _, err := Lookup("openai.video.get"); err == nil {
		t.Fatal("a poll endpoint is not a submit endpoint")
	}
	if !IsSubmitEndpoint("ark.video.generate") || IsSubmitEndpoint("ark.video.get") {
		t.Fatal("IsSubmitEndpoint misreports")
	}
	if legacy, ok := LegacyEndpointID("openai.video.generate"); !ok || legacy != "openai.video_generate" {
		t.Fatalf("LegacyEndpointID = %q %v", legacy, ok)
	}
}
