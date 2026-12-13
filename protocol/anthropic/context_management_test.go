// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropic

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestDecodeRequestContextManagementProviderScoped(t *testing.T) {
	body := []byte(`{"model":"claude-sonnet-4-5","max_tokens":64,"stream":true,"context_management":{"edits":[{"type":"clear_thinking_20251015","keep":"all"}]},"messages":[{"role":"user","content":"hi"}]}`)
	req, err := NewAdapter().DecodeRequest(body, http.Header{})
	require.NoError(t, err)

	assert.Equal(t, map[string]any{"edits": []any{map[string]any{"type": "clear_thinking_20251015", "keep": "all"}}},
		req.ProviderScopedFields["provider.anthropic.context_management"])
	assert.Empty(t, req.UnknownFields)
	found := false
	for _, entry := range req.FieldAudit {
		assert.NotEqual(t, canonical.FieldClassSDKUnknown, entry.FieldClass)
		if entry.WirePath == "$.context_management" {
			found = true
			assert.Equal(t, canonical.FieldClassProviderScoped, entry.FieldClass)
		}
	}
	assert.True(t, found)
}
