package anthropic

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestServerToolBlocksRoundTripNatively(t *testing.T) {
	body := `{"model":"claude-sonnet-4-5","max_tokens":64,"messages":[` +
		`{"role":"user","content":"q"},` +
		`{"role":"assistant","content":[` +
		`{"type":"server_tool_use","id":"srvtoolu_01","name":"web_search","input":{"query":"go"}},` +
		`{"type":"web_search_tool_result","tool_use_id":"srvtoolu_01","content":[{"type":"web_search_result","url":"https://go.dev","title":"Go","encrypted_content":"EqAB","page_age":"May 1, 2026"}]},` +
		`{"type":"text","text":"Go is fast."}]}]}`
	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(body), nil)
	if err != nil {
		t.Fatal(err)
	}
	blocks := req.Messages[1].Content
	call, result := blocks[0].ServerToolCall, blocks[1].ServerToolResult
	if call == nil || call.Kind != canonical.ServerToolWebSearch || string(call.Input) != `{"query":"go"}` || call.NativeProtocol != "anthropic" {
		t.Fatalf("call = %+v", call)
	}
	if result == nil || result.CallID != "srvtoolu_01" || len(result.Results) != 1 || result.Results[0].Encrypted != "EqAB" || result.Results[0].PageAge != "May 1, 2026" {
		t.Fatalf("result = %+v", result)
	}
	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"type":"server_tool_use"`, `"id":"srvtoolu_01"`, `"type":"web_search_tool_result"`, `"tool_use_id":"srvtoolu_01"`, `"encrypted_content":"EqAB"`} {
		if !strings.Contains(string(encoded), want) {
			t.Fatalf("encoded request missing %s: %s", want, encoded)
		}
	}

	view := a.ReadRequestView([]byte(body), nil)
	if view.Messages[1].Blocks[0].Type != canonical.ContentTypeServerToolCall || view.Messages[1].Blocks[1].Type != canonical.ContentTypeServerToolResult {
		t.Fatalf("view blocks = %+v", view.Messages[1].Blocks)
	}
}

func TestEncodeGatewayServerToolResponse(t *testing.T) {
	citation := canonical.Citation{
		Type: "web_search_result_location", URL: "https://go.dev", Title: "Go", SourceProtocol: canonical.CitationSourceGateway,
		Raw:        json.RawMessage(`{"type":"web_search_result_location","url":"https://go.dev","title":"Go","cited_text":"fast","encrypted_index":"cchpws1_x"}`),
		StartIndex: 0, EndIndex: 11, HasRange: true,
	}
	resp := &canonical.Response{ID: "msg_1", Model: "m", StopReason: canonical.StopReasonEnd,
		Usage: canonical.Usage{InputTokens: 10, OutputTokens: 3, WebSearchCalls: 1, WebFetchCalls: 1},
		Choices: []canonical.Choice{{Message: canonical.Message{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{
			{Type: canonical.ContentTypeServerToolCall, ServerToolCall: &canonical.ServerToolCall{ID: "srvtoolu_a", Kind: canonical.ServerToolWebSearch, Name: "web_search", Input: json.RawMessage(`{"query":"go"}`), ExecutedBy: canonical.ServerToolExecutedByGateway}},
			{Type: canonical.ContentTypeServerToolResult, ServerToolResult: &canonical.ServerToolResult{CallID: "srvtoolu_a", Kind: canonical.ServerToolWebSearch, Results: []canonical.WebResult{{URL: "https://go.dev", Title: "Go", Encrypted: "cchpws1_r"}}, ExecutedBy: canonical.ServerToolExecutedByGateway}},
			{Type: canonical.ContentTypeServerToolCall, ServerToolCall: &canonical.ServerToolCall{ID: "srvtoolu_b", Kind: canonical.ServerToolWebFetch, Name: "web_fetch", Input: json.RawMessage(`{"url":"x"}`), ExecutedBy: canonical.ServerToolExecutedByGateway}},
			{Type: canonical.ContentTypeServerToolResult, ServerToolResult: &canonical.ServerToolResult{CallID: "srvtoolu_b", Kind: canonical.ServerToolWebFetch, ErrorCode: "invalid_tool_input", ExecutedBy: canonical.ServerToolExecutedByGateway}},
			{Type: canonical.ContentTypeText, Text: "Go is fast. More.", Citations: []canonical.Citation{citation}},
		}}}},
	}
	body, err := NewAdapter().EncodeResponse(resp)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Content []map[string]any `json:"content"`
		Usage   map[string]any   `json:"usage"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, block := range decoded.Content {
		types = append(types, block["type"].(string))
	}
	if strings.Join(types, ",") != "server_tool_use,web_search_tool_result,server_tool_use,web_fetch_tool_result,text,text" {
		t.Fatalf("types = %v body = %s", types, body)
	}
	if decoded.Content[3]["content"].(map[string]any)["error_code"] != "invalid_input" {
		t.Fatalf("fetch error = %+v", decoded.Content[3])
	}
	if decoded.Content[4]["text"] != "Go is fast." || len(decoded.Content[4]["citations"].([]any)) != 1 || decoded.Content[5]["text"] != " More." {
		t.Fatalf("text blocks = %+v / %+v", decoded.Content[4], decoded.Content[5])
	}
	serverTools := decoded.Usage["server_tool_use"].(map[string]any)
	if serverTools["web_search_requests"] != float64(1) || serverTools["web_fetch_requests"] != float64(1) {
		t.Fatalf("usage = %+v", decoded.Usage)
	}
}
