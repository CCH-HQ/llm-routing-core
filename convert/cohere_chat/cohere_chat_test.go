// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package coherechat_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestPropertyCohereChatRequestConstraints(t *testing.T) {
	t.Parallel()
	codec, err := convert.NewDefault().Codec("cohere_chat")
	require.NoError(t, err)

	rapid.Check(t, func(rt *rapid.T) {
		temp := rapid.Float64Range(-0.5, 2.5).Draw(rt, "temp")
		topP := rapid.Float64Range(0.0, 1.2).Draw(rt, "topP")
		freqPen := rapid.Float64Range(-2.0, 2.0).Draw(rt, "freqPen")
		nStop := rapid.IntRange(1, 8).Draw(rt, "nStop")
		stops := make([]string, nStop)
		for i := range nStop {
			stops[i] = "STOP"
		}
		raw, err := json.Marshal(map[string]any{
			"temperature":      temp,
			"topP":             topP,
			"frequencyPenalty": freqPen,
			"stopSequences":    stops,
			"prompt": []map[string]any{
				{"role": "user", "content": []map[string]any{{"type": "text", "text": "q1"}}},
				{"role": "system", "content": "mid system"},
				{"role": "assistant", "content": []map[string]any{
					{"type": "text", "text": "I will call lookup"},
					{"type": "tool-call", "toolCallId": "tc_1", "toolName": "lookup", "input": map[string]any{"x": 1}},
				}},
				{"role": "tool", "content": []map[string]any{
					{"type": "tool-result", "toolCallId": "tc_1", "toolName": "lookup", "output": map[string]any{"type": "text", "value": "done"}},
				}},
			},
			"tools": []map[string]any{
				{"type": "function", "name": "lookup", "strict": true, "inputSchema": map[string]any{"type": "object"}},
			},
			"toolChoice":     map[string]any{"type": "tool", "toolName": "lookup"},
			"responseFormat": map[string]any{"type": "json"},
		})
		require.NoError(rt, err)
		req, err := composite.DecodeRequest(composite.KindLanguage, "command-a-03-2025", raw)
		require.NoError(rt, err)
		wire, _, err := codec.EncodeRequest(structure.Call{
			Endpoint:   "cohere.conversation.cohere_chat.create",
			Model:      "command-a-03-2025",
			WriteModel: true,
		}, req)
		require.NoError(rt, err)

		doc := gjson.ParseBytes(wire.Bytes())
		require.GreaterOrEqual(rt, doc.Get("temperature").Float(), 0.0)
		require.LessOrEqual(rt, doc.Get("temperature").Float(), 1.0)
		require.GreaterOrEqual(rt, doc.Get("p").Float(), 0.01)
		require.LessOrEqual(rt, doc.Get("p").Float(), 0.99)
		require.GreaterOrEqual(rt, doc.Get("frequency_penalty").Float(), 0.0)
		require.LessOrEqual(rt, doc.Get("frequency_penalty").Float(), 1.0)
		require.LessOrEqual(rt, len(doc.Get("stop_sequences").Array()), 5)
		require.Equal(rt, "REQUIRED", doc.Get("tool_choice").String())
		require.True(rt, doc.Get("strict_tools").Bool())

		require.False(rt, doc.Get("response_format").Exists())

		require.Equal(rt, "system", doc.Get("messages.0.role").String())
		asst := doc.Get("messages.2")
		require.Equal(rt, "I will call lookup", asst.Get("tool_plan").String())
		require.False(rt, asst.Get("content").Exists())
		require.False(rt, asst.Get("tool_calls.0.index").Exists())
	})
}

func TestCohereV2ResponseAndTwelveEventStream(t *testing.T) {
	t.Parallel()
	codec, err := convert.NewDefault().Codec("cohere_chat")
	require.NoError(t, err)

	respJSON := []byte(`{
		"id": "coh-1",
		"finish_reason": "TOOL_CALL",
		"message": {
			"role": "assistant",
			"content": [
				{"type": "thinking", "thinking": "analyzing query"},
				{"type": "text", "text": "Checking inventory."}
			],
			"tool_plan": "Call stock tool",
			"tool_calls": [{
				"id": "call_99",
				"type": "function",
				"function": {"name": "check_stock", "arguments": "null"}
			}],
			"citations": [{
				"start": 0,
				"end": 19,
				"text": "Checking inventory.",
				"type": "TEXT_CONTENT",
				"sources": [{"type": "document", "id": "doc-1", "url": "https://docs.cohere.com/item", "document": {"title": "Inventory"}}]
			}]
		},
		"usage": {
			"billed_units": {"input_tokens": 18.0, "output_tokens": 9.0},
			"tokens": {"input_tokens": 25.0, "output_tokens": 9.0},
			"cached_tokens": 7.0
		}
	}`)
	dec, _, err := codec.DecodeResponse(structure.Call{
		Endpoint: "cohere.conversation.cohere_chat.create",
		Model:    "command-a-reasoning-08-2025",
	}, &structure.Wire{Body: respJSON, Header: http.Header{}})
	require.NoError(t, err)
	require.Equal(t, v4.LanguageModelFinishReasonUnifiedToolCalls, dec.Language.FinishReason.Unified)
	require.Equal(t, int64(25), *dec.Language.Usage.InputTokens.Total)
	require.Equal(t, int64(18), *dec.Language.Usage.InputTokens.NoCache)
	require.Equal(t, int64(7), *dec.Language.Usage.InputTokens.CacheRead)

	require.Len(t, dec.Language.Content, 4)
	require.Equal(t, "{}", *dec.Language.Content[2].Input)
	require.NotNil(t, dec.Language.Content[1].Ext)
	require.Len(t, dec.Language.Content[1].Ext.Citation, 1)

	sd, err := codec.NewStreamDecoder(structure.Call{
		Endpoint:  "cohere.conversation.cohere_chat.create",
		Streaming: true,
	})
	require.NoError(t, err)
	frames := []string{
		`{"id":"coh-s1","type":"message-start","delta":{"message":{"role":"assistant"}}}`,
		`{"index":0,"type":"content-start","delta":{"message":{"content":{"type":"thinking","thinking":""}}}}`,
		`{"index":0,"type":"content-delta","delta":{"message":{"content":{"thinking":"plan step"}}}}`,
		`{"index":0,"type":"content-end"}`,
		`{"index":0,"type":"tool-call-start","delta":{"message":{"tool_calls":{"id":"tc_empty","type":"function","function":{"name":"ping","arguments":""}}}}}`,
		`{"index":0,"type":"tool-call-end"}`,
		`{"type":"message-end","delta":{"finish_reason":"TOOL_CALL","usage":{"billed_units":{"input_tokens":10,"output_tokens":5},"tokens":{"input_tokens":12,"output_tokens":5},"cached_tokens":2}}}`,
		`[DONE]`,
	}
	var events []*composite.StreamEvent
	for _, f := range frames {
		ps, decErr := sd.Decode(structure.Frame{Data: []byte(f)})
		require.NoError(t, decErr)
		events = append(events, ps...)
	}
	tail, err := sd.Close()
	require.NoError(t, err)
	events = append(events, tail...)

	var toolArgs string
	var fin *composite.StreamEvent
	for _, ev := range events {
		if ev.Type == v4.LanguageModelStreamPartTypeToolCall {
			toolArgs = structure.Deref(ev.Input)
		}
		if ev.Type == v4.LanguageModelStreamPartTypeFinish {
			fin = ev
		}
	}
	require.Equal(t, "{}", toolArgs)
	require.NotNil(t, fin)
	require.Equal(t, v4.LanguageModelFinishReasonUnifiedToolCalls, fin.FinishReason.Unified)
	require.Equal(t, int64(12), *fin.LanguageModelStreamPart.Usage.InputTokens.Total)
}

func TestCohereStreamDeterministicCloseDedupIDsAndInvalidJSONArgs(t *testing.T) {
	t.Parallel()
	codec, err := convert.NewDefault().Codec("cohere_chat")
	require.NoError(t, err)

	// 1. 截断流 Close():多内容块与稀疏并行工具块按升序 index 确定性闭合。
	for range 20 {
		sd, err := codec.NewStreamDecoder(structure.Call{
			Endpoint:  "cohere.conversation.cohere_chat.create",
			Streaming: true,
		})
		require.NoError(t, err)
		for _, f := range []string{
			`{"id":"coh-trunc","type":"message-start","delta":{"message":{"role":"assistant"}}}`,
			`{"index":9,"type":"content-start","delta":{"message":{"content":{"type":"text","text":"nine"}}}}`,
			`{"index":2,"type":"content-start","delta":{"message":{"content":{"type":"thinking","thinking":"two"}}}}`,
			`{"index":5,"type":"content-start","delta":{"message":{"content":{"type":"text","text":"five"}}}}`,
			`{"index":0,"type":"content-start","delta":{"message":{"content":{"type":"text","text":"zero"}}}}`,
			`{"index":12,"type":"tool-call-start","delta":{"message":{"tool_calls":{"id":"tc_12","type":"function","function":{"name":"fn12","arguments":"{\"a\":"}}}}}`,
			`{"index":4,"type":"tool-call-start","delta":{"message":{"tool_calls":{"id":"tc_4","type":"function","function":{"name":"fn4","arguments":"{\"a\":"}}}}}`,
			`{"index":8,"type":"tool-call-start","delta":{"message":{"tool_calls":{"id":"tc_8","type":"function","function":{"name":"fn8","arguments":"{\"a\":"}}}}}`,
			`{"index":1,"type":"tool-call-start","delta":{"message":{"tool_calls":{"id":"tc_1","type":"function","function":{"name":"fn1","arguments":"{\"a\":"}}}}}`,
		} {
			_, decErr := sd.Decode(structure.Frame{Data: []byte(f)})
			require.NoError(t, decErr)
		}
		tail, err := sd.Close()
		require.NoError(t, err)

		var contentEnds, toolCalls []string
		for _, ev := range tail {
			switch ev.Type {
			case v4.LanguageModelStreamPartTypeTextEnd, v4.LanguageModelStreamPartTypeReasoningEnd:
				contentEnds = append(contentEnds, structure.Deref(ev.ID))
			case v4.LanguageModelStreamPartTypeToolCall:
				require.True(t, ev.Interrupted)
				toolCalls = append(toolCalls, structure.Deref(ev.ToolCallID))
			}
		}
		require.Equal(t, []string{"blk-0", "blk-2", "blk-5", "blk-9"}, contentEnds)
		require.Equal(t, []string{"tc_1", "tc_4", "tc_8", "tc_12"}, toolCalls)
	}

	// 2. 碰撞的工具调用 ID 重新生成 + 非法 JSON 字符串参数归一化为合法 JSON 字符串。
	sd, err := codec.NewStreamDecoder(structure.Call{
		Endpoint:  "cohere.conversation.cohere_chat.create",
		Streaming: true,
	})
	require.NoError(t, err)
	var all []*composite.StreamEvent
	for _, f := range []string{
		`{"id":"coh-dup","type":"message-start","delta":{"message":{"role":"assistant"}}}`,
		`{"index":0,"type":"tool-call-start","delta":{"message":{"tool_calls":{"id":"dup_id","type":"function","function":{"name":"echo","arguments":""}}}}}`,
		`{"index":0,"type":"tool-call-delta","delta":{"message":{"tool_calls":{"function":{"arguments":"raw unquoted text"}}}}}`,
		`{"index":0,"type":"tool-call-end"}`,
		`{"index":1,"type":"tool-call-start","delta":{"message":{"tool_calls":{"id":"dup_id","type":"function","function":{"name":"echo","arguments":"null"}}}}}`,
		`{"index":1,"type":"tool-call-end"}`,
		`{"type":"message-end","delta":{"finish_reason":"TOOL_CALL"}}`,
		`[DONE]`,
	} {
		ps, decErr := sd.Decode(structure.Frame{Data: []byte(f)})
		require.NoError(t, decErr)
		all = append(all, ps...)
	}
	tail, err := sd.Close()
	require.NoError(t, err)
	all = append(all, tail...)

	var calls []*composite.StreamEvent
	for _, ev := range all {
		if ev.Type == v4.LanguageModelStreamPartTypeToolCall {
			calls = append(calls, ev)
		}
	}
	require.Len(t, calls, 2)
	require.Equal(t, "dup_id", structure.Deref(calls[0].ToolCallID))
	require.NotEqual(t, "dup_id", structure.Deref(calls[1].ToolCallID))
	require.True(t, gjson.Valid(structure.Deref(calls[0].Input)))
	require.Equal(t, `"raw unquoted text"`, structure.Deref(calls[0].Input))
	require.Equal(t, `{}`, structure.Deref(calls[1].Input))

	// 3. streamEncoder 在 Finish 时按升序 index 发出 tool-call-end。
	for range 20 {
		se, err := codec.NewStreamEncoder(structure.Call{
			Endpoint:   "cohere.conversation.cohere_chat.create",
			Streaming:  true,
			ResponseID: "coh-enc-1",
		})
		require.NoError(t, err)
		var frames []structure.Frame
		for _, id := range []string{"c0", "c1", "c2", "c3", "c4"} {
			fs, encErr := se.Encode(&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{
				Type:     v4.LanguageModelStreamPartTypeToolInputStart,
				ID:       structure.Ptr(id),
				ToolName: structure.Ptr("fn"),
			}})
			require.NoError(t, encErr)
			frames = append(frames, fs...)
		}
		fs, err := se.Encode(&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:         v4.LanguageModelStreamPartTypeFinish,
			FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedToolCalls},
			Usage:        &v4.LanguageModelUsage{},
		}})
		require.NoError(t, err)
		frames = append(frames, fs...)

		var endIdxs []int64
		for _, f := range frames {
			if f.Event == "tool-call-end" {
				endIdxs = append(endIdxs, gjson.GetBytes(f.Data, "index").Int())
			}
		}
		require.Equal(t, []int64{0, 1, 2, 3, 4}, endIdxs)
	}

	// 4. BE-049: 服务端执行工具与网关托管工具不会发出客户端 tool-call 事件,未知 ID 的增量不会混入客户端工具 0,
	//    且仅含服务端/托管工具时 finish_reason 降级为 COMPLETE。
	seSrv, err := codec.NewStreamEncoder(structure.Call{
		Endpoint:   "cohere.conversation.cohere_chat.create",
		Streaming:  true,
		ResponseID: "coh-srv-1",
	})
	require.NoError(t, err)
	gwExt := &composite.StreamExt{ServerToolCall: &ext.ServerToolCall{
		ID: "srvtoolu_gw", Kind: ext.ServerToolCallKindWebSearch, ExecutedBy: ext.ServerToolCallExecutedByGateway,
		Input: json.RawMessage(`{"query":"cchp"}`),
	}}
	var srvFrames []structure.Frame
	for _, ev := range []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("srv_1"), ToolName: structure.Ptr("web_search"), ProviderExecuted: structure.Ptr(true)}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("srv_1"), Delta: structure.Ptr(`{"query":"secret"}`)}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("srvtoolu_gw"), ToolName: structure.Ptr("web_search")}, Ext: gwExt},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("srvtoolu_gw"), Delta: structure.Ptr(`{"query":"cchp"}`)}, Ext: gwExt},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: structure.Ptr("t0"), Delta: structure.Ptr("answer")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedToolCalls}, Usage: &v4.LanguageModelUsage{}}},
	} {
		fs, encErr := seSrv.Encode(ev)
		require.NoError(t, encErr)
		srvFrames = append(srvFrames, fs...)
	}
	var endReason string
	for _, f := range srvFrames {
		require.NotContains(t, []string{"tool-call-start", "tool-call-delta", "tool-call-end"}, f.Event)
		if f.Event == "message-end" {
			endReason = gjson.GetBytes(f.Data, "delta.finish_reason").String()
		}
	}
	require.Equal(t, "COMPLETE", endReason)
}
