package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

const usageDetailsBody = `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","stop_reason":"end_turn",
	"content":[{"type":"text","text":"ok"}],
	"usage":{"input_tokens":100,"output_tokens":500,"cache_read_input_tokens":2051,"cache_creation_input_tokens":2051,
	"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":51},
	"output_tokens_details":{"thinking_tokens":320},
	"iterations":[{"type":"compaction","input_tokens":9000,"output_tokens":700},{"type":"message","input_tokens":100,"output_tokens":500}]}}`

var usageDetailsWant = canonical.Usage{
	InputTokens:        100 + 2051 + 2051,
	OutputTokens:       500,
	ReasoningTokens:    320,
	CacheReadTokens:    2051,
	CacheWriteTokens:   2051,
	CacheWriteTokens5m: 2000,
	CacheWriteTokens1h: 51,
}

func TestUsageDetailsDecodeResponse(t *testing.T) {
	resp, err := NewAdapter().DecodeResponse([]byte(usageDetailsBody), nil)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if resp.Usage != usageDetailsWant {
		t.Fatalf("usage = %+v, want %+v", resp.Usage, usageDetailsWant)
	}
}

func TestUsageDetailsReadResponseFacts(t *testing.T) {
	resp, ok, err := NewAdapter().ReadResponseFacts([]byte(usageDetailsBody), nil)
	if err != nil || !ok {
		t.Fatalf("ReadResponseFacts: ok=%v err=%v", ok, err)
	}
	if resp.Usage != usageDetailsWant {
		t.Fatalf("usage = %+v, want %+v", resp.Usage, usageDetailsWant)
	}
}

func TestUsageDetailsStreamFinalDelta(t *testing.T) {
	data := []byte(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":40,"output_tokens_details":{"thinking_tokens":31}}}`)
	evts, err := NewAdapter().DecodeStreamEvent("message_delta", data)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if evts[0].Usage == nil || evts[0].Usage.ReasoningTokens != 31 || evts[0].Usage.OutputTokens != 40 {
		t.Fatalf("decoded usage = %+v", evts[0].Usage)
	}
	evt, ok := NewAdapter().NewStreamFrameReader().ReadStreamFrame("message_delta", data)
	if !ok || evt.Usage == nil || evt.Usage.ReasoningTokens != 31 {
		t.Fatalf("frame usage = %+v ok=%v", evt, ok)
	}
}

const advisorUsageBody = `{"id":"msg_2","type":"message","role":"assistant","model":"claude-haiku-5-5","stop_reason":"end_turn",
	"content":[{"type":"text","text":"ok"}],
	"usage":{"input_tokens":1760,"cache_read_input_tokens":412,"cache_creation_input_tokens":0,"output_tokens":531,
	"iterations":[
		{"type":"message","input_tokens":412,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":89},
		{"type":"advisor_message","model":"claude-opus-5-5","input_tokens":823,"cache_read_input_tokens":40,"cache_creation_input_tokens":null,"output_tokens":1612},
		{"type":"message","input_tokens":1348,"cache_read_input_tokens":412,"cache_creation_input_tokens":0,"output_tokens":442}]}}`

var advisorUsageWant = canonical.Usage{
	InputTokens:            1760 + 412,
	OutputTokens:           531,
	CacheReadTokens:        412,
	AdvisorInputTokens:     823 + 40,
	AdvisorOutputTokens:    1612,
	AdvisorCacheReadTokens: 40,
}

func TestUsageDetailsAdvisorIterations(t *testing.T) {
	resp, err := NewAdapter().DecodeResponse([]byte(advisorUsageBody), nil)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if resp.Usage != advisorUsageWant {
		t.Fatalf("decoded usage = %+v, want %+v", resp.Usage, advisorUsageWant)
	}
	facts, ok, err := NewAdapter().ReadResponseFacts([]byte(advisorUsageBody), nil)
	if err != nil || !ok {
		t.Fatalf("ReadResponseFacts: ok=%v err=%v", ok, err)
	}
	if facts.Usage != advisorUsageWant {
		t.Fatalf("facts usage = %+v, want %+v", facts.Usage, advisorUsageWant)
	}
	data := []byte(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":531,
		"iterations":[{"type":"advisor_message","model":"claude-opus-5-5","input_tokens":823,"output_tokens":1612}]}}`)
	evts, err := NewAdapter().DecodeStreamEvent("message_delta", data)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if evts[0].Usage == nil || evts[0].Usage.AdvisorInputTokens != 823 || evts[0].Usage.AdvisorOutputTokens != 1612 {
		t.Fatalf("decoded stream usage = %+v", evts[0].Usage)
	}
	evt, ok := NewAdapter().NewStreamFrameReader().ReadStreamFrame("message_delta", data)
	if !ok || evt.Usage == nil || evt.Usage.AdvisorOutputTokens != 1612 {
		t.Fatalf("frame usage = %+v ok=%v", evt, ok)
	}
}

func TestUsageDetailsAdvisorIterationsNotArray(t *testing.T) {
	body := []byte(`{"id":"msg_3","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"ok"}],
		"usage":{"input_tokens":1,"output_tokens":2,"iterations":{"type":"advisor_message"}}}`)
	if _, err := NewAdapter().DecodeResponse(body, nil); err == nil {
		t.Fatal("DecodeResponse must reject a non-array iterations")
	}
	if _, _, err := NewAdapter().ReadResponseFacts(body, nil); err == nil {
		t.Fatal("ReadResponseFacts must reject a non-array iterations")
	}
}

func TestUsageDetailsOnlyTotalStaysUnsplit(t *testing.T) {
	body := []byte(`{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[],
		"usage":{"input_tokens":1,"output_tokens":2,"cache_creation_input_tokens":30}}`)
	resp, err := NewAdapter().DecodeResponse(body, nil)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if resp.Usage.CacheWriteTokens != 30 || resp.Usage.CacheWriteTokens5m != 0 || resp.Usage.CacheWriteTokens1h != 0 {
		t.Fatalf("usage = %+v", resp.Usage)
	}
}

func TestUsageDetailsEncodeThinkingTokens(t *testing.T) {
	body, err := NewAdapter().EncodeResponse(&canonical.Response{
		ID:      "msg_1",
		Model:   "m",
		Usage:   canonical.Usage{InputTokens: 10, OutputTokens: 50, ReasoningTokens: 20},
		Choices: []canonical.Choice{{Message: canonical.Message{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "ok"}}}}},
	})
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	var wire struct {
		Usage map[string]any `json:"usage"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	details, ok := wire.Usage["output_tokens_details"].(map[string]any)
	if !ok || details["thinking_tokens"] != float64(20) {
		t.Fatalf("usage = %v", wire.Usage)
	}
}
