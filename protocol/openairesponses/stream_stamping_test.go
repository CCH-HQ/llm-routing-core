// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"bytes"
	"encoding/json"
	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/tidwall/gjson"
	"strings"
	"testing"
)

func withMaxTokensStop(evts []*canonical.StreamEvent) []*canonical.StreamEvent {
	for _, evt := range evts {
		if evt.Delta != nil && evt.Delta.StopReason != "" {
			evt.Delta.StopReason = canonical.StopReasonMaxTokens
		}
		if evt.FinishReason != "" {
			evt.FinishReason = string(canonical.StopReasonMaxTokens)
		}
	}
	return evts
}

func TestStreamEncoderEmitsResponseIncompleteOnMaxTokens(t *testing.T) {
	adapter := NewAdapter()
	capture := captureStream(t, adapter, withMaxTokensStop(makeAnthropicTextStream([]string{"hel", "lo"})))
	if len(capture.Events) == 0 {
		t.Fatal("no encoded events")
	}
	last := capture.Events[len(capture.Events)-1]
	if last.Name != "response.incomplete" {
		t.Fatalf("terminal event = %s, want response.incomplete", last.Name)
	}
	resp, ok := last.Payload["response"].(map[string]any)
	if !ok {
		t.Fatalf("terminal payload missing response object: %v", last.Payload)
	}
	if resp["status"] != "incomplete" {
		t.Fatalf("response.status = %v, want incomplete", resp["status"])
	}
	details, ok := resp["incomplete_details"].(map[string]any)
	if !ok || details["reason"] != "max_output_tokens" {
		t.Fatalf("incomplete_details = %v, want reason=max_output_tokens", resp["incomplete_details"])
	}
	for _, evt := range capture.Events {
		if evt.Name != "response.output_item.done" {
			continue
		}
		item, ok := evt.Payload["item"].(map[string]any)
		if !ok || item["status"] != "incomplete" {
			t.Fatalf("output_item.done item = %v, want status=incomplete", evt.Payload["item"])
		}
	}

	capture = captureStream(t, adapter, makeAnthropicTextStream([]string{"hi"}))
	last = capture.Events[len(capture.Events)-1]
	if last.Name != "response.completed" {
		t.Fatalf("end_turn terminal event = %s, want response.completed", last.Name)
	}
}

func TestEncodeResponseHonorsMaxTokensStopReason(t *testing.T) {
	adapter := NewAdapter()
	resp := &canonical.Response{
		ID:         "resp_cchp_trunc",
		Model:      "gpt-test",
		StopReason: canonical.StopReasonMaxTokens,
		Choices: []canonical.Choice{{Message: canonical.Message{
			Role:    canonical.RoleAssistant,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "partial"}},
		}}},
	}
	payload, err := adapter.EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(payload, &obj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if obj["status"] != "incomplete" {
		t.Fatalf("status = %v, want incomplete", obj["status"])
	}
	details, ok := obj["incomplete_details"].(map[string]any)
	if !ok || details["reason"] != "max_output_tokens" {
		t.Fatalf("incomplete_details = %v, want reason=max_output_tokens", obj["incomplete_details"])
	}

	resp.StopReason = canonical.StopReasonEnd
	payload, err = adapter.EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse(end_turn): %v", err)
	}
	obj = map[string]any{}
	if err := json.Unmarshal(payload, &obj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if obj["status"] != "completed" {
		t.Fatalf("status = %v, want completed", obj["status"])
	}
	if _, present := obj["incomplete_details"]; present {
		t.Fatalf("incomplete_details must be omitted for completed: %v", obj)
	}
}

func TestStreamEncoderBackWritesGeneratedItemIDs(t *testing.T) {
	adapter := NewAdapter()
	encoder := adapter.NewStreamEncoder()

	textEvt := &canonical.StreamEvent{
		Type:           canonical.StreamEventDelta,
		SourceProtocol: "anthropic",
		Delta:          &canonical.StreamDelta{Text: "hello"},
	}
	toolEvt := &canonical.StreamEvent{
		Type:           canonical.StreamEventDelta,
		SourceProtocol: "anthropic",
		Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{
			ID: "call_1", Name: "lookup", Arguments: `{"q":1}`,
		}},
	}
	reasoningEvt := &canonical.StreamEvent{
		Type:           canonical.StreamEventDelta,
		SourceProtocol: "anthropic",
		ReasoningDelta: []canonical.ContentBlock{{Type: canonical.ContentTypeReasoning, Text: "think"}},
	}

	assertStamped := func(evt *canonical.StreamEvent, wantPrefix string) string {
		t.Helper()
		frames, err := protocol.EncodePreparedStreamEvents(encoder, evt)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		if evt.ItemID == "" || !strings.HasPrefix(evt.ItemID, wantPrefix) {
			t.Fatalf("back-written ItemID = %q, want %s*", evt.ItemID, wantPrefix)
		}

		for _, frame := range frames {
			if strings.HasSuffix(frame.EventName, ".done") {
				continue
			}
			var payload map[string]any
			if err := json.Unmarshal(frame.Data, &payload); err != nil {
				t.Fatalf("unmarshal %s: %v", frame.EventName, err)
			}
			if id, ok := payload["item_id"].(string); ok && id != evt.ItemID {
				t.Fatalf("%s item_id = %q, want back-written %q", frame.EventName, id, evt.ItemID)
			}
			if item, ok := payload["item"].(map[string]any); ok {
				if id, ok := item["id"].(string); ok && id != evt.ItemID {
					t.Fatalf("%s item.id = %q, want back-written %q", frame.EventName, id, evt.ItemID)
				}
			}
		}
		return evt.ItemID
	}

	reasoningID := assertStamped(reasoningEvt, "rs_")
	textID := assertStamped(textEvt, "msg_")
	toolID := assertStamped(toolEvt, "fc_")
	if reasoningID == textID || textID == toolID {
		t.Fatalf("item ids must be distinct per item: rs=%s msg=%s fc=%s", reasoningID, textID, toolID)
	}

	presetEvt := &canonical.StreamEvent{
		Type:           canonical.StreamEventDelta,
		SourceProtocol: "anthropic",
		ItemID:         "msg_upstream_kept",
		Delta:          &canonical.StreamDelta{Text: "more"},
	}
	presetID := assertStamped(presetEvt, "msg_")
	if presetID == "msg_upstream_kept" {
		t.Fatal("preset foreign ItemID must be overwritten to the client-visible item id")
	}
}

func TestDecodeBinaryDataURLDeltasCarryMarker(t *testing.T) {
	adapter := NewAdapter()
	cases := []struct {
		name    string
		payload string
		urlPfx  string
	}{
		{
			name:    "image partial snapshot",
			payload: `{"type":"response.image_generation_call.partial_image","item_id":"ig_1","partial_image_b64":"QUJD"}`,
			urlPfx:  "data:image/png;base64,",
		},
		{
			name:    "audio delta chunk",
			payload: `{"type":"response.audio.delta","item_id":"au_1","delta":"REVG"}`,
			urlPfx:  "data:audio/octet-stream;base64,",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			events, err := adapter.DecodeStreamEvent("", []byte(tc.payload))
			if err != nil || len(events) != 1 {
				t.Fatalf("DecodeStreamEvent = (%v, %v), want single event", events, err)
			}
			evt := events[0]
			if evt.Delta == nil || !strings.HasPrefix(evt.Delta.Text, tc.urlPfx) {
				t.Fatalf("Delta = %+v, want %s* data URL text", evt.Delta, tc.urlPfx)
			}
			marked := false
			for _, sub := range evt.SubEvents {
				if sub.Type == canonical.SubEventBinaryDataURLText {
					marked = true
				}
			}
			if !marked {
				t.Fatal("binary data URL projection must carry SubEventBinaryDataURLText")
			}
		})
	}

	events, err := adapter.DecodeStreamEvent("", []byte(`{"type":"response.output_text.delta","delta":"plain"}`))
	if err != nil || len(events) != 1 {
		t.Fatalf("DecodeStreamEvent(text) = (%v, %v)", events, err)
	}
	for _, sub := range events[0].SubEvents {
		if sub.Type == canonical.SubEventBinaryDataURLText {
			t.Fatal("plain text delta must not carry the binary marker")
		}
	}
}

func TestStreamEncoderStampsSynthesizedCallIDOnStart(t *testing.T) {
	encoder := NewAdapter().NewStreamEncoder()
	evt := &canonical.StreamEvent{
		Type:  canonical.StreamEventStart,
		Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{Name: "search"}},
	}
	frames, err := protocol.EncodePreparedStreamEvents(encoder, evt)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var wireCallID string
	for _, frame := range frames {
		if frame.EventName == "response.output_item.added" {
			wireCallID = gjson.GetBytes(frame.Data, "item.call_id").String()
		}
	}
	if !strings.HasPrefix(wireCallID, "call_") {
		t.Fatalf("wire call_id = %q, want synthesized call_*", wireCallID)
	}
	if evt.Delta.ToolCall.ID != wireCallID {
		t.Fatalf("event ToolCall.ID = %q, want back-written wire id %q", evt.Delta.ToolCall.ID, wireCallID)
	}
	if evt.ItemID == "" || !strings.HasPrefix(evt.ItemID, "fc_") {
		t.Fatalf("event ItemID = %q, want back-written fc_*", evt.ItemID)
	}
}

func TestStreamEncoderStampsSynthesizedCallIDOnDelta(t *testing.T) {
	encoder := NewAdapter().NewStreamEncoder()
	evt := &canonical.StreamEvent{
		Type:  canonical.StreamEventDelta,
		Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{Name: "search", Arguments: `{"q"`}},
	}
	frames, err := protocol.EncodePreparedStreamEvents(encoder, evt)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var wireCallID string
	for _, frame := range frames {
		if frame.EventName == "response.output_item.added" {
			wireCallID = gjson.GetBytes(frame.Data, "item.call_id").String()
		}
	}
	if !strings.HasPrefix(wireCallID, "call_") {
		t.Fatalf("wire call_id = %q, want synthesized call_*", wireCallID)
	}
	if evt.Delta.ToolCall.ID != wireCallID {
		t.Fatalf("event ToolCall.ID = %q, want back-written wire id %q", evt.Delta.ToolCall.ID, wireCallID)
	}

	next := &canonical.StreamEvent{
		Type:  canonical.StreamEventDelta,
		Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{Arguments: `:1}`}},
	}
	if _, err := protocol.EncodePreparedStreamEvents(encoder, next); err != nil {
		t.Fatalf("encode continuation: %v", err)
	}
	if next.Delta.ToolCall.ID != wireCallID {
		t.Fatalf("continuation ToolCall.ID = %q, want same synthesized id %q", next.Delta.ToolCall.ID, wireCallID)
	}
}

func TestStreamEncoderNeverOverwritesUpstreamCallID(t *testing.T) {
	encoder := NewAdapter().NewStreamEncoder()
	evt := &canonical.StreamEvent{
		Type:  canonical.StreamEventStart,
		Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "call_upstream", Name: "search"}},
	}
	if _, err := protocol.EncodePreparedStreamEvents(encoder, evt); err != nil {
		t.Fatalf("encode: %v", err)
	}
	if evt.Delta.ToolCall.ID != "call_upstream" {
		t.Fatalf("upstream call id overwritten: %q", evt.Delta.ToolCall.ID)
	}
}

func TestEncodeRequestPreservesItemOrderAndBoundaries(t *testing.T) {
	req := &canonical.Request{
		Model: "gpt-test",
		Messages: []canonical.Message{{
			Role: canonical.RoleAssistant,
			Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, ItemID: "msg_a", Text: "first"},
				{Type: canonical.ContentTypeToolCall, ItemID: "fc_1", ToolCall: &canonical.ToolCall{ID: "call_1", Name: "search", Arguments: `{"q":1}`}},
				{Type: canonical.ContentTypeText, ItemID: "msg_b", Text: "second"},
			},
		}},
	}
	payload, err := (&Adapter{}).EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	items := gjson.GetBytes(payload, "input").Array()
	if len(items) != 3 {
		t.Fatalf("input items = %d, want 3 (msg_a / function_call / msg_b): %s", len(items), payload)
	}
	if items[0].Get("id").String() != "msg_a" || items[0].Get("content.0.text").String() != "first" {
		t.Fatalf("input[0] = %s, want message msg_a/first", items[0].Raw)
	}
	if items[1].Get("type").String() != "function_call" || items[1].Get("call_id").String() != "call_1" {
		t.Fatalf("input[1] = %s, want function_call call_1", items[1].Raw)
	}
	if items[2].Get("id").String() != "msg_b" || items[2].Get("content.0.text").String() != "second" {
		t.Fatalf("input[2] = %s, want addressable message msg_b/second (must not be merged into msg_a)", items[2].Raw)
	}
}

func TestEncodeRequestSplitsTextRunsByItemID(t *testing.T) {
	req := &canonical.Request{
		Model: "gpt-test",
		Messages: []canonical.Message{{
			Role: canonical.RoleAssistant,
			Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, ItemID: "msg_a", Text: "a1"},
				{Type: canonical.ContentTypeText, ItemID: "msg_a", Text: "a2"},
				{Type: canonical.ContentTypeText, ItemID: "msg_b", Text: "b1"},
			},
		}},
	}
	payload, err := (&Adapter{}).EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	items := gjson.GetBytes(payload, "input").Array()
	if len(items) != 2 {
		t.Fatalf("input items = %d, want 2 message runs: %s", len(items), payload)
	}
	if items[0].Get("id").String() != "msg_a" || len(items[0].Get("content").Array()) != 2 {
		t.Fatalf("input[0] = %s, want msg_a with 2 parts", items[0].Raw)
	}
	if items[1].Get("id").String() != "msg_b" || items[1].Get("content.0.text").String() != "b1" {
		t.Fatalf("input[1] = %s, want msg_b/b1", items[1].Raw)
	}
}

func TestEncodeRequestInterleavesToolResultsInBlockOrder(t *testing.T) {
	req := &canonical.Request{
		Model: "gpt-test",
		Messages: []canonical.Message{{
			Role: canonical.RoleTool,
			Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeToolResult, ToolResult: &canonical.ToolResult{ToolCallID: "call_1", Content: "r1"}},
				{Type: canonical.ContentTypeText, Text: "note"},
				{Type: canonical.ContentTypeToolResult, ToolResult: &canonical.ToolResult{ToolCallID: "call_2", Content: "r2"}},
			},
		}},
	}
	payload, err := (&Adapter{}).EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	items := gjson.GetBytes(payload, "input").Array()
	if len(items) != 3 {
		t.Fatalf("input items = %d, want 3: %s", len(items), payload)
	}
	if items[0].Get("type").String() != "function_call_output" || items[0].Get("call_id").String() != "call_1" {
		t.Fatalf("input[0] = %s, want function_call_output call_1", items[0].Raw)
	}
	if items[1].Get("content.0.text").String() != "note" {
		t.Fatalf("input[1] = %s, want message note", items[1].Raw)
	}
	if items[2].Get("type").String() != "function_call_output" || items[2].Get("call_id").String() != "call_2" {
		t.Fatalf("input[2] = %s, want function_call_output call_2", items[2].Raw)
	}
}

func TestEncodeRequestKeepsEmptyMessagePlaceholder(t *testing.T) {
	req := &canonical.Request{
		Model: "gpt-test",
		Messages: []canonical.Message{
			{Role: canonical.RoleUser},
			{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeToolCall, ToolCall: &canonical.ToolCall{ID: "call_x", Name: "f", Arguments: "{}"}},
			}},
		},
	}
	payload, err := (&Adapter{}).EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	items := gjson.GetBytes(payload, "input").Array()
	if len(items) != 2 {
		t.Fatalf("input items = %d, want 2 (empty message + function_call): %s", len(items), payload)
	}
	if items[0].Get("role").String() != "user" || len(items[0].Get("content").Array()) != 0 {
		t.Fatalf("input[0] = %s, want empty user message placeholder", items[0].Raw)
	}
	if items[1].Get("type").String() != "function_call" {
		t.Fatalf("input[1] = %s, want function_call without empty assistant placeholder", items[1].Raw)
	}
}

func TestDecodeResponseEchoesPreviousResponseID(t *testing.T) {
	body := []byte(`{"id":"resp_up1","object":"response","model":"gpt-test","status":"completed","previous_response_id":"resp_parent1","output":[]}`)
	resp, err := (&Adapter{}).DecodeResponse(body, nil)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if resp.Session.PreviousResponseID != "resp_parent1" {
		t.Fatalf("Session.PreviousResponseID = %q, want resp_parent1", resp.Session.PreviousResponseID)
	}
	encoded, err := (&Adapter{}).EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	if gjson.GetBytes(encoded, "previous_response_id").String() != "resp_parent1" {
		t.Fatalf("re-encoded response dropped previous_response_id: %s", encoded)
	}
}

func encodeAll(t *testing.T, enc protocol.StreamEncoder, events []*canonical.StreamEvent) []protocol.EncodedStreamEvent {
	t.Helper()
	var out []protocol.EncodedStreamEvent
	for _, evt := range events {
		frames, err := protocol.EncodePreparedStreamEvents(enc, evt)
		if err != nil {
			t.Fatalf("EncodeStreamEvents: %v", err)
		}
		out = append(out, frames...)
	}
	return out
}

func findEventData(frames []protocol.EncodedStreamEvent, event string) (string, bool) {
	for _, f := range frames {
		if f.EventName == event {
			return string(f.Data), true
		}
	}
	return "", false
}

func TestStampEventItemIDOverridesForeignID(t *testing.T) {
	enc := (&Adapter{}).NewStreamEncoder()
	evt := &canonical.StreamEvent{
		Type:   canonical.StreamEventDelta,
		ItemID: "upstream_item_1",
		Delta:  &canonical.StreamDelta{Text: "hello"},
	}
	frames, err := protocol.EncodePreparedStreamEvents(enc, evt)
	if err != nil {
		t.Fatalf("EncodeStreamEvents: %v", err)
	}
	added, ok := findEventData(frames, "response.output_item.added")
	if !ok {
		t.Fatal("missing response.output_item.added frame")
	}
	clientItemID := gjson.Get(added, "item.id").String()
	if clientItemID == "" || clientItemID == "upstream_item_1" {
		t.Fatalf("client item id = %q, want encoder-generated id", clientItemID)
	}
	if evt.ItemID != clientItemID {
		t.Fatalf("evt.ItemID = %q, want client-visible %q(capture 必须与客户端同 id)", evt.ItemID, clientItemID)
	}
}

func TestStampToolCallIDMirrorsIntoToolCallDelta(t *testing.T) {
	enc := (&Adapter{}).NewStreamEncoder()
	tc := canonical.ToolCallDelta{Name: "search", Arguments: `{"q":`}
	evt := &canonical.StreamEvent{
		Type:          canonical.StreamEventDelta,
		Delta:         &canonical.StreamDelta{ToolCall: &tc},
		ToolCallDelta: []canonical.ToolCallDelta{tc},
	}
	frames, err := protocol.EncodePreparedStreamEvents(enc, evt)
	if err != nil {
		t.Fatalf("EncodeStreamEvents: %v", err)
	}
	added, ok := findEventData(frames, "response.output_item.added")
	if !ok {
		t.Fatal("missing response.output_item.added frame")
	}
	clientCallID := gjson.Get(added, "item.call_id").String()
	if !strings.HasPrefix(clientCallID, "call_") {
		t.Fatalf("client call_id = %q, want synthesized call_*", clientCallID)
	}
	if evt.Delta.ToolCall.ID != clientCallID {
		t.Fatalf("Delta.ToolCall.ID = %q, want %q", evt.Delta.ToolCall.ID, clientCallID)
	}
	if len(evt.ToolCallDelta) != 1 || evt.ToolCallDelta[0].ID != clientCallID {
		t.Fatalf("ToolCallDelta[0].ID = %q, want %q(capture 消费的是这一路)", evt.ToolCallDelta[0].ID, clientCallID)
	}
}

func TestStampToolCallIDKeepsUpstreamAuthoritativeID(t *testing.T) {
	enc := (&Adapter{}).NewStreamEncoder()
	tc := canonical.ToolCallDelta{ID: "call_upstream", Name: "search", Arguments: "{}"}
	evt := &canonical.StreamEvent{
		Type:          canonical.StreamEventDelta,
		Delta:         &canonical.StreamDelta{ToolCall: &tc},
		ToolCallDelta: []canonical.ToolCallDelta{tc},
	}
	if _, err := protocol.EncodePreparedStreamEvents(enc, evt); err != nil {
		t.Fatalf("EncodeStreamEvents: %v", err)
	}
	if evt.Delta.ToolCall.ID != "call_upstream" || evt.ToolCallDelta[0].ID != "call_upstream" {
		t.Fatalf("upstream call id must be authoritative, got Delta=%q ToolCallDelta=%q",
			evt.Delta.ToolCall.ID, evt.ToolCallDelta[0].ID)
	}
}

func TestStampToolCallIDOnStartEvent(t *testing.T) {
	enc := (&Adapter{}).NewStreamEncoder()
	tc := canonical.ToolCallDelta{Name: "lookup"}
	start := &canonical.StreamEvent{
		Type:          canonical.StreamEventStart,
		Delta:         &canonical.StreamDelta{ToolCall: &tc},
		ToolCallDelta: []canonical.ToolCallDelta{tc},
	}
	frames := encodeAll(t, enc, []*canonical.StreamEvent{start})
	added, ok := findEventData(frames, "response.output_item.added")
	if !ok {
		t.Fatal("missing response.output_item.added frame")
	}
	clientCallID := gjson.Get(added, "item.call_id").String()
	if !strings.HasPrefix(clientCallID, "call_") {
		t.Fatalf("client call_id = %q, want synthesized call_*", clientCallID)
	}
	if start.ToolCallDelta[0].ID != clientCallID || start.Delta.ToolCall.ID != clientCallID {
		t.Fatalf("start event ids = (%q, %q), want both %q",
			start.Delta.ToolCall.ID, start.ToolCallDelta[0].ID, clientCallID)
	}
}

const (
	round12GatewayID = "resp_cchp_0123456789abcdef0123456789abcdef"
	round12ParentID  = "resp_cchp_fedcba9876543210fedcba9876543210"
)

func TestStreamEncoderPrevEchoRewritesRawResponseObject(t *testing.T) {
	session := NewAdapter().NewStreamEncoder()
	session.(interface{ SetResponseID(string) }).SetResponseID(round12GatewayID)
	session.(interface{ SetPreviousResponseID(string) }).SetPreviousResponseID(round12ParentID)

	raw := []byte(`{"type":"response.completed","response":{"id":"resp_upstream","previous_response_id":null,"model":"gpt-test"},"sequence_number":42}`)
	rawBefore := bytes.Clone(raw)
	events, err := protocol.EncodePreparedStreamEvents(session, &canonical.StreamEvent{
		Type:           canonical.StreamEventDone,
		SourceProtocol: "openairesponses",
		RawEventType:   "response.completed",
		RawData:        raw,
	})
	if err != nil {
		t.Fatalf("EncodeStreamEvents: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	if !bytes.Equal(raw, rawBefore) {
		t.Fatal("RawData backing bytes mutated")
	}
	var payload struct {
		Response struct {
			ID                 string  `json:"id"`
			PreviousResponseID *string `json:"previous_response_id"`
			Model              string  `json:"model"`
		} `json:"response"`
	}
	if err := json.Unmarshal(events[0].Data, &payload); err != nil {
		t.Fatalf("decode rewritten event: %v; data=%s", err, events[0].Data)
	}
	if payload.Response.ID != round12GatewayID {
		t.Fatalf("response.id = %q, want %q", payload.Response.ID, round12GatewayID)
	}
	if payload.Response.PreviousResponseID == nil || *payload.Response.PreviousResponseID != round12ParentID {
		t.Fatalf("response.previous_response_id = %v, want %q", payload.Response.PreviousResponseID, round12ParentID)
	}
	if payload.Response.Model != "gpt-test" {
		t.Fatalf("response.model = %q, want preserved", payload.Response.Model)
	}
}

func TestStreamEncoderPrevEchoSkipsRawWithoutParent(t *testing.T) {
	session := NewAdapter().NewStreamEncoder()
	session.(interface{ SetResponseID(string) }).SetResponseID(round12GatewayID)

	raw := []byte(`{"type":"response.created","response":{"id":"resp_upstream","previous_response_id":null}}`)
	events, err := protocol.EncodePreparedStreamEvents(session, &canonical.StreamEvent{
		Type:           canonical.StreamEventStart,
		SourceProtocol: "openairesponses",
		RawEventType:   "response.created",
		RawData:        raw,
	})
	if err != nil {
		t.Fatalf("EncodeStreamEvents: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(events[0].Data, &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	response := payload["response"].(map[string]any)
	if got, exists := response["previous_response_id"]; !exists || got != nil {
		t.Fatalf("previous_response_id = %#v, want preserved null", got)
	}
}

func TestStreamEncoderPrevEchoInCanonicalSkeleton(t *testing.T) {
	run := func(t *testing.T, inject bool) map[string]any {
		t.Helper()
		session := NewAdapter().NewStreamEncoder()
		session.(interface{ SetResponseID(string) }).SetResponseID(round12GatewayID)
		if inject {
			session.(interface{ SetPreviousResponseID(string) }).SetPreviousResponseID(round12ParentID)
		}
		events, err := protocol.EncodePreparedStreamEvents(session, &canonical.StreamEvent{Type: canonical.StreamEventStart})
		if err != nil {
			t.Fatalf("EncodeStreamEvents: %v", err)
		}
		if len(events) == 0 {
			t.Fatal("expected response.created event")
		}
		var payload map[string]any
		if err := json.Unmarshal(events[0].Data, &payload); err != nil {
			t.Fatalf("decode created: %v", err)
		}
		return payload["response"].(map[string]any)
	}

	withParent := run(t, true)
	if got := withParent["previous_response_id"]; got != round12ParentID {
		t.Fatalf("skeleton previous_response_id = %#v, want %q", got, round12ParentID)
	}
	withoutParent := run(t, false)
	if _, exists := withoutParent["previous_response_id"]; exists {
		t.Fatal("root chain skeleton must not carry previous_response_id (omitempty parity with EncodeResponse)")
	}
}

func TestStreamEncoderSetPreviousResponseIDNoopAfterCreated(t *testing.T) {
	session := NewAdapter().NewStreamEncoder()
	session.(interface{ SetResponseID(string) }).SetResponseID(round12GatewayID)
	if _, err := protocol.EncodePreparedStreamEvents(session, &canonical.StreamEvent{Type: canonical.StreamEventStart}); err != nil {
		t.Fatalf("EncodeStreamEvents(start): %v", err)
	}
	session.(interface{ SetPreviousResponseID(string) }).SetPreviousResponseID(round12ParentID)
	events, err := protocol.EncodePreparedStreamEvents(session, &canonical.StreamEvent{Type: canonical.StreamEventDone})
	if err != nil {
		t.Fatalf("EncodeStreamEvents(done): %v", err)
	}
	for _, evt := range events {
		var payload map[string]any
		if err := json.Unmarshal(evt.Data, &payload); err != nil {
			continue
		}
		response, ok := payload["response"].(map[string]any)
		if !ok {
			continue
		}
		if _, exists := response["previous_response_id"]; exists {
			t.Fatalf("previous_response_id must not appear when injected after created: %s", evt.Data)
		}
	}
}
