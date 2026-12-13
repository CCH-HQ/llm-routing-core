package protocol_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/anthropic"
	"github.com/CCH-HQ/llm-routing-core/protocol/gemini"
	"github.com/CCH-HQ/llm-routing-core/protocol/openaicompat"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

type streamEncodingAdapter interface {
	Name() string
	EncodeStreamEvent(*canonical.StreamEvent) (string, []byte, error)
}

func TestCrossFormatStreamEncodeRecomposesClientFormat(t *testing.T) {
	tests := []struct {
		name           string
		target         streamEncodingAdapter
		event          *canonical.StreamEvent
		wantEventName  string
		wantContains   []string
		forbidContains []string
	}{
		{
			name:   "openai responses upstream to anthropic client",
			target: anthropic.NewAdapter(),
			event: &canonical.StreamEvent{
				Type:           canonical.StreamEventDelta,
				SourceProtocol: "openairesponses",
				RawEventType:   "response.output_text.delta",
				RawData:        []byte(`{"type":"response.output_text.delta","delta":"hello anthropic client"}`),
				Index:          0,
				Delta:          &canonical.StreamDelta{Text: "hello anthropic client"},
				ContentDelta:   []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hello anthropic client"}},
			},
			wantEventName:  "content_block_delta",
			wantContains:   []string{`"type":"content_block_delta"`, `"type":"text_delta"`, `"text":"hello anthropic client"`},
			forbidContains: []string{"response.output_text.delta"},
		},
		{
			name:   "openai compatible upstream to gemini client",
			target: gemini.NewAdapter(),
			event: &canonical.StreamEvent{
				Type:           canonical.StreamEventDelta,
				SourceProtocol: "openaicompat",
				RawEventType:   "",
				RawData:        []byte(`{"id":"chatcmpl_raw","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"hello gemini client"}}]}`),
				Index:          0,
				Delta:          &canonical.StreamDelta{Text: "hello gemini client"},
				ContentDelta:   []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hello gemini client"}},
			},
			wantEventName:  "",
			wantContains:   []string{`"candidates"`, `"role":"model"`, `"text":"hello gemini client"`},
			forbidContains: []string{"chat.completion.chunk"},
		},
		{
			name:   "anthropic error upstream to openai responses client",
			target: openairesponses.NewAdapter(),
			event: &canonical.StreamEvent{
				Type:           canonical.StreamEventError,
				SourceProtocol: "anthropic",
				RawEventType:   "error",
				RawData:        []byte(`{"error":{"type":"overloaded_error","message":"anthropic overloaded"}}`),
				Error:          &canonical.StreamError{Type: "overloaded_error", Message: "anthropic overloaded"},
			},
			wantEventName:  "response.failed",
			wantContains:   []string{`"type":"response.failed"`, `"message":"anthropic overloaded"`},
			forbidContains: []string{`"error":{"type":"overloaded_error"`},
		},
		{
			name:   "gemini upstream to openai compatible client",
			target: openaicompat.NewAdapter(),
			event: &canonical.StreamEvent{
				Type:           canonical.StreamEventDelta,
				SourceProtocol: "gemini",
				RawEventType:   "",
				RawData:        []byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"hello chat client"}]}}]}`),
				Index:          0,
				Delta:          &canonical.StreamDelta{Text: "hello chat client"},
				ContentDelta:   []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hello chat client"}},
			},
			wantEventName:  "",
			wantContains:   []string{`"object":"chat.completion.chunk"`, `"content":"hello chat client"`},
			forbidContains: []string{`"candidates"`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eventName, data, err := tt.target.EncodeStreamEvent(tt.event)
			if err != nil {
				t.Fatalf("EncodeStreamEvent: %v", err)
			}
			if eventName != tt.wantEventName {
				t.Fatalf("eventName = %q, want %q; data=%s", eventName, tt.wantEventName, data)
			}
			for _, want := range tt.wantContains {
				if !bytes.Contains(data, []byte(want)) {
					t.Fatalf("encoded data = %s, want substring %q", data, want)
				}
			}
			for _, forbid := range tt.forbidContains {
				if bytes.Contains(data, []byte(forbid)) {
					t.Fatalf("encoded data = %s, must not contain upstream-format substring %q", data, forbid)
				}
			}
		})
	}
}

func TestSameFormatStreamEncodeAllowsRawDataPassthrough(t *testing.T) {
	tests := []struct {
		name          string
		target        streamEncodingAdapter
		event         *canonical.StreamEvent
		wantEventName string
		wantData      string
	}{
		{
			name:   "anthropic raw event",
			target: anthropic.NewAdapter(),
			event: &canonical.StreamEvent{
				Type:           canonical.StreamEventDelta,
				SourceProtocol: "anthropic",
				RawEventType:   "content_block_delta",
				RawData:        []byte(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"raw anthropic"}}`),
				Delta:          &canonical.StreamDelta{Text: "recomposed should not be used"},
			},
			wantEventName: "content_block_delta",
			wantData:      `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"raw anthropic"}}`,
		},
		{
			name:   "openai responses raw event",
			target: openairesponses.NewAdapter(),
			event: &canonical.StreamEvent{
				Type:           canonical.StreamEventDelta,
				SourceProtocol: "openairesponses",
				RawEventType:   "response.output_text.delta",
				RawData:        []byte(`{"type":"response.output_text.delta","delta":"raw responses"}`),
				Delta:          &canonical.StreamDelta{Text: "recomposed should not be used"},
			},
			wantEventName: "response.output_text.delta",
			wantData:      `{"type":"response.output_text.delta","delta":"raw responses"}`,
		},
		{
			name:   "openai compatible raw event",
			target: openaicompat.NewAdapter(),
			event: &canonical.StreamEvent{
				Type:           canonical.StreamEventDelta,
				SourceProtocol: "openaicompat",
				RawEventType:   "",
				RawData:        []byte(`{"id":"chatcmpl_raw","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"raw chat"}}]}`),
				Delta:          &canonical.StreamDelta{Text: "recomposed should not be used"},
			},
			wantEventName: "",
			wantData:      `{"id":"chatcmpl_raw","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"raw chat"}}]}`,
		},
		{
			name:   "gemini raw event",
			target: gemini.NewAdapter(),
			event: &canonical.StreamEvent{
				Type:           canonical.StreamEventDelta,
				SourceProtocol: "gemini",
				RawEventType:   "",
				RawData:        []byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"raw gemini"}]}}]}`),
				Delta:          &canonical.StreamDelta{Text: "recomposed should not be used"},
			},
			wantEventName: "",
			wantData:      `{"candidates":[{"content":{"role":"model","parts":[{"text":"raw gemini"}]}}]}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eventName, data, err := tt.target.EncodeStreamEvent(tt.event)
			if err != nil {
				t.Fatalf("EncodeStreamEvent: %v", err)
			}
			if eventName != tt.wantEventName {
				t.Fatalf("eventName = %q, want %q", eventName, tt.wantEventName)
			}
			if string(data) != tt.wantData {
				t.Fatalf("data = %s, want exact raw data %s", data, tt.wantData)
			}
		})
	}
}

func TestCrossFormatTerminalFinalizationRecomposition(t *testing.T) {
	tests := []struct {
		name           string
		target         streamEncodingAdapter
		events         []*canonical.StreamEvent
		wantEventNames []string
		wantContains   []string
		forbidContains []string
	}{
		{
			name:   "anthropic message delta and stop to openai responses completed",
			target: openairesponses.NewAdapter(),
			events: []*canonical.StreamEvent{
				{
					Type:           canonical.StreamEventDelta,
					SourceProtocol: "anthropic",
					RawEventType:   "message_delta",
					RawData:        []byte(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7}}`),
					Index:          3,
					Delta:          &canonical.StreamDelta{StopReason: canonical.StopReasonEnd},
					Usage:          &canonical.Usage{InputTokens: 11, OutputTokens: 7, TotalTokens: 18},
				},
				{
					Type:           canonical.StreamEventDone,
					SourceProtocol: "anthropic",
					RawEventType:   "message_stop",
					RawData:        []byte(`{"type":"message_stop"}`),
					Index:          3,
					FinishReason:   string(canonical.StopReasonEnd),
				},
			},
			wantEventNames: []string{"response.completed"},
			wantContains:   []string{`"type":"response.completed"`, `"input_tokens":11`, `"output_tokens":7`, `"total_tokens":18`},
			forbidContains: []string{"message_delta", "message_stop", `response.output_text.delta`},
		},
		{
			name:   "openai responses completed to chat final usage chunk and done marker",
			target: openaicompat.NewAdapter(),
			events: []*canonical.StreamEvent{
				{
					Type:           canonical.StreamEventDone,
					SourceProtocol: "openairesponses",
					RawEventType:   "response.completed",
					RawData:        []byte(`{"type":"response.completed","response":{"usage":{"input_tokens":5,"output_tokens":8,"total_tokens":13}}}`),
					Index:          2,
					OutputIndex:    4,
					ContentIndex:   6,
					SequenceNumber: 9,
					FinishReason:   string(canonical.StopReasonEnd),
					Delta:          &canonical.StreamDelta{StopReason: canonical.StopReasonEnd},
					Usage:          &canonical.Usage{InputTokens: 5, OutputTokens: 8, TotalTokens: 13, CacheReadTokens: 3, ReasoningTokens: 2},
				},
			},
			wantEventNames: []string{"", ""},
			wantContains:   []string{`"object":"chat.completion.chunk"`, `"index":2`, `"finish_reason":"stop"`, `"prompt_tokens":5`, `"completion_tokens":8`, `"total_tokens":13`, `"cached_tokens":3`, `"reasoning_tokens":2`, "[DONE]"},
			forbidContains: []string{"response.completed"},
		},
		{
			name:   "chat finish usage and done marker to anthropic message delta and stop",
			target: anthropic.NewAdapter(),
			events: []*canonical.StreamEvent{
				{
					Type:           canonical.StreamEventDelta,
					SourceProtocol: "openaicompat",
					RawEventType:   "",
					RawData:        []byte(`{"object":"chat.completion.chunk","choices":[{"index":1,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":4,"completion_tokens":6,"total_tokens":10}}`),
					Index:          1,
					Delta:          &canonical.StreamDelta{StopReason: canonical.StopReasonEnd},
					Usage:          &canonical.Usage{InputTokens: 4, OutputTokens: 6, TotalTokens: 10},
				},
				{
					Type:           canonical.StreamEventDone,
					SourceProtocol: "openaicompat",
					RawEventType:   "",
					RawData:        []byte(`[DONE]`),
					Index:          1,
					FinishReason:   string(canonical.StopReasonEnd),
				},
			},
			wantEventNames: []string{"message_delta", "message_stop"},
			wantContains:   []string{`"type":"message_delta"`, `"stop_reason":"end_turn"`, `"input_tokens":4`, `"output_tokens":6`, `"type":"message_stop"`},
			forbidContains: []string{"chat.completion.chunk", "[DONE]"},
		},
		{
			name:   "gemini final usage to openai responses completed",
			target: openairesponses.NewAdapter(),
			events: []*canonical.StreamEvent{
				{
					Type:           canonical.StreamEventDone,
					SourceProtocol: "gemini",
					RawEventType:   "",
					RawData:        []byte(`{"candidates":[{"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":4,"totalTokenCount":7}}`),
					Index:          5,
					FinishReason:   string(canonical.StopReasonStop),
					Delta:          &canonical.StreamDelta{StopReason: canonical.StopReasonStop},
					Usage:          &canonical.Usage{InputTokens: 3, OutputTokens: 4, TotalTokens: 7, CacheReadTokens: 1},
				},
			},
			wantEventNames: []string{"response.completed"},
			wantContains:   []string{`"type":"response.completed"`, `"input_tokens":3`, `"output_tokens":4`, `"total_tokens":7`, `"cached_tokens":1`},
			forbidContains: []string{"usageMetadata", `"candidates"`},
		},
		{
			name:   "chat finish and done to gemini final response",
			target: gemini.NewAdapter(),
			events: []*canonical.StreamEvent{
				{
					Type:           canonical.StreamEventDelta,
					SourceProtocol: "openaicompat",
					RawEventType:   "",
					RawData:        []byte(`{"object":"chat.completion.chunk","choices":[{"index":4,"delta":{},"finish_reason":"length"}],"usage":{"prompt_tokens":9,"completion_tokens":10,"total_tokens":19}}`),
					Index:          4,
					Delta:          &canonical.StreamDelta{StopReason: canonical.StopReasonMaxTokens},
					Usage:          &canonical.Usage{InputTokens: 9, OutputTokens: 10, TotalTokens: 19},
				},
				{
					Type:           canonical.StreamEventDone,
					SourceProtocol: "openaicompat",
					RawEventType:   "",
					RawData:        []byte(`[DONE]`),
					Index:          4,
				},
			},
			wantEventNames: []string{""},
			wantContains:   []string{`"finishReason":"MAX_TOKENS"`, `"promptTokenCount":9`, `"candidatesTokenCount":10`, `"totalTokenCount":19`},
			forbidContains: []string{"chat.completion.chunk", "[DONE]"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotNames, gotPayloads := encodeTerminalSequence(t, tt.target, tt.events)
			if len(gotNames) != len(tt.wantEventNames) {
				t.Fatalf("event names = %v, want %v; payloads=%v", gotNames, tt.wantEventNames, gotPayloads)
			}
			for i, want := range tt.wantEventNames {
				if gotNames[i] != want {
					t.Fatalf("eventNames[%d] = %q, want %q; payload=%s", i, gotNames[i], want, gotPayloads[i])
				}
			}
			transcript := strings.Join(gotPayloads, "\n")
			for _, want := range tt.wantContains {
				if !strings.Contains(transcript, want) {
					t.Fatalf("transcript = %s, want substring %q", transcript, want)
				}
			}
			for _, forbid := range tt.forbidContains {
				if strings.Contains(transcript, forbid) {
					t.Fatalf("transcript = %s, must not contain upstream-format substring %q", transcript, forbid)
				}
			}
		})
	}
}

func encodeTerminalSequence(t *testing.T, target streamEncodingAdapter, events []*canonical.StreamEvent) ([]string, []string) {
	t.Helper()
	var names []string
	var payloads []string
	var pending *canonical.StreamEvent
	for _, evt := range events {
		if evt.Type == canonical.StreamEventDelta && evt.Delta != nil && evt.Delta.StopReason != "" {
			pending = cloneStreamEvent(evt)
			continue
		}
		if evt.Type == canonical.StreamEventDone && pending != nil {
			done := cloneStreamEvent(evt)
			if done.Usage == nil {
				done.Usage = pending.Usage
			}
			if done.Delta == nil || done.Delta.StopReason == "" {
				done.Delta = pending.Delta
			}
			if done.FinishReason == "" {
				done.FinishReason = string(pending.Delta.StopReason)
			}
			evt = done
			pending = nil
		}
		eventNames, datas := encodeTerminalCandidate(t, target, evt)
		names = append(names, eventNames...)
		payloads = append(payloads, datas...)
	}
	return names, payloads
}

func encodeTerminalCandidate(t *testing.T, target streamEncodingAdapter, evt *canonical.StreamEvent) ([]string, []string) {
	t.Helper()
	encoded, err := encodeStreamEventsForTest(target, evt)
	if err != nil {
		t.Fatalf("EncodeStreamEvent(%s): %v", evt.Type, err)
	}
	names := make([]string, 0, len(encoded))
	payloads := make([]string, 0, len(encoded))
	for _, event := range encoded {
		if event.Data == nil {
			continue
		}
		names = append(names, event.EventName)
		payloads = append(payloads, string(event.Data))
	}
	return names, payloads
}

func encodeStreamEventsForTest(target streamEncodingAdapter, evt *canonical.StreamEvent) ([]encodedStreamEventForTest, error) {
	type multiEncoder interface {
		EncodeStreamEvents(*canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error)
	}
	if multi, ok := target.(multiEncoder); ok {
		encoded, err := multi.EncodeStreamEvents(evt)
		if err != nil {
			return nil, err
		}
		out := make([]encodedStreamEventForTest, 0, len(encoded))
		for _, event := range encoded {
			out = append(out, encodedStreamEventForTest{EventName: event.EventName, Data: event.Data})
		}
		return out, nil
	}
	eventName, data, err := target.EncodeStreamEvent(evt)
	if err != nil || data == nil {
		return nil, err
	}
	return []encodedStreamEventForTest{{EventName: eventName, Data: data}}, nil
}

type encodedStreamEventForTest = struct {
	EventName string
	Data      []byte
}

func cloneStreamEvent(evt *canonical.StreamEvent) *canonical.StreamEvent {
	if evt == nil {
		return nil
	}
	cloned := *evt
	return &cloned
}
