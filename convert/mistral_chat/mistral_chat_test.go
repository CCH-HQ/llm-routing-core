// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mistralchat_test

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	mistralchat "github.com/CCH-HQ/llm-routing-core/convert/mistral_chat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var nineAlnum = regexp.MustCompile(`^[A-Za-z0-9]{9}$`)

func TestPropertyMistralToolCallIDsAreNineAlnumAndPaired(t *testing.T) {
	t.Parallel()
	codec, err := convert.NewDefault().Codec("mistral_chat")
	require.NoError(t, err)

	rapid.Check(t, func(rt *rapid.T) {
		nCalls := rapid.IntRange(1, 5).Draw(rt, "nCalls")
		assistantParts := make([]map[string]any, 0, nCalls)
		toolParts := make([]map[string]any, 0, nCalls)
		for i := range nCalls {
			origID := rapid.StringMatching(`[a-zA-Z0-9_-]{1,32}`).Draw(rt, "origID") + "_" + string(rune('a'+i))
			assistantParts = append(assistantParts, map[string]any{
				"type":       "tool-call",
				"toolCallId": origID,
				"toolName":   "lookup.fn",
				"input":      map[string]any{"k": i},
			})
			toolParts = append(toolParts, map[string]any{
				"type":       "tool-result",
				"toolCallId": origID,
				"toolName":   "lookup.fn",
				"output":     map[string]any{"type": "text", "value": "ok"},
			})
		}
		raw, err := json.Marshal(map[string]any{
			"temperature": 1.9,
			"topP":        0.0,
			"seed":        42,
			"prompt": []map[string]any{
				{"role": "user", "content": []map[string]any{{"type": "text", "text": "q"}}},
				{"role": "assistant", "content": assistantParts},
				{"role": "tool", "content": toolParts},
				{"role": "user", "content": []map[string]any{{"type": "text", "text": "follow up"}}},
			},
		})
		require.NoError(rt, err)
		req, err := composite.DecodeRequest(composite.KindLanguage, "mistral-large-latest", raw)
		require.NoError(rt, err)
		wire, _, err := codec.EncodeRequest(structure.Call{
			Endpoint:   "mistral.conversation.chat_completions.create",
			Model:      "mistral-large-latest",
			WriteModel: true,
		}, req)
		require.NoError(rt, err)

		doc := gjson.ParseBytes(wire.Bytes())
		require.InDelta(rt, 1.5, doc.Get("temperature").Float(), 1e-9)
		require.Greater(rt, doc.Get("top_p").Float(), 0.0)
		require.Equal(rt, int64(42), doc.Get("random_seed").Int())
		require.False(rt, doc.Get("seed").Exists())

		callIDs := make([]string, 0, nCalls)
		seen := map[string]bool{}
		for _, tc := range doc.Get("messages.1.tool_calls").Array() {
			id := tc.Get("id").String()
			require.Regexp(rt, nineAlnum, id)
			require.False(rt, seen[id])
			seen[id] = true
			callIDs = append(callIDs, id)
			require.Equal(rt, "lookup_fn", tc.Get("function.name").String())
		}
		msgs := doc.Get("messages").Array()
		for i := range nCalls {
			require.Equal(rt, callIDs[i], msgs[2+i].Get("tool_call_id").String())
		}

		for i := 1; i < len(msgs); i++ {
			require.False(rt, msgs[i-1].Get("role").String() == "tool" && msgs[i].Get("role").String() == "user")
		}
	})
}

func TestMistralThinkingChunksAndStreamDecoding(t *testing.T) {
	t.Parallel()
	codec, err := convert.NewDefault().Codec("mistral_chat")
	require.NoError(t, err)

	respJSON := []byte(`{
		"id": "cmpl-m1",
		"object": "chat.completion",
		"created": 1700000000,
		"model": "magistral-medium-latest",
		"choices": [{
			"index": 0,
			"finish_reason": "model_length",
			"message": {
				"role": "assistant",
				"content": [
					{"type": "thinking", "thinking": [{"type": "text", "text": "let me calculate"}], "signature": "sig-123"},
					{"type": "text", "text": "42"}
				]
			}
		}],
		"usage": {"prompt_tokens": 20, "completion_tokens": 10, "total_tokens": 30, "prompt_tokens_details": {"cached_tokens": 5}}
	}`)
	dec, _, err := codec.DecodeResponse(structure.Call{
		Endpoint: "mistral.conversation.chat_completions.create",
		Model:    "magistral-medium-latest",
	}, &structure.Wire{Body: respJSON, Header: http.Header{}})
	require.NoError(t, err)
	require.Equal(t, v4.LanguageModelFinishReasonUnifiedLength, dec.Language.FinishReason.Unified)
	require.Equal(t, int64(15), *dec.Language.Usage.InputTokens.NoCache)
	require.Equal(t, int64(5), *dec.Language.Usage.InputTokens.CacheRead)
	require.Len(t, dec.Language.Content, 2)
	require.Equal(t, "let me calculate", *dec.Language.Content[0].Text)
	require.Equal(t, "42", *dec.Language.Content[1].Text)

	sd, err := codec.NewStreamDecoder(structure.Call{
		Endpoint:  "mistral.conversation.chat_completions.create",
		Streaming: true,
	})
	require.NoError(t, err)
	frames := []string{
		`{"id":"cmpl-s1","model":"magistral-medium-latest","choices":[{"index":0,"delta":{"role":"assistant","content":[{"type":"thinking","thinking":[{"type":"text","text":"step A"}]}]}}]}`,
		`{"id":"cmpl-s1","choices":[{"index":0,"delta":{"content":"hello "}}]}`,
		`{"id":"cmpl-s1","choices":[{"index":0,"delta":{"content":"world"},"finish_reason":"stop"}],"usage":{"prompt_tokens":8,"completion_tokens":4,"total_tokens":12}}`,
		`[DONE]`,
	}
	var all []*composite.StreamEvent
	for _, f := range frames {
		parts, decErr := sd.Decode(structure.Frame{Data: []byte(f)})
		require.NoError(t, decErr)
		all = append(all, parts...)
	}
	tail, err := sd.Close()
	require.NoError(t, err)
	all = append(all, tail...)

	var gotReasoning, gotText string
	var fin *composite.StreamEvent
	for _, ev := range all {
		switch ev.Type {
		case v4.LanguageModelStreamPartTypeReasoningDelta:
			gotReasoning += structure.Deref(ev.Delta)
		case v4.LanguageModelStreamPartTypeTextDelta:
			gotText += structure.Deref(ev.Delta)
		case v4.LanguageModelStreamPartTypeFinish:
			fin = ev
		}
	}
	require.Equal(t, "step A", gotReasoning)
	require.Equal(t, "hello world", gotText)
	require.NotNil(t, fin)
	require.Equal(t, v4.LanguageModelFinishReasonUnifiedStop, fin.FinishReason.Unified)
	require.Equal(t, int64(8), *fin.LanguageModelStreamPart.Usage.InputTokens.Total)

	respCodec, err := convert.NewDefault().Codec("openai_responses")
	require.NoError(t, err)
	rawState, _ := json.Marshal(map[string]any{
		"prompt": []map[string]any{
			{"role": "user", "content": []map[string]any{{"type": "text", "text": "hi"}}},
		},
		"providerOptions": map[string]any{"openai": map[string]any{"previousResponseId": "resp_123"}},
	})
	creq, err := composite.DecodeRequest(composite.KindLanguage, "mistral-medium-latest", rawState)
	require.NoError(t, err)
	_, _, err = respCodec.EncodeRequest(structure.Call{
		Endpoint: "mistral.conversation.responses.create",
		Model:    "mistral-medium-latest",
	}, creq)
	var unsup *structure.UnsupportedError
	require.ErrorAs(t, err, &unsup)

	_, changed := mistralchat.NormalizeToolCallID("AbCd12345", nil)
	require.False(t, changed)
}

func TestMistralContentFilterSignatureStreamingAndDeterministicToolClose(t *testing.T) {
	t.Parallel()
	eng := convert.NewDefault()
	codec, err := eng.Codec("mistral_chat")
	require.NoError(t, err)
	anthCodec, err := eng.Codec("anthropic_messages")
	require.NoError(t, err)
	bedrockCodec, err := eng.Codec("bedrock_converse")
	require.NoError(t, err)

	// 1. BE-003: content_filter 在非流式 EncodeResponse 与流式 Finish 中均保留为 "content_filter"。
	resp := &composite.Response{
		Kind: composite.KindLanguage,
		Language: &composite.LanguageResponse{
			Content: []composite.Content{{LanguageModelContent: v4.LanguageModelContent{
				Type: v4.LanguageModelContentTypeText,
				Text: structure.Ptr("filtered"),
			}}},
			FinishReason: v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedContentFilter},
			Usage:        v4.LanguageModelUsage{},
		},
	}
	wireResp, _, err := codec.EncodeResponse(structure.Call{
		Endpoint: "mistral.conversation.chat_completions.create",
		Model:    "mistral-large-latest",
	}, resp)
	require.NoError(t, err)
	require.Equal(t, "content_filter", gjson.GetBytes(wireResp.Body, "choices.0.finish_reason").String())

	seFilter, err := codec.NewStreamEncoder(structure.Call{
		Endpoint:  "mistral.conversation.chat_completions.create",
		Model:     "mistral-large-latest",
		Streaming: true,
	})
	require.NoError(t, err)
	filterFrames, err := seFilter.Encode(&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{
		Type:         v4.LanguageModelStreamPartTypeFinish,
		FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedContentFilter},
		Usage:        &v4.LanguageModelUsage{},
	}})
	require.NoError(t, err)
	require.Len(t, filterFrames, 1)
	require.Equal(t, "content_filter", gjson.GetBytes(filterFrames[0].Data, "choices.0.finish_reason").String())

	// Only a Mistral signature on ReasoningEnd is eligible for the Mistral wire.
	for _, ns := range []string{"mistral", "anthropic", "bedrock", structure.BedrockClaudeSignatureNamespace} {
		se, err := codec.NewStreamEncoder(structure.Call{
			Endpoint:  "mistral.conversation.chat_completions.create",
			Model:     "magistral-medium-latest",
			Streaming: true,
		})
		require.NoError(t, err)
		var outFrames []structure.Frame
		for _, ev := range []*composite.StreamEvent{
			{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningStart, ID: structure.Ptr("r0")}},
			{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningDelta, ID: structure.Ptr("r0"), Delta: structure.Ptr("chain of thought")}},
			{LanguageModelStreamPart: v4.LanguageModelStreamPart{
				Type:             v4.LanguageModelStreamPartTypeReasoningEnd,
				ID:               structure.Ptr("r0"),
				ProviderMetadata: map[string]json.RawMessage{ns: json.RawMessage(`{"signature":"sig-end-` + ns + `"}`)},
			}},
		} {
			fs, encErr := se.Encode(ev)
			require.NoError(t, encErr)
			outFrames = append(outFrames, fs...)
		}
		var sigs []string
		for _, f := range outFrames {
			for _, item := range gjson.GetBytes(f.Data, "choices.0.delta.content").Array() {
				if s := item.Get("signature").String(); s != "" {
					sigs = append(sigs, s)
				}
			}
		}
		if ns == "mistral" {
			require.Equal(t, []string{"sig-end-" + ns}, sigs)
		} else {
			require.Empty(t, sigs)
		}
	}

	// Preserve the Mistral signature on native replay, without relabeling it as Claude.
	sdSig, err := codec.NewStreamDecoder(structure.Call{
		Endpoint:  "mistral.conversation.chat_completions.create",
		Streaming: true,
	})
	require.NoError(t, err)
	var decodedEvents []*composite.StreamEvent
	for _, f := range []string{
		`{"id":"cmpl-sig","model":"magistral-medium-latest","choices":[{"index":0,"delta":{"role":"assistant","content":[{"type":"thinking","thinking":[{"type":"text","text":"thought 1"}],"signature":"sig-m-1"}]}}]}`,
		`{"id":"cmpl-sig","choices":[{"index":0,"delta":{"content":"answer"},"finish_reason":"stop"}]}`,
		`[DONE]`,
	} {
		ps, decErr := sdSig.Decode(structure.Frame{Data: []byte(f)})
		require.NoError(t, decErr)
		decodedEvents = append(decodedEvents, ps...)
	}
	tailSig, err := sdSig.Close()
	require.NoError(t, err)
	decodedEvents = append(decodedEvents, tailSig...)

	anthEnc, err := anthCodec.NewStreamEncoder(structure.Call{
		Endpoint:  "anthropic.conversation.anthropic_messages.create",
		Model:     "claude-sonnet-4-5",
		Streaming: true,
	})
	require.NoError(t, err)
	var anthWire string
	for _, ev := range decodedEvents {
		fs, encErr := anthEnc.Encode(ev)
		require.NoError(t, encErr)
		for _, f := range fs {
			anthWire += string(f.Data) + "\n"
		}
	}
	require.NotContains(t, anthWire, `"signature":"sig-m-1"`)

	bedEnc, err := bedrockCodec.NewStreamEncoder(structure.Call{
		Endpoint:  "bedrock.conversation.converse_stream.invoke",
		Model:     "anthropic.claude-sonnet-4-5-v1:0",
		Streaming: true,
	})
	require.NoError(t, err)
	var bedFrames []structure.Frame
	for _, ev := range decodedEvents {
		fs, encErr := bedEnc.Encode(ev)
		require.NoError(t, encErr)
		bedFrames = append(bedFrames, fs...)
	}
	sawBedrockSig := false
	for _, f := range bedFrames {
		if strings.Contains(string(f.Data), "sig-m-1") {
			sawBedrockSig = true
		}
	}
	require.False(t, sawBedrockSig, "Bedrock Converse must not receive a Mistral thinking signature")

	misEnc, err := codec.NewStreamEncoder(structure.Call{
		Endpoint:  "mistral.conversation.chat_completions.create",
		Model:     "magistral-medium-latest",
		Streaming: true,
	})
	require.NoError(t, err)
	var misSigs []string
	for _, ev := range decodedEvents {
		fs, encErr := misEnc.Encode(ev)
		require.NoError(t, encErr)
		for _, f := range fs {
			for _, item := range gjson.GetBytes(f.Data, "choices.0.delta.content").Array() {
				if s := item.Get("signature").String(); s != "" {
					misSigs = append(misSigs, s)
				}
			}
		}
	}
	require.Equal(t, []string{"sig-m-1"}, misSigs, "Mistral -> Mistral must not emit duplicate signature chunks")

	// 4. GW-004: 稀疏 index 工具调用在截断流 Close() 时按升序确定性闭合,且 "null"/非 JSON 参数归一化为合法 JSON。
	for range 20 {
		sd, err := codec.NewStreamDecoder(structure.Call{
			Endpoint:  "mistral.conversation.chat_completions.create",
			Streaming: true,
		})
		require.NoError(t, err)
		_, err = sd.Decode(structure.Frame{Data: []byte(`{"id":"cmpl-tools","choices":[{"index":0,"delta":{"tool_calls":[` +
			`{"index":19,"id":"call00019","type":"function","function":{"name":"fn19","arguments":"{\"x\":"}},` +
			`{"index":7,"id":"call00007","type":"function","function":{"name":"fn7","arguments":"{\"x\":"}},` +
			`{"index":12,"id":"call00012","type":"function","function":{"name":"fn12","arguments":"{\"x\":"}},` +
			`{"index":0,"id":"call00000","type":"function","function":{"name":"fn0","arguments":"{\"x\":"}}` +
			`]}}]}`)})
		require.NoError(t, err)
		closed, err := sd.Close()
		require.NoError(t, err)
		var ids []string
		for _, ev := range closed {
			if ev.Type == v4.LanguageModelStreamPartTypeToolCall {
				require.True(t, ev.Interrupted)
				ids = append(ids, structure.Deref(ev.ToolCallID))
			}
		}
		require.Equal(t, []string{"call00000", "call00007", "call00012", "call00019"}, ids)
	}

	sdNorm, err := codec.NewStreamDecoder(structure.Call{
		Endpoint:  "mistral.conversation.chat_completions.create",
		Streaming: true,
	})
	require.NoError(t, err)
	for _, f := range []string{
		`{"id":"cmpl-norm","choices":[{"index":0,"delta":{"tool_calls":[` +
			`{"index":0,"id":"callnull1","type":"function","function":{"name":"fn_null","arguments":"null"}},` +
			`{"index":1,"id":"callraw01","type":"function","function":{"name":"fn_raw","arguments":"unquoted raw"}}` +
			`]},"finish_reason":"tool_calls"}]}`,
		`[DONE]`,
	} {
		_, decErr := sdNorm.Decode(structure.Frame{Data: []byte(f)})
		require.NoError(t, decErr)
	}
	normClosed, err := sdNorm.Close()
	require.NoError(t, err)
	var normInputs []string
	for _, ev := range normClosed {
		if ev.Type == v4.LanguageModelStreamPartTypeToolCall {
			require.False(t, ev.Interrupted)
			normInputs = append(normInputs, structure.Deref(ev.Input))
		}
	}
	require.Equal(t, []string{`{}`, `"unquoted raw"`}, normInputs)

	// 5. BE-049: 服务端执行工具与网关托管工具不会泄漏为客户端 tool_calls,未知工具 ID 的增量不会污染 index 0,
	//    且仅含服务端/托管工具时 FinishReason 从 tool_calls 降级为 stop。
	seSrv, err := codec.NewStreamEncoder(structure.Call{
		Endpoint:  "mistral.conversation.chat_completions.create",
		Model:     "mistral-large-latest",
		Streaming: true,
	})
	require.NoError(t, err)
	gwExt := &composite.StreamExt{ServerToolCall: &ext.ServerToolCall{
		ID:         "srvtoolu_gw",
		Kind:       ext.ServerToolCallKindWebSearch,
		ExecutedBy: ext.ServerToolCallExecutedByGateway,
		Input:      json.RawMessage(`{"query":"cchp"}`),
	}}
	var srvFrames []structure.Frame
	for _, ev := range []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("srvtoolu_up"), ToolName: structure.Ptr("web_search"), ProviderExecuted: structure.Ptr(true)}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("srvtoolu_up"), Delta: structure.Ptr(`{"query":"leaked"}`)}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("srvtoolu_gw"), ToolName: structure.Ptr("web_search")}, Ext: gwExt},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("srvtoolu_gw"), Delta: structure.Ptr(`{"query":"cchp"}`)}, Ext: gwExt},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: structure.Ptr("t0"), Delta: structure.Ptr("answer")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedToolCalls}}},
	} {
		fs, encErr := seSrv.Encode(ev)
		require.NoError(t, encErr)
		srvFrames = append(srvFrames, fs...)
	}
	var finishReasons []string
	for _, f := range srvFrames {
		if string(f.Data) == "[DONE]" {
			continue
		}
		require.False(t, gjson.GetBytes(f.Data, "choices.0.delta.tool_calls").Exists(), "unexpected client tool_calls frame: %s", f.Data)
		if fr := gjson.GetBytes(f.Data, "choices.0.finish_reason").String(); fr != "" {
			finishReasons = append(finishReasons, fr)
		}
	}
	require.Equal(t, []string{"stop"}, finishReasons)
}
