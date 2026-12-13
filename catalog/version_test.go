// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func goog() http.Header { return http.Header{"X-Goog-Api-Key": {"k"}} }

func TestDetectGeminiAPIV1(t *testing.T) {
	bearer := http.Header{"Authorization": {"Bearer k"}}
	cases := []struct {
		name   string
		in     DetectInput
		key    string
		stream bool
		vars   map[string]string
	}{
		{name: "generateContent", in: DetectInput{Method: "POST", Path: "/v1/models/gemini-2.5-pro:generateContent", Header: goog(), Body: BodyJSON},
			key: "google.conversation.gemini_generate_content.create~v1", vars: map[string]string{"model": "gemini-2.5-pro"}},
		{name: "generateContent without a key header", in: DetectInput{Method: "POST", Path: "/v1/models/gemini-2.5-pro:generateContent", Body: BodyJSON},
			key: "google.conversation.gemini_generate_content.create~v1", vars: map[string]string{"model": "gemini-2.5-pro"}},
		{name: "streamGenerateContent", in: DetectInput{Method: "POST", Path: "/v1/models/gemini-2.5-pro:streamGenerateContent", Query: url.Values{"alt": {"sse"}}, Header: goog(), Body: BodyJSON},
			key: "google.conversation.gemini_generate_content.create~v1", stream: true, vars: map[string]string{"model": "gemini-2.5-pro"}},
		{name: "countTokens", in: DetectInput{Method: "POST", Path: "/v1/models/gemini-2.5-pro:countTokens", Header: goog(), Body: BodyJSON}, key: "google.token_count.create~v1"},
		{name: "embedContent", in: DetectInput{Method: "POST", Path: "/v1/models/gemini-embedding-001:embedContent", Header: goog(), Body: BodyJSON}, key: "google.embedding.create~v1"},
		{name: "batchEmbedContents", in: DetectInput{Method: "POST", Path: "/v1/models/gemini-embedding-001:batchEmbedContents", Header: goog(), Body: BodyJSON}, key: "google.embedding.batch_create~v1"},
		{name: "batchGenerateContent", in: DetectInput{Method: "POST", Path: "/v1/models/gemini-2.5-pro:batchGenerateContent", Header: goog(), Body: BodyJSON}, key: "google.batch.create~v1"},
		{name: "interactions create", in: DetectInput{Method: "POST", Path: "/v1/interactions", Header: goog(), Body: BodyJSON}, key: "google.conversation.interactions.create~v1"},
		{name: "interactions get", in: DetectInput{Method: "GET", Path: "/v1/interactions/v1_abc", Header: goog(), Body: BodyNone}, key: "google.conversation.interactions.get~v1"},
		{name: "interactions get stream", in: DetectInput{Method: "GET", Path: "/v1/interactions/v1_abc", Query: url.Values{"stream": {"true"}}, Header: goog(), Body: BodyNone},
			key: "google.conversation.interactions.get~v1", stream: true},
		{name: "interactions cancel", in: DetectInput{Method: "POST", Path: "/v1/interactions/v1_abc/cancel", Header: goog(), Body: BodyNone}, key: "google.conversation.interactions.cancel~v1"},
		{name: "interactions delete", in: DetectInput{Method: "DELETE", Path: "/v1/interactions/v1_abc", Header: goog(), Body: BodyNone}, key: "google.conversation.interactions.delete~v1"},
		{name: "upload start", in: DetectInput{Method: "POST", Path: "/upload/v1/files", Header: goog(), Body: BodyJSON}, key: "google.file.upload~v1"},
		{name: "upload chunk", in: DetectInput{Method: "POST", Path: "/upload/v1/files", Query: url.Values{"upload_protocol": {"resumable"}, "upload_id": {"u1"}}, Header: goog(), Body: BodyBinary},
			key: "google.file.upload~v1_resumable"},

		{name: "files list with x-goog-api-key", in: DetectInput{Method: "GET", Path: "/v1/files", Header: goog(), Body: BodyNone}, key: "google.file.list~v1"},
		{name: "files list with bearer", in: DetectInput{Method: "GET", Path: "/v1/files", Header: bearer, Body: BodyNone}, key: "openai.file.list"},
		{name: "file get with x-goog-api-key", in: DetectInput{Method: "GET", Path: "/v1/files/abc", Header: goog(), Body: BodyNone}, key: "google.file.get~v1", vars: map[string]string{"name": "files/abc"}},
		{name: "file get with bearer", in: DetectInput{Method: "GET", Path: "/v1/files/abc", Header: bearer, Body: BodyNone}, key: "openai.file.get"},
		{name: "file delete with x-goog-api-key", in: DetectInput{Method: "DELETE", Path: "/v1/files/abc", Header: goog(), Body: BodyNone}, key: "google.file.delete~v1"},
		{name: "file delete with bearer", in: DetectInput{Method: "DELETE", Path: "/v1/files/abc", Header: bearer, Body: BodyNone}, key: "openai.file.delete"},
		{name: "batches list with x-goog-api-key", in: DetectInput{Method: "GET", Path: "/v1/batches", Header: goog(), Body: BodyNone}, key: "google.batch.list~v1"},
		{name: "batches list with bearer", in: DetectInput{Method: "GET", Path: "/v1/batches", Header: bearer, Body: BodyNone}, key: "openai.batch.list"},
		{name: "batch get with x-goog-api-key", in: DetectInput{Method: "GET", Path: "/v1/batches/abc", Header: goog(), Body: BodyNone}, key: "google.batch.get~v1"},
		{name: "batch get with bearer", in: DetectInput{Method: "GET", Path: "/v1/batches/abc", Header: bearer, Body: BodyNone}, key: "openai.batch.get"},
		{name: "batch cancel", in: DetectInput{Method: "POST", Path: "/v1/batches/abc:cancel", Header: goog(), Body: BodyNone}, key: "google.batch.cancel~v1"},
		{name: "models list with x-goog-api-key", in: DetectInput{Method: "GET", Path: "/v1/models", Header: goog(), Body: BodyNone}, key: "google.model.list~v1"},
		{name: "models list with bearer", in: DetectInput{Method: "GET", Path: "/v1/models", Header: bearer, Body: BodyNone}, key: "openai.model.list"},
		{name: "models list with anthropic-version", in: DetectInput{Method: "GET", Path: "/v1/models", Header: http.Header{"Anthropic-Version": {"2023-06-01"}, "X-Api-Key": {"k"}}, Body: BodyNone}, key: "anthropic.model.list"},
		{name: "model get with x-goog-api-key", in: DetectInput{Method: "GET", Path: "/v1/models/gemini-2.5-pro", Header: goog(), Body: BodyNone}, key: "google.model.get~v1"},
		{name: "model get with bearer", in: DetectInput{Method: "GET", Path: "/v1/models/gpt-4o", Header: bearer, Body: BodyNone}, key: "openai.model.get"},

		{name: "vertex predict", in: DetectInput{Method: "POST", Path: "/v1/projects/p/locations/us-central1/publishers/google/models/imagen-4:predict", Header: goog(), Body: BodyJSON}, key: "google.image.generate~vertex"},
		{name: "vertex batch prediction job", in: DetectInput{Method: "GET", Path: "/v1/projects/p/locations/us-central1/batchPredictionJobs/j1", Header: goog(), Body: BodyNone}, key: "google.batch.get~vertex"},
		{name: "v1beta generateContent", in: DetectInput{Method: "POST", Path: "/v1beta/models/gemini-2.5-pro:generateContent", Header: goog(), Body: BodyJSON}, key: "google.conversation.gemini_generate_content.create"},
		{name: "v1beta files list", in: DetectInput{Method: "GET", Path: "/v1beta/files", Header: goog(), Body: BodyNone}, key: "google.file.list"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, err := Detect(tc.in)
			require.NoError(t, err)
			require.Equal(t, tc.key, d.Endpoint.Key)
			require.Equal(t, tc.stream, d.StreamPath)
			for k, v := range tc.vars {
				require.Equal(t, v, d.PathVars[k], k)
			}
		})
	}
}

func TestVersionSibling(t *testing.T) {
	base := MustEndpoint("google.conversation.gemini_generate_content.create")
	v1 := MustEndpoint("google.conversation.gemini_generate_content.create~v1")
	require.Same(t, base, VersionBase(v1))
	require.Same(t, base, VersionBase(base))
	require.Equal(t, "v1", EndpointVersion(v1))
	require.Empty(t, EndpointVersion(base))
	require.True(t, Versioned(base))
	require.True(t, Versioned(v1))
	require.False(t, Versioned(MustEndpoint("openai.conversation.chat_completions.create")))
	require.Equal(t, []*catgen.Endpoint{base, v1}, VersionGroup(v1))

	require.Same(t, v1, VersionSibling(base, v1), "a /v1 client goes to the upstream /v1 path")
	require.Same(t, base, VersionSibling(v1, base), "a /v1beta client goes to the upstream /v1beta path")
	require.Same(t, v1, VersionSibling(v1, v1))
	anthropic := MustEndpoint("anthropic.conversation.anthropic_messages.create")
	require.Same(t, v1, VersionSibling(v1, anthropic), "a converted request uses the bound endpoint")
	require.Same(t, base, VersionSibling(base, anthropic))

	require.Same(t, MustEndpoint("google.token_count.create"), VersionSibling(MustEndpoint("google.token_count.create"), v1))

	require.True(t, CrossFormatAllowed(anthropic, v1))
	require.True(t, CrossFormatAllowed(v1, anthropic))
	require.True(t, CrossFormatAllowed(MustEndpoint("google.conversation.interactions.create~v1"), v1))
}

func TestResourceFamilyFollowsTheBoundVersion(t *testing.T) {
	keys := func(eps []*catgen.Endpoint) []string {
		var out []string
		for _, ep := range eps {
			out = append(out, ep.Key)
		}
		return out
	}
	require.ElementsMatch(t, []string{"google.batch.get~v1", "google.batch.list~v1", "google.batch.cancel~v1"},
		keys(ResourceFamily(MustEndpoint("google.batch.create~v1"))))
	require.ElementsMatch(t, []string{"google.batch.get", "google.batch.list", "google.batch.cancel"},
		keys(ResourceFamily(MustEndpoint("google.batch.create"))))
	require.ElementsMatch(t, []string{"google.file.get~v1", "google.file.list~v1", "google.file.delete~v1", "google.file.content"},
		keys(ResourceFamily(MustEndpoint("google.file.upload~v1"))))
	require.ElementsMatch(t, []string{"google.file.get", "google.file.list", "google.file.delete", "google.file.content"},
		keys(ResourceFamily(MustEndpoint("google.file.upload"))))
	require.ElementsMatch(t, []string{"google.conversation.interactions.get~v1", "google.conversation.interactions.cancel~v1", "google.conversation.interactions.delete~v1"},
		keys(ResourceFamily(MustEndpoint("google.conversation.interactions.create~v1"))))
}
