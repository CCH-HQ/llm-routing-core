// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"testing"
)

func TestProjectCapabilitiesWebsocket(t *testing.T) {
	cases := []struct {
		endpoint string
		want     bool
	}{
		{"openai.conversation.responses.create", true},
		{"openai.realtime.session.connect", true},
		{"google.realtime.connect", true},
		{"openai.conversation.chat_completions.create", false},
		{"xai.conversation.responses.create", false},
		{"anthropic.conversation.anthropic_messages.create", false},
	}
	for _, tc := range cases {
		t.Run(tc.endpoint, func(t *testing.T) {
			resolved, err := ResolveOutbound(tc.endpoint)
			if err != nil {
				t.Fatal(err)
			}
			if resolved.SupportsWebsocket != tc.want {
				t.Fatalf("Resolved.SupportsWebsocket = %v, want %v", resolved.SupportsWebsocket, tc.want)
			}
			caps, err := ProjectCapabilities(resolved)
			if err != nil {
				t.Fatal(err)
			}
			if caps.Supports(CapabilityWebsocket) != tc.want {
				t.Fatalf("ProjectCapabilities websocket = %v, want %v", caps.Supports(CapabilityWebsocket), tc.want)
			}
		})
	}
}

func TestWebSocketVariant(t *testing.T) {
	responses, ok := Endpoint("openai.conversation.responses.create")
	if !ok {
		t.Fatal("responses endpoint missing")
	}
	variant, ok := WebSocketVariant(responses)
	if !ok || variant.Key != "openai.conversation.responses.create~websocket" || TransportOf(variant) != TransportWebSocket {
		t.Fatalf("WebSocketVariant(responses) = %v, %v", variant, ok)
	}
	if _, ok := WebSocketVariant(variant); ok {
		t.Fatal("the websocket variant itself has no further variant")
	}
	chat, ok := Endpoint("openai.conversation.chat_completions.create")
	if !ok {
		t.Fatal("chat endpoint missing")
	}
	if _, ok := WebSocketVariant(chat); ok {
		t.Fatal("chat completions has no websocket variant")
	}
	if _, ok := WebSocketVariant(nil); ok {
		t.Fatal("nil endpoint has no variant")
	}
}
