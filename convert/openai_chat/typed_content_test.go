// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat_test

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func decodeChatStream(t *testing.T, frames ...string) []*composite.StreamEvent {
	t.Helper()
	dec, err := chatCodec(t).NewStreamDecoder(structure.Call{Model: "test-model", Streaming: true, ClientCodec: "anthropic_messages"})
	if err != nil {
		t.Fatal(err)
	}
	var out []*composite.StreamEvent
	for _, f := range frames {
		evs, err := dec.Decode(structure.Frame{Data: []byte(f)})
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

func chunk(delta, finish string) string {
	return `{"id":"cmpl-shelf","object":"chat.completion.chunk","created":1,"model":"test-model","choices":[{"index":0,"delta":` + delta + `,"finish_reason":` + finish + `}]}`
}

func partTypes(evs []*composite.StreamEvent) []v4.LanguageModelStreamPartType {
	var out []v4.LanguageModelStreamPartType
	for _, e := range evs {
		out = append(out, e.Type)
	}
	return out
}

func joinDeltas(evs []*composite.StreamEvent, typ v4.LanguageModelStreamPartType) string {
	text := ""
	for _, e := range evs {
		if e.Type == typ {
			text += structure.Deref(e.Delta)
		}
	}
	return text
}

type streamedCall struct{ id, name, input string }

func streamedCalls(evs []*composite.StreamEvent) []streamedCall {
	var out []streamedCall
	for _, e := range evs {
		if e.Type == v4.LanguageModelStreamPartTypeToolCall {
			out = append(out, streamedCall{structure.Deref(e.ToolCallID), structure.Deref(e.ToolName), structure.Deref(e.Input)})
		}
	}
	return out
}

func TestStreamDecodesTypedContentBlocks(t *testing.T) {
	evs := decodeChatStream(t,
		chunk(`{"role":"assistant","content":[{"type":"thinking","thinking":[{"type":"text","text":"Check the "}]}]}`, "null"),
		chunk(`{"content":[{"type":"thinking","thinking":[{"type":"text","text":"shelf"},{"type":"text","text":"."}]}]}`, "null"),
		chunk(`{"content":[{"type":"text","text":"Three "}]}`, "null"),
		chunk(`{"content":"books."}`, `"stop"`),
		`[DONE]`,
	)
	for _, e := range evs {
		if e.Type == v4.LanguageModelStreamPartTypeError {
			t.Fatalf("typed content produced an error part: %s", e.Error)
		}
	}
	if got, want := joinDeltas(evs, v4.LanguageModelStreamPartTypeReasoningDelta), "Check the shelf."; got != want {
		t.Fatalf("reasoning = %q, want %q", got, want)
	}
	if got, want := joinDeltas(evs, v4.LanguageModelStreamPartTypeTextDelta), "Three books."; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}

	ended, started := -1, -1
	for i, typ := range partTypes(evs) {
		switch typ {
		case v4.LanguageModelStreamPartTypeReasoningEnd:
			ended = i
		case v4.LanguageModelStreamPartTypeTextStart:
			started = i
		}
	}
	if ended < 0 || started < 0 || ended > started {
		t.Fatalf("reasoning-end at %d, text-start at %d: %v", ended, started, partTypes(evs))
	}
}

func TestStreamDecodesThinkingAndTextInOneChunk(t *testing.T) {
	evs := decodeChatStream(t,
		chunk(`{"role":"assistant","content":[{"type":"thinking","thinking":[{"type":"text","text":"Count them."}]},{"type":"text","text":"Three books."},{"type":"reference","reference_ids":[1]}]}`, `"stop"`),
		`[DONE]`,
	)
	if got := joinDeltas(evs, v4.LanguageModelStreamPartTypeReasoningDelta); got != "Count them." {
		t.Fatalf("reasoning = %q", got)
	}
	if got := joinDeltas(evs, v4.LanguageModelStreamPartTypeTextDelta); got != "Three books." {
		t.Fatalf("text = %q", got)
	}
}

func TestDecodeResponseTypedContentBlocks(t *testing.T) {
	body := `{"id":"cmpl-shelf","object":"chat.completion","created":1,"model":"test-model","choices":[{"index":0,"message":{"role":"assistant","content":[` +
		`{"type":"thinking","thinking":[{"type":"text","text":"Check the "},{"type":"text","text":"shelf."}]},{"type":"text","text":"Three books."}]},"finish_reason":"stop"}],` +
		`"usage":{"prompt_tokens":20,"completion_tokens":9,"total_tokens":29}}`
	resp, _, err := chatCodec(t).DecodeResponse(structure.Call{Model: "test-model", ClientCodec: "anthropic_messages"}, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	content := resp.Language.Content
	if len(content) != 2 {
		t.Fatalf("content has %d parts, want reasoning and text: %+v", len(content), content)
	}
	if content[0].Type != v4.LanguageModelContentTypeReasoning || structure.Deref(content[0].Text) != "Check the shelf." {
		t.Fatalf("content[0] = %s %q", content[0].Type, structure.Deref(content[0].Text))
	}
	if content[1].Type != v4.LanguageModelContentTypeText || structure.Deref(content[1].Text) != "Three books." {
		t.Fatalf("content[1] = %s %q", content[1].Type, structure.Deref(content[1].Text))
	}
}

func TestStreamToolCallContinuationKeepsIDAndName(t *testing.T) {
	evs := decodeChatStream(t,
		chunk(`{"role":"assistant","content":null,"tool_calls":[{"index":0,"id":"LampCal01","type":"function","function":{"name":"switch_lamp","arguments":""}}]}`, "null"),
		chunk(`{"tool_calls":[{"index":0,"id":"null","function":{"name":"","arguments":"{\"room\":"}}]}`, "null"),
		chunk(`{"tool_calls":[{"id":"","function":{"name":"","arguments":"\"study\"}"}}]}`, "null"),
		chunk(`{}`, `"tool_calls"`),
		`[DONE]`,
	)
	got := streamedCalls(evs)
	if len(got) != 1 || got[0] != (streamedCall{"LampCal01", "switch_lamp", `{"room":"study"}`}) {
		t.Fatalf("tool calls = %+v, want one call with the id, name and complete arguments", got)
	}
	if args := joinDeltas(evs, v4.LanguageModelStreamPartTypeToolInputDelta); args != `{"room":"study"}` {
		t.Fatalf("tool-input-delta = %q", args)
	}
}

func TestStreamToolCallIndexOnlyOnContinuation(t *testing.T) {
	evs := decodeChatStream(t,
		chunk(`{"role":"assistant","tool_calls":[{"id":"call_book","type":"function","function":{"name":"find_book","arguments":""}}]}`, "null"),
		chunk(`{"tool_calls":[{"index":0,"function":{"arguments":"{\"title\":\"Dune\"}"}}]}`, "null"),
		chunk(`{}`, `"tool_calls"`),
		`[DONE]`,
	)
	got := streamedCalls(evs)
	if len(got) != 1 || got[0] != (streamedCall{"call_book", "find_book", `{"title":"Dune"}`}) {
		t.Fatalf("tool calls = %+v", got)
	}
}

func TestStreamToolCallContinuationRepeatsEmptyIDAndName(t *testing.T) {
	evs := decodeChatStream(t,
		chunk(`{"role":"assistant","tool_calls":[{"index":0,"id":"call_book","type":"function","function":{"name":"find_book","arguments":"{\"title\":"}}]}`, "null"),
		chunk(`{"tool_calls":[{"index":0,"id":"","type":"function","function":{"name":"","arguments":"\"Dune\"}"}}]}`, "null"),
		chunk(`{}`, `"tool_calls"`),
		`[DONE]`,
	)
	got := streamedCalls(evs)
	if len(got) != 1 || got[0] != (streamedCall{"call_book", "find_book", `{"title":"Dune"}`}) {
		t.Fatalf("tool calls = %+v", got)
	}
}

func TestStreamParallelToolCallsStaySeparate(t *testing.T) {
	want := []streamedCall{{"", "find_book", `{"title":"Dune"}`}, {"", "switch_lamp", `{"room":"study"}`}}
	for name, frames := range map[string][]string{
		"indexed": {
			chunk(`{"role":"assistant","tool_calls":[{"index":0,"id":"call_book","type":"function","function":{"name":"find_book","arguments":""}}]}`, "null"),
			chunk(`{"tool_calls":[{"index":1,"id":"call_lamp","type":"function","function":{"name":"switch_lamp","arguments":""}}]}`, "null"),
			chunk(`{"tool_calls":[{"index":0,"function":{"arguments":"{\"title\":\"Dune\"}"}}]}`, "null"),
			chunk(`{"tool_calls":[{"index":1,"function":{"arguments":"{\"room\":\"study\"}"}}]}`, "null"),
		},
		"without index and id": {
			chunk(`{"role":"assistant","tool_calls":[{"type":"function","function":{"name":"find_book","arguments":"{\"title\":\"Dune\"}"}}]}`, "null"),
			chunk(`{"tool_calls":[{"type":"function","function":{"name":"switch_lamp","arguments":"{\"room\":\"study\"}"}}]}`, "null"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			evs := decodeChatStream(t, append(frames, chunk(`{}`, `"tool_calls"`), `[DONE]`)...)
			got := streamedCalls(evs)
			if len(got) != len(want) {
				t.Fatalf("tool calls = %+v, want two", got)
			}
			ids := map[string]bool{}
			for i, c := range got {
				if c.name != want[i].name || c.input != want[i].input || c.id == "" || ids[c.id] {
					t.Fatalf("tool calls = %+v", got)
				}
				ids[c.id] = true
			}
		})
	}
}
