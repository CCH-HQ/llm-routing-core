package canonical

import "testing"

func TestStreamEventsOfResponse(t *testing.T) {
	image := &ImageContent{Data: "aW1n", MediaType: "image/png", Width: 1024, Height: 1024}
	resp := &Response{
		ID: "img-1", Model: "gpt-image-2", ProviderResponseID: "up-1",
		Choices: []Choice{{Message: Message{Role: RoleAssistant, Content: []ContentBlock{
			{Type: ContentTypeText, Text: "a red cube"},
			{Type: ContentTypeImage, Image: image},
			{Type: ContentTypeText},
		}}}},
		Usage: Usage{InputTokens: 20, OutputTokens: 4160, ImageOutputCount: 1, ImageOutputCount1024px: 1},
	}
	events := StreamEventsOfResponse(resp)
	if len(events) != 4 {
		t.Fatalf("events = %d, want start + text + image + done", len(events))
	}
	if events[0].Type != StreamEventStart || events[0].ResponseID != "img-1" || events[0].Model != "gpt-image-2" || events[0].ProviderResponseID != "up-1" {
		t.Fatalf("start = %+v", events[0])
	}
	for _, evt := range events {
		if evt.SourceProtocol != SourceProtocolSynthesized {
			t.Fatalf("event %s source = %q, want synthesized", evt.Type, evt.SourceProtocol)
		}
	}
	if events[1].Type != StreamEventDelta || events[1].Delta == nil || events[1].Delta.Text != "a red cube" {
		t.Fatalf("text = %+v", events[1])
	}
	if events[2].Type != StreamEventDelta || len(events[2].MediaDelta) != 1 || events[2].MediaDelta[0].Image != image {
		t.Fatalf("image = %+v", events[2])
	}
	done := events[3]
	if done.Type != StreamEventDone || done.Delta.StopReason != StopReasonEnd || done.FinishReason != string(StopReasonEnd) {
		t.Fatalf("done = %+v", done)
	}
	if done.Usage == nil || *done.Usage != resp.Usage || done.UsageSemantics != StreamUsageCumulativeSnapshot {
		t.Fatalf("done usage = %+v / %s", done.Usage, done.UsageSemantics)
	}

	done.Usage.InputTokens = 0
	if resp.Usage.InputTokens != 20 {
		t.Fatal("usage aliased the response")
	}
}

func TestStreamEventsOfResponseKeepsStopReasonAndFinalModel(t *testing.T) {
	events := StreamEventsOfResponse(&Response{Model: "alias", FinalModel: "real", StopReason: StopReasonMaxTokens})
	if len(events) != 2 || events[0].Model != "real" || events[1].Delta.StopReason != StopReasonMaxTokens {
		t.Fatalf("events = %+v %+v", events[0], events[1])
	}
}
