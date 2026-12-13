package gemini

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func toolDelta(id, name, args string, complete bool) *canonical.StreamEvent {
	tc := canonical.ToolCallDelta{ID: id, Name: name, Arguments: args, Complete: complete}
	return &canonical.StreamEvent{
		Type:           canonical.StreamEventDelta,
		SourceProtocol: "openairesponses",
		Delta:          &canonical.StreamDelta{ToolCall: &tc},
		ToolCallDelta:  []canonical.ToolCallDelta{tc},
	}
}

func textDelta(text string) *canonical.StreamEvent {
	return &canonical.StreamEvent{
		Type:           canonical.StreamEventDelta,
		SourceProtocol: "openairesponses",
		Delta:          &canonical.StreamDelta{Text: text},
		ContentDelta:   []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: text}},
	}
}

func stopDelta(stop canonical.StopReason) *canonical.StreamEvent {
	return &canonical.StreamEvent{
		Type:           canonical.StreamEventDelta,
		SourceProtocol: "openairesponses",
		Delta:          &canonical.StreamDelta{StopReason: stop},
		Usage:          &canonical.Usage{InputTokens: 120, OutputTokens: 40, TotalTokens: 160},
	}
}

func encodeAll(t *testing.T, events ...*canonical.StreamEvent) []geminiResponse {
	t.Helper()
	enc := NewAdapter().NewStreamEncoder()
	var out []geminiResponse
	for _, evt := range events {
		frames, err := protocol.EncodePreparedStreamEvents(enc, evt)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		for _, f := range frames {
			var resp geminiResponse
			if err := json.Unmarshal(f.Data, &resp); err != nil {
				t.Fatalf("frame %s: %v", f.Data, err)
			}
			out = append(out, resp)
		}
	}
	return out
}

type framePart struct {
	text     string
	thought  bool
	call     string
	args     map[string]any
	finish   string
	hasUsage bool
}

func flatten(frames []geminiResponse) []framePart {
	var out []framePart
	for _, f := range frames {
		for _, c := range f.Candidates {
			for _, p := range c.Content.Parts {
				fp := framePart{text: p.Text, thought: p.Thought}
				if p.FunctionCall != nil {
					fp.call = p.FunctionCall.Name
					fp.args = p.FunctionCall.Args
				}
				out = append(out, fp)
			}
			if c.FinishReason != "" {
				out = append(out, framePart{finish: c.FinishReason, hasUsage: f.UsageMetadata != nil})
			}
		}
	}
	return out
}

func TestStreamEncoderJoinsToolArgumentFragments(t *testing.T) {
	pieces := []string{`{"command":"`, "mise", " run", " check", " ", "2", ">&", "1", `"}`}
	events := []*canonical.StreamEvent{
		{Type: canonical.StreamEventStart, SourceProtocol: "openairesponses", Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "call_1", Name: "bash"}}},
	}
	for _, piece := range pieces {
		events = append(events, toolDelta("call_1", "bash", piece, false))
	}
	events = append(events,
		toolDelta("call_1", "bash", `{"command":"mise run check 2>&1"}`, true),
		toolDelta("call_1", "bash", `{"command":"mise run check 2>&1"}`, true),
		stopDelta(canonical.StopReasonToolUse),
	)
	parts := flatten(encodeAll(t, events...))
	if len(parts) != 2 {
		t.Fatalf("parts = %+v, want one functionCall and one finish", parts)
	}
	if parts[0].call != "bash" || parts[0].args["command"] != "mise run check 2>&1" {
		t.Fatalf("functionCall = %+v, want bash with command %q", parts[0], "mise run check 2>&1")
	}
	if parts[1].finish != "STOP" || !parts[1].hasUsage {
		t.Fatalf("finish part = %+v, want STOP with usage", parts[1])
	}
}

func TestStreamEncoderFlushesToolCallAtBoundaries(t *testing.T) {
	parts := flatten(encodeAll(t,
		toolDelta("call_1", "Read", `{"path":`, false),
		toolDelta("", "", ` "a.go"}`, false),
		toolDelta("call_2", "Read", `{"path": "b.go"}`, false),
		textDelta("读完了 "),
		toolDelta("call_3", "Grep", `{"q": " x "}`, false),
		&canonical.StreamEvent{Type: canonical.StreamEventDone, SourceProtocol: "openairesponses"},
	))
	want := []framePart{
		{call: "Read", args: map[string]any{"path": "a.go"}},
		{call: "Read", args: map[string]any{"path": "b.go"}},
		{text: "读完了 "},
		{call: "Grep", args: map[string]any{"q": " x "}},
		{finish: "STOP"},
	}
	if len(parts) != len(want) {
		t.Fatalf("parts = %+v, want %+v", parts, want)
	}
	for i := range want {
		got, w := parts[i], want[i]
		if got.call != w.call || got.text != w.text || got.finish != w.finish {
			t.Fatalf("part %d = %+v, want %+v", i, got, w)
		}
		for k, v := range w.args {
			if got.args[k] != v {
				t.Fatalf("part %d args = %v, want %v", i, got.args, w.args)
			}
		}
	}
}

func TestStreamEncoderWithoutToolsMatchesStatelessEncoding(t *testing.T) {
	a := NewAdapter()
	enc := a.NewStreamEncoder()
	events := []*canonical.StreamEvent{
		{Type: canonical.StreamEventStart, SourceProtocol: "openairesponses"},
		{Type: canonical.StreamEventDelta, SourceProtocol: "openairesponses", ReasoningDelta: []canonical.ContentBlock{{Type: canonical.ContentTypeReasoning, Text: "\n"}}},
		textDelta(" "),
		textDelta("2>&1"),
		stopDelta(canonical.StopReasonEnd),
		{Type: canonical.StreamEventDone, SourceProtocol: "openairesponses"},
		{Type: canonical.StreamEventDelta, SourceProtocol: "gemini", RawData: []byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":" raw"}]}}]}`)},
	}
	for i, evt := range events {
		got, err := protocol.EncodePreparedStreamEvents(enc, evt)
		if err != nil {
			t.Fatalf("event %d stateful: %v", i, err)
		}
		want, err := a.EncodeStreamEvents(evt)
		if err != nil {
			t.Fatalf("event %d stateless: %v", i, err)
		}
		if len(got) != len(want) {
			t.Fatalf("event %d frames = %d, want %d", i, len(got), len(want))
		}
		for j := range want {
			if got[j].EventName != want[j].EventName || !bytes.Equal(got[j].Data, want[j].Data) {
				t.Fatalf("event %d frame %d = %s, want %s", i, j, got[j].Data, want[j].Data)
			}
		}
	}
}

func TestStreamEncoderUncommittedPrepareKeepsState(t *testing.T) {
	enc := NewAdapter().NewStreamEncoder()
	if _, err := protocol.EncodePreparedStreamEvents(enc, toolDelta("call_1", "bash", `{"command":"ls`, false)); err != nil {
		t.Fatalf("encode: %v", err)
	}
	if _, err := enc.PrepareStreamEvents(toolDelta("call_1", "bash", ` /discarded`, false)); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if _, err := protocol.EncodePreparedStreamEvents(enc, toolDelta("call_1", "bash", ` -la"}`, false)); err != nil {
		t.Fatalf("encode: %v", err)
	}
	frames, err := protocol.EncodePreparedStreamEvents(enc, stopDelta(canonical.StopReasonToolUse))
	if err != nil {
		t.Fatalf("encode stop: %v", err)
	}
	var resp geminiResponse
	if err := json.Unmarshal(frames[0].Data, &resp); err != nil {
		t.Fatalf("frame: %v", err)
	}
	call := resp.Candidates[0].Content.Parts[0].FunctionCall
	if call == nil || call.Args["command"] != "ls -la" {
		t.Fatalf("functionCall = %+v, want command %q", call, "ls -la")
	}
}
