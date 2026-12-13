// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	openaichat "github.com/CCH-HQ/llm-routing-core/convert/openai_chat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func encodeChatRequest(t testing.TB, endpoint, model string, doc map[string]any) ([]byte, []structure.Warning, error) {
	t.Helper()
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	req, err := composite.DecodeRequest(composite.KindLanguage, model, raw)
	require.NoError(t, err)
	codec, err := convert.NewDefault().Codec("openai_chat")
	require.NoError(t, err)
	w, warnings, err := codec.EncodeRequest(structure.Call{
		Endpoint:   endpoint,
		Model:      model,
		WriteModel: true,
	}, req)
	if err != nil {
		return nil, nil, err
	}
	return w.Bytes(), warnings, nil
}

func TestPerplexitySonarAlternatingRolesAndToolRejection(t *testing.T) {
	t.Parallel()

	_, _, err := encodeChatRequest(t, "perplexity.conversation.chat_completions.create", "sonar-pro", map[string]any{
		"prompt": []map[string]any{
			{"role": "user", "content": []map[string]any{{"type": "text", "text": "weather"}}},
		},
		"tools": []map[string]any{
			{"type": "function", "name": "get_weather", "inputSchema": map[string]any{"type": "object"}},
		},
	})
	var unsup *structure.UnsupportedError
	require.ErrorAs(t, err, &unsup)
	require.Equal(t, "tools", unsup.Field)

	wire, warnings, err := encodeChatRequest(t, "perplexity.conversation.chat_completions.create~sonar", "o3", map[string]any{
		"maxOutputTokens": 512,
		"responseFormat":  map[string]any{"type": "json"},
		"prompt": []map[string]any{
			{"role": "system", "content": "rule 1"},
			{"role": "assistant", "content": []map[string]any{{"type": "text", "text": "hello"}}},
			{"role": "user", "content": []map[string]any{{"type": "text", "text": "part A"}}},
			{"role": "user", "content": []map[string]any{{"type": "text", "text": "part B"}}},
			{"role": "system", "content": "rule 2"},
			{"role": "assistant", "content": []map[string]any{{"type": "text", "text": "answer 1"}}},
		},
		"providerOptions": map[string]any{
			"openai": map[string]any{"store": true, "parallelToolCalls": true, "serviceTier": "auto"},
		},
	})
	require.NoError(t, err)
	require.NotEmpty(t, warnings)

	parsed := gjson.ParseBytes(wire)
	require.Equal(t, int64(512), parsed.Get("max_tokens").Int())
	require.False(t, parsed.Get("max_completion_tokens").Exists())
	require.False(t, parsed.Get("store").Exists())
	require.False(t, parsed.Get("parallel_tool_calls").Exists())
	require.False(t, parsed.Get("service_tier").Exists())
	require.Equal(t, "json_schema", parsed.Get("response_format.type").String())

	msgs := parsed.Get("messages").Array()
	require.GreaterOrEqual(t, len(msgs), 4)
	require.Equal(t, "system", msgs[0].Get("role").String())
	require.Contains(t, msgs[0].Get("content").String(), "rule 1")
	require.Contains(t, msgs[0].Get("content").String(), "rule 2")
	for i := 1; i < len(msgs); i++ {
		wantRole := "user"
		if (i-1)%2 == 1 {
			wantRole = "assistant"
		}
		require.Equal(t, wantRole, msgs[i].Get("role").String(), "message %d must alternate", i)
	}
	require.Equal(t, "user", msgs[len(msgs)-1].Get("role").String())
}

func TestPropertyPerplexityMessagesAlwaysAlternate(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(rt, "n")
		prompt := make([]map[string]any, 0, n)
		for range n {
			role := rapid.SampledFrom([]string{"system", "user", "assistant"}).Draw(rt, "role")
			txt := rapid.StringMatching(`[a-z]{1,8}`).Draw(rt, "text")
			if role == "system" {
				prompt = append(prompt, map[string]any{"role": "system", "content": txt})
			} else {
				prompt = append(prompt, map[string]any{
					"role":    role,
					"content": []map[string]any{{"type": "text", "text": txt}},
				})
			}
		}
		wire, _, err := encodeChatRequest(t, "perplexity.conversation.chat_completions.create", "sonar", map[string]any{
			"prompt": prompt,
		})
		require.NoError(rt, err)
		msgs := gjson.GetBytes(wire, "messages").Array()
		require.NotEmpty(rt, msgs)
		idx := 0
		if msgs[0].Get("role").String() == "system" {
			idx = 1
		}
		require.Less(rt, idx, len(msgs))
		for j := idx; j < len(msgs); j++ {
			want := "user"
			if (j-idx)%2 == 1 {
				want = "assistant"
			}
			require.Equal(rt, want, msgs[j].Get("role").String())
		}
		require.Equal(rt, "user", msgs[len(msgs)-1].Get("role").String())
	})
}

func TestCerebrasAndGroqEndpointLimits(t *testing.T) {
	t.Parallel()

	wire, _, err := encodeChatRequest(t, "cerebras.conversation.chat_completions.create", "zai-glm-5.3-flash", map[string]any{
		"prompt": []map[string]any{
			{"role": "system", "content": "be concise"},
			{"role": "user", "content": []map[string]any{{"type": "text", "text": "hi"}}},
			{"role": "assistant", "content": []map[string]any{
				{"type": "reasoning", "text": "step 1"},
				{"type": "text", "text": "hello"},
			}},
			{"role": "user", "content": []map[string]any{{"type": "text", "text": "next"}}},
		},
		"reasoning": "xhigh",
		"providerOptions": map[string]any{
			"openai": map[string]any{"store": true, "forceReasoning": true, "serviceTier": "scale"},
		},
	})
	require.NoError(t, err)
	parsed := gjson.ParseBytes(wire)
	require.Equal(t, "system", parsed.Get("messages.0.role").String())
	require.Equal(t, "step 1", parsed.Get("messages.2.reasoning").String())
	require.False(t, parsed.Get("messages.2.reasoning_content").Exists())
	require.Equal(t, "max", parsed.Get("reasoning_effort").String())
	require.False(t, parsed.Get("store").Exists())
	require.False(t, parsed.Get("service_tier").Exists())

	_, _, err = encodeChatRequest(t, "cerebras.conversation.chat_completions.create", "kimi-k3", map[string]any{
		"prompt": []map[string]any{
			{"role": "user", "content": []map[string]any{
				{"type": "file", "mediaType": "image/png", "data": map[string]any{"type": "url", "url": "https://example.com/a.png"}},
			}},
		},
	})
	var unsup *structure.UnsupportedError
	require.True(t, errors.As(err, &unsup) && unsup.Field == "image_url")

	groqWire, _, err := encodeChatRequest(t, "groq.conversation.chat_completions.create", "llama-3.3-70b-versatile", map[string]any{
		"maxOutputTokens": 256,
		"prompt": []map[string]any{
			{"role": "user", "content": []map[string]any{{"type": "text", "text": "hi"}}},
		},
		"providerOptions": map[string]any{
			"openai": map[string]any{"serviceTier": "default", "logprobs": true, "store": true},
		},
	})
	require.NoError(t, err)
	gp := gjson.ParseBytes(groqWire)
	require.Equal(t, int64(256), gp.Get("max_completion_tokens").Int())
	require.False(t, gp.Get("max_tokens").Exists())
	require.Equal(t, "on_demand", gp.Get("service_tier").String())
	require.False(t, gp.Get("logprobs").Exists())
	require.False(t, gp.Get("store").Exists())
}

func TestTogetherOpenRouterAndVLLMEndpointLimits(t *testing.T) {
	t.Parallel()

	tWire, _, err := encodeChatRequest(t, "together.conversation.chat_completions.create", "deepseek-ai/DeepSeek-V3", map[string]any{
		"maxOutputTokens": 128,
		"reasoning":       "none",
		"prompt": []map[string]any{
			{"role": "user", "content": []map[string]any{{"type": "text", "text": "hi"}}},
		},
		"providerOptions": map[string]any{
			"openai": map[string]any{"forceReasoning": true, "logprobs": 5},
		},
	})
	require.NoError(t, err)
	tp := gjson.ParseBytes(tWire)
	require.Equal(t, int64(128), tp.Get("max_tokens").Int())
	require.False(t, tp.Get("max_completion_tokens").Exists())
	require.Equal(t, int64(5), tp.Get("logprobs").Int())
	require.False(t, tp.Get("top_logprobs").Exists())
	require.Equal(t, false, tp.Get("reasoning.enabled").Bool())

	details := []map[string]any{{"type": "reasoning.encrypted", "id": "rd_1", "data": "enc_xyz"}}
	orWire, _, err := encodeChatRequest(t, "openrouter.conversation.chat_completions.create", "anthropic/claude-sonnet-4-5", map[string]any{
		"prompt": []map[string]any{
			{"role": "user", "content": []map[string]any{{"type": "text", "text": "q1"}}},
			{"role": "assistant", "content": []map[string]any{
				{
					"type": "reasoning", "text": "thought",
					"providerOptions": map[string]any{"openai": map[string]any{"reasoningDetails": details}},
				},
				{"type": "text", "text": "a1"},
			}},
			{"role": "user", "content": []map[string]any{{"type": "text", "text": "q2"}}},
		},
	})
	require.NoError(t, err)
	orp := gjson.ParseBytes(orWire)
	require.Equal(t, "enc_xyz", orp.Get("messages.1.reasoning_details.0.data").String())
	require.Equal(t, "thought", orp.Get("messages.1.reasoning").String())
	require.False(t, orp.Get("messages.1.reasoning_content").Exists())

	require.False(t, openaichat.FitsEndpoint("perplexity.conversation.chat_completions.create", []byte(`{"model":"sonar","messages":[{"role":"user","content":"a"},{"role":"user","content":"b"}]}`)))
	require.True(t, openaichat.FitsEndpoint("perplexity.conversation.chat_completions.create", []byte(`{"model":"sonar","messages":[{"role":"system","content":"s"},{"role":"user","content":"a"}]}`)))
	require.False(t, openaichat.FitsEndpoint("cerebras.conversation.chat_completions.create", []byte(`{"model":"kimi-k3","store":true,"messages":[{"role":"user","content":"a"}]}`)))
}

func TestPerplexityCitationsInlineThinkAndOpenRouterErrors(t *testing.T) {
	t.Parallel()
	codec, err := convert.NewDefault().Codec("openai_chat")
	require.NoError(t, err)

	pplxResp := []byte(`{
		"id": "pplx-1",
		"object": "chat.completion",
		"created": 1700000000,
		"model": "sonar-reasoning-pro",
		"citations": ["https://a.example/doc", "https://b.example/extra"],
		"search_results": [
			{"title": "Doc A", "url": "https://a.example/doc", "date": "2026-05-01", "snippet": "alpha"}
		],
		"choices": [{
			"index": 0,
			"finish_reason": "stop",
			"message": {"role": "assistant", "content": "<think>checking sources</think>\n{\"answer\":42}"}
		}],
		"usage": {"prompt_tokens": 12, "completion_tokens": 20, "total_tokens": 32, "citation_tokens": 50, "num_search_queries": 2}
	}`)
	dec, _, err := codec.DecodeResponse(structure.Call{
		Endpoint: "perplexity.conversation.chat_completions.create",
		Model:    "sonar-reasoning-pro",
	}, &structure.Wire{Body: pplxResp, Header: http.Header{}})
	require.NoError(t, err)
	require.NotNil(t, dec.Language)
	content := dec.Language.Content
	require.Len(t, content, 4) // reasoning + text + 2 deduplicated sources
	require.Equal(t, v4.LanguageModelContentTypeReasoning, content[0].Type)
	require.Equal(t, "checking sources", *content[0].Text)
	require.Equal(t, v4.LanguageModelContentTypeText, content[1].Type)
	require.Equal(t, `{"answer":42}`, *content[1].Text)
	require.NotNil(t, content[1].Ext)
	require.Len(t, content[1].Ext.Citation, 2)
	require.Equal(t, "Doc A", *content[1].Ext.Citation[0].Title)
	require.Contains(t, string(content[1].Ext.Citation[0].Native), `"alpha"`)
	require.Equal(t, "50", gjson.GetBytes(dec.Language.ProviderMetadata["openai"], "citationTokens").Raw)

	_, _, err = codec.DecodeResponse(
		structure.Call{Endpoint: "openrouter.conversation.chat_completions.create"},
		&structure.Wire{Body: []byte(`{"error":{"message":"Provider returned rate limit","code":429}}`)},
	)
	require.ErrorContains(t, err, "Provider returned rate limit")

	require.Equal(t, v4.LanguageModelFinishReasonUnifiedStop, openaichat.MapFinishReason("eos"))
	require.Equal(t, v4.LanguageModelFinishReasonUnifiedLength, openaichat.MapFinishReason("model_length"))
	require.Equal(t, v4.LanguageModelFinishReasonUnifiedError, openaichat.MapFinishReason("error"))
}
