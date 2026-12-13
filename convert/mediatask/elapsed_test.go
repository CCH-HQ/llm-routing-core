// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"net/http"
	"testing"
)

func TestUpstreamElapsed(t *testing.T) {
	ms := func(n int64) *int64 { return &n }
	for _, tc := range []struct {
		name, submit, body string
		queue, run, total  *int64
	}{
		{name: "openai video", submit: "openai.video.generate",
			body:  `{"id":"video_1","object":"video","status":"completed","created_at":1760000000,"completed_at":1760000090}`,
			total: ms(90_000)},
		{name: "openai video still running", submit: "openai.video.generate",
			body: `{"id":"video_1","object":"video","status":"in_progress","created_at":1760000000,"completed_at":null}`},
		{name: "ark succeeded", submit: "ark.video.generate",
			body:  `{"id":"cgt-1","status":"succeeded","content":{"video_url":"https://ark.example/v.mp4"},"created_at":1760000000,"updated_at":1760000045}`,
			total: ms(45_000)},
		{name: "ark running ignores the last update", submit: "ark.video.generate",
			body: `{"id":"cgt-1","status":"running","created_at":1760000000,"updated_at":1760000020}`},
		{name: "dashscope", submit: "dashscope.video.generate",
			body:  `{"output":{"task_id":"t-1","task_status":"SUCCEEDED","video_url":"https://x/v.mp4","submit_time":"2025-09-29 14:18:52.331","scheduled_time":"2025-09-29 14:18:59.331","end_time":"2025-09-29 14:20:01.000"}}`,
			queue: ms(7_000), run: ms(61_669), total: ms(68_669)},
		{name: "kling", submit: "kling.video.generate",
			body:  `{"code":0,"data":{"task_id":"k-1","task_status":"succeed","task_result":{"videos":[{"url":"https://k/v.mp4","duration":"5"}]},"created_at":1760000000000,"updated_at":1760000120500}}`,
			total: ms(120_500)},
		{name: "meshy", submit: "meshy.model3d.generate",
			body:  `{"id":"m-1","status":"SUCCEEDED","created_at":1760000000000,"started_at":1760000003000,"finished_at":1760000063000,"model_urls":{"glb":"https://assets.meshy.ai/m.glb"}}`,
			queue: ms(3_000), run: ms(60_000), total: ms(63_000)},
		{name: "meshy pending has only the creation time", submit: "meshy.model3d.generate",
			body: `{"id":"m-1","status":"PENDING","created_at":1760000000000,"started_at":0,"finished_at":0}`},
		{name: "minimax v2", submit: "minimax.video.generate~v2",
			body:  `{"task":{"id":"mm-1","status":"succeeded","content":{"url":"https://mm/v.mp4"},"created_at":1760000000,"updated_at":1760000030}}`,
			total: ms(30_000)},
		{name: "replicate", submit: "replicate.video.generate",
			body:  `{"id":"rp-1","status":"succeeded","output":"https://replicate.delivery/v.mp4","created_at":"2026-10-08T12:00:00.000Z","started_at":"2026-10-08T12:00:02.500Z","completed_at":"2026-10-08T12:01:02.500Z"}`,
			queue: ms(2_500), run: ms(60_000), total: ms(62_500)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader, ok := lookup(t, tc.submit).(ElapsedReader)
			if !ok {
				t.Fatalf("%s does not read the upstream elapsed time", tc.submit)
			}
			got := reader.UpstreamElapsed(Response{Status: http.StatusOK, Body: []byte(tc.body)})
			for _, f := range []struct {
				name      string
				got, want *int64
			}{{"queue", got.QueueMillis, tc.queue}, {"run", got.RunMillis, tc.run}, {"total", got.TotalMillis, tc.total}} {
				if (f.got == nil) != (f.want == nil) || f.got != nil && *f.got != *f.want {
					t.Fatalf("%s = %v, want %v", f.name, millisOf(f.got), millisOf(f.want))
				}
			}
		})
	}
}

func millisOf(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestForEndpoint(t *testing.T) {
	for _, tc := range []struct {
		endpoint, submit string
		role             EndpointRole
	}{
		{"openai.video.generate", "openai.video.generate", RoleSubmit},
		{"openai.video.get", "openai.video.generate", RoleStatus},
		{"google.video.get~vertex", "google.video.generate~vertex", RoleStatus},

		{"dashscope.video.get", "dashscope.video.generate", RoleStatus},
		{"tripo.model3d.get", "tripo.model3d.generate", RoleStatus},
		{"fal.model3d.get", "fal.model3d.generate", RoleResult},
		{"fal.model3d.get~status", "fal.model3d.generate", RoleStatus},
	} {
		te, ok, err := ForEndpoint(tc.endpoint)
		if err != nil || !ok {
			t.Fatalf("ForEndpoint(%s) ok=%v err=%v", tc.endpoint, ok, err)
		}
		if te.Role != tc.role || te.Submit.Key != tc.submit || te.Codec.SubmitEndpoint() != tc.submit {
			t.Fatalf("ForEndpoint(%s) = role %s submit %s codec %s, want %s %s", tc.endpoint, te.Role, te.Submit.Key, te.Codec.SubmitEndpoint(), tc.role, tc.submit)
		}
	}
	for _, endpoint := range []string{"openai.conversation.chat_completions.create", "openai.video.content", "no.such.endpoint"} {
		if _, ok, err := ForEndpoint(endpoint); ok || err != nil {
			t.Fatalf("ForEndpoint(%s) ok=%v err=%v, want not a task endpoint", endpoint, ok, err)
		}
	}
}
