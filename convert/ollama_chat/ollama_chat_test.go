// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package ollamachat_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestPropertyOllamaChatWireConstraints(t *testing.T) {
	t.Parallel()
	codec, err := convert.NewDefault().Codec("ollama_chat")
	require.NoError(t, err)

	rapid.Check(t, func(rt *rapid.T) {
		streaming := rapid.Bool().Draw(rt, "streaming")
		maxTok := rapid.IntRange(1, 4096).Draw(rt, "maxTok")
		b64 := rapid.StringMatching(`[A-Za-z0-9+/]{16}`).Draw(rt, "b64")
		raw, err := json.Marshal(map[string]any{
			"maxOutputTokens": maxTok,
			"temperature":     0.4,
			"reasoning":       "high",
			"responseFormat":  map[string]any{"type": "json"},
			"prompt": []map[string]any{
				{"role": "user", "content": []map[string]any{
					{"type": "text", "text": "describe image"},
					{"type": "file", "mediaType": "image/png", "data": map[string]any{"type": "data", "data": b64}},
				}},
				{"role": "assistant", "content": []map[string]any{
					{"type": "reasoning", "text": "inspecting pixels"},
					{"type": "tool-call", "toolCallId": "call_abc12345", "toolName": "measure", "input": map[string]any{"w": 64}},
				}},
				{"role": "tool", "content": []map[string]any{
					{"type": "tool-result", "toolCallId": "call_abc12345", "toolName": "measure", "output": map[string]any{"type": "text", "value": "64px"}},
				}},
			},
		})
		require.NoError(rt, err)
		req, err := composite.DecodeRequest(composite.KindLanguage, "qwen3:8b", raw)
		require.NoError(rt, err)
		wire, _, err := codec.EncodeRequest(structure.Call{
			Endpoint:   "ollama.conversation.ollama_chat.create",
			Model:      "qwen3:8b",
			Streaming:  streaming,
			WriteModel: true,
		}, req)
		require.NoError(rt, err)

		doc := gjson.ParseBytes(wire.Bytes())

		require.True(rt, doc.Get("stream").Exists())
		require.Equal(rt, streaming, doc.Get("stream").Bool())
		require.Equal(rt, int64(maxTok), doc.Get("options.num_predict").Int())
		require.Equal(rt, "high", doc.Get("think").String())
		require.Equal(rt, "json", doc.Get("format").String())

		img := doc.Get("messages.0.images.0").String()
		require.False(rt, strings.HasPrefix(img, "data:"))
		require.Equal(rt, b64, img)
		require.True(rt, doc.Get("messages.1.tool_calls.0.function.arguments").IsObject())
		require.Equal(rt, "measure", doc.Get("messages.2.tool_name").String())
	})
}

func TestOllamaNDJSONStreamAndMultimodalEmbedding(t *testing.T) {
	t.Parallel()
	eng := convert.NewDefault()
	chatCodec, err := eng.Codec("ollama_chat")
	require.NoError(t, err)

	sd, err := chatCodec.NewStreamDecoder(structure.Call{
		Endpoint:  "ollama.conversation.ollama_chat.create",
		Streaming: true,
	})
	require.NoError(t, err)
	ndjsonLines := []string{
		`{"model":"qwen3:8b","created_at":"2026-01-01T00:00:00Z","message":{"role":"assistant","content":"","thinking":"step 1"},"done":false}`,
		`{"model":"qwen3:8b","created_at":"2026-01-01T00:00:01Z","message":{"role":"assistant","content":"Calling tool."},"done":false}`,
		`{"model":"qwen3:8b","created_at":"2026-01-01T00:00:02Z","message":{"role":"assistant","content":"","tool_calls":[{"id":"call_12345678","function":{"index":0,"name":"get_time","arguments":{"tz":"UTC"}}}]},"done":false}`,
		`{"model":"qwen3:8b","created_at":"2026-01-01T00:00:03Z","message":{"role":"assistant","content":""},"done":true,"done_reason":"stop","prompt_eval_count":30,"prompt_eval_cached_count":10,"eval_count":12}`,
	}
	var events []*composite.StreamEvent
	for _, line := range ndjsonLines {
		ps, decErr := sd.Decode(structure.Frame{Data: []byte(line)})
		require.NoError(t, decErr)
		events = append(events, ps...)
	}
	tail, err := sd.Close()
	require.NoError(t, err)
	events = append(events, tail...)

	var fin *composite.StreamEvent
	var gotToolArgs string
	for _, ev := range events {
		if ev.Type == v4.LanguageModelStreamPartTypeToolCall {
			gotToolArgs = structure.Deref(ev.Input)
		}
		if ev.Type == v4.LanguageModelStreamPartTypeFinish {
			fin = ev
		}
	}
	require.JSONEq(t, `{"tz":"UTC"}`, gotToolArgs)
	require.NotNil(t, fin)
	require.Equal(t, v4.LanguageModelFinishReasonUnifiedToolCalls, fin.FinishReason.Unified)
	require.Equal(t, int64(30), *fin.LanguageModelStreamPart.Usage.InputTokens.Total)
	require.Equal(t, int64(20), *fin.LanguageModelStreamPart.Usage.InputTokens.NoCache)
	require.Equal(t, int64(10), *fin.LanguageModelStreamPart.Usage.InputTokens.CacheRead)
	require.Equal(t, int64(12), *fin.LanguageModelStreamPart.Usage.OutputTokens.Total)

	embCodec, err := eng.Codec("ollama_embedding")
	require.NoError(t, err)
	embWire := &structure.Wire{
		Body:   []byte(`{"model":"nomic-embed-text","input":["hello","world"],"dimensions":256,"truncate":false}`),
		Header: http.Header{},
	}
	embReq, _, err := embCodec.DecodeRequest(structure.Call{
		Endpoint: "ollama.embedding.create",
		Model:    "nomic-embed-text",
	}, embWire)
	require.NoError(t, err)

	oaiEmb, err := eng.Codec("openai_embedding")
	require.NoError(t, err)
	oaiOut, _, err := oaiEmb.EncodeRequest(structure.Call{
		Endpoint:   "openai.embedding.create",
		Model:      "text-embedding-3-small",
		WriteModel: true,
	}, embReq)
	require.NoError(t, err)
	require.Equal(t, int64(256), gjson.GetBytes(oaiOut.Bytes(), "dimensions").Int())
}
