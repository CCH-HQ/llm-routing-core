// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaicompat

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestDeepSeekV4PlusReasoningAndImageSupport(t *testing.T) {
	t.Parallel()
	reasoning := &canonical.ReasoningConfig{Mode: "enabled"}
	for _, model := range []string{"deepseek-v4", "deepseek-v5", "deepseek/deepseek-v5-pro"} {
		if !openAICompatibleRequiresAssistantReasoningContent(&canonical.Request{Model: model, Reasoning: reasoning}) {
			t.Errorf("%s should require assistant reasoning_content when reasoning is enabled", model)
		}
	}
	if openAICompatibleRequiresAssistantReasoningContent(&canonical.Request{Model: "deepseek-v3.2", Reasoning: reasoning}) {
		t.Error("deepseek-v3.2 should not match deepseek-v4+")
	}
	if openAICompatibleModelSupportsImageInput("deepseek-v4") {
		t.Error("deepseek-v4 should keep documented non-vision image disallowance")
	}
	if !openAICompatibleModelSupportsImageInput("deepseek-v5") {
		t.Error("future deepseek-v5 must not inherit deepseek-v4's non-vision disallowance")
	}
}
