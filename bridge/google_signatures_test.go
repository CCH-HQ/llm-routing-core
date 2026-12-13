// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/anthropic"
	"github.com/CCH-HQ/llm-routing-core/protocol/gemini"
	"github.com/CCH-HQ/llm-routing-core/protocol/geminiinteractions"
)

const generateContentKey = "google.conversation.gemini_generate_content.create"

var googleBridgeVersions = []struct{ name, generate, interactions, interactionsPath, generatePath string }{
	{"v1beta", generateContentKey, interactionsCreateKey, "/v1beta/interactions", "/v1beta/models/gemini-3-flash-preview:generateContent"},
	{"v1", generateContentKey + "~v1", interactionsCreateKey + "~v1", "/v1/interactions", "/v1/models/gemini-3-flash-preview:generateContent"},
}

func geminiBridgeFor(t *testing.T, endpoint string) protocol.Adapter {
	t.Helper()
	bridge, err := NewAdapter(gemini.NewAdapter()).(*Adapter).ForEndpoint(endpoint)
	require.NoError(t, err)
	return bridge
}

func interactionsBridgeFor(t *testing.T, endpoint string) protocol.Adapter {
	t.Helper()
	bridge, err := NewAdapter(geminiinteractions.NewAdapter()).(*Adapter).ForEndpoint(endpoint)
	require.NoError(t, err)
	return bridge
}

func decodeWith(t *testing.T, bridge protocol.Adapter, path, body string) *canonical.Request {
	t.Helper()
	req, err := bridge.DecodeRequest([]byte(body), http.Header{"X-Gateway-Request-Path": {path}, "Content-Type": {"application/json"}})
	require.NoError(t, err)
	return req
}

func TestBridgeCarriesInteractionsSignaturesToGenerateContent(t *testing.T) {
	body := `{"model":"gemini-3-flash-preview","input":[
		{"type":"user_input","content":[{"type":"text","text":"weather?"}]},
		{"type":"thought","summary":[{"type":"text","text":"check"}],"signature":"sig-1"},
		{"type":"thought","signature":"sig-2"},
		{"type":"function_call","id":"fc_1","name":"get_weather","arguments":{"city":"Paris"}},
		{"type":"user_input","content":[{"type":"function_result","call_id":"fc_1","name":"get_weather","result":"18 C"}]}
	]}`
	for _, v := range googleBridgeVersions {
		t.Run(v.name, func(t *testing.T) {
			req := decodeWith(t, interactionsBridgeFor(t, v.interactions), v.interactionsPath, body)
			req.Model = "gemini-3-flash-preview"
			out, err := geminiBridgeFor(t, v.generate).EncodeRequest(req)
			require.NoError(t, err)
			parts := gjson.GetBytes(out, "contents.1.parts").Array()
			require.Len(t, parts, 2, string(out))
			require.Equal(t, "sig-1", parts[0].Get("thoughtSignature").String(), string(out))
			require.Equal(t, "get_weather", parts[1].Get("functionCall.name").String())
			require.Equal(t, "sig-2", parts[1].Get("thoughtSignature").String(), string(out))
		})
	}
}

func TestBridgeCarriesGenerateContentSignaturesToInteractions(t *testing.T) {
	body := `{"contents":[
		{"role":"user","parts":[{"text":"weather?"}]},
		{"role":"model","parts":[{"text":"Plan.","thought":true,"thoughtSignature":"sig-thought"},{"functionCall":{"name":"get_weather","args":{"city":"Paris"}},"thoughtSignature":"sig-call"}]},
		{"role":"user","parts":[{"functionResponse":{"name":"get_weather","response":{"temp":18}}}]}
	]}`
	for _, v := range googleBridgeVersions {
		t.Run(v.name, func(t *testing.T) {
			req := decodeWith(t, geminiBridgeFor(t, v.generate), v.generatePath, body)
			var call *canonical.ToolCall
			for _, m := range req.Messages {
				for _, b := range m.Content {
					if b.ToolCall != nil {
						call = b.ToolCall
					}
				}
			}
			require.NotNil(t, call)
			require.Equal(t, "sig-call", call.Signature, "the old Canonical keeps the function call signature")
			out, err := interactionsBridgeFor(t, v.interactions).EncodeRequest(req)
			require.NoError(t, err)
			var got []string
			for _, s := range gjson.GetBytes(out, "input").Array() {
				got = append(got, s.Get("type").String()+":"+s.Get("signature").String())
			}
			require.Equal(t, []string{"user_input:", "thought:sig-thought", "thought:sig-call", "function_call:", "function_result:"}, got, string(out))
		})
	}
}

func TestBridgeMissingSignaturesToInteractionsAudited(t *testing.T) {
	body := `{"model":"gemini-3-flash-preview","max_tokens":256,"messages":[
		{"role":"user","content":"weather?"},
		{"role":"assistant","content":[{"type":"thinking","thinking":"Use the tool.","signature":"anthropic-sig"},{"type":"tool_use","id":"tu_1","name":"get_weather","input":{"city":"Paris"}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_1","content":"18 C"}]}
	]}`
	messages, err := NewAdapter(anthropic.NewAdapter()).(*Adapter).ForEndpoint("anthropic.conversation.anthropic_messages.create")
	require.NoError(t, err)
	audited := func(target protocol.Adapter) (gjson.Result, []canonical.FieldAuditEntry) {
		req := decodeWith(t, messages, "/v1/messages", body)
		req.GeminiThoughtSignatures = GeminiThoughtSignaturesLossWarning
		before := len(req.FieldAudit)
		out, err := target.EncodeRequest(req)
		require.NoError(t, err)
		var placeholders []canonical.FieldAuditEntry
		for _, a := range req.FieldAudit[before:] {
			if a.Kind == canonical.FieldAuditKindThoughtSignaturePlaceholder {
				placeholders = append(placeholders, a)
			}
		}
		return gjson.ParseBytes(out), placeholders
	}
	for _, v := range googleBridgeVersions {
		t.Run(v.name, func(t *testing.T) {
			interactions, interactionsAudit := audited(interactionsBridgeFor(t, v.interactions))
			steps := interactions.Get("input").Array()
			require.Len(t, steps, 4, interactions.Raw)
			require.Equal(t, "thought", steps[1].Get("type").String())
			require.Equal(t, "skip_thought_signature_validator", steps[1].Get("signature").String())
			require.NotContains(t, interactions.Raw, "anthropic-sig")
			require.Len(t, interactionsAudit, 1)
			require.Equal(t, "input[].signature", interactionsAudit[0].WirePath)

			generate, generateAudit := audited(geminiBridgeFor(t, v.generate))
			require.Equal(t, "skip_thought_signature_validator", generate.Get("contents.1.parts.1.thoughtSignature").String(), generate.Raw)
			require.NotContains(t, generate.Raw, "anthropic-sig")
			require.Len(t, generateAudit, 1)
			require.Equal(t, generateAudit[0].Reason, interactionsAudit[0].Reason, "both formats audit the same tools")
		})
	}
}
