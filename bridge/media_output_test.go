// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/gemini"
)

func TestResponseVideoAndModelFilesUseTheirOwnBlocks(t *testing.T) {
	adapter := bindTo(t, gemini.NewAdapter(), "google.conversation.gemini_generate_content.create")
	body := `{"candidates":[{"content":{"role":"model","parts":[` +
		`{"text":"The video is ready:"},` +
		`{"fileData":{"mimeType":"video/mp4","fileUri":"https://gw.example/v1/cchp/tasks/cchp_01/files/0/content"}},` +
		`{"fileData":{"mimeType":"model/gltf-binary","fileUri":"https://gw.example/v1/cchp/tasks/cchp_02/files/0/content"}},` +
		`{"inlineData":{"mimeType":"video/webm","data":"GkXfow=="}}` +
		`]},"finishReason":"STOP","index":0}],"modelVersion":"gemini-omni"}`
	resp, err := adapter.DecodeResponse([]byte(body), nil)
	if err != nil {
		t.Fatal(err)
	}
	content := resp.Choices[0].Message.Content
	if len(content) != 4 {
		t.Fatalf("content = %+v", content)
	}
	video, model, inline := content[1], content[2], content[3]
	if video.Type != canonical.ContentTypeVideo || video.Video == nil || video.Video.URL != "https://gw.example/v1/cchp/tasks/cchp_01/files/0/content" || video.Video.MediaType != "video/mp4" {
		t.Fatalf("video block = %+v %+v", video, video.Video)
	}
	if model.Type != canonical.ContentTypeModel3D || model.Model3D == nil || model.Model3D.Format != "glb" || model.Model3D.URL == "" {
		t.Fatalf("3D block = %+v %+v", model, model.Model3D)
	}
	if inline.Type != canonical.ContentTypeVideo || inline.Video.Data != "GkXfow==" || inline.Video.URL != "" {
		t.Fatalf("inline video block = %+v %+v", inline, inline.Video)
	}
	encoded, err := adapter.EncodeResponse(resp)
	if err != nil {
		t.Fatal(err)
	}
	parts := gjson.GetBytes(encoded, "candidates.0.content.parts")
	if parts.Get("1.fileData.fileUri").String() != video.Video.URL || parts.Get("1.fileData.mimeType").String() != "video/mp4" ||
		parts.Get("2.fileData.mimeType").String() != "model/gltf-binary" ||
		parts.Get("3.inlineData.data").String() != "GkXfow==" || parts.Get("3.inlineData.mimeType").String() != "video/webm" {
		t.Fatalf("parts = %s", parts.Raw)
	}
}

func TestStreamVideoFileUsesTheVideoBlock(t *testing.T) {
	adapter := bindTo(t, gemini.NewAdapter(), "google.conversation.gemini_generate_content.create")
	dec := adapter.NewStreamDecoder()
	evts, err := dec.DecodeStreamEvent("", []byte(`{"candidates":[{"content":{"role":"model","parts":[{"fileData":{"mimeType":"video/mp4","fileUri":"https://gw.example/v.mp4"}}]},"index":0}],"modelVersion":"gemini-omni"}`))
	if err != nil {
		t.Fatal(err)
	}
	var video *canonical.ContentBlock
	for _, e := range evts {
		for i := range e.ContentDelta {
			if e.ContentDelta[i].Type == canonical.ContentTypeVideo {
				video = &e.ContentDelta[i]
			}
		}
	}
	if video == nil || video.Video.URL != "https://gw.example/v.mp4" {
		t.Fatalf("stream events = %+v", evts)
	}
	frames := encodeStream(t, adapter,
		&canonical.StreamEvent{Type: canonical.StreamEventStart, ResponseID: "r1", Model: "gemini-omni"},
		&canonical.StreamEvent{Type: canonical.StreamEventDelta, ContentDelta: []canonical.ContentBlock{*video}},
		&canonical.StreamEvent{Type: canonical.StreamEventDone, Delta: &canonical.StreamDelta{StopReason: canonical.StopReasonEnd}, Usage: &canonical.Usage{}},
	)
	if !framesContain(frames, `"fileUri":"https://gw.example/v.mp4"`) {
		t.Fatalf("frames = %+v, want the video as fileData", frames)
	}
}

func framesContain(frames []protocol.EncodedStreamEvent, fragment string) bool {
	for _, f := range frames {
		if strings.Contains(string(f.Data), fragment) {
			return true
		}
	}
	return false
}
