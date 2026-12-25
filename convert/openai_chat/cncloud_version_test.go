// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat

import "testing"

func TestCNCloudOpenVersionHelpers(t *testing.T) {
	t.Parallel()
	if !isCNGLMAtLeast("glm-5.3", 5, 3) || !isCNGLMAtLeast("glm-5-3", 5, 3) || !isCNGLMAtLeast("glm-5.4", 5, 3) || !isCNGLMAtLeast("glm-6", 5, 3) {
		t.Fatal("expected glm-5.3/5.4/6 to satisfy >= 5.3")
	}
	if isCNGLMAtLeast("glm-5.2", 5, 3) || !isCNGLMAtLeast("glm-5.2", 5, 2) || isCNGLMAtLeast("glm-5.1", 5, 2) {
		t.Fatal("glm 5.2 boundary mismatch")
	}
	if isCNGLMAtLeast("glm-5-0520", 5, 3) || isCNGLMAtLeast("glm-5-20260520", 5, 3) || !isCNGLMAtLeast("glm-5-0520", 5, 0) {
		t.Fatal("hyphenated date suffixes must not be parsed as minor versions")
	}
	if !isCNKimiKAtLeast("kimi-k3", 3) || !isCNKimiKAtLeast("kimi-k4", 3) || isCNKimiKAtLeast("kimi-k2.5", 3) {
		t.Fatal("kimi-k3+ boundary mismatch")
	}
	if !isCNMiniMaxMAtLeast("minimax-m3", 3) || !isCNMiniMaxMAtLeast("minimax-m4", 3) || isCNMiniMaxMAtLeast("minimax-m2.7", 3) {
		t.Fatal("minimax-m3+ boundary mismatch")
	}
	if !isDeepSeekV4OrNewerModel("deepseek-v4") || !isDeepSeekV4OrNewerModel("deepseek-v5") || isDeepSeekV4OrNewerModel("deepseek-v3.2") {
		t.Fatal("deepseek-v4+ boundary mismatch")
	}
	if !isInfiniAIThinkingTypeOnlyModel("minimax-m4") || !isInfiniAIRejectsThinkingDisabledModel("glm-5.4") || !isInfiniAIRejectsThinkingDisabledModel("glm-6") {
		t.Fatal("InfiniAI open version helpers must cover future minimax-m4 and glm-5.4/glm-6")
	}
}
