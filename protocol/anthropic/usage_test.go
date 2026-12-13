package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestDecodeResponse_UsageCacheSplitAndWebSearch(t *testing.T) {
	body := []byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","stop_reason":"end_turn",
		"content":[{"type":"text","text":"ok"}],
		"usage":{"input_tokens":1000,"output_tokens":500,"cache_read_input_tokens":2000,"cache_creation_input_tokens":700,
		"cache_creation":{"ephemeral_5m_input_tokens":300,"ephemeral_1h_input_tokens":400},
		"server_tool_use":{"web_search_requests":3,"web_fetch_requests":1}}}`)
	resp, err := NewAdapter().DecodeResponse(body, nil)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	want := canonical.Usage{
		InputTokens:        3700,
		OutputTokens:       500,
		CacheReadTokens:    2000,
		CacheWriteTokens:   700,
		CacheWriteTokens5m: 300,
		CacheWriteTokens1h: 400,
		WebSearchCalls:     3,
		WebFetchCalls:      1,
	}
	if resp.Usage != want {
		t.Fatalf("usage = %+v, want %+v", resp.Usage, want)
	}
}

func TestEncodeResponse_UsageRoundTrip(t *testing.T) {
	a := NewAdapter()
	usage := canonical.Usage{
		InputTokens:        3700,
		OutputTokens:       500,
		CacheReadTokens:    2000,
		CacheWriteTokens:   700,
		CacheWriteTokens5m: 300,
		CacheWriteTokens1h: 400,
		WebSearchCalls:     3,
		WebFetchCalls:      2,
	}
	body, err := a.EncodeResponse(&canonical.Response{
		ID:      "msg_1",
		Model:   "claude-opus-5-5",
		Usage:   usage,
		Choices: []canonical.Choice{{Message: canonical.Message{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "ok"}}}}},
	})
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	var wire struct {
		Usage anthropicUsage `json:"usage"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if wire.Usage.InputTokens != 1000 || wire.Usage.CacheReadInputTokens != 2000 || wire.Usage.CacheCreationInputTokens != 700 {
		t.Fatalf("wire usage = %+v", wire.Usage)
	}
	if wire.Usage.CacheCreation == nil || wire.Usage.CacheCreation.Ephemeral1hInputTokens != 400 {
		t.Fatalf("wire cache_creation = %+v", wire.Usage.CacheCreation)
	}
	if wire.Usage.ServerToolUse == nil || wire.Usage.ServerToolUse.WebSearchRequests != 3 || wire.Usage.ServerToolUse.WebFetchRequests != 2 {
		t.Fatalf("wire server_tool_use = %+v", wire.Usage.ServerToolUse)
	}
	decoded, err := a.DecodeResponse(body, nil)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if decoded.Usage != usage {
		t.Fatalf("round trip usage = %+v, want %+v", decoded.Usage, usage)
	}
}

func TestDecodeStreamEvent_MessageDeltaWebSearch(t *testing.T) {
	data := []byte(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":40,"server_tool_use":{"web_search_requests":2}}}`)
	evts, err := NewAdapter().DecodeStreamEvent("message_delta", data)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if evts[0].Usage == nil || evts[0].Usage.WebSearchCalls != 2 || evts[0].Usage.OutputTokens != 40 {
		t.Fatalf("usage = %+v", evts[0].Usage)
	}
}
