// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mistralchat_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestMistralStreamDecodeClosesOpenBlocksBeforeError(t *testing.T) {
	t.Parallel()
	codec, err := convert.NewDefault().Codec("mistral_chat")
	require.NoError(t, err)

	sd, err := codec.NewStreamDecoder(structure.Call{
		Endpoint:  "mistral.conversation.chat_completions.create",
		Streaming: true,
	})
	require.NoError(t, err)

	var events []*composite.StreamEvent
	for _, raw := range []string{
		`{"id":"cmpl-err-1","model":"mistral-large-latest","choices":[{"index":0,"delta":{"role":"assistant","content":"hello"}}]}`,
		`{"id":"cmpl-err-1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call00001","type":"function","function":{"name":"lookup","arguments":"{\"q\":"}}]}}]}`,
		`{"object":"error","message":"upstream overloaded","type":"server_error"}`,
	} {
		evs, decErr := sd.Decode(structure.Frame{Data: []byte(raw)})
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
	require.NotEqual(t, -1, errIdx)
	require.NotEqual(t, -1, textEndIdx)
	require.NotEqual(t, -1, toolCallIdx)
	require.Less(t, textEndIdx, errIdx, "open text block must close before Error")
	require.Less(t, toolCallIdx, errIdx, "open tool call must close before Error")
	require.NotNil(t, fin)
	require.Equal(t, v4.LanguageModelFinishReasonUnifiedError, fin.FinishReason.Unified)
}

func TestMistralStreamEncodeInterruptedToolAndStableMetadata(t *testing.T) {
	t.Parallel()
	codec, err := convert.NewDefault().Codec("mistral_chat")
	require.NoError(t, err)

	se, err := codec.NewStreamEncoder(structure.Call{
		Endpoint:   "mistral.conversation.chat_completions.create",
		Model:      "mistral-large-latest",
		ResponseID: "cmpl-init",
		Streaming:  true,
	})
	require.NoError(t, err)

	t1 := time.Unix(1700000000, 0)
	t2 := time.Unix(1700000999, 0)
	var frames []structure.Frame
	for _, ev := range []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:      v4.LanguageModelStreamPartTypeResponseMetadata,
			ID:        structure.Ptr("cmpl-1"),
			ModelID:   structure.Ptr("mistral-large-2411"),
			Timestamp: &t1,
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:     v4.LanguageModelStreamPartTypeToolInputStart,
			ID:       structure.Ptr("call00001"),
			ToolName: structure.Ptr("fn"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:  v4.LanguageModelStreamPartTypeToolInputDelta,
			ID:    structure.Ptr("call00001"),
			Delta: structure.Ptr(`{"x":`),
		}},
		// Late ResponseMetadata after chunks were already emitted must not mutate id/model/created.
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:      v4.LanguageModelStreamPartTypeResponseMetadata,
			ID:        structure.Ptr("cmpl-mutated"),
			ModelID:   structure.Ptr("other-model"),
			Timestamp: &t2,
		}},
		{
			LanguageModelStreamPart: v4.LanguageModelStreamPart{
				Type:       v4.LanguageModelStreamPartTypeToolCall,
				ToolCallID: structure.Ptr("call00001"),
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
		fs, encErr := se.Encode(ev)
		require.NoError(t, encErr)
		frames = append(frames, fs...)
	}

	var finishReasons []string
	for _, f := range frames {
		if string(f.Data) == "[DONE]" {
			continue
		}
		require.Equal(t, "cmpl-1", gjson.GetBytes(f.Data, "id").String())
		require.Equal(t, "mistral-large-2411", gjson.GetBytes(f.Data, "model").String())
		require.Equal(t, int64(1700000000), gjson.GetBytes(f.Data, "created").Int())
		if fr := gjson.GetBytes(f.Data, "choices.0.finish_reason").String(); fr != "" {
			finishReasons = append(finishReasons, fr)
		}
	}
	require.Equal(t, []string{"stop"}, finishReasons, "interrupted tool call must not flip finish_reason to tool_calls")
}
