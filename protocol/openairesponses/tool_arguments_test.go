package openairesponses

import (
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

const objectArgumentsItemDone = `{"item":{"arguments":{"command":"ls -la","workdir":"/repo"},"call_id":"call_obj_1","id":"fc_obj_1","name":"shell","status":"completed","type":"function_call"},"output_index":1,"sequence_number":40,"type":"response.output_item.done"}`

const objectArgumentsWant = `{"command":"ls -la","workdir":"/repo"}`

func TestDecodeStreamAcceptsObjectToolArguments(t *testing.T) {
	cases := []struct {
		name      string
		eventType string
		data      string
	}{
		{name: "output_item.done", eventType: "response.output_item.done", data: objectArgumentsItemDone},
		{
			name:      "function_call_arguments.done",
			eventType: "response.function_call_arguments.done",
			data:      `{"arguments":{"command":"ls -la","workdir":"/repo"},"call_id":"call_obj_1","item_id":"fc_obj_1","name":"shell","output_index":1,"sequence_number":39,"type":"response.function_call_arguments.done"}`,
		},
		{
			name:      "response.completed output",
			eventType: "response.completed",
			data:      `{"response":{"id":"resp_obj","model":"gpt-5.5","status":"completed","output":[{"arguments":{"command":"ls -la","workdir":"/repo"},"call_id":"call_obj_1","id":"fc_obj_1","name":"shell","status":"completed","type":"function_call"}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}},"sequence_number":41,"type":"response.completed"}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			events, err := NewAdapter().NewStreamDecoder().DecodeStreamEvent(tc.eventType, []byte(tc.data))
			if err != nil {
				t.Fatalf("DecodeStreamEvent: %v", err)
			}
			got := ""
			for _, evt := range events {
				if args, ok := toolArguments(evt); ok {
					got = args
				}
			}
			if got != objectArgumentsWant {
				t.Fatalf("tool arguments = %q, want %q", got, objectArgumentsWant)
			}
		})
	}
}

func TestStreamFrameReaderMatchesDecoderOnObjectArguments(t *testing.T) {
	reader := NewAdapter().NewStreamFrameReader()
	if _, ok := reader.ReadStreamFrame("response.output_item.done", []byte(objectArgumentsItemDone)); !ok {
		t.Fatal("ReadStreamFrame rejected an output_item.done frame with object arguments")
	}
	state := reader.(*responsesStreamFrameReader).dec
	decoder := NewAdapter().NewStreamDecoder().(*responsesStreamDecoder)
	if _, err := decoder.DecodeStreamEvent("response.output_item.done", []byte(objectArgumentsItemDone)); err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if state.contentItems["fc_obj_1"] != decoder.contentItems["fc_obj_1"] || !decoder.contentItems["fc_obj_1"] {
		t.Fatalf("content item state: reader=%v decoder=%v, want both true", state.contentItems, decoder.contentItems)
	}
	if state.anyContent != decoder.anyContent {
		t.Fatalf("anyContent: reader=%v decoder=%v", state.anyContent, decoder.anyContent)
	}
}

func TestDecodeResponseAcceptsObjectToolArguments(t *testing.T) {
	body := `{"id":"resp_obj","object":"response","model":"gpt-5.5","status":"completed","output":[{"arguments":{"command":"ls -la","workdir":"/repo"},"call_id":"call_obj_1","id":"fc_obj_1","name":"shell","status":"completed","type":"function_call"}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}`
	resp, err := NewAdapter().DecodeResponse([]byte(body), nil)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	var got string
	for _, choice := range resp.Choices {
		for _, block := range choice.Message.Content {
			if block.Type == canonical.ContentTypeToolCall && block.ToolCall != nil {
				got = block.ToolCall.Arguments
			}
		}
	}
	if got != objectArgumentsWant {
		t.Fatalf("tool arguments = %q, want %q", got, objectArgumentsWant)
	}
}

func TestDecodeStreamRejectsScalarToolArguments(t *testing.T) {
	data := strings.Replace(objectArgumentsItemDone, `{"command":"ls -la","workdir":"/repo"}`, `42`, 1)
	if _, err := NewAdapter().NewStreamDecoder().DecodeStreamEvent("response.output_item.done", []byte(data)); err == nil {
		t.Fatal("DecodeStreamEvent accepted numeric tool arguments")
	}
	reader := NewAdapter().NewStreamFrameReader()
	if _, ok := reader.ReadStreamFrame("response.output_item.done", []byte(data)); ok {
		t.Fatal("ReadStreamFrame accepted numeric tool arguments")
	}
}
