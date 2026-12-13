// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type terminalItem struct {
	kind     string
	text     string
	streamed bool

	regenerated, rewritten bool
}

func (it terminalItem) arguments(text string) string {
	return `{"title":` + terminalQuote(text) + `}`
}

func terminalQuote(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func (it terminalItem) streamFrames(i int) []string {
	idx, id := strconv.Itoa(i), "item_"+strconv.Itoa(i)
	switch it.kind {
	case "message":
		return []string{
			`{"type":"response.output_item.added","output_index":` + idx + `,"item":{"id":"` + id + `","type":"message","status":"in_progress","role":"assistant","content":[]}}`,
			`{"type":"response.output_text.delta","item_id":"` + id + `","output_index":` + idx + `,"content_index":0,"delta":` + terminalQuote(it.text) + `}`,
			`{"type":"response.output_item.done","output_index":` + idx + `,"item":` + it.item(i, false) + `}`,
		}
	case "reasoning":
		return []string{
			`{"type":"response.output_item.added","output_index":` + idx + `,"item":{"id":"` + id + `","type":"reasoning","summary":[]}}`,
			`{"type":"response.reasoning_summary_part.added","item_id":"` + id + `","output_index":` + idx + `,"summary_index":0,"part":{"type":"summary_text","text":""}}`,
			`{"type":"response.reasoning_summary_text.delta","item_id":"` + id + `","output_index":` + idx + `,"summary_index":0,"delta":` + terminalQuote(it.text) + `}`,
			`{"type":"response.output_item.done","output_index":` + idx + `,"item":` + it.item(i, false) + `}`,
		}
	}
	return []string{
		`{"type":"response.output_item.added","output_index":` + idx + `,"item":{"id":"` + id + `","type":"function_call","status":"in_progress","call_id":"call_` + idx + `","name":"find_book","arguments":""}}`,
		`{"type":"response.function_call_arguments.delta","item_id":"` + id + `","output_index":` + idx + `,"delta":` + terminalQuote(it.arguments(it.text)) + `}`,
		`{"type":"response.output_item.done","output_index":` + idx + `,"item":` + it.item(i, false) + `}`,
	}
}

func (it terminalItem) item(i int, terminal bool) string {
	id, callID, text := "item_"+strconv.Itoa(i), "call_"+strconv.Itoa(i), it.text
	if terminal && it.streamed && it.regenerated {
		id, callID = "regen_"+strconv.Itoa(i), "recall_"+strconv.Itoa(i)
		if it.rewritten {
			text += " (second edition)"
		}
	}
	switch it.kind {
	case "message":
		return `{"id":"` + id + `","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":` + terminalQuote(text) + `,"annotations":[]}]}`
	case "reasoning":
		return `{"id":"` + id + `","type":"reasoning","summary":[{"type":"summary_text","text":` + terminalQuote(text) + `}]}`
	}
	return `{"id":"` + id + `","type":"function_call","status":"completed","call_id":"` + callID + `","name":"find_book","arguments":` + terminalQuote(it.arguments(text)) + `}`
}

func TestPropertyResponsesTerminalOutputEmitsEachItemOnce(t *testing.T) {
	eng := convert.NewDefault()
	rapid.Check(t, func(rt *rapid.T) {
		codecID := rapid.SampledFrom([]string{"openai_responses", "xai_responses"}).Draw(rt, "codec")
		terminal := rapid.SampledFrom([]string{"response.completed", "response.done"}).Draw(rt, "terminal")
		n := rapid.IntRange(1, 6).Draw(rt, "items")
		items := make([]terminalItem, n)
		for i := range items {
			items[i] = terminalItem{
				kind:        rapid.SampledFrom([]string{"message", "reasoning", "function_call"}).Draw(rt, "kind"),
				text:        fmt.Sprintf("%s, volume %d", rapid.SampledFrom(convPBTPhrases).Draw(rt, "phrase"), i),
				streamed:    rapid.Bool().Draw(rt, "streamed"),
				regenerated: rapid.Bool().Draw(rt, "regenerated"),
				rewritten:   rapid.Bool().Draw(rt, "rewritten"),
			}
		}

		frames := []string{`{"type":"response.created","response":{"id":"resp_shelf","object":"response","status":"in_progress","model":"test-model","output":[]}}`}
		output := make([]string, n)

		var wantText, wantReasoning, wantCalls []string
		for pass := range 2 {
			for i, it := range items {
				if it.streamed != (pass == 0) {
					continue
				}
				if it.streamed {
					frames = append(frames, it.streamFrames(i)...)
				}
				switch it.kind {
				case "message":
					wantText = append(wantText, it.text)
				case "reasoning":
					wantReasoning = append(wantReasoning, it.text)
				default:
					wantCalls = append(wantCalls, "call_"+strconv.Itoa(i)+" "+it.arguments(it.text))
				}
			}
		}
		for i, it := range items {
			output[i] = it.item(i, true)
		}
		frames = append(frames, `{"type":"`+terminal+`","response":{"id":"resp_shelf","object":"response","status":"completed","model":"test-model","output":[`+strings.Join(output, ",")+`],"usage":{"input_tokens":7,"output_tokens":9,"total_tokens":16}}}`)

		codec, err := eng.Codec(codecID)
		if err != nil {
			rt.Fatal(err)
		}
		dec, err := codec.NewStreamDecoder(structure.Call{Model: "test-model", Streaming: true, ClientCodec: "anthropic_messages"})
		if err != nil {
			rt.Fatal(err)
		}
		var gotText, gotReasoning strings.Builder
		var gotCalls []string
		collect := func(parts []*composite.StreamEvent, err error) {
			if err != nil {
				rt.Fatalf("decode: %v\nframes:\n%s", err, strings.Join(frames, "\n"))
			}
			for _, e := range parts {
				switch e.Type {
				case v4.LanguageModelStreamPartTypeTextDelta:
					gotText.WriteString(structure.Deref(e.Delta))
				case v4.LanguageModelStreamPartTypeReasoningDelta:
					gotReasoning.WriteString(structure.Deref(e.Delta))
				case v4.LanguageModelStreamPartTypeToolCall:
					gotCalls = append(gotCalls, structure.Deref(e.ToolCallID)+" "+structure.Deref(e.Input))
				}
			}
		}
		for _, f := range frames {
			collect(dec.Decode(structure.Frame{Data: []byte(f)}))
		}
		collect(dec.Close())

		if got, want := gotText.String(), strings.Join(wantText, ""); got != want {
			rt.Fatalf("%s text = %q, want %q\nframes:\n%s", codecID, got, want, strings.Join(frames, "\n"))
		}
		if got, want := gotReasoning.String(), strings.Join(wantReasoning, ""); got != want {
			rt.Fatalf("%s reasoning = %q, want %q\nframes:\n%s", codecID, got, want, strings.Join(frames, "\n"))
		}
		if got, want := strings.Join(gotCalls, "\n"), strings.Join(wantCalls, "\n"); got != want {
			rt.Fatalf("%s tool calls =\n%s\nwant\n%s\nframes:\n%s", codecID, got, want, strings.Join(frames, "\n"))
		}
	})
}
