package openairesponses

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func encodeResponsesToolsForTest(t *testing.T, tools []canonical.Tool) []map[string]any {
	t.Helper()
	req := &canonical.Request{
		Model: "gpt-5",
		Messages: []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "Find the latest release notes."}},
		}},
		Tools: tools,
	}
	encoded, err := NewAdapter().EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Tools []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v\n%s", err, encoded)
	}
	return raw.Tools
}

func TestEncodeRequestKeepsClientFunctionNamedWebSearch(t *testing.T) {
	params := map[string]any{
		"type":       "object",
		"properties": map[string]any{"query": map[string]any{"type": "string"}},
		"required":   []any{"query"},
	}
	for _, toolType := range []string{"", "function"} {
		tools := encodeResponsesToolsForTest(t, []canonical.Tool{{
			Type:        toolType,
			Name:        "web_search",
			Description: "Search the internal wiki.",
			Parameters:  params,
		}})
		if len(tools) != 1 {
			t.Fatalf("type=%q: tools = %+v, want one function tool", toolType, tools)
		}
		if tools[0]["type"] != "function" || tools[0]["name"] != "web_search" {
			t.Fatalf("type=%q: tool = %+v, want function web_search", toolType, tools[0])
		}
		if _, ok := tools[0]["parameters"].(map[string]any); !ok {
			t.Fatalf("type=%q: tool = %+v, want parameters kept", toolType, tools[0])
		}
	}
}

func TestEncodeRequestWebSearchToolTypeIsValid(t *testing.T) {
	cases := []struct {
		name   string
		tool   canonical.Tool
		wantTy string
	}{
		{name: "chat_source", tool: canonical.Tool{Type: "web_search_20250305", Name: "web_search", Config: map[string]any{"source_type": "openai_chat_web_search_options"}}, wantTy: "web_search"},
		{name: "gemini_google_search", tool: canonical.Tool{Type: "web_search_20250305", Name: "web_search", Config: map[string]any{"source_type": "gemini_google_search"}}, wantTy: "web_search"},
		{name: "gemini_google_search_retrieval", tool: canonical.Tool{Type: "web_search_20250305", Name: "web_search", Config: map[string]any{"source_type": "gemini_google_search_retrieval"}}, wantTy: "web_search"},
		{name: "anthropic_source", tool: canonical.Tool{Type: "web_search_20250305", Name: "web_search"}, wantTy: "web_search"},
		{name: "anthropic_source_20260209", tool: canonical.Tool{Type: "web_search_20260209", Name: "web_search"}, wantTy: "web_search"},
		{name: "responses_source_dated_preview", tool: canonical.Tool{Type: "web_search_20250305", Name: "web_search", Config: map[string]any{"source_type": "web_search_preview_2025_03_11"}}, wantTy: "web_search_preview_2025_03_11"},
		{name: "responses_source_web_search", tool: canonical.Tool{Type: "web_search_20250305", Name: "web_search", Config: map[string]any{"source_type": "web_search"}}, wantTy: "web_search"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tools := encodeResponsesToolsForTest(t, []canonical.Tool{tc.tool})
			if len(tools) != 1 || tools[0]["type"] != tc.wantTy {
				t.Fatalf("tools = %+v, want one tool with type %q", tools, tc.wantTy)
			}
		})
	}
}

func TestEncodeRequestSkipsWebFetchTool(t *testing.T) {
	tools := encodeResponsesToolsForTest(t, []canonical.Tool{
		{Type: "web_fetch_20250910", Name: "web_fetch", Config: map[string]any{"max_uses": 2}},
		{Type: "web_search_20250305", Name: "web_search"},
	})
	if len(tools) != 1 || tools[0]["type"] != "web_search" {
		t.Fatalf("tools = %+v, want only the web search tool", tools)
	}
}

func TestDecodeRequestWebSearchCallInputItemDoesNotBecomeEmptyUserMessage(t *testing.T) {
	body := []byte(`{
		"model":"gpt-5",
		"input":[
			{"role":"user","content":"What changed in the latest release?"},
			{"type":"web_search_call","id":"ws_0123456789abcdef","status":"completed","action":{"type":"search","query":"latest release notes"}},
			{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"The latest release adds search."}]},
			{"role":"user","content":"Summarize it in one line."}
		]
	}`)
	a := NewAdapter()
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	var roles []canonical.Role
	for _, msg := range req.Messages {
		if msg.Role == canonical.RoleSystemInstruction {
			continue
		}
		if len(msg.Content) == 0 {
			t.Fatalf("Messages = %+v, want no empty message for web_search_call", req.Messages)
		}
		roles = append(roles, msg.Role)
	}
	wantRoles := []canonical.Role{canonical.RoleUser, canonical.RoleAssistant, canonical.RoleAssistant, canonical.RoleUser}
	if len(roles) != len(wantRoles) {
		t.Fatalf("roles = %v, want %v", roles, wantRoles)
	}
	for i := range wantRoles {
		if roles[i] != wantRoles[i] {
			t.Fatalf("roles = %v, want %v", roles, wantRoles)
		}
	}
	var call *canonical.ServerToolCall
	for _, msg := range req.Messages {
		for _, block := range msg.Content {
			if block.Type == canonical.ContentTypeServerToolCall {
				call = block.ServerToolCall
			}
		}
	}
	if call == nil || call.ID != "ws_0123456789abcdef" || call.Kind != canonical.ServerToolWebSearch || call.Action != "search" ||
		string(call.Input) != `{"query":"latest release notes"}` || call.ExecutedBy != canonical.ServerToolExecutedByUpstream ||
		call.NativeProtocol != "openairesponses" || len(call.Native) == 0 {
		t.Fatalf("server tool call = %+v", call)
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	if strings.Contains(string(encoded), `"content":[]`) {
		t.Fatalf("encoded request contains an empty message placeholder: %s", encoded)
	}
	if !strings.Contains(string(encoded), `{"type":"web_search_call","id":"ws_0123456789abcdef","status":"completed","action":{"type":"search","query":"latest release notes"}}`) {
		t.Fatalf("web_search_call must be written back verbatim: %s", encoded)
	}
}

func TestDecodeWebSearchCallInputKinds(t *testing.T) {
	open := DecodeWebSearchCallInput([]byte(`{"type":"web_search_call","id":"ws_cchp_abc","action":{"type":"open_page","url":"https://example.com"}}`))
	if call := open.ServerToolCall; call.Kind != canonical.ServerToolWebFetch || string(call.Input) != `{"url":"https://example.com"}` ||
		call.ExecutedBy != canonical.ServerToolExecutedByGateway || open.ItemID != "ws_cchp_abc" {
		t.Fatalf("open_page call = %+v", call)
	}
	odd := DecodeWebSearchCallInput([]byte(`{"type":"web_search_call","id":1,"action":"x"}`))
	if call := odd.ServerToolCall; call.Kind != canonical.ServerToolWebSearch || string(call.Input) != `{"query":""}` {
		t.Fatalf("tolerant call = %+v", call)
	}
}

func TestEncodeRequestToolsOmitEmptyFunctionObject(t *testing.T) {
	tools := encodeResponsesToolsForTest(t, []canonical.Tool{
		{Type: "web_search_20250305", Name: "web_search"},
		{Name: "lookup", Description: "Look up a page.", Parameters: map[string]any{"type": "object"}},
	})
	if len(tools) != 2 {
		t.Fatalf("tools = %+v, want web_search + function", tools)
	}
	for _, tool := range tools {
		if _, ok := tool["function"]; ok {
			t.Fatalf("tool %+v carries a function object", tool)
		}
	}

	req, err := NewAdapter().DecodeRequest([]byte(`{"model":"gpt-5","input":"hi","tools":[{"type":"function","function":{"name":"lookup","description":"Look up a page.","parameters":{"type":"object"}}}]}`), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.Tools) != 1 || req.Tools[0].Name != "lookup" || req.Tools[0].Description != "Look up a page." || req.Tools[0].Parameters == nil {
		t.Fatalf("decoded tools = %+v, want lookup from the nested function object", req.Tools)
	}
}
