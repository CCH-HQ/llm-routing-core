// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages_test

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func decodeAnthropicStream(t *testing.T, frames ...string) []*composite.StreamEvent {
	t.Helper()
	dec, err := codec(t).NewStreamDecoder(structure.Call{Model: "test-model", Streaming: true, ClientCodec: "openai_chat"})
	if err != nil {
		t.Fatal(err)
	}
	var out []*composite.StreamEvent
	for _, f := range frames {
		evs, err := dec.Decode(structure.Frame{Event: gjson.Get(f, "type").String(), Data: []byte(f)})
		if err != nil {
			t.Fatalf("decode %s: %v", f, err)
		}
		out = append(out, evs...)
	}
	tail, err := dec.Close()
	if err != nil {
		t.Fatal(err)
	}
	return append(out, tail...)
}

func toolCallInputs(evs []*composite.StreamEvent) (calls, streamed map[string]string) {
	calls, streamed = map[string]string{}, map[string]string{}
	for _, e := range evs {
		switch e.Type {
		case v4.LanguageModelStreamPartTypeToolCall:
			calls[structure.Deref(e.ToolCallID)] += structure.Deref(e.Input)
		case v4.LanguageModelStreamPartTypeToolInputDelta:
			streamed[structure.Deref(e.ID)] += structure.Deref(e.Delta)
		}
	}
	return calls, streamed
}

func chatArguments(t *testing.T, evs []*composite.StreamEvent) map[int64]string {
	t.Helper()
	c, err := convert.NewDefault().Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	enc, err := c.NewStreamEncoder(structure.Call{Model: "test-model", Streaming: true, ClientCodec: "openai_chat"})
	if err != nil {
		t.Fatal(err)
	}
	args := map[int64]string{}
	for _, ev := range evs {
		fs, err := enc.Encode(ev)
		if err != nil {
			t.Fatalf("encode %s: %v", ev.Type, err)
		}
		for _, f := range fs {
			for _, tc := range gjson.GetBytes(f.Data, "choices.0.delta.tool_calls").Array() {
				args[tc.Get("index").Int()] += tc.Get("function.arguments").String()
			}
		}
	}
	return args
}

func toolUseStream(blocks ...string) []string {
	out := []string{`{"type":"message_start","message":{"id":"msg_shelf","type":"message","role":"assistant","model":"test-model","content":[],"stop_reason":null,"usage":{"input_tokens":10,"output_tokens":1}}}`}
	out = append(out, blocks...)
	return append(out,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":12}}`,
		`{"type":"message_stop"}`,
	)
}

func TestStreamToolInputInBlockStartRepeatedInDeltas(t *testing.T) {
	evs := decodeAnthropicStream(t, toolUseStream(
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_book","name":"find_book","input":{"title":"Dune"}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"title\":"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"\"Dune\"}"}}`,
		`{"type":"content_block_stop","index":0}`,
	)...)
	calls, streamed := toolCallInputs(evs)
	if len(calls) != 1 || calls["toolu_book"] != `{"title":"Dune"}` {
		t.Fatalf("tool-call inputs = %v, want one call with the input once", calls)
	}
	if streamed["toolu_book"] != "" {
		t.Fatalf("tool-input-delta = %q: the repeated deltas must not be emitted next to the complete input", streamed["toolu_book"])
	}
	if got := chatArguments(t, evs); len(got) != 1 || got[0] != `{"title":"Dune"}` {
		t.Fatalf("chat arguments = %v, want the arguments exactly once", got)
	}
}

func TestStreamToolInputInBlockStartWithoutDeltas(t *testing.T) {
	evs := decodeAnthropicStream(t, toolUseStream(
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_book","name":"find_book","input":{"title":"Dune"}}}`,
		`{"type":"content_block_stop","index":0}`,
	)...)
	calls, _ := toolCallInputs(evs)
	if len(calls) != 1 || calls["toolu_book"] != `{"title":"Dune"}` {
		t.Fatalf("tool-call inputs = %v", calls)
	}
	if got := chatArguments(t, evs); len(got) != 1 || got[0] != `{"title":"Dune"}` {
		t.Fatalf("chat arguments = %v, want the arguments exactly once", got)
	}
}

func TestStreamToolInputFromDeltas(t *testing.T) {
	evs := decodeAnthropicStream(t, toolUseStream(
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_book","name":"find_book","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"title\":"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"\"Dune\"}"}}`,
		`{"type":"content_block_stop","index":0}`,
	)...)
	calls, streamed := toolCallInputs(evs)
	if len(calls) != 1 || calls["toolu_book"] != `{"title":"Dune"}` || streamed["toolu_book"] != `{"title":"Dune"}` {
		t.Fatalf("tool-call inputs = %v, tool-input-delta = %v", calls, streamed)
	}
	if got := chatArguments(t, evs); len(got) != 1 || got[0] != `{"title":"Dune"}` {
		t.Fatalf("chat arguments = %v, want the arguments exactly once", got)
	}
}

func TestStreamToolWithoutArgumentsYieldsEmptyObject(t *testing.T) {
	for name, deltas := range map[string][]string{
		"no delta":    nil,
		"empty delta": {`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":""}}`},
	} {
		t.Run(name, func(t *testing.T) {
			blocks := []string{`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_lamps","name":"list_lamps","input":{}}}`}
			blocks = append(blocks, deltas...)
			blocks = append(blocks, `{"type":"content_block_stop","index":0}`)
			evs := decodeAnthropicStream(t, toolUseStream(blocks...)...)
			calls, _ := toolCallInputs(evs)
			if len(calls) != 1 || calls["toolu_lamps"] != "{}" {
				t.Fatalf("tool-call inputs = %v, want {}", calls)
			}
			if got := chatArguments(t, evs); len(got) != 1 || got[0] != "{}" {
				t.Fatalf("chat arguments = %v, want {}", got)
			}
		})
	}
}
