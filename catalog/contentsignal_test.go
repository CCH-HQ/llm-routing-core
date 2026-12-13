// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestElevenLabsTranscriptionContent(t *testing.T) {
	signal := &MustEndpoint("elevenlabs.audio.transcribe").ContentSignal
	require.Equal(t, BodyContent, ClassifyBody(signal, []byte(`{"text":"mono"}`)))
	require.Equal(t, BodyContent, ClassifyBody(signal, []byte(`{"transcripts":[{"text":""},{"text":"right channel"}]}`)))
	require.Equal(t, BodyMissingContent, ClassifyBody(signal, []byte(`{"transcripts":[{"text":""}]}`)))
	require.Equal(t, BodyError, ClassifyBody(signal, []byte(`{"detail":"failed","transcripts":[{"text":"partial"}]}`)))
}

func TestInteractionsV1ContinuationAndToolResults(t *testing.T) {
	signal := &MustEndpoint("google.conversation.interactions.create~v1").ContentSignal
	require.Equal(t, BodyAcceptedEmpty, ClassifyBody(signal, []byte(`{"status":"requires_continuation","continuation_token":"next"}`)))
	require.Equal(t, BodyContent, ClassifyBody(signal, []byte(`{"status":"completed","steps":[{"type":"code_execution_result","result":[{"type":"audio","data":"YQ=="}]}]}`)))
	require.Equal(t, BodyMissingContent, ClassifyBody(signal, []byte(`{"status":"completed","steps":[]}`)))
}

func TestMatchesAcceptedEmpty(t *testing.T) {
	tests := []struct {
		name     string
		endpoint string
		data     string
		want     bool
	}{
		{
			name:     "gemini MAX_TOKENS accepted",
			endpoint: "google.conversation.gemini_generate_content.create",
			data:     `{"candidates":[{"content":{"parts":[]},"finishReason":"MAX_TOKENS"}]}`,
			want:     true,
		},
		{
			name:     "gemini STOP rejected",
			endpoint: "google.conversation.gemini_generate_content.create",
			data:     `{"candidates":[{"content":{"parts":[]},"finishReason":"STOP"}]}`,
			want:     false,
		},
		{
			name:     "anthropic message_delta refusal accepted",
			endpoint: "anthropic.conversation.anthropic_messages.create",
			data:     `{"type":"message_delta","delta":{"stop_reason":"refusal"}}`,
			want:     true,
		},
		{
			name:     "anthropic body refusal accepted",
			endpoint: "anthropic.conversation.anthropic_messages.create",
			data:     `{"stop_reason":"refusal"}`,
			want:     true,
		},
		{
			name:     "anthropic end_turn rejected",
			endpoint: "anthropic.conversation.anthropic_messages.create",
			data:     `{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`,
			want:     false,
		},
		{
			name:     "responses queued accepted",
			endpoint: "openai.conversation.responses.create",
			data:     `{"type":"response.completed","response":{"status":"queued"}}`,
			want:     true,
		},
		{
			name:     "responses in_progress accepted",
			endpoint: "openai.conversation.responses.create",
			data:     `{"type":"response.completed","response":{"status":"in_progress"}}`,
			want:     true,
		},
		{
			name:     "responses incomplete accepted",
			endpoint: "openai.conversation.responses.create",
			data:     `{"type":"response.incomplete","response":{"status":"incomplete"}}`,
			want:     true,
		},
		{
			name:     "responses completed rejected",
			endpoint: "openai.conversation.responses.create",
			data:     `{"type":"response.completed","response":{"status":"completed"}}`,
			want:     false,
		},
		{
			name:     "interactions requires_action accepted",
			endpoint: "google.conversation.interactions.create",
			data:     `{"event_type":"interaction.completed","interaction":{"status":"requires_action"}}`,
			want:     true,
		},
		{
			name:     "interactions incomplete accepted",
			endpoint: "google.conversation.interactions.create",
			data:     `{"event_type":"interaction.completed","interaction":{"status":"incomplete"}}`,
			want:     true,
		},
		{
			name:     "interactions completed rejected",
			endpoint: "google.conversation.interactions.create",
			data:     `{"event_type":"interaction.completed","interaction":{"status":"completed"}}`,
			want:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			signal := &MustEndpoint(tt.endpoint).ContentSignal
			require.Equal(t, tt.want, MatchesAcceptedEmpty(signal, []byte(tt.data)))
		})
	}
	require.False(t, MatchesAcceptedEmpty(nil, []byte(`{"stop_reason":"refusal"}`)))
}
