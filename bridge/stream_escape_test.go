// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/openaicompat"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

func TestEscapedStreamMarkers(t *testing.T) {
	for _, tc := range []struct {
		name, data string
	}{
		{"anthropic", `{"type":"message_\u0073top"}`},
		{"openairesponses", `{"type":"response\u002ecompleted"}`},
		{"gemini", `{"candidates":[{"finish\u0052eason":"STOP"}]}`},
		{"gemini", `{"promptFeedback":{"block\u0052eason":"SAFETY"}}`},
		{"google_interactions", `{"event_type":"interaction\u002ecomplete"}`},
		{"dashscope_generation", `{"output":{"finish\u005freason":"stop"}}`},
		{"hunyuan_chat", `{"Choices":[{"Finish\u0052eason":"stop"}]}`},
		{"cohere", `{"type":"message\u002dend"}`},
		{"ollama", `{"d\u006fne":true}`},
		{"ollama", `{"e\u0072ror":"upstream failed"}`},
	} {
		d := streamDecoder{name: tc.name}
		if !d.terminalFrame("", []byte(tc.data)) {
			t.Errorf("%s missed terminal frame %s", tc.name, tc.data)
		}
		if d.terminalFrame("", []byte(`{"delta":"\u002e","type":"message_delta"}`)) {
			t.Errorf("%s accepted an unrelated escape as terminal", tc.name)
		}
	}
}

func TestEscapedResponseCompletionPreservesUsage(t *testing.T) {
	adapter := bindTo(t, openairesponses.NewAdapter(), "openai.conversation.responses.create")
	for _, event := range []string{"", "message"} {
		dec := adapter.NewStreamDecoder()
		data := []byte(`{"type":"response\u002ecompleted","response":{"id":"resp_1","status":"completed","output":[],"usage":{"input_tokens":4,"output_tokens":2}}}`)
		events, err := dec.DecodeStreamEvent(event, data)
		if err != nil {
			t.Fatal(err)
		}
		done := 0
		for _, e := range events {
			if e.Type == canonical.StreamEventDone {
				done++
				if e.Usage == nil || e.Usage.InputTokens != 4 || e.Usage.OutputTokens != 2 {
					t.Errorf("event %q: usage = %+v", event, e.Usage)
				}
			}
		}
		if done != 1 {
			t.Errorf("event %q: got %d completion events, want 1", event, done)
		}
	}
}

func TestEscapedImageEventIsDelegated(t *testing.T) {
	dec := bindTo(t, openaicompat.NewAdapter(), "openai.conversation.chat_completions.create").NewStreamDecoder()
	events, err := dec.DecodeStreamEvent("", []byte(`{"type":"image\u005fgeneration.partial_image","b64_json":"iVBOR"}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].UsageDelta.ImagePartialCount != 1 {
		t.Errorf("missing partial image usage: %+v", events)
	}
}

func TestEscapedStreamItemIdentity(t *testing.T) {
	evt := &canonical.StreamEvent{}
	stampIdentity(evt, []protocol.EncodedStreamEvent{{Data: []byte(`{"it\u0065m":{"id":"key_1"}}`)}})
	if evt.ItemID != "key_1" {
		t.Errorf("item id = %q, want key_1", evt.ItemID)
	}
}
