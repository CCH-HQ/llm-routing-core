package openairesponses

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func TestDecodeStreamKeepsWhitespaceOnlyContent(t *testing.T) {
	cases := []struct {
		name      string
		eventType string
		data      string
		want      string
		read      func(*canonical.StreamEvent) (string, bool)
	}{
		{
			name:      "function call arguments delta space",
			eventType: "response.function_call_arguments.delta",
			data:      `{"call_id":"bash_156_60f5a2df","delta":" ","item_id":"item_7b06431737ecec8b8c5780dd","name":"bash","output_index":1,"sequence_number":40,"type":"response.function_call_arguments.delta"}`,
			want:      " ",
			read:      toolArguments,
		},
		{
			name:      "custom tool input delta newline",
			eventType: "response.custom_tool_call_input.delta",
			data:      `{"call_id":"call_patch","delta":"\n","item_id":"ctc_1","output_index":1,"sequence_number":12,"type":"response.custom_tool_call_input.delta"}`,
			want:      "\n",
			read:      toolArguments,
		},
		{
			name:      "reasoning summary delta newline",
			eventType: "response.reasoning_summary_text.delta",
			data:      `{"delta":"\n","item_id":"item_9e32201a4d43e0c74d9bb560","output_index":1,"sequence_number":38,"summary_index":0,"type":"response.reasoning_summary_text.delta"}`,
			want:      "\n",
			read:      reasoningText,
		},
		{
			name:      "reasoning text delta space",
			eventType: "response.reasoning_text.delta",
			data:      `{"delta":" ","item_id":"rs_1","output_index":0,"content_index":0,"sequence_number":5,"type":"response.reasoning_text.delta"}`,
			want:      " ",
			read:      reasoningText,
		},
		{
			name:      "output text delta space",
			eventType: "response.output_text.delta",
			data:      `{"type":"response.output_text.delta","sequence_number":4,"item_id":"msg_ft_dlyig3kngqw73e07p","output_index":0,"content_index":0,"delta":" ","logprobs":[]}`,
			want:      " ",
			read:      deltaText,
		},
		{
			name:      "output text done space",
			eventType: "response.output_text.done",
			data:      `{"type":"response.output_text.done","sequence_number":5,"item_id":"msg_ft_dlyig3kngqw73e07p","output_index":0,"content_index":0,"text":" ","logprobs":[]}`,
			want:      " ",
			read:      deltaText,
		},
		{
			name:      "function call arguments done",
			eventType: "response.function_call_arguments.done",
			data:      `{"arguments":"{\"command\":\"cd /repo && mise run check 2>&1 | tail -8\"}","call_id":"bash_156_60f5a2df","item_id":"item_7b06431737ecec8b8c5780dd","name":"bash","output_index":1,"sequence_number":61,"type":"response.function_call_arguments.done"}`,
			want:      `{"command":"cd /repo && mise run check 2>&1 | tail -8"}`,
			read:      toolArguments,
		},
	}
	decoders := map[string]func() protocol.StreamEventDecoder{
		"stateless": func() protocol.StreamEventDecoder { return NewAdapter() },
		"stateful":  func() protocol.StreamEventDecoder { return NewAdapter().NewStreamDecoder() },
	}
	for decoderName, newDecoder := range decoders {
		for _, tc := range cases {
			t.Run(decoderName+"/"+tc.name, func(t *testing.T) {
				events, err := newDecoder().DecodeStreamEvent(tc.eventType, []byte(tc.data))
				if err != nil {
					t.Fatalf("DecodeStreamEvent: %v", err)
				}
				var got []string
				for _, evt := range events {
					if value, ok := tc.read(evt); ok {
						got = append(got, value)
					}
				}
				if len(got) != 1 || got[0] != tc.want {
					t.Fatalf("decoded content = %q, want [%q]", got, tc.want)
				}
			})
		}
	}
}

func TestDecodeOutputItemDoneKeepsArguments(t *testing.T) {
	data := `{"item":{"arguments":"{\"command\":\"cd /repo && timeout 60 mise run check 2>&1\"}","call_id":"bash_156_60f5a2df","id":"item_7b06431737ecec8b8c5780dd","name":"bash","status":"completed","type":"function_call"},"output_index":1,"sequence_number":62,"type":"response.output_item.done"}`
	events, err := NewAdapter().NewStreamDecoder().DecodeStreamEvent("response.output_item.done", []byte(data))
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	want := `{"command":"cd /repo && timeout 60 mise run check 2>&1"}`
	for _, evt := range events {
		if args, ok := toolArguments(evt); ok {
			if args != want {
				t.Fatalf("arguments = %q, want %q", args, want)
			}
			return
		}
	}
	t.Fatalf("output_item.done produced no tool call: %+v", events)
}

func toolArguments(evt *canonical.StreamEvent) (string, bool) {
	if evt.Delta == nil || evt.Delta.ToolCall == nil {
		return "", false
	}
	return evt.Delta.ToolCall.Arguments, true
}

func reasoningText(evt *canonical.StreamEvent) (string, bool) {
	if len(evt.ReasoningDelta) == 0 {
		return "", false
	}
	text := ""
	for _, block := range evt.ReasoningDelta {
		text += block.Text
	}
	return text, true
}

func deltaText(evt *canonical.StreamEvent) (string, bool) {
	if evt.Delta == nil || evt.Delta.Text == "" {
		return "", false
	}
	return evt.Delta.Text, true
}
