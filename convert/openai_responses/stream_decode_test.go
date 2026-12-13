// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses_test

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var responsesDecoders = []string{"openai_responses", "xai_responses"}

func decodeStream(t *testing.T, codecID string, frames ...string) []*composite.StreamEvent {
	t.Helper()
	c, err := convert.NewDefault().Codec(codecID)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := c.NewStreamDecoder(structure.Call{Model: "test-model", Streaming: true, ClientCodec: "anthropic_messages"})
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

func deltas(evs []*composite.StreamEvent, typ v4.LanguageModelStreamPartType) string {
	text := ""
	for _, e := range evs {
		if e.Type == typ {
			text += structure.Deref(e.Delta)
		}
	}
	return text
}

type decodedCall struct{ id, name, input string }

func calls(evs []*composite.StreamEvent) []decodedCall {
	var out []decodedCall
	for _, e := range evs {
		if e.Type == v4.LanguageModelStreamPartTypeToolCall && !structure.Deref(e.ProviderExecuted) {
			out = append(out, decodedCall{structure.Deref(e.ToolCallID), structure.Deref(e.ToolName), structure.Deref(e.Input)})
		}
	}
	return out
}

const (
	createdFrame = `{"type":"response.created","response":{"id":"resp_lamp","object":"response","status":"in_progress","model":"test-model","output":[]}}`
	usageJSON    = `"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}`
)

func messageItem(id, text string) string {
	return `{"id":"` + id + `","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"` + text + `","annotations":[]}]}`
}

func reasoningItem(id, text string) string {
	return `{"id":"` + id + `","type":"reasoning","summary":[{"type":"summary_text","text":"` + text + `"}]}`
}

func functionCallItem(id, callID, name, arguments string) string {
	return `{"id":"` + id + `","type":"function_call","status":"completed","call_id":"` + callID + `","name":"` + name + `","arguments":` + quote(arguments) + `}`
}

func quote(s string) string {
	b, err := structure.MarshalRaw(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func streamedMessage(index, id, first, second string) []string {
	return []string{
		`{"type":"response.output_item.added","output_index":` + index + `,"item":{"id":"` + id + `","type":"message","status":"in_progress","role":"assistant","content":[]}}`,
		`{"type":"response.output_text.delta","item_id":"` + id + `","output_index":` + index + `,"content_index":0,"delta":"` + first + `"}`,
		`{"type":"response.output_text.delta","item_id":"` + id + `","output_index":` + index + `,"content_index":0,"delta":"` + second + `"}`,
		`{"type":"response.output_item.done","output_index":` + index + `,"item":` + messageItem(id, first+second) + `}`,
	}
}

func streamedReasoning(index, id, text string) []string {
	return []string{
		`{"type":"response.output_item.added","output_index":` + index + `,"item":{"id":"` + id + `","type":"reasoning","summary":[]}}`,
		`{"type":"response.reasoning_summary_part.added","item_id":"` + id + `","output_index":` + index + `,"summary_index":0,"part":{"type":"summary_text","text":""}}`,
		`{"type":"response.reasoning_summary_text.delta","item_id":"` + id + `","output_index":` + index + `,"summary_index":0,"delta":"` + text + `"}`,
		`{"type":"response.reasoning_summary_part.done","item_id":"` + id + `","output_index":` + index + `,"summary_index":0,"part":{"type":"summary_text","text":"` + text + `"}}`,
		`{"type":"response.output_item.done","output_index":` + index + `,"item":` + reasoningItem(id, text) + `}`,
	}
}

func streamedFunctionCall(index, id, callID, name, arguments string) []string {
	return []string{
		`{"type":"response.output_item.added","output_index":` + index + `,"item":{"id":"` + id + `","type":"function_call","status":"in_progress","call_id":"` + callID + `","name":"` + name + `","arguments":""}}`,
		`{"type":"response.function_call_arguments.delta","item_id":"` + id + `","output_index":` + index + `,"delta":` + quote(arguments) + `}`,
		`{"type":"response.output_item.done","output_index":` + index + `,"item":` + functionCallItem(id, callID, name, arguments) + `}`,
	}
}

func completed(items ...string) string {
	out := ""
	for i, it := range items {
		if i > 0 {
			out += ","
		}
		out += it
	}
	return `{"type":"response.completed","response":{"id":"resp_lamp","object":"response","status":"completed","model":"test-model","output":[` + out + `],` + usageJSON + `}}`
}

func frames(parts ...[]string) []string {
	out := []string{createdFrame}
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func TestStreamSecondMessageOnlyInCompleted(t *testing.T) {
	in := frames(
		streamedMessage("0", "msg_1", "The lamp ", "is on."),
		[]string{completed(messageItem("msg_1", "The lamp is on."), messageItem("msg_2", "The teapot is warm."))},
	)
	for _, id := range responsesDecoders {
		t.Run(id, func(t *testing.T) {
			evs := decodeStream(t, id, in...)
			if got, want := deltas(evs, v4.LanguageModelStreamPartTypeTextDelta), "The lamp is on.The teapot is warm."; got != want {
				t.Fatalf("text = %q, want %q", got, want)
			}
		})
	}
}

func TestStreamSecondReasoningOnlyInCompleted(t *testing.T) {
	in := frames(
		streamedReasoning("0", "rs_1", "Check the lamp."),
		streamedMessage("1", "msg_1", "The lamp ", "is on."),
		[]string{completed(
			reasoningItem("rs_1", "Check the lamp."), messageItem("msg_1", "The lamp is on."),
			reasoningItem("rs_2", "Then warm the teapot."), messageItem("msg_2", "Tea is ready."),
		)},
	)
	for _, id := range responsesDecoders {
		t.Run(id, func(t *testing.T) {
			evs := decodeStream(t, id, in...)
			if got, want := deltas(evs, v4.LanguageModelStreamPartTypeReasoningDelta), "Check the lamp.Then warm the teapot."; got != want {
				t.Fatalf("reasoning = %q, want %q", got, want)
			}
			if got, want := deltas(evs, v4.LanguageModelStreamPartTypeTextDelta), "The lamp is on.Tea is ready."; got != want {
				t.Fatalf("text = %q, want %q", got, want)
			}
		})
	}
}

func TestStreamCompletedRegeneratedIDsAreNotRepeated(t *testing.T) {
	in := frames(
		streamedReasoning("0", "rs_a", "Look at the shelf."),
		streamedMessage("1", "msg_a", "Three ", "books."),
		streamedFunctionCall("2", "fc_a", "call_shelf", "count_books", `{"shelf":"top"}`),
		[]string{completed(
			reasoningItem("rs_x", "Look at the shelf."), messageItem("msg_x", "Three books"),
			functionCallItem("fc_x", "call_other", "count_books", `{"shelf":"top"}`),
		)},
	)
	for _, id := range responsesDecoders {
		t.Run(id, func(t *testing.T) {
			evs := decodeStream(t, id, in...)
			if got, want := deltas(evs, v4.LanguageModelStreamPartTypeReasoningDelta), "Look at the shelf."; got != want {
				t.Fatalf("reasoning = %q, want %q", got, want)
			}
			if got, want := deltas(evs, v4.LanguageModelStreamPartTypeTextDelta), "Three books."; got != want {
				t.Fatalf("text = %q, want %q", got, want)
			}
			got := calls(evs)
			if len(got) != 1 || got[0] != (decodedCall{"call_shelf", "count_books", `{"shelf":"top"}`}) {
				t.Fatalf("tool calls = %+v, want the streamed call once", got)
			}
		})
	}
}

func TestStreamCompletedShiftedPositionsMatchByContent(t *testing.T) {
	in := frames(
		streamedReasoning("0", "rs_a", "Look at the shelf."),
		streamedMessage("1", "msg_a", "Three ", "books."),
		[]string{completed(messageItem("msg_x", "Three books."), messageItem("msg_new", "One lamp."))},
	)
	for _, id := range responsesDecoders {
		t.Run(id, func(t *testing.T) {
			evs := decodeStream(t, id, in...)
			if got, want := deltas(evs, v4.LanguageModelStreamPartTypeTextDelta), "Three books.One lamp."; got != want {
				t.Fatalf("text = %q, want %q", got, want)
			}
			if got, want := deltas(evs, v4.LanguageModelStreamPartTypeReasoningDelta), "Look at the shelf."; got != want {
				t.Fatalf("reasoning = %q, want %q", got, want)
			}
		})
	}
}

func TestStreamItemAddedOnlyIsCompletedFromTerminalEvent(t *testing.T) {
	in := frames(
		[]string{
			`{"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","status":"in_progress","role":"assistant","content":[]}}`,
			`{"type":"response.output_item.added","output_index":1,"item":{"id":"fc_1","type":"function_call","status":"in_progress","call_id":"call_shelf","name":"count_books","arguments":""}}`,
			completed(messageItem("msg_1", "The lamp is on."), functionCallItem("fc_1", "call_shelf", "count_books", `{"shelf":"top"}`)),
		},
	)
	for _, id := range responsesDecoders {
		t.Run(id, func(t *testing.T) {
			evs := decodeStream(t, id, in...)
			if got, want := deltas(evs, v4.LanguageModelStreamPartTypeTextDelta), "The lamp is on."; got != want {
				t.Fatalf("text = %q, want %q", got, want)
			}
			got := calls(evs)
			if len(got) != 1 || got[0] != (decodedCall{"call_shelf", "count_books", `{"shelf":"top"}`}) {
				t.Fatalf("tool calls = %+v, want the call once with its arguments", got)
			}
		})
	}
}

func TestStreamRepeatedTerminalEventDoesNotRepeatItems(t *testing.T) {
	output := messageItem("msg_1", "The lamp is on.") + "," + functionCallItem("fc_1", "call_shelf", "count_books", `{"shelf":"top"}`)
	in := []string{
		createdFrame,
		`{"type":"response.completed","response":{"id":"resp_lamp","status":"completed","output":[` + output + `],` + usageJSON + `}}`,
		`{"type":"response.done","response":{"id":"resp_lamp","status":"completed","output":[` + output + `],` + usageJSON + `}}`,
	}
	for _, id := range responsesDecoders {
		t.Run(id, func(t *testing.T) {
			evs := decodeStream(t, id, in...)
			if got, want := deltas(evs, v4.LanguageModelStreamPartTypeTextDelta), "The lamp is on."; got != want {
				t.Fatalf("text = %q, want %q", got, want)
			}
			if got := calls(evs); len(got) != 1 {
				t.Fatalf("tool calls = %+v, want one", got)
			}
		})
	}
}
