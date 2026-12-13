package openairesponses

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func TestStreamEncoderSetResponseIDRewritesRawPassthroughIDs(t *testing.T) {
	const gatewayID = "resp_cchp_0123456789abcdef0123456789abcdef"

	tests := []struct {
		name      string
		eventType canonical.StreamEventType
		rawEvent  string
		raw       []byte
		assertID  func(*testing.T, map[string]any)
	}{
		{
			name:      "nested response id",
			eventType: canonical.StreamEventStart,
			rawEvent:  "response.created",
			raw:       []byte(`{"type":"response.created","response":{"id":"resp_upstream","model":"gpt-test","vendor":{"trace":"keep"}},"sequence_number":7}`),
			assertID: func(t *testing.T, payload map[string]any) {
				t.Helper()
				response, ok := payload["response"].(map[string]any)
				if !ok {
					t.Fatalf("response = %#v, want object", payload["response"])
				}
				if response["id"] != gatewayID {
					t.Fatalf("response.id = %#v, want %q", response["id"], gatewayID)
				}
				if response["model"] != "gpt-test" {
					t.Fatalf("response.model = %#v, want preserved model", response["model"])
				}
				vendor, ok := response["vendor"].(map[string]any)
				if !ok || vendor["trace"] != "keep" {
					t.Fatalf("response.vendor = %#v, want preserved unknown fields", response["vendor"])
				}
			},
		},
		{
			name:      "top-level response id",
			eventType: canonical.StreamEventDelta,
			rawEvent:  "response.output_text.delta",
			raw:       []byte(`{"type":"response.output_text.delta","response_id":"resp_upstream","sequence_number":8,"delta":"hello","vendor":{"trace":"keep"}}`),
			assertID: func(t *testing.T, payload map[string]any) {
				t.Helper()
				if payload["response_id"] != gatewayID {
					t.Fatalf("response_id = %#v, want %q", payload["response_id"], gatewayID)
				}
				if payload["delta"] != "hello" {
					t.Fatalf("delta = %#v, want preserved delta", payload["delta"])
				}
				vendor, ok := payload["vendor"].(map[string]any)
				if !ok || vendor["trace"] != "keep" {
					t.Fatalf("vendor = %#v, want preserved unknown fields", payload["vendor"])
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			session := NewAdapter().NewStreamEncoder()
			session.(interface{ SetResponseID(string) }).SetResponseID(gatewayID)

			rawBefore := bytes.Clone(tt.raw)
			events, err := protocol.EncodePreparedStreamEvents(session, &canonical.StreamEvent{
				Type:           tt.eventType,
				SourceProtocol: "openairesponses",
				RawEventType:   tt.rawEvent,
				RawData:        tt.raw,
			})
			if err != nil {
				t.Fatalf("EncodeStreamEvents: %v", err)
			}
			if len(events) != 1 {
				t.Fatalf("events = %d, want 1", len(events))
			}
			if events[0].EventName != tt.rawEvent {
				t.Fatalf("EventName = %q, want %q", events[0].EventName, tt.rawEvent)
			}
			if !bytes.Equal(tt.raw, rawBefore) {
				t.Fatalf("RawData backing bytes mutated: got %q want %q", tt.raw, rawBefore)
			}

			var payload map[string]any
			if err := json.Unmarshal(events[0].Data, &payload); err != nil {
				t.Fatalf("decode rewritten event: %v; data=%s", err, events[0].Data)
			}
			tt.assertID(t, payload)

			events[0].Data[0] ^= 0xff
			if !bytes.Equal(tt.raw, rawBefore) {
				t.Fatal("rewritten event aliases the input RawData backing array")
			}
		})
	}
}

func TestStreamEncoderRawPassthroughWithoutResponseIDOverrideIsByteEqual(t *testing.T) {
	raw := []byte("{\n  \"type\": \"response.created\", \"response\": {\"id\": \"resp_upstream\"}\n}")
	rawBefore := bytes.Clone(raw)

	events, err := protocol.EncodePreparedStreamEvents(NewAdapter().NewStreamEncoder(), &canonical.StreamEvent{
		Type:           canonical.StreamEventStart,
		SourceProtocol: "openairesponses",
		RawEventType:   "response.created",
		RawData:        raw,
	})
	if err != nil {
		t.Fatalf("EncodeStreamEvents: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	if !bytes.Equal(events[0].Data, rawBefore) {
		t.Fatalf("passthrough data changed without SetResponseID: got %q want %q", events[0].Data, rawBefore)
	}
	if !bytes.Equal(raw, rawBefore) {
		t.Fatalf("RawData mutated without SetResponseID: got %q want %q", raw, rawBefore)
	}
}

func TestStreamEncoderRawSequenceAdvancesGatewayFailure(t *testing.T) {
	session := NewAdapter().NewStreamEncoder()
	rawEvents, err := protocol.EncodePreparedStreamEvents(session, &canonical.StreamEvent{
		Type:           canonical.StreamEventDelta,
		SourceProtocol: "openairesponses",
		RawEventType:   "response.output_text.delta",
		RawData:        []byte(`{"type":"response.output_text.delta","sequence_number":42,"delta":"content"}`),
	})
	if err != nil {
		t.Fatalf("raw EncodeStreamEvents: %v", err)
	}
	if len(rawEvents) != 1 {
		t.Fatalf("raw events = %d, want 1", len(rawEvents))
	}

	failureEvents, err := protocol.EncodePreparedStreamEvents(session, &canonical.StreamEvent{
		Type:           canonical.StreamEventError,
		SourceProtocol: "gateway",
		Error:          &canonical.StreamError{Type: "upstream_error", Message: "gateway failure"},
	})
	if err != nil {
		t.Fatalf("failure EncodeStreamEvents: %v", err)
	}
	if len(failureEvents) == 0 || failureEvents[len(failureEvents)-1].EventName != "response.failed" {
		t.Fatalf("failure events = %+v, want response.failed tail", failureEvents)
	}
	var failurePayload struct {
		SequenceNumber int64 `json:"sequence_number"`
	}
	if err := json.Unmarshal(failureEvents[len(failureEvents)-1].Data, &failurePayload); err != nil {
		t.Fatalf("decode response.failed: %v", err)
	}
	if failurePayload.SequenceNumber != 43 {
		t.Fatalf("response.failed sequence_number = %d, want 43 after raw sequence 42", failurePayload.SequenceNumber)
	}
}

func TestStreamEncoderSetResponseIDBeforeCreated(t *testing.T) {
	const gatewayID = "resp_cchp_feedfacefeedfacefeedfacefeedface"

	session := NewAdapter().NewStreamEncoder()
	setter, ok := session.(interface{ SetResponseID(string) })
	if !ok {
		t.Fatal("streamEncoder must expose SetResponseID")
	}
	setter.SetResponseID(gatewayID)

	events, err := protocol.EncodePreparedStreamEvents(session, &canonical.StreamEvent{
		Type:  canonical.StreamEventDelta,
		Delta: &canonical.StreamDelta{Text: "hi"},
	})
	if err != nil {
		t.Fatalf("EncodeStreamEvents: %v", err)
	}
	var sawCreated bool
	for _, evt := range events {
		if evt.EventName != "response.created" {
			continue
		}
		sawCreated = true
		if !strings.Contains(string(evt.Data), gatewayID) {
			t.Fatalf("response.created must carry overridden id, got %s", evt.Data)
		}
	}
	if !sawCreated {
		t.Fatal("first delta must emit response.created")
	}
}

func TestStreamEncoderSetResponseIDNoopAfterCreated(t *testing.T) {
	session := NewAdapter().NewStreamEncoder()
	setter := session.(interface{ SetResponseID(string) })

	first, err := protocol.EncodePreparedStreamEvents(session, &canonical.StreamEvent{
		Type:  canonical.StreamEventDelta,
		Delta: &canonical.StreamDelta{Text: "hi"},
	})
	if err != nil {
		t.Fatalf("EncodeStreamEvents: %v", err)
	}
	var originalID string
	for _, evt := range first {
		if evt.EventName == "response.created" {
			data := string(evt.Data)
			idx := strings.Index(data, `"id":"`)
			if idx < 0 {
				t.Fatalf("response.created missing id: %s", data)
			}
			rest := data[idx+len(`"id":"`):]
			originalID = rest[:strings.Index(rest, `"`)]
		}
	}
	if originalID == "" {
		t.Fatal("response.created must carry an id")
	}

	setter.SetResponseID("resp_cchp_after_created")
	done, err := protocol.EncodePreparedStreamEvents(session, &canonical.StreamEvent{
		Type:         canonical.StreamEventDone,
		FinishReason: "stop",
	})
	if err != nil {
		t.Fatalf("EncodeStreamEvents(done): %v", err)
	}
	for _, evt := range done {
		data := string(evt.Data)
		if strings.Contains(data, "resp_cchp_after_created") {
			t.Fatalf("id override after created must be a no-op, got %s", data)
		}
		if strings.Contains(data, `"id":"resp_`) && !strings.Contains(data, originalID) {
			t.Fatalf("terminal frame must keep original id %q, got %s", originalID, data)
		}
	}
}

func TestEncodeResponsePreviousResponseIDEcho(t *testing.T) {
	adapter := NewAdapter()

	t.Run("echoed when session carries it", func(t *testing.T) {
		resp := &canonical.Response{
			ID:    "resp_cchp_child",
			Model: "gpt-test",
			Choices: []canonical.Choice{
				{Message: canonical.Message{
					Role:    canonical.RoleAssistant,
					Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}},
				}},
			},
		}
		resp.Session.PreviousResponseID = "resp_cchp_parent"
		body, err := adapter.EncodeResponse(resp)
		if err != nil {
			t.Fatalf("EncodeResponse: %v", err)
		}
		if !strings.Contains(string(body), `"previous_response_id":"resp_cchp_parent"`) {
			t.Fatalf("body missing previous_response_id echo: %s", body)
		}
		if !strings.Contains(string(body), `"id":"resp_cchp_child"`) {
			t.Fatalf("body missing rewritten id: %s", body)
		}
	})

	t.Run("absent when session empty (existing traffic unchanged)", func(t *testing.T) {
		body, err := adapter.EncodeResponse(&canonical.Response{
			Model: "gpt-test",
			Choices: []canonical.Choice{
				{Message: canonical.Message{
					Role:    canonical.RoleAssistant,
					Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}},
				}},
			},
		})
		if err != nil {
			t.Fatalf("EncodeResponse: %v", err)
		}
		if strings.Contains(string(body), "previous_response_id") {
			t.Fatalf("previous_response_id must be omitted for non-managed traffic: %s", body)
		}
	})
}

func TestResponsesStreamDecodeIncompleteIsTerminalDone(t *testing.T) {
	adapter := NewAdapter()
	events, err := adapter.DecodeStreamEvent("response.incomplete", []byte(`{
		"type": "response.incomplete",
		"response": {
			"id": "resp_upstream",
			"status": "incomplete",
			"incomplete_details": {"reason": "max_output_tokens"},
			"usage": {"input_tokens": 7, "output_tokens": 42, "total_tokens": 49}
		}
	}`))
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(events) != 1 || events[0] == nil {
		t.Fatalf("events = %+v, want one event", events)
	}
	evt := events[0]
	if evt.Type != canonical.StreamEventDone {
		t.Fatalf("Type = %v, want StreamEventDone", evt.Type)
	}
	if evt.Delta == nil || evt.Delta.StopReason != canonical.StopReasonMaxTokens {
		t.Fatalf("StopReason = %+v, want max_tokens", evt.Delta)
	}
	if evt.FinishReason != string(canonical.StopReasonMaxTokens) {
		t.Fatalf("FinishReason = %q, want %q", evt.FinishReason, canonical.StopReasonMaxTokens)
	}
	if evt.Usage == nil || evt.Usage.OutputTokens != 42 || evt.Usage.InputTokens != 7 {
		t.Fatalf("Usage = %+v, want input=7 output=42", evt.Usage)
	}

	fallback, err := adapter.DecodeStreamEvent("response.incomplete", []byte(`{"type":"response.incomplete","response":{"id":"resp_x","status":"incomplete"}}`))
	if err != nil {
		t.Fatalf("DecodeStreamEvent(fallback): %v", err)
	}
	if len(fallback) != 1 || fallback[0].Type != canonical.StreamEventDone ||
		fallback[0].Delta == nil || fallback[0].Delta.StopReason != canonical.StopReasonEnd {
		t.Fatalf("fallback = %+v, want Done with stop reason end", fallback[0])
	}
}
