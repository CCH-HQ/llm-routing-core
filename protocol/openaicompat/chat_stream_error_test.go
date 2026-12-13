// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaicompat

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestChatStreamKeepsErrorMetadataAndUsageInNativeFrames(t *testing.T) {
	adapter := NewAdapter()
	reader := adapter.NewStreamFrameReader()
	for _, tc := range []struct {
		name, wire string
		wantKind   canonical.StreamEventType
		wantTokens int64
	}{
		{name: "typed role rejection", wire: `{"error":{"type":"invalid_request_error","code":"unsupported_value","message":"System messages are not allowed","param":"messages[0].role"}}`, wantKind: canonical.StreamEventPing},
		{name: "numeric typed rejection with usage", wire: `{"error":{"type":"invalid_request_error","code":400,"message":"System messages are not allowed"},"choices":[],"usage":{"prompt_tokens":7,"completion_tokens":0,"total_tokens":7}}`, wantKind: canonical.StreamEventDelta, wantTokens: 7},
		{name: "other upstream error", wire: `{"error":{"type":"server_error","code":503,"message":"Temporarily unavailable"}}`, wantKind: canonical.StreamEventPing},
		{name: "unstructured optional metadata", wire: `{"error":{"type":{"name":"server_error"},"code":null,"message":["unavailable"]},"usage":{"prompt_tokens":4,"completion_tokens":1,"total_tokens":5}}`, wantKind: canonical.StreamEventDelta, wantTokens: 5},
		{name: "keepalive", wire: `{"choices":[]}`, wantKind: canonical.StreamEventPing},
		{name: "empty error is no error", wire: `{"error":{}}`, wantKind: canonical.StreamEventPing},
		{name: "usage only", wire: `{"error":null,"choices":[],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`, wantKind: canonical.StreamEventDelta, wantTokens: 3},
		{name: "choices with incidental error member", wire: `{"error":{"message":"annotation"},"choices":[{"index":0,"delta":{"content":"content"}}]}`, wantKind: canonical.StreamEventDelta},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(tc.wire)
			owned, err := adapter.DecodeStreamEvent("", raw)
			require.NoError(t, err)
			require.Len(t, owned, 1)
			preflight, ok := reader.ReadStreamFrame("", raw)
			require.True(t, ok)
			for _, event := range []*canonical.StreamEvent{owned[0], preflight} {
				require.Equal(t, tc.wantKind, event.Type)
				require.Nil(t, event.Error)
				if tc.wantTokens == 0 {
					require.Nil(t, event.Usage)
				} else {
					require.NotNil(t, event.Usage)
					require.Equal(t, tc.wantTokens, event.Usage.InputTokens+event.Usage.OutputTokens)
				}
				require.Equal(t, raw, []byte(event.RawData))
			}
		})
	}
}
