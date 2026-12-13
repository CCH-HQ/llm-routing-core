// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package dashscopegeneration_test

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// BE-048(1): provider-executed / hosted server tools must not leak as client tool_calls, and unknown IDs on
// ToolInputDelta must not corrupt client tool call 0.
func TestStreamEncoderSuppressesServerToolInputsAndIgnoresUnknownDeltaIDs(t *testing.T) {
	codec, err := convert.NewDefault().Codec("dashscope_generation")
	if err != nil {
		t.Fatal(err)
	}
	enc, err := codec.NewStreamEncoder(structure.Call{Model: "qwen-plus", Endpoint: "alibaba.conversation.dashscope_generation.create", ClientCodec: "dashscope_generation", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	gw := &composite.StreamExt{ServerToolCall: &ext.ServerToolCall{ID: "srv_1", Kind: ext.ServerToolCallKindWebSearch, ExecutedBy: ext.ServerToolCallExecutedByGateway}}
	var frames []structure.Frame
	for _, ev := range []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("srv_1"), ToolName: structure.Ptr("web_search"), ProviderExecuted: structure.Ptr(true)}, Ext: gw},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("srv_1"), Delta: structure.Ptr(`{"q":"x"}`)}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("unknown"), Delta: structure.Ptr(`{"zzz":1}`)}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop}}},
	} {
		fs, err := enc.Encode(ev)
		if err != nil {
			t.Fatalf("Encode %s: %v", ev.Type, err)
		}
		frames = append(frames, fs...)
	}
	for _, f := range frames {
		if gjson.GetBytes(f.Data, "output.choices.0.message.tool_calls").Exists() {
			t.Fatalf("server tool leaked as client tool_calls: %s", f.Data)
		}
		if got := gjson.GetBytes(f.Data, "output.choices.0.finish_reason").String(); got != "" && got != "stop" {
			t.Fatalf("finish_reason = %q, want stop (no client tool calls)", got)
		}
	}
}

func TestDashScopeAndHunyuanEncoderInterruptedToolKeepsStopFinishReason(t *testing.T) {
	events := []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("call_cut"), ToolName: structure.Ptr("fn")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("call_cut"), Delta: structure.Ptr(`{"x":`)}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputEnd, ID: structure.Ptr("call_cut")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr("call_cut"), ToolName: structure.Ptr("fn"), Input: structure.Ptr(`{"x":`)}, Interrupted: true},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop}}},
	}

	eng := convert.NewDefault()
	dsCodec, err := eng.Codec("dashscope_generation")
	if err != nil {
		t.Fatal(err)
	}
	dsEnc, err := dsCodec.NewStreamEncoder(structure.Call{Model: "qwen-plus", Endpoint: "alibaba.conversation.dashscope_generation.create", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	var dsFrames []structure.Frame
	for _, ev := range events {
		fs, err := dsEnc.Encode(ev)
		if err != nil {
			t.Fatal(err)
		}
		dsFrames = append(dsFrames, fs...)
	}
	if got := gjson.GetBytes(dsFrames[len(dsFrames)-1].Data, "output.choices.0.finish_reason").String(); got != "stop" {
		t.Fatalf("dashscope finish_reason = %q, want stop", got)
	}

	hyCodec, err := eng.Codec("hunyuan_chat")
	if err != nil {
		t.Fatal(err)
	}
	hyEnc, err := hyCodec.NewStreamEncoder(structure.Call{Model: "hunyuan-pro", Endpoint: "tencent.conversation.hunyuan_chat.create", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	var hyFrames []structure.Frame
	for _, ev := range events {
		fs, err := hyEnc.Encode(ev)
		if err != nil {
			t.Fatal(err)
		}
		hyFrames = append(hyFrames, fs...)
	}
	if got := gjson.GetBytes(hyFrames[len(hyFrames)-1].Data, "Choices.0.FinishReason").String(); got != "stop" {
		t.Fatalf("hunyuan FinishReason = %q, want stop", got)
	}
}
