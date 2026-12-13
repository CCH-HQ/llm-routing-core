package openairesponses

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

type streamFrame struct {
	eventType string
	data      string
}

func decodeFrames(t *testing.T, frames []streamFrame) []*canonical.StreamEvent {
	t.Helper()
	dec := NewAdapter().NewStreamDecoder()
	var completed []*canonical.StreamEvent
	for _, f := range frames {
		events, err := dec.DecodeStreamEvent(f.eventType, []byte(f.data))
		if err != nil {
			t.Fatalf("decode %s: %v", f.eventType, err)
		}
		if f.eventType == "response.completed" {
			completed = events
		}
	}
	return completed
}

func contentOf(events []*canonical.StreamEvent) []string {
	var out []string
	for _, evt := range events {
		if evt == nil {
			continue
		}
		for _, block := range evt.ReasoningDelta {
			if block.Text != "" {
				out = append(out, "reasoning:"+block.Text)
			}
		}
		if evt.Delta != nil && evt.Delta.Text != "" {
			out = append(out, "text:"+evt.Delta.Text)
		}
		if evt.Delta != nil && evt.Delta.ToolCall != nil && evt.Delta.ToolCall.Arguments != "" {
			out = append(out, "tool:"+evt.Delta.ToolCall.ID+":"+evt.Delta.ToolCall.Arguments)
		}
	}
	return out
}

var regeneratedIDFrames = []streamFrame{
	{"response.output_item.added", `{"item":{"id":"item_79f419c9fc24f8f5a1a9aa6e","status":"in_progress","summary":[],"type":"reasoning"},"output_index":0,"sequence_number":1,"type":"response.output_item.added"}`},
	{"response.reasoning_summary_text.delta", `{"delta":"Need to read docs.","item_id":"item_79f419c9fc24f8f5a1a9aa6e","output_index":0,"sequence_number":3,"summary_index":0,"type":"response.reasoning_summary_text.delta"}`},
	{"response.reasoning_summary_text.done", `{"item_id":"item_79f419c9fc24f8f5a1a9aa6e","output_index":0,"sequence_number":41,"summary_index":0,"text":"Need to read docs.","type":"response.reasoning_summary_text.done"}`},
	{"response.output_item.done", `{"item":{"id":"item_79f419c9fc24f8f5a1a9aa6e","status":"completed","summary":[{"text":"Need to read docs.","type":"summary_text"}],"type":"reasoning"},"output_index":0,"sequence_number":43,"type":"response.output_item.done"}`},
	{"response.output_item.added", `{"item":{"arguments":"","call_id":"call_5997b2620b214dbc9bcf6ae8","id":"item_35dc979e29e64920854d78b2","name":"read","status":"in_progress","type":"function_call"},"output_index":1,"sequence_number":44,"type":"response.output_item.added"}`},
	{"response.function_call_arguments.delta", `{"call_id":"call_5997b2620b214dbc9bcf6ae8","delta":"{\"path\":\"/repo/docs/packages.md\"}","item_id":"item_35dc979e29e64920854d78b2","name":"read","output_index":1,"sequence_number":45,"type":"response.function_call_arguments.delta"}`},
	{"response.function_call_arguments.done", `{"arguments":"{\"path\":\"/repo/docs/packages.md\"}","call_id":"call_5997b2620b214dbc9bcf6ae8","item_id":"item_35dc979e29e64920854d78b2","name":"read","output_index":1,"sequence_number":129,"type":"response.function_call_arguments.done"}`},
	{"response.output_item.done", `{"item":{"arguments":"{\"path\":\"/repo/docs/packages.md\"}","call_id":"call_5997b2620b214dbc9bcf6ae8","id":"item_35dc979e29e64920854d78b2","name":"read","status":"completed","type":"function_call"},"output_index":1,"sequence_number":130,"type":"response.output_item.done"}`},
	{"response.completed", `{"type":"response.completed","response":{"id":"cmb-7156bc3ac21611f1bf1adef59db297cc","object":"response","created_at":1791353712,"model":"glm-5.3","status":"completed","output":[{"type":"reasoning","id":"item_c5693f42ef3e965776140f51","summary":[{"type":"summary_text","text":"Need to read docs."}]},{"type":"function_call","id":"item_7f744f8342d2abb77933cae0","status":"completed","call_id":"call_5997b2620b214dbc9bcf6ae8","name":"read","arguments":"{\"path\":\"/repo/docs/packages.md\"}"}],"usage":{"input_tokens":9097,"output_tokens":129,"total_tokens":9226}},"sequence_number":133}`},
}

func TestStreamDecoderSkipsCompletedItemsWithRegeneratedIDs(t *testing.T) {
	if got := contentOf(decodeFrames(t, regeneratedIDFrames)); len(got) != 0 {
		t.Fatalf("response.completed repeated streamed content: %q", got)
	}
}

func TestStreamDecoderSynthesizesCompletedOnlyItems(t *testing.T) {
	completed := streamFrame{"response.completed", `{"type":"response.completed","response":{"id":"resp_1","object":"response","status":"completed","model":"glm-5.3","output":[{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"done"}]},{"type":"function_call","id":"fc_1","call_id":"call_1","name":"bash","arguments":"{\"command\":\"ls\"}"}]}}`}
	got := contentOf(decodeFrames(t, []streamFrame{completed}))
	want := []string{"text:done", `tool:call_1:{"command":"ls"}`}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("completed-only content = %q, want %q", got, want)
	}

	frames := []streamFrame{
		{"response.reasoning_summary_text.delta", `{"delta":"think","item_id":"rs_1","output_index":0,"summary_index":0,"type":"response.reasoning_summary_text.delta"}`},
		{"response.completed", `{"type":"response.completed","response":{"id":"resp_2","object":"response","status":"completed","model":"glm-5.3","output":[{"type":"message","id":"msg_9","role":"assistant","content":[{"type":"output_text","text":"answer"}]}]}}`},
	}
	got = contentOf(decodeFrames(t, frames))
	if len(got) != 1 || got[0] != "text:answer" {
		t.Fatalf("content = %q, want [text:answer]", got)
	}
}
