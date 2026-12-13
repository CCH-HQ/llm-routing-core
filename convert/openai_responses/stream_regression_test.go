// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses_test

import (
	"encoding/json"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// BE-063(1): response.output_item.done with status="incomplete" (or truncated JSON arguments)
// marks ToolCall.Interrupted=true and does not flip FinishReason to tool-calls.
func TestStreamDecodeIncompleteOutputItemDoneMarksToolCallInterrupted(t *testing.T) {
	for _, codecID := range []string{"openai_responses", "xai_responses"} {
		t.Run(codecID+"_function_call_incomplete", func(t *testing.T) {
			incompleteItem := `{"id":"fc_inc","type":"function_call","status":"incomplete","call_id":"call_inc","name":"lookup","arguments":"{\"city\":\"Ky"}`
			evs := decodeStream(t, codecID,
				createdFrame,
				`{"type":"response.output_item.added","output_index":0,"item":{"id":"fc_inc","type":"function_call","status":"in_progress","call_id":"call_inc","name":"lookup","arguments":""}}`,
				`{"type":"response.function_call_arguments.delta","item_id":"fc_inc","output_index":0,"delta":"{\"city\":\"Ky"}`,
				`{"type":"response.output_item.done","output_index":0,"item":`+incompleteItem+`}`,
				`{"type":"response.incomplete","response":{"id":"resp_lamp","object":"response","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"model":"test-model","output":[`+incompleteItem+`],`+usageJSON+`}}`,
			)
			var gotCall, gotFinish *composite.StreamEvent
			for _, ev := range evs {
				switch ev.Type {
				case v4.LanguageModelStreamPartTypeToolCall:
					gotCall = ev
				case v4.LanguageModelStreamPartTypeFinish:
					gotFinish = ev
				}
			}
			if gotCall == nil || !gotCall.Interrupted {
				t.Fatalf("%s incomplete function_call must be marked Interrupted=true, got %+v", codecID, gotCall)
			}
			if gotFinish == nil || gotFinish.FinishReason == nil || gotFinish.FinishReason.Unified != v4.LanguageModelFinishReasonUnifiedLength {
				t.Fatalf("%s finishReason = %+v, want length", codecID, gotFinish)
			}
		})
	}

	t.Run("openai_responses_custom_tool_call_incomplete_and_finish_reason", func(t *testing.T) {
		incompleteCustom := `{"id":"ctc_inc","type":"custom_tool_call","status":"incomplete","call_id":"call_ctc","name":"write_patch","input":"half patch"}`
		evs := decodeStream(t, "openai_responses",
			createdFrame,
			`{"type":"response.output_item.added","output_index":0,"item":{"id":"ctc_inc","type":"custom_tool_call","status":"in_progress","call_id":"call_ctc","name":"write_patch","input":""}}`,
			`{"type":"response.custom_tool_call_input.delta","item_id":"ctc_inc","output_index":0,"delta":"half patch"}`,
			`{"type":"response.output_item.done","output_index":0,"item":`+incompleteCustom+`}`,
			// Even if incomplete_details.reason is absent, an incomplete tool call must not set f.hasFunction = true.
			`{"type":"response.incomplete","response":{"id":"resp_lamp","object":"response","status":"incomplete","model":"test-model","output":[`+incompleteCustom+`],`+usageJSON+`}}`,
		)
		var gotCall, gotFinish *composite.StreamEvent
		for _, ev := range evs {
			switch ev.Type {
			case v4.LanguageModelStreamPartTypeToolCall:
				gotCall = ev
			case v4.LanguageModelStreamPartTypeFinish:
				gotFinish = ev
			}
		}
		if gotCall == nil || !gotCall.Interrupted {
			t.Fatalf("incomplete custom_tool_call must be marked Interrupted=true, got %+v", gotCall)
		}
		if gotFinish == nil || gotFinish.FinishReason == nil || gotFinish.FinishReason.Unified == v4.LanguageModelFinishReasonUnifiedToolCalls {
			t.Fatalf("incomplete custom_tool_call must not set FinishReason=tool-calls, got %+v", gotFinish.FinishReason)
		}
	})
}

// BE-063(2): OpenAI Responses streams cut mid-stream close open reasoning, text, and ongoing tool calls,
// while stream errors close open items before Error and never flush suppressed parallel deltas after Error.
func TestStreamDecodeCloseClosesOpenItemsAndSuppressesParallelAfterError(t *testing.T) {
	t.Run("cut_mid_stream_closes_reasoning_text_and_ongoing_calls", func(t *testing.T) {
		evs := decodeStream(t, "openai_responses",
			createdFrame,
			`{"type":"response.output_item.added","output_index":0,"item":{"id":"rs_open","type":"reasoning","summary":[]}}`,
			`{"type":"response.reasoning_summary_text.delta","item_id":"rs_open","output_index":0,"summary_index":0,"delta":"thinking"}`,
			`{"type":"response.output_item.added","output_index":1,"item":{"id":"msg_open","type":"message","status":"in_progress","role":"assistant","content":[]}}`,
			`{"type":"response.output_text.delta","item_id":"msg_open","output_index":1,"content_index":0,"delta":"partial"}`,
			`{"type":"response.output_item.added","output_index":2,"item":{"id":"fc_open","type":"function_call","status":"in_progress","call_id":"call_open","name":"lookup","arguments":""}}`,
			`{"type":"response.function_call_arguments.delta","item_id":"fc_open","output_index":2,"delta":"{\"a\":"}`,
			`{"type":"response.output_item.added","output_index":3,"item":{"id":"ctc_open","type":"custom_tool_call","status":"in_progress","call_id":"call_custom","name":"freeform","input":""}}`,
			`{"type":"response.custom_tool_call_input.delta","item_id":"ctc_open","output_index":3,"delta":"draft"}`,
		)
		var sawReasoningEnd, sawTextEnd bool
		toolEnds := map[string]bool{}
		interruptedCalls := map[string]bool{}
		var fin *composite.StreamEvent
		for _, ev := range evs {
			switch ev.Type {
			case v4.LanguageModelStreamPartTypeReasoningEnd:
				sawReasoningEnd = true
			case v4.LanguageModelStreamPartTypeTextEnd:
				sawTextEnd = true
			case v4.LanguageModelStreamPartTypeToolInputEnd:
				toolEnds[structure.Deref(ev.ID)] = true
			case v4.LanguageModelStreamPartTypeToolCall:
				if ev.Interrupted {
					interruptedCalls[structure.Deref(ev.ToolCallID)] = true
				}
			case v4.LanguageModelStreamPartTypeFinish:
				fin = ev
			}
		}
		if !sawReasoningEnd || !sawTextEnd {
			t.Fatalf("expected ReasoningEnd (%v) and TextEnd (%v)", sawReasoningEnd, sawTextEnd)
		}
		if !toolEnds["call_open"] || !interruptedCalls["call_open"] {
			t.Fatalf("expected ToolInputEnd and Interrupted ToolCall for call_open: ends=%v calls=%v", toolEnds, interruptedCalls)
		}
		if !toolEnds["call_custom"] || !interruptedCalls["call_custom"] {
			t.Fatalf("expected ToolInputEnd and Interrupted ToolCall for call_custom: ends=%v calls=%v", toolEnds, interruptedCalls)
		}
		if fin == nil || !fin.Interrupted {
			t.Fatalf("expected Finish.Interrupted=true on cut stream, got %+v", fin)
		}
	})

	t.Run("stream_error_closes_before_error_and_drops_suppressed_parallel_deltas", func(t *testing.T) {
		evs := decodeStream(t, "openai_responses",
			createdFrame,
			`{"type":"response.output_item.added","output_index":0,"item":{"id":"fc_par","type":"function_call","status":"in_progress","call_id":"call_par","name":"parallel","arguments":""}}`,
			`{"type":"response.function_call_arguments.delta","item_id":"fc_par","output_index":0,"delta":"{\"tool_uses\":["}`,
			`{"type":"response.output_item.added","output_index":1,"item":{"id":"fc_norm","type":"function_call","status":"in_progress","call_id":"call_norm","name":"weather","arguments":""}}`,
			`{"type":"response.function_call_arguments.delta","item_id":"fc_norm","output_index":1,"delta":"{\"q\":"}`,
			`{"type":"response.failed","response":{"id":"resp_lamp","status":"failed","error":{"code":"server_error","message":"upstream crashed"}}}`,
		)
		errIdx, normCallIdx := -1, -1
		for i, ev := range evs {
			if structure.Deref(ev.ID) == "call_par" || structure.Deref(ev.ToolCallID) == "call_par" {
				t.Fatalf("suppressed parallel wrapper leaked on stream error at index %d: %+v", i, ev)
			}
			switch ev.Type {
			case v4.LanguageModelStreamPartTypeToolCall:
				if structure.Deref(ev.ToolCallID) == "call_norm" {
					normCallIdx = i
					if !ev.Interrupted {
						t.Fatalf("open call_norm must be Interrupted=true: %+v", ev)
					}
				}
			case v4.LanguageModelStreamPartTypeError:
				errIdx = i
			default:
				if errIdx >= 0 && ev.Type != v4.LanguageModelStreamPartTypeFinish {
					t.Fatalf("unexpected non-Finish event %s emitted after Error at index %d", ev.Type, i)
				}
			}
		}
		if errIdx < 0 || normCallIdx < 0 || normCallIdx > errIdx {
			t.Fatalf("open tool call must close before Error (normCallIdx=%d errIdx=%d)", normCallIdx, errIdx)
		}
	})
}

// BE-064(1): eventEncoder closes open audio items before opening reasoning, opaque reasoning,
// image_generation_call, client tool calls, and gateway web_search_call items.
func TestStreamEncoderClosesAudioBeforeOpeningSubsequentItems(t *testing.T) {
	audioEvt := func(id, data, transcript string) *composite.StreamEvent {
		return &composite.StreamEvent{
			LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFile},
			Ext:                     &composite.StreamExt{AudioOutput: &ext.AudioOutput{ID: structure.Ptr(id), Data: data, Transcript: structure.Ptr(transcript)}},
		}
	}
	finishEvt := &composite.StreamEvent{
		LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:         v4.LanguageModelStreamPartTypeFinish,
			FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop},
		},
	}

	cases := []struct {
		name   string
		middle []*composite.StreamEvent
	}{
		{
			name: "reasoning_delta",
			middle: []*composite.StreamEvent{
				{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningDelta, ID: structure.Ptr("rs_1"), Delta: structure.Ptr("think")}},
				{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningEnd, ID: structure.Ptr("rs_1")}},
			},
		},
		{
			name: "opaque_reasoning_end",
			middle: []*composite.StreamEvent{
				{LanguageModelStreamPart: v4.LanguageModelStreamPart{
					Type:             v4.LanguageModelStreamPartTypeReasoningEnd,
					ID:               structure.Ptr("rs_opaque"),
					ProviderMetadata: map[string]json.RawMessage{"openai": json.RawMessage(`{"itemId":"rs_opaque","reasoningEncryptedContent":"enc_blob"}`)},
				}},
			},
		},
		{
			name: "image_generation",
			middle: []*composite.StreamEvent{
				{LanguageModelStreamPart: v4.LanguageModelStreamPart{
					Type:      v4.LanguageModelStreamPartTypeFile,
					MediaType: structure.Ptr("image/png"),
					Data:      &v4.LanguageModelStreamPartData{Type: v4.LanguageModelStreamPartDataTypeData, Data: "iVBORw0KGgo="},
				}},
			},
		},
		{
			name: "client_tool_call",
			middle: []*composite.StreamEvent{
				{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("call_1"), ToolName: structure.Ptr("fn")}},
				{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr("call_1"), ToolName: structure.Ptr("fn"), Input: structure.Ptr(`{"x":1}`)}},
			},
		},
		{
			name: "gateway_web_search",
			middle: []*composite.StreamEvent{
				{
					LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("ws_1"), ToolName: structure.Ptr("web_search"), ProviderExecuted: structure.Ptr(true)},
					Ext:                     &composite.StreamExt{ServerToolCall: &ext.ServerToolCall{ID: "ws_1", Kind: ext.ServerToolCallKindWebSearch, ExecutedBy: ext.ServerToolCallExecutedByGateway}},
				},
				{
					LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr("ws_1"), ToolName: structure.Ptr("web_search"), Input: structure.Ptr(`{}`), ProviderExecuted: structure.Ptr(true)},
					Ext:                     &composite.StreamExt{ServerToolCall: &ext.ServerToolCall{ID: "ws_1", Kind: ext.ServerToolCallKindWebSearch, ExecutedBy: ext.ServerToolCallExecutedByGateway}},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := []*composite.StreamEvent{audioEvt("msg_audio_1", "QUJD", "hello ")}
			in = append(in, tc.middle...)
			in = append(in, audioEvt("msg_audio_2", "REVG", "world"), finishEvt)

			fs := encodeStream(t, "openai_responses", in)
			firstAudioDoneSeq, middleAddSeq, secondAudioAddSeq := int64(-1), int64(-1), int64(-1)
			for _, f := range fs {
				v := gjson.ParseBytes(f.Data)
				seq := v.Get("sequence_number").Int()
				switch v.Get("type").String() {
				case "response.output_item.done":
					if v.Get("item.id").String() == "msg_audio_1" {
						firstAudioDoneSeq = seq
					}
				case "response.output_item.added":
					id := v.Get("item.id").String()
					if id == "msg_audio_2" {
						secondAudioAddSeq = seq
						if v.Get("output_index").Int() <= 0 {
							t.Fatalf("second audio reused output_index 0: %s", v.Raw)
						}
					} else if id != "msg_audio_1" && middleAddSeq < 0 {
						middleAddSeq = seq
					}
				}
			}
			if firstAudioDoneSeq < 0 || middleAddSeq < 0 || secondAudioAddSeq < 0 {
				t.Fatalf("missing expected sequence numbers: firstDone=%d middleAdd=%d secondAdd=%d", firstAudioDoneSeq, middleAddSeq, secondAudioAddSeq)
			}
			if firstAudioDoneSeq > middleAddSeq {
				t.Fatalf("first audio item closed at seq %d AFTER middle item opened at seq %d", firstAudioDoneSeq, middleAddSeq)
			}
			if secondAudioAddSeq <= middleAddSeq {
				t.Fatalf("second audio item opened at seq %d before middle item seq %d", secondAudioAddSeq, middleAddSeq)
			}
		})
	}
}

// BE-064(2): Finish with Length or ContentFilter marks still-open message, reasoning, and audio items
// as status="incomplete" inside response.incomplete while preserving status="completed" on already-closed items.
func TestStreamEncoderMarksOpenItemsIncompleteOnLengthAndContentFilter(t *testing.T) {
	for _, reason := range []v4.LanguageModelFinishReasonUnified{
		v4.LanguageModelFinishReasonUnifiedLength,
		v4.LanguageModelFinishReasonUnifiedContentFilter,
	} {
		t.Run(string(reason)+"_closed_reasoning_then_open_message", func(t *testing.T) {
			fs := encodeStream(t, "openai_responses", []*composite.StreamEvent{
				{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningDelta, ID: structure.Ptr("rs_done"), Delta: structure.Ptr("complete thought")}},
				{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningEnd, ID: structure.Ptr("rs_done")}},
				{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: structure.Ptr("msg_trunc"), Delta: structure.Ptr("cut off mid-")}},
				{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &v4.LanguageModelFinishReason{Unified: reason}}},
			})
			itemDones := framesOfType(fs, "response.output_item.done")
			if len(itemDones) != 2 {
				t.Fatalf("output_item.done count = %d, want 2", len(itemDones))
			}
			if got := itemDones[0].Get("item.status").String(); got == "incomplete" {
				t.Fatalf("already-closed reasoning item wrongly marked incomplete: %s", itemDones[0].Raw)
			}
			if got := itemDones[1].Get("item.status").String(); got != "incomplete" {
				t.Fatalf("open truncated message status = %q, want incomplete (%s)", got, itemDones[1].Raw)
			}
			inc := framesOfType(fs, "response.incomplete")
			if len(inc) != 1 || inc[0].Get("response.output.1.status").String() != "incomplete" {
				t.Fatalf("response.incomplete frame = %v", inc)
			}
		})

		t.Run(string(reason)+"_open_reasoning_and_open_audio", func(t *testing.T) {
			fs := encodeStream(t, "openai_responses", []*composite.StreamEvent{
				{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningDelta, ID: structure.Ptr("rs_trunc"), Delta: structure.Ptr("still thinking")}},
				{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &v4.LanguageModelFinishReason{Unified: reason}}},
			})
			itemDones := framesOfType(fs, "response.output_item.done")
			if len(itemDones) != 1 || itemDones[0].Get("item.status").String() != "incomplete" {
				t.Fatalf("open truncated reasoning item = %v, want status=incomplete", itemDones)
			}

			audioFrames := encodeStream(t, "openai_responses", []*composite.StreamEvent{
				{
					LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFile},
					Ext:                     &composite.StreamExt{AudioOutput: &ext.AudioOutput{ID: structure.Ptr("msg_aud"), Data: "QUJD", Transcript: structure.Ptr("half")}},
				},
				{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &v4.LanguageModelFinishReason{Unified: reason}}},
			})
			audioDones := framesOfType(audioFrames, "response.output_item.done")
			if len(audioDones) != 1 || audioDones[0].Get("item.status").String() != "incomplete" {
				t.Fatalf("open truncated audio item = %v, want status=incomplete", audioDones)
			}
		})
	}
}

func TestStreamEncoderIgnoresUpstreamServerToolCallWithoutProviderExecutedBool(t *testing.T) {
	c, err := convert.NewDefault().Codec("openai_responses")
	if err != nil {
		t.Fatal(err)
	}
	enc, err := c.NewStreamEncoder(structure.Call{Model: "gpt-5", Streaming: true, ClientCodec: "openai_responses"})
	if err != nil {
		t.Fatal(err)
	}
	fs, err := enc.Encode(&composite.StreamEvent{
		LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:       v4.LanguageModelStreamPartTypeToolCall,
			ToolCallID: structure.Ptr("srv_up"),
			ToolName:   structure.Ptr("web_search"),
			Input:      structure.Ptr(`{"q":"tea"}`),
		},
		Ext: &composite.StreamExt{
			ServerToolCall: &ext.ServerToolCall{
				ID:         "srv_up",
				Kind:       ext.ServerToolCallKindWebSearch,
				ExecutedBy: ext.ServerToolCallExecutedByUpstream,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 0 {
		t.Fatalf("upstream ServerToolCall leaked as client function_call: %+v", fs)
	}
}

// Regression: OpenAI Responses programmatic tool calling emits function_call items with status="in_progress"
// and complete JSON arguments in output_item.done and response.completed. Those calls must remain valid
// client calls (Interrupted=false, FinishReason=tool-calls), while items still status="in_progress" inside
// response.incomplete remain interrupted and do not flip FinishReason to tool-calls.
func TestStreamDecodeProgrammaticToolCallInProgressStatusAndIncompleteResponse(t *testing.T) {
	t.Run("programmatic_function_call_in_progress_completed_response", func(t *testing.T) {
		item := `{"id":"fc_prog","type":"function_call","status":"in_progress","call_id":"call_prog","caller":{"type":"program","caller_id":"call_cm"},"name":"getInventory","arguments":"{\"sku\":\"sku_123\"}"}`
		evs := decodeStream(t, "openai_responses",
			createdFrame,
			`{"type":"response.output_item.added","output_index":0,"item":{"id":"fc_prog","type":"function_call","status":"in_progress","call_id":"call_prog","caller":{"type":"program","caller_id":"call_cm"},"name":"getInventory","arguments":""}}`,
			`{"type":"response.function_call_arguments.delta","item_id":"fc_prog","output_index":0,"delta":"{\"sku\":\"sku_123\"}"}`,
			`{"type":"response.function_call_arguments.done","item_id":"fc_prog","output_index":0,"arguments":"{\"sku\":\"sku_123\"}"}`,
			`{"type":"response.output_item.done","output_index":0,"item":`+item+`}`,
			`{"type":"response.completed","response":{"id":"resp_prog","object":"response","status":"completed","model":"test-model","output":[`+item+`],`+usageJSON+`}}`,
		)
		var gotCall, gotFinish *composite.StreamEvent
		for _, ev := range evs {
			switch ev.Type {
			case v4.LanguageModelStreamPartTypeToolCall:
				gotCall = ev
			case v4.LanguageModelStreamPartTypeFinish:
				gotFinish = ev
			}
		}
		if gotCall == nil || gotCall.Interrupted {
			t.Fatalf("programmatic function_call must not be marked Interrupted: %+v", gotCall)
		}
		if gotFinish == nil || gotFinish.FinishReason == nil || gotFinish.FinishReason.Unified != v4.LanguageModelFinishReasonUnifiedToolCalls {
			t.Fatalf("finishReason = %+v, want tool-calls", gotFinish)
		}
	})

	t.Run("in_progress_item_inside_response_incomplete_remains_interrupted", func(t *testing.T) {
		item := `{"id":"ctc_prog_inc","type":"custom_tool_call","status":"in_progress","call_id":"call_ctc_inc","name":"exec","input":"partial"}`
		evs := decodeStream(t, "openai_responses",
			createdFrame,
			`{"type":"response.incomplete","response":{"id":"resp_inc","object":"response","status":"incomplete","model":"test-model","output":[`+item+`],`+usageJSON+`}}`,
		)
		var gotCall, gotFinish *composite.StreamEvent
		for _, ev := range evs {
			switch ev.Type {
			case v4.LanguageModelStreamPartTypeToolCall:
				gotCall = ev
			case v4.LanguageModelStreamPartTypeFinish:
				gotFinish = ev
			}
		}
		if gotCall == nil || !gotCall.Interrupted {
			t.Fatalf("in_progress custom_tool_call in response.incomplete must be Interrupted=true: %+v", gotCall)
		}
		if gotFinish == nil || gotFinish.FinishReason == nil || gotFinish.FinishReason.Unified == v4.LanguageModelFinishReasonUnifiedToolCalls {
			t.Fatalf("in_progress item in response.incomplete must not set FinishReason=tool-calls: %+v", gotFinish)
		}
	})

	t.Run("in_progress_output_item_done_then_response_incomplete_does_not_latch_tool_calls", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			addedItem string
			doneItem  string
		}{
			{
				name:      "function_call",
				addedItem: `{"id":"fc_inp","type":"function_call","status":"in_progress","call_id":"call_inp","name":"lookup","arguments":""}`,
				doneItem:  `{"id":"fc_inp","type":"function_call","status":"in_progress","call_id":"call_inp","name":"lookup","arguments":"{}"}`,
			},
			{
				name:      "custom_tool_call",
				addedItem: `{"id":"ctc_inp","type":"custom_tool_call","status":"in_progress","call_id":"call_ctc_inp","name":"exec","input":""}`,
				doneItem:  `{"id":"ctc_inp","type":"custom_tool_call","status":"in_progress","call_id":"call_ctc_inp","name":"exec","input":"partial"}`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				evs := decodeStream(t, "openai_responses",
					createdFrame,
					`{"type":"response.output_item.added","output_index":0,"item":`+tc.addedItem+`}`,
					`{"type":"response.output_item.done","output_index":0,"item":`+tc.doneItem+`}`,
					`{"type":"response.incomplete","response":{"id":"resp_inc_latch","object":"response","status":"incomplete","model":"test-model","output":[`+tc.doneItem+`],`+usageJSON+`}}`,
				)
				var gotFinish *composite.StreamEvent
				for _, ev := range evs {
					if ev.Type == v4.LanguageModelStreamPartTypeFinish {
						gotFinish = ev
					}
				}
				if gotFinish == nil || gotFinish.FinishReason == nil || gotFinish.FinishReason.Unified == v4.LanguageModelFinishReasonUnifiedToolCalls {
					t.Fatalf("%s: output_item.done(status=in_progress) followed by response.incomplete must not latch FinishReason=tool-calls: %+v", tc.name, gotFinish)
				}
			})
		}
	})
}

// Regression: namespaced function_call / custom_tool_call carry start-event namespace in StreamEvent.ToolNamespace
// (not ProviderMetadata on tool-input-start, matching @ai-sdk/openai) while preserving namespace on tool-input-end,
// tool-call, and re-encoded response.output_item.added/done/completed frames.
func TestStreamDecodeNamespaceNotAttachedToToolInputStartProviderMetadata(t *testing.T) {
	streamFrames := []string{
		createdFrame,
		`{"type":"response.output_item.added","output_index":0,"item":{"id":"fc_ns","type":"function_call","status":"in_progress","call_id":"call_ns","name":"get_weather","namespace":"weather_ns","arguments":""}}`,
		`{"type":"response.function_call_arguments.delta","item_id":"fc_ns","output_index":0,"delta":"{\"city\":\"SF\"}"}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"id":"fc_ns","type":"function_call","status":"completed","call_id":"call_ns","name":"get_weather","namespace":"weather_ns","arguments":"{\"city\":\"SF\"}"}}`,
		`{"type":"response.completed","response":{"id":"resp_ns","object":"response","status":"completed","model":"test-model","output":[{"id":"fc_ns","type":"function_call","status":"completed","call_id":"call_ns","name":"get_weather","namespace":"weather_ns","arguments":"{\"city\":\"SF\"}"}],` + usageJSON + `}}`,
	}
	evs := decodeStream(t, "openai_responses", streamFrames...)
	var gotStart, gotEnd, gotCall *composite.StreamEvent
	for _, ev := range evs {
		switch ev.Type {
		case v4.LanguageModelStreamPartTypeToolInputStart:
			gotStart = ev
		case v4.LanguageModelStreamPartTypeToolInputEnd:
			gotEnd = ev
		case v4.LanguageModelStreamPartTypeToolCall:
			gotCall = ev
		}
	}
	if gotStart == nil || gotStart.ProviderMetadata != nil || gotStart.ToolNamespace != "weather_ns" {
		t.Fatalf("tool-input-start = %+v, want nil ProviderMetadata and ToolNamespace=weather_ns", gotStart)
	}
	if gotEnd == nil || gjson.GetBytes(gotEnd.ProviderMetadata["openai"], "namespace").String() != "weather_ns" {
		t.Fatalf("tool-input-end metadata = %+v, want namespace=weather_ns", gotEnd)
	}
	if gotCall == nil || gjson.GetBytes(gotCall.ProviderMetadata["openai"], "namespace").String() != "weather_ns" {
		t.Fatalf("tool-call metadata = %+v, want namespace=weather_ns", gotCall)
	}
	fs := encodeStream(t, "openai_responses", evs)
	if got := framesOfType(fs, "response.output_item.added")[0].Get("item.namespace").String(); got != "weather_ns" {
		t.Fatalf("re-encoded added namespace = %q, want weather_ns", got)
	}
	if got := framesOfType(fs, "response.output_item.done")[0].Get("item.namespace").String(); got != "weather_ns" {
		t.Fatalf("re-encoded done namespace = %q, want weather_ns", got)
	}
}
