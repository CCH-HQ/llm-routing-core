// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mistral_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/embedrerank"
	"github.com/CCH-HQ/llm-routing-core/protocol/mistral"
	"github.com/CCH-HQ/llm-routing-core/protocol/vendorformat"
)

func TestMistralEmbeddingAdapterMediaAndFacts(t *testing.T) {
	a, err := mistral.NewAdapter().ForEndpoint("mistral.embedding.create")
	require.NoError(t, err)
	for _, input := range []string{`{"type":"image_url","image_url":{"url":"https://example.test/pic","detail":"high"}}`, `{"type":"input_audio","input_audio":"YQ=="}`, `["text",{"type":"input_audio","input_audio":"https://example.test/sample"},{"type":"image_url","image_url":"data:image/png;base64,YQ=="}]`} {
		req, err := a.DecodeRequest([]byte(`{"input":`+input+`}`), nil)
		require.NoError(t, err)
		body, err := a.EncodeRequest(req)
		require.NoError(t, err)
		require.JSONEq(t, input, gjson.GetBytes(body, "input").Raw)
		oai, err := embedrerank.ForEndpoint("openai.embedding.create")
		require.NoError(t, err)
		_, err = oai.EncodeRequest(req)
		require.Error(t, err)
	}
	const body = `{"model":"m","data":[{"embedding":[1]}],"usage":{"prompt_tokens":9,"total_tokens":9,"prompt_tokens_details":{"audio_tokens":3},"service_tier":"priority"}}`
	facts, handled, err := protocol.ReadResponseFactsFor(a, "embedding.create", []byte(body), nil)
	require.True(t, handled)
	require.NoError(t, err)
	require.EqualValues(t, 3, facts.Usage.InputAudioTokens)
	resp, err := a.DecodeResponse([]byte(body), nil)
	require.NoError(t, err)
	out, err := a.EncodeResponse(resp)
	require.NoError(t, err)
	require.Equal(t, "priority", gjson.GetBytes(out, "usage.service_tier").Str)
	require.EqualValues(t, 3, gjson.GetBytes(out, "usage.prompt_tokens_details.audio_tokens").Int())
}

func TestMistralModerationAdapterPreservesCriteriaAndResources(t *testing.T) {
	for _, tc := range []struct{ key, input string }{
		{"mistral.moderation.create", `{"input":"content","queries":{"label":"criterion"}}`},
		{"mistral.moderation.create~chat", `{"input":[{"role":"tool","content":[{"type":"resource","uri":"x","content":{"type":"text","text":"body"}},{"type":"resource_link","uri":"y","metadata":{"k":"v"}}]}]}`},
	} {
		a, err := mistral.NewAdapter().ForEndpoint(tc.key)
		require.NoError(t, err)
		req := &canonical.Request{}
		handled, err := a.(protocol.OperationRequestContent).DecodeOperationRequestContent("moderation.create", []byte(tc.input), req)
		require.True(t, handled)
		require.NoError(t, err)
		body, err := a.EncodeRequest(req)
		require.NoError(t, err)
		require.JSONEq(t, tc.input, string(body))
		_, err = vendorformat.EncodeModerationRequest(vendorformat.ModerationFormatOpenAI, "m", req.ModerationInput)
		require.Error(t, err)
	}
}
