// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestOpenAIResponsesCountTokensRoundTrip(t *testing.T) {
	t.Parallel()
	a := NewAdapter()

	req := &canonical.Request{OperationID: operationTokenCountCreate}
	handled, err := a.DecodeOperationRequestContent(operationTokenCountCreate, []byte(`{
		"model":"gpt-5",
		"instructions":"Be terse.",
		"input":[{"role":"user","content":"hello world"}],
		"tools":[{"type":"function","name":"lookup","description":"Look up","parameters":{"type":"object","properties":{"q":{"type":"string"}}}}]
	}`), req)
	require.NoError(t, err)
	require.True(t, handled)
	require.Equal(t, "gpt-5", req.Model)
	require.Equal(t, canonical.OperationCountTokens, req.Operation)

	// Non-count fields must be scrubbed on encode.
	req.Stream = true
	req.MaxTokens = 1024
	encoded, err := a.EncodeRequest(req)
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(encoded, "stream").Exists())
	require.False(t, gjson.GetBytes(encoded, "max_output_tokens").Exists())
	require.Equal(t, "gpt-5", gjson.GetBytes(encoded, "model").Str)
	require.Equal(t, "Be terse.", gjson.GetBytes(encoded, "instructions").Str)

	resp, err := a.DecodeOperationResponse(operationTokenCountCreate, []byte(`{"object":"response.input_tokens","input_tokens":137}`), http.Header{})
	require.NoError(t, err)
	require.Equal(t, operationTokenCountCreate, resp.Resource.OperationID)
	require.Equal(t, int64(137), resp.Usage.InputTokens)
	require.Equal(t, int64(137), resp.Usage.TotalTokens)

	out, err := a.EncodeResponse(resp)
	require.NoError(t, err)
	require.JSONEq(t, `{"object":"response.input_tokens","input_tokens":137}`, string(out))

	// Reject malformed / HTML / missing input_tokens payloads.
	_, err = a.DecodeOperationResponse(operationTokenCountCreate, []byte(`<!DOCTYPE html><html></html>`), http.Header{})
	require.Error(t, err)
	_, err = a.DecodeOperationResponse(operationTokenCountCreate, []byte(`{"object":"response.input_tokens"}`), http.Header{})
	require.Error(t, err)
}
