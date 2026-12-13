// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/gemini"
	"github.com/CCH-HQ/llm-routing-core/protocol/openaicompat"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

const allowedToolsSchema = `{"type":"object","properties":{"title":{"type":"string"}}}`

func jsonEqualText(t *testing.T, got, want string) bool {
	t.Helper()
	var a, b any
	if json.Unmarshal([]byte(got), &a) != nil || json.Unmarshal([]byte(want), &b) != nil {
		return false
	}
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestAllowedToolSubsetCrossesTheBridge(t *testing.T) {
	const (
		responsesBody = `{"model":"gpt-4o","input":"Find a book about teapots.","tools":[` +
			`{"type":"function","name":"lookup_book","description":"d","parameters":` + allowedToolsSchema + `},` +
			`{"type":"function","name":"dim_lamp","description":"d","parameters":` + allowedToolsSchema + `},` +
			`{"type":"function","name":"brew_tea","description":"d","parameters":` + allowedToolsSchema + `}],` +
			`"tool_choice":{"type":"allowed_tools","mode":"required","tools":[{"type":"function","name":"lookup_book"},{"type":"function","name":"brew_tea"}]}}`
		chatBody = `{"model":"gpt-4o","messages":[{"role":"user","content":"Find a book about teapots."}],"tools":[` +
			`{"type":"function","function":{"name":"lookup_book","description":"d","parameters":` + allowedToolsSchema + `}},` +
			`{"type":"function","function":{"name":"dim_lamp","description":"d","parameters":` + allowedToolsSchema + `}},` +
			`{"type":"function","function":{"name":"brew_tea","description":"d","parameters":` + allowedToolsSchema + `}}],` +
			`"tool_choice":{"type":"allowed_tools","allowed_tools":{"mode":"required","tools":[{"type":"function","function":{"name":"lookup_book"}},{"type":"function","function":{"name":"brew_tea"}}]}}}`
		geminiBody = `{"contents":[{"role":"user","parts":[{"text":"Find a book about teapots."}]}],"tools":[{"functionDeclarations":[` +
			`{"name":"lookup_book","description":"d","parameters":` + allowedToolsSchema + `},` +
			`{"name":"dim_lamp","description":"d","parameters":` + allowedToolsSchema + `},` +
			`{"name":"brew_tea","description":"d","parameters":` + allowedToolsSchema + `}]}],` +
			`"toolConfig":{"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":["lookup_book","brew_tea"]}}}`
	)
	clients := []struct {
		name     string
		inner    protocol.Adapter
		endpoint string

		path, body string
	}{
		{"responses", openairesponses.NewAdapter(), "openai.conversation.responses.create", "/v1/responses", responsesBody},
		{"chat", openaicompat.NewAdapter(), "openai.conversation.chat_completions.create", "/v1/chat/completions", chatBody},
		{"gemini", gemini.NewAdapter(), "google.conversation.gemini_generate_content.create", "/v1beta/models/gemini-2.5-flash:generateContent", geminiBody},
	}
	targets := []struct {
		name     string
		inner    protocol.Adapter
		endpoint string
		model    string

		choice, want string
	}{
		{"responses", openairesponses.NewAdapter(), "openai.conversation.responses.create", "gpt-4o", "tool_choice",
			`{"type":"allowed_tools","mode":"required","tools":[{"type":"function","name":"lookup_book"},{"type":"function","name":"brew_tea"}]}`},
		{"chat", openaicompat.NewAdapter(), "openai.conversation.chat_completions.create", "gpt-4o", "tool_choice",
			`{"type":"allowed_tools","allowed_tools":{"mode":"required","tools":[{"type":"function","function":{"name":"lookup_book"}},{"type":"function","function":{"name":"brew_tea"}}]}}`},
		{"gemini", gemini.NewAdapter(), "google.conversation.gemini_generate_content.create", "gemini-2.5-flash", "toolConfig",
			`{"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":["lookup_book","brew_tea"]}}`},
	}
	for _, client := range clients {
		for _, target := range targets {
			t.Run(client.name+" to "+target.name, func(t *testing.T) {
				headers := http.Header{"X-Gateway-Request-Path": {client.path}, "Content-Type": {"application/json"}}
				req, err := bindTo(t, client.inner, client.endpoint).DecodeRequest([]byte(client.body), headers)
				if err != nil {
					t.Fatal(err)
				}
				want := &canonical.ToolChoice{Type: "required", AllowedTools: []string{"lookup_book", "brew_tea"}}
				if got := req.ToolChoice; got == nil || got.Type != want.Type || got.Name != "" || !slices.Equal(got.AllowedTools, want.AllowedTools) {
					t.Fatalf("ToolChoice = %+v, want %+v", got, want)
				}
				for ns, raw := range req.RawProviderOptions {
					if gjson.GetBytes(raw, "allowedTools").Exists() || gjson.GetBytes(raw, "allowedFunctionNames").Exists() {
						t.Fatalf("RawProviderOptions[%s] = %s still carries the subset", ns, raw)
					}
				}
				req.Model = target.model
				body, err := bindTo(t, target.inner, target.endpoint).EncodeRequest(req)
				if err != nil {
					t.Fatal(err)
				}
				if got := gjson.GetBytes(body, target.choice).Raw; !jsonEqualText(t, got, target.want) {
					t.Fatalf("%s = %s, want %s", target.choice, got, target.want)
				}
			})
		}
	}
}

func TestToolChoiceNamespaceClearedDoesNotLeakFromRawProviderOptions(t *testing.T) {
	const responsesBody = `{"model":"gpt-4o","input":"Run js.","tools":[` +
		`{"type":"namespace","name":"cua_repl","description":"CUA","tools":[{"type":"function","name":"js","description":"d","parameters":` + allowedToolsSchema + `}]},` +
		`{"type":"function","name":"exec_command","description":"d","parameters":` + allowedToolsSchema + `}],` +
		`"tool_choice":{"type":"function","name":"js","namespace":"cua_repl"}}`

	adapter := bindTo(t, openairesponses.NewAdapter(), "openai.conversation.responses.create")
	headers := http.Header{"X-Gateway-Request-Path": {"/v1/responses"}, "Content-Type": {"application/json"}}
	req, err := adapter.DecodeRequest([]byte(responsesBody), headers)
	if err != nil {
		t.Fatal(err)
	}
	if req.ToolChoice == nil || req.ToolChoice.Name != "js" || req.ToolChoice.Namespace != "cua_repl" {
		t.Fatalf("decoded ToolChoice = %+v, want {Name:js Namespace:cua_repl}", req.ToolChoice)
	}
	for ns, raw := range req.RawProviderOptions {
		if gjson.GetBytes(raw, "toolChoiceNamespace").Exists() {
			t.Fatalf("RawProviderOptions[%s] = %s still carries canonicalized toolChoiceNamespace", ns, raw)
		}
	}

	// Clearing ToolChoice.Namespace (or rewriting to a non-namespaced tool) must NOT re-emit a stale namespace.
	req.ToolChoice = &canonical.ToolChoice{Type: "tool", Name: "exec_command"}
	body, err := adapter.EncodeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if ns := gjson.GetBytes(body, "tool_choice.namespace"); ns.Exists() {
		t.Fatalf("encoded tool_choice leaked stale namespace: %s", gjson.GetBytes(body, "tool_choice").Raw)
	}
	if got := gjson.GetBytes(body, "tool_choice.name").String(); got != "exec_command" {
		t.Fatalf("encoded tool_choice = %s, want exec_command without namespace", gjson.GetBytes(body, "tool_choice").Raw)
	}
}
