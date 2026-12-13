// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package xairesponses_test

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/tidwall/gjson"
)

func TestIncompleteResponseFinishReasonMatchesStream(t *testing.T) {
	const message = `{"id":"msg_shelf_1","type":"message","role":"assistant","status":"incomplete","content":[{"type":"output_text","text":"Shelf three, shelf","annotations":[]}]}`
	cases := []struct {
		name, status, details string
		want                  v4.LanguageModelFinishReasonUnified
	}{
		{"cut off at the output limit", "incomplete", `{"reason":"max_output_tokens"}`, v4.LanguageModelFinishReasonUnifiedLength},
		{"cut off at the prompt limit", "incomplete", `{"reason":"max_prompt_tokens"}`, v4.LanguageModelFinishReasonUnifiedOther},
		{"incomplete without details", "incomplete", `null`, v4.LanguageModelFinishReasonUnifiedOther},
		{"completed", "completed", `null`, v4.LanguageModelFinishReasonUnifiedStop},
	}
	codec, err := convert.NewDefault().Codec("xai_responses")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response := `{"id":"resp_shelf_1","object":"response","created_at":1700000000,"model":"grok-4","status":"` + tc.status + `","incomplete_details":` + tc.details +
				`,"output":[` + message + `],"usage":{"input_tokens":20,"output_tokens":15,"total_tokens":35}}`
			call := structure.Call{Model: "grok-4", Endpoint: "xai.conversation.responses.create", ClientCodec: "anthropic_messages"}

			resp, _, err := codec.DecodeResponse(call, &structure.Wire{Body: []byte(response)})
			if err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if got := resp.Language.FinishReason.Unified; got != tc.want {
				t.Errorf("non-streaming finish reason = %q, want %q", got, tc.want)
			}

			terminal := "response.completed"
			if tc.status == "incomplete" {
				terminal = "response.incomplete"
			}
			call.Streaming = true
			dec, err := codec.NewStreamDecoder(call)
			if err != nil {
				t.Fatal(err)
			}
			var streamed v4.LanguageModelFinishReasonUnified
			collect := func(events []*composite.StreamEvent, err error) {
				if err != nil {
					t.Fatalf("decode stream: %v", err)
				}
				for _, e := range events {
					if e.Type == v4.LanguageModelStreamPartTypeFinish && e.FinishReason != nil {
						streamed = e.FinishReason.Unified
					}
				}
			}
			for _, frame := range []string{
				`{"type":"response.output_item.added","output_index":0,"item":{"id":"msg_shelf_1","type":"message","role":"assistant","status":"in_progress","content":[]}}`,
				`{"type":"response.output_text.delta","item_id":"msg_shelf_1","output_index":0,"content_index":0,"delta":"Shelf three, shelf"}`,
				`{"type":"response.output_item.done","output_index":0,"item":` + message + `}`,
				`{"type":"` + terminal + `","response":` + response + `}`,
			} {
				collect(dec.Decode(structure.Frame{Data: []byte(frame)}))
			}
			collect(dec.Close())
			if streamed != tc.want {
				t.Errorf("streaming finish reason = %q, want %q", streamed, tc.want)
			}
		})
	}
}

func TestXAIResponsesUsageClampsNegativeTextTokensAndCarriesRequiredClientFields(t *testing.T) {
	codec, err := convert.NewDefault().Codec("xai_responses")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{Model: "grok-4", Endpoint: "xai.conversation.responses.create", ClientCodec: "xai_responses"}
	body := `{"id":"resp_1","object":"response","created_at":1700000000,"model":"grok-4","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[],"usage":{"input_tokens":12,"input_tokens_details":{"cached_tokens":4},"output_tokens":5,"output_tokens_details":{"reasoning_tokens":9},"total_tokens":17}}`
	resp, _, err := codec.DecodeResponse(call, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Language.Usage.OutputTokens.Text == nil || *resp.Language.Usage.OutputTokens.Text != 0 {
		t.Fatalf("outputTokens.text = %v, want 0 when reasoning_tokens > output_tokens", resp.Language.Usage.OutputTokens.Text)
	}
	wire, _, err := codec.EncodeResponse(call, resp)
	if err != nil {
		t.Fatalf("encode response: %v", err)
	}
	for _, field := range []string{"usage.num_sources_used", "usage.num_server_side_tools_used", "usage.input_tokens_details.cached_tokens"} {
		if !gjson.GetBytes(wire.Body, field).Exists() {
			t.Errorf("encoded xai response missing %s: %s", field, wire.Body)
		}
	}
	if gjson.GetBytes(wire.Body, "usage.input_tokens_details.cache_write_tokens").Exists() {
		t.Errorf("encoded xai response must not contain unsupported cache_write_tokens: %s", wire.Body)
	}
}

func TestXAIResponsesStreamReasoningSummaryStartAndTruncatedClose(t *testing.T) {
	codec, err := convert.NewDefault().Codec("xai_responses")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{
		Model:       "grok-4",
		Endpoint:    "xai.conversation.responses.create",
		ClientCodec: "anthropic_messages",
		Streaming:   true,
	}
	dec, err := codec.NewStreamDecoder(call)
	if err != nil {
		t.Fatal(err)
	}

	var events []*composite.StreamEvent
	push := func(frame string) {
		evs, err := dec.Decode(structure.Frame{Data: []byte(frame)})
		if err != nil {
			t.Fatalf("Decode(%s): %v", frame, err)
		}
		events = append(events, evs...)
	}

	// 1. response.reasoning_summary_text.delta without prior reasoning_summary_part.added must emit ReasoningStart first.
	push(`{"type":"response.reasoning_summary_text.delta","item_id":"rs_1","output_index":0,"delta":"Thinking..."}`)
	// 2. Open text block and two open parallel function calls (indices 2 and 1) before truncation.
	push(`{"type":"response.output_text.delta","item_id":"msg_1","output_index":1,"delta":"Partial text"}`)
	push(`{"type":"response.output_item.added","output_index":3,"item":{"id":"fc_2","type":"function_call","call_id":"call_second","name":"tool_b"}}`)
	push(`{"type":"response.function_call_arguments.delta","output_index":3,"delta":"{\"b\":"}`)
	push(`{"type":"response.output_item.added","output_index":2,"item":{"id":"fc_1","type":"function_call","call_id":"call_first","name":"tool_a"}}`)
	push(`{"type":"response.function_call_arguments.delta","output_index":2,"delta":"{\"a\":1"}`)

	closed, err := dec.Close()
	if err != nil {
		t.Fatalf("Close: %v", err)
	}
	events = append(events, closed...)

	var gotTypes []v4.LanguageModelStreamPartType
	var gotToolCalls []*composite.StreamEvent
	var finish *composite.StreamEvent
	for _, ev := range events {
		gotTypes = append(gotTypes, ev.Type)
		if ev.Type == v4.LanguageModelStreamPartTypeToolCall {
			gotToolCalls = append(gotToolCalls, ev)
		}
		if ev.Type == v4.LanguageModelStreamPartTypeFinish {
			finish = ev
		}
	}

	wantPrefix := []v4.LanguageModelStreamPartType{
		v4.LanguageModelStreamPartTypeReasoningStart,
		v4.LanguageModelStreamPartTypeReasoningDelta,
		v4.LanguageModelStreamPartTypeTextStart,
		v4.LanguageModelStreamPartTypeTextDelta,
		v4.LanguageModelStreamPartTypeToolInputStart,
		v4.LanguageModelStreamPartTypeToolInputDelta,
		v4.LanguageModelStreamPartTypeToolInputStart,
		v4.LanguageModelStreamPartTypeToolInputDelta,
		v4.LanguageModelStreamPartTypeReasoningEnd,
		v4.LanguageModelStreamPartTypeTextEnd,
		v4.LanguageModelStreamPartTypeToolInputEnd,
		v4.LanguageModelStreamPartTypeToolCall,
		v4.LanguageModelStreamPartTypeToolInputEnd,
		v4.LanguageModelStreamPartTypeToolCall,
		v4.LanguageModelStreamPartTypeFinish,
	}
	if len(gotTypes) != len(wantPrefix) {
		t.Fatalf("event types = %v, want %v", gotTypes, wantPrefix)
	}
	for i := range wantPrefix {
		if gotTypes[i] != wantPrefix[i] {
			t.Fatalf("event[%d] = %q, want %q (all=%v)", i, gotTypes[i], wantPrefix[i], gotTypes)
		}
	}
	if len(gotToolCalls) != 2 {
		t.Fatalf("got %d tool calls, want 2", len(gotToolCalls))
	}
	if structure.Deref(gotToolCalls[0].ToolCallID) != "call_first" || !gotToolCalls[0].Interrupted {
		t.Fatalf("toolCall[0] = %+v, want call_first with Interrupted=true", gotToolCalls[0])
	}
	if structure.Deref(gotToolCalls[1].ToolCallID) != "call_second" || !gotToolCalls[1].Interrupted {
		t.Fatalf("toolCall[1] = %+v, want call_second with Interrupted=true", gotToolCalls[1])
	}
	if finish == nil || !finish.Interrupted {
		t.Fatalf("finish = %+v, want Interrupted=true", finish)
	}
}

func TestXAIResponsesIncompleteInProgressFunctionCallMarkedInterruptedAndNotToolCalls(t *testing.T) {
	codec, err := convert.NewDefault().Codec("xai_responses")
	if err != nil {
		t.Fatal(err)
	}
	inProgressCall := `{"id":"fc_xai_inp","type":"function_call","status":"in_progress","call_id":"call_xai_inp","name":"lookup","arguments":"{}"}`
	respBody := `{"id":"resp_xai_inc","object":"response","created_at":1700000000,"model":"grok-4","status":"incomplete","incomplete_details":null,"output":[` + inProgressCall + `],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}`

	cases := []struct {
		name            string
		frames          []string
		wantInterrupted bool
	}{
		{
			name: "response_incomplete_with_in_progress_function_call",
			frames: []string{
				`{"type":"response.incomplete","response":` + respBody + `}`,
			},
			wantInterrupted: true,
		},
		{
			name: "response_done_incomplete_with_in_progress_function_call",
			frames: []string{
				`{"type":"response.done","response":` + respBody + `}`,
			},
			wantInterrupted: true,
		},
		{
			name: "output_item_done_in_progress_then_response_done_incomplete_does_not_latch_tool_calls",
			frames: []string{
				`{"type":"response.output_item.added","output_index":0,"item":{"id":"fc_xai_inp","type":"function_call","status":"in_progress","call_id":"call_xai_inp","name":"lookup","arguments":""}}`,
				`{"type":"response.output_item.done","output_index":0,"item":` + inProgressCall + `}`,
				`{"type":"response.done","response":` + respBody + `}`,
			},
			wantInterrupted: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec, err := codec.NewStreamDecoder(structure.Call{
				Model:       "grok-4",
				Endpoint:    "xai.conversation.responses.create",
				ClientCodec: "xai_responses",
				Streaming:   true,
			})
			if err != nil {
				t.Fatal(err)
			}
			var events []*composite.StreamEvent
			for _, frame := range tc.frames {
				evs, err := dec.Decode(structure.Frame{Data: []byte(frame)})
				if err != nil {
					t.Fatalf("Decode(%s): %v", frame, err)
				}
				events = append(events, evs...)
			}
			closed, err := dec.Close()
			if err != nil {
				t.Fatalf("Close: %v", err)
			}
			events = append(events, closed...)

			var gotCall, gotFinish *composite.StreamEvent
			for _, ev := range events {
				switch ev.Type {
				case v4.LanguageModelStreamPartTypeToolCall:
					gotCall = ev
				case v4.LanguageModelStreamPartTypeFinish:
					gotFinish = ev
				}
			}
			if gotCall == nil || gotCall.Interrupted != tc.wantInterrupted {
				t.Fatalf("toolCall = %+v, want Interrupted=%v", gotCall, tc.wantInterrupted)
			}
			if gotFinish == nil || gotFinish.FinishReason == nil ||
				gotFinish.FinishReason.Unified != v4.LanguageModelFinishReasonUnifiedOther ||
				structure.Deref(gotFinish.FinishReason.Raw) != "incomplete" {
				t.Fatalf("finishReason = %+v, want unified=other raw=incomplete", gotFinish)
			}
		})
	}
}
