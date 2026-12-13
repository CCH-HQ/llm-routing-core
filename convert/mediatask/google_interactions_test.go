// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

var omniSubmitEndpoints = []struct{ submit, cancel, poll string }{
	{"google.video.generate~interactions", "google.video.cancel~interactions", "google.video.get~interactions"},
	{"google.video.generate~v1_interactions", "google.video.cancel~v1_interactions", "google.video.get~v1_interactions"},
}

func TestOmniVideoTask(t *testing.T) {
	for _, omni := range omniSubmitEndpoints {
		t.Run(omni.submit, func(t *testing.T) {
			testOmniVideoTask(t, omni.submit, omni.cancel, omni.poll)
		})
	}
}

func testOmniVideoTask(t *testing.T, submit, cancel, pollKey string) {
	c := lookup(t, submit)
	if _, ok := c.(InlineStatus); !ok {
		t.Fatalf("%s reads inline videos from the status answer", submit)
	}
	if _, ok := c.(Continuer); !ok {
		t.Fatalf("%s continues from a completed interaction", submit)
	}
	id, snap, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"id":"v1_omni","object":"interaction","model":"gemini-omni-1.1-flash","status":"in_progress","created":"2026-10-20T08:10:00Z"}`)})
	if err != nil || id != "v1_omni" || snap.Status.State != ext.TaskStatusStateQueued {
		t.Fatalf("submit = %q %+v %v", id, snap.Status, err)
	}
	if _, _, err := c.DecodeSubmit(Response{Status: 200, Body: []byte(`{"object":"interaction","status":"in_progress"}`)}); err == nil {
		t.Fatal("a submit answer without an id has no task")
	}
	b := Bound{UpstreamTaskID: id, UpstreamModel: "gemini-omni-1.1-flash"}
	poll, err := c.EncodeStatus(b)
	if err != nil || poll.EndpointKey != pollKey || poll.PathParams["id"] != id {
		t.Fatalf("status call = %+v %v, want %s", poll, err, pollKey)
	}
	wantState(t, status(t, c, b, `{"id":"v1_omni","status":"in_progress"}`), ext.TaskStatusStateRunning, "")

	done := status(t, c, b, `{"id":"v1_omni","status":"completed","steps":[
		{"type":"thought","summary":[{"type":"text","text":"Low camera."}]},
		{"type":"model_output","content":[{"type":"video","mime_type":"video/mp4","data":"AAAAIGZ0eXA="}]}],
		"usage":{"total_input_tokens":270,"total_output_tokens":34752,"total_thought_tokens":30,"total_tokens":35052,
		"input_tokens_by_modality":[{"modality":"text","tokens":12},{"modality":"image","tokens":258}],
		"output_tokens_by_modality":[{"modality":"video","tokens":34752}]}}`)
	wantState(t, done, ext.TaskStatusStateSucceeded, "")
	if len(done.Assets) != 1 || done.Assets[0].Data != "AAAAIGZ0eXA=" || *done.Assets[0].MIMEType != "video/mp4" || done.Assets[0].Role != ext.MediaAssetRoleVideo {
		t.Fatalf("assets = %+v", done.Assets)
	}
	u := done.Usage
	if u == nil || deref(u.Ext.VideoOutputTokens) != 34752 || deref(u.Tokens.InputTokens.Total) != 270 || deref(u.Tokens.OutputTokens.Reasoning) != 30 {
		t.Fatalf("usage = %+v", u)
	}

	linked := status(t, c, b, `{"id":"v1_omni","status":"completed","steps":[{"type":"model_output","content":[{"type":"video","uri":"https://generativelanguage.googleapis.com/v1beta/files/abc:download?alt=media"}]}]}`)
	wantState(t, linked, ext.TaskStatusStateSucceeded, "")
	if len(linked.Assets) != 1 || *linked.Assets[0].MIMEType != "video/mp4" || linked.Usage != nil {
		t.Fatalf("assets = %+v usage = %+v", linked.Assets, linked.Usage)
	}
	call, err := c.ResolveContent(b, 0, linked.Assets[0])
	if err != nil || !call.Authorize {
		t.Fatalf("Files API download = %+v %v, want the bound key", call, err)
	}
	other := "https://storage.example.com/v.mp4"
	if call, err := c.ResolveContent(b, 0, ext.MediaAsset{UpstreamURL: &other}); err != nil || call.Authorize {
		t.Fatalf("other host = %+v %v, want no credentials", call, err)
	}
	plain := "http://storage.example.com/v.mp4"
	if _, err := c.ResolveContent(b, 0, ext.MediaAsset{UpstreamURL: &plain}); err == nil {
		t.Fatal("a plain http address is not downloaded")
	}

	textOnly := status(t, c, b, `{"id":"v1_omni","status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":"I cannot make that video."}]}]}`)
	wantState(t, textOnly, ext.TaskStatusStateFailed, "")
	if textOnly.Status.ErrorMessage == nil || !strings.Contains(*textOnly.Status.ErrorMessage, "I cannot make that video.") {
		t.Fatalf("failure = %+v", textOnly.Status)
	}
	wantState(t, status(t, c, b, `{"id":"v1_omni","status":"failed","error":{"code":"safety","message":"unsafe prompt"}}`), ext.TaskStatusStateFailed, "")
	wantState(t, status(t, c, b, `{"id":"v1_omni","status":"cancelled"}`), ext.TaskStatusStateCancelled, "")
	wantState(t, status(t, c, b, `{"id":"v1_omni","status":"incomplete"}`), ext.TaskStatusStateFailed, "")
	if _, err := c.DecodeStatus(b, Response{Status: 200, Body: []byte(`{"id":"v1_omni"}`)}); err == nil {
		t.Fatal("a status answer without a status is rejected")
	}
	if call, err := c.EncodeCancel(b); err != nil || call.EndpointKey != cancel {
		t.Fatalf("cancel = %+v %v, want %s", call, err, cancel)
	}
}

func TestPredictOmniTokens(t *testing.T) {
	cases := []struct {
		name    string
		tier    ext.VideoGenerationOptionsResolutionTier
		seconds string
		n       int64
		tokens  int64
	}{
		{"default", "", "", 1, 57920},
		{"720p 6s", ext.VideoGenerationOptionsResolutionTier720p, "6", 1, 34752},
		{"1080p 8s", ext.VideoGenerationOptionsResolutionTier1080p, "8", 1, 69504},
		{"4k 4s", ext.VideoGenerationOptionsResolutionTier4k, "4", 1, 69504},
		{"360p 6s", ext.VideoGenerationOptionsResolutionTier360p, "6", 1, 11586},
		{"480p 3s is generated at 720p", ext.VideoGenerationOptionsResolutionTier480p, "3", 1, 17376},
		{"two 720p clips", "", "5", 2, 2 * 28960},
	}
	for _, omni := range omniSubmitEndpoints {
		for _, tc := range cases {
			edit := func(v *composite.VideoRequest) {
				v.N = tc.n
				if tc.tier != "" {
					videoOptions(v).ResolutionTier = &tc.tier
				}
				if tc.seconds != "" {
					v.Duration = seconds(tc.seconds)
				}
			}
			u := predict(t, omni.submit, videoReq("gemini-omni-1.1-flash", edit))
			if got := deref(u.Ext.VideoOutputTokens); got != tc.tokens {
				t.Errorf("%s %s: tokens = %d, want %d", omni.submit, tc.name, got, tc.tokens)
			}
			if len(u.Ext.VideoOutputs) == 0 {
				t.Errorf("%s %s: the video segments are predicted too", omni.submit, tc.name)
			}
		}
	}
}
