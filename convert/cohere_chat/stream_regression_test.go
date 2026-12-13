// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package coherechat_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestCohereStreamDecodeMalformedJSONAndErrorClosesOpenBlocksFirst(t *testing.T) {
	t.Parallel()
	codec, err := convert.NewDefault().Codec("cohere_chat")
	require.NoError(t, err)

	// 1. Malformed JSON frame emits Error and closes open content/tool blocks before Error.
	sd, err := codec.NewStreamDecoder(structure.Call{
		Endpoint:  "cohere.conversation.cohere_chat.create",
		Streaming: true,
	})
	require.NoError(t, err)

	var events []*composite.StreamEvent
	for _, f := range []structure.Frame{
		{Event: "message-start", Data: []byte(`{"id":"coh-err-1","delta":{"message":{"role":"assistant"}}}`)},
		{Event: "content-start", Data: []byte(`{"index":0,"delta":{"message":{"content":{"type":"text","text":""}}}}`)},
		{Event: "content-delta", Data: []byte(`{"index":0,"delta":{"message":{"content":{"text":"partial"}}}}`)},
		{Event: "tool-call-start", Data: []byte(`{"index":0,"delta":{"message":{"tool_calls":{"id":"call_1","type":"function","function":{"name":"lookup","arguments":""}}}}}`)},
		{Event: "tool-call-delta", Data: []byte(`{"index":0,"delta":{"message":{"tool_calls":{"function":{"arguments":"{\"q\":"}}}}}`)},
		{Event: "content-delta", Data: []byte(`{not-valid-json`)},
	} {
		evs, decErr := sd.Decode(f)
		require.NoError(t, decErr)
		events = append(events, evs...)
	}
	tail, err := sd.Close()
	require.NoError(t, err)
	events = append(events, tail...)

	errIdx := -1
	textEndIdx := -1
	toolCallIdx := -1
	var fin *composite.StreamEvent
	for i, ev := range events {
		switch ev.Type {
		case v4.LanguageModelStreamPartTypeTextEnd:
			textEndIdx = i
		case v4.LanguageModelStreamPartTypeToolCall:
			toolCallIdx = i
			require.True(t, ev.Interrupted)
		case v4.LanguageModelStreamPartTypeError:
			errIdx = i
		case v4.LanguageModelStreamPartTypeFinish:
			fin = ev
		}
	}
	require.NotEqual(t, -1, errIdx, "expected Error event on malformed JSON frame")
	require.NotEqual(t, -1, textEndIdx)
	require.NotEqual(t, -1, toolCallIdx)
	require.Less(t, textEndIdx, errIdx, "open text block must close before Error")
	require.Less(t, toolCallIdx, errIdx, "open tool call must close before Error")
	require.NotNil(t, fin)
	require.Equal(t, v4.LanguageModelFinishReasonUnifiedError, fin.FinishReason.Unified)
}

func TestCohereStreamEncodeDataURLImageAndInterruptedToolFinishReason(t *testing.T) {
	t.Parallel()
	codec, err := convert.NewDefault().Codec("cohere_chat")
	require.NoError(t, err)

	// 1. File part with data:image/... URL must not double-prefix data:image/png;base64,data:...
	//    and non-image File parts are ignored.
	seImg, err := codec.NewStreamEncoder(structure.Call{
		Endpoint:   "cohere.conversation.cohere_chat.create",
		Streaming:  true,
		ResponseID: "coh-img-1",
	})
	require.NoError(t, err)
	var imgFrames []structure.Frame
	for _, ev := range []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:      v4.LanguageModelStreamPartTypeFile,
			MediaType: structure.Ptr("application/pdf"),
			Data:      &v4.LanguageModelStreamPartData{Type: v4.LanguageModelStreamPartDataTypeData, Data: "JVBERi0="},
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:      v4.LanguageModelStreamPartTypeFile,
			MediaType: structure.Ptr("image/png"),
			Data:      &v4.LanguageModelStreamPartData{Type: v4.LanguageModelStreamPartDataTypeData, Data: "data:image/png;base64,aGVsbG8="},
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:         v4.LanguageModelStreamPartTypeFinish,
			FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop},
			Usage:        &v4.LanguageModelUsage{},
		}},
	} {
		fs, encErr := seImg.Encode(ev)
		require.NoError(t, encErr)
		imgFrames = append(imgFrames, fs...)
	}
	var deltaTexts []string
	for _, f := range imgFrames {
		if f.Event == "content-delta" {
			deltaTexts = append(deltaTexts, gjson.GetBytes(f.Data, "delta.message.content.text").String())
		}
	}
	require.Equal(t, []string{"![generated image](data:image/png;base64,aGVsbG8=)"}, deltaTexts)

	// 2. Interrupted tool call (swallowed by StreamEncoder.Encode) followed by Stop or Length
	//    must not emit tool-call-end or flip finish_reason to TOOL_CALL.
	seTrunc, err := codec.NewStreamEncoder(structure.Call{
		Endpoint:   "cohere.conversation.cohere_chat.create",
		Streaming:  true,
		ResponseID: "coh-trunc-1",
	})
	require.NoError(t, err)
	var truncFrames []structure.Frame
	for _, ev := range []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:     v4.LanguageModelStreamPartTypeToolInputStart,
			ID:       structure.Ptr("call_cut"),
			ToolName: structure.Ptr("fn"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:  v4.LanguageModelStreamPartTypeToolInputDelta,
			ID:    structure.Ptr("call_cut"),
			Delta: structure.Ptr(`{"x":`),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputEnd,
			ID:   structure.Ptr("call_cut"),
		}},
		{
			LanguageModelStreamPart: v4.LanguageModelStreamPart{
				Type:       v4.LanguageModelStreamPartTypeToolCall,
				ToolCallID: structure.Ptr("call_cut"),
				ToolName:   structure.Ptr("fn"),
				Input:      structure.Ptr(`{"x":`),
			},
			Interrupted: true,
		},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:         v4.LanguageModelStreamPartTypeFinish,
			FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop},
			Usage:        &v4.LanguageModelUsage{},
		}},
	} {
		fs, encErr := seTrunc.Encode(ev)
		require.NoError(t, encErr)
		truncFrames = append(truncFrames, fs...)
	}
	var finishReason string
	for _, f := range truncFrames {
		require.NotEqual(t, "tool-call-end", f.Event, "truncated tool call must not emit tool-call-end")
		if f.Event == "message-end" {
			finishReason = gjson.GetBytes(f.Data, "delta.finish_reason").String()
		}
	}
	require.Equal(t, "COMPLETE", finishReason)
}
