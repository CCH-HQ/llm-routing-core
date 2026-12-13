package gemini

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestStreamEventsMarkUsageAsCumulativeSnapshot(t *testing.T) {
	adapter := NewAdapter()
	frames := []string{
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"a"}]}}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":1,"totalTokenCount":11}}`,
		`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"fa","args":{}}},{"functionCall":{"name":"fb","args":{}}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":3,"totalTokenCount":13}}`,
		`{"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":3,"totalTokenCount":13}}`,
	}
	for _, frame := range frames {
		events, err := adapter.DecodeStreamEvent("", []byte(frame))
		if err != nil {
			t.Fatalf("DecodeStreamEvent(%s): %v", frame, err)
		}
		withUsage := 0
		for _, evt := range events {
			if evt.Usage == nil {
				continue
			}
			withUsage++
			if evt.UsageSemantics != canonical.StreamUsageCumulativeSnapshot {
				t.Fatalf("event %s with usage lacks cumulative snapshot semantics: %q", evt.Type, evt.UsageSemantics)
			}
		}
		if withUsage == 0 {
			t.Fatalf("no event carried usage for %s", frame)
		}
	}
}

func TestStreamEventsCarryCandidateCountsAsPerFrameIncrement(t *testing.T) {
	adapter := NewAdapter()
	const image = `{"inlineData":{"mimeType":"image/png","data":"aGk="}}`
	const grounding = `"groundingMetadata":{"webSearchQueries":["a","b"],"groundingChunks":[{"maps":{"uri":"m"}}]}`

	events, err := adapter.DecodeStreamEvent("", []byte(`{"candidates":[{"content":{"role":"model","parts":[`+image+`,`+image+`]},`+grounding+`}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":2580,"totalTokenCount":2590}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
	evt := events[0]
	if evt.Usage == nil || evt.Usage.InputTokens != 10 || evt.Usage.OutputTokens != 2580 {
		t.Fatalf("snapshot usage = %+v, want input 10 / output 2580", evt.Usage)
	}
	if evt.Usage.ImageOutputCount != 0 || evt.Usage.GoogleSearchGroundingCalls != 0 || evt.Usage.GoogleMapsGroundingCalls != 0 {
		t.Fatalf("candidate-derived counts leaked into the cumulative snapshot: %+v", *evt.Usage)
	}
	if evt.UsageDelta.ImageOutputCount != 2 || evt.UsageDelta.GoogleSearchGroundingCalls != 2 || evt.UsageDelta.GoogleMapsGroundingCalls != 1 {
		t.Fatalf("per-frame increment = %+v, want 2 images / 2 search / 1 maps", evt.UsageDelta)
	}
	if evt.UsageDelta.InputTokens != 0 || evt.UsageDelta.OutputTokens != 0 {
		t.Fatalf("token snapshot leaked into the per-frame increment: %+v", evt.UsageDelta)
	}

	events, err = adapter.DecodeStreamEvent("", []byte(`{"candidates":[{"content":{"role":"model","parts":[`+image+`]}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if events[0].Usage != nil {
		t.Fatalf("frame without usageMetadata produced a snapshot: %+v", *events[0].Usage)
	}
	if events[0].UsageDelta.ImageOutputCount != 1 {
		t.Fatalf("image without usageMetadata not counted: %+v", events[0].UsageDelta)
	}

	events, err = adapter.DecodeStreamEvent("", []byte(`{"candidates":[{"content":{"role":"model","parts":[`+image+`,{"functionCall":{"name":"fa","args":{}}},{"functionCall":{"name":"fb","args":{}}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":1300,"totalTokenCount":1310}}`))
	if err != nil {
		t.Fatal(err)
	}
	var images int64
	sawDone := false
	for _, evt := range events {
		images += evt.UsageDelta.ImageOutputCount
		if evt.Type == canonical.StreamEventDone {
			sawDone = true
			if evt.Usage == nil || evt.Usage.OutputTokens != 1300 {
				t.Fatalf("split Done event lost the usage snapshot: %+v", evt.Usage)
			}
		}
	}
	if !sawDone {
		t.Fatal("split frame produced no Done event")
	}
	if images != 1 {
		t.Fatalf("split frame counted %d images across its events, want 1", images)
	}
}
