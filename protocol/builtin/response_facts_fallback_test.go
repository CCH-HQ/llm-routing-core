// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"net/http"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func TestResponseFactsReadersFallBackWhenGJSONRejectsBody(t *testing.T) {
	registry := NewRegistry()
	responses := map[string]string{
		"anthropic":       "{\"id\":\"msg_1\",\"content\":[{\"type\":\"text\",\"text\":\"a\x01b\"}],\"usage\":{\"input_tokens\":1}}",
		"openaicompat":    "{\"id\":\"c\",\"choices\":[{\"message\":{\"content\":\"a\tb\"},\"finish_reason\":\"stop\"}]}",
		"openairesponses": "{\"id\":\"r\",\"output\":[{\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"a\nb\"}]}]}",
		"gemini":          "{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"a\x1fb\"}]}}]}",
	}
	for name, response := range responses {
		adapter, ok := registry.Get(name)
		if !ok {
			t.Fatalf("missing adapter %s", name)
		}
		body := []byte(response)
		if _, err := adapter.DecodeResponse(body, http.Header{}); err != nil {
			t.Fatalf("%s: precondition: DecodeResponse accepts the body: %v", name, err)
		}
		if resp, handled, err := adapter.(protocol.ResponseFactsReader).ReadResponseFacts(body, http.Header{}); handled || resp != nil || err != nil {
			t.Fatalf("%s response: handled=%v resp=%v err=%v, want fallback", name, handled, resp != nil, err)
		}
	}
}
