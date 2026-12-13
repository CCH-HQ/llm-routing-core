// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestResolve(t *testing.T) {
	r, ok := ResolveEndpoint("openai.conversation_responses_create")
	require.True(t, ok)
	require.Equal(t, "openai.conversation.responses.create", r.Endpoint.Key)
	require.Equal(t, "openairesponses", r.Adapter)
	require.True(t, r.SupportsStream)
	require.Equal(t, TransportHTTP, r.Transport)

	r, err := ResolveOutbound("google.conversation.gemini_generate_content.create")
	require.NoError(t, err)
	require.Equal(t, "gemini", r.Adapter)

	_, err = ResolveOutbound("nope")
	require.Error(t, err)
	_, err = ResolveOutbound("minimax.embedding.create")
	require.ErrorContains(t, err, "not provider-outbound eligible")
	r, err = ResolveOutbound("jina.rerank.create")
	require.NoError(t, err)
	require.Equal(t, "jina", r.Adapter)

	require.Equal(t, "conversation.chat_completions.create", OperationID("conversation.chat_completions.stream"))
	require.True(t, SameOperation("conversation.chat_completions.stream", "conversation.chat_completions.create"))
	require.Equal(t, "openai_compatible", FormatKey("openai_compatible"))
}

func TestCredentialValue(t *testing.T) {
	v, err := CredentialValue(catgen.Credential{HeaderName: "Authorization", ValuePrefix: "Bearer ", Scheme: catgen.CredentialSchemeAPIKey}, "sk-1", time.Now())
	require.NoError(t, err)
	require.Equal(t, "Bearer sk-1", v)

	now := time.Unix(1_800_000_000, 0)
	v, err = CredentialValue(catgen.Credential{HeaderName: "Authorization", ValuePrefix: "Bearer ", Scheme: catgen.CredentialSchemeJwtAkSk}, "ak123:sk456", now)
	require.NoError(t, err)
	tok, err := jwt.Parse(strings.TrimPrefix(v, "Bearer "), func(*jwt.Token) (any, error) { return []byte("sk456"), nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithTimeFunc(func() time.Time { return now }))
	require.NoError(t, err)
	claims := tok.Claims.(jwt.MapClaims)
	require.Equal(t, "ak123", claims["iss"])
	require.EqualValues(t, now.Add(-5*time.Second).Unix(), claims["nbf"])
	require.EqualValues(t, now.Add(30*time.Minute).Unix(), claims["exp"])

	staticBearer, err := CredentialValue(catgen.Credential{HeaderName: "Authorization", ValuePrefix: "Bearer ", Scheme: catgen.CredentialSchemeJwtAkSk}, "kling-static-api-key", now)
	require.NoError(t, err)
	require.Equal(t, "Bearer kling-static-api-key", staticBearer)

	for _, bad := range []string{":missing-ak", "missing-sk:", ":"} {
		_, err = CredentialValue(catgen.Credential{Scheme: catgen.CredentialSchemeJwtAkSk}, bad, now)
		require.ErrorIs(t, err, ErrCredentialFormat, "bad key %q", bad)
	}

	h := http.Header{}
	require.NoError(t, ApplyCredential(h, catgen.Credential{HeaderName: "x-api-key", Scheme: catgen.CredentialSchemeAPIKey}, "", now))
	require.Empty(t, h)
}

func TestJoinBaseURLSharedCases(t *testing.T) {
	p := filepath.Join("..", "..", "web", "src", "lib", "endpoint-url.cases.json")
	raw, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		t.Skipf("shared test data not available outside monorepo: %s", p)
	}
	require.NoError(t, err)
	var cases []struct {
		Name, Base, Path, Want string
		Override               bool
	}
	require.NoError(t, json.Unmarshal(raw, &cases))
	require.NotEmpty(t, cases)
	chat := MustEndpoint("openai.conversation.chat_completions.create")
	for _, tc := range cases {
		var got string
		var err error
		if tc.Override {

			got, err = RenderEndpointURL(tc.Base, chat, PathOverrides{chat.Key: {Path: tc.Path}}, nil, false)
		} else {
			got, err = JoinBaseURL(tc.Base, tc.Path)
		}
		require.NoError(t, err, tc.Name)
		require.Equal(t, tc.Want, got, tc.Name)
	}
}

func TestRenderEndpointURLOverrides(t *testing.T) {
	gem := MustEndpoint("google.conversation.gemini_generate_content.create")
	overrides := PathOverrides{"google.conversation_gemini_generate_content_create": {Path: "/v1/models/{model}:generate?x=1"}}
	got, err := RenderEndpointURL("https://compat.example/api/v1", gem, overrides, map[string]string{"model": "gemini 2"}, false)
	require.NoError(t, err)
	require.Equal(t, "https://compat.example/api/v1/v1/models/gemini%202:generate?x=1", got)

	got, err = RenderEndpointURL("https://g.example", gem, overrides, map[string]string{"model": "m"}, true)
	require.NoError(t, err)
	require.Equal(t, "https://g.example/v1beta/models/m:streamGenerateContent?alt=sse", got)

	require.NoError(t, ValidatePathOverride(gem, PathOverride{Path: "/v1/models/{model}:generate", StreamPath: "/s/{model}"}))
	require.ErrorContains(t, ValidatePathOverride(gem, PathOverride{Path: "/v1/{nope}"}), "does not declare")
	require.Error(t, ValidatePathOverride(gem, PathOverride{Path: "/a/../b"}))
	chat := MustEndpoint("openai.conversation.chat_completions.create")
	require.ErrorContains(t, ValidatePathOverride(chat, PathOverride{StreamPath: "/x"}), "no stream path")
}

func TestMatchEndpointGeminiModelPaths(t *testing.T) {
	gem := MustEndpoint("google.conversation.gemini_generate_content.create")
	tests := []struct {
		path   string
		query  string
		model  string
		stream bool
		ok     bool
	}{
		{path: "/v1beta/models/gemini-2.5-pro:generateContent", model: "gemini-2.5-pro", ok: true},

		{path: "/v1beta/models/gemini-2.5-pro:streamGenerateContent", model: "gemini-2.5-pro", stream: true, ok: true},
		{path: "/v1beta/models/gemini-2.5-pro:streamGenerateContent", query: "alt=sse", model: "gemini-2.5-pro", stream: true, ok: true},

		{path: "/v1beta/models/google/gemini-2.5-flash:generateContent", model: "google/gemini-2.5-flash", ok: true},
		{path: "/v1beta/models/google/gemini-2.5-flash:streamGenerateContent", model: "google/gemini-2.5-flash", stream: true, ok: true},
		{path: "/v1beta/models/google/gemini-2.5-flash:unknownMethod"},
		{path: "/v1beta/models/google/gemini-2.5-flash:generateContent/extra"},
		{path: "/v1beta/models/../gemini-2.5-flash:generateContent"},
		{path: "/v1beta/models//gemini-2.5-flash:generateContent"},
		{path: "/v1beta/google/gemini-2.5-flash:generateContent"},
	}
	for _, tt := range tests {
		query, err := url.ParseQuery(tt.query)
		require.NoError(t, err)
		vars, stream, ok := MatchEndpoint(gem, tt.path, query)
		require.Equal(t, tt.ok, ok, tt.path)
		if !tt.ok {
			continue
		}
		require.Equal(t, tt.model, vars["model"], tt.path)
		require.Equal(t, tt.stream, stream, tt.path)
	}
}
