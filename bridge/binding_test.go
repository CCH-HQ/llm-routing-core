// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/anthropic"
	"github.com/CCH-HQ/llm-routing-core/protocol/openaicompat"
)

func TestEachEndpointEncodesWithItsOwnMappings(t *testing.T) {
	inner := anthropic.NewAdapter()
	req, err := inner.DecodeRequest([]byte(`{"model":"claude-sonnet-4-5","max_tokens":64,"stream":true,"temperature":0.5,"system":"be brief","messages":[{"role":"user","content":"hello"}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"anthropic.conversation.anthropic_messages.create", "xai.conversation.anthropic_messages.create"} {
		t.Run(key, func(t *testing.T) {
			bridge := bindTo(t, inner, key)
			if bridge.endpoint != key {
				t.Fatalf("bound endpoint = %q, want %q", bridge.endpoint, key)
			}
			got, err := bridge.EncodeRequest(req)
			if err != nil {
				t.Fatalf("bridge encode: %v", err)
			}
			ep, ok := catalog.EndpointByID(key)
			if !ok {
				t.Fatalf("catalog endpoint %q missing", key)
			}
			codec, err := engine.Codec(ep.Codec)
			if err != nil {
				t.Fatal(err)
			}
			creq, err := OldRequestToComposite(req)
			if err != nil {
				t.Fatal(err)
			}
			wire, _, err := codec.EncodeRequest(structure.Call{Model: req.Model, Streaming: true, Endpoint: key, ClientCodec: codec.ID()}, creq)
			if err != nil {
				t.Fatalf("engine encode for %s: %v", key, err)
			}
			want, err := sjson.SetBytes(wire.Body, "model", req.Model)
			if err != nil {
				t.Fatal(err)
			}
			if !jsonEqual(t, got, want) {
				t.Fatalf("bridge body for %s = %s, want the engine's encoding for that endpoint %s", key, got, want)
			}
		})
	}
}

func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatal(err)
	}
	return compact(x) == compact(y)
}

func TestForEndpointRefusesEndpointsOfOtherAdapters(t *testing.T) {
	bridge := NewAdapter(openaicompat.NewAdapter()).(*Adapter)
	for _, key := range []string{"anthropic.conversation.anthropic_messages.create", "openai.no.such.endpoint", ""} {
		if _, err := bridge.ForEndpoint(key); err == nil {
			t.Errorf("ForEndpoint(%q) error = nil, want an error", key)
		}
	}
	bound, err := bridge.ForEndpoint("openai.embedding.create")
	if err != nil {
		t.Fatal(err)
	}
	if _, isBridge := bound.(*Adapter); isBridge {
		t.Fatalf("ForEndpoint(openai.embedding.create) = bridge adapter, want the old adapter for a non-conversation endpoint")
	}
}

func TestBridgeHandsNonConversationResponsesToTheOldAdapterByOperation(t *testing.T) {
	embedding := []byte(`{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.25,0.5]}],"model":"text-embedding-3-small","usage":{"prompt_tokens":5,"total_tokens":5}}`)

	facts, handled, err := protocol.ReadResponseFactsFor(NewAdapter(openaicompat.NewAdapter()), "embedding.create", embedding, nil)
	if err != nil || !handled {
		t.Fatalf("unbound bridge facts for embedding.create: handled=%v err=%v", handled, err)
	}
	if !facts.Shallow || facts.Resource.OperationID != "embedding.create" || facts.Usage.InputTokens != 5 {
		t.Fatalf("facts = %+v, want a shallow embedding.create response with 5 input tokens", facts)
	}

	bound := bindTo(t, openaicompat.NewAdapter(), "openai.conversation.chat_completions.create")
	decoded, err := protocol.DecodeResponseFor(bound, "embedding.create", embedding, nil)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Embedding == nil || len(decoded.Embedding.Vectors) != 1 || len(decoded.Embedding.Vectors[0].Float) != 2 {
		t.Fatalf("embedding = %+v, want one 2-dimension vector", decoded.Embedding)
	}
	if decoded.Usage.InputTokens != 5 || decoded.Usage.ImageOutputCount != 0 {
		t.Fatalf("usage = %+v, want 5 input tokens and no output images", decoded.Usage)
	}

	chat, err := protocol.DecodeResponseFor(bound, "conversation.chat_completions.create", []byte(`{"id":"chatcmpl_1","object":"chat.completion","model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(chat.Choices) != 1 || chat.Embedding != nil {
		t.Fatalf("chat response = %+v, want one choice decoded by the engine", chat)
	}

	speech := &canonical.Response{Speech: &canonical.SpeechResult{Audio: []byte("RIFF"), MediaType: "audio/wav"}}
	speech.Resource.OperationID = "audio.speech"
	if got := bound.ResponseMediaType(speech); got != "audio/wav" {
		t.Fatalf("ResponseMediaType(speech) = %q, want audio/wav", got)
	}
	if got := bound.ResponseMediaType(chat); got != "" {
		t.Fatalf("ResponseMediaType(chat) = %q, want empty (JSON)", got)
	}
	if got := NewAdapter(anthropic.NewAdapter()).(*Adapter).ResponseMediaType(speech); got != "" {
		t.Fatalf("ResponseMediaType on an adapter without media types = %q, want empty", got)
	}
}

func TestUnboundBridgeRefusesEveryCodecCall(t *testing.T) {
	bridge := NewAdapter(anthropic.NewAdapter()).(*Adapter)
	body := []byte(`{"model":"claude","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)
	req, err := anthropic.NewAdapter().DecodeRequest(body, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp := &canonical.Response{Choices: []canonical.Choice{{Message: canonical.Message{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "ok"}}}}}, StopReason: canonical.StopReasonEnd}
	calls := map[string]func() error{
		"DecodeRequest": func() error { _, err := bridge.DecodeRequest(body, nil); return err },
		"EncodeRequest": func() error { _, err := bridge.EncodeRequest(req); return err },
		"DecodeResponse": func() error {
			_, err := bridge.DecodeResponse([]byte(`{"type":"message","content":[]}`), nil)
			return err
		},
		"EncodeResponse": func() error { _, err := bridge.EncodeResponse(resp); return err },
		"NewStreamDecoder": func() error {
			_, err := bridge.NewStreamDecoder().DecodeStreamEvent("message_stop", []byte(`{"type":"message_stop"}`))
			return err
		},
		"NewStreamEncoder": func() error {
			_, err := bridge.NewStreamEncoder().PrepareStreamEvents(&canonical.StreamEvent{Type: canonical.StreamEventDone})
			return err
		},
	}
	for name, call := range calls {
		err := call()
		if err == nil || !strings.Contains(err.Error(), "not bound to a catalog endpoint") {
			t.Errorf("unbound %s error = %v, want the unbound-endpoint error", name, err)
		}
	}
	var _ protocol.EndpointBinder = bridge
}
