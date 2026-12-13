// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResourcePathAddressable(t *testing.T) {
	gemini := MustEndpoint("google.batch.get")
	vertex := MustEndpoint("google.batch.get~vertex")
	geminiName := map[string]string{"name": "batches/b-123"}
	vertexName := map[string]string{"name": "projects/p-1/locations/us-central1/batchPredictionJobs/job-1"}
	require.True(t, ResourcePathAddressable(gemini, geminiName))
	require.False(t, ResourcePathAddressable(gemini, vertexName))
	require.True(t, ResourcePathAddressable(vertex, vertexName))
	require.False(t, ResourcePathAddressable(vertex, geminiName))
	require.True(t, ResourcePathAddressable(vertex, map[string]string{"batch_id": "b-123"}))
	require.True(t, ResourcePathAddressable(gemini, nil))

	generate := MustEndpoint("google.conversation.gemini_generate_content.create")
	require.True(t, ResourcePathAddressable(generate, map[string]string{"model": "gemini-2.0-flash"}))
}
