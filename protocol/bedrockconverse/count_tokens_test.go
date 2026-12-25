// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bedrockconverse

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestBedrockConverseCountTokensRoundTrip(t *testing.T) {
	t.Parallel()
	a := NewAdapter()

	req := &canonical.Request{
		Model:        "anthropic.claude-sonnet-4-5",
		Operation:    canonical.OperationCountTokens,
		OperationID:  operationTokenCountCreate,
		SystemPrompt: "Be terse.",
		Messages: []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hello world"}},
		}},
		Tools: []canonical.Tool{{
			Name:        "lookup",
			Description: "Look up item",
			Parameters:  map[string]any{"type": "object", "properties": map[string]any{"q": map[string]any{"type": "string"}}},
		}},
	}
	encoded, err := a.EncodeRequest(req)
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(encoded, "model").Exists(), "Bedrock count-tokens must not send model in body")
	require.Equal(t, "Be terse.", gjson.GetBytes(encoded, "input.converse.system.0.text").Str)
	require.Equal(t, "hello world", gjson.GetBytes(encoded, "input.converse.messages.0.content.0.text").Str)
	require.Equal(t, "lookup", gjson.GetBytes(encoded, "input.converse.toolConfig.tools.0.toolSpec.name").Str)

	resp, err := a.DecodeOperationResponse(operationTokenCountCreate, []byte(`{"inputTokens":89}`), http.Header{})
	require.NoError(t, err)
	require.Equal(t, operationTokenCountCreate, resp.Resource.OperationID)
	require.Equal(t, int64(89), resp.Usage.InputTokens)
	require.Equal(t, int64(89), resp.Usage.TotalTokens)

	// Reject malformed / HTML / missing inputTokens payloads.
	_, err = a.DecodeOperationResponse(operationTokenCountCreate, []byte(`<!DOCTYPE html><html></html>`), http.Header{})
	require.Error(t, err)
	_, err = a.DecodeOperationResponse(operationTokenCountCreate, []byte(`{}`), http.Header{})
	require.Error(t, err)
}
