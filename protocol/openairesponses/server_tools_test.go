package openairesponses

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestEncodeGatewayWebSearchCall(t *testing.T) {
	resp := &canonical.Response{ID: "resp_1", Model: "gpt-5", Choices: []canonical.Choice{{Message: canonical.Message{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{
		{Type: canonical.ContentTypeServerToolCall, ServerToolCall: &canonical.ServerToolCall{
			ID: "srvtoolu_abc", Kind: canonical.ServerToolWebSearch, Input: json.RawMessage(`{"query":"go"}`),
			ExecutedBy: canonical.ServerToolExecutedByGateway, Sources: []string{"https://go.dev"}, Encrypted: "cchpws1_blob",
		}},
		{Type: canonical.ContentTypeServerToolResult, ServerToolResult: &canonical.ServerToolResult{CallID: "srvtoolu_abc", Kind: canonical.ServerToolWebSearch}},
		{Type: canonical.ContentTypeText, Text: "Go is fast.", Citations: []canonical.Citation{{URL: "https://go.dev", Title: "Go", SourceProtocol: canonical.CitationSourceGateway, StartIndex: 0, EndIndex: 10, HasRange: true}}},
	}}}}}
	body, err := NewAdapter().EncodeResponse(resp)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Output []map[string]any `json:"output"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Output) != 3 {
		t.Fatalf("output = %s", body)
	}
	call, carrier, message := decoded.Output[0], decoded.Output[1], decoded.Output[2]
	action := call["action"].(map[string]any)
	if call["type"] != "web_search_call" || call["id"] != "ws_cchp_abc" || action["type"] != "search" || action["query"] != "go" ||
		action["sources"].([]any)[0].(map[string]any)["url"] != "https://go.dev" {
		t.Fatalf("web_search_call = %+v", call)
	}
	if carrier["type"] != "reasoning" || carrier["id"] != "rs_cchp_abc" || carrier["encrypted_content"] != "cchpws1_blob" {
		t.Fatalf("carrier = %+v", carrier)
	}
	annotation := message["content"].([]any)[0].(map[string]any)["annotations"].([]any)[0].(map[string]any)
	if annotation["type"] != "url_citation" || annotation["end_index"] != float64(10) {
		t.Fatalf("annotation = %+v", annotation)
	}
	if id, ok := canonical.GatewayCallIDOfResponsesItem("ws_cchp_abc"); !ok || id != "srvtoolu_abc" {
		t.Fatalf("item id round trip = %q %v", id, ok)
	}
}

func TestStreamRestoresToolNamespace(t *testing.T) {
	enc := NewAdapter().NewStreamEncoder()
	setter, ok := enc.(interface{ SetClientRequest(*canonical.Request) })
	if !ok {
		t.Fatal("responses stream encoder must accept the client request")
	}
	setter.SetClientRequest(&canonical.Request{Tools: []canonical.Tool{
		{Type: "namespace", Name: "web", Tools: []canonical.Tool{{Type: "function", Name: "run"}}},
	}})
	events := []*canonical.StreamEvent{
		{Type: canonical.StreamEventStart, SourceProtocol: "openaicompat"},
		{Type: canonical.StreamEventDelta, SourceProtocol: "openaicompat", Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "call_1", Name: "run", Arguments: `{"search_query":[{"q":"go"}]}`}}},
		{Type: canonical.StreamEventDone, SourceProtocol: "openaicompat", Delta: &canonical.StreamDelta{StopReason: canonical.StopReasonToolUse}, Usage: &canonical.Usage{InputTokens: 1, OutputTokens: 1}},
	}
	var all strings.Builder
	for _, evt := range events {
		prepared, err := enc.PrepareStreamEvents(evt)
		if err != nil {
			t.Fatal(err)
		}
		for _, encoded := range prepared.Events() {
			all.Write(encoded.Data)
			all.WriteByte('\n')
		}
		prepared.Commit()
	}
	if strings.Count(all.String(), `"namespace":"web"`) < 2 {
		t.Fatalf("function_call items must carry the web namespace:\n%s", all.String())
	}
}

func TestStreamGatewayWebSearchCall(t *testing.T) {
	enc := NewAdapter().NewStreamEncoder()
	call := canonical.ServerToolCall{ID: "srvtoolu_abc", Kind: canonical.ServerToolWebSearch, Input: json.RawMessage(`{"query":"go"}`), ExecutedBy: canonical.ServerToolExecutedByGateway}
	final := call
	final.Encrypted = "cchpws1_blob"
	events := []*canonical.StreamEvent{
		{Type: canonical.StreamEventStart, SourceProtocol: canonical.StreamSourceGateway},
		{Type: canonical.StreamEventDelta, SourceProtocol: canonical.StreamSourceGateway, SubEvents: []canonical.StreamSubEvent{{Type: canonical.SubEventServerToolStarted}},
			ContentDelta: []canonical.ContentBlock{{Type: canonical.ContentTypeServerToolCall, ServerToolCall: &call}}},
		{Type: canonical.StreamEventDelta, SourceProtocol: canonical.StreamSourceGateway, SubEvents: []canonical.StreamSubEvent{{Type: canonical.SubEventServerToolCompleted}},
			ContentDelta: []canonical.ContentBlock{{Type: canonical.ContentTypeServerToolCall, ServerToolCall: &final}, {Type: canonical.ContentTypeServerToolResult, ServerToolResult: &canonical.ServerToolResult{CallID: "srvtoolu_abc"}}}},
		{Type: canonical.StreamEventDelta, SourceProtocol: canonical.StreamSourceGateway, Delta: &canonical.StreamDelta{Text: "Go is fast"}},
		{Type: canonical.StreamEventDelta, SourceProtocol: canonical.StreamSourceGateway, Citations: []canonical.Citation{{URL: "https://go.dev", SourceProtocol: canonical.CitationSourceGateway, StartIndex: 0, EndIndex: 10, HasRange: true}}},
		{Type: canonical.StreamEventDone, SourceProtocol: canonical.StreamSourceGateway, Usage: &canonical.Usage{InputTokens: 1, OutputTokens: 1}},
	}
	var names []string
	var all strings.Builder
	for _, evt := range events {
		prepared, err := enc.PrepareStreamEvents(evt)
		if err != nil {
			t.Fatal(err)
		}
		for _, encoded := range prepared.Events() {
			names = append(names, encoded.EventName)
			all.Write(encoded.Data)
		}
		prepared.Commit()
	}
	joined := strings.Join(names, ",")
	for _, want := range []string{
		"response.created,response.output_item.added,response.web_search_call.in_progress,response.web_search_call.searching",
		"response.web_search_call.completed,response.output_item.done,response.output_item.added,response.output_item.done",
		"response.output_text.delta,response.output_text.annotation.added",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("events = %s, want %s", joined, want)
		}
	}
	if !strings.Contains(all.String(), `"annotations":[{"end_index":10`) && !strings.Contains(all.String(), `"type":"url_citation"`) {
		t.Fatalf("payloads = %s", all.String())
	}
	if !strings.Contains(all.String(), `"id":"rs_cchp_abc"`) || !strings.Contains(all.String(), `"status":"completed"`) {
		t.Fatalf("payloads = %s", all.String())
	}
}
