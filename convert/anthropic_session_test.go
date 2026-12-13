// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	anthropicmessages "github.com/CCH-HQ/llm-routing-core/convert/anthropic_messages"
	"github.com/CCH-HQ/llm-routing-core/protocol/builtin"
)

func TestSessionIDFromUserIDMatchesTheDecoder(t *testing.T) {
	adapter, ok := builtin.NewAdapter("anthropic")
	require.True(t, ok)
	userIDs := []string{
		"",
		"user-1",
		`{"session_id":"s-1"}`,
		`  {"device_id":"d","account_uuid":"a","session_id":" s-2 "}  `,
		`{"session_id":"s-3","session_id":"s-4"}`,
		`{"session_id":5}`,
		`{"session_id":null}`,
		`{"session_id":"s-5"}`,
		`{"Session_Id":"s-6"}`,
		`["session_id","s-7"]`,
		`"s-8"`,
		`{"session_id":"s-9"`,
		`{"nested":{"session_id":"s-10"}}`,
	}
	for _, userID := range userIDs {
		metadata, err := json.Marshal(map[string]string{"user_id": userID})
		require.NoError(t, err)
		body := []byte(`{"model":"claude-sonnet-4-5","max_tokens":16,"messages":[{"role":"user","content":"hi"}],"metadata":` + string(metadata) + `}`)
		req, err := adapter.DecodeRequest(body, http.Header{})
		require.NoError(t, err)
		require.Equal(t, req.Session.ID, anthropicmessages.SessionIDFromUserID(userID), "user_id %q", userID)
	}
}
