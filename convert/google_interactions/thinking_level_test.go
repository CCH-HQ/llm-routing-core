// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googleinteractions_test

import "testing"

func TestThinkingLevelSpelling(t *testing.T) {
	clients := []struct{ name, codec, endpoint, body string }{
		{"generateContent enum name", "google_generate_content", generateKey,
			`{"contents":[{"role":"user","parts":[{"text":"Is the lamp on?"}]}],"generationConfig":{"thinkingConfig":{"thinkingLevel":"LOW"}}}`},
		{"generateContent lower case", "google_generate_content", generateKey,
			`{"contents":[{"role":"user","parts":[{"text":"Is the lamp on?"}]}],"generationConfig":{"thinkingConfig":{"thinkingLevel":"low"}}}`},
		{"interactions lower case", codecID, createKey,
			`{"model":"gemini-3-flash-preview","input":"Is the lamp on?","generation_config":{"thinking_level":"low"}}`},
		{"interactions upper case", codecID, createKey,
			`{"model":"gemini-3-flash-preview","input":"Is the lamp on?","generation_config":{"thinking_level":"LOW"}}`},
		{"chat reasoning effort", "openai_chat", "openai.conversation.chat_completions.create",
			`{"model":"gpt-5","reasoning_effort":"low","messages":[{"role":"user","content":"Is the lamp on?"}]}`},
	}
	for _, client := range clients {
		req := decodeRequest(t, client.codec, client.endpoint, client.body)
		for _, v := range googleVersions {
			generate := encodeRequest(t, "google_generate_content", v.generate, client.codec, req, false)
			if got := generate.Get("generationConfig.thinkingConfig.thinkingLevel").String(); got != "LOW" {
				t.Fatalf("%s -> %s: thinkingLevel = %q, want LOW\n%s", client.name, v.generate, got, generate.Raw)
			}
			interactions := encodeRequest(t, codecID, v.interactions, client.codec, req, false)
			if got := interactions.Get("generation_config.thinking_level").String(); got != "low" {
				t.Fatalf("%s -> %s: thinking_level = %q, want low\n%s", client.name, v.interactions, got, interactions.Raw)
			}
		}
	}
}
