package openairesponses

import (
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func encodeToMap(t *testing.T, req *canonical.Request) map[string]any {
	t.Helper()
	encoded, err := NewAdapter().EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(encoded, &out); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, encoded)
	}
	return out
}

func userTextRequest() *canonical.Request {
	return &canonical.Request{
		Model: "kimi-k3",
		Messages: []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}},
		}},
	}
}

func TestEncodeRequest_SessionIDFromOtherProtocolIsNotConversation(t *testing.T) {
	req := userTextRequest()
	req.Session.ID = "5e0b5a8c-8a51-4c7e-9a4c-3f8c9a1d2e77"
	out := encodeToMap(t, req)
	if conv, ok := out["conversation"]; ok {
		t.Fatalf("conversation=%v leaked from a non-Responses session id", conv)
	}
}

func TestEncodeRequest_ResponsesConversationRoundTrips(t *testing.T) {
	for _, body := range []string{
		`{"model":"gpt-5","input":"hi","conversation":"conv_123"}`,
		`{"model":"gpt-5","input":"hi","conversation":{"id":"conv_123"}}`,
	} {
		req, err := NewAdapter().DecodeRequest([]byte(body), nil)
		if err != nil {
			t.Fatalf("DecodeRequest: %v", err)
		}
		out := encodeToMap(t, req)
		conv, _ := out["conversation"].(map[string]any)
		if conv["id"] != "conv_123" {
			t.Fatalf("conversation=%v, want {id: conv_123} for %s", out["conversation"], body)
		}
	}
}

func TestEncodeRequest_FunctionToolsAreFlat(t *testing.T) {
	req := userTextRequest()
	req.Tools = []canonical.Tool{{Name: "Read", Description: "Read a file", Parameters: map[string]any{"type": "object"}}}
	out := encodeToMap(t, req)
	tools, _ := out["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools=%v", out["tools"])
	}
	tool := tools[0].(map[string]any)
	if _, ok := tool["function"]; ok {
		t.Fatalf("function tool carries a nested function object: %v", tool)
	}
	if tool["type"] != "function" || tool["name"] != "Read" || tool["description"] != "Read a file" || tool["parameters"] == nil {
		t.Fatalf("tool=%v", tool)
	}
}

func TestDecodeRequest_ChatStyleFunctionToolStillAccepted(t *testing.T) {
	body := `{"model":"gpt-5","input":"hi","tools":[{"type":"function","function":{"name":"Read","description":"Read a file","parameters":{"type":"object"}}}]}`
	req, err := NewAdapter().DecodeRequest([]byte(body), nil)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.Tools) != 1 || req.Tools[0].Name != "Read" || req.Tools[0].Description != "Read a file" || req.Tools[0].Parameters == nil {
		t.Fatalf("tools=%+v", req.Tools)
	}
}

func TestToolChoiceSpecificFunctionUsesResponsesShape(t *testing.T) {
	req := userTextRequest()
	req.Tools = []canonical.Tool{{Name: "Read", Parameters: map[string]any{"type": "object"}}}
	req.ToolChoice = &canonical.ToolChoice{Type: "tool", Name: "Read"}
	out := encodeToMap(t, req)
	choice, _ := out["tool_choice"].(map[string]any)
	if choice["type"] != "function" || choice["name"] != "Read" {
		t.Fatalf("tool_choice=%v, want {type: function, name: Read}", out["tool_choice"])
	}
	if _, ok := choice["function"]; ok {
		t.Fatalf("tool_choice carries a Chat Completions function object: %v", choice)
	}

	decoded, err := NewAdapter().DecodeRequest([]byte(`{"model":"gpt-5","input":"hi","tool_choice":{"type":"function","name":"Read"}}`), nil)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if decoded.ToolChoice == nil || decoded.ToolChoice.Type != "tool" || decoded.ToolChoice.Name != "Read" {
		t.Fatalf("decoded tool_choice=%+v", decoded.ToolChoice)
	}
}

func TestEncodeRequest_InlineImageIsDataURL(t *testing.T) {
	cases := []struct {
		image canonical.ImageContent
		want  string
	}{
		{canonical.ImageContent{Data: "iVBORw0KGgo=", MediaType: "image/png"}, "data:image/png;base64,iVBORw0KGgo="},
		{canonical.ImageContent{Data: "iVBORw0KGgo="}, "data:image/png;base64,iVBORw0KGgo="},
		{canonical.ImageContent{Data: "data:image/jpeg;base64,/9j/4AAQ"}, "data:image/jpeg;base64,/9j/4AAQ"},
		{canonical.ImageContent{URL: "https://example.com/a.png"}, "https://example.com/a.png"},
	}
	for _, tc := range cases {
		img := tc.image
		req := &canonical.Request{
			Model: "kimi-k3",
			Messages: []canonical.Message{{
				Role:    canonical.RoleUser,
				Content: []canonical.ContentBlock{{Type: canonical.ContentTypeImage, Image: &img}},
			}},
		}
		out := encodeToMap(t, req)
		part := out["input"].([]any)[0].(map[string]any)["content"].([]any)[0].(map[string]any)
		if part["image_url"] != tc.want {
			t.Fatalf("image_url=%v, want %q", part["image_url"], tc.want)
		}
	}

	bad := &canonical.Request{
		Model: "kimi-k3",
		Messages: []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeImage, Image: &canonical.ImageContent{Data: "%%%not-base64%%%"}}},
		}},
	}
	if _, err := NewAdapter().EncodeRequest(bad); err == nil {
		t.Fatal("EncodeRequest accepted undecodable inline image data")
	}
}

func completedFrame(output string) []byte {
	return []byte(`{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":` + output + `,"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`)
}

func terminalStopReason(t *testing.T, events []*canonical.StreamEvent) canonical.StopReason {
	t.Helper()
	for _, evt := range events {
		if evt.Type == canonical.StreamEventDone {
			if evt.Delta == nil {
				t.Fatal("done event without delta")
			}
			if string(evt.Delta.StopReason) != evt.FinishReason {
				t.Fatalf("FinishReason=%q disagrees with StopReason=%q", evt.FinishReason, evt.Delta.StopReason)
			}
			return evt.Delta.StopReason
		}
	}
	t.Fatal("no done event")
	return ""
}

func TestStreamCompleted_FunctionCallOutputIsToolUse(t *testing.T) {
	a := NewAdapter()
	cases := map[string]canonical.StopReason{
		`[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"x"}]},{"type":"function_call","call_id":"call_1","name":"Read","arguments":"{}"}]`: canonical.StopReasonToolUse,
		`[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"x"}]}]`:                                                                            canonical.StopReasonEnd,
	}
	for output, want := range cases {
		events, err := a.DecodeStreamEvent("response.completed", completedFrame(output))
		if err != nil {
			t.Fatalf("DecodeStreamEvent: %v", err)
		}
		if got := terminalStopReason(t, events); got != want {
			t.Fatalf("stop=%q, want %q for output %s", got, want, output)
		}
	}
}

func TestStreamCompleted_MalformedResponseFails(t *testing.T) {
	_, err := NewAdapter().DecodeStreamEvent("response.completed", []byte(`{"type":"response.completed","response":{"status":1}}`))
	if err == nil {
		t.Fatal("malformed response.completed decoded without error")
	}
}

func TestStreamDecoder_FunctionCallItemMakesToolUseWhenCompletedOutputEmpty(t *testing.T) {
	run := func(terminalType string, terminal []byte) canonical.StopReason {
		dec := NewAdapter().NewStreamDecoder()
		frames := []struct {
			typ  string
			data string
		}{
			{"response.created", `{"type":"response.created","response":{"id":"resp_1","status":"in_progress","output":[]}}`},
			{"response.output_item.added", `{"type":"response.output_item.added","output_index":0,"item":{"id":"fc_1","type":"function_call","call_id":"call_1","name":"Read","arguments":""}}`},
			{"response.function_call_arguments.delta", `{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{}"}`},
		}
		for _, f := range frames {
			if _, err := dec.DecodeStreamEvent(f.typ, []byte(f.data)); err != nil {
				t.Fatalf("decode %s: %v", f.typ, err)
			}
		}
		events, err := dec.DecodeStreamEvent(terminalType, terminal)
		if err != nil {
			t.Fatalf("decode terminal: %v", err)
		}
		return terminalStopReason(t, events)
	}
	if got := run("response.completed", completedFrame(`[]`)); got != canonical.StopReasonToolUse {
		t.Fatalf("completed stop=%q, want tool_use", got)
	}
	incomplete := []byte(`{"type":"response.incomplete","response":{"id":"resp_1","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[]}}`)
	if got := run("response.incomplete", incomplete); got != canonical.StopReasonMaxTokens {
		t.Fatalf("incomplete stop=%q, want max_tokens", got)
	}
}

var _ protocol.StreamEventDecoder = (*responsesStreamDecoder)(nil)
