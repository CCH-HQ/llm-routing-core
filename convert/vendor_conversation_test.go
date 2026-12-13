// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	anthropicmessages "github.com/CCH-HQ/llm-routing-core/convert/anthropic_messages"
	openaichat "github.com/CCH-HQ/llm-routing-core/convert/openai_chat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func mustCompositeReq(t *testing.T, raw string) *composite.Request {
	t.Helper()
	req, err := composite.DecodeRequest(composite.KindLanguage, "test-model", []byte(raw))
	require.NoError(t, err)
	return req
}

func TestXAIResponsesReasoningMergeCitationDedupAndToolChoiceOmission(t *testing.T) {
	t.Parallel()
	reg := convert.Default()
	xaiCodec, err := reg.Codec("xai_responses")
	require.NoError(t, err)

	// 1. toolChoice without tools is omitted on xai.conversation.responses.create (CONV-179 /  4a)
	// and duplicate-itemId reasoning blocks merge into a single reasoning item (#57 4b).
	canonRaw := `{
		"prompt": [
			{"role": "user", "content": [{"type": "text", "text": "hi"}]},
			{"role": "assistant", "content": [
				{"type": "reasoning", "text": "part-1", "providerOptions": {"xai": {"itemId": "rs_dup"}}},
				{"type": "reasoning", "text": "part-2", "providerOptions": {"xai": {"itemId": "rs_dup", "reasoningEncryptedContent": "enc_blob"}}},
				{"type": "text", "text": "answer", "providerOptions": {"xai": {"itemId": "msg_1"}}}
			]}
		],
		"toolChoice": {"type": "auto"}
	}`
	wire, _, err := xaiCodec.EncodeRequest(structure.Call{
		Model:    "grok-4",
		Endpoint: "xai.conversation.responses.create",
	}, mustCompositeReq(t, canonRaw))
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(wire.Body, "tool_choice").Exists(), string(wire.Body))

	reasoningItems := 0
	for _, it := range gjson.GetBytes(wire.Body, "input").Array() {
		if it.Get("type").String() == "reasoning" {
			reasoningItems++
			require.Equal(t, "rs_dup", it.Get("id").String())
			require.Equal(t, "enc_blob", it.Get("encrypted_content").String())
			require.Len(t, it.Get("summary").Array(), 2)
		}
	}
	require.Equal(t, 1, reasoningItems, "duplicate itemId reasoning parts must merge into one item: %s", string(wire.Body))

	// 2. Stream citation triple-emission deduplicated across annotation.added, output_text.done, output_item.done (#57 4c).
	dec, err := xaiCodec.NewStreamDecoder(structure.Call{Model: "grok-4", Endpoint: "xai.conversation.responses.create"})
	require.NoError(t, err)
	frames := []string{
		`{"type":"response.created","response":{"id":"resp_1","model":"grok-4"}}`,
		`{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"delta":"Hello"}`,
		`{"type":"response.output_text.annotation.added","item_id":"msg_1","output_index":0,"annotation":{"type":"url_citation","start_index":0,"end_index":5,"url":"https://x.ai/docs","title":"xAI Docs"}}`,
		`{"type":"response.output_text.done","item_id":"msg_1","output_index":0,"annotations":[{"type":"url_citation","start_index":0,"end_index":5,"url":"https://x.ai/docs","title":"xAI Docs"}]}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"id":"msg_1","type":"message","content":[{"type":"output_text","text":"Hello","annotations":[{"type":"url_citation","start_index":0,"end_index":5,"url":"https://x.ai/docs","title":"xAI Docs"}]}]}}`,
		`{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[{"id":"msg_1","type":"message","content":[{"type":"output_text","text":"Hello","annotations":[{"type":"url_citation","start_index":0,"end_index":5,"url":"https://x.ai/docs","title":"xAI Docs"}]}]}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`,
	}
	sources := 0
	for _, f := range frames {
		evs, decErr := dec.Decode(structure.Frame{Data: []byte(f)})
		require.NoError(t, decErr)
		for _, ev := range evs {
			if ev.Type == v4.LanguageModelStreamPartTypeSource {
				sources++
			}
		}
	}
	tailEvs, err := dec.Close()
	require.NoError(t, err)
	for _, ev := range tailEvs {
		if ev.Type == v4.LanguageModelStreamPartTypeSource {
			sources++
		}
	}
	require.Equal(t, 1, sources, "same citation span across 3 SSE events must emit 1 Source event")
}

func TestOpenAIChatXAILimitsCacheMarkerAndInfiniAIThinking(t *testing.T) {
	t.Parallel()
	reg := convert.Default()
	chatCodec, err := reg.Codec("openai_chat")
	require.NoError(t, err)
	anthCodec, err := reg.Codec("anthropic_messages")
	require.NoError(t, err)

	// 1. xAI Chat rejects hosted web_search_options (CONV-169) and inline PDF file_data (CONV-170),
	// while encoding URL PDF as file.url and omitting tool_choice without tools (CONV-179).
	_, _, err = chatCodec.EncodeRequest(structure.Call{
		Model:    "grok-4",
		Endpoint: "xai.conversation.chat_completions.create",
	}, mustCompositeReq(t, `{"prompt":[{"role":"user","content":[{"type":"text","text":"search"}]}],"tools":[{"type":"provider","id":"openai.web_search","name":"web_search"}]}`))
	var unsup *structure.UnsupportedError
	require.ErrorAs(t, err, &unsup)

	wire, _, err := chatCodec.EncodeRequest(structure.Call{
		Model:    "grok-4",
		Endpoint: "xai.conversation.chat_completions.create",
	}, mustCompositeReq(t, `{
		"prompt":[{"role":"user","content":[
			{"type":"text","text":"read"},
			{"type":"file","mediaType":"application/pdf","filename":"doc.pdf","data":{"type":"url","url":"https://example.com/doc.pdf"}}
		]}],
		"toolChoice":{"type":"auto"}
	}`))
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(wire.Body, "tool_choice").Exists(), string(wire.Body))
	require.Equal(t, "https://example.com/doc.pdf", gjson.GetBytes(wire.Body, "messages.0.content.1.file.url").String(), string(wire.Body))
	require.False(t, openaichat.FitsEndpoint("xai.conversation.chat_completions.create", []byte(`{"model":"grok-4","tool_choice":"auto","messages":[{"role":"user","content":"hi"}]}`)))

	// 2. CLI-288: OpenCode/Cline cache_control-only text part attaches cacheControl without emitting empty text block.
	decoded, _, err := chatCodec.DecodeRequest(structure.Call{Model: "claude-sonnet-4-6"}, &structure.Wire{
		Body: []byte(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":[{"type":"text","text":"hello"},{"type":"text","cache_control":{"type":"ephemeral"}}]}]}`),
	})
	require.NoError(t, err)
	anthWire, _, err := anthCodec.EncodeRequest(structure.Call{
		Model:    "claude-sonnet-4-6",
		Endpoint: "anthropic.conversation.anthropic_messages.create",
	}, decoded)
	require.NoError(t, err)
	require.Len(t, gjson.GetBytes(anthWire.Body, "messages.0.content").Array(), 1, string(anthWire.Body))
	require.Equal(t, "hello", gjson.GetBytes(anthWire.Body, "messages.0.content.0.text").String())
	require.Equal(t, "ephemeral", gjson.GetBytes(anthWire.Body, "messages.0.content.0.cache_control.type").String())

	// 3.  item 3: Infini-AI per-family thinking rules.
	infWire, _, err := chatCodec.EncodeRequest(structure.Call{
		Model:    "glm-5.3",
		Endpoint: "infiniai.conversation.chat_completions.create",
	}, mustCompositeReq(t, `{"prompt":[{"role":"user","content":[{"type":"text","text":"hi"}]}],"reasoning":"none"}`))
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(infWire.Body, "reasoning_effort").Exists(), string(infWire.Body))
	require.False(t, gjson.GetBytes(infWire.Body, "thinking").Exists(), string(infWire.Body))

	infQwen, _, err := chatCodec.EncodeRequest(structure.Call{
		Model:    "qwen3.8-max",
		Endpoint: "infiniai.conversation.chat_completions.create",
	}, mustCompositeReq(t, `{"prompt":[{"role":"user","content":[{"type":"text","text":"hi"}]}],"reasoning":"high","ext":{"ReasoningConfig":{"budgetTokens":2048}}}`))
	require.NoError(t, err)
	require.EqualValues(t, 2048, gjson.GetBytes(infQwen.Body, "thinking_budget").Int())
	require.False(t, gjson.GetBytes(infQwen.Body, "reasoning_effort").Exists(), string(infQwen.Body))
}

func TestAnthropicMessagesVendorGapsAndCountTokensVertex(t *testing.T) {
	t.Parallel()
	reg := convert.Default()
	anthCodec, err := reg.Codec("anthropic_messages")
	require.NoError(t, err)
	ctCodec, err := reg.Codec("anthropic_count_tokens")
	require.NoError(t, err)

	// 1. Round-trip mcp_tool_use, compaction, document context/citations, tool_result array is_error,
	// input_examples, _toolset name omission, and thinking.display on enabled.
	wireIn := `{
		"model": "claude-sonnet-4-6",
		"max_tokens": 1024,
		"thinking": {"type": "enabled", "budget_tokens": 2048, "display": "summarized"},
		"tools": [
			{
				"name": "calc",
				"description": "calculator",
				"input_schema": {"type": "object", "properties": {"x": {"type": "number"}}},
				"input_examples": [{"x": 42}]
			},
			{
				"type": "mcp_toolset",
				"mcp_server_name": "docs_srv",
				"cache_control": {"type": "ephemeral"}
			}
		],
		"messages": [
			{
				"role": "user",
				"content": [{
					"type": "document",
					"title": "spec.pdf",
					"context": "reference spec",
					"citations": {"enabled": true},
					"source": {"type": "url", "url": "https://example.com/spec.pdf"}
				}]
			},
			{
				"role": "assistant",
				"content": [
					{"type": "compaction", "content": "summary text", "signature": "sig_comp"},
					{"type": "mcp_tool_use", "id": "mcptoolu_1", "name": "lookup", "server_name": "docs_srv", "input": {"q": "v"}}
				]
			},
			{
				"role": "user",
				"content": [{
					"type": "tool_result",
					"tool_use_id": "toolu_err",
					"is_error": true,
					"content": [
						{"type": "text", "text": "failed screenshot"},
						{"type": "image", "source": {"type": "url", "url": "https://example.com/err.png"}}
					]
				}]
			}
		]
	}`
	canon, _, err := anthCodec.DecodeRequest(structure.Call{Model: "claude-sonnet-4-6"}, &structure.Wire{Body: []byte(wireIn)})
	require.NoError(t, err)

	wireOut, _, err := anthCodec.EncodeRequest(structure.Call{
		Model:    "claude-sonnet-4-6",
		Endpoint: "anthropic.conversation.anthropic_messages.create",
	}, canon)
	require.NoError(t, err)
	require.Equal(t, "summarized", gjson.GetBytes(wireOut.Body, "thinking.display").String(), string(wireOut.Body))
	require.EqualValues(t, 42, gjson.GetBytes(wireOut.Body, "tools.0.input_examples.0.x").Int(), string(wireOut.Body))
	require.Contains(t, wireOut.Header.Get("anthropic-beta"), "advanced-tool-use-2025-11-20")
	require.False(t, gjson.GetBytes(wireOut.Body, "tools.1.name").Exists(), string(wireOut.Body))
	require.Equal(t, "ephemeral", gjson.GetBytes(wireOut.Body, "tools.1.cache_control.type").String(), string(wireOut.Body))
	require.Equal(t, "reference spec", gjson.GetBytes(wireOut.Body, "messages.0.content.0.context").String(), string(wireOut.Body))
	require.True(t, gjson.GetBytes(wireOut.Body, "messages.0.content.0.citations.enabled").Bool(), string(wireOut.Body))
	require.Equal(t, "compaction", gjson.GetBytes(wireOut.Body, "messages.1.content.0.type").String(), string(wireOut.Body))
	require.Equal(t, "sig_comp", gjson.GetBytes(wireOut.Body, "messages.1.content.0.signature").String(), string(wireOut.Body))
	require.Equal(t, "mcp_tool_use", gjson.GetBytes(wireOut.Body, "messages.1.content.1.type").String(), string(wireOut.Body))
	require.Equal(t, "docs_srv", gjson.GetBytes(wireOut.Body, "messages.1.content.1.server_name").String(), string(wireOut.Body))
	require.True(t, gjson.GetBytes(wireOut.Body, "messages.2.content.0.is_error").Bool(), string(wireOut.Body))

	// 2. xAI Anthropic Messages sanitizes input_schema.required:null->[] and DeepSeek Messages folds mid-turn system (#57 2, 4d).
	require.False(t, anthropicmessages.FitsEndpoint("xai.conversation.anthropic_messages.create", []byte(`{"model":"grok-4","max_tokens":64,"messages":[{"role":"user","content":"hi"}],"tools":[{"name":"fn","description":"d","input_schema":{"type":"object","properties":{},"required":null}}]}`)))
	dsOut, _, err := anthCodec.EncodeRequest(structure.Call{
		Model:    "deepseek-chat",
		Endpoint: "deepseek.conversation.anthropic_messages.create",
	}, mustCompositeReq(t, `{
		"prompt": [
			{"role": "system", "content": "init sys"},
			{"role": "user", "content": [{"type": "text", "text": "u1"}]},
			{"role": "system", "content": "mid sys"},
			{"role": "user", "content": [{"type": "text", "text": "u2"}]}
		]
	}`))
	require.NoError(t, err)
	require.Len(t, gjson.GetBytes(dsOut.Body, "system").Array(), 2, string(dsOut.Body))
	for _, m := range gjson.GetBytes(dsOut.Body, "messages").Array() {
		require.NotEqual(t, "system", m.Get("role").String(), string(dsOut.Body))
	}

	// 3. Vertex Anthropic CountTokens FitsEndpoint & beta filtering (#57 1).
	require.False(t, anthropicmessages.FitsEndpoint(anthropicmessages.VertexAnthropicCountTokensEndpoint, []byte(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":"hi"}]}`)))
	require.True(t, anthropicmessages.FitsEndpoint(anthropicmessages.VertexAnthropicCountTokensEndpoint, []byte(`{"anthropic_version":"vertex-2023-10-16","model":"claude-sonnet-4-6","messages":[{"role":"user","content":"hi"}]}`)))

	hdr := http.Header{}
	hdr.Set("Anthropic-Beta", "token-counting-2024-11-01,interleaved-thinking-2025-05-14,effort-2025-11-24")
	ctCanon, _, err := ctCodec.DecodeRequest(structure.Call{Model: "claude-sonnet-4-6@default"}, &structure.Wire{
		Body:   []byte(`{"model":"claude-sonnet-4-6@default","messages":[{"role":"user","content":"hello"}]}`),
		Header: hdr,
	})
	require.NoError(t, err)
	ctWire, _, err := ctCodec.EncodeRequest(structure.Call{
		Model:    "claude-sonnet-4-6@default",
		Endpoint: anthropicmessages.VertexAnthropicCountTokensEndpoint,
	}, ctCanon)
	require.NoError(t, err)
	require.Equal(t, "vertex-2023-10-16", gjson.GetBytes(ctWire.Body, "anthropic_version").String())
	require.Equal(t, "claude-sonnet-4-6", gjson.GetBytes(ctWire.Body, "model").String())
	kept := anthropicmessages.FilterEndpointBetas(anthropicmessages.VertexAnthropicCountTokensEndpoint, []string{"token-counting-2024-11-01", "interleaved-thinking-2025-05-14", "effort-2025-11-24"})
	require.Equal(t, []string{"interleaved-thinking-2025-05-14"}, kept)
}
