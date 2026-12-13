// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOllamaEmbedResponseEmptyVectorRoundTrips(t *testing.T) {
	resp, err := decodeOllamaEmbedResponse([]byte(`{"model":"m","embeddings":[[]]}`), true)
	require.NoError(t, err)
	out, err := encodeOllamaEmbedResponse(resp)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"m","embeddings":[[]]}`, string(out))
}

func TestOllamaEmbedResponseRejectsVectorWithoutFloats(t *testing.T) {
	resp := &Response{Embedding: &EmbeddingResult{Vectors: []EmbeddingVector{{Index: 0, Int8: []int8{1, 2}}}}}
	_, err := encodeOllamaEmbedResponse(resp)
	require.ErrorContains(t, err, "vector 0 has no float values")
}
