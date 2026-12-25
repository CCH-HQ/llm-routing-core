// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages_test

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/tidwall/gjson"
)

func TestMidConversationInlineToolDefinitionRoundTrip(t *testing.T) {
	c := codec(t)
	body := `{"model":"claude-opus-5-6","max_tokens":1024,"messages":[` +
		`{"role":"user","content":[{"type":"text","text":"Check weather"}]},` +
		`{"role":"system","content":[` +
		`{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"get_weather","description":"Get weather","input_schema":{"type":"object","properties":{"city":{"type":"string"}}}}},"cache_control":{"type":"ephemeral"}},` +
		`{"type":"tool_addition","tool":{"type":"mcp_tool_reference","server_name":"github","name":"create_issue"}},` +
		`{"type":"tool_addition","tool":{"type":"mcp_toolset_reference","server_name":"slack"}},` +
		`{"type":"tool_removal","tool":{"type":"tool_reference","name":"legacy_tool"}},` +
		`{"type":"text","text":"Use get_weather."}` +
		`]}` +
		`]}`

	call := structure.Call{Model: "claude-opus-5-6", ClientCodec: "anthropic_messages"}
	req, warnings, err := c.DecodeRequest(call, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %+v", warnings)
	}

	w, encWarnings, err := c.EncodeRequest(call, req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	if len(encWarnings) != 0 {
		t.Fatalf("unexpected encode warnings: %+v", encWarnings)
	}

	out := w.Body
	if gjson.GetBytes(out, "system").Exists() {
		t.Fatalf("must not hoist mid-conversation system to top-level system: %s", out)
	}
	sysMsg := gjson.GetBytes(out, "messages.1")
	if sysMsg.Get("role").String() != "system" {
		t.Fatalf("messages[1].role = %q, want system (%s)", sysMsg.Get("role").String(), out)
	}
	if got := sysMsg.Get("content.#").Int(); got != 5 {
		t.Fatalf("messages[1].content len = %d, want 5 (%s)", got, out)
	}
	if got := sysMsg.Get("content.0.tool.type").String(); got != "tool_definition" {
		t.Fatalf("content[0].tool.type = %q, want tool_definition", got)
	}
	if got := sysMsg.Get("content.0.tool.definition.name").String(); got != "get_weather" {
		t.Fatalf("content[0].tool.definition.name = %q, want get_weather", got)
	}
	if got := sysMsg.Get("content.0.cache_control.type").String(); got != "ephemeral" {
		t.Fatalf("content[0].cache_control.type = %q, want ephemeral", got)
	}
	if got := sysMsg.Get("content.1.tool.type").String(); got != "mcp_tool_reference" {
		t.Fatalf("content[1].tool.type = %q, want mcp_tool_reference", got)
	}
	if got := sysMsg.Get("content.2.tool.type").String(); got != "mcp_toolset_reference" {
		t.Fatalf("content[2].tool.type = %q, want mcp_toolset_reference", got)
	}
	if got := sysMsg.Get("content.3.type").String(); got != "tool_removal" {
		t.Fatalf("content[3].type = %q, want tool_removal", got)
	}
	if got := sysMsg.Get("content.4.type").String(); got != "text" {
		t.Fatalf("content[4].type = %q, want text (preserving wire order)", got)
	}
	wantBeta := "mid-conversation-system-2026-04-07,inline-tools-2026-09-15"
	if got := w.Header.Get("anthropic-beta"); got != wantBeta {
		t.Fatalf("anthropic-beta = %q, want %q", got, wantBeta)
	}
}

func TestMidConversationSystemInterleavedMultiTextRoundTrip(t *testing.T) {
	c := codec(t)
	body := `{"model":"claude-opus-5-6","max_tokens":1024,"messages":[` +
		`{"role":"user","content":[{"type":"text","text":"Hi"}]},` +
		`{"role":"system","content":[` +
		`{"type":"tool_addition","tool":{"type":"tool_reference","name":"t0"}},` +
		`{"type":"text","text":"A"},` +
		`{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"t1","input_schema":{"type":"object"}}}},` +
		`{"type":"text","text":"B"},` +
		`{"type":"tool_removal","tool":{"type":"tool_reference","name":"t2"}}` +
		`]}` +
		`]}`

	call := structure.Call{Model: "claude-opus-5-6", ClientCodec: "anthropic_messages"}
	req, warnings, err := c.DecodeRequest(call, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected decode warnings: %+v", warnings)
	}

	w, encWarnings, err := c.EncodeRequest(call, req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	if len(encWarnings) != 0 {
		t.Fatalf("unexpected encode warnings: %+v", encWarnings)
	}
	out := w.Body
	if got := gjson.GetBytes(out, "messages.#").Int(); got != 2 {
		t.Fatalf("messages len = %d, want 2 (interleaved blocks stay in one system message): %s", got, out)
	}
	content := gjson.GetBytes(out, "messages.1.content").Array()
	if len(content) != 5 {
		t.Fatalf("messages[1].content len = %d, want 5: %s", len(content), out)
	}
	wantOrder := []struct {
		typ  string
		name string
		text string
	}{
		{"tool_addition", "t0", ""},
		{"text", "", "A"},
		{"tool_addition", "t1", ""},
		{"text", "", "B"},
		{"tool_removal", "t2", ""},
	}
	for i, want := range wantOrder {
		if got := content[i].Get("type").String(); got != want.typ {
			t.Fatalf("content[%d].type = %q, want %q (%s)", i, got, want.typ, out)
		}
		if want.text != "" && content[i].Get("text").String() != want.text {
			t.Fatalf("content[%d].text = %q, want %q", i, content[i].Get("text").String(), want.text)
		}
		if want.name != "" {
			gotName := content[i].Get("tool.name").String()
			if gotName == "" {
				gotName = content[i].Get("tool.definition.name").String()
			}
			if gotName != want.name {
				t.Fatalf("content[%d] tool name = %q, want %q (%s)", i, gotName, want.name, content[i].Raw)
			}
		}
	}
}
