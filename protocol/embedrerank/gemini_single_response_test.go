// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGeminiSingleEmbeddingResponseRequiresExactlyOneEmbedding(t *testing.T) {
	for _, key := range []string{
		"google.embedding.create",
		"google.embedding.create~v1",
		"google.embedding.create~vertex",
	} {
		t.Run(key, func(t *testing.T) {
			ep, err := ForEndpoint(key)
			require.NoError(t, err)
			for _, tc := range []struct {
				body string
				want string
			}{
				{`{"embeddings":[]}`, "embedContent returns exactly one embedding; the response has 0"},
				{`{"embeddings":[{"values":[1]},{"values":[2]}]}`, "embedContent returns exactly one embedding; the response has 2"},
			} {
				_, err := ep.DecodeResponse([]byte(tc.body))
				require.ErrorContains(t, err, tc.want, tc.body)

				facts, err := ep.ReadFacts([]byte(tc.body))
				require.NoError(t, err, "the passthrough facts read must not count embeddings: %s", tc.body)
				require.True(t, facts.Shallow)
			}

			for _, body := range []string{`{"embedding":{"values":[1,2]}}`, `{"embeddings":[{"values":[1,2]}]}`} {
				resp, err := ep.DecodeResponse([]byte(body))
				require.NoError(t, err, body)
				require.Len(t, resp.Embedding.Vectors, 1, body)
			}
		})
	}
}

func TestGeminiBatchEmbeddingResponseKeepsAnyEmbeddingCount(t *testing.T) {
	ep, err := ForEndpoint("google.embedding.batch_create")
	require.NoError(t, err)
	for body, want := range map[string]int{
		`{"embeddings":[]}`: 0,
		`{"embeddings":[{"values":[1]},{"values":[2]}]}`: 2,
	} {
		resp, err := ep.DecodeResponse([]byte(body))
		require.NoError(t, err, body)
		require.Len(t, resp.Embedding.Vectors, want, body)
	}
}
