// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStreamSynthesizableAudio(t *testing.T) {
	for _, tc := range []struct {
		inbound, outbound, endpoint string
		want                        bool
	}{
		{"audio", "audio", "elevenlabs.audio.speech", true},
		{"audio", "audio", "deepgram.audio.speech", true},
		{"audio", "audio", "xai.audio.speech", true},
		{"audio", "audio", "elevenlabs.audio.transcribe", true},
		{"audio", "audio", "deepgram.audio.transcribe", true},
		{"audio", "audio", "volcspeech.audio.transcribe~flash", true},
		{"audio", "audio", "dashscope.audio.transcribe", false},
		{"audio", "audio", "assemblyai.audio.transcribe", false},
		{"audio", "audio", "openai.audio.translate", false},
		{"audio", "audio", "elevenlabs.audio.music", false},
		{"audio", "audio", "no.such.endpoint", false},
		{"conversation", "audio", "elevenlabs.audio.speech", false},
		{"audio", "image", "openai.image.generate", false},
		{"image", "image", "openai.image.generate", true},
		{"conversation", "image", "openai.image.generate", true},
	} {
		require.Equal(t, tc.want, StreamSynthesizable(tc.inbound, tc.outbound, tc.endpoint), "%s → %s (%s)", tc.inbound, tc.outbound, tc.endpoint)
	}
}
