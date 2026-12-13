package anthropic

import (
	"testing"
)

func TestStreamDecoderDropsHostedToolArguments(t *testing.T) {
	dec := NewAdapter().NewStreamDecoder()
	frames := []struct{ event, data string }{
		{"content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{}}}`},
		{"content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"query\": \"weather\"}"}}`},
		{"content_block_stop", `{"type":"content_block_stop","index":1}`},
		{"content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"Read","input":{}}}`},
		{"content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"file_path\":\"a.go\"}"}}`},
	}
	var hostedArgs, clientArgs string
	for i, f := range frames {
		events, err := dec.DecodeStreamEvent(f.event, []byte(f.data))
		if err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		for _, evt := range events {
			if len(evt.RawData) == 0 {
				t.Fatalf("frame %d lost its raw data", i)
			}
			if evt.Delta == nil || evt.Delta.ToolCall == nil {
				continue
			}
			if i == 1 {
				hostedArgs += evt.Delta.ToolCall.Arguments
			} else {
				clientArgs += evt.Delta.ToolCall.Arguments
			}
		}
	}
	if hostedArgs != "" {
		t.Fatalf("hosted tool arguments leaked as a tool call: %q", hostedArgs)
	}
	if clientArgs != `{"file_path":"a.go"}` {
		t.Fatalf("tool_use arguments = %q", clientArgs)
	}
}
