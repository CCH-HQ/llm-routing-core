// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"testing"

	"github.com/stretchr/testify/require"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestIsBearerCredential(t *testing.T) {
	require.True(t, IsBearerCredential(catgen.Credential{HeaderName: "authorization", ValuePrefix: "Bearer "}))
	require.False(t, IsBearerCredential(catgen.Credential{HeaderName: "x-api-key", ValuePrefix: "Bearer "}))
	require.False(t, IsBearerCredential(catgen.Credential{HeaderName: "Authorization", ValuePrefix: "Token "}))
	require.False(t, IsBearerCredential(catgen.Credential{}))
}
