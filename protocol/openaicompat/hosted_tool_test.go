package openaicompat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func encodeChatToolsForTest(t *testing.T, tools []canonical.Tool) (map[string]any, []byte) {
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
	var raw map[string]any
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v\n%s", err, encoded)
	}
	return raw, encoded
}

func TestEncodeRequestKeepsClientFunctionNamedWebSearch(t *testing.T) {
	params := map[string]any{
		"type":       "object",
		"properties": map[string]any{"query": map[string]any{"type": "string"}},
		"required":   []any{"query"},
	}
	for _, toolType := range []string{"", "function"} {
		raw, encoded := encodeChatToolsForTest(t, []canonical.Tool{{
			Type:        toolType,
			Name:        "web_search",
			Description: "Search the internal wiki.",
			Parameters:  params,
		}})
		if _, ok := raw["web_search_options"]; ok {
			t.Fatalf("type=%q: encoded = %s, want no web_search_options for a client function", toolType, encoded)
		}
		tools, _ := raw["tools"].([]any)
		if len(tools) != 1 {
			t.Fatalf("type=%q: encoded = %s, want one function tool", toolType, encoded)
		}
		tool, _ := tools[0].(map[string]any)
		fn, _ := tool["function"].(map[string]any)
		if tool["type"] != "function" || fn["name"] != "web_search" || fn["parameters"] == nil {
			t.Fatalf("type=%q: tool = %+v, want function web_search with parameters", toolType, tool)
		}
	}
}

func TestEncodeRequestSkipsWebFetchTool(t *testing.T) {
	raw, encoded := encodeChatToolsForTest(t, []canonical.Tool{
		{Type: "web_fetch_20250910", Name: "web_fetch", Config: map[string]any{"max_uses": 2}},
		{Type: "web_search_20250305", Name: "web_search", Config: map[string]any{"source_type": "gemini_google_search"}},
	})
	if tools, ok := raw["tools"]; ok {
		t.Fatalf("encoded = %s, want no tools[] entries (got %v)", encoded, tools)
	}
	if _, ok := raw["web_search_options"].(map[string]any); !ok {
		t.Fatalf("encoded = %s, want web_search_options", encoded)
	}
	if strings.Contains(string(encoded), "web_fetch") || strings.Contains(string(encoded), "gemini_google_search") {
		t.Fatalf("encoded = %s, want no web_fetch tool and no source_type leak", encoded)
	}
}
