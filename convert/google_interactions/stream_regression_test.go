// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googleinteractions_test

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func decodeInteractionFrames(t *testing.T, frames ...string) []*composite.StreamEvent {
	t.Helper()
	dec, err := codec(t, codecID).NewStreamDecoder(structure.Call{Model: model, Streaming: true, ClientCodec: "anthropic_messages"})
	if err != nil {
		t.Fatal(err)
	}
	var out []*composite.StreamEvent
	for _, f := range frames {
		evs, err := dec.Decode(structure.Frame{Data: []byte(f)})
		if err != nil {
			t.Fatalf("Decode %s: %v", f, err)
		}
		out = append(out, evs...)
	}
	tail, err := dec.Close()
	if err != nil {
		t.Fatal(err)
	}
	return append(out, tail...)
}

// BE-046(1): a mid-stream `error` event closes open steps BEFORE the Error part with ToolCall{Interrupted: true},
// and Close() records FinishReason=error (Interrupted: false) without emitting any late ToolCall/TextEnd after Error.
func TestStreamErrorEventClosesStepsBeforeErrorAndMarksIncompleteToolCallInterrupted(t *testing.T) {
	evs := decodeInteractionFrames(t,
		`{"event_type":"interaction.created","interaction":{"id":"int_err"}}`,
		`{"event_type":"step.start","index":0,"step":{"type":"function_call","id":"call_1","name":"fn"}}`,
		`{"event_type":"step.delta","index":0,"delta":{"type":"arguments_delta","arguments":"{\"a\":"}}`,
		`{"event_type":"error","error":{"code":"internal","message":"boom"}}`,
	)
	errIdx, callIdx := -1, -1
	var fin *composite.StreamEvent
	for i, ev := range evs {
		switch ev.Type {
		case v4.LanguageModelStreamPartTypeError:
			errIdx = i
		case v4.LanguageModelStreamPartTypeFinish:
			fin = ev
		case v4.LanguageModelStreamPartTypeToolCall:
			callIdx = i
			if !ev.Interrupted {
				t.Fatalf("half-streamed tool call completed as non-interrupted: %+v", ev)
			}
		}
	}
	if errIdx < 0 || callIdx < 0 || callIdx > errIdx {
		t.Fatalf("incomplete ToolCall must be closed before Error (callIdx=%d errIdx=%d evs=%v)", callIdx, errIdx, evs)
	}
	if fin == nil || fin.Interrupted || fin.FinishReason == nil || fin.FinishReason.Unified != v4.LanguageModelFinishReasonUnifiedError {
		t.Fatalf("Finish = %+v, want Unified=error Interrupted=false", fin)
	}
}

// BE-046(2): a whole function_call step.start carries its arguments; step.delta must not mutate toolCallID after
// ToolInputStart.
func TestStepStartFunctionCallKeepsInitialArgumentsAndStableToolCallID(t *testing.T) {
	evs := decodeInteractionFrames(t,
		`{"event_type":"interaction.created","interaction":{"id":"int_args"}}`,
		`{"event_type":"step.start","index":0,"step":{"type":"function_call","id":"call_whole","name":"get_weather","arguments":{"q":"hi"}}}`,
		`{"event_type":"step.stop","index":0}`,
		`{"event_type":"step.start","index":1,"step":{"type":"function_call","name":"noid"}}`,
		`{"event_type":"step.delta","index":1,"delta":{"type":"arguments_delta","arguments":"{}","id":"late_id"}}`,
		`{"event_type":"step.stop","index":1}`,
		`{"event_type":"interaction.completed","interaction":{"id":"int_args","status":"completed"}}`,
	)
	var firstInput string
	starts, ends, calls := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, ev := range evs {
		switch ev.Type {
		case v4.LanguageModelStreamPartTypeToolInputStart:
			starts[structure.Deref(ev.ID)] = true
		case v4.LanguageModelStreamPartTypeToolInputEnd:
			ends[structure.Deref(ev.ID)] = true
		case v4.LanguageModelStreamPartTypeToolCall:
			calls[structure.Deref(ev.ToolCallID)] = true
			if structure.Deref(ev.ToolCallID) == "call_whole" {
				firstInput = structure.Deref(ev.Input)
			}
		}
	}
	if gjson.Get(firstInput, "q").String() != "hi" {
		t.Fatalf("initial function_call arguments lost: %q", firstInput)
	}
	for id := range starts {
		if !ends[id] || !calls[id] {
			t.Fatalf("ToolInputStart %q orphaned (ends=%v calls=%v)", id, ends, calls)
		}
	}
	if calls["late_id"] {
		t.Fatalf("toolCallID mutated mid-stream: %v", calls)
	}
}

// BE-046(3): interrupted upstream streams must not write step.stop on incomplete tool calls nor interaction.completed.
func TestEncoderInterruptedToolCallAndFinishWriteErrorInsteadOfCompleted(t *testing.T) {
	enc, err := codec(t, codecID).NewStreamEncoder(structure.Call{Model: model, Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	encode := func(ev *composite.StreamEvent) []structure.Frame {
		fs, err := enc.Encode(ev)
		if err != nil {
			t.Fatalf("Encode %s: %v", ev.Type, err)
		}
		return fs
	}
	encode(&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("call_cut"), ToolName: structure.Ptr("fn")}})
	encode(&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("call_cut"), Delta: structure.Ptr(`{"a":`)}})
	var frames []structure.Frame
	frames = append(frames, encode(&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr("call_cut"), ToolName: structure.Ptr("fn"), Input: structure.Ptr("{}")}, Interrupted: true})...)
	frames = append(frames, encode(&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedOther}}, Interrupted: true})...)
	for _, f := range frames {
		switch gjson.GetBytes(f.Data, "event_type").String() {
		case "step.stop", "interaction.completed":
			t.Fatalf("interrupted stream wrote %s: %s", f.Data, f.Data)
		}
	}
	var sawError bool
	for _, f := range frames {
		if gjson.GetBytes(f.Data, "event_type").String() == "error" {
			sawError = true
		}
	}
	if !sawError {
		t.Fatalf("interrupted finish must write an error frame: %v", frames)
	}
}

func TestOpenImageStepPreservesMimeTypeAndEncoderClosesReasoningAndSkipsInterruptedToolStop(t *testing.T) {
	// 1. step.start image mime_type is preserved across step.delta image data chunk.
	evs := decodeInteractionFrames(t,
		`{"event_type":"interaction.created","interaction":{"id":"int_img"}}`,
		`{"event_type":"step.start","index":0,"step":{"type":"model_output","content":[{"type":"image","mime_type":"image/jpeg"}]}}`,
		`{"event_type":"step.delta","index":0,"delta":{"type":"image","data":"aGVsbG8="}}`,
		`{"event_type":"step.stop","index":0}`,
		`{"event_type":"interaction.completed","interaction":{"id":"int_img","status":"completed"}}`,
	)
	var fileParts []*composite.StreamEvent
	for _, ev := range evs {
		if ev.Type == v4.LanguageModelStreamPartTypeFile {
			fileParts = append(fileParts, ev)
		}
	}
	if len(fileParts) != 1 || structure.Deref(fileParts[0].MediaType) != "image/jpeg" || fileParts[0].Data.Data != "aGVsbG8=" {
		t.Fatalf("unexpected image file parts: %+v", fileParts)
	}

	// 2. Encoder closes open reasoning step before opening text/tool step, and does not emit step.stop
	//    for an interrupted tool call when Finish arrives with non-interrupted Length status.
	enc, err := codec(t, codecID).NewStreamEncoder(structure.Call{Model: model, Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	var frames []structure.Frame
	for _, ev := range []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningDelta, ID: structure.Ptr("r0"), Delta: structure.Ptr("thinking...")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: structure.Ptr("t0"), Delta: structure.Ptr("answer")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("call_cut"), ToolName: structure.Ptr("fn")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("call_cut"), Delta: structure.Ptr(`{"a":`)}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr("call_cut"), ToolName: structure.Ptr("fn"), Input: structure.Ptr(`{"a":`)}, Interrupted: true},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedLength}}},
	} {
		fs, err := enc.Encode(ev)
		if err != nil {
			t.Fatalf("Encode %s: %v", ev.Type, err)
		}
		frames = append(frames, fs...)
	}
	thoughtStopPos, textStartPos := -1, -1
	stoppedIndices := map[int64]bool{}
	for i, f := range frames {
		et := gjson.GetBytes(f.Data, "event_type").String()
		idx := gjson.GetBytes(f.Data, "index").Int()
		if et == "step.start" && gjson.GetBytes(f.Data, "step.type").String() == "model_output" {
			textStartPos = i
		}
		if et == "step.stop" {
			stoppedIndices[idx] = true
			if idx == 0 && thoughtStopPos < 0 {
				thoughtStopPos = i
			}
		}
	}
	if thoughtStopPos < 0 || textStartPos < 0 || thoughtStopPos > textStartPos {
		t.Fatalf("reasoning step 0 must stop before text step starts (thoughtStop=%d textStart=%d)", thoughtStopPos, textStartPos)
	}
	if stoppedIndices[2] {
		t.Fatalf("interrupted tool call step 2 must not receive step.stop: %v", stoppedIndices)
	}
}
