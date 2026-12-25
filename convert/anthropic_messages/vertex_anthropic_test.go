// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	anthropicmessages "github.com/CCH-HQ/llm-routing-core/convert/anthropic_messages"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestVertexAnthropicPartnerEnvelopeAndLimits(t *testing.T) {
	t.Parallel()
	rt := convert.Default()
	msgCodec, err := rt.Codec("anthropic_messages")
	if err != nil {
		t.Fatalf("Codec(anthropic_messages): %v", err)
	}
	countCodec, err := rt.Codec("anthropic_count_tokens")
	if err != nil {
		t.Fatalf("Codec(anthropic_count_tokens): %v", err)
	}
	chatCodec, err := rt.Codec("openai_chat")
	if err != nil {
		t.Fatalf("Codec(openai_chat): %v", err)
	}

	t.Run("model_id_normalization", func(t *testing.T) {
		cases := []struct {
			in          string
			countTokens bool
			want        string
		}{
			{"claude-3-5-sonnet-20241022", false, "claude-3-5-sonnet@20241022"},
			{"claude-3-7-sonnet-20250219", false, "claude-3-7-sonnet@20250219"},
			{"claude-haiku-4-5-20251001", false, "claude-haiku-4-5@20251001"},
			{"claude-sonnet-4-6-20260217", false, "claude-sonnet-4-6@20260217"},
			{"claude-opus-4-7-20260401", false, "claude-opus-4-7@20260401"},
			{"claude-sonnet-5-20260801", false, "claude-sonnet-5@20260801"},
			{"claude-opus-5-5-20261201", false, "claude-opus-5-5@20261201"},
			{"claude-sonnet-4-6", false, "claude-sonnet-4-6"},
			{"claude-sonnet-5", false, "claude-sonnet-5"},
			{"claude-sonnet-4-6@default", true, "claude-sonnet-4-6"},
			{"claude-haiku-4-5@20251001", true, "claude-haiku-4-5-20251001"},
			{"claude-opus-4-7@20260401", true, "claude-opus-4-7-20260401"},
		}
		for _, tc := range cases {
			if got := anthropicmessages.NormalizeVertexClaudeModelID(tc.in, tc.countTokens); got != tc.want {
				t.Fatalf("NormalizeVertexClaudeModelID(%q, %v) = %q, want %q", tc.in, tc.countTokens, got, tc.want)
			}
		}
	})

	t.Run("rawPredict_and_streamRawPredict_envelope_and_labels", func(t *testing.T) {
		strictTrue := true
		req := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "claude-sonnet-4-6",
			Language: &composite.LanguageRequest{
				LanguageModelCallOptions: v4.LanguageModelCallOptions{
					MaxOutputTokens: structure.Ptr(int64(256)),
					Headers: map[string]string{
						"anthropic-version": "2023-06-01",
						"anthropic-beta":    "prompt-caching-2024-07-31,effort-2025-11-24,structured-outputs-2025-11-13",
					},
					ProviderOptions: map[string]json.RawMessage{
						"googleVertex": json.RawMessage(`{"labels":{"team":"research","component":"frontend","BadKey":"x"}}`),
					},
					Tools: func() []v4.LanguageModelCallOptionsTools {
						var schema v4.JSONSchema7
						_ = json.Unmarshal([]byte(`{"type":"object","properties":{"q":{"type":"string"}}}`), &schema)
						return []v4.LanguageModelCallOptionsTools{{
							Type:        v4.LanguageModelCallOptionsToolsTypeFunction,
							Name:        "lookup",
							Description: structure.Ptr("Look up item"),
							Strict:      &strictTrue,
							InputSchema: &schema,
						}}
					}(),
				},
				Prompt: []composite.Message{{
					Role: v4.LanguageModelMessageRoleUser,
					User: []composite.UserPart{{
						Type: v4.LanguageModelMessageUserContentTypeText,
						Text: structure.Ptr("Summarize the ceramic glaze."),
					}},
				}},
			},
		}
		wire, _, err := msgCodec.EncodeRequest(structure.Call{
			Model: "claude-sonnet-4-6", Endpoint: anthropicmessages.VertexAnthropicMessagesEndpoint, Streaming: true, WriteModel: false,
		}, req)
		if err != nil {
			t.Fatalf("EncodeRequest: %v", err)
		}
		body := gjson.ParseBytes(wire.Body)
		if body.Get("model").Exists() {
			t.Fatalf("Vertex Claude body must not carry model: %s", wire.Body)
		}
		if got := body.Get("anthropic_version").String(); got != "vertex-2023-10-16" {
			t.Fatalf("anthropic_version = %q, want vertex-2023-10-16", got)
		}
		if !body.Get("stream").Bool() {
			t.Fatalf("stream = %s, want true on streamRawPredict: %s", body.Get("stream").Raw, wire.Body)
		}
		if body.Get("tools.0.strict").Exists() {
			t.Fatalf("Vertex Claude must omit strict on tools: %s", wire.Body)
		}
		if h := wire.Header.Get("anthropic-version"); h != "" {
			t.Fatalf("anthropic-version header = %q, want empty on Vertex", h)
		}
		if beta := wire.Header.Get("anthropic-beta"); beta != "prompt-caching-2024-07-31" {
			t.Fatalf("anthropic-beta = %q, want prompt-caching-2024-07-31", beta)
		}
		rawLabels, err := base64.StdEncoding.DecodeString(wire.Header.Get("X-Vertex-AI-Labels"))
		if err != nil {
			t.Fatalf("decode X-Vertex-AI-Labels: %v", err)
		}
		labels := gjson.ParseBytes(rawLabels)
		if labels.Get("team").String() != "research" || labels.Get("component").String() != "frontend" || labels.Get("BadKey").Exists() {
			t.Fatalf("decoded X-Vertex-AI-Labels = %s", rawLabels)
		}
	})

	t.Run("url_source_rejected_on_vertex_claude", func(t *testing.T) {
		urlStr := "https://example.com/lamp.png"
		req := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "claude-sonnet-4-6",
			Language: &composite.LanguageRequest{
				Prompt: []composite.Message{{
					Role: v4.LanguageModelMessageRoleUser,
					User: []composite.UserPart{{
						Type:      v4.LanguageModelMessageUserContentTypeFile,
						MediaType: structure.Ptr("image/png"),
						Data:      &v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: &urlStr},
					}},
				}},
			},
		}
		_, _, err := msgCodec.EncodeRequest(structure.Call{
			Model: "claude-sonnet-4-6", Endpoint: anthropicmessages.VertexAnthropicMessagesEndpoint,
		}, req)
		var unsup *structure.UnsupportedError
		if !errors.As(err, &unsup) {
			t.Fatalf("URL image on Vertex Claude error = %v, want *structure.UnsupportedError", err)
		}
	})

	t.Run("vertex_anthropic_count_tokens_keeps_model_and_strips_at_suffix", func(t *testing.T) {
		req := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "claude-sonnet-4-6@default",
			Language: &composite.LanguageRequest{
				Prompt: []composite.Message{{
					Role: v4.LanguageModelMessageRoleUser,
					User: []composite.UserPart{{
						Type: v4.LanguageModelMessageUserContentTypeText,
						Text: structure.Ptr("Count these tokens."),
					}},
				}},
			},
		}
		tcReq, err := convert.Project(req, "conversation", "token_count")
		if err != nil {
			t.Fatalf("Project: %v", err)
		}
		wire, _, err := countCodec.EncodeRequest(structure.Call{
			Model: "claude-sonnet-4-6@default", Endpoint: anthropicmessages.VertexAnthropicCountTokensEndpoint,
		}, tcReq)
		if err != nil {
			t.Fatalf("EncodeRequest: %v", err)
		}
		body := gjson.ParseBytes(wire.Body)
		if got := body.Get("model").String(); got != "claude-sonnet-4-6" {
			t.Fatalf("model = %q, want claude-sonnet-4-6; body=%s", got, wire.Body)
		}
		if got := body.Get("anthropic_version").String(); got != "vertex-2023-10-16" {
			t.Fatalf("anthropic_version = %q, want vertex-2023-10-16; body=%s", got, wire.Body)
		}
		if h := wire.Header.Get("anthropic-version"); h != "" {
			t.Fatalf("anthropic-version header = %q, want empty", h)
		}
	})

	t.Run("vertex_openai_chat_clamps_reasoning_effort", func(t *testing.T) {
		req := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "google/gemini-3-flash-preview",
			Language: &composite.LanguageRequest{
				LanguageModelCallOptions: v4.LanguageModelCallOptions{
					Reasoning: structure.Ptr(v4.LanguageModelCallOptionsReasoningXhigh),
				},
				Prompt: []composite.Message{{
					Role: v4.LanguageModelMessageRoleUser,
					User: []composite.UserPart{{
						Type: v4.LanguageModelMessageUserContentTypeText,
						Text: structure.Ptr("Explain ceramics."),
					}},
				}},
			},
		}
		wire, _, err := chatCodec.EncodeRequest(structure.Call{
			Model: "google/gemini-3-flash-preview", Endpoint: "google.conversation.chat_completions.create~vertex", WriteModel: true,
		}, req)
		if err != nil {
			t.Fatalf("EncodeRequest: %v", err)
		}
		body := gjson.ParseBytes(wire.Body)
		if got := body.Get("reasoning_effort").String(); got != "high" {
			t.Fatalf("reasoning_effort = %q, want high; body=%s", got, wire.Body)
		}
		if got := body.Get("model").String(); got != "google/gemini-3-flash-preview" {
			t.Fatalf("model = %q, want google/gemini-3-flash-preview", got)
		}
	})
}
