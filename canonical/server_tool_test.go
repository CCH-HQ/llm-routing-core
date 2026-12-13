package canonical

import (
	"encoding/json"
	"testing"
)

func TestServerToolWireValues(t *testing.T) {
	cases := []struct{ got, want string }{
		{string(ContentTypeServerToolCall), "server_tool_call"},
		{string(ContentTypeServerToolResult), "server_tool_result"},
		{ServerToolExecutedByUpstream, "upstream"},
		{ServerToolExecutedByGateway, "gateway"},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("wire value = %q, want %q", tc.got, tc.want)
		}
	}
}

func TestContentBlockJSONOmitsEmptyServerToolFields(t *testing.T) {
	raw, err := json.Marshal(ContentBlock{Type: ContentTypeText, Text: "hi"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, name := range []string{"ServerToolCall", "ServerToolResult"} {
		if _, ok := keys[name]; ok {
			t.Errorf("empty %s must be omitted from JSON: %s", name, raw)
		}
	}
	if _, ok := keys["ToolCall"]; !ok {
		t.Errorf("existing fields keep their JSON shape: %s", raw)
	}

	full := ContentBlock{
		Type:             ContentTypeServerToolCall,
		ServerToolCall:   &ServerToolCall{ID: "srvtoolu_1", Kind: ServerToolWebSearch},
		ServerToolResult: &ServerToolResult{CallID: "srvtoolu_1", Results: []WebResult{{URL: "https://example.com"}}},
	}
	raw, err = json.Marshal(full)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back ContentBlock
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.ServerToolCall == nil || back.ServerToolCall.ID != "srvtoolu_1" ||
		back.ServerToolResult == nil || len(back.ServerToolResult.Results) != 1 {
		t.Fatalf("round trip lost server tool fields: %s", raw)
	}
}

func TestServerToolEmptyRawMessageMarshals(t *testing.T) {
	empty := json.RawMessage{}
	block := ContentBlock{
		Type:             ContentTypeServerToolResult,
		ServerToolCall:   &ServerToolCall{ID: "srvtoolu_1", Input: empty},
		ServerToolResult: &ServerToolResult{CallID: "srvtoolu_1", Native: empty},
	}
	raw, err := json.Marshal(block)
	if err != nil {
		t.Fatalf("marshal with empty RawMessage fields: %v", err)
	}
	var back struct {
		ServerToolCall   map[string]json.RawMessage
		ServerToolResult map[string]json.RawMessage
	}
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := back.ServerToolCall["Input"]; ok {
		t.Errorf("empty ServerToolCall.Input must be omitted: %s", raw)
	}
	if _, ok := back.ServerToolResult["Native"]; ok {
		t.Errorf("empty ServerToolResult.Native must be omitted: %s", raw)
	}

	set := ContentBlock{
		Type:           ContentTypeServerToolCall,
		ServerToolCall: &ServerToolCall{ID: "srvtoolu_2", Input: json.RawMessage(`{"query":"q"}`)},
	}
	raw, err = json.Marshal(set)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var round ContentBlock
	if err := json.Unmarshal(raw, &round); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if round.ServerToolCall == nil || string(round.ServerToolCall.Input) != `{"query":"q"}` {
		t.Fatalf("non-empty Input must round trip: %s", raw)
	}
}

func TestContentBlockCarriesServerToolBlocks(t *testing.T) {
	blocks := []ContentBlock{
		{Type: ContentTypeServerToolCall, ServerToolCall: &ServerToolCall{
			ID: "srvtoolu_1", Kind: ServerToolWebSearch, Name: "web_search",
			Input: json.RawMessage(`{"query":"q"}`), Action: "search", ExecutedBy: ServerToolExecutedByUpstream,
		}},
		{Type: ContentTypeServerToolResult, ServerToolResult: &ServerToolResult{
			CallID: "srvtoolu_1", Kind: ServerToolWebFetch,
			Results:  []WebResult{{RefID: "turn1search0", URL: "https://example.com", Title: "t"}},
			Document: &WebDocument{URL: "https://example.com", Text: "body"},
		}},
	}
	if blocks[0].ServerToolCall.Kind != ServerToolWebSearch || blocks[1].ServerToolResult.Kind != ServerToolWebFetch {
		t.Fatalf("server tool kinds = %q / %q", blocks[0].ServerToolCall.Kind, blocks[1].ServerToolResult.Kind)
	}
	if blocks[1].ServerToolResult.Document.Text != "body" {
		t.Fatalf("document = %+v", blocks[1].ServerToolResult.Document)
	}
}
