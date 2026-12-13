// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func encodeStream(t *testing.T, codecID string, evs []*composite.StreamEvent) []structure.Frame {
	t.Helper()
	c, err := convert.NewDefault().Codec(codecID)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := c.NewStreamEncoder(structure.Call{Model: "test-model", Streaming: true, ClientCodec: codecID})
	if err != nil {
		t.Fatal(err)
	}
	var out []structure.Frame
	for _, ev := range evs {
		fs, err := enc.Encode(ev)
		if err != nil {
			t.Fatalf("encode %s: %v", ev.Type, err)
		}
		out = append(out, fs...)
	}
	tail, err := enc.Close()
	if err != nil {
		t.Fatal(err)
	}
	return append(out, tail...)
}

func framesOfType(fs []structure.Frame, typ string) []gjson.Result {
	var out []gjson.Result
	for _, f := range fs {
		if v := gjson.ParseBytes(f.Data); v.Get("type").String() == typ {
			out = append(out, v)
		}
	}
	return out
}

func assertNoFunctionCallFrames(t *testing.T, fs []structure.Frame) {
	t.Helper()
	for _, f := range fs {
		v := gjson.ParseBytes(f.Data)
		if strings.HasPrefix(v.Get("type").String(), "response.function_call_arguments.") || v.Get("item.type").String() == "function_call" {
			t.Fatalf("custom tool call written as a function call: %s", f.Data)
		}
	}
}

func assertRequired(t *testing.T, v gjson.Result, fields ...string) {
	t.Helper()
	for _, f := range fields {
		if !v.Get(f).Exists() {
			t.Fatalf("%s lacks required field %s: %s", v.Get("type").String(), f, v.Raw)
		}
	}
}

const customInput = "put Dune on the top shelf"

var customToolCallStream = []string{
	`{"type":"response.created","response":{"id":"resp_shelf","object":"response","status":"in_progress","model":"test-model","output":[]}}`,
	`{"type":"response.output_item.added","output_index":0,"item":{"id":"ctc_book1","type":"custom_tool_call","status":"in_progress","call_id":"call_shelf","name":"shelve_book","input":""}}`,
	`{"type":"response.custom_tool_call_input.delta","item_id":"ctc_book1","output_index":0,"delta":"put Dune "}`,
	`{"type":"response.custom_tool_call_input.delta","item_id":"ctc_book1","output_index":0,"delta":"on the top shelf"}`,
	`{"type":"response.custom_tool_call_input.done","item_id":"ctc_book1","output_index":0,"input":"put Dune on the top shelf"}`,
	`{"type":"response.output_item.done","output_index":0,"item":{"id":"ctc_book1","type":"custom_tool_call","status":"completed","call_id":"call_shelf","name":"shelve_book","input":"put Dune on the top shelf"}}`,
	`{"type":"response.completed","response":{"id":"resp_shelf","object":"response","status":"completed","model":"test-model","output":[{"id":"ctc_book1","type":"custom_tool_call","status":"completed","call_id":"call_shelf","name":"shelve_book","input":"put Dune on the top shelf"}],"usage":{"input_tokens":3,"output_tokens":4,"total_tokens":7}}}`,
}

func TestStreamEncodesCustomToolCall(t *testing.T) {
	fs := encodeStream(t, "openai_responses", decodeStream(t, "openai_responses", customToolCallStream...))
	assertNoFunctionCallFrames(t, fs)

	added := framesOfType(fs, "response.output_item.added")
	if len(added) != 1 {
		t.Fatalf("output_item.added frames = %d, want 1", len(added))
	}
	item := added[0].Get("item")
	if item.Get("type").String() != "custom_tool_call" || item.Get("id").String() != "ctc_book1" || item.Get("call_id").String() != "call_shelf" || item.Get("name").String() != "shelve_book" || item.Get("input").String() != "" {
		t.Fatalf("added item = %s", item.Raw)
	}
	assertRequired(t, item, "type", "call_id", "name", "input")

	var deltas []string
	for _, d := range framesOfType(fs, "response.custom_tool_call_input.delta") {
		assertRequired(t, d, "type", "output_index", "item_id", "delta", "sequence_number")
		if d.Get("item_id").String() != "ctc_book1" || d.Get("output_index").Int() != added[0].Get("output_index").Int() {
			t.Fatalf("input delta addresses another item: %s", d.Raw)
		}
		deltas = append(deltas, d.Get("delta").String())
	}
	if strings.Join(deltas, "|") != "put Dune |on the top shelf" {
		t.Fatalf("input deltas = %q", deltas)
	}

	done := framesOfType(fs, "response.custom_tool_call_input.done")
	if len(done) != 1 || done[0].Get("input").String() != customInput || done[0].Get("item_id").String() != "ctc_book1" {
		t.Fatalf("input done frames = %v", done)
	}
	assertRequired(t, done[0], "type", "output_index", "item_id", "input", "sequence_number")

	itemDone := framesOfType(fs, "response.output_item.done")
	if len(itemDone) != 1 {
		t.Fatalf("output_item.done frames = %d, want 1", len(itemDone))
	}
	item = itemDone[0].Get("item")
	if item.Get("type").String() != "custom_tool_call" || item.Get("id").String() != "ctc_book1" || item.Get("input").String() != customInput || item.Get("status").String() != "completed" {
		t.Fatalf("done item = %s", item.Raw)
	}

	final := framesOfType(fs, "response.completed")
	if len(final) != 1 {
		t.Fatalf("response.completed frames = %d, want 1", len(final))
	}
	out := final[0].Get("response.output")
	if out.Get("#").Int() != 1 || out.Get("0.type").String() != "custom_tool_call" || out.Get("0.input").String() != customInput || out.Get("0.call_id").String() != "call_shelf" {
		t.Fatalf("completed output = %s", out.Raw)
	}
}

func TestStreamEncodesCustomToolCallFromMetadata(t *testing.T) {
	for codecID, namespace := range map[string]string{"openai_responses": "openai", "xai_responses": "xai"} {
		t.Run(codecID, func(t *testing.T) {
			md := map[string]json.RawMessage{namespace: json.RawMessage(`{"custom":true}`)}
			call := &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr("call_fern"), ToolName: structure.Ptr("water_plant"), Input: structure.Ptr(`"water the fern"`), ProviderMetadata: md}}
			finish := &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedToolCalls}}}
			fs := encodeStream(t, codecID, []*composite.StreamEvent{call, finish})
			assertNoFunctionCallFrames(t, fs)

			added := framesOfType(fs, "response.output_item.added")
			if len(added) != 1 || added[0].Get("item.type").String() != "custom_tool_call" {
				t.Fatalf("output_item.added = %v", added)
			}
			id := added[0].Get("item.id").String()
			if !strings.HasPrefix(id, "ctc_") || len(id) == len("ctc_") {
				t.Fatalf("custom tool call item id = %q, want the ctc_ prefix", id)
			}
			deltas := framesOfType(fs, "response.custom_tool_call_input.delta")
			if len(deltas) != 1 || deltas[0].Get("delta").String() != "water the fern" || deltas[0].Get("item_id").String() != id {
				t.Fatalf("input deltas = %v", deltas)
			}
			done := framesOfType(fs, "response.custom_tool_call_input.done")
			if len(done) != 1 || done[0].Get("input").String() != "water the fern" || done[0].Get("item_id").String() != id {
				t.Fatalf("input done = %v", done)
			}
			itemDone := framesOfType(fs, "response.output_item.done")
			if len(itemDone) != 1 || itemDone[0].Get("item.input").String() != "water the fern" || itemDone[0].Get("item.call_id").String() != "call_fern" || itemDone[0].Get("item.name").String() != "water_plant" {
				t.Fatalf("output_item.done = %v", itemDone)
			}
		})
	}
}

func TestStreamKeepsFunctionCallEvents(t *testing.T) {
	in := frames(streamedFunctionCall("0", "fc_a", "call_shelf", "count_books", `{"shelf":"top"}`),
		[]string{completed(functionCallItem("fc_a", "call_shelf", "count_books", `{"shelf":"top"}`))})
	fs := encodeStream(t, "openai_responses", decodeStream(t, "openai_responses", in...))
	if n := len(framesOfType(fs, "response.custom_tool_call_input.delta")) + len(framesOfType(fs, "response.custom_tool_call_input.done")); n != 0 {
		t.Fatalf("function call produced %d custom tool call events", n)
	}
	done := framesOfType(fs, "response.function_call_arguments.done")
	if len(done) != 1 || done[0].Get("arguments").String() != `{"shelf":"top"}` {
		t.Fatalf("function_call_arguments.done = %v", done)
	}
	if item := framesOfType(fs, "response.output_item.done")[0].Get("item"); item.Get("type").String() != "function_call" || !strings.HasPrefix(item.Get("id").String(), "fc_") {
		t.Fatalf("done item = %s", item.Raw)
	}
}

func TestEncodeResponseCustomToolCallItem(t *testing.T) {
	body := `{"id":"resp_shelf","object":"response","status":"completed","model":"test-model","output":[` +
		`{"type":"custom_tool_call","status":"completed","call_id":"call_shelf","name":"shelve_book","input":"put Dune on the top shelf"}],` +
		`"usage":{"input_tokens":3,"output_tokens":4,"total_tokens":7}}`
	call := structure.Call{Model: "test-model", ClientCodec: "openai_responses"}
	resp, _, err := codec(t).DecodeResponse(call, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := codec(t).EncodeResponse(call, resp)
	if err != nil {
		t.Fatal(err)
	}
	item := gjson.GetBytes(w.Body, "output.0")
	if item.Get("type").String() != "custom_tool_call" || item.Get("input").String() != customInput || item.Get("call_id").String() != "call_shelf" || item.Get("name").String() != "shelve_book" {
		t.Fatalf("output item = %s", item.Raw)
	}
	assertRequired(t, item, "type", "call_id", "name", "input")
	if id := item.Get("id").String(); !strings.HasPrefix(id, "ctc_") || len(id) == len("ctc_") {
		t.Fatalf("custom tool call item id = %q, want the ctc_ prefix", id)
	}
	if gjson.GetBytes(w.Body, "output.#").Int() != 1 {
		t.Fatalf("output = %s", gjson.GetBytes(w.Body, "output").Raw)
	}
}

func TestCustomToolCallAndToolChoicePreserveNamespace(t *testing.T) {
	c := codec(t)
	call := structure.Call{Model: "test-model", ClientCodec: "openai_responses"}

	// 1. Request roundtrip: custom_tool_call input item + tool_choice with namespace.
	reqBody := `{"model":"test-model","tools":[` +
		`{"type":"namespace","name":"artifact_session","description":"Artifact","tools":[{"type":"custom","name":"exec","description":"JS"}]},` +
		`{"type":"namespace","name":"cua_repl","description":"CUA","tools":[{"type":"function","name":"exec","description":"CUA JS","parameters":{"type":"object","properties":{}}}]}],` +
		`"tool_choice":{"type":"custom","name":"exec","namespace":"artifact_session"},` +
		`"input":[` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"run"}]},` +
		`{"type":"custom_tool_call","id":"ctc_ns1","call_id":"call_ns1","name":"exec","namespace":"artifact_session","input":"1+1"},` +
		`{"type":"custom_tool_call_output","call_id":"call_ns1","output":"2"}]}`
	canonReq, _, err := c.DecodeRequest(call, &structure.Wire{Body: []byte(reqBody)})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	wireReq, _, err := c.EncodeRequest(call, canonReq)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	if got := gjson.GetBytes(wireReq.Body, `input.#(type=="custom_tool_call").namespace`).String(); got != "artifact_session" {
		t.Fatalf("encoded custom_tool_call namespace = %q, want artifact_session\nbody=%s", got, wireReq.Body)
	}
	if gotType, gotNS := gjson.GetBytes(wireReq.Body, "tool_choice.type").String(), gjson.GetBytes(wireReq.Body, "tool_choice.namespace").String(); gotType != "custom" || gotNS != "artifact_session" {
		t.Fatalf("encoded tool_choice = %s, want {type:custom, name:exec, namespace:artifact_session}", gjson.GetBytes(wireReq.Body, "tool_choice").Raw)
	}

	// 2. Non-stream response roundtrip: custom_tool_call output preserves namespace.
	respBody := `{"id":"resp_ns","object":"response","status":"completed","model":"test-model","output":[` +
		`{"id":"ctc_ns2","type":"custom_tool_call","status":"completed","call_id":"call_ns2","name":"exec","namespace":"artifact_session","input":"2+2"}],` +
		`"usage":{"input_tokens":3,"output_tokens":4,"total_tokens":7}}`
	canonResp, _, err := c.DecodeResponse(call, &structure.Wire{Body: []byte(respBody)})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	wireResp, _, err := c.EncodeResponse(call, canonResp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	if got := gjson.GetBytes(wireResp.Body, "output.0.namespace").String(); got != "artifact_session" {
		t.Fatalf("encoded response custom_tool_call namespace = %q, want artifact_session\nbody=%s", got, wireResp.Body)
	}

	// 3. Stream roundtrip: custom_tool_call added + done + completed preserve namespace.
	streamFrames := []string{
		`{"type":"response.created","response":{"id":"resp_ns_s","object":"response","status":"in_progress","model":"test-model","output":[]}}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"id":"ctc_ns3","type":"custom_tool_call","status":"in_progress","call_id":"call_ns3","name":"exec","namespace":"artifact_session","input":""}}`,
		`{"type":"response.custom_tool_call_input.delta","item_id":"ctc_ns3","output_index":0,"delta":"3+3"}`,
		`{"type":"response.custom_tool_call_input.done","item_id":"ctc_ns3","output_index":0,"input":"3+3"}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"id":"ctc_ns3","type":"custom_tool_call","status":"completed","call_id":"call_ns3","name":"exec","namespace":"artifact_session","input":"3+3"}}`,
		`{"type":"response.completed","response":{"id":"resp_ns_s","object":"response","status":"completed","model":"test-model","output":[{"id":"ctc_ns3","type":"custom_tool_call","status":"completed","call_id":"call_ns3","name":"exec","namespace":"artifact_session","input":"3+3"}],"usage":{"input_tokens":3,"output_tokens":4,"total_tokens":7}}}`,
	}
	fs := encodeStream(t, "openai_responses", decodeStream(t, "openai_responses", streamFrames...))
	if got := framesOfType(fs, "response.output_item.added")[0].Get("item.namespace").String(); got != "artifact_session" {
		t.Fatalf("stream added namespace = %q, want artifact_session", got)
	}
	if got := framesOfType(fs, "response.output_item.done")[0].Get("item.namespace").String(); got != "artifact_session" {
		t.Fatalf("stream done namespace = %q, want artifact_session", got)
	}
	if got := framesOfType(fs, "response.completed")[0].Get("response.output.0.namespace").String(); got != "artifact_session" {
		t.Fatalf("stream completed namespace = %q, want artifact_session", got)
	}
}
