// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// TestChunkEncoderDirectEncodeEventDropsInterruptedToolCall locks BE-048(2) directly on chunkEncoder.EncodeEvent.
func TestChunkEncoderDirectEncodeEventDropsInterruptedToolCall(t *testing.T) {
	enc := newChunkEncoder(structure.Call{Model: "gpt-4o", Streaming: true})
	startOut := &structure.StreamEncodeOutput{FinishCarrier: -1}
	if err := enc.EncodeEvent(&composite.StreamEvent{
		LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:     v4.LanguageModelStreamPartTypeToolInputStart,
			ID:       structure.Ptr("call_cut"),
			ToolName: structure.Ptr("fn"),
		},
	}, startOut); err != nil {
		t.Fatal(err)
	}
	callOut := &structure.StreamEncodeOutput{FinishCarrier: -1}
	if err := enc.EncodeEvent(&composite.StreamEvent{
		LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:       v4.LanguageModelStreamPartTypeToolCall,
			ToolCallID: structure.Ptr("call_cut"),
			ToolName:   structure.Ptr("fn"),
			Input:      structure.Ptr("{}"),
		},
		Interrupted: true,
	}, callOut); err != nil {
		t.Fatal(err)
	}
	if len(callOut.Frames) != 0 {
		t.Fatalf("chunkEncoder emitted frames on Interrupted ToolCall: %+v", callOut.Frames)
	}
}
