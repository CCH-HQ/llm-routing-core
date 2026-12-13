// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func segmentedReasoningResponse() *canonical.Response {
	return &canonical.Response{ID: "resp_cchp_segmented", Model: "claude-opus-5-5", Choices: []canonical.Choice{{Message: canonical.Message{
		Role: canonical.RoleAssistant,
		Content: []canonical.ContentBlock{
			{Type: canonical.ContentTypeReasoning, ItemID: "rs_1", Text: "read the file", Reasoning: &canonical.ReasoningContent{Text: "read the file", Signature: "sig-1"}},
			{Type: canonical.ContentTypeReasoning, ItemID: "rs_1", Reasoning: &canonical.ReasoningContent{RedactedData: "redacted-2"}},
			{Type: canonical.ContentTypeReasoning, ItemID: "rs_1", Text: " first", Reasoning: &canonical.ReasoningContent{Text: " first", Signature: "sig-3"}},
			{Type: canonical.ContentTypeText, Text: "Reading."},
			{Type: canonical.ContentTypeReasoning, Text: "then search", Reasoning: &canonical.ReasoningContent{Text: "then search", Signature: "sig-4"}},
			{Type: canonical.ContentTypeToolCall, ToolCall: &canonical.ToolCall{ID: "call_1", Name: "read_file", Arguments: "{}"}},
		},
	}}}}
}

func TestEncodeResponseMergesSegmentedReasoningItem(t *testing.T) {
	body, err := NewAdapter().EncodeResponse(segmentedReasoningResponse())
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	output := gjson.GetBytes(body, "output").Array()
	if len(output) != 4 {
		t.Fatalf("output = %s, want reasoning, message, reasoning, function_call", gjson.GetBytes(body, "output").Raw)
	}
	if output[0].Get("id").String() != "rs_1" || output[0].Get("content").Raw != `[{"type":"reasoning_text","text":"read the file first"}]` {
		t.Fatalf("output[0] = %s", output[0].Raw)
	}
	for i, want := range []string{"message", "reasoning", "function_call"} {
		if got := output[i+1].Get("type").String(); got != want {
			t.Fatalf("output[%d].type = %q, want %q", i+1, got, want)
		}
	}
	seen := map[string]bool{}
	for _, item := range output {
		id := item.Get("id").String()
		if seen[id] {
			t.Fatalf("duplicate output item id %q in %s", id, gjson.GetBytes(body, "output").Raw)
		}
		seen[id] = true
	}
}

func TestStampCanonicalOutputItemIDsCountsSegmentedReasoningOnce(t *testing.T) {
	segmented := segmentedReasoningResponse()
	StampCanonicalOutputItemIDs(segmented, "resp_cchp_segmented")
	single := segmentedReasoningResponse()
	single.Choices[0].Message.Content = append(single.Choices[0].Message.Content[:1], single.Choices[0].Message.Content[3:]...)
	StampCanonicalOutputItemIDs(single, "resp_cchp_segmented")
	got, want := segmented.Choices[0].Message.Content[3:], single.Choices[0].Message.Content[1:]
	for i := range want {
		if got[i].ItemID != want[i].ItemID || got[i].ItemID == "" {
			t.Fatalf("block %d item id = %q, want %q", i+3, got[i].ItemID, want[i].ItemID)
		}
	}
	if call := got[2].ToolCall; call.ID != "call_1" {
		t.Fatalf("tool call id = %q", call.ID)
	}
}
