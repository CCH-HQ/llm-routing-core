// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge_test

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/bridge"
	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/anthropic"
	"github.com/CCH-HQ/llm-routing-core/protocol/gemini"
	"github.com/CCH-HQ/llm-routing-core/protocol/openaicompat"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

func mustBind(t *testing.T, inner protocol.Adapter, endpoint string) protocol.Adapter {
	t.Helper()
	bound, err := bridge.NewAdapter(inner).(*bridge.Adapter).ForEndpoint(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	return bound
}

func TestToolReferenceCrossProtocolAndRoundTrip(t *testing.T) {
	inbound := mustBind(t, anthropic.NewAdapter(), "anthropic.conversation.anthropic_messages.create")
	body := []byte(`{
		"model":"claude-sonnet-4-5",
		"max_tokens":128,
		"messages":[
			{"role":"user","content":[{"type":"text","text":"find matching tools"}]},
			{"role":"assistant","content":[{"type":"tool_use","id":"toolu_search_1","name":"tool_search","input":{"query":"weather"}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_search_1","content":[
				{"type":"text","text":"matched tools:"},
				{"type":"tool_reference","tool_name":"get_weather"},
				{"type":"tool_reference","tool_name":"get_forecast"}
			]}]}
		]
	}`)

	decode := func() *canonical.Request {
		t.Helper()
		req, err := inbound.DecodeRequest(body, nil)
		if err != nil {
			t.Fatalf("decode inbound anthropic: %v", err)
		}
		return req
	}

	antOut, err := inbound.EncodeRequest(decode())
	if err != nil {
		t.Fatalf("encode anthropic: %v", err)
	}
	content := gjson.GetBytes(antOut, "messages.2.content.0.content")
	if got := content.Get("1.type").String(); got != "tool_reference" || content.Get("1.tool_name").String() != "get_weather" {
		t.Fatalf("anthropic content[1] = %s, want tool_reference get_weather", content.Raw)
	}
	if got := content.Get("2.tool_name").String(); got != "get_forecast" {
		t.Fatalf("anthropic content[2].tool_name = %q, want get_forecast", got)
	}

	xaiAnt := mustBind(t, anthropic.NewAdapter(), "xai.conversation.anthropic_messages.create")
	narrowReq := decode()
	narrowReq.Model = "grok-4"
	narrowOut, err := xaiAnt.EncodeRequest(narrowReq)
	if err != nil {
		t.Fatalf("encode xai anthropic: %v", err)
	}
	narrowContent := gjson.GetBytes(narrowOut, "messages.2.content.0.content")
	if got := narrowContent.Get("1.type").String(); got != "text" || narrowContent.Get("1.text").String() != "[tool_reference: get_weather]" {
		t.Fatalf("narrow anthropic content[1] = %s, want text fallback", narrowContent.Raw)
	}
	hasAudit := false
	for _, a := range narrowReq.FieldAudit {
		if a.Kind == "transformed" {
			hasAudit = true
			break
		}
	}
	if !hasAudit {
		t.Fatalf("expected transformed FieldAudit on narrow anthropic endpoint, got %+v", narrowReq.FieldAudit)
	}

	targets := []struct {
		name     string
		adapter  protocol.Adapter
		endpoint string
		model    string
		textPath string
	}{
		{"openai_chat", openaicompat.NewAdapter(), "openai.conversation.chat_completions.create", "gpt-4o", "messages.2.content"},
		{"openai_responses", openairesponses.NewAdapter(), "openai.conversation.responses.create", "gpt-4o", "input.2.output"},
		{"gemini", gemini.NewAdapter(), "google.conversation.gemini_generate_content.create", "gemini-2.5-pro", "contents.2.parts.0.functionResponse.response.content"},
	}
	const wantText = "matched tools:\n[tool_reference: get_weather]\n[tool_reference: get_forecast]"
	for _, tc := range targets {
		t.Run(tc.name, func(t *testing.T) {
			outAdapter := mustBind(t, tc.adapter, tc.endpoint)
			cloned := decode()
			cloned.Model = tc.model
			wire, err := outAdapter.EncodeRequest(cloned)
			if err != nil {
				t.Fatalf("encode %s: %v", tc.name, err)
			}
			if got := gjson.GetBytes(wire, tc.textPath).String(); got != wantText {
				t.Fatalf("%s %s = %q, want %q (wire=%s)", tc.name, tc.textPath, got, wantText, wire)
			}
		})
	}
}
