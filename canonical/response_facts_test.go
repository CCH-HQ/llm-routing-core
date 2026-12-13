package canonical

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestResponseCountsReadFactsWhenShallow(t *testing.T) {
	deep := &Response{Choices: []Choice{
		{Message: Message{Content: []ContentBlock{{Type: ContentTypeText}, {Type: ContentTypeToolCall}}}},
		{Message: Message{Content: []ContentBlock{{Type: ContentTypeToolCall}, {Type: ContentTypeToolResult}}}},
	}}
	if got := deep.ToolCallCount(); got != 2 {
		t.Fatalf("deep ToolCallCount = %d, want 2", got)
	}
	if got := deep.ChoiceCount(); got != 2 {
		t.Fatalf("deep ChoiceCount = %d, want 2", got)
	}
	shallow := &Response{Shallow: true, Facts: ResponseFacts{ToolCallCount: 3, ChoiceCount: 1}}
	if got := shallow.ToolCallCount(); got != 3 {
		t.Fatalf("shallow ToolCallCount = %d, want 3", got)
	}
	if got := shallow.ChoiceCount(); got != 1 {
		t.Fatalf("shallow ChoiceCount = %d, want 1", got)
	}
	var nilResp *Response
	if nilResp.ToolCallCount() != 0 || nilResp.ChoiceCount() != 0 {
		t.Fatal("nil response counts must be zero")
	}
}

func TestShallowMarkersStayOutOfJSON(t *testing.T) {
	body, err := json.Marshal(&Response{Shallow: true, Facts: ResponseFacts{ToolCallCount: 1, ChoiceCount: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "Shallow") || strings.Contains(string(body), "Facts") {
		t.Fatalf("response JSON carries shallow markers: %s", body)
	}
	var resp Response
	if err := json.Unmarshal([]byte(`{"Shallow":true,"Facts":{"ToolCallCount":5},"ID":"r"}`), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Shallow || resp.Facts != (ResponseFacts{}) || resp.ID != "r" {
		t.Fatalf("unmarshal honoured shallow markers: %+v", resp)
	}
}
