// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bedrockconverse_test

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func bedrockDecodeFrames(t *testing.T, frames ...string) []*composite.StreamEvent {
	t.Helper()
	codec, err := testEngine.Codec("bedrock_converse")
	if err != nil {
		t.Fatal(err)
	}
	dec, err := codec.NewStreamDecoder(structure.Call{Endpoint: converseEndpoint, Model: claudeBedrockModel, Streaming: true})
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

func finishOf(evs []*composite.StreamEvent) (*composite.StreamEvent, int) {
	var fin *composite.StreamEvent
	n := 0
	for _, ev := range evs {
		if ev.Type == v4.LanguageModelStreamPartTypeFinish {
			fin = ev
			n++
		}
	}
	return fin, n
}

// BE-047(1): metadata arriving BEFORE messageStop must not emit a premature Finish with no stopReason.
func TestDecoderMetadataBeforeMessageStopDefersFinishUntilStopReason(t *testing.T) {
	evs := bedrockDecodeFrames(t,
		`{"messageStart":{"role":"assistant"}}`,
		`{"contentBlockDelta":{"contentBlockIndex":0,"delta":{"text":"hi"}}}`,
		`{"contentBlockStop":{"contentBlockIndex":0}}`,
		`{"metadata":{"usage":{"inputTokens":3,"outputTokens":1,"totalTokens":4},"metrics":{"latencyMs":5}}}`,
		`{"messageStop":{"stopReason":"max_tokens"}}`,
	)
	fin, n := finishOf(evs)
	if n != 1 || fin == nil {
		t.Fatalf("want exactly 1 Finish, got %d", n)
	}
	if fin.FinishReason == nil || fin.FinishReason.Unified != v4.LanguageModelFinishReasonUnifiedLength {
		t.Fatalf("Finish reason = %+v, want length (stopReason max_tokens must not be dropped)", fin.FinishReason)
	}
	if fin.Interrupted {
		t.Fatal("complete stream marked Interrupted")
	}
}

// BE-047(1): a lone metadata frame followed by truncation (no messageStop) must be Interrupted.
func TestDecoderMetadataWithoutMessageStopIsInterrupted(t *testing.T) {
	evs := bedrockDecodeFrames(t,
		`{"messageStart":{"role":"assistant"}}`,
		`{"contentBlockDelta":{"contentBlockIndex":0,"delta":{"text":"hi"}}}`,
		`{"metadata":{"usage":{"inputTokens":3,"outputTokens":1,"totalTokens":4}}}`,
	)
	fin, n := finishOf(evs)
	if n != 1 || fin == nil || !fin.Interrupted {
		t.Fatalf("truncated stream after metadata must emit one Interrupted Finish, got n=%d fin=%+v", n, fin)
	}
}

// BE-047(2): Source arriving between TextStart and the first TextDelta attaches to the same text block instead of
// a standalone textless citation block.
func TestEncoderSourceAfterTextStartSharesTextBlock(t *testing.T) {
	codec, err := testEngine.Codec("bedrock_converse")
	if err != nil {
		t.Fatal(err)
	}
	enc, err := codec.NewStreamEncoder(structure.Call{Endpoint: converseEndpoint, Model: claudeBedrockModel})
	if err != nil {
		t.Fatal(err)
	}
	var frames []structure.Frame
	for _, ev := range []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextStart, ID: structure.Ptr("t0")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeSource, URL: structure.Ptr("https://example.com/a"), Title: structure.Ptr("A")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: structure.Ptr("t0"), Delta: structure.Ptr("hello")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextEnd, ID: structure.Ptr("t0")}},
	} {
		fs, err := enc.Encode(ev)
		if err != nil {
			t.Fatalf("Encode %s: %v", ev.Type, err)
		}
		frames = append(frames, fs...)
	}
	indices := map[int64]bool{}
	var sawCitation, sawText bool
	for _, f := range frames {
		if idx := gjson.GetBytes(f.Data, "contentBlockIndex"); idx.Exists() {
			indices[idx.Int()] = true
		}
		if gjson.GetBytes(f.Data, "delta.citation").Exists() {
			sawCitation = true
		}
		if gjson.GetBytes(f.Data, "delta.text").String() == "hello" {
			sawText = true
		}
	}
	if !sawCitation || !sawText {
		t.Fatalf("expected citation + text deltas, frames=%v", frames)
	}
	if len(indices) != 1 {
		t.Fatalf("citation and text must share one contentBlockIndex, got %v", indices)
	}
}

func TestBedrockExceptionClosesOpenToolAndEncoderInterruptedToolStopReason(t *testing.T) {
	// 1. Mid-stream exception closes open client tool block (ToolInputEnd + Interrupted ToolCall) before Error.
	evs := bedrockDecodeFrames(t,
		`{"messageStart":{"role":"assistant"}}`,
		`{"contentBlockStart":{"contentBlockIndex":0,"start":{"toolUse":{"toolUseId":"toolu_1","name":"lookup"}}}}`,
		`{"contentBlockDelta":{"contentBlockIndex":0,"delta":{"toolUse":{"input":"{\"q\":"}}}}`,
		`{"modelStreamErrorException":{"message":"stream broken"}}`,
	)
	endIdx, callIdx, errIdx := -1, -1, -1
	for i, ev := range evs {
		switch ev.Type {
		case v4.LanguageModelStreamPartTypeToolInputEnd:
			endIdx = i
		case v4.LanguageModelStreamPartTypeToolCall:
			callIdx = i
			if !ev.Interrupted {
				t.Fatalf("expected Interrupted=true on tool call closed by exception: %+v", ev)
			}
		case v4.LanguageModelStreamPartTypeError:
			errIdx = i
		}
	}
	if endIdx < 0 || callIdx < 0 || errIdx < 0 || !(endIdx < callIdx && callIdx < errIdx) {
		t.Fatalf("expected ToolInputEnd < ToolCall < Error, got (%d, %d, %d) in %v", endIdx, callIdx, errIdx, evs)
	}

	// 2. Interrupted tool call must not emit contentBlockStop or flip stopReason to tool_use.
	codec, err := testEngine.Codec("bedrock_converse")
	if err != nil {
		t.Fatal(err)
	}
	enc, err := codec.NewStreamEncoder(structure.Call{Endpoint: converseEndpoint, Model: claudeBedrockModel, Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	var frames []structure.Frame
	for _, ev := range []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("call_cut"), ToolName: structure.Ptr("fn")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("call_cut"), Delta: structure.Ptr(`{"x":`)}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputEnd, ID: structure.Ptr("call_cut")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr("call_cut"), ToolName: structure.Ptr("fn"), Input: structure.Ptr(`{"x":`)}, Interrupted: true},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedLength}}},
	} {
		fs, err := enc.Encode(ev)
		if err != nil {
			t.Fatalf("Encode %s: %v", ev.Type, err)
		}
		frames = append(frames, fs...)
	}
	var stopReason string
	for _, f := range frames {
		if f.Event == "contentBlockStop" {
			t.Fatalf("interrupted tool call must not emit contentBlockStop: %s", f.Data)
		}
		if f.Event == "messageStop" {
			stopReason = gjson.GetBytes(f.Data, "stopReason").String()
		}
	}
	if stopReason != "max_tokens" {
		t.Fatalf("stopReason = %q, want max_tokens", stopReason)
	}
}
