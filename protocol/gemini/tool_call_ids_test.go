package gemini

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestToolCallIDsDistinctForSameNameCalls(t *testing.T) {
	body := `{"contents":[
		{"role":"user","parts":[{"text":"read both"}]},
		{"role":"model","parts":[{"functionCall":{"name":"Read","args":{"p":"a"}}},{"functionCall":{"name":"Read","args":{"p":"b"}}},{"functionCall":{"id":"native_1","name":"Grep","args":{}}}]},
		{"role":"user","parts":[{"functionResponse":{"name":"Read","response":{"r":"a"}}},{"functionResponse":{"name":"Read","response":{"r":"b"}}},{"functionResponse":{"id":"native_1","name":"Grep","response":{}}}]}]}`
	req, err := NewAdapter().DecodeRequest([]byte(body), nil)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	var calls, results []string
	for _, msg := range req.Messages {
		for _, block := range msg.Content {
			switch block.Type {
			case canonical.ContentTypeToolCall:
				calls = append(calls, block.ToolCall.ID)
			case canonical.ContentTypeToolResult:
				results = append(results, block.ToolResult.ToolCallID)
			}
		}
	}
	if len(calls) != 3 || calls[0] == calls[1] || calls[2] != "native_1" {
		t.Fatalf("call ids=%v", calls)
	}
	if len(results) != 3 || results[0] != calls[0] || results[1] != calls[1] || results[2] != "native_1" {
		t.Fatalf("result ids=%v, call ids=%v", results, calls)
	}
	if calls[0] != stableToolCallIDByName("Read") {
		t.Fatalf("first call id %q must keep the name-based id", calls[0])
	}
}

func TestStreamDecoderToolCallIDsAcrossFrames(t *testing.T) {
	dec := NewAdapter().NewStreamDecoder()
	first, err := dec.DecodeStreamEvent("", []byte(`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"Read","args":{"p":"a"}}}]}}]}`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	second, err := dec.DecodeStreamEvent("", []byte(`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"Read","args":{"p":"b"}}}]},"finishReason":"STOP"}]}`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(first) != 1 || len(second) != 2 {
		t.Fatalf("events=%d,%d", len(first), len(second))
	}
	a, b := first[0].Delta.ToolCall.ID, second[0].Delta.ToolCall.ID
	if a == "" || a == b {
		t.Fatalf("ids %q %q must differ", a, b)
	}
	done := second[1]
	if done.Type != canonical.StreamEventDone || done.Delta.StopReason != canonical.StopReasonToolUse {
		t.Fatalf("done=%+v", done.Delta)
	}
}
