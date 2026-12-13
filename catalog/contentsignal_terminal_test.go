// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestContentFrameTerminatesOnTerminalEventCarryingContent(t *testing.T) {
	tests := []struct {
		name       string
		endpoint   string
		event      string
		data       string
		terminates bool
	}{
		{"生图最终图像", "openai.image.generate", "image_generation.completed", `{"type":"image_generation.completed","b64_json":"iVBORw0KGgo=","output_format":"png"}`, true},
		{"生图最终图像(无事件名)", "openai.image.generate", "", `{"type":"image_generation.completed","b64_json":"iVBORw0KGgo=","output_format":"png"}`, true},
		{"生图渐进预览", "openai.image.generate", "image_generation.partial_image", `{"type":"image_generation.partial_image","b64_json":"R0lGODlh","partial_image_index":0}`, false},
		{"改图最终图像", "openai.image.edit", "image_edit.completed", `{"type":"image_edit.completed","b64_json":"iVBORw0KGgo="}`, true},
		{"改图渐进预览", "openai.image.edit", "image_edit.partial_image", `{"type":"image_edit.partial_image","b64_json":"R0lGODlh","partial_image_index":0}`, false},
		{"转写完成", "openai.audio.transcribe", "transcript.text.done", `{"type":"transcript.text.done","text":"hello world"}`, true},
		{"转写增量", "openai.audio.transcribe", "transcript.text.delta", `{"type":"transcript.text.delta","delta":"hello"}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			signal := &MustEndpoint(tt.endpoint).ContentSignal
			require.Equal(t, FrameContent, ClassifyFrame(signal, tt.event, []byte(tt.data)))
			require.Equal(t, tt.terminates, ContentFrameTerminates(signal, tt.event, []byte(tt.data)))
		})
	}
}

func TestContentFrameTerminatesIgnoresOrdinaryContent(t *testing.T) {
	signal := &MustEndpoint("anthropic.conversation.anthropic_messages.create").ContentSignal
	data := []byte(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"你好"}}`)
	require.False(t, ContentFrameTerminates(signal, "content_block_delta", data))
}
