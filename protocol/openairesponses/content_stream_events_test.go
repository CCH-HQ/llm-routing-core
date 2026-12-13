package openairesponses

import (
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/anthropic"
)

func TestCatalogContentEventsDecodeToCrossProtocolContent(t *testing.T) {
	tests := []struct {
		name      string
		eventType string
		data      string
		wantKind  string
	}{
		{name: "output text delta", eventType: "response.output_text.delta", data: `{"type":"response.output_text.delta","item_id":"msg_1","delta":"hello"}`, wantKind: "text"},
		{name: "refusal delta", eventType: "response.refusal.delta", data: `{"type":"response.refusal.delta","item_id":"msg_1","delta":"cannot"}`, wantKind: "text"},
		{name: "reasoning text delta", eventType: "response.reasoning_text.delta", data: `{"type":"response.reasoning_text.delta","item_id":"rs_1","delta":"think"}`, wantKind: "reasoning"},
		{name: "reasoning summary delta", eventType: "response.reasoning_summary_text.delta", data: `{"type":"response.reasoning_summary_text.delta","item_id":"rs_1","delta":"summary"}`, wantKind: "reasoning"},
		{name: "audio delta", eventType: "response.audio.delta", data: `{"type":"response.audio.delta","delta":"UklGRg=="}`, wantKind: "text"},
		{name: "audio transcript delta", eventType: "response.audio.transcript.delta", data: `{"type":"response.audio.transcript.delta","delta":"spoken"}`, wantKind: "text"},
		{name: "function arguments delta", eventType: "response.function_call_arguments.delta", data: `{"type":"response.function_call_arguments.delta","item_id":"fc_1","delta":"{\"city\":"}`, wantKind: "tool"},
		{name: "custom tool input delta", eventType: "response.custom_tool_call_input.delta", data: `{"type":"response.custom_tool_call_input.delta","item_id":"ct_1","delta":"input"}`, wantKind: "tool"},
		{name: "code interpreter code delta", eventType: "response.code_interpreter_call_code.delta", data: `{"type":"response.code_interpreter_call_code.delta","item_id":"ci_1","delta":"print(1)"}`, wantKind: "text"},
		{name: "mcp arguments delta", eventType: "response.mcp_call_arguments.delta", data: `{"type":"response.mcp_call_arguments.delta","item_id":"mcp_1","delta":"{\"q\":"}`, wantKind: "tool"},
		{name: "partial image", eventType: "response.image_generation_call.partial_image", data: `{"type":"response.image_generation_call.partial_image","item_id":"ig_1","partial_image_b64":"iVBORw0KGgo="}`, wantKind: "text"},
		{name: "output text done", eventType: "response.output_text.done", data: `{"type":"response.output_text.done","item_id":"msg_1","text":"complete"}`, wantKind: "text"},
		{name: "reasoning text done", eventType: "response.reasoning_text.done", data: `{"type":"response.reasoning_text.done","item_id":"rs_1","text":"complete thought"}`, wantKind: "reasoning"},
		{name: "reasoning summary done", eventType: "response.reasoning_summary_text.done", data: `{"type":"response.reasoning_summary_text.done","item_id":"rs_1","text":"complete summary"}`, wantKind: "reasoning"},
		{name: "audio transcript done", eventType: "response.audio.transcript.done", data: `{"type":"response.audio.transcript.done","transcript":"complete transcript"}`, wantKind: "text"},
		{name: "refusal done", eventType: "response.refusal.done", data: `{"type":"response.refusal.done","item_id":"msg_1","refusal":"no"}`, wantKind: "text"},
		{name: "function arguments done", eventType: "response.function_call_arguments.done", data: `{"type":"response.function_call_arguments.done","item_id":"fc_1","name":"weather","arguments":"{\"city\":\"Paris\"}"}`, wantKind: "tool"},
		{name: "mcp arguments done", eventType: "response.mcp_call_arguments.done", data: `{"type":"response.mcp_call_arguments.done","item_id":"mcp_1","arguments":"{\"q\":\"docs\"}"}`, wantKind: "tool"},
		{name: "custom tool input done", eventType: "response.custom_tool_call_input.done", data: `{"type":"response.custom_tool_call_input.done","item_id":"ct_1","input":"complete input"}`, wantKind: "tool"},
		{name: "code interpreter code done", eventType: "response.code_interpreter_call_code.done", data: `{"type":"response.code_interpreter_call_code.done","item_id":"ci_1","code":"print(1)"}`, wantKind: "text"},
		{name: "function output item added", eventType: "response.output_item.added", data: `{"type":"response.output_item.added","item":{"id":"fc_1","call_id":"call_1","type":"function_call","name":"weather"}}`, wantKind: "tool"},
		{name: "mcp output item added", eventType: "response.output_item.added", data: `{"type":"response.output_item.added","item":{"id":"mcp_1","type":"mcp_call","name":"lookup"}}`, wantKind: "tool"},
		{name: "custom output item added", eventType: "response.output_item.added", data: `{"type":"response.output_item.added","item":{"id":"ct_1","call_id":"call_2","type":"custom_tool_call","name":"shell"}}`, wantKind: "tool"},
		{name: "shell output item added", eventType: "response.output_item.added", data: `{"type":"response.output_item.added","item":{"id":"sh_1","call_id":"call_3","type":"shell_call","name":"terminal"}}`, wantKind: "tool"},
	}

	responses := NewAdapter()
	anthropicAdapter := anthropic.NewAdapter()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			events, err := responses.DecodeStreamEvent(tt.eventType, []byte(tt.data))
			if err != nil {
				t.Fatalf("DecodeStreamEvent() error = %v", err)
			}
			if len(events) != 1 || events[0] == nil {
				t.Fatalf("DecodeStreamEvent() events = %+v, want one event", events)
			}
			evt := events[0]
			if evt.Type == canonical.StreamEventPing {
				t.Fatalf("catalog content event decoded as ping: %+v", evt)
			}
			switch tt.wantKind {
			case "text":
				if evt.Delta == nil || strings.TrimSpace(evt.Delta.Text) == "" {
					t.Fatalf("decoded event = %+v, want text delta", evt)
				}
			case "reasoning":
				if len(evt.ReasoningDelta) == 0 || strings.TrimSpace(evt.ReasoningDelta[0].Text) == "" {
					t.Fatalf("decoded event = %+v, want reasoning delta", evt)
				}
			case "tool":
				if evt.Delta == nil || evt.Delta.ToolCall == nil {
					t.Fatalf("decoded event = %+v, want tool call content", evt)
				}
			}

			evt.SourceProtocol = responses.Name()
			_, encoded, err := anthropicAdapter.EncodeStreamEvent(evt)
			if err != nil {
				t.Fatalf("Anthropic EncodeStreamEvent() error = %v", err)
			}
			if len(encoded) == 0 {
				t.Fatalf("catalog content event lost during cross-protocol encode: %+v", evt)
			}
		})
	}
}

func TestResponsesStreamDecoderSuppressesDoneSnapshotAfterDelta(t *testing.T) {
	decoder := NewAdapter().NewStreamDecoder()
	delta, err := decoder.DecodeStreamEvent("response.reasoning_text.delta", []byte(
		`{"type":"response.reasoning_text.delta","item_id":"rs_1","content_index":0,"delta":"think"}`,
	))
	if err != nil {
		t.Fatalf("DecodeStreamEvent(delta) error = %v", err)
	}
	if len(delta) != 1 || delta[0].Type != canonical.StreamEventDelta || len(delta[0].ReasoningDelta) != 1 {
		t.Fatalf("delta = %+v, want reasoning content", delta)
	}

	done, err := decoder.DecodeStreamEvent("response.reasoning_text.done", []byte(
		`{"type":"response.reasoning_text.done","item_id":"rs_1","content_index":0,"text":"think"}`,
	))
	if err != nil {
		t.Fatalf("DecodeStreamEvent(done) error = %v", err)
	}
	if len(done) != 1 || done[0].Type != canonical.StreamEventPing || len(done[0].ReasoningDelta) != 0 {
		t.Fatalf("done snapshot = %+v, want neutral after matching delta", done)
	}

	doneOnly, err := NewAdapter().NewStreamDecoder().DecodeStreamEvent(
		"response.reasoning_text.done",
		[]byte(`{"type":"response.reasoning_text.done","item_id":"rs_1","content_index":0,"text":"done-only"}`),
	)
	if err != nil {
		t.Fatalf("DecodeStreamEvent(done-only) error = %v", err)
	}
	if len(doneOnly) != 1 || doneOnly[0].Type != canonical.StreamEventDelta || len(doneOnly[0].ReasoningDelta) != 1 {
		t.Fatalf("done-only = %+v, want fallback reasoning content", doneOnly)
	}
}

func TestResponsesStreamDecoderDoesNotSuppressDoneAfterEmptyDelta(t *testing.T) {
	decoder := NewAdapter().NewStreamDecoder()
	_, err := decoder.DecodeStreamEvent("response.output_text.delta", []byte(
		`{"type":"response.output_text.delta","item_id":"msg_1","content_index":0,"delta":""}`,
	))
	if err != nil {
		t.Fatalf("DecodeStreamEvent(empty delta) error = %v", err)
	}
	done, err := decoder.DecodeStreamEvent("response.output_text.done", []byte(
		`{"type":"response.output_text.done","item_id":"msg_1","content_index":0,"text":"late content"}`,
	))
	if err != nil {
		t.Fatalf("DecodeStreamEvent(done) error = %v", err)
	}
	if len(done) != 1 || done[0].Type != canonical.StreamEventDelta || done[0].Delta == nil || done[0].Delta.Text != "late content" {
		t.Fatalf("done = %+v, want non-empty done fallback content", done)
	}
}

func TestResponsesStreamDecoderCarriesOutputItemToolMetadataIntoDeltas(t *testing.T) {
	decoder := NewAdapter().NewStreamDecoder()
	_, err := decoder.DecodeStreamEvent("response.output_item.added", []byte(
		`{"type":"response.output_item.added","item":{"id":"fc_1","call_id":"call_1","type":"function_call","name":"weather"}}`,
	))
	if err != nil {
		t.Fatalf("DecodeStreamEvent(output_item.added) error = %v", err)
	}
	events, err := decoder.DecodeStreamEvent("response.function_call_arguments.delta", []byte(
		`{"type":"response.function_call_arguments.delta","item_id":"fc_1","delta":"{\"city\":"}`,
	))
	if err != nil {
		t.Fatalf("DecodeStreamEvent(arguments.delta) error = %v", err)
	}
	if len(events) != 1 || events[0].Delta == nil || events[0].Delta.ToolCall == nil {
		t.Fatalf("events = %+v, want tool delta", events)
	}
	tool := events[0].Delta.ToolCall
	if tool.ID != "call_1" || tool.Name != "weather" {
		t.Fatalf("tool = %+v, want call_1/weather metadata from output item", tool)
	}
}

func TestResponsesStatefulEncoderPreservesSameProtocolSDKEvent(t *testing.T) {
	adapter := NewAdapter()
	encoder := adapter.NewStreamEncoder()
	raw := []byte(`{"type":"response.reasoning_text.delta","item_id":"rs_1","delta":"think"}`)
	events, err := protocol.EncodePreparedStreamEvents(encoder, &canonical.StreamEvent{
		Type:           canonical.StreamEventDelta,
		SourceProtocol: adapter.Name(),
		RawEventType:   "response.reasoning_text.delta",
		RawData:        raw,
		ReasoningDelta: []canonical.ContentBlock{{Type: canonical.ContentTypeReasoning, Text: "think"}},
	})
	if err != nil {
		t.Fatalf("EncodeStreamEvents() error = %v", err)
	}
	if len(events) != 1 || events[0].EventName != "response.reasoning_text.delta" || string(events[0].Data) != string(raw) {
		t.Fatalf("encoded events = %+v, want exact SDK event passthrough", events)
	}
}
