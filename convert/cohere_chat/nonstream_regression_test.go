// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package coherechat_test

import (
	"math"
	"testing"

	"github.com/tidwall/gjson"

	coherechat "github.com/CCH-HQ/llm-routing-core/convert/cohere_chat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestCohereParseUsageClampsNegativeAndOverflowingNumbers(t *testing.T) {
	u := coherechat.ParseUsage(gjson.Parse(`{
		"tokens": {"input_tokens": 1e30, "output_tokens": -8},
		"cached_tokens": -4
	}`))
	if got := structure.Deref(u.InputTokens.Total); got != math.MaxInt64 {
		t.Fatalf("InputTokens.Total = %d, want MaxInt64", got)
	}
	if got := structure.Deref(u.InputTokens.CacheRead); got != 0 {
		t.Fatalf("InputTokens.CacheRead = %d, want 0", got)
	}
	if got := structure.Deref(u.OutputTokens.Total); got != 0 {
		t.Fatalf("OutputTokens.Total = %d, want 0", got)
	}
}
