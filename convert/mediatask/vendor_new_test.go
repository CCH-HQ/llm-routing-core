// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"net/http"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func result(t *testing.T, c Codec, b Bound, body string) Snapshot {
	t.Helper()
	f, ok := c.(ResultFetcher)
	if !ok {
		t.Fatalf("%s does not fetch results separately", c.SubmitEndpoint())
	}
	snap, err := f.DecodeResult(b, Response{Status: http.StatusOK, Body: []byte(body)})
	if err != nil {
		t.Fatalf("DecodeResult(%s): %v", body, err)
	}
	return snap
}

func TestFalVideoAndModel3D(t *testing.T) {
	video := lookup(t, "fal.video.generate~app")
	id, snap, err := video.DecodeSubmit(Response{Status: 200, Body: []byte(`{"request_id":"764cabcf-b745-4b3e-ae38-1200304cf45b","response_url":"https://queue.fal.run/fal-ai/veo3/requests/764c","status_url":"https://queue.fal.run/fal-ai/veo3/requests/764c/status","cancel_url":"https://queue.fal.run/fal-ai/veo3/requests/764c/cancel"}`)})
	if err != nil || id != "764cabcf-b745-4b3e-ae38-1200304cf45b" || snap.Status.State != ext.TaskStatusStateQueued {
		t.Fatalf("submit = %q %+v %v", id, snap.Status, err)
	}
	b := Bound{UpstreamTaskID: id, UpstreamModel: "fal-ai/veo3/fast"}
	wantState(t, status(t, video, b, `{"status":"IN_PROGRESS","logs":[]}`), ext.TaskStatusStateRunning, "")
	wantState(t, status(t, video, b, `{"status":"COMPLETED","response_url":"https://queue.fal.run/fal-ai/veo3/requests/764c"}`), ext.TaskStatusStateSucceeded, "")
	done := result(t, video, b, `{"video":{"url":"https://v3.fal.media/files/out.mp4","content_type":"video/mp4","width":1280,"height":720,"duration":8,"fps":24},"seed":1}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	if len(done.Assets) != 1 || *done.Assets[0].UpstreamURL != "https://v3.fal.media/files/out.mp4" || *done.Assets[0].Fps != 24 {
		t.Fatalf("assets = %+v", done.Assets)
	}
	wantSegment(t, done, 8000, 1280, 720)
	if call, err := video.EncodeCancel(b); err != nil || call.EndpointKey != "fal.video.cancel" {
		t.Fatalf("cancel = %+v %v", call, err)
	}

	model := lookup(t, "fal.model3d.generate")
	mb := Bound{UpstreamTaskID: "r-3d", UpstreamModel: "fal-ai/trellis"}
	mesh := result(t, model, mb, `{"model_mesh":{"url":"https://v3.fal.media/files/m.glb","content_type":"application/octet-stream","file_name":"m.glb","file_size":123},"timings":{"inference":3.1}}`)
	wantState(t, mesh, ext.TaskStatusStateSucceeded, "")
	if len(mesh.Assets) != 1 || *mesh.Assets[0].Format != "glb" || *mesh.Assets[0].MIMEType != "model/gltf-binary" {
		t.Fatalf("assets = %+v", mesh.Assets)
	}
	if mesh.Usage == nil || *mesh.Usage.Ext.Model3dOutputCount != 1 {
		t.Fatalf("usage = %+v", mesh.Usage)
	}
	urls := result(t, model, mb, `{"model_mesh":{"url":"https://v3.fal.media/files/m.glb"},"model_urls":{"glb":{"url":"https://v3.fal.media/files/m.glb"},"obj":{"url":"https://v3.fal.media/files/m.obj"}},"thumbnail":{"url":"https://v3.fal.media/files/t.png"}}`)
	if len(urls.Assets) != 3 || *urls.Assets[1].Format != "obj" || urls.Assets[2].Role != ext.MediaAssetRoleThumbnail {
		t.Fatalf("assets = %+v", urls.Assets)
	}
	wantState(t, result(t, model, mb, `{"seed":1}`), ext.TaskStatusStateFailed, "")
}

func TestHunyuan3D(t *testing.T) {
	c := lookup(t, "hunyuan3d.model3d.generate")
	id, snap, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"Response":{"JobId":"1357237233311637504","RequestId":"173f8c3b-d559-4e17-aac7-4e42303773ac"}}`)})
	if err != nil || id != "1357237233311637504" || snap.Status.State != ext.TaskStatusStateQueued {
		t.Fatalf("submit = %q %+v %v", id, snap.Status, err)
	}
	if _, _, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"Response":{"Error":{"Code":"InvalidParameter","Message":"Prompt is empty"},"RequestId":"x"}}`)}); err == nil {
		t.Fatal("a submit answer with Response.Error has no job")
	}
	b := Bound{UpstreamTaskID: id}
	call, err := c.EncodeStatus(b)
	if err != nil || call.EndpointKey != "hunyuan3d.model3d.get" || gjson.GetBytes(call.Body, "JobId").String() != id {
		t.Fatalf("status call = %+v %v", call, err)
	}
	wantState(t, status(t, c, b, `{"Response":{"Status":"WAIT","RequestId":"r"}}`), ext.TaskStatusStateQueued, "")
	wantState(t, status(t, c, b, `{"Response":{"Status":"RUN","RequestId":"r"}}`), ext.TaskStatusStateRunning, "")
	done := status(t, c, b, `{"Response":{"Status":"DONE","ResultFile3Ds":[{"Type":"GLB","Url":"https://cos.example.com/a.glb","PreviewImageUrl":"https://cos.example.com/a.png"},{"Type":"OBJ","Url":"https://cos.example.com/a.zip"}],"ResultCreditConsumed":20,"RequestId":"r"}}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	if len(done.Assets) != 3 || *done.Assets[0].Format != "glb" || *done.Assets[1].MIMEType != "application/zip" || done.Assets[2].Role != ext.MediaAssetRoleThumbnail {
		t.Fatalf("assets = %+v", done.Assets)
	}
	if done.Usage == nil || *done.Usage.Ext.Model3dCreditsMilli != 20_000 {
		t.Fatalf("usage = %+v", done.Usage)
	}
	wantState(t, status(t, c, b, `{"Response":{"Status":"FAIL","ErrorCode":"FailedOperation.InnerError","ErrorMessage":"内容审核不通过","RequestId":"r"}}`), ext.TaskStatusStateFailed, "")
	wantState(t, status(t, c, b, `{"Response":{"Error":{"Code":"ResourceNotFound","Message":"job expired"},"RequestId":"r"}}`), ext.TaskStatusStateFailed, "")
	if _, err := c.EncodeCancel(b); err != ErrUnsupported {
		t.Fatalf("Hunyuan 3D has no cancel API, err = %v", err)
	}
}

func TestRodin(t *testing.T) {
	c := lookup(t, "rodin.model3d.generate")
	id, snap, err := c.DecodeSubmit(Response{Status: 201, Body: []byte(`{"error":null,"message":"Submitted.","uuid":"8f2c","consumed":0.5,"jobs":{"uuids":["j1","j2"],"subscription_key":"sk-1"}}`)})
	if err != nil || snap.Status.State != ext.TaskStatusStateQueued {
		t.Fatalf("submit = %q %+v %v", id, snap.Status, err)
	}
	parsed, err := ParseRodinID(id)
	if err != nil || parsed.UUID != "8f2c" || parsed.SubscriptionKey != "sk-1" {
		t.Fatalf("id = %q %+v %v", id, parsed, err)
	}
	b := Bound{UpstreamTaskID: id}
	call, err := c.EncodeStatus(b)
	if err != nil || gjson.GetBytes(call.Body, "subscription_key").String() != "sk-1" {
		t.Fatalf("status call = %+v %v", call, err)
	}
	wantState(t, status(t, c, b, `{"jobs":[{"uuid":"j1","status":"Waiting"},{"uuid":"j2","status":"Waiting"}]}`), ext.TaskStatusStateQueued, "")
	running := status(t, c, b, `{"jobs":[{"uuid":"j1","status":"Done"},{"uuid":"j2","status":"Generating"}]}`)
	wantState(t, running, ext.TaskStatusStateRunning, "")
	if *running.Status.ProgressPpm != 500_000 {
		t.Fatalf("progress = %d", *running.Status.ProgressPpm)
	}
	wantState(t, status(t, c, b, `{"jobs":[{"uuid":"j1","status":"Done"},{"uuid":"j2","status":"Failed"}]}`), ext.TaskStatusStateFailed, "")
	wantState(t, status(t, c, b, `{"jobs":[{"uuid":"j1","status":"Done"},{"uuid":"j2","status":"Done"}]}`), ext.TaskStatusStateSucceeded, "")
	rc, err := c.(ResultFetcher).EncodeResult(b)
	if err != nil || gjson.GetBytes(rc.Body, "task_uuid").String() != "8f2c" {
		t.Fatalf("result call = %+v %v", rc, err)
	}
	done := result(t, c, b, `{"list":[{"name":"base_basic_pbr.glb","url":"https://dl.hyper3d.ai/a.glb"},{"name":"preview.webp","url":"https://dl.hyper3d.ai/p.webp"}]}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	if len(done.Assets) != 2 || *done.Assets[0].Format != "glb" {
		t.Fatalf("assets = %+v", done.Assets)
	}
	if done.Usage == nil || *done.Usage.Ext.Model3dCreditsMilli != 500 {
		t.Fatalf("usage = %+v", done.Usage)
	}
}

func TestHunyuan3DRapidVideoResult(t *testing.T) {
	c := lookup(t, "hunyuan3d.model3d.generate~rapid")
	b := Bound{UpstreamTaskID: "1357237233311637504"}
	both := status(t, c, b, `{"Response":{"Status":"DONE","ResultFile3Ds":[{"Type":"GLB","Url":"https://cos.example.com/lamp.glb"},{"Type":"MP4","Url":"https://cos.example.com/lamp.mp4"}],"RequestId":"r"}}`)
	wantState(t, both, ext.TaskStatusStateSucceeded, "")
	if len(both.Assets) != 2 || both.Assets[0].Role != ext.MediaAssetRoleMesh || both.Assets[1].Role != ext.MediaAssetRolePreviewVideo || *both.Assets[1].MIMEType != "video/mp4" {
		t.Fatalf("assets = %+v", both.Assets)
	}
	only := status(t, c, b, `{"Response":{"Status":"DONE","ResultFile3Ds":[{"Type":"MP4","Url":"https://cos.example.com/lamp.mp4","PreviewImageUrl":"https://cos.example.com/lamp.png"}],"RequestId":"r"}}`)
	wantState(t, only, ext.TaskStatusStateSucceeded, "")
	if len(only.Assets) != 2 || only.Assets[0].Role != ext.MediaAssetRolePreviewVideo || only.Assets[0].Format != nil || only.Assets[1].Role != ext.MediaAssetRoleThumbnail {
		t.Fatalf("assets = %+v", only.Assets)
	}
}

func TestFalModel3DResultKeys(t *testing.T) {
	model := lookup(t, "fal.model3d.generate")
	b := Bound{UpstreamTaskID: "r-3d", UpstreamModel: "fal-ai/trellis-2"}
	glb := result(t, model, b, `{"model_glb":{"url":"https://v3.fal.media/files/lamp.glb","content_type":"model/gltf-binary","file_name":"lamp.glb"}}`)
	wantState(t, glb, ext.TaskStatusStateSucceeded, "")
	if len(glb.Assets) != 1 || *glb.Assets[0].Format != "glb" || glb.Assets[0].Role != ext.MediaAssetRoleMesh {
		t.Fatalf("assets = %+v", glb.Assets)
	}
	tripo := result(t, model, b, `{"task_id":"t-1","pbr_model":{"url":"https://v3.fal.media/files/pbr.glb"},"base_model":{"url":"https://v3.fal.media/files/base.glb"},"rendered_image":{"url":"https://v3.fal.media/files/render.webp"}}`)
	wantState(t, tripo, ext.TaskStatusStateSucceeded, "")
	if len(tripo.Assets) != 3 || *tripo.Assets[0].UpstreamURL != "https://v3.fal.media/files/pbr.glb" || *tripo.Assets[1].UpstreamURL != "https://v3.fal.media/files/base.glb" ||
		tripo.Assets[2].Role != ext.MediaAssetRoleThumbnail || *tripo.Assets[2].UpstreamURL != "https://v3.fal.media/files/render.webp" {
		t.Fatalf("assets = %+v", tripo.Assets)
	}
	obj := result(t, model, b, `{"model_urls":{"obj":{"url":"https://v3.fal.media/files/teapot.obj"}},"model_obj":{"url":"https://v3.fal.media/files/teapot.obj"},"texture":{"url":"https://v3.fal.media/files/teapot.png"}}`)
	wantState(t, obj, ext.TaskStatusStateSucceeded, "")
	if len(obj.Assets) != 1 || *obj.Assets[0].Format != "obj" {
		t.Fatalf("assets = %+v", obj.Assets)
	}

	other := result(t, model, b, `{"scene_glb":{"url":"https://v3.fal.media/files/scene.glb"},"visualization":{"url":"https://v3.fal.media/files/view.png"}}`)
	wantState(t, other, ext.TaskStatusStateSucceeded, "")
	if len(other.Assets) != 1 || *other.Assets[0].UpstreamURL != "https://v3.fal.media/files/scene.glb" {
		t.Fatalf("assets = %+v", other.Assets)
	}
}
