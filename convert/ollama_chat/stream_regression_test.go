// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package ollamachat_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func decodeOllamaLines(t *testing.T, lines ...string) []*composite.StreamEvent {
	t.Helper()
	codec, err := convert.NewDefault().Codec("ollama_chat")
	require.NoError(t, err)
	dec, err := codec.NewStreamDecoder(structure.Call{Endpoint: "ollama.conversation.ollama_chat.create", Streaming: true})
	require.NoError(t, err)
	var out []*composite.StreamEvent
	for _, line := range lines {
		evs, err := dec.Decode(structure.Frame{Data: []byte(line)})
		require.NoError(t, err)
		out = append(out, evs...)
	}
	tail, err := dec.Close()
	require.NoError(t, err)
	return append(out, tail...)
}

// BE-044(1): a mid-stream {"error": "..."} must close open blocks BEFORE the Error part and must NOT be followed by a
// bogus Finish / ReasoningEnd / TextEnd on Close().
func TestOllamaDecoderMidStreamErrorClosesBlocksBeforeErrorAndEmitsNoFinish(t *testing.T) {
	evs := decodeOllamaLines(t,
		`{"model":"qwen3:8b","created_at":"2026-01-01T00:00:00Z","message":{"role":"assistant","content":"partial"},"done":false}`,
		`{"error":"model runner crashed"}`,
	)
	var order []v4.LanguageModelStreamPartType
	for _, ev := range evs {
		order = append(order, ev.Type)
	}
	errIdx := -1
	for i, typ := range order {
		if typ == v4.LanguageModelStreamPartTypeError {
			errIdx = i
		}
		require.NotEqual(t, v4.LanguageModelStreamPartTypeFinish, typ, "no Finish may follow a stream error: %v", order)
	}
	require.GreaterOrEqual(t, errIdx, 0, "expected Error part: %v", order)
	require.Equal(t, v4.LanguageModelStreamPartTypeTextEnd, order[errIdx-1], "open text must be closed before Error: %v", order)
	require.Equal(t, errIdx, len(order)-1, "nothing may follow the Error part: %v", order)
}

// BE-044(3): malformed NDJSON lines surface as Error instead of being silently discarded as a clean truncation.
func TestOllamaDecoderMalformedNDJSONLineEmitsError(t *testing.T) {
	evs := decodeOllamaLines(t,
		`{"model":"qwen3:8b","message":{"role":"assistant","content":"hi"},"done":false}`,
		`{"model":"qwen3:8b","message":{"role":"assistant","content":`,
	)
	var sawError bool
	for _, ev := range evs {
		require.NotEqual(t, v4.LanguageModelStreamPartTypeFinish, ev.Type)
		if ev.Type == v4.LanguageModelStreamPartTypeError {
			sawError = true
		}
	}
	require.True(t, sawError, "malformed NDJSON must produce an Error part")
}

func encodeOllamaEvents(t *testing.T, events []*composite.StreamEvent) []structure.Frame {
	t.Helper()
	codec, err := convert.NewDefault().Codec("ollama_chat")
	require.NoError(t, err)
	enc, err := codec.NewStreamEncoder(structure.Call{Endpoint: "ollama.conversation.ollama_chat.create", Model: "qwen3:8b"})
	require.NoError(t, err)
	var frames []structure.Frame
	for _, ev := range events {
		fs, err := enc.Encode(ev)
		require.NoError(t, err)
		frames = append(frames, fs...)
	}
	return frames
}

// BE-044(2): hosted gateway tools (ToolInputStart/Delta/End + ToolResult, no client ToolCall) must not leak as
// client-executable message.tool_calls on Finish.
func TestOllamaEncoderDoesNotLeakHostedGatewayToolInputsAsToolCalls(t *testing.T) {
	gw := &composite.StreamExt{ServerToolCall: &ext.ServerToolCall{ID: "srv_1", Kind: ext.ServerToolCallKindWebSearch, ExecutedBy: ext.ServerToolCallExecutedByGateway}}
	frames := encodeOllamaEvents(t, []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("srv_1"), ToolName: structure.Ptr("web_search"), ProviderExecuted: structure.Ptr(true)}, Ext: gw},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("srv_1"), Delta: structure.Ptr(`{"q":"x"}`)}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputEnd, ID: structure.Ptr("srv_1")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop}}},
	})
	for _, f := range frames {
		require.False(t, gjson.GetBytes(f.Data, "message.tool_calls").Exists(), "hosted tool leaked as client tool_calls: %s", f.Data)
	}
	require.NotEmpty(t, frames)
}

// BE-044(4): ResponseMetadata.Timestamp feeds created_at and done_reason keeps recognized raw reasons / error.
func TestOllamaEncoderPreservesTimestampAndDoneReasonRaw(t *testing.T) {
	ts := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	frames := encodeOllamaEvents(t, []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeResponseMetadata, ModelID: structure.Ptr("qwen3:8b"), Timestamp: &ts}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: structure.Ptr("t"), Delta: structure.Ptr("hi")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedOther, Raw: structure.Ptr("unload")}}},
	})
	require.Len(t, frames, 2)
	for _, f := range frames {
		require.Equal(t, "2026-01-02T03:04:05Z", gjson.GetBytes(f.Data, "created_at").String())
	}
	require.Equal(t, "unload", gjson.GetBytes(frames[1].Data, "done_reason").String())

	errFrames := encodeOllamaEvents(t, []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedError}}},
	})
	require.Equal(t, "error", gjson.GetBytes(errFrames[len(errFrames)-1].Data, "done_reason").String())
}

func TestOllamaEncoderDropsInterruptedToolCallOnFinish(t *testing.T) {
	frames := encodeOllamaEvents(t, []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("call_cut"), ToolName: structure.Ptr("lookup")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("call_cut"), Delta: structure.Ptr(`{"q":`)}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputEnd, ID: structure.Ptr("call_cut")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr("call_cut"), ToolName: structure.Ptr("lookup"), Input: structure.Ptr(`{"q":`)}, Interrupted: true},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedLength}}},
	})
	for _, f := range frames {
		require.False(t, gjson.GetBytes(f.Data, "message.tool_calls").Exists(), "interrupted tool call leaked as client tool_calls: %s", f.Data)
	}
	require.Equal(t, "length", gjson.GetBytes(frames[len(frames)-1].Data, "done_reason").String())
}
