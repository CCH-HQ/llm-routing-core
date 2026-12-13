// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import "testing"

func TestTraceContextPromptAnswer(t *testing.T) {
	answer := `{"task":{"id":"tsk-ctx","model":"MiniMax-H3","status":"succeeded","content":{"prompt":"[Shot 1] A captain at the window."},
		"usage":{"prompt_tokens":5664,"completion_tokens":3426},"task_type":"h3_context_ir","modality":"text"}}`
	for _, endpoint := range []string{"baiduvod.video.get~v2", "minimax.video.get~v2"} {
		trace, err := Build(Input{CatalogEndpointID: endpoint, ResponseContentType: jsonCT, StatusCode: 200, Response: []byte(answer)})
		if err != nil {
			t.Fatal(err)
		}
		if len(trace.Response) != 2 || trace.Response[0].Type != BlockTaskStatus || trace.Response[0].Name != "succeeded" {
			t.Fatalf("%s blocks = %+v", endpoint, trace.Response)
		}
		text := trace.Response[1]
		if text.Type != BlockAssistantText || text.Text != "[Shot 1] A captain at the window." || text.Path != "response.task.content.prompt" {
			t.Fatalf("%s text block = %+v", endpoint, text)
		}
	}
	trace, err := Build(Input{CatalogEndpointID: "baiduvod.video.prompt", ResponseContentType: jsonCT, StatusCode: 200, Response: []byte(`{"task_id":"tsk-ctx"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if len(trace.Response) != 1 || trace.Response[0].ID != "tsk-ctx" || trace.Response[0].Name != "queued" {
		t.Fatalf("submit blocks = %+v", trace.Response)
	}
}

func TestTraceVODTaskDetail(t *testing.T) {
	answer := `{"taskId":"tsk-faikc9dmw8m8saic","type":"VIDEO_GENERATE","status":"SUCCESS",
		"videoGenerateTaskInfo":{"status":"success","unitPrice":1.25,"videoGenerateTaskOutput":{"mediaBasicInfos":[{"mediaId":"mda-1",
		"source":{"sourceType":"GENERATE","sourceUrl":"http://vod.com/v1/mda-1/_src/mda-1.mp4","coverUrl":"http://vod.com/v1/mda-1/_output/cover.jpeg"},
		"sourceMetadata":{"durationInMillisecond":3720,"video":{"heightInPixel":1280,"widthInPixel":720,"frameRate":32.0}}}]}}}`
	trace, err := Build(Input{CatalogEndpointID: "baiduvod.video.get~task", ResponseContentType: jsonCT, StatusCode: 200, Response: []byte(answer)})
	if err != nil {
		t.Fatal(err)
	}
	if len(trace.Response) != 3 {
		t.Fatalf("blocks = %+v", trace.Response)
	}
	status := trace.Response[0]
	charge, ok := status.Meta["upstreamCharge"].(map[string]any)
	if status.Type != BlockTaskStatus || status.ID != "tsk-faikc9dmw8m8saic" || status.Name != "succeeded" || !ok || charge["amount"] != "1.25" || charge["currency"] != "CNY" {
		t.Fatalf("status block = %+v", status)
	}
	if trace.Response[1].Type != BlockVideo || trace.Response[1].Meta["durationMillis"] != int64(3720) || trace.Response[2].Type != BlockImage {
		t.Fatalf("media blocks = %+v", trace.Response[1:])
	}
}
