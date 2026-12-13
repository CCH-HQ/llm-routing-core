// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInfiniAIRerankMixedScoreSpellingPerHit(t *testing.T) {
	wire := []byte(`{
		"model": "bge-reranker-v2-m3",
		"results": [
			{"index": 1, "relavance_score": 0.91, "document": {"text": "first hit with typo key"}},
			{"index": 0, "relevance_score": 0.42, "document": {"text": "second hit with canonical key"}}
		],
		"usage": {"prompt_tokens": 18, "total_tokens": 18}
	}`)
	resp, err := decodeInfiniAIRerankResponse(wire, true)
	require.NoError(t, err)
	require.NotNil(t, resp.Rerank)
	require.Len(t, resp.Rerank.Results, 2)
	require.Equal(t, 1, resp.Rerank.Results[0].Index)
	require.InDelta(t, 0.91, resp.Rerank.Results[0].Score, 1e-9)
	require.Equal(t, 0, resp.Rerank.Results[1].Index)
	require.InDelta(t, 0.42, resp.Rerank.Results[1].Score, 1e-9)
}
