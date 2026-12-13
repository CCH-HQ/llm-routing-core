// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestDecodeResponseReasoningTextContent(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{"id":"resp_1","object":"response","model":"o3","status":"completed",
		"output":[
			{"id":"rs_1","type":"reasoning",
			 "summary":[{"type":"summary_text","text":"s1"},{"type":"summary_text","text":""}],
			 "content":[{"type":"reasoning_text","text":"raw thought "},{"type":"reasoning_text","text":"part2"}],
			 "encrypted_content":"BLOB"}],
		"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`)
	resp, err := a.DecodeResponse(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if len(resp.Choices) != 1 || len(resp.Choices[0].Message.Content) != 1 {
		t.Fatalf("choices = %+v, want one reasoning block", resp.Choices)
	}
	block := resp.Choices[0].Message.Content[0]
	if block.Type != canonical.ContentTypeReasoning || block.Reasoning == nil {
		t.Fatalf("block = %+v, want reasoning", block)
	}
	if block.ItemID != "rs_1" {
		t.Fatalf("ItemID = %q, want rs_1", block.ItemID)
	}
	if block.Reasoning.Text != "raw thought part2" {
		t.Fatalf("Reasoning.Text = %q, want joined reasoning_text parts", block.Reasoning.Text)
	}

	if len(block.Reasoning.Summary) != 2 || block.Reasoning.Summary[0] != "s1" || block.Reasoning.Summary[1] != "" {
		t.Fatalf("Summary = %+v, want [s1, \"\"] with part boundary", block.Reasoning.Summary)
	}
	if block.Reasoning.EncryptedContent != "BLOB" {
		t.Fatalf("EncryptedContent = %q", block.Reasoning.EncryptedContent)
	}

	if block.Text != "raw thought part2" {
		t.Fatalf("block.Text = %q, want reasoning_text mirror", block.Text)
	}
}

func TestDecodeResponseEmptyReasoningItemSkipped(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{"id":"resp_1","object":"response","model":"o3","status":"completed",
		"output":[
			{"id":"rs_1","type":"reasoning","summary":[]},
			{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}],
		"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`)
	resp, err := a.DecodeResponse(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	blocks := resp.Choices[0].Message.Content
	if len(blocks) != 1 || blocks[0].Type != canonical.ContentTypeText {
		t.Fatalf("blocks = %+v, want only text block", blocks)
	}
}

func TestEncodeResponsePreservesItemOrderAndIDs(t *testing.T) {
	a := NewAdapter()
	wire := []byte(`{"id":"resp_up","object":"response","model":"o3","status":"completed",
		"output":[
			{"id":"rs_1","type":"reasoning","summary":[{"type":"summary_text","text":"think"}],"encrypted_content":"E1"},
			{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"answer"}]},
			{"id":"fc_1","type":"function_call","call_id":"call_1","name":"f","arguments":"{}"}],
		"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`)
	resp, err := a.DecodeResponse(wire, http.Header{})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	encoded, err := a.EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	types := []string{}
	ids := []string{}
	for _, item := range gjson.GetBytes(encoded, "output").Array() {
		types = append(types, item.Get("type").String())
		ids = append(ids, item.Get("id").String())
	}
	wantTypes := []string{"reasoning", "message", "function_call"}
	wantIDs := []string{"rs_1", "msg_1", "fc_1"}
	for i := range wantTypes {
		if i >= len(types) || types[i] != wantTypes[i] || ids[i] != wantIDs[i] {
			t.Fatalf("output items = %v / %v, want %v / %v", types, ids, wantTypes, wantIDs)
		}
	}
	if got := gjson.GetBytes(encoded, "output.2.call_id").String(); got != "call_1" {
		t.Fatalf("call_id = %q, want call_1", got)
	}
	if got := gjson.GetBytes(encoded, "output.0.encrypted_content").String(); got != "E1" {
		t.Fatalf("encrypted_content = %q, want E1", got)
	}
}

func TestEncodeResponseDeterministicDerivedIDs(t *testing.T) {
	a := NewAdapter()
	build := func() *canonical.Response {
		return &canonical.Response{
			ID: "resp_cchp_abc", Model: "gpt-4o",
			Choices: []canonical.Choice{{Message: canonical.Message{
				Role: canonical.RoleAssistant,
				Content: []canonical.ContentBlock{
					{Type: canonical.ContentTypeReasoning, Text: "cot", Reasoning: &canonical.ReasoningContent{Text: "cot", Summary: []string{"cot"}}},
					{Type: canonical.ContentTypeText, Text: "hello"},
					{Type: canonical.ContentTypeToolCall, ToolCall: &canonical.ToolCall{ID: "call_1", Name: "f", Arguments: "{}"}},
				},
			}}},
		}
	}
	first, err := a.EncodeResponse(build())
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	second, err := a.EncodeResponse(build())
	if err != nil {
		t.Fatalf("EncodeResponse(second): %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("EncodeResponse 必须确定性:\n%s\nvs\n%s", first, second)
	}

	stamped := build()
	StampCanonicalOutputItemIDs(stamped, "resp_cchp_abc")
	stampedIDs := []string{}
	for _, block := range stamped.Choices[0].Message.Content {
		stampedIDs = append(stampedIDs, block.ItemID)
	}
	items := gjson.GetBytes(first, "output").Array()
	if len(items) != 3 {
		t.Fatalf("output = %d items, want 3", len(items))
	}
	for i, item := range items {
		if got := item.Get("id").String(); got == "" || got != stampedIDs[i] {
			t.Fatalf("item[%d].id = %q, stamp = %q — persist 与编码必须同 id", i, got, stampedIDs[i])
		}
	}
	prefixes := []string{"rs_", "msg_", "fc_"}
	for i, item := range items {
		id := item.Get("id").String()
		if len(id) < len(prefixes[i]) || id[:len(prefixes[i])] != prefixes[i] {
			t.Fatalf("item[%d].id = %q, want prefix %q", i, id, prefixes[i])
		}
	}
}

func TestEncodeResponseSplitsMessageItemsByItemID(t *testing.T) {
	a := NewAdapter()
	resp := &canonical.Response{
		ID: "resp_1", Model: "gpt-4o",
		Choices: []canonical.Choice{{Message: canonical.Message{
			Role: canonical.RoleAssistant,
			Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, ItemID: "msg_a", Text: "one"},
				{Type: canonical.ContentTypeText, ItemID: "msg_a", Text: "two"},
				{Type: canonical.ContentTypeText, ItemID: "msg_b", Text: "three"},
			},
		}}},
	}
	encoded, err := a.EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	items := gjson.GetBytes(encoded, "output").Array()
	if len(items) != 2 {
		t.Fatalf("output = %s, want two message items", encoded)
	}
	if items[0].Get("id").String() != "msg_a" || items[1].Get("id").String() != "msg_b" {
		t.Fatalf("ids = %s/%s, want msg_a/msg_b", items[0].Get("id"), items[1].Get("id"))
	}
	if n := len(items[0].Get("content").Array()); n != 2 {
		t.Fatalf("msg_a content parts = %d, want 2", n)
	}
}

func TestEncodeRequestReasoningOnlyMessageNoPlaceholder(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "o3",
		Messages: []canonical.Message{
			{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{{
				Type: canonical.ContentTypeReasoning, ItemID: "rs_1",
				Reasoning: &canonical.ReasoningContent{EncryptedContent: "E"},
			}}},
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}},
		},
	}
	body, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	items := gjson.GetBytes(body, "input").Array()
	if len(items) != 2 {
		t.Fatalf("input = %s, want [reasoning, user message]", body)
	}
	if items[0].Get("type").String() != "reasoning" {
		t.Fatalf("input.0 = %s, want reasoning", items[0].Raw)
	}
	if items[0].Get("summary").Raw != "[]" {
		t.Fatalf("reasoning.summary = %q, want explicit empty array", items[0].Get("summary").Raw)
	}
	if items[1].Get("role").String() != "user" {
		t.Fatalf("input.1 = %s, want user message", items[1].Raw)
	}
}

func TestEncodeRequestForeignItemIDsNotOnWire(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "gpt-4o",
		Messages: []canonical.Message{
			{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, ItemID: "content_0", Text: "prev"},
				{Type: canonical.ContentTypeToolCall, ItemID: "content_1", ToolCall: &canonical.ToolCall{ID: "call_1", Name: "f", Arguments: "{}"}},
			}},
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}},
		},
	}
	body, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	for _, item := range gjson.GetBytes(body, "input").Array() {
		if id := item.Get("id"); id.Exists() {
			t.Fatalf("foreign item id 泄漏到 wire: %s", item.Raw)
		}
	}
}

func TestDecodeStreamOutputItemEvents(t *testing.T) {
	a := NewAdapter()

	t.Run("added carries item id", func(t *testing.T) {
		events, err := a.DecodeStreamEvent(
			"response.output_item.added",
			[]byte(`{"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant"}}`),
		)
		if err != nil || len(events) != 1 {
			t.Fatalf("DecodeStreamEvent: %v / %d", err, len(events))
		}
		if events[0].Type != canonical.StreamEventStart || events[0].ItemID != "msg_1" {
			t.Fatalf("evt = %+v, want Start with ItemID msg_1", events[0])
		}
	})

	t.Run("non-reasoning done stays neutral without snapshot", func(t *testing.T) {
		events, err := a.DecodeStreamEvent(
			"response.output_item.done",
			[]byte(`{"type":"response.output_item.done","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}}`),
		)
		if err != nil || len(events) != 1 {
			t.Fatalf("DecodeStreamEvent: %v / %d", err, len(events))
		}
		evt := events[0]
		if evt.Type != canonical.StreamEventPing || evt.ItemID != "msg_1" {
			t.Fatalf("evt = %+v, want Ping with ItemID", evt)
		}
		if len(evt.ReasoningDelta) != 0 || len(evt.SubEvents) != 0 {
			t.Fatalf("message item done 不得携带 reasoning 快照: %+v", evt)
		}
	})

	t.Run("empty reasoning done has no snapshot", func(t *testing.T) {
		events, err := a.DecodeStreamEvent(
			"response.output_item.done",
			[]byte(`{"type":"response.output_item.done","output_index":0,"item":{"id":"rs_1","type":"reasoning","summary":[]}}`),
		)
		if err != nil || len(events) != 1 {
			t.Fatalf("DecodeStreamEvent: %v / %d", err, len(events))
		}
		if len(events[0].ReasoningDelta) != 0 {
			t.Fatalf("空 reasoning item 不得产生快照: %+v", events[0])
		}
	})
}

func TestDecodeInputItemReferenceEmptyID(t *testing.T) {
	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(`{"model":"gpt-4o","input":[{"type":"item_reference","id":""}]}`), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.Messages) != 1 || len(req.Messages[0].Content) != 1 {
		t.Fatalf("Messages = %+v", req.Messages)
	}
	block := req.Messages[0].Content[0]
	if block.Type != canonical.ContentTypeItemReference || block.ItemID != "" {
		t.Fatalf("block = %+v, want empty typed reference", block)
	}

	body, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	for _, item := range gjson.GetBytes(body, "input").Array() {
		if item.Get("type").String() == "item_reference" {
			t.Fatalf("空 id 引用不得外发: %s", body)
		}
	}
}

func TestStampCanonicalOutputItemIDsPersistsSynthesizedCallID(t *testing.T) {
	a := NewAdapter()
	build := func() *canonical.Response {
		return &canonical.Response{
			ID: "resp_cchp_abc", Model: "gpt-4o",
			Choices: []canonical.Choice{{Message: canonical.Message{
				Role: canonical.RoleAssistant,
				Content: []canonical.ContentBlock{
					{Type: canonical.ContentTypeText, Text: "hello"},
					{Type: canonical.ContentTypeToolCall, ToolCall: &canonical.ToolCall{Name: "f", Arguments: "{}"}},
				},
			}}},
		}
	}

	stamped := build()
	StampCanonicalOutputItemIDs(stamped, "resp_cchp_abc")
	got := stamped.Choices[0].Message.Content[1].ToolCall.ID
	if got == "" {
		t.Fatal("stamp 后 ToolCall.ID 仍为空 — 落链节点将丢失客户端可见 call_id")
	}
	if len(got) < 5 || got[:5] != "call_" {
		t.Fatalf("ToolCall.ID = %q, want call_ 前缀", got)
	}

	StampCanonicalOutputItemIDs(stamped, "resp_cchp_abc")
	if again := stamped.Choices[0].Message.Content[1].ToolCall.ID; again != got {
		t.Fatalf("二次 stamp 改写了 call_id: %q -> %q", got, again)
	}

	wire, err := a.EncodeResponse(build())
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	items := gjson.GetBytes(wire, "output").Array()
	if len(items) != 2 {
		t.Fatalf("output = %d items, want 2", len(items))
	}
	if wireCallID := items[1].Get("call_id").String(); wireCallID != got {
		t.Fatalf("wire call_id = %q, stamp = %q — persist 与编码必须同 call_id", wireCallID, got)
	}

	preset := build()
	preset.Choices[0].Message.Content[1].ToolCall.ID = "call_upstream"
	StampCanonicalOutputItemIDs(preset, "resp_cchp_abc")
	if id := preset.Choices[0].Message.Content[1].ToolCall.ID; id != "call_upstream" {
		t.Fatalf("上游 call_id 被覆写: %q", id)
	}
}
