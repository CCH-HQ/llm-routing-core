// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package ollamachat_test

import (
	"testing"

	"github.com/tidwall/gjson"

	ollamachat "github.com/CCH-HQ/llm-routing-core/convert/ollama_chat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestOllamaParseUsageClampsNegativeCounts(t *testing.T) {
	u := ollamachat.ParseUsage(gjson.Parse(`{
		"prompt_eval_count": 12,
		"prompt_eval_cached_count": -5,
		"eval_count": -3
	}`))
	if structure.Deref(u.InputTokens.Total) != 12 ||
		structure.Deref(u.InputTokens.NoCache) != 12 ||
		structure.Deref(u.InputTokens.CacheRead) != 0 ||
		structure.Deref(u.OutputTokens.Total) != 0 {
		t.Fatalf("unexpected clamped usage: %+v", u)
	}
}
