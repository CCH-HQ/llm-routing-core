// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/builtin"
)

func TestPropertyRawValueIsValidJSON(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		raw := RawValue(t, "v", 4)
		if !gjson.Valid(raw) {
			t.Fatalf("gjson rejects generated JSON: %q", raw)
		}
		var decoded any
		if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
			t.Fatalf("encoding/json rejects generated JSON %q: %v", raw, err)
		}
	})
}

func TestPropertyRawStringDecodesToValue(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		value := AnyText(t, "text")
		lit := RawString(t, "lit", value)
		var decoded string
		if err := json.Unmarshal([]byte(lit), &decoded); err != nil {
			t.Fatalf("literal %q does not decode: %v", lit, err)
		}
		if decoded != value {
			t.Fatalf("literal %q decodes to %q, want %q", lit, decoded, value)
		}
		if got := gjson.Parse(lit).String(); got != value {
			t.Fatalf("gjson decodes literal %q to %q, want %q", lit, got, value)
		}
	})
}

func TestPropertyRawObjectKeepsFields(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		fields := WithUnknownFields(t, "fields", []RawField{
			{Key: "model", Value: RawString(t, "model", "m-1")},
			{Key: "stream", Value: "true"},
		}, 4)
		raw := RawObject(t, "obj", fields)
		var decoded map[string]json.RawMessage
		dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
		require.NoError(t, dec.Decode(&decoded))
		if len(decoded) != len(fields) {
			t.Fatalf("decoded %d fields, want %d: %s", len(decoded), len(fields), raw)
		}
		for _, field := range fields {
			got, ok := decoded[field.Key]
			if !ok {
				t.Fatalf("field %q missing in %s", field.Key, raw)
			}
			var want, have any
			require.NoError(t, json.Unmarshal([]byte(field.Value), &want))
			require.NoError(t, json.Unmarshal(got, &have))
			require.Equal(t, want, have)
		}
	})
}

func TestCountingAdapterKeepsOptionalInterfaces(t *testing.T) {
	registry := builtin.NewRegistry()
	counts := &CodecCounts{}
	for _, name := range []string{"anthropic", "openaicompat", "openairesponses", "gemini", "google_gemini_live"} {
		inner, ok := registry.Get(name)
		require.True(t, ok, name)
		wrapped := WrapCounting(inner, counts)
		_, innerMulti := inner.(protocol.MultiStreamEventEncoder)
		_, wrappedMulti := wrapped.(protocol.MultiStreamEventEncoder)
		_, innerEnc := inner.(protocol.StreamEncoderFactory)
		_, wrappedEnc := wrapped.(protocol.StreamEncoderFactory)
		_, innerDec := inner.(protocol.StreamDecoderFactory)
		_, wrappedDec := wrapped.(protocol.StreamDecoderFactory)
		require.Equal(t, innerMulti, wrappedMulti, "%s MultiStreamEventEncoder", name)
		require.Equal(t, innerEnc, wrappedEnc, "%s StreamEncoderFactory", name)
		require.Equal(t, innerDec, wrappedDec, "%s StreamDecoderFactory", name)
		require.Equal(t, inner.Name(), wrapped.Name())
	}
}

func TestCountingAdapterCountsCodecCalls(t *testing.T) {
	inner, ok := builtin.NewRegistry().Get("anthropic")
	require.True(t, ok)
	counts := &CodecCounts{}
	adapter := WrapCounting(inner, counts)
	body := []byte(`{"model":"claude-x","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`)

	req, err := adapter.DecodeRequest(body, nil)
	require.NoError(t, err)
	want, err := inner.DecodeRequest(body, nil)
	require.NoError(t, err)
	require.Equal(t, want.Model, req.Model)
	_, err = adapter.EncodeRequest(req)
	require.NoError(t, err)
	resp, err := adapter.DecodeResponse([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-x","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`), nil)
	require.NoError(t, err)
	_, err = adapter.EncodeResponse(resp)
	require.NoError(t, err)
	_, err = adapter.DecodeStreamEvent("ping", []byte(`{"type":"ping"}`))
	require.NoError(t, err)
	_, err = protocol.EncodeStreamEvents(adapter, &canonical.StreamEvent{Type: canonical.StreamEventPing})
	require.NoError(t, err)
	encoder := adapter.(protocol.StreamEncoderFactory).NewStreamEncoder()
	_, _ = encoder.PrepareStreamEvents(&canonical.StreamEvent{Type: canonical.StreamEventPing})

	require.Equal(t, map[string]int64{
		"DecodeRequest":     1,
		"EncodeRequest":     1,
		"DecodeResponse":    1,
		"EncodeResponse":    1,
		"DecodeStreamEvent": 1,
		"EncodeStreamEvent": 2,
	}, counts.Snapshot())
	counts.Reset()
	require.Zero(t, counts.Total())
}

func TestCountingAdapterForwardsOnDemandReads(t *testing.T) {
	registry := builtin.NewRegistry()
	counts := &CodecCounts{}
	body := []byte(`{"model":"claude-x","max_tokens":8,"future":1,"messages":[{"role":"user","content":"hi"}]}`)
	inner, _ := registry.Get("anthropic")
	wrapped := WrapCounting(inner, counts)
	ep := ConversationEndpoint("anthropic")
	require.True(t, protocol.ReadsRequestOnDemand(ep, wrapped, body))
	require.Equal(t, inner.(protocol.RequestViewReader).ReadRequestView(body, nil), wrapped.(protocol.RequestViewReader).ReadRequestView(body, nil))
	require.Equal(t, []string{"future"}, wrapped.(protocol.UnknownRequestMemberReader).UnknownRequestMembers(body))
	require.Zero(t, counts.Total(), "on-demand reads are not codec calls")

	live, _ := registry.Get("google_gemini_live")
	if _, implements := live.(protocol.OnDemandRequestReader); !implements {
		require.False(t, protocol.ReadsRequestOnDemand(ep, WrapCounting(live, counts), body))
	}
}

func TestCountingAdapterForwardsResponseFacts(t *testing.T) {
	registry := builtin.NewRegistry()
	counts := &CodecCounts{}
	body := []byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-x","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}`)
	inner, _ := registry.Get("anthropic")
	wrapped := WrapCounting(inner, counts)
	got, handled, err := wrapped.(protocol.ResponseFactsReader).ReadResponseFacts(body, nil)
	require.NoError(t, err)
	require.True(t, handled)
	want, _, _ := inner.(protocol.ResponseFactsReader).ReadResponseFacts(body, nil)
	require.Equal(t, want, got)
	require.Zero(t, counts.Total(), "response facts reads are not codec calls")

	live, _ := registry.Get("google_gemini_live")
	if _, implements := live.(protocol.ResponseFactsReader); !implements {
		resp, handled, err := WrapCounting(live, counts).(protocol.ResponseFactsReader).ReadResponseFacts(body, nil)
		require.NoError(t, err)
		require.False(t, handled)
		require.Nil(t, resp)
	}
}
