// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"slices"
	"testing"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

func TestReadsRequestOnDemand(t *testing.T) {
	registry := NewRegistry()
	const (
		messages  = "anthropic.conversation.anthropic_messages.create"
		chat      = "openai.conversation.chat_completions.create"
		responses = "openai.conversation.responses.create"
		gemini    = "google.conversation.gemini_generate_content.create"
	)
	cases := []struct {
		name, adapter, endpoint, body string
		want                          bool
	}{
		{"messages", "anthropic", messages, `{"model":"m","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`, true},
		{"xai_messages", "anthropic", "xai.conversation.anthropic_messages.create", `{"model":"grok-4","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`, true},
		{"chat", "openaicompat", chat, `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`, true},
		{"xai_chat", "openaicompat", "xai.conversation.chat_completions.create", `{"model":"grok-4","messages":[{"role":"user","content":"hi"}]}`, true},
		{"responses", "openairesponses", responses, `{"model":"gpt-5","input":"hi"}`, true},
		{"xai_responses", "openairesponses", "xai.conversation.responses.create", `{"model":"grok-4","input":"hi"}`, true},
		{"gemini", "gemini", gemini, `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, true},
		{"unknown_members", "anthropic", messages, `{"model":"m","max_tokens":8,"speed":"fast","messages":[]}`, true},
		{"case_variant_members", "anthropic", messages, `{"Model":5,"model":"m","max_tokens":8,"messages":[]}`, true},
		{"gemini_case_variant", "gemini", gemini, `{"Contents":5,"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, true},
		{"chat_prompt_without_video_fields", "openaicompat", chat, `{"model":"gpt-4o","prompt":"p","messages":[]}`, true},
		{"chat_input_without_embedding_fields", "openaicompat", chat, `{"model":"gpt-4o","input":"x","messages":[]}`, true},

		{"duplicate_top_level", "anthropic", messages, `{"model":5,"model":"m","max_tokens":8,"messages":[]}`, false},
		{"duplicate_nested", "anthropic", messages, `{"model":"m","max_tokens":8,"messages":[{"role":"user","content":[{"type":5,"type":"text","text":"x"}]}]}`, false},
		{"duplicate_object_merge", "anthropic", messages, `{"model":"m","max_tokens":8,"metadata":{"user_id":"u"},"metadata":{"x":"y"},"messages":[]}`, false},
		{"duplicate_chat_stream", "openaicompat", chat, `{"model":"gpt-4o","stream":"x","stream":true,"messages":[]}`, false},
		{"duplicate_responses_model", "openairesponses", responses, `{"model":5,"model":"gpt-4o","input":"hi"}`, false},
		{"duplicate_gemini_config", "gemini", gemini, `{"contents":[],"generationConfig":{"maxOutputTokens":"8","maxOutputTokens":8}}`, false},
		{"control_character_messages", "anthropic", messages, "{\"model\":\"m\",\"max_tokens\":8,\"messages\":[{\"role\":\"user\",\"content\":\"a\x01b\"}]}", false},
		{"control_character_chat", "openaicompat", chat, "{\"model\":\"m\",\"messages\":[{\"role\":\"user\",\"content\":\"a\tb\"}]}", false},
		{"control_character_responses", "openairesponses", responses, "{\"model\":\"m\",\"input\":\"a\nb\"}", false},
		{"control_character_gemini", "gemini", gemini, "{\"contents\":[{\"role\":\"user\",\"parts\":[{\"text\":\"a\x1fb\"}]}]}", false},
		{"not_json", "openairesponses", responses, `{"model":`, false},
		{"array", "openaicompat", chat, `[{"model":"gpt-4o"}]`, false},
		{"null", "gemini", gemini, `null`, false},
		{"string", "anthropic", messages, `"hi"`, false},
		{"empty", "openaicompat", chat, ``, false},
		{"xai_deferred_completion", "openaicompat", "xai.conversation.deferred_completion.get", ``, false},
		{"chat_embedding_body", "openaicompat", chat, `{"model":"text-embedding-3-small","input":"x","encoding_format":"float"}`, false},
		{"chat_embedding_dimensions", "openaicompat", chat, `{"model":"text-embedding-3-small","input":["x"],"dimensions":8}`, false},
		{"chat_video_body", "openaicompat", chat, `{"model":"sora-2","prompt":"a cat","duration_seconds":4}`, false},
		{"chat_video_resolution", "openaicompat", chat, `{"model":"sora-2","prompt":"a cat","resolution":"720p"}`, false},
		{"websocket", "openairesponses", "openai.conversation.responses.create~websocket", `{"model":"gpt-5","input":"hi"}`, false},
		{"non_conversation", "openaicompat", "openai.embedding.create", `{"model":"text-embedding-3-small","input":"x"}`, false},
		{"adapter_without_on_demand_reads", "google_gemini_live", gemini, `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			adapter, ok := registry.Get(tc.adapter)
			if !ok {
				t.Fatalf("no %s adapter", tc.adapter)
			}
			ep := catalog.MustEndpoint(tc.endpoint)
			bound, err := protocol.BindEndpoint(adapter, ep.Key)
			if err != nil {
				t.Fatalf("bind %s to %s: %v", tc.adapter, ep.Key, err)
			}
			if got := protocol.ReadsRequestOnDemand(ep, bound, []byte(tc.body)); got != tc.want {
				t.Fatalf("ReadsRequestOnDemand(%s, %s, %q) = %v, want %v", ep.Key, tc.adapter, tc.body, got, tc.want)
			}
		})
	}
	if protocol.ReadsRequestOnDemand(nil, mustAdapter(t, registry, "anthropic"), []byte(`{"model":"m"}`)) {
		t.Fatal("a request without an inbound endpoint is read on demand")
	}
}

func TestConversationAdaptersReadOnDemand(t *testing.T) {
	registry := NewRegistry()
	for _, ep := range catgen.Endpoints {
		if ep.EndpointType != catgen.EndpointTypeIDConversation || !ep.Eligibility.ClientInbound || catalog.TransportOf(&ep) == catalog.TransportWebSocket || ep.RequestBodyKind == catgen.EndpointRequestBodyKindNone {
			continue
		}
		adapter := mustAdapter(t, registry, catalog.AdapterFor(&ep))
		bound, err := protocol.BindEndpoint(adapter, ep.Key)
		if err != nil {
			t.Fatalf("bind %s: %v", ep.Key, err)
		}
		if _, ok := bound.(protocol.OnDemandRequestReader); !ok {
			t.Errorf("%s: inbound adapter %s does not read requests on demand", ep.Key, bound.Name())
		}
	}
}

var onDemandViewOptions = map[string]protocoltest.ViewCompareOptions{"gemini": {SemanticToolJSON: true}}

func TestPropertyOnDemandReadsFollowDecoderOnUncheckedShapes(t *testing.T) {
	registry := NewRegistry()
	readOnDemand, decodable := 0, 0
	rapid.Check(t, func(rt *rapid.T) {
		name, req := protocoltest.DrawConversationRequest(rt)
		adapter, ok := registry.Get(name)
		if !ok {
			rt.Fatalf("missing adapter %s", name)
		}
		body := protocoltest.ReplaceMemberValue(rt, "replace", req.Body)
		if !protocol.ReadsRequestOnDemand(protocoltest.ConversationEndpoint(name), adapter, body) {
			rt.Skip("the ingress decodes the request body")
		}
		readOnDemand++
		reader := adapter.(protocol.OnDemandRequestReader)
		members := reader.UnknownRequestMembers(body)
		view := reader.ReadRequestView(body, req.RequestHeaders())
		if view == nil {
			rt.Fatalf("%s: nil request view\nbody=%s", name, body)
		}
		decoded, err := adapter.DecodeRequest(body, req.RequestHeaders())
		if err != nil {
			return
		}
		decodable++
		if diff := protocoltest.CompareRequestView(adapter, body, req.RequestHeaders(), onDemandViewOptions[name]); diff != "" {
			rt.Fatal(diff)
		}
		var got, want []string
		for _, member := range members {
			got = append(got, jsonfacts.UnknownMemberFieldAudit(jsonfacts.UnknownFieldIdentity{}, member).WirePath)
		}
		for _, entry := range decoded.FieldAudit {
			if entry.Reason == "sdk_unknown" {
				want = append(want, entry.WirePath)
			}
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			rt.Fatalf("%s unknown members = %q, decoder sdk_unknown = %q\nbody=%s", name, got, want, body)
		}
	})
	t.Logf("%d bodies read on demand, %d of them decodable", readOnDemand, decodable)
	if readOnDemand == 0 || decodable == readOnDemand {
		t.Fatalf("read on demand %d, decodable %d: the property exercised no undecodable shape", readOnDemand, decodable)
	}
}

func mustAdapter(t *testing.T, registry *protocol.Registry, name string) protocol.Adapter {
	t.Helper()
	adapter, ok := registry.Get(name)
	if !ok {
		t.Fatalf("no %s adapter", name)
	}
	return adapter
}
