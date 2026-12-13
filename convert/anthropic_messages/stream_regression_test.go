// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// TestStreamEncoderToolInputStartAccumulatesDeltasAndStreamsGatewayCalls locks BE-038 / CV-005:
//  1. ToolInputStart -> ToolInputDelta -> ToolCall (with empty ToolCall.Input) must emit accumulated
//     JSON deltas on content_block_delta instead of dropping all deltas into "{}" because ToolInputStart
//     was merged into ReasoningEnd.
//  2. Hosted gateway server tools (StreamGatewayCall) must emit server_tool_use live on ToolInputStart
//     and stream gatewayInput on ToolInputDelta before ToolInputEnd.
//  3. Empty/unsigned ReasoningEnd must not insert bogus entries into e.tools.
func TestStreamEncoderToolInputStartAccumulatesDeltasAndStreamsGatewayCalls(t *testing.T) {
	enc, err := codec(t).NewStreamEncoder(structure.Call{Model: "claude-sonnet-4-6", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Empty ReasoningStart + ReasoningEnd (no signature, so e.open != "thinking") must emit no frames
	//    and must not pollute tool state.
	for _, ev := range []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningStart, ID: structure.Ptr("r_0")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningEnd, ID: structure.Ptr("r_0")}},
	} {
		if fs, err := enc.Encode(ev); err != nil {
			t.Fatalf("encode %s: %v", ev.Type, err)
		} else if len(fs) != 0 {
			t.Fatalf("expected 0 frames for empty reasoning, got %d", len(fs))
		}
	}

	// 2. Hosted gateway tool call MUST open server_tool_use immediately on ToolInputStart (before ToolInputEnd/ToolCall).
	gwCall := &ext.ServerToolCall{
		ID:         "srvtoolu_gw_1",
		Kind:       ext.ServerToolCallKindWebSearch,
		ExecutedBy: ext.ServerToolCallExecutedByGateway,
	}
	gwStartFrames, err := enc.Encode(&composite.StreamEvent{
		LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:             v4.LanguageModelStreamPartTypeToolInputStart,
			ID:               structure.Ptr("srvtoolu_gw_1"),
			ToolName:         structure.Ptr("web_search"),
			ProviderExecuted: structure.Ptr(true),
		},
		Ext: &composite.StreamExt{ServerToolCall: gwCall},
	})
	if err != nil {
		t.Fatalf("encode gateway ToolInputStart: %v", err)
	}
	var sawServerToolStart bool
	for _, f := range gwStartFrames {
		if f.Event == "content_block_start" && gjson.GetBytes(f.Data, "content_block.type").String() == "server_tool_use" &&
			gjson.GetBytes(f.Data, "content_block.id").String() == "srvtoolu_gw_1" {
			sawServerToolStart = true
		}
	}
	if !sawServerToolStart {
		t.Fatalf("expected server_tool_use content_block_start on ToolInputStart, got frames=%+v", gwStartFrames)
	}

	gwDeltaFrames, err := enc.Encode(&composite.StreamEvent{
		LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:  v4.LanguageModelStreamPartTypeToolInputDelta,
			ID:    structure.Ptr("srvtoolu_gw_1"),
			Delta: structure.Ptr(`{"query":"golang"}`),
		},
	})
	if err != nil {
		t.Fatalf("encode gateway ToolInputDelta: %v", err)
	}
	if len(gwDeltaFrames) != 1 || gjson.GetBytes(gwDeltaFrames[0].Data, "delta.partial_json").String() != `{"query":"golang"}` {
		t.Fatalf("expected live server_tool_use input_json_delta, got %+v", gwDeltaFrames)
	}
	if _, err := enc.Encode(&composite.StreamEvent{
		LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputEnd,
			ID:   structure.Ptr("srvtoolu_gw_1"),
		},
	}); err != nil {
		t.Fatalf("encode gateway ToolInputEnd: %v", err)
	}

	// 3. Regular client tool call whose arguments arrive via ToolInputDelta with empty ToolCall.Input:
	for _, ev := range []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:     v4.LanguageModelStreamPartTypeToolInputStart,
			ID:       structure.Ptr("toolu_client_1"),
			ToolName: structure.Ptr("get_weather"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:  v4.LanguageModelStreamPartTypeToolInputDelta,
			ID:    structure.Ptr("toolu_client_1"),
			Delta: structure.Ptr(`{"city":`),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:  v4.LanguageModelStreamPartTypeToolInputDelta,
			ID:    structure.Ptr("toolu_client_1"),
			Delta: structure.Ptr(`"Tokyo"}`),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputEnd,
			ID:   structure.Ptr("toolu_client_1"),
		}},
	} {
		if _, err := enc.Encode(ev); err != nil {
			t.Fatalf("encode %s: %v", ev.Type, err)
		}
	}
	tcFrames, err := enc.Encode(&composite.StreamEvent{
		LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:       v4.LanguageModelStreamPartTypeToolCall,
			ToolCallID: structure.Ptr("toolu_client_1"),
			ToolName:   structure.Ptr("get_weather"),
			Input:      structure.Ptr(""),
		},
	})
	if err != nil {
		t.Fatalf("encode ToolCall: %v", err)
	}
	var gotPartial string
	for _, f := range tcFrames {
		if f.Event == "content_block_delta" {
			gotPartial += gjson.GetBytes(f.Data, "delta.partial_json").String()
		}
	}
	if gotPartial != `{"city":"Tokyo"}` {
		t.Fatalf("tool_use partial_json = %q, want %q", gotPartial, `{"city":"Tokyo"}`)
	}
}

// TestStreamDecoderContainerSignatureServerToolJSONAndMultiMessageReset locks BE-039 / CV-006:
// 1. message_start container metadata is preserved when message_delta omits container (or sets null).
// 2. Interleaved blocks do not clobber thinking signature_delta on index 0.
// 3. server_tool_use input_json_delta handles "{}", split "{" + "}", and leading whitespace without trailing commas.
// 4. Multi-message streams reset container, stopSequence, iterations, and contextManagement between messages.
func TestStreamDecoderContainerSignatureServerToolJSONAndMultiMessageReset(t *testing.T) {
	evs := decodeAnthropicStream(t,
		// Message 1: has container in message_start, interleaved thinking(0) + text(1), and 3 server_tool_use shapes
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-6","container":{"id":"cntr_abc","expires_at":"2026-12-01T00:00:00Z"},"content":[],"stop_reason":null,"usage":{"input_tokens":10,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"step 1"}}`,
		// Interleaved text block on index 1 starts & stops BEFORE index 0 receives signature_delta:
		`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"hi"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_preserved_0"}}`,
		`{"type":"content_block_stop","index":0}`,
		// server_tool_use A: single "{}" chunk
		`{"type":"content_block_start","index":2,"content_block":{"type":"server_tool_use","id":"srv_empty","name":"bash_code_execution","input":{}}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{}"}}`,
		`{"type":"content_block_stop","index":2}`,
		// server_tool_use B: split "{" + "}" chunks
		`{"type":"content_block_start","index":3,"content_block":{"type":"server_tool_use","id":"srv_split","name":"text_editor_code_execution","input":{}}}`,
		`{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"{"}}`,
		`{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"}"}}`,
		`{"type":"content_block_stop","index":3}`,
		// server_tool_use C: leading whitespace before '{"command":"ls"}'
		`{"type":"content_block_start","index":4,"content_block":{"type":"server_tool_use","id":"srv_ws","name":"bash_code_execution","input":{}}}`,
		`{"type":"content_block_delta","index":4,"delta":{"type":"input_json_delta","partial_json":" {\"command\":\"ls\"}"}}`,
		`{"type":"content_block_stop","index":4}`,
		// message_delta omits container (and sets stop_sequence): must NOT wipe msg_1's container!
		`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":"STOP1"},"usage":{"output_tokens":20,"iterations":[{"type":"message","input_tokens":10,"output_tokens":20}]}}`,
		`{"type":"message_stop"}`,
		// Message 2 in same stream: no container, no stop_sequence, no iterations — must NOT inherit Message 1's state!
		`{"type":"message_start","message":{"id":"msg_2","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[],"stop_reason":null,"usage":{"input_tokens":5,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"second"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}`,
		`{"type":"message_stop"}`,
	)

	var sig string
	calls, streamed := toolCallInputs(evs)
	var finishes []*composite.StreamEvent
	for _, ev := range evs {
		if ev.Type == v4.LanguageModelStreamPartTypeReasoningDelta {
			if s := gjson.ParseBytes(ev.ProviderMetadata["anthropic"]).Get("signature").String(); s != "" {
				sig = s
			}
		}
		if ev.Type == v4.LanguageModelStreamPartTypeFinish {
			finishes = append(finishes, ev)
		}
	}
	if sig != "sig_preserved_0" {
		t.Fatalf("thinking signature = %q, want %q", sig, "sig_preserved_0")
	}

	for id, wantType := range map[string]string{
		"srv_empty": "bash_code_execution",
		"srv_split": "text_editor_code_execution",
		"srv_ws":    "bash_code_execution",
	} {
		for label, got := range map[string]string{"call": calls[id], "streamed": streamed[id]} {
			if !gjson.Valid(got) {
				t.Fatalf("%s[%s] produced invalid JSON: %q", label, id, got)
			}
			if gotType := gjson.Get(got, "type").String(); gotType != wantType {
				t.Fatalf("%s[%s] type = %q, want %q (json=%s)", label, id, gotType, wantType, got)
			}
		}
	}
	if gotCmd := gjson.Get(calls["srv_ws"], "command").String(); gotCmd != "ls" {
		t.Fatalf("srv_ws command = %q, want %q", gotCmd, "ls")
	}

	if len(finishes) != 2 {
		t.Fatalf("len(finishes) = %d, want 2", len(finishes))
	}
	meta1 := gjson.ParseBytes(finishes[0].ProviderMetadata["anthropic"])
	if meta1.Get("container.id").String() != "cntr_abc" {
		t.Fatalf("finish[0] container = %s, want id=cntr_abc", meta1.Get("container").Raw)
	}
	if meta1.Get("stopSequence").String() != "STOP1" {
		t.Fatalf("finish[0] stopSequence = %s, want STOP1", meta1.Get("stopSequence").Raw)
	}

	meta2 := gjson.ParseBytes(finishes[1].ProviderMetadata["anthropic"])
	if meta2.Get("container").Type != gjson.Null {
		t.Fatalf("finish[1] leaked container from message 1: %s", meta2.Get("container").Raw)
	}
	if meta2.Get("stopSequence").Type != gjson.Null {
		t.Fatalf("finish[1] leaked stopSequence from message 1: %s", meta2.Get("stopSequence").Raw)
	}
	if meta2.Get("iterations").Type != gjson.Null {
		t.Fatalf("finish[1] leaked iterations from message 1: %s", meta2.Get("iterations").Raw)
	}
}

// TestDecodeResponseMCPToolResultWithoutMatchingMCPToolUseSucceeds locks CV-007:
// when mcp_tool_result appears without a matching mcp_tool_use in the same response,
// DecodeResponse must initialize non-nil ToolName ("") matching stream_decode.go instead of failing validation.
func TestDecodeResponseMCPToolResultWithoutMatchingMCPToolUseSucceeds(t *testing.T) {
	body := []byte(`{
		"id": "msg_mcp_orphan",
		"type": "message",
		"role": "assistant",
		"model": "claude-sonnet-4-6",
		"content": [
			{
				"type": "mcp_tool_result",
				"tool_use_id": "mcptoolu_prior_turn",
				"is_error": false,
				"content": [{"type": "text", "text": "ok"}]
			}
		],
		"stop_reason": "end_turn",
		"usage": {"input_tokens": 8, "output_tokens": 4}
	}`)
	resp, _, err := codec(t).DecodeResponse(
		structure.Call{Model: "claude-sonnet-4-6"},
		&structure.Wire{Header: http.Header{"Content-Type": {"application/json"}}, Body: json.RawMessage(body)},
	)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if resp == nil || resp.Language == nil || len(resp.Language.Content) != 1 {
		t.Fatalf("unexpected decoded response: %+v", resp)
	}
	if structure.Deref(resp.Language.Content[0].ToolCallID) != "mcptoolu_prior_turn" {
		t.Fatalf("ToolCallID = %q, want mcptoolu_prior_turn", structure.Deref(resp.Language.Content[0].ToolCallID))
	}
}

// Regression: deferred server tool results (tool_search_tool_bm25, mcp_tool_result) arriving in a subsequent
// message_start of the same stream must retain tool_use_id correlation across message_stop boundaries.
func TestStreamDecoderPreservesServerAndMCPToolLookupAcrossMessageStop(t *testing.T) {
	evs := decodeAnthropicStream(t,
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"stop_reason":null,"usage":{"input_tokens":10,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"srvtoolu_bm25_1","name":"tool_search_tool_bm25","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\"editor\"}"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"mcp_tool_use","id":"mcptoolu_1","name":"list_docs","server_name":"docs","input":{"limit":5}}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":12}}`,
		`{"type":"message_stop"}`,
		`{"type":"message_start","message":{"id":"msg_2","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"stop_reason":null,"usage":{"input_tokens":20,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_search_tool_result","tool_use_id":"srvtoolu_bm25_1","content":{"type":"tool_search_tool_search_result","tool_references":[{"type":"tool_reference","tool_name":"executeEditorOperation"}]}}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"mcp_tool_result","tool_use_id":"mcptoolu_1","is_error":false,"content":[{"type":"text","text":"ok"}]}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":8}}`,
		`{"type":"message_stop"}`,
	)

	results := map[string]*composite.StreamEvent{}
	for _, ev := range evs {
		if ev.Type == v4.LanguageModelStreamPartTypeToolResult {
			results[structure.Deref(ev.ToolCallID)] = ev
		}
	}
	if got := structure.Deref(results["srvtoolu_bm25_1"].ToolName); got != "tool_search_tool_bm25" {
		t.Fatalf("tool_search_tool_result ToolName = %q, want tool_search_tool_bm25", got)
	}
	if got := structure.Deref(results["mcptoolu_1"].ToolName); got != "list_docs" {
		t.Fatalf("mcp_tool_result ToolName = %q, want list_docs", got)
	}
	if got := gjson.GetBytes(results["mcptoolu_1"].ProviderMetadata["anthropic"], "serverName").String(); got != "docs" {
		t.Fatalf("mcp_tool_result serverName = %q, want docs", got)
	}
}

func TestStreamUsageCarriesOutputAcrossProgrammaticToolMessages(t *testing.T) {
	events := decodeAnthropicStream(t,
		`{"type":"message_start","message":{"id":"msg_code","usage":{"input_tokens":3369,"output_tokens":5}}}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":725}}`,
		`{"type":"message_stop"}`,
		`{"type":"message_start","message":{"id":"msg_tool","content":[{"type":"tool_use","id":"toolu_roll","name":"rollDie","input":{},"caller":{"type":"code_execution_20250825","tool_id":"toolu_exec"}}],"usage":{"input_tokens":0,"output_tokens":0}}}`,
		`{"type":"message_stop"}`,
	)
	var finishes []*composite.StreamEvent
	for _, event := range events {
		if event.Type == v4.LanguageModelStreamPartTypeFinish {
			finishes = append(finishes, event)
		}
	}
	if len(finishes) != 2 {
		t.Fatalf("finish events = %d, want 2", len(finishes))
	}
	usage, ok := finishes[1].Usage()
	if !ok {
		t.Fatal("programmatic tool message omitted its usage")
	}
	if got := structure.Deref(usage.Tokens.OutputTokens.Total); got != 0 {
		t.Fatalf("programmatic tool message output tokens = %d, want its reported usage 0", got)
	}
	if got := gjson.GetBytes(finishes[1].ProviderMetadata["anthropic"], "usage.output_tokens").Int(); got != 0 {
		t.Fatalf("programmatic tool message raw output tokens = %d, want upstream value 0", got)
	}
}

// Regression: duplicate late message_stop without an intervening message_start must retain the message's
// usage metadata (instead of emitting usage: null), while a subsequent message_start still resets per-message state.
func TestStreamDecoderDuplicateLateMessageStopPreservesUsage(t *testing.T) {
	evs := decodeAnthropicStream(t,
		`{"type":"message_start","message":{"id":"msg_late","type":"message","role":"assistant","model":"claude-mock-1","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":30,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Complete answer."}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":5}}`,
		`{"type":"message_stop"}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Late frame after the terminal event."}}`,
		`{"type":"message_stop"}`,
	)

	var finishes []*composite.StreamEvent
	for _, ev := range evs {
		if ev.Type == v4.LanguageModelStreamPartTypeFinish {
			finishes = append(finishes, ev)
		}
	}
	if len(finishes) != 2 {
		t.Fatalf("len(finishes) = %d, want 2", len(finishes))
	}
	for i, fin := range finishes {
		u := gjson.ParseBytes(fin.ProviderMetadata["anthropic"]).Get("usage")
		if u.Type == gjson.Null || u.Get("input_tokens").Int() != 30 || u.Get("output_tokens").Int() != 5 {
			t.Fatalf("finish[%d] usage = %s, want {input_tokens:30, output_tokens:5}", i, u.Raw)
		}
	}
}

func TestTruncatedAnthropicStreamKeepsUsageWithoutCompletingTool(t *testing.T) {
	decoder, err := codec(t).NewStreamDecoder(structure.Call{Model: "claude-sonnet-4-6", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, frame := range []string{
		`{"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":5}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":"lookup","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{"}}`,
	} {
		if _, err := decoder.Decode(structure.Frame{Data: []byte(frame)}); err != nil {
			t.Fatal(err)
		}
	}
	ended, err := decoder.Close()
	if err != nil || len(ended) != 1 || ended[0].Type != v4.LanguageModelStreamPartTypeError {
		t.Fatalf("EOF returned events=%+v, err=%v, want an incomplete-stream error", ended, err)
	}
	finish, _, err := decoder.FinishSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	usage, ok := finish.Usage()
	if !ok || structure.Deref(usage.Tokens.InputTokens.Total) != 5 {
		t.Fatalf("EOF discarded input usage: %+v", usage)
	}
}

func TestAnthropicTerminalUpstreamErrorThenEOF(t *testing.T) {
	decoder, err := codec(t).NewStreamDecoder(structure.Call{Model: "claude-sonnet-4-6", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, frame := range []string{
		`{"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":5}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"partial"}}`,
		`{"type":"message_delta","delta":{},"usage":{"output_tokens":2}}`,
	} {
		if _, err := decoder.Decode(structure.Frame{Data: []byte(frame)}); err != nil {
			t.Fatal(err)
		}
	}
	const upstream = `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`
	terminal, err := decoder.Decode(structure.Frame{Data: []byte(upstream)})
	if err != nil || len(terminal) != 1 || terminal[0].Type != v4.LanguageModelStreamPartTypeError ||
		string(terminal[0].Error) != `{"type":"overloaded_error","message":"busy"}` || string(terminal[0].RawData) != upstream {
		t.Fatalf("upstream terminal = %+v, %v", terminal, err)
	}
	for _, frame := range []string{upstream, `{"type":"message_stop"}`} {
		if events, err := decoder.Decode(structure.Frame{Data: []byte(frame)}); err != nil || len(events) != 0 {
			t.Fatalf("after upstream terminal = %+v, %v", events, err)
		}
	}
	if ended, err := decoder.Close(); err != nil || len(ended) != 0 {
		t.Fatalf("EOF after terminal = %+v, %v", ended, err)
	}
	finish, _, err := decoder.FinishSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	usage, ok := finish.Usage()
	if !ok || structure.Deref(usage.Tokens.InputTokens.Total) != 5 || structure.Deref(usage.Tokens.OutputTokens.Total) != 2 {
		t.Fatalf("terminal error discarded usage: %+v", usage)
	}
}

func TestAnthropicMessageDeltaZeroInputDoesNotDiscardStartingUsage(t *testing.T) {
	decoder, err := codec(t).NewStreamDecoder(structure.Call{Model: "claude-sonnet-4-6", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, frame := range []string{
		`{"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":10,"cache_read_input_tokens":5,"cache_creation_input_tokens":3}}}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":42}}`,
		`{"type":"message_stop"}`,
	} {
		if _, err := decoder.Decode(structure.Frame{Data: []byte(frame)}); err != nil {
			t.Fatal(err)
		}
	}
	final, _, err := decoder.FinishSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	usage, ok := final.Usage()
	if !ok || structure.Deref(usage.Tokens.InputTokens.Total) != 18 ||
		structure.Deref(usage.Tokens.InputTokens.CacheRead) != 5 || structure.Deref(usage.Tokens.InputTokens.CacheWrite) != 3 ||
		structure.Deref(usage.Tokens.OutputTokens.Total) != 42 {
		t.Fatalf("wrong terminal usage: %+v", usage)
	}
}
