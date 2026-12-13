// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestOllamaEmbedResponseEmptyVectorRoundTrips(t *testing.T) {
	resp, err := decodeOllamaEmbedResponse([]byte(`{"model":"m","embeddings":[[]]}`), true)
	require.NoError(t, err)
	out, err := encodeOllamaEmbedResponse(resp)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"m","embeddings":[[]]}`, string(out))
}

func TestOllamaEmbedResponseRejectsVectorWithoutFloats(t *testing.T) {
	resp := &canonical.Response{Embedding: &canonical.EmbeddingResult{Vectors: []canonical.EmbeddingVector{{Index: 0, Int8: []int8{1, 2}}}}}
	_, err := encodeOllamaEmbedResponse(resp)
	require.ErrorContains(t, err, "vector 0 has no float values")
}
