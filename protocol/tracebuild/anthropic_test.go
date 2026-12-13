// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func buildWire(t *testing.T, wire string) (Trace, Input) {
	t.Helper()
	in := goldenCase{endpoint: epAnthropic, wire: wire}.input(t)
	trace, err := Build(in)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return trace, in
}

func blockAt(t *testing.T, blocks []Block, path string) (Block, int) {
	t.Helper()
	for i, b := range blocks {
		if b.Path == path {
			return b, i
		}
	}
	t.Fatalf("no block at %s", path)
	return Block{}, -1
}

func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var va, vb any
	if err := json.Unmarshal(a, &va); err != nil {
		t.Fatalf("unmarshal %s: %v", a, err)
	}
	if err := json.Unmarshal(b, &vb); err != nil {
		t.Fatalf("unmarshal %s: %v", b, err)
	}
	return reflect.DeepEqual(va, vb)
}

func metaJSON(t *testing.T, b Block, key string) []byte {
	t.Helper()
	v, ok := b.Meta[key]
	if !ok {
		t.Fatalf("block %s has no meta.%s: %+v", b.Path, key, b.Meta)
	}
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func sortedMetaKeys(b Block) []string {
	keys := make([]string, 0, len(b.Meta))
	for k := range b.Meta {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func TestAnthropicMessageFieldsPrecedeMessageContent(t *testing.T) {
	trace, _ := buildWire(t, wireClaudeCodeStream)
	fields := blocksOfType(trace.Request, BlockMessageFields)
	if len(fields) != 2 {
		t.Fatalf("message_fields blocks = %+v, want messages[3] and messages[5]", fields)
	}
	clearAt, clearAtIndex := blockAt(t, trace.Request, "request.messages[3]")
	if clearAt.Type != BlockMessageFields || clearAt.Role != "system" || !sameJSON(t, metaJSON(t, clearAt, "clear_at"), []byte(`"next_user_message"`)) {
		t.Fatalf("messages[3] fields = %+v", clearAt)
	}
	if keys := sortedMetaKeys(clearAt); !slices.Equal(keys, []string{"clear_at"}) {
		t.Fatalf("messages[3] meta keys = %v", keys)
	}
	content, contentIndex := blockAt(t, trace.Request, "request.messages[3].content")
	if contentIndex != clearAtIndex+1 || content.Text != "Request every independent read in one turn." {
		t.Fatalf("messages[3] content block at %d (fields at %d): %+v", contentIndex, clearAtIndex, content)
	}
	effort, effortIndex := blockAt(t, trace.Request, "request.messages[5]")
	if effort.Type != BlockMessageFields || effort.Role != "system" || !sameJSON(t, metaJSON(t, effort, "output_config"), []byte(`{"effort":"low"}`)) {
		t.Fatalf("messages[5] fields = %+v", effort)
	}
	if next := trace.Request[effortIndex+1]; !strings.HasPrefix(next.Path, "request.messages[6]") {
		t.Fatalf("block after empty messages[5] = %+v", next)
	}

	emptyOnly, err := Build(Input{CatalogEndpointID: epAnthropic, Request: []byte(`{"messages":[{"role":"system","content":[]},{"role":"user","content":"hi"}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	empty, _ := blockAt(t, emptyOnly.Request, "request.messages[0]")
	if empty.Type != BlockMessageFields || empty.Role != "system" || len(empty.Meta) != 0 {
		t.Fatalf("empty content message = %+v", empty)
	}
	if len(blocksOfType(emptyOnly.Request, BlockMessageFields)) != 1 {
		t.Fatalf("plain message produced message_fields: %+v", emptyOnly.Request)
	}
}

func TestAnthropicResponseFieldsFollowContent(t *testing.T) {
	trace, in := buildWire(t, wireClaudeCodeCreate)
	fields, index := blockAt(t, trace.Response, "response")
	if fields.Type != BlockResponseFields || fields.Role != "assistant" {
		t.Fatalf("response fields block = %+v", fields)
	}
	if last, _ := blockAt(t, trace.Response, "response.content[5]"); index == 0 || trace.Response[index-1].Path != last.Path {
		t.Fatalf("response_fields at %d does not follow the last content block", index)
	}
	want := []string{"context_management", "diagnostics", "future_top_level_field", "id", "input_transformations", "model", "safeguard_results", "stop_details", "stop_reason", "stop_sequence", "usage"}
	if keys := sortedMetaKeys(fields); !slices.Equal(keys, want) {
		t.Fatalf("response_fields keys = %v, want %v", keys, want)
	}
	for _, key := range want {
		if !sameJSON(t, metaJSON(t, fields, key), []byte(gjson.GetBytes(in.Response, key).Raw)) {
			t.Errorf("response_fields.%s = %s, want %s", key, metaJSON(t, fields, key), gjson.GetBytes(in.Response, key).Raw)
		}
	}

	stream, _ := buildWire(t, wireClaudeCodeStream)
	merged, _ := blockAt(t, stream.Response, "merged")
	if merged.Type != BlockResponseFields || !sameJSON(t, metaJSON(t, merged, "stop_reason"), []byte(`"tool_use"`)) {
		t.Fatalf("merged response_fields = %+v", merged)
	}

	errTrace, _ := buildWire(t, "anthropic/anthropic-messages/conversation.messages/create/error-badmodel-0001")
	if got := blocksOfType(errTrace.Response, BlockResponseFields); len(got) != 0 {
		t.Fatalf("error-only body produced response_fields: %+v", got)
	}
}

func TestMergeAnthropicMessageDeltaTopLevelFields(t *testing.T) {
	merged, err := MergeStream(formatAnthropic, readWire(t, wireClaudeCodeStream+"/response.stream.sse"))
	if err != nil {
		t.Fatal(err)
	}
	root := gjson.ParseBytes(merged)
	if got := root.Get("safeguard_results.0.verdict").String(); got != "allow" {
		t.Fatalf("safeguard_results not merged: %s", merged)
	}
	if got := len(root.Get("context_management.applied_edits").Array()); got != 2 {
		t.Fatalf("context_management.applied_edits = %d entries in %s", got, merged)
	}
	transformations := root.Get("input_transformations").Array()
	if len(transformations) != 1 || transformations[0].Get("type").String() != "thinking_dropped" {
		t.Fatalf("input_transformations = %s, want the message_delta value", root.Get("input_transformations").Raw)
	}
	if root.Get("diagnostics.cache.prefix_hash").String() != "e2e" {
		t.Fatalf("message_start diagnostics lost: %s", merged)
	}
	for _, key := range []string{"delta", "future_field", "index"} {
		if root.Get(key).Exists() {
			t.Fatalf("merged message carries %q: %s", key, merged)
		}
	}
}

func TestAnthropicUnknownStreamEventBecomesUnknownBlock(t *testing.T) {
	trace, in := buildWire(t, wireClaudeCodeStream)
	frames := parseSSE(in.Frames)
	unknown := blocksOfType(trace.Response, BlockUnknown)
	if len(unknown) != 1 {
		t.Fatalf("unknown blocks = %+v", unknown)
	}
	block := unknown[0]
	if block.Path != "merged.events[15]" || frames[15].Event != "future_stream_event" {
		t.Fatalf("unknown event path = %s (frame 15 is %q)", block.Path, frames[15].Event)
	}
	if !sameJSON(t, metaJSON(t, block, "eventType"), []byte(`"future_stream_event"`)) {
		t.Fatalf("unknown event meta = %+v", block.Meta)
	}
	if !sameJSON(t, block.Output, []byte(frames[15].Data)) {
		t.Fatalf("unknown event output = %s, want %s", block.Output, frames[15].Data)
	}
	if got := gjson.GetBytes(block.Output, "future_field.nested.1").Raw; got != "2.50" {
		t.Fatalf("number lost its original text: %s", got)
	}
	for _, b := range trace.Response {
		if strings.HasPrefix(b.Path, "merged.events") && b.Path != block.Path {
			t.Fatalf("known event produced a block: %+v", b)
		}
	}
}

func TestAnthropicCacheControlOnBlocks(t *testing.T) {
	trace, in := buildWire(t, wireClaudeCodeStream)
	withCache := map[string]string{
		"request.system[1]":              "system.1.cache_control",
		"request.system[2]":              "system.2.cache_control",
		"request.tools[1]":               "tools.1.cache_control",
		"request.messages[0].content[1]": "messages.0.content.1.cache_control",
		"request.messages[4].content[4]": "messages.4.content.4.cache_control",
		"request.messages[7].content[0]": "messages.7.content.0.cache_control",
	}
	for path, wirePath := range withCache {
		block, _ := blockAt(t, trace.Request, path)
		want := gjson.GetBytes(in.Request, wirePath).Raw
		if !sameJSON(t, metaJSON(t, block, "cacheControl"), []byte(want)) {
			t.Errorf("%s cacheControl = %s, want %s", path, metaJSON(t, block, "cacheControl"), want)
		}
	}
	toolResult, _ := blockAt(t, trace.Request, "request.messages[7].content[0]")
	if toolResult.Meta["isError"] != true {
		t.Fatalf("tool_result lost isError: %+v", toolResult.Meta)
	}
	for _, path := range []string{"request.system[0]", "request.tools[0]", "request.messages[0].content[0]"} {
		block, _ := blockAt(t, trace.Request, path)
		if _, ok := block.Meta["cacheControl"]; ok {
			t.Errorf("%s has cacheControl without cache_control in the request", path)
		}
	}
}

func TestAnthropicToolDefinitionKeepsWholeTool(t *testing.T) {
	trace, in := buildWire(t, wireClaudeCodeStream)
	tools := blocksOfType(trace.Request, BlockToolDefinition)
	if len(tools) != 6 {
		t.Fatalf("tool definitions = %d", len(tools))
	}
	for i, tool := range tools {
		want := gjson.GetBytes(in.Request, "tools."+strconv.Itoa(i)).Raw
		if !sameJSON(t, tool.Output, []byte(want)) {
			t.Errorf("tools[%d] output = %s, want %s", i, tool.Output, want)
		}
	}
	if gjson.GetBytes(tools[0].Output, "strict").Bool() != true || gjson.GetBytes(tools[2].Output, "defer_loading").Bool() != true {
		t.Fatalf("strict / defer_loading missing: %s %s", tools[0].Output, tools[2].Output)
	}
	if tools[5].Meta["toolType"] != "advisor_20260301" || gjson.GetBytes(tools[5].Output, "model").String() != "claude-opus-5-5" {
		t.Fatalf("advisor tool = %+v", tools[5])
	}
	if _, ok := tools[0].Meta["toolType"]; ok {
		t.Fatalf("custom tool has toolType: %+v", tools[0].Meta)
	}
}

func TestAnthropicServerAndMCPToolUse(t *testing.T) {
	response := []byte(`{"id":"msg_mcp","type":"message","role":"assistant","content":[
		{"type":"mcp_tool_use","id":"mcptoolu_01","name":"create_issue","server_name":"github","input":{"title":"Token is empty"}},
		{"type":"mcp_tool_result","tool_use_id":"mcptoolu_01","is_error":false,"content":[{"type":"text","text":"Issue #7 created"}]},
		{"type":"server_tool_use","id":"srvtoolu_01","name":"web_search","input":{"query":"go token default"}},
		{"type":"server_tool_use","id":"srvtoolu_02","name":"code_execution","input":{"code":"print(1)"}},
		{"type":"tool_use","id":"toolu_01","name":"Read","input":{"file_path":"/repo/a.go"}}
	],"stop_reason":"end_turn"}`)
	trace, err := Build(Input{CatalogEndpointID: epAnthropic, Response: response, StatusCode: 200})
	if err != nil {
		t.Fatal(err)
	}
	mcp, _ := blockAt(t, trace.Response, "response.content[0]")
	if mcp.Type != BlockToolCall || mcp.ID != "mcptoolu_01" || mcp.Name != "create_issue" || mcp.Meta["partType"] != "mcp_tool_use" || mcp.Meta["serverName"] != "github" || gjson.GetBytes(mcp.Input, "title").String() != "Token is empty" {
		t.Fatalf("mcp_tool_use block = %+v", mcp)
	}
	mcpResult, _ := blockAt(t, trace.Response, "response.content[1]")
	if mcpResult.Type != BlockToolResult || mcpResult.Meta["partType"] != "mcp_tool_result" {
		t.Fatalf("mcp_tool_result block = %+v", mcpResult)
	}
	search, _ := blockAt(t, trace.Response, "response.content[2]")
	if search.Type != BlockWebSearchCall || search.Query != "go token default" || search.Meta["partType"] != "server_tool_use" {
		t.Fatalf("web search server_tool_use block = %+v", search)
	}
	code, _ := blockAt(t, trace.Response, "response.content[3]")
	if code.Type != BlockToolCall || code.Name != "code_execution" || code.Meta["partType"] != "server_tool_use" {
		t.Fatalf("server_tool_use block = %+v", code)
	}
	plain, _ := blockAt(t, trace.Response, "response.content[4]")
	if plain.Type != BlockToolCall || plain.Meta != nil {
		t.Fatalf("tool_use block = %+v", plain)
	}
}

func TestAnthropicRefusalUsesStopDetails(t *testing.T) {
	response := []byte(`{"id":"msg_refusal","type":"message","role":"assistant","content":[],"stop_reason":"refusal","stop_sequence":null,
		"stop_details":{"type":"refusal","category":"cyber","explanation":"The request asks for working malware."}}`)
	trace, err := Build(Input{CatalogEndpointID: epAnthropic, Response: response, StatusCode: 200})
	if err != nil {
		t.Fatal(err)
	}
	refusal, index := blockAt(t, trace.Response, "response.stop_reason")
	if refusal.Type != BlockRefusal || refusal.Role != "assistant" || refusal.Name != "cyber" || refusal.Text != "The request asks for working malware." {
		t.Fatalf("refusal block = %+v", refusal)
	}
	fields, fieldsIndex := blockAt(t, trace.Response, "response")
	if fieldsIndex > index || !sameJSON(t, metaJSON(t, fields, "stop_details"), []byte(`{"type":"refusal","category":"cyber","explanation":"The request asks for working malware."}`)) {
		t.Fatalf("response_fields = %+v at %d, refusal at %d", fields, fieldsIndex, index)
	}
}

func collectThinkingPayloads(v gjson.Result, out *[]string) {
	if v.IsObject() {
		switch v.Get("type").String() {
		case "thinking", "signature_delta":
			if s := v.Get("signature").String(); s != "" {
				*out = append(*out, s)
			}
		case "redacted_thinking":
			*out = append(*out, v.Get("data").String())
		}
	}
	if v.IsObject() || v.IsArray() {
		v.ForEach(func(_, item gjson.Result) bool {
			collectThinkingPayloads(item, out)
			return true
		})
	}
}

func TestAnthropicThinkingPayloadsStayOutOfTrace(t *testing.T) {
	for _, wire := range []string{wireClaudeCodeCreate, wireClaudeCodeStream} {
		trace, in := buildWire(t, wire)
		var secrets []string
		collectThinkingPayloads(gjson.ParseBytes(in.Request), &secrets)
		collectThinkingPayloads(gjson.ParseBytes(in.Response), &secrets)
		for _, frame := range parseSSE(in.Frames) {
			collectThinkingPayloads(gjson.Parse(frame.Data), &secrets)
		}
		if len(secrets) < 4 {
			t.Fatalf("%s: collected %d thinking payloads", wire, len(secrets))
		}
		encoded, err := json.Marshal(trace)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range secrets {
			if strings.Contains(string(encoded), secret) {
				t.Errorf("%s: trace contains thinking payload %q", wire, secret)
			}
		}
	}
	trace, in := buildWire(t, wireClaudeCodeStream)
	signed, _ := blockAt(t, trace.Request, "request.messages[1].content[0]")
	if signed.Type != BlockThinking || !signed.Encrypted || signed.Redacted {
		t.Fatalf("signed thinking = %+v", signed)
	}
	redacted, _ := blockAt(t, trace.Request, "request.messages[1].content[1]")
	data := gjson.GetBytes(in.Request, "messages.1.content.1.data").String()
	if redacted.Type != BlockThinking || !redacted.Redacted || !redacted.Encrypted || redacted.Meta["dataBytes"] != len(data) {
		t.Fatalf("redacted thinking = %+v, want dataBytes %d", redacted, len(data))
	}
	merged, _ := blockAt(t, trace.Response, "merged.content[0]")
	if merged.Type != BlockThinking || !merged.Encrypted {
		t.Fatalf("streamed signed thinking = %+v", merged)
	}
}

func TestParametersBlockRendersConfigObjects(t *testing.T) {
	long := strings.Repeat("x", 1100)
	request := []byte(`{"model":"claude-mock-1","messages":[{"role":"user","content":"hi"}],
		"output_config":{"format":{"type":"json_schema","schema":{"description":"` + long + `"}}},
		"thinking":{"type":"adaptive","note":"` + long + `"},
		"context_management":{"edits":[{"type":"clear_thinking_20251015","note":"` + long + `"}]},
		"safeguards":{"auto_mode":{"enabled":true,"note":"` + long + `"}},
		"metadata":{"note":"` + long + `"}}`)
	trace, err := Build(Input{CatalogEndpointID: epAnthropic, Request: request})
	if err != nil {
		t.Fatal(err)
	}
	params, _ := blockAt(t, trace.Request, "request")
	if params.Type != BlockParameters {
		t.Fatalf("first request block = %+v", params)
	}
	for _, key := range []string{"output_config", "thinking", "context_management", "safeguards"} {
		if !sameJSON(t, metaJSON(t, params, key), []byte(gjson.GetBytes(request, key).Raw)) {
			t.Errorf("parameters.%s = %s", key, metaJSON(t, params, key))
		}
	}
	if params.Meta["metadata"] != "(omitted)" {
		t.Fatalf("oversized metadata = %v", params.Meta["metadata"])
	}

	stream, in := buildWire(t, wireClaudeCodeStream)
	streamParams, _ := blockAt(t, stream.Request, "request")
	for _, key := range []string{"output_config", "thinking", "context_management", "safeguards"} {
		if !sameJSON(t, metaJSON(t, streamParams, key), []byte(gjson.GetBytes(in.Request, key).Raw)) {
			t.Errorf("claude code parameters.%s = %s", key, metaJSON(t, streamParams, key))
		}
	}
}
