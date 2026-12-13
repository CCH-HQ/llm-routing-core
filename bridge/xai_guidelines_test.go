// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/protocol/gemini"
	"github.com/CCH-HQ/llm-routing-core/protocol/openaicompat"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

func TestXAIGuidelinesCrossFormat(t *testing.T) {
	const policies = `[{"type":"policy","category":"nsfw","behavior":"decline"},{"type":"policy","category":"cyber","behavior":"allow"}]`
	chat := bindTo(t, openaicompat.NewAdapter(), "xai.conversation.chat_completions.create")
	responses := bindTo(t, openairesponses.NewAdapter(), "xai.conversation.responses.create")
	foreign := bindTo(t, openaicompat.NewAdapter(), "openai.conversation.chat_completions.create")
	for _, tc := range []struct {
		from, to   *Adapter
		path, body string
	}{
		{chat, responses, "/v1/chat/completions", `{"model":"grok-4","messages":[{"role":"user","content":"hello"}],"guidelines":` + policies + `}`},
		{responses, chat, "/v1/responses", `{"model":"grok-4","input":"hello","guidelines":` + policies + `}`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			req, err := tc.from.DecodeRequest([]byte(tc.body), http.Header{"X-Gateway-Request-Path": {tc.path}})
			require.NoError(t, err)
			out, err := tc.to.EncodeRequest(req)
			require.NoError(t, err)
			require.JSONEq(t, policies, gjson.GetBytes(out, "guidelines").Raw)
			_, err = foreign.EncodeRequest(req)
			var unsupported *structure.UnsupportedError
			require.ErrorAs(t, err, &unsupported)
			require.Equal(t, "guidelines", unsupported.Field)
		})
	}
}

// The gateway identifies /v1/chat/completions and /v1/responses as the OpenAI endpoints, which xAI shares.
// Guidelines sent there still reach an xAI target and are refused, not dropped, for any other target.
func TestXAIGuidelinesFromSharedOpenAIPaths(t *testing.T) {
	const policies = `[{"type":"policy","category":"nsfw","behavior":"decline"}]`
	xaiChat := bindTo(t, openaicompat.NewAdapter(), "xai.conversation.chat_completions.create")
	google := bindTo(t, gemini.NewAdapter(), "google.conversation.gemini_generate_content.create")
	for _, tc := range []struct {
		from       *Adapter
		path, body string
	}{
		{bindTo(t, openaicompat.NewAdapter(), "openai.conversation.chat_completions.create"), "/v1/chat/completions", `{"model":"grok-4","messages":[{"role":"user","content":"hello"}],"guidelines":` + policies + `}`},
		{bindTo(t, openairesponses.NewAdapter(), "openai.conversation.responses.create"), "/v1/responses", `{"model":"grok-4","input":"hello","guidelines":` + policies + `}`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			req, err := tc.from.DecodeRequest([]byte(tc.body), http.Header{"X-Gateway-Request-Path": {tc.path}})
			require.NoError(t, err)
			out, err := xaiChat.EncodeRequest(req)
			require.NoError(t, err)
			require.JSONEq(t, policies, gjson.GetBytes(out, "guidelines").Raw)
			_, err = google.EncodeRequest(req)
			var unsupported *structure.UnsupportedError
			require.ErrorAs(t, err, &unsupported)
			require.Equal(t, "guidelines", unsupported.Field)
		})
	}
}
