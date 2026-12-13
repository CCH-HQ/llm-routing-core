// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaicompat

import (
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestEncodeStreamEventsCarriesModelOnEveryChatChunk(t *testing.T) {
	adapter := NewAdapter()
	encoded, err := adapter.EncodeStreamEvents(&canonical.StreamEvent{
		Type:           canonical.StreamEventDone,
		SourceProtocol: "gemini",
		Model:          "gemini-2.5-flash",
		Delta:          &canonical.StreamDelta{Text: "tail", StopReason: canonical.StopReasonEnd},
		Usage:          &canonical.Usage{InputTokens: 3, OutputTokens: 2, TotalTokens: 5},
	})
	if err != nil {
		t.Fatalf("EncodeStreamEvents: %v", err)
	}
	chunks := 0
	for _, frame := range encoded {
		if string(frame.Data) == "[DONE]" {
			continue
		}
		var chunk struct {
			Object string `json:"object"`
			Model  string `json:"model"`
		}
		if err := json.Unmarshal(frame.Data, &chunk); err != nil {
			t.Fatalf("decode %s: %v", frame.Data, err)
		}
		if chunk.Object != "chat.completion.chunk" || chunk.Model != "gemini-2.5-flash" {
			t.Fatalf("chunk = %s, want chat.completion.chunk with model gemini-2.5-flash", frame.Data)
		}
		chunks++
	}
	if chunks != 2 {
		t.Fatalf("chunks = %d, want content chunk and terminal chunk", chunks)
	}
}
