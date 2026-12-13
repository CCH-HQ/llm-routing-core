package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

type encodedFrame struct {
	name string
	data map[string]any
}

func encodeCrossStream(t *testing.T, events []*canonical.StreamEvent) []encodedFrame {
	t.Helper()
	enc := NewAdapter().NewStreamEncoder()
	var frames []encodedFrame
	for _, evt := range events {
		encoded, err := protocol.EncodePreparedStreamEvents(enc, evt)
		if err != nil {
			t.Fatalf("encode %s: %v", evt.Type, err)
		}
		for _, e := range encoded {
			var data map[string]any
			if err := json.Unmarshal(e.Data, &data); err != nil {
				t.Fatalf("decode %s data %s: %v", e.EventName, e.Data, err)
			}
			frames = append(frames, encodedFrame{name: e.EventName, data: data})
		}
	}
	return frames
}

func assertWellFormedBlocks(t *testing.T, frames []encodedFrame) ([]string, []string) {
	t.Helper()
	var kinds, contents []string
	open := -1
	for _, f := range frames {
		switch f.name {
		case "content_block_start":
			idx := int(f.data["index"].(float64))
			if open != -1 {
				t.Fatalf("content_block_start index %d while block %d is still open; frames=%v", idx, open, frames)
			}
			if idx != len(kinds) {
				t.Fatalf("content_block_start index %d, want %d", idx, len(kinds))
			}
			block := f.data["content_block"].(map[string]any)
			kinds = append(kinds, block["type"].(string))
			contents = append(contents, "")
			open = idx
		case "content_block_delta":
			idx := int(f.data["index"].(float64))
			if idx != open {
				t.Fatalf("content_block_delta index %d, open block %d", idx, open)
			}
			delta := f.data["delta"].(map[string]any)
			switch delta["type"] {
			case "text_delta":
				if kinds[idx] != "text" {
					t.Fatalf("text_delta on %s block", kinds[idx])
				}
				contents[idx] += delta["text"].(string)
			case "thinking_delta":
				if kinds[idx] != "thinking" {
					t.Fatalf("thinking_delta on %s block", kinds[idx])
				}
				contents[idx] += delta["thinking"].(string)
			case "signature_delta":
				if kinds[idx] != "thinking" {
					t.Fatalf("signature_delta on %s block", kinds[idx])
				}
			case "input_json_delta":
				if kinds[idx] != "tool_use" {
					t.Fatalf("input_json_delta on %s block", kinds[idx])
				}
				contents[idx] += delta["partial_json"].(string)
			default:
				t.Fatalf("unknown delta type %v", delta["type"])
			}
		case "content_block_stop":
			idx := int(f.data["index"].(float64))
			if idx != open {
				t.Fatalf("content_block_stop index %d, open block %d", idx, open)
			}
			open = -1
		case "message_delta":
			if open != -1 {
				t.Fatalf("message_delta while block %d is open", open)
			}
		}
	}
	return kinds, contents
}

func stopReasonOf(t *testing.T, frames []encodedFrame) string {
	t.Helper()
	for _, f := range frames {
		if f.name == "message_delta" {
			return f.data["delta"].(map[string]any)["stop_reason"].(string)
		}
	}
	t.Fatal("no message_delta")
	return ""
}

func TestStreamEncoder_ReasoningTextToolUseGetSequentialBlocks(t *testing.T) {
	src := "openairesponses"
	events := []*canonical.StreamEvent{
		{Type: canonical.StreamEventStart, SourceProtocol: src, ResponseID: "resp_1", Model: "kimi-k3"},
		{Type: canonical.StreamEventStart, SourceProtocol: src, ItemID: "rs_1"},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, ReasoningDelta: []canonical.ContentBlock{{Type: canonical.ContentTypeReasoning, Text: "Need to "}}},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, ReasoningDelta: []canonical.ContentBlock{{Type: canonical.ContentTypeReasoning, Text: "read a.go."}}},
		{Type: canonical.StreamEventStart, SourceProtocol: src, ItemID: "msg_1"},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, Delta: &canonical.StreamDelta{Text: "Reading."}, ContentDelta: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "Reading."}}},
		{Type: canonical.StreamEventStart, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "call_1", Name: "Read"}}},
		{Type: canonical.StreamEventStart, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "call_1", Name: "Read"}}},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "call_1", Name: "Read", Arguments: `{"file_path":`}}},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "call_1", Name: "Read", Arguments: `"a.go"}`}}},
		{Type: canonical.StreamEventDone, SourceProtocol: src, Delta: &canonical.StreamDelta{StopReason: canonical.StopReasonToolUse}, FinishReason: string(canonical.StopReasonToolUse)},
	}
	frames := encodeCrossStream(t, events)
	kinds, contents := assertWellFormedBlocks(t, frames)
	want := []string{"thinking", "text", "tool_use"}
	if len(kinds) != len(want) || kinds[0] != want[0] || kinds[1] != want[1] || kinds[2] != want[2] {
		t.Fatalf("blocks=%v, want %v", kinds, want)
	}
	if contents[0] != "Need to read a.go." || contents[1] != "Reading." || contents[2] != `{"file_path":"a.go"}` {
		t.Fatalf("contents=%q", contents)
	}
	for _, f := range frames {
		if f.name == "content_block_start" && f.data["content_block"].(map[string]any)["type"] == "tool_use" {
			block := f.data["content_block"].(map[string]any)
			if block["id"] != "call_1" || block["name"] != "Read" {
				t.Fatalf("tool_use start=%v", block)
			}
		}
	}
	if got := stopReasonOf(t, frames); got != "tool_use" {
		t.Fatalf("stop_reason=%q", got)
	}
}

func TestStreamEncoder_CompleteToolArgumentsNotRepeated(t *testing.T) {
	src := "openairesponses"
	withDeltas := []*canonical.StreamEvent{
		{Type: canonical.StreamEventStart, SourceProtocol: src, ResponseID: "resp_1"},
		{Type: canonical.StreamEventStart, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "call_1", Name: "Bash"}}},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "call_1", Arguments: `{"command":"ls"}`}}},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "call_1", Arguments: `{"command":"ls"}`, Complete: true}}},
		{Type: canonical.StreamEventDone, SourceProtocol: src, Delta: &canonical.StreamDelta{StopReason: canonical.StopReasonToolUse}},
	}
	_, contents := assertWellFormedBlocks(t, encodeCrossStream(t, withDeltas))
	if len(contents) != 1 || contents[0] != `{"command":"ls"}` {
		t.Fatalf("tool arguments=%q, want one copy", contents)
	}

	completeOnly := []*canonical.StreamEvent{
		{Type: canonical.StreamEventStart, SourceProtocol: src, ResponseID: "resp_1"},
		{Type: canonical.StreamEventStart, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "call_1", Name: "Bash"}}},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "call_1", Arguments: `{"command":"ls"}`, Complete: true}}},
		{Type: canonical.StreamEventDone, SourceProtocol: src, Delta: &canonical.StreamDelta{StopReason: canonical.StopReasonToolUse}},
	}
	_, contents = assertWellFormedBlocks(t, encodeCrossStream(t, completeOnly))
	if len(contents) != 1 || contents[0] != `{"command":"ls"}` {
		t.Fatalf("tool arguments=%q, want the complete arguments once", contents)
	}
}

func TestStreamEncoder_TwoToolCallsGetTwoBlocks(t *testing.T) {
	src := "openaicompat"
	events := []*canonical.StreamEvent{
		{Type: canonical.StreamEventStart, SourceProtocol: src, ResponseID: "chatcmpl_1"},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, Delta: &canonical.StreamDelta{Text: "Two reads."}},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "call_a", Name: "Read", Arguments: `{"file_path":"a.go"}`}}},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "call_b", Name: "Read", Arguments: `{"file_path":"b.go"}`}}},
		{Type: canonical.StreamEventDone, SourceProtocol: src, Delta: &canonical.StreamDelta{StopReason: canonical.StopReasonToolUse}},
	}
	kinds, contents := assertWellFormedBlocks(t, encodeCrossStream(t, events))
	if len(kinds) != 3 || kinds[0] != "text" || kinds[1] != "tool_use" || kinds[2] != "tool_use" {
		t.Fatalf("blocks=%v", kinds)
	}
	if contents[1] != `{"file_path":"a.go"}` || contents[2] != `{"file_path":"b.go"}` {
		t.Fatalf("contents=%q", contents)
	}
}

func TestStreamEncoder_ItemStartWithoutContentOpensNoBlock(t *testing.T) {
	src := "openairesponses"
	events := []*canonical.StreamEvent{
		{Type: canonical.StreamEventStart, SourceProtocol: src, ResponseID: "resp_1"},
		{Type: canonical.StreamEventStart, SourceProtocol: src, ItemID: "rs_1"},
		{Type: canonical.StreamEventStart, SourceProtocol: src, ItemID: "msg_1"},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, Delta: &canonical.StreamDelta{Text: "hi"}},
		{Type: canonical.StreamEventDone, SourceProtocol: src, Delta: &canonical.StreamDelta{StopReason: canonical.StopReasonEnd}},
	}
	kinds, contents := assertWellFormedBlocks(t, encodeCrossStream(t, events))
	if len(kinds) != 1 || kinds[0] != "text" || contents[0] != "hi" {
		t.Fatalf("blocks=%v contents=%q", kinds, contents)
	}
}
