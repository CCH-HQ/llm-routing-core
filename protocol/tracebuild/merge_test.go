// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func readWire(t *testing.T, rel string) []byte {
	t.Helper()
	p := filepath.Join(wireRoot, rel)
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		t.Skipf("wire fixtures not available outside monorepo: %s", p)
	}
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestMergeStreamAnthropicAssemblesToolInput(t *testing.T) {
	merged, err := MergeStream(formatAnthropic, readWire(t, "anthropic/anthropic-messages/conversation.messages/stream/edge-tooluse-0001/response.stream.sse"))
	if err != nil {
		t.Fatal(err)
	}
	root := gjson.ParseBytes(merged)
	if got := root.Get("content.1.input.city").String(); got != "Paris" {
		t.Fatalf("tool input city = %q in %s", got, merged)
	}
	if root.Get("stop_reason").String() != "tool_use" || root.Get("usage.output_tokens").Int() == 0 {
		t.Fatalf("message_delta not merged: %s", merged)
	}
}

func TestMergeStreamAnthropicKeepsUnparsableToolInput(t *testing.T) {
	wire := "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"t\",\"name\":\"n\",\"input\":{}}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"a\\\": \"}}\n\n"
	merged, err := MergeStream(formatAnthropic, []byte(wire))
	if err != nil {
		t.Fatal(err)
	}
	if got := gjson.GetBytes(merged, "content.0.input_raw").String(); got != `{"a": ` {
		t.Fatalf("input_raw = %q", got)
	}
}

func TestMergeStreamOpenAIChatAssemblesToolCalls(t *testing.T) {
	merged, err := MergeStream(formatOpenAIChat, readWire(t, "openai/openai-compatible/conversation.chat_completion/stream/edge-tooluse-0001/response.stream.sse"))
	if err != nil {
		t.Fatal(err)
	}
	args := gjson.GetBytes(merged, "choices.0.message.tool_calls.0.function.arguments").String()
	if !gjson.Valid(args) || gjson.Get(args, "city").String() != "Paris" {
		t.Fatalf("tool call arguments = %q", args)
	}
	if gjson.GetBytes(merged, "choices.0.message.reasoning_content").String() == "" {
		t.Fatal("reasoning content not merged")
	}
	if gjson.GetBytes(merged, "choices.0.finish_reason").String() != "tool_calls" {
		t.Fatalf("finish reason = %s", gjson.GetBytes(merged, "choices.0.finish_reason").Raw)
	}
}

func TestMergeStreamResponsesUsesTerminalResponse(t *testing.T) {
	merged, err := MergeStream(formatOpenAIResponses, readWire(t, "openai/openai-responses/conversation.responses/stream/happy-0001/response.stream.sse"))
	if err != nil {
		t.Fatal(err)
	}
	root := gjson.ParseBytes(merged)
	if root.Get("status").String() != "completed" || len(root.Get("output").Array()) == 0 {
		t.Fatalf("merged response = %s", merged)
	}
}

func TestMergeStreamResponsesRebuildsFromItemsWithoutTerminal(t *testing.T) {
	wire := "event: response.output_item.added\ndata: {\"type\":\"response.output_item.added\",\"output_index\":0,\"item\":{\"id\":\"m1\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[]}}\n\n" +
		"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"item_id\":\"m1\",\"output_index\":0,\"content_index\":0,\"delta\":\"Hel\"}\n\n" +
		"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"item_id\":\"m1\",\"output_index\":0,\"content_index\":0,\"delta\":\"lo\"}\n\n"
	merged, err := MergeStream(formatOpenAIResponses, []byte(wire))
	if err != nil {
		t.Fatal(err)
	}
	if got := gjson.GetBytes(merged, "output.0.content.0.text").String(); got != "Hello" {
		t.Fatalf("text = %q in %s", got, merged)
	}
}

func TestMergeStreamGeminiConcatenatesText(t *testing.T) {
	wire := readWire(t, "google/gemini-generate/conversation.gemini_generate_content/stream_generate/happy-0001/response.stream.sse")
	var want strings.Builder
	for _, frame := range parseSSE(wire) {
		gjson.Get(frame.Data, "candidates.0.content.parts").ForEach(func(_, part gjson.Result) bool {
			if !part.Get("thought").Bool() {
				want.WriteString(part.Get("text").String())
			}
			return true
		})
	}
	merged, err := MergeStream(formatGemini, wire)
	if err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	gjson.GetBytes(merged, "candidates.0.content.parts").ForEach(func(_, part gjson.Result) bool {
		if !part.Get("thought").Bool() {
			got.WriteString(part.Get("text").String())
		}
		return true
	})
	if got.String() != want.String() || got.Len() == 0 {
		t.Fatalf("merged text = %q, want %q", got.String(), want.String())
	}
	if !gjson.GetBytes(merged, "usageMetadata").Exists() {
		t.Fatal("usageMetadata missing")
	}
}

func TestMergeStreamGeminiJSONArrayStream(t *testing.T) {
	wire := []byte(`[{"candidates":[{"content":{"role":"model","parts":[{"text":"a"}]}}]},{"candidates":[{"content":{"parts":[{"text":"b"}]},"finishReason":"STOP"}],"usageMetadata":{"totalTokenCount":3}}]`)
	merged, err := MergeStream(formatGemini, wire)
	if err != nil {
		t.Fatal(err)
	}
	if gjson.GetBytes(merged, "candidates.0.content.parts.0.text").String() != "ab" || gjson.GetBytes(merged, "candidates.0.finishReason").String() != "STOP" {
		t.Fatalf("merged = %s", merged)
	}
}

func TestMergeStreamUnsupportedProtocol(t *testing.T) {
	if _, err := MergeStream("unknown", []byte("data: {}\n\n")); err == nil {
		t.Fatal("unsupported protocol accepted")
	}
}

func TestBuildRejectsUnknownEndpoint(t *testing.T) {
	if _, err := Build(Input{CatalogEndpointID: "no.such.endpoint"}); err == nil {
		t.Fatal("unknown endpoint accepted")
	}
	if _, err := Build(Input{Protocol: "no-such-protocol"}); err == nil {
		t.Fatal("unknown protocol accepted")
	}
	trace, err := Build(Input{Protocol: formatAnthropic, Request: []byte(`{"messages":[{"role":"user","content":"hi"}]}`)})
	if err != nil || trace.Operation != "conversation.anthropic_messages.create" || len(trace.Request) != 1 {
		t.Fatalf("protocol fallback trace = %+v, %v", trace, err)
	}
}

func TestBuildInvalidBodiesProduceWarningsNotErrors(t *testing.T) {
	trace, err := Build(Input{CatalogEndpointID: epChat, Request: []byte("not json"), Response: []byte("<html>bad gateway</html>"), StatusCode: 502})
	if err != nil {
		t.Fatal(err)
	}
	if len(trace.Warnings) == 0 || trace.Request[0].Type != BlockUnknown || trace.Response[0].Type != BlockError {
		t.Fatalf("trace = %+v", trace)
	}
}
