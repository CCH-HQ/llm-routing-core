// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat_test

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// TestStreamSkipsChoicesNullPlaceholder 锁定 CCHP 对中转上游占位分片的处理:流首的
// {"choices":null,"usage":null} 分片被跳过,流照常完成(不产生 error 片段,结束原因不是 error)。AI SDK 的
// zod schema 拒绝这个分片并把结束原因记为 error,这一差异登记在 tools/aisdk-conformance/allowlist.yaml。
func TestStreamSkipsChoicesNullPlaceholder(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	dec, err := codec.NewStreamDecoder(structure.Call{Model: "grok-4", Streaming: true, ClientCodec: "openai_chat"})
	if err != nil {
		t.Fatal(err)
	}
	frames := []string{
		`{"id":"","object":"","created":0,"model":"","system_fingerprint":null,"choices":null,"usage":null}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"grok-4","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"grok-4","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"grok-4","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`,
		`[DONE]`,
	}
	var types []v4.LanguageModelStreamPartType
	var text string
	var finish *v4.LanguageModelFinishReason
	for _, f := range frames {
		evs, err := dec.Decode(structure.Frame{Data: []byte(f)})
		if err != nil {
			t.Fatalf("decode %s: %v", f, err)
		}
		for _, e := range evs {
			types = append(types, e.Type)
			if e.Type == v4.LanguageModelStreamPartTypeTextDelta {
				text += structure.Deref(e.Delta)
			}
		}
	}
	evs, err := dec.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evs {
		types = append(types, e.Type)
		if e.Type == v4.LanguageModelStreamPartTypeFinish {
			finish = e.FinishReason
		}
	}
	for _, typ := range types {
		if typ == v4.LanguageModelStreamPartTypeError {
			t.Fatalf("placeholder chunk produced an error part: %v", types)
		}
	}
	if text != "hi" {
		t.Fatalf("text %q", text)
	}
	if finish == nil || finish.Unified != v4.LanguageModelFinishReasonUnifiedStop {
		t.Fatalf("finish %+v", finish)
	}
}

func TestStreamErrorChunkMarksIncompleteToolCallInterrupted(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	dec, err := codec.NewStreamDecoder(structure.Call{Model: "gpt-4o", Streaming: true, ClientCodec: "anthropic_messages"})
	if err != nil {
		t.Fatal(err)
	}
	frames := []string{
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":"}}]},"finish_reason":null}]}`,
		`{"error":{"message":"upstream rate limit","type":"rate_limit_error"}}`,
		`[DONE]`,
	}
	var sawError bool
	var sawToolCall bool
	var toolInterrupted bool
	var finishInterrupted bool
	for _, f := range frames {
		evs, err := dec.Decode(structure.Frame{Data: []byte(f)})
		if err != nil {
			t.Fatalf("decode %s: %v", f, err)
		}
		for _, e := range evs {
			if e.Type == v4.LanguageModelStreamPartTypeError {
				sawError = true
			}
		}
	}
	evs, err := dec.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evs {
		switch e.Type {
		case v4.LanguageModelStreamPartTypeToolCall:
			sawToolCall = true
			toolInterrupted = e.Interrupted
		case v4.LanguageModelStreamPartTypeFinish:
			finishInterrupted = e.Interrupted
		}
	}
	if !sawError {
		t.Fatal("expected stream error part")
	}
	if !sawToolCall || !toolInterrupted {
		t.Fatalf("sawToolCall=%v toolInterrupted=%v, want true/true", sawToolCall, toolInterrupted)
	}
	if finishInterrupted {
		t.Fatal("finish should not be marked Interrupted when an explicit Error event was already emitted")
	}
}

// TestStreamEncoderDropsInterruptedAndServerToolCalls locks BE-048(2):
// direct or wrapped Encode calls must never emit "{}" arguments for ToolCall{Interrupted: true}
// or Ext.ServerToolCall server tools.
func TestStreamEncoderDropsInterruptedAndServerToolCalls(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	fns, err := codec.StructureFuncs(structure.EncodeClientStream)
	if err != nil || len(fns) == 0 {
		t.Fatalf("StructureFuncs: %v", err)
	}
	enc, err := codec.NewStreamEncoder(structure.Call{Model: "gpt-4o", Streaming: true, ClientCodec: "openai_chat"})
	if err != nil {
		t.Fatal(err)
	}
	// Stream opens tool_1 with empty args, then truncates before any delta:
	if _, err := enc.Encode(&composite.StreamEvent{
		LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:     v4.LanguageModelStreamPartTypeToolInputStart,
			ID:       structure.Ptr("call_cut"),
			ToolName: structure.Ptr("fn"),
		},
	}); err != nil {
		t.Fatal(err)
	}
	frames, err := enc.Encode(&composite.StreamEvent{
		LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:       v4.LanguageModelStreamPartTypeToolCall,
			ToolCallID: structure.Ptr("call_cut"),
			ToolName:   structure.Ptr("fn"),
			Input:      structure.Ptr("{}"),
		},
		Interrupted: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 0 {
		t.Fatalf("expected 0 frames for interrupted ToolCall, got %+v", frames)
	}

	// ServerToolCall via Ext without ProviderExecuted bool must also be suppressed:
	srvFrames, err := enc.Encode(&composite.StreamEvent{
		LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:       v4.LanguageModelStreamPartTypeToolCall,
			ToolCallID: structure.Ptr("srv_1"),
			ToolName:   structure.Ptr("web_search"),
			Input:      structure.Ptr(`{"q":"hi"}`),
		},
		Ext: &composite.StreamExt{
			ServerToolCall: &ext.ServerToolCall{
				ID:         "srv_1",
				Kind:       ext.ServerToolCallKindWebSearch,
				ExecutedBy: ext.ServerToolCallExecutedByUpstream,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range srvFrames {
		if gjson.GetBytes(f.Data, "choices.0.delta.tool_calls").Exists() {
			t.Fatalf("ServerToolCall leaked to openai_chat client: %s", f.Data)
		}
	}
}
