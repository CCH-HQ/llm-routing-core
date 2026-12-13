package gemini

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func geminiHostedToolHeaders() http.Header {
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/gemini-2.5-flash:generateContent")
	return headers
}

func encodeGeminiToolsForTest(t *testing.T, tools []canonical.Tool) ([]map[string]any, []byte) {
	t.Helper()
	req := &canonical.Request{
		Model: "gemini-2.5-flash",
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
	return raw.Tools, encoded
}

func TestEncodeRequestKeepsClientFunctionNamedWebSearch(t *testing.T) {
	params := map[string]any{
		"type":       "object",
		"properties": map[string]any{"query": map[string]any{"type": "string"}},
		"required":   []any{"query"},
	}
	for _, toolType := range []string{"", "function"} {
		tools, encoded := encodeGeminiToolsForTest(t, []canonical.Tool{{
			Type:        toolType,
			Name:        "web_search",
			Description: "Search the internal wiki.",
			Parameters:  params,
		}})
		if len(tools) != 1 {
			t.Fatalf("type=%q: encoded = %s, want one tool", toolType, encoded)
		}
		if _, ok := tools[0]["googleSearch"]; ok {
			t.Fatalf("type=%q: encoded = %s, want no googleSearch for a client function", toolType, encoded)
		}
		decls, _ := tools[0]["functionDeclarations"].([]any)
		if len(decls) != 1 {
			t.Fatalf("type=%q: encoded = %s, want one function declaration", toolType, encoded)
		}
		decl, _ := decls[0].(map[string]any)
		if decl["name"] != "web_search" || decl["parameters"] == nil {
			t.Fatalf("type=%q: declaration = %+v, want web_search with parameters", toolType, decl)
		}
	}
}

func TestDecodeRequestHostedToolsAcceptBothKeyStyles(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "camel_case",
			body: `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"tools":[{"googleSearch":{"excludeDomains":["spam.example"]}},{"googleSearchRetrieval":{}},{"urlContext":{}}]}`,
		},
		{
			name: "snake_case",
			body: `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"tools":[{"google_search":{"exclude_domains":["spam.example"]}},{"google_search_retrieval":{}},{"url_context":{}}]}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, err := NewAdapter().DecodeRequest([]byte(tc.body), geminiHostedToolHeaders())
			if err != nil {
				t.Fatalf("DecodeRequest: %v", err)
			}
			if len(req.Tools) != 3 {
				t.Fatalf("Tools = %+v, want googleSearch + googleSearchRetrieval + urlContext", req.Tools)
			}
			search := req.Tools[0]
			if search.Type != "web_search_20250305" || search.Name != "web_search" || search.Config["source_type"] != "gemini_google_search" {
				t.Fatalf("Tools[0] = %+v, want canonical web search from google_search", search)
			}
			blocked, ok := search.Config["blocked_domains"].([]string)
			if !ok || len(blocked) != 1 || blocked[0] != "spam.example" {
				t.Fatalf("blocked_domains = %+v, want spam.example", search.Config["blocked_domains"])
			}
			if retrieval := req.Tools[1]; retrieval.Type != "web_search_20250305" || retrieval.Config["source_type"] != "gemini_google_search_retrieval" {
				t.Fatalf("Tools[1] = %+v, want canonical web search from google_search_retrieval", retrieval)
			}
			fetch := req.Tools[2]
			if fetch.Type != "web_fetch_20250910" || fetch.Name != "web_fetch" || fetch.Config["source_type"] != "gemini_url_context" {
				t.Fatalf("Tools[2] = %+v, want canonical web_fetch from url_context", fetch)
			}
			if canonical.HostedToolKind(fetch) != canonical.ServerToolWebFetch {
				t.Fatalf("HostedToolKind(%+v) = %q, want web_fetch", fetch, canonical.HostedToolKind(fetch))
			}
		})
	}
}

func TestDecodeRequestFunctionDeclarationsSnakeCase(t *testing.T) {
	body := `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"tools":[{"function_declarations":[{"name":"lookup","description":"Look up a ticket.","parameters":{"type":"OBJECT","properties":{"id":{"type":"STRING"}}}}]}]}`
	req, err := NewAdapter().DecodeRequest([]byte(body), geminiHostedToolHeaders())
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.Tools) != 1 || req.Tools[0].Name != "lookup" || req.Tools[0].Parameters == nil {
		t.Fatalf("Tools = %+v, want function lookup", req.Tools)
	}
}

func TestEncodeRequestWebFetchBecomesURLContext(t *testing.T) {
	tools, encoded := encodeGeminiToolsForTest(t, []canonical.Tool{
		{Type: "web_search_20250305", Name: "web_search"},
		{Type: "web_fetch_20250910", Name: "web_fetch", Config: map[string]any{"max_uses": 2}},
	})
	if len(tools) != 2 {
		t.Fatalf("encoded = %s, want googleSearch + urlContext", encoded)
	}
	if _, ok := tools[0]["googleSearch"].(map[string]any); !ok {
		t.Fatalf("tools[0] = %+v, want googleSearch", tools[0])
	}
	if ctx, ok := tools[1]["urlContext"].(map[string]any); !ok || len(ctx) != 0 {
		t.Fatalf("tools[1] = %+v, want urlContext:{}", tools[1])
	}
	if strings.Contains(string(encoded), "functionDeclarations") {
		t.Fatalf("encoded = %s, want no functionDeclarations for hosted tools", encoded)
	}
}

func TestDecodeEncodeRequestURLContextRoundTrip(t *testing.T) {
	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"tools":[{"url_context":{}}]}`), geminiHostedToolHeaders())
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	if !strings.Contains(string(encoded), `"urlContext":{}`) {
		t.Fatalf("encoded = %s, want urlContext:{}", encoded)
	}
}

func TestDecodeRequestToolConfigSnakeCase(t *testing.T) {
	body := `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"tools":[{"google_search":{}}],"tool_config":{"function_calling_config":{"mode":"ANY"}}}`
	req, err := NewAdapter().DecodeRequest([]byte(body), geminiHostedToolHeaders())
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.ToolChoice == nil || req.ToolChoice.Type != "any" {
		t.Fatalf("ToolChoice = %+v, want any from tool_config.function_calling_config", req.ToolChoice)
	}
	for _, field := range req.UnknownFields {
		if strings.Contains(field.WirePath, "tool_config") {
			t.Fatalf("tool_config reported as unknown: %+v", req.UnknownFields)
		}
	}
}
