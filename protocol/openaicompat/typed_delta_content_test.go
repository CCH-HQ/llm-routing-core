package openaicompat

import (
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func typedDeltaChunk(delta, finish string) string {
	return `{"id":"c1","object":"chat.completion.chunk","created":7,"model":"kimi-k3","choices":[{"index":0,"delta":` + delta + `,"finish_reason":` + finish + `}]}`
}

func streamTexts(events []*canonical.StreamEvent) (reasoning, text string) {
	for _, e := range events {
		for _, b := range e.ReasoningDelta {
			reasoning += b.Text
		}
		for _, b := range e.ContentDelta {
			text += b.Text
		}
	}
	return reasoning, text
}

func TestDecodeStreamEvent_TypedDeltaContent(t *testing.T) {
	a := NewAdapter()
	frames := []string{
		typedDeltaChunk(`{"role":"assistant","content":[{"type":"thinking","thinking":[{"type":"text","text":"Think "}]}]}`, `null`),
		typedDeltaChunk(`{"content":[{"type":"thinking","thinking":[{"type":"text","text":"hard."}]}]}`, `null`),
		typedDeltaChunk(`{"content":[{"type":"text","text":"Hello "}]}`, `null`),
		`{"id":"c1","object":"chat.completion.chunk","created":7,"model":"kimi-k3","choices":[{"index":0,"delta":{"content":"world."},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":9,"total_tokens":29}}`,
	}
	var all []*canonical.StreamEvent
	for i, frame := range frames {
		events, err := a.DecodeStreamEvent("", []byte(frame))
		if err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		reasoning, text := streamTexts(events)
		switch i {
		case 0, 1:
			if reasoning == "" || text != "" || len(events) != 1 {
				t.Fatalf("frame %d: a thinking-only array gives one reasoning event; reasoning=%q text=%q events=%d", i, reasoning, text, len(events))
			}
		case 2:
			if reasoning != "" || text != "Hello " || len(events) != 1 {
				t.Fatalf("frame %d: a text-only array gives one text event; reasoning=%q text=%q events=%d", i, reasoning, text, len(events))
			}
		}
		all = append(all, events...)
	}
	if reasoning, text := streamTexts(all); reasoning != "Think hard." || text != "Hello world." {
		t.Fatalf("reasoning=%q text=%q, want %q and %q", reasoning, text, "Think hard.", "Hello world.")
	}
	last := all[len(all)-1]
	if last.Delta == nil || last.Delta.StopReason != canonical.StopReasonEnd {
		t.Fatalf("last event = %+v, want the finish event", last)
	}
	if last.Usage == nil || last.Usage.InputTokens != 20 || last.Usage.OutputTokens != 9 {
		t.Fatalf("usage = %+v, want 20 / 9", last.Usage)
	}
}

func TestDecodeStreamEvent_TypedDeltaContentWithOtherMembers(t *testing.T) {
	frame := typedDeltaChunk(`{"role":"assistant","reasoning_content":"first, ","content":[{"type":"thinking","thinking":[{"type":"text","text":"then."}]},{"type":"text","text":"A paper boat."},{"type":"reference","reference_ids":[1]}],"tool_calls":[{"index":0,"id":"call_lamp","type":"function","function":{"name":"light","arguments":"{}"}}]}`, `null`)
	events, err := NewAdapter().DecodeStreamEvent("", []byte(frame))
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(events) != 3 {
		t.Fatalf("events=%d, want reasoning, text, tool call", len(events))
	}
	if reasoning, text := streamTexts(events); reasoning != "first, then." || text != "A paper boat." {
		t.Fatalf("reasoning=%q text=%q", reasoning, text)
	}
	tool := events[2]
	if tool.Delta == nil || tool.Delta.ToolCall == nil || tool.Delta.ToolCall.ID != "call_lamp" || tool.Delta.ToolCall.Name != "light" {
		t.Fatalf("tool event = %+v", tool)
	}
}

func TestDecodeStreamEvent_PlainDeltaContentUnchanged(t *testing.T) {
	a := NewAdapter()
	for _, tc := range []struct {
		delta    string
		wantText string
		events   int
	}{
		{`{"role":"assistant","content":""}`, "", 1},
		{`{"role":"assistant","content":null}`, "", 1},
		{`{"content":"Hi"}`, "Hi", 1},
		{`{"role":"assistant","content":[]}`, "", 1},
	} {
		events, err := a.DecodeStreamEvent("", []byte(typedDeltaChunk(tc.delta, `null`)))
		if err != nil {
			t.Fatalf("%s: %v", tc.delta, err)
		}
		if _, text := streamTexts(events); text != tc.wantText || len(events) != tc.events {
			t.Fatalf("%s: text=%q events=%d, want %q and %d", tc.delta, text, len(events), tc.wantText, tc.events)
		}
	}
	for _, delta := range []string{`{"content":{"type":"text","text":"Hi"}}`, `{"content":7}`} {
		if _, err := a.DecodeStreamEvent("", []byte(typedDeltaChunk(delta, `null`))); err == nil || !strings.Contains(err.Error(), "openai decode stream") {
			t.Fatalf("%s: err=%v, want a decode error", delta, err)
		}
	}
}
