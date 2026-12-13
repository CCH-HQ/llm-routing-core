// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFileDownloadEndpointsCarryFiles(t *testing.T) {
	cases := map[string]bool{
		"anthropic.batch.results": true,
		"openai.file.content":     true,
		"anthropic.batch.get":     false,
		"anthropic.batch.cancel":  false,
	}
	for key, want := range cases {
		r, err := ResolveOutbound(key)
		require.NoError(t, err, key)
		caps, err := ProjectCapabilities(r)
		require.NoError(t, err, key)
		require.Equal(t, want, caps.SupportsFile, key)
		require.Equal(t, want, caps.SupportsBinary, key)
	}
}
