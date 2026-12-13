package anthropic

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestStreamEventsMarkUsageAsCumulativeSnapshot(t *testing.T) {
	adapter := NewAdapter()
	for eventType, data := range map[string]string{
		"message_start": `{"type":"message_start","message":{"id":"msg_1","model":"claude-x","usage":{"input_tokens":10,"output_tokens":1}}}`,
		"message_delta": `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
	} {
		events, err := adapter.DecodeStreamEvent(eventType, []byte(data))
		if err != nil {
			t.Fatalf("%s: %v", eventType, err)
		}
		if len(events) == 0 || events[0].Usage == nil || events[0].UsageSemantics != canonical.StreamUsageCumulativeSnapshot {
			t.Fatalf("%s: usage semantics not marked: %+v", eventType, events)
		}
	}
}
