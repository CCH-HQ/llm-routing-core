// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func TestSparseVectorsSurviveCompositeRoundTrip(t *testing.T) {
	for name, sparse := range map[string]*SparseEmbedding{
		"jina token weights":     {Tokens: []string{"teapot", "", "lamp"}, Values: []float64{0.5, 10, 0.25}},
		"empty token weights":    {},
		"dashscope with tokens":  {Indices: []int{3, 7}, Values: []float64{0.25, 0.5}, Tokens: []string{"tea", "pot"}},
		"ark indices and values": {Indices: []int{3}, Values: []float64{0.25}},
	} {
		in := EmbeddingVector{Index: 2, Sparse: sparse}
		out, err := vectorFromExt(nil, vectorToExt(in))
		require.NoError(t, err, name)
		require.Equal(t, in, out, name)
	}
}

func TestInconsistentSparseVectorsAreRejected(t *testing.T) {
	for name, sparse := range map[string]*ext.EmbeddingVectorSparse{
		"tokens without values":  {Indices: []int64{}, Tokens: []string{"a", "b"}, Values: []float64{1}},
		"indices without values": {Indices: []int64{1, 2}, Values: []float64{1}},
		"values without indices": {Indices: []int64{}, Values: []float64{1}},
		"tokens off the indices": {Indices: []int64{1, 2}, Tokens: []string{"a"}, Values: []float64{1, 2}},
	} {
		_, err := vectorFromExt(nil, ext.EmbeddingVector{FloatAbsent: boolPtr(true), Sparse: sparse})
		require.Error(t, err, name)
	}
}
