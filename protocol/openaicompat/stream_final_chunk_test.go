package openaicompat

import (
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestDecodeStreamEvent_ContentWithFinishReason(t *testing.T) {
	chunk := `{"id":"c1","object":"chat.completion.chunk","model":"kimi-k3","choices":[{"index":0,"delta":{"reasoning_content":"think","content":"tail","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"Read","arguments":"{}"}}]},"finish_reason":"tool_calls","usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}]}`
	events, err := NewAdapter().DecodeStreamEvent("", []byte(chunk))
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(events) != 4 {
		t.Fatalf("events=%d, want reasoning, text, tool, finish", len(events))
	}
	reasoning, text, tool, finish := events[0], events[1], events[2], events[3]
	if len(reasoning.ReasoningDelta) != 1 || reasoning.ReasoningDelta[0].Text != "think" || reasoning.Delta != nil {
		t.Fatalf("reasoning event=%+v", reasoning)
	}
	if text.Delta == nil || text.Delta.Text != "tail" || text.Delta.StopReason != "" {
		t.Fatalf("text event=%+v", text.Delta)
	}
	if tool.Delta == nil || tool.Delta.ToolCall == nil || tool.Delta.ToolCall.ID != "call_1" || tool.Delta.ToolCall.Name != "Read" {
		t.Fatalf("tool event=%+v", tool.Delta)
	}
	if finish.Delta == nil || finish.Delta.StopReason != canonical.StopReasonToolUse || finish.Delta.Text != "" {
		t.Fatalf("finish event=%+v", finish.Delta)
	}
	if finish.Usage == nil || finish.Usage.InputTokens != 3 || finish.Usage.OutputTokens != 2 {
		t.Fatalf("finish usage=%+v", finish.Usage)
	}
	for i, evt := range events[:3] {
		if !evt.RawFrameSibling || len(evt.RawData) != 0 {
			t.Fatalf("event %d must defer its raw frame to the last event", i)
		}
	}
	if finish.RawFrameSibling || string(finish.RawData) != chunk {
		t.Fatal("finish event must carry the raw frame")
	}
}

func TestDecodeStreamEvent_FinishOnlyChunkUnchanged(t *testing.T) {
	chunk := `{"id":"c1","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`
	events, err := NewAdapter().DecodeStreamEvent("", []byte(chunk))
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(events) != 1 || events[0].Delta == nil || events[0].Delta.StopReason != canonical.StopReasonEnd || events[0].RawFrameSibling {
		t.Fatalf("events=%+v", events)
	}
}

func TestEncodeStreamEvent_ReasoningAndContentWithStop(t *testing.T) {
	a := NewAdapter()
	_, data, err := a.EncodeStreamEvent(&canonical.StreamEvent{
		Type:           canonical.StreamEventDelta,
		SourceProtocol: "anthropic",
		ReasoningDelta: []canonical.ContentBlock{{Type: canonical.ContentTypeReasoning, Text: "think"}},
	})
	if err != nil || !containsAll(string(data), `"reasoning_content":"think"`) {
		t.Fatalf("reasoning chunk=%s err=%v", data, err)
	}
	_, data, err = a.EncodeStreamEvent(&canonical.StreamEvent{
		Type:           canonical.StreamEventDelta,
		SourceProtocol: "gemini",
		Delta:          &canonical.StreamDelta{Text: "tail", StopReason: canonical.StopReasonEnd},
	})
	if err != nil || !containsAll(string(data), `"content":"tail"`, `"finish_reason":"stop"`) {
		t.Fatalf("content+finish chunk=%s err=%v", data, err)
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}
