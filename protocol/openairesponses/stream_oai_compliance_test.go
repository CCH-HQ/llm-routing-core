package openairesponses

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

type streamCapture struct {
	Events []streamCaptureEvent
}

type streamCaptureEvent struct {
	Name    string
	Payload map[string]any
}

func captureStream(t *testing.T, adapter *Adapter, evts []*canonical.StreamEvent) streamCapture {
	t.Helper()
	factory, ok := any(adapter).(protocol.StreamEncoderFactory)
	if !ok {
		t.Fatalf("openairesponses adapter does not implement protocol.StreamEncoderFactory")
	}
	encoder := factory.NewStreamEncoder()
	if encoder == nil {
		t.Fatalf("NewStreamEncoder returned nil")
	}
	var capture streamCapture
	for _, evt := range evts {
		encoded, err := protocol.EncodePreparedStreamEvents(encoder, evt)
		if err != nil {
			t.Fatalf("EncodeStreamEvents(%+v): %v", evt, err)
		}
		for _, item := range encoded {
			if item.Data == nil {
				continue
			}
			var payload map[string]any
			if err := json.Unmarshal(item.Data, &payload); err != nil {
				t.Fatalf("unmarshal encoded event %q: %v data=%s", item.EventName, err, item.Data)
			}
			capture.Events = append(capture.Events, streamCaptureEvent{Name: item.EventName, Payload: payload})
		}
	}
	return capture
}

func makeAnthropicTextStream(deltas []string) []*canonical.StreamEvent {
	evts := []*canonical.StreamEvent{
		{
			Type:               canonical.StreamEventStart,
			RawEventType:       "message_start",
			SourceProtocol:     "anthropic",
			SourceSDKType:      "anthropic",
			SourceEventName:    "message_start",
			ResponseID:         "msg_01ABC",
			ProviderResponseID: "msg_01ABC",
			Model:              "claude-haiku-4-5-20251001",
			Usage: &canonical.Usage{
				InputTokens:  10,
				OutputTokens: 0,
			},
		},
		{
			Type:            canonical.StreamEventStart,
			RawEventType:    "content_block_start",
			SourceProtocol:  "anthropic",
			SourceSDKType:   "anthropic",
			SourceEventName: "content_block_start",
		},
	}
	for _, d := range deltas {
		evts = append(evts, &canonical.StreamEvent{
			Type:            canonical.StreamEventDelta,
			RawEventType:    "content_block_delta",
			SourceProtocol:  "anthropic",
			SourceSDKType:   "anthropic",
			SourceEventName: "content_block_delta",
			Delta:           &canonical.StreamDelta{Text: d},
			ContentDelta:    []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: d}},
		})
	}
	evts = append(evts,
		&canonical.StreamEvent{
			Type:            canonical.StreamEventDelta,
			RawEventType:    "content_block_stop",
			SourceProtocol:  "anthropic",
			SourceSDKType:   "anthropic",
			SourceEventName: "content_block_stop",
		},
		&canonical.StreamEvent{
			Type:            canonical.StreamEventDelta,
			RawEventType:    "message_delta",
			SourceProtocol:  "anthropic",
			SourceSDKType:   "anthropic",
			SourceEventName: "message_delta",
			Delta:           &canonical.StreamDelta{StopReason: canonical.StopReasonEnd},
			FinishReason:    string(canonical.StopReasonEnd),
			Usage: &canonical.Usage{
				InputTokens:  10,
				OutputTokens: 5,
				TotalTokens:  15,
			},
		},
		&canonical.StreamEvent{
			Type:            canonical.StreamEventDone,
			RawEventType:    "message_stop",
			SourceProtocol:  "anthropic",
			SourceSDKType:   "anthropic",
			SourceEventName: "message_stop",
			Usage: &canonical.Usage{
				InputTokens:  10,
				OutputTokens: 5,
				TotalTokens:  15,
			},
		},
	)
	return evts
}

func requireField(t *testing.T, ev streamCaptureEvent, key string) any {
	t.Helper()
	v, ok := ev.Payload[key]
	if !ok {
		t.Fatalf("event %q missing required field %q; payload=%v", ev.Name, key, ev.Payload)
	}
	return v
}

func requireString(t *testing.T, ev streamCaptureEvent, key string) string {
	t.Helper()
	v := requireField(t, ev, key)
	s, ok := v.(string)
	if !ok {
		t.Fatalf("event %q field %q want string got %T (%v)", ev.Name, key, v, v)
	}
	return s
}

func requireInt(t *testing.T, ev streamCaptureEvent, key string) int {
	t.Helper()
	v := requireField(t, ev, key)
	f, ok := v.(float64)
	if !ok {
		t.Fatalf("event %q field %q want number got %T (%v)", ev.Name, key, v, v)
	}
	return int(f)
}

func TestEncodeStreamEvent_TextDeltaHasAllRequiredFields(t *testing.T) {
	adapter := NewAdapter()
	capture := captureStream(t, adapter, makeAnthropicTextStream([]string{"hi"}))

	var delta *streamCaptureEvent
	for i := range capture.Events {
		if capture.Events[i].Name == "response.output_text.delta" {
			delta = &capture.Events[i]
			break
		}
	}
	if delta == nil {
		t.Fatalf("no response.output_text.delta event; got %v", capture.Events)
	}
	requireString(t, *delta, "type")
	requireString(t, *delta, "delta")
	requireString(t, *delta, "item_id")
	requireInt(t, *delta, "content_index")
	requireInt(t, *delta, "output_index")
	requireInt(t, *delta, "sequence_number")
	logprobs := requireField(t, *delta, "logprobs")
	if _, ok := logprobs.([]any); !ok {
		t.Fatalf("logprobs want array got %T (%v)", logprobs, logprobs)
	}
}

func TestEncodeStreamEvent_FullSequence(t *testing.T) {
	adapter := NewAdapter()
	capture := captureStream(t, adapter, makeAnthropicTextStream([]string{"K", "ay", "."}))

	want := []string{
		"response.created",
		"response.output_item.added",
		"response.content_part.added",
		"response.output_text.delta",
		"response.output_text.delta",
		"response.output_text.delta",
		"response.output_text.done",
		"response.content_part.done",
		"response.output_item.done",
		"response.completed",
	}
	got := make([]string, 0, len(capture.Events))
	for _, ev := range capture.Events {
		got = append(got, ev.Name)
	}
	if !equalStringSlices(got, want) {
		t.Fatalf("event sequence mismatch\nwant: %v\ngot:  %v", want, got)
	}

	var textDone, partDone, itemDone *streamCaptureEvent
	for i := range capture.Events {
		switch capture.Events[i].Name {
		case "response.output_text.done":
			textDone = &capture.Events[i]
		case "response.content_part.done":
			partDone = &capture.Events[i]
		case "response.output_item.done":
			itemDone = &capture.Events[i]
		}
	}
	if got := requireString(t, *textDone, "text"); got != "Kay." {
		t.Fatalf("output_text.done.text = %q, want Kay.", got)
	}
	partRaw := requireField(t, *partDone, "part")
	part, _ := partRaw.(map[string]any)
	if part["type"] != "output_text" {
		t.Fatalf("content_part.done.part.type = %v, want output_text", part["type"])
	}
	if part["text"] != "Kay." {
		t.Fatalf("content_part.done.part.text = %v, want Kay.", part["text"])
	}
	if ann, ok := part["annotations"].([]any); !ok || ann == nil {
		t.Fatalf("content_part.done.part.annotations should be empty array, got %v", part["annotations"])
	}
	itemRaw := requireField(t, *itemDone, "item")
	item, _ := itemRaw.(map[string]any)
	if item["type"] != "message" {
		t.Fatalf("output_item.done.item.type = %v, want message", item["type"])
	}
	if item["role"] != "assistant" {
		t.Fatalf("output_item.done.item.role = %v, want assistant", item["role"])
	}
	if item["status"] != "completed" {
		t.Fatalf("output_item.done.item.status = %v, want completed", item["status"])
	}
	contents, _ := item["content"].([]any)
	if len(contents) != 1 {
		t.Fatalf("output_item.done.item.content len = %d, want 1", len(contents))
	}
	c0, _ := contents[0].(map[string]any)
	if c0["type"] != "output_text" || c0["text"] != "Kay." {
		t.Fatalf("output_item.done.item.content[0] = %v, want output_text/Kay.", c0)
	}
}

func TestEncodeStreamEvent_CompletedHasFullResponseObject(t *testing.T) {
	adapter := NewAdapter()
	capture := captureStream(t, adapter, makeAnthropicTextStream([]string{"hi"}))

	var done *streamCaptureEvent
	for i := range capture.Events {
		if capture.Events[i].Name == "response.completed" {
			done = &capture.Events[i]
			break
		}
	}
	if done == nil {
		t.Fatalf("no response.completed event")
	}
	if done.Payload["type"] != "response.completed" {
		t.Fatalf("completed.type = %v", done.Payload["type"])
	}
	if _, ok := done.Payload["sequence_number"]; !ok {
		t.Fatalf("completed missing sequence_number")
	}
	respRaw, ok := done.Payload["response"].(map[string]any)
	if !ok {
		t.Fatalf("completed.response is not object: %v", done.Payload["response"])
	}
	if respRaw["object"] != "response" {
		t.Fatalf("completed.response.object = %v, want response", respRaw["object"])
	}
	if respRaw["status"] != "completed" {
		t.Fatalf("completed.response.status = %v, want completed", respRaw["status"])
	}
	if s, _ := respRaw["id"].(string); s == "" {
		t.Fatalf("completed.response.id empty")
	}
	if _, ok := respRaw["created_at"]; !ok {
		t.Fatalf("completed.response missing created_at")
	}
	if s, _ := respRaw["model"].(string); s == "" {
		t.Fatalf("completed.response.model empty")
	}
	out, ok := respRaw["output"].([]any)
	if !ok || len(out) == 0 {
		t.Fatalf("completed.response.output empty: %v", respRaw["output"])
	}
	msg, _ := out[0].(map[string]any)
	if msg["type"] != "message" {
		t.Fatalf("completed.response.output[0].type = %v, want message", msg["type"])
	}
	mc, _ := msg["content"].([]any)
	if len(mc) != 1 {
		t.Fatalf("completed.response.output[0].content len = %d", len(mc))
	}
	if mc[0].(map[string]any)["text"] != "hi" {
		t.Fatalf("completed.response.output[0].content[0].text = %v, want hi", mc[0])
	}
	usage, ok := respRaw["usage"].(map[string]any)
	if !ok {
		t.Fatalf("completed.response.usage missing: %v", respRaw["usage"])
	}
	if int(usage["input_tokens"].(float64)) != 10 || int(usage["output_tokens"].(float64)) != 5 {
		t.Fatalf("completed.response.usage = %v", usage)
	}
	if _, ok := usage["input_tokens_details"].(map[string]any); !ok {
		t.Fatalf("completed.response.usage.input_tokens_details missing")
	}
	if _, ok := usage["output_tokens_details"].(map[string]any); !ok {
		t.Fatalf("completed.response.usage.output_tokens_details missing")
	}
}

func TestEncodeStreamEvent_CreatedOnce(t *testing.T) {
	adapter := NewAdapter()
	capture := captureStream(t, adapter, makeAnthropicTextStream([]string{"hi"}))

	count := 0
	for _, ev := range capture.Events {
		if ev.Name == "response.created" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("response.created emitted %d times, want exactly 1; sequence=%v",
			count, eventNames(capture.Events))
	}
}

func TestEncodeStreamEvent_SequenceNumberMonotonic(t *testing.T) {
	adapter := NewAdapter()
	capture := captureStream(t, adapter, makeAnthropicTextStream([]string{"K", "ay", "."}))

	if len(capture.Events) == 0 {
		t.Fatalf("no events emitted")
	}
	last := -1
	for i, ev := range capture.Events {
		raw, ok := ev.Payload["sequence_number"]
		if !ok {
			t.Fatalf("event[%d] %q missing sequence_number; payload=%v", i, ev.Name, ev.Payload)
		}
		f, ok := raw.(float64)
		if !ok {
			t.Fatalf("event[%d] %q sequence_number not number: %T %v", i, ev.Name, raw, raw)
		}
		n := int(f)
		if i == 0 && n != 0 {
			t.Fatalf("first event sequence_number = %d, want 0", n)
		}
		if n <= last {
			t.Fatalf("event[%d] %q sequence_number %d not > previous %d", i, ev.Name, n, last)
		}
		last = n
	}
}

func TestEncodeStreamEvent_ToolCall(t *testing.T) {
	adapter := NewAdapter()

	chunks := []string{`{"loc`, `ation":"NY"}`}

	evts := []*canonical.StreamEvent{
		{
			Type:               canonical.StreamEventStart,
			RawEventType:       "message_start",
			SourceProtocol:     "anthropic",
			SourceSDKType:      "anthropic",
			SourceEventName:    "message_start",
			ResponseID:         "msg_TOOL",
			ProviderResponseID: "msg_TOOL",
			Model:              "claude-haiku-4-5-20251001",
			Usage:              &canonical.Usage{InputTokens: 5, OutputTokens: 0},
		},
		{
			Type:            canonical.StreamEventStart,
			RawEventType:    "content_block_start",
			SourceProtocol:  "anthropic",
			SourceSDKType:   "anthropic",
			SourceEventName: "content_block_start",
			Delta: &canonical.StreamDelta{
				ToolCall: &canonical.ToolCallDelta{
					ID:   "toolu_01",
					Name: "get_weather",
				},
			},
		},
	}
	for _, c := range chunks {
		evts = append(evts, &canonical.StreamEvent{
			Type:            canonical.StreamEventDelta,
			RawEventType:    "content_block_delta",
			SourceProtocol:  "anthropic",
			SourceSDKType:   "anthropic",
			SourceEventName: "content_block_delta",
			Delta: &canonical.StreamDelta{
				ToolCall: &canonical.ToolCallDelta{Arguments: c},
			},
			ToolCallDelta: []canonical.ToolCallDelta{{Arguments: c}},
		})
	}
	evts = append(evts,
		&canonical.StreamEvent{
			Type:            canonical.StreamEventDelta,
			RawEventType:    "content_block_stop",
			SourceProtocol:  "anthropic",
			SourceSDKType:   "anthropic",
			SourceEventName: "content_block_stop",
		},
		&canonical.StreamEvent{
			Type:            canonical.StreamEventDelta,
			RawEventType:    "message_delta",
			SourceProtocol:  "anthropic",
			SourceSDKType:   "anthropic",
			SourceEventName: "message_delta",
			Delta:           &canonical.StreamDelta{StopReason: canonical.StopReasonToolUse},
			FinishReason:    string(canonical.StopReasonToolUse),
			Usage: &canonical.Usage{
				InputTokens:  5,
				OutputTokens: 8,
				TotalTokens:  13,
			},
		},
		&canonical.StreamEvent{
			Type:            canonical.StreamEventDone,
			RawEventType:    "message_stop",
			SourceProtocol:  "anthropic",
			SourceSDKType:   "anthropic",
			SourceEventName: "message_stop",
			Usage:           &canonical.Usage{InputTokens: 5, OutputTokens: 8, TotalTokens: 13},
		},
	)

	capture := captureStream(t, adapter, evts)
	got := eventNames(capture.Events)
	want := []string{
		"response.created",
		"response.output_item.added",
		"response.function_call_arguments.delta",
		"response.function_call_arguments.delta",
		"response.function_call_arguments.done",
		"response.output_item.done",
		"response.completed",
	}
	if !equalStringSlices(got, want) {
		t.Fatalf("tool-call event sequence mismatch\nwant: %v\ngot:  %v", want, got)
	}

	var itemAdded, deltaA, deltaB, doneArgs, itemDone, completed streamCaptureEvent
	for _, ev := range capture.Events {
		switch ev.Name {
		case "response.output_item.added":
			itemAdded = ev
		case "response.function_call_arguments.delta":
			if deltaA.Name == "" {
				deltaA = ev
			} else {
				deltaB = ev
			}
		case "response.function_call_arguments.done":
			doneArgs = ev
		case "response.output_item.done":
			itemDone = ev
		case "response.completed":
			completed = ev
		}
	}
	itemRaw := requireField(t, itemAdded, "item").(map[string]any)
	if itemRaw["type"] != "function_call" {
		t.Fatalf("output_item.added.item.type = %v, want function_call", itemRaw["type"])
	}
	if itemRaw["name"] != "get_weather" {
		t.Fatalf("output_item.added.item.name = %v, want get_weather", itemRaw["name"])
	}
	if _, ok := itemRaw["call_id"]; !ok {
		t.Fatalf("output_item.added.item missing call_id; got %v", itemRaw)
	}

	for _, d := range []streamCaptureEvent{deltaA, deltaB} {
		requireString(t, d, "type")
		requireString(t, d, "delta")
		requireString(t, d, "item_id")
		requireInt(t, d, "output_index")
		requireInt(t, d, "sequence_number")
	}
	if deltaA.Payload["delta"].(string) != chunks[0] || deltaB.Payload["delta"].(string) != chunks[1] {
		t.Fatalf("function_call args delta = %v / %v, want %q / %q",
			deltaA.Payload["delta"], deltaB.Payload["delta"], chunks[0], chunks[1])
	}

	requireString(t, doneArgs, "type")
	if got := requireString(t, doneArgs, "arguments"); got != strings.Join(chunks, "") {
		t.Fatalf("function_call args done = %q, want %q", got, strings.Join(chunks, ""))
	}
	requireString(t, doneArgs, "item_id")
	requireString(t, doneArgs, "name")
	requireInt(t, doneArgs, "output_index")
	requireInt(t, doneArgs, "sequence_number")

	doneItemRaw := requireField(t, itemDone, "item").(map[string]any)
	if doneItemRaw["type"] != "function_call" {
		t.Fatalf("output_item.done.item.type = %v", doneItemRaw["type"])
	}
	if doneItemRaw["arguments"] != strings.Join(chunks, "") {
		t.Fatalf("output_item.done.item.arguments = %v", doneItemRaw["arguments"])
	}

	respRaw := requireField(t, completed, "response").(map[string]any)
	outs, _ := respRaw["output"].([]any)
	if len(outs) == 0 {
		t.Fatalf("completed.response.output empty")
	}
	found := false
	for _, o := range outs {
		om, _ := o.(map[string]any)
		if om["type"] == "function_call" {
			found = true
		}
	}
	if !found {
		t.Fatalf("completed.response.output missing function_call, got %v", outs)
	}
}

func TestEncodeStreamEvent_ReasoningDelta(t *testing.T) {
	adapter := NewAdapter()
	evts := []*canonical.StreamEvent{
		{
			Type:               canonical.StreamEventStart,
			RawEventType:       "message_start",
			SourceProtocol:     "anthropic",
			ResponseID:         "msg_R",
			ProviderResponseID: "msg_R",
			Model:              "claude-haiku-4-5-20251001",
			Usage:              &canonical.Usage{InputTokens: 3},
		},
		{
			Type:           canonical.StreamEventStart,
			RawEventType:   "content_block_start",
			SourceProtocol: "anthropic",
		},
		{
			Type:           canonical.StreamEventDelta,
			RawEventType:   "content_block_delta",
			SourceProtocol: "anthropic",
			ReasoningDelta: []canonical.ContentBlock{{Type: canonical.ContentTypeReasoning, Text: "think"}},
		},
		{
			Type:           canonical.StreamEventDelta,
			RawEventType:   "content_block_stop",
			SourceProtocol: "anthropic",
		},
		{
			Type:           canonical.StreamEventDelta,
			RawEventType:   "message_delta",
			SourceProtocol: "anthropic",
			Delta:          &canonical.StreamDelta{StopReason: canonical.StopReasonEnd},
			Usage:          &canonical.Usage{InputTokens: 3, OutputTokens: 2, TotalTokens: 5},
		},
		{
			Type:           canonical.StreamEventDone,
			RawEventType:   "message_stop",
			SourceProtocol: "anthropic",
			Usage:          &canonical.Usage{InputTokens: 3, OutputTokens: 2, TotalTokens: 5},
		},
	}
	capture := captureStream(t, adapter, evts)

	var reasoning *streamCaptureEvent
	for i := range capture.Events {
		if capture.Events[i].Name == "response.reasoning_text.delta" {
			reasoning = &capture.Events[i]
			break
		}
	}
	if reasoning == nil {
		t.Fatalf("no response.reasoning_text.delta event; got %v", eventNames(capture.Events))
	}
	requireString(t, *reasoning, "type")
	if got := requireString(t, *reasoning, "delta"); got != "think" {
		t.Fatalf("reasoning_text.delta.delta = %q, want think", got)
	}
	requireString(t, *reasoning, "item_id")
	requireInt(t, *reasoning, "content_index")
	requireInt(t, *reasoning, "output_index")
	requireInt(t, *reasoning, "sequence_number")
}

func eventNames(events []streamCaptureEvent) []string {
	out := make([]string, 0, len(events))
	for _, ev := range events {
		out = append(out, ev.Name)
	}
	return out
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
