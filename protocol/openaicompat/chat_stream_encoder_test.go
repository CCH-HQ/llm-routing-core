package openaicompat

import (
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

type chatChunkView struct {
	ID      string `json:"id"`
	Created int64  `json:"created"`
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Role             string  `json:"role"`
			Content          *string `json:"content"`
			ReasoningContent string  `json:"reasoning_content"`
			ToolCalls        []struct {
				Index    *int   `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

func encodeChatSession(t *testing.T, req *canonical.Request, events []*canonical.StreamEvent) ([]chatChunkView, []string) {
	t.Helper()
	enc := NewAdapter().NewStreamEncoder()
	if req != nil {
		enc.(interface{ SetClientRequest(*canonical.Request) }).SetClientRequest(req)
	}
	var chunks []chatChunkView
	var raw []string
	for _, evt := range events {
		encoded, err := protocol.EncodePreparedStreamEvents(enc, evt)
		if err != nil {
			t.Fatalf("encode %s: %v", evt.Type, err)
		}
		for _, e := range encoded {
			raw = append(raw, string(e.Data))
			if string(e.Data) == "[DONE]" {
				continue
			}
			var c chatChunkView
			if err := json.Unmarshal(e.Data, &c); err != nil {
				t.Fatalf("decode chunk %s: %v", e.Data, err)
			}
			chunks = append(chunks, c)
		}
	}
	return chunks, raw
}

func includeUsageRequest() *canonical.Request {
	return &canonical.Request{ProviderScopedFields: map[string]any{
		"provider.openai.stream_options": map[string]any{"include_usage": true},
	}}
}

func TestChatStreamEncoder_ToolCallsIndexedAndIdentified(t *testing.T) {
	src := "anthropic"
	events := []*canonical.StreamEvent{
		{Type: canonical.StreamEventStart, SourceProtocol: src, ResponseID: "msg_1", Model: "kimi-k3"},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, ReasoningDelta: []canonical.ContentBlock{{Type: canonical.ContentTypeReasoning, Text: "think"}}},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, Delta: &canonical.StreamDelta{Text: "hi"}},
		{Type: canonical.StreamEventStart, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "toolu_a", Name: "Read"}}},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{Arguments: `{"p":`}}},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{Arguments: `1}`}}},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "toolu_a", Arguments: `{"p":1}`, Complete: true}}},
		{Type: canonical.StreamEventStart, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "toolu_b", Name: "Grep"}}},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{Arguments: `{}`}}},
		{Type: canonical.StreamEventDone, SourceProtocol: src, Delta: &canonical.StreamDelta{StopReason: canonical.StopReasonToolUse}, Usage: &canonical.Usage{InputTokens: 7, OutputTokens: 3, TotalTokens: 10}},
	}
	chunks, raw := encodeChatSession(t, includeUsageRequest(), events)
	if raw[len(raw)-1] != "[DONE]" {
		t.Fatalf("last frame=%s", raw[len(raw)-1])
	}
	for _, c := range chunks {
		if c.ID != chunks[0].ID || c.Created != chunks[0].Created || c.Model != "kimi-k3" {
			t.Fatalf("chunk identity drift: %+v vs %+v", c, chunks[0])
		}
	}
	if chunks[0].ID != "chatcmpl-msg_1" || chunks[0].Choices[0].Delta.Role != "assistant" || chunks[0].Choices[0].Delta.ReasoningContent != "think" {
		t.Fatalf("first chunk=%+v", chunks[0])
	}
	if c := chunks[1].Choices[0].Delta; c.Content == nil || *c.Content != "hi" || c.Role != "" {
		t.Fatalf("text chunk=%+v", c)
	}
	type toolDelta struct {
		index               int
		id, typ, name, args string
	}
	var tools []toolDelta
	for _, c := range chunks {
		if len(c.Choices) == 0 {
			continue
		}
		for _, tc := range c.Choices[0].Delta.ToolCalls {
			if tc.Index == nil {
				t.Fatalf("tool call delta without index: %+v", c)
			}
			tools = append(tools, toolDelta{*tc.Index, tc.ID, tc.Type, tc.Function.Name, tc.Function.Arguments})
		}
	}
	want := []toolDelta{
		{0, "toolu_a", "function", "Read", ""},
		{0, "", "", "", `{"p":`},
		{0, "", "", "", `1}`},
		{1, "toolu_b", "function", "Grep", ""},
		{1, "", "", "", `{}`},
	}
	if len(tools) != len(want) {
		t.Fatalf("tool deltas=%+v", tools)
	}
	for i := range want {
		if tools[i] != want[i] {
			t.Fatalf("tool delta %d=%+v, want %+v", i, tools[i], want[i])
		}
	}
	finish := chunks[len(chunks)-2]
	if len(finish.Choices) != 1 || finish.Choices[0].FinishReason == nil || *finish.Choices[0].FinishReason != "tool_calls" || finish.Usage != nil {
		t.Fatalf("finish chunk=%+v", finish)
	}
	usage := chunks[len(chunks)-1]
	if len(usage.Choices) != 0 || usage.Usage == nil || usage.Usage.PromptTokens != 7 || usage.Usage.CompletionTokens != 3 {
		t.Fatalf("usage chunk=%+v", usage)
	}
}

func TestChatStreamEncoder_ToolCallWithoutStartGetsHeader(t *testing.T) {
	src := "gemini"
	events := []*canonical.StreamEvent{
		{Type: canonical.StreamEventDelta, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "call_x", Name: "Read", Arguments: `{"p":1}`}}},
		{Type: canonical.StreamEventDelta, SourceProtocol: src, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "call_y", Name: "Read", Arguments: `{"p":2}`}}},
		{Type: canonical.StreamEventDone, SourceProtocol: src, Delta: &canonical.StreamDelta{StopReason: canonical.StopReasonToolUse}, Usage: &canonical.Usage{InputTokens: 1}},
	}
	chunks, _ := encodeChatSession(t, nil, events)
	if len(chunks) != 3 {
		t.Fatalf("chunks=%+v", chunks)
	}
	for i, id := range []string{"call_x", "call_y"} {
		tc := chunks[i].Choices[0].Delta.ToolCalls[0]
		if *tc.Index != i || tc.ID != id || tc.Type != "function" || tc.Function.Name != "Read" || tc.Function.Arguments == "" {
			t.Fatalf("tool chunk %d=%+v", i, tc)
		}
	}
	if chunks[2].Usage != nil || *chunks[2].Choices[0].FinishReason != "tool_calls" {
		t.Fatalf("finish chunk=%+v", chunks[2])
	}
}

func TestChatStreamEncoder_SameProtocolPassesRawFrames(t *testing.T) {
	frame := `{"id":"chatcmpl-up","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":null}]}`
	events := []*canonical.StreamEvent{
		{Type: canonical.StreamEventDelta, SourceProtocol: "openaicompat", RawData: []byte(frame), Delta: &canonical.StreamDelta{Text: "x"}},
		{Type: canonical.StreamEventDone, SourceProtocol: "openaicompat"},
	}
	_, raw := encodeChatSession(t, includeUsageRequest(), events)
	if len(raw) != 2 || raw[0] != frame || raw[1] != "[DONE]" {
		t.Fatalf("frames=%v", raw)
	}
}
