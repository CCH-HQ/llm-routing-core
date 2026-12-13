// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/bridge"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func TestMistralAndCohereBridgeBidirectional(t *testing.T) {
	t.Parallel()
	reg := bridge.NewRegistry()

	mistralRaw, ok := reg.Get("mistral")
	require.True(t, ok)
	mistralAdp, err := protocol.BindEndpoint(mistralRaw, "mistral.conversation.chat_completions.create")
	require.NoError(t, err)

	cohereRaw, ok := reg.Get("cohere")
	require.True(t, ok)
	cohereAdp, err := protocol.BindEndpoint(cohereRaw, "cohere.conversation.cohere_chat.create")
	require.NoError(t, err)

	anthRaw, ok := reg.Get("anthropic")
	require.True(t, ok)
	anthAdp, err := protocol.BindEndpoint(anthRaw, "anthropic.conversation.anthropic_messages.create")
	require.NoError(t, err)

	cohReqBody := []byte(`{
		"model": "command-a-03-2025",
		"messages": [
			{"role": "system", "content": "Be brief."},
			{"role": "user", "content": "Check stock for lamp"}
		],
		"tools": [{
			"type": "function",
			"function": {
				"name": "check_stock",
				"description": "Lookup stock",
				"parameters": {"type": "object", "properties": {"item": {"type": "string"}}}
			}
		}],
		"tool_choice": "REQUIRED",
		"thinking": {"type": "enabled", "token_budget": 1024}
	}`)
	creq, err := cohereAdp.DecodeRequest(cohReqBody, http.Header{})
	require.NoError(t, err)
	creq.Model = "magistral-medium-latest"

	mistralOutBody, err := mistralAdp.EncodeRequest(creq)
	require.NoError(t, err)
	require.Equal(t, "any", gjson.GetBytes(mistralOutBody, "tool_choice").String())
	require.Equal(t, "check_stock", gjson.GetBytes(mistralOutBody, "tools.0.function.name").String())

	mistralUpstreamResp := []byte(`{
		"id": "cmpl-bridge-1",
		"object": "chat.completion",
		"created": 1700000000,
		"model": "magistral-medium-latest",
		"choices": [{
			"index": 0,
			"finish_reason": "tool_calls",
			"message": {
				"role": "assistant",
				"content": [{"type": "thinking", "thinking": [{"type": "text", "text": "Checking warehouse"}], "signature": "sig-m"}],
				"tool_calls": [{"id": "AbCd12345", "type": "function", "function": {"name": "check_stock", "arguments": "{\"item\":\"lamp\"}"}}]
			}
		}],
		"usage": {"prompt_tokens": 15, "completion_tokens": 9, "total_tokens": 24}
	}`)
	cresp, err := mistralAdp.DecodeResponse(mistralUpstreamResp, http.Header{})
	require.NoError(t, err)

	cohereClientResp, err := cohereAdp.EncodeResponse(cresp)
	require.NoError(t, err)
	require.Equal(t, "TOOL_CALL", gjson.GetBytes(cohereClientResp, "finish_reason").String())
	require.Equal(t, "Checking warehouse", gjson.GetBytes(cohereClientResp, "message.content.0.thinking").String())
	require.Equal(t, "check_stock", gjson.GetBytes(cohereClientResp, "message.tool_calls.0.function.name").String())

	anthReqBody := []byte(`{
		"model": "claude-sonnet-4-5",
		"max_tokens": 256,
		"temperature": 1.8,
		"messages": [
			{"role": "user", "content": "Lookup weather"},
			{"role": "assistant", "content": [
				{"type": "text", "text": "Calling weather tool"},
				{"type": "tool_use", "id": "toolu_01VeryLongAnthropicToolIdentifier", "name": "weather", "input": {"city": "Paris"}}
			]},
			{"role": "user", "content": [
				{"type": "tool_result", "tool_use_id": "toolu_01VeryLongAnthropicToolIdentifier", "content": "Sunny 22C"},
				{"type": "text", "text": "Summarize it"}
			]}
		]
	}`)
	areq, err := anthAdp.DecodeRequest(anthReqBody, http.Header{})
	require.NoError(t, err)

	cohOut, err := cohereAdp.EncodeRequest(areq)
	require.NoError(t, err)
	require.InDelta(t, 1.0, gjson.GetBytes(cohOut, "temperature").Float(), 1e-9)
	require.Equal(t, "Calling weather tool", gjson.GetBytes(cohOut, "messages.1.tool_plan").String())
	require.False(t, gjson.GetBytes(cohOut, "messages.1.content").Exists())

	misOut, err := mistralAdp.EncodeRequest(areq)
	require.NoError(t, err)
	require.InDelta(t, 1.5, gjson.GetBytes(misOut, "temperature").Float(), 1e-9)
	rewrittenID := gjson.GetBytes(misOut, "messages.1.tool_calls.0.id").String()
	require.Len(t, rewrittenID, 9)
	require.Equal(t, rewrittenID, gjson.GetBytes(misOut, "messages.2.tool_call_id").String())
}
