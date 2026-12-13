// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"testing"

	"github.com/stretchr/testify/require"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestUsageFreeAndBills(t *testing.T) {
	require.True(t, UsageFree(MustEndpoint("openai.moderation.create")))
	for _, key := range []string{"openai.evaluation.create", "typesafe.evaluation.create", "openai.conversation.chat_completions.create"} {
		require.False(t, UsageFree(MustEndpoint(key)), key)
	}
	require.False(t, UsageFree(nil))

	for _, key := range []string{"openai.evaluation.create", "typesafe.evaluation.create"} {
		ep := MustEndpoint(key)
		bills, ok := UsageBills(ep, catgen.UsageTargetInputTokens)
		require.True(t, ok, key)
		require.True(t, bills, key)
		for _, target := range []catgen.UsageTarget{catgen.UsageTargetOutputTokens, catgen.UsageTargetCachedInputTokens} {
			bills, ok = UsageBills(ep, target)
			require.True(t, ok, key)
			require.False(t, bills, "%s must not bill %s", key, target)
		}
	}

	bills, ok := UsageBills(MustEndpoint("openai.moderation.create"), catgen.UsageTargetInputTokens)
	require.True(t, ok)
	require.False(t, bills)

	bills, ok = UsageBills(MustEndpoint("mistral.moderation.create"), catgen.UsageTargetInputTokens)
	require.True(t, ok)
	require.True(t, bills)

	_, ok = UsageBills(MustEndpoint("mistral.audio.voice.list"), catgen.UsageTargetInputTokens)
	require.False(t, ok)
	_, ok = UsageBills(nil, catgen.UsageTargetInputTokens)
	require.False(t, ok)
}
