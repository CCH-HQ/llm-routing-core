// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"context"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog/requestfacts"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

func TestEncryptedFunctionCallOutputParts(t *testing.T) {
	body := []byte(`{"model":"gpt-5","input":[` +
		`{"type":"function_call","call_id":"call_1","name":"mcp","arguments":"{}"},` +
		`{"type":"function_call_output","call_id":"call_1","output":[{"type":"encrypted_content","encrypted_content":"enc-only"}]},` +
		`{"type":"function_call","call_id":"call_2","name":"mcp","arguments":"{}"},` +
		`{"type":"custom_tool_call_output","call_id":"call_2","output":[{"type":"input_text","text":"plain"},{"type":"encrypted_content","encrypted_content":"enc-mixed"}]}` +
		`]}`)
	adapter := NewAdapter()
	ep := protocoltest.ConversationEndpoint("openairesponses")
	if !protocol.ReadsRequestOnDemand(ep, adapter, body) {
		t.Fatal("the ingress must read the request on demand")
	}
	facts, err := requestfacts.Extract(context.Background(), requestfacts.Request{Endpoint: ep, ContentType: "application/json", Body: body}, requestfacts.Options{})
	if err != nil {
		t.Fatalf("request facts: %v", err)
	}
	if !facts.HasEncryptedHistory() {
		t.Fatal("encrypted tool output parts must mark encrypted history")
	}
	if diff := protocoltest.CompareRequestView(adapter, body, nil, openairesponsesViewOptions); diff != "" {
		t.Fatal(diff)
	}
	req, err := adapter.DecodeRequest(body, nil)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	var results []string
	for _, message := range req.Messages {
		for _, block := range message.Content {
			if block.ToolResult != nil {
				results = append(results, block.ToolResult.Content)
			}
		}
	}
	if len(results) != 2 || results[0] != canonical.UnavailableToolOutputText || results[1] != "plain" {
		t.Fatalf("tool results = %q", results)
	}
}
