// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package fields

import (
	"testing"

	"github.com/stretchr/testify/require"

	fieldsgen "github.com/CCH-HQ/llm-routing-core/catalog/fields/gen"
)

func TestLookupAndOf(t *testing.T) {
	f, ok, err := Lookup("anthropic.batch.cancel", fieldsgen.FieldSurfaceRequestHeader, "anthropic-version")
	require.NoError(t, err)
	require.True(t, ok)
	require.True(t, f.Required)

	_, ok, err = Lookup("anthropic.batch.cancel", fieldsgen.FieldSurfaceRequestHeader, "nope")
	require.NoError(t, err)
	require.False(t, ok)

	all, err := Of("anthropic.batch.cancel", "")
	require.NoError(t, err)
	headers, err := Of("anthropic.batch.cancel", fieldsgen.FieldSurfaceRequestHeader)
	require.NoError(t, err)
	require.NotEmpty(t, headers)
	require.Greater(t, len(all), len(headers))
	for _, h := range headers {
		require.Equal(t, fieldsgen.FieldSurfaceRequestHeader, h.Surface)
		require.Equal(t, "anthropic.batch.cancel", h.Endpoint)
	}

	s, err := Sensitivity("anthropic.batch.cancel", fieldsgen.FieldSurfaceRequestHeader, "nope")
	require.NoError(t, err)
	require.Equal(t, fieldsgen.FieldSensitivityInternal, s)

	require.NotEmpty(t, fieldsgen.SemanticFields)
	sf, ok := SemanticField(fieldsgen.SemanticFields[0].ID)
	require.True(t, ok)
	require.Equal(t, fieldsgen.SemanticFields[0].ID, sf.ID)
}
