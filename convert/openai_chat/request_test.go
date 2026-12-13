// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat_test

import (
	"encoding/json"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/docrules"
	openaichat "github.com/CCH-HQ/llm-routing-core/convert/openai_chat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const chatRequest = `{
  "model": "gpt-4o",
  "messages": [
    {"role": "system", "content": "be brief"},
    {"role": "user", "content": [{"type": "text", "text": "look"}, {"type": "image_url", "image_url": {"url": "data:image/png;base64,AAAA", "detail": "low"}}]},
    {"role": "assistant", "content": null, "tool_calls": [{"id": "call_1", "type": "function", "function": {"name": "Read", "arguments": "{\"path\":\"a.go\"}"}}]},
    {"role": "tool", "tool_call_id": "call_1", "content": "package a"},
    {"role": "user", "content": "go on"}
  ],
  "tools": [{"type": "function", "function": {"name": "Read", "description": "read a file", "parameters": {"type": "object", "properties": {"path": {"type": "string"}}}}}],
  "tool_choice": {"type": "function", "function": {"name": "Read"}},
  "response_format": {"type": "json_schema", "json_schema": {"name": "out", "schema": {"type": "object"}, "strict": true}},
  "temperature": 0.2,
  "max_tokens": 100,
  "stop": ["END"]
}`

func TestChatRequestRoundTrip(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{Model: "gpt-4o", ClientCodec: "openai_chat"}
	req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(chatRequest)})
	if err != nil {
		t.Fatal(err)
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("canonical request invalid: %v", err)
	}
	w, warnings, err := codec.EncodeRequest(call, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings: %+v", warnings)
	}
	in, out := gjson.Parse(chatRequest), gjson.ParseBytes(w.Body)
	for _, p := range []string{"messages", "tools", "tool_choice", "temperature", "max_tokens", "stop", "response_format"} {
		if !jsonEqual(t, in.Get(p).Raw, out.Get(p).Raw) {
			t.Fatalf("%s differs:\n in %s\nout %s", p, in.Get(p).Raw, out.Get(p).Raw)
		}
	}
}

func TestChatRequestReasoningModel(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	body := `{"model":"o3","messages":[{"role":"system","content":"s"},{"role":"user","content":"u"}],"temperature":0.5,"max_tokens":10,"reasoning_effort":"high"}`
	call := structure.Call{Model: "o3", ClientCodec: "openai_chat"}
	req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	w, warnings, err := codec.EncodeRequest(call, req)
	if err != nil {
		t.Fatal(err)
	}
	out := gjson.ParseBytes(w.Body)
	if out.Get("messages.0.role").String() != "developer" {
		t.Fatalf("reasoning models take the system prompt as developer: %s", w.Body)
	}
	if out.Get("temperature").Exists() || out.Get("max_tokens").Exists() || out.Get("max_completion_tokens").Int() != 10 {
		t.Fatalf("reasoning model sampling: %s", w.Body)
	}
	if out.Get("reasoning_effort").String() != "high" {
		t.Fatalf("reasoning_effort: %s", w.Body)
	}
	if len(warnings) == 0 {
		t.Fatal("dropping temperature must warn")
	}
}

func TestChatParallelToolCallsAndXAIReasoningContent(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"false", "true"} {
		body := `{"model":"gpt-4o","messages":[{"role":"user","content":"weather in Oslo?"}],"parallel_tool_calls":` + flag + `}`
		call := structure.Call{Model: "gpt-4o", Endpoint: "openai.conversation.chat_completions.create", ClientCodec: "openai_chat"}
		req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(body)})
		if err != nil {
			t.Fatal(err)
		}
		if got := gjson.GetBytes(req.Language.ProviderOptions["openai"], "parallelToolCalls").Raw; got != flag {
			t.Fatalf("providerOptions.openai.parallelToolCalls = %s, want %s", got, flag)
		}
		w, warnings, err := codec.EncodeRequest(call, req)
		if err != nil {
			t.Fatal(err)
		}
		if gjson.GetBytes(w.Body, "parallel_tool_calls").Exists() {
			t.Fatalf("wire parallel_tool_calls must be omitted without tools; body=%s", w.Body)
		}
		foundAudit := false
		for _, warn := range warnings {
			if warn.Feature == structure.FeatureFieldAuditLossy && warn.Details == "$.parallel_tool_calls" {
				foundAudit = true
			}
		}
		if !foundAudit {
			t.Fatalf("expected lossy audit for $.parallel_tool_calls, got warnings=%+v", warnings)
		}
	}

	for _, flag := range []string{"false", "true"} {
		withTools := `{"model":"gpt-4o","messages":[{"role":"user","content":"book count"}],"parallel_tool_calls":` + flag + `,"tools":[{"type":"function","function":{"name":"count_books","parameters":{"type":"object","properties":{"shelf":{"type":"string"}}}}}]}`
		call := structure.Call{Model: "gpt-4o", Endpoint: "openai.conversation.chat_completions.create", ClientCodec: "openai_chat"}
		req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(withTools)})
		if err != nil {
			t.Fatal(err)
		}
		w, _, err := codec.EncodeRequest(call, req)
		if err != nil {
			t.Fatal(err)
		}
		if got := gjson.GetBytes(w.Body, "parallel_tool_calls").Raw; got != flag || !gjson.GetBytes(w.Body, "tools.0.function.name").Exists() {
			t.Fatalf("expected parallel_tool_calls=%s alongside tools: %s", flag, w.Body)
		}
	}

	// xAI Chat: reasoning_content + tool_calls without text uses "" instead of null; OpenAI keeps null.
	reasoningToolBody := `{"model":"grok-4","messages":[` +
		`{"role":"user","content":"teapot capacity?"},` +
		`{"role":"assistant","content":null,"reasoning_content":"Check teapot catalog.","tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup_teapot","arguments":"{\"size\":\"small\"}"}}]},` +
		`{"role":"tool","tool_call_id":"call_1","content":"450 ml"}` +
		`]}`
	decoded, _, err := codec.DecodeRequest(structure.Call{Model: "grok-4", Endpoint: "xai.conversation.chat_completions.create", ClientCodec: "openai_chat"}, &structure.Wire{Body: []byte(reasoningToolBody)})
	if err != nil {
		t.Fatal(err)
	}
	xaiWire, _, err := codec.EncodeRequest(structure.Call{Model: "grok-4", Endpoint: "xai.conversation.chat_completions.create", ClientCodec: "openai_chat"}, decoded)
	if err != nil {
		t.Fatal(err)
	}
	if c := gjson.GetBytes(xaiWire.Body, "messages.1.content"); c.Type != gjson.String || c.Str != "" {
		t.Fatalf("xai assistant content = %s (%v), want empty string; body=%s", c.Raw, c.Type, xaiWire.Body)
	}
	if r := gjson.GetBytes(xaiWire.Body, "messages.1.reasoning_content").String(); r != "Check teapot catalog." {
		t.Fatalf("xai assistant reasoning_content = %q", r)
	}
	openaiWire, _, err := codec.EncodeRequest(structure.Call{Model: "gpt-4o", Endpoint: "openai.conversation.chat_completions.create", ClientCodec: "openai_chat"}, decoded)
	if err != nil {
		t.Fatal(err)
	}
	if c := gjson.GetBytes(openaiWire.Body, "messages.1.content"); c.Type != gjson.Null {
		t.Fatalf("openai assistant content = %s (%v), want null; body=%s", c.Raw, c.Type, openaiWire.Body)
	}
}

func jsonEqual(t *testing.T, a, b string) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal([]byte(a), &x); err != nil {
		t.Fatalf("%s: %v", a, err)
	}
	if err := json.Unmarshal([]byte(b), &y); err != nil {
		return false
	}
	xa, _ := json.Marshal(x)
	ya, _ := json.Marshal(y)
	return string(xa) == string(ya)
}

func TestChatDecodeKeepsResponseFormatStrict(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, strict string
		want         string
	}{
		{"false", `,"strict":false`, "false"},
		{"true", `,"strict":true`, "true"},
		{"absent", ``, ""},
		{"null", `,"strict":null`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"model":"gpt-4o","messages":[{"role":"user","content":"Give me the card."}],"response_format":{"type":"json_schema","json_schema":{"name":"book_card"` + tc.strict + `,"schema":{"type":"object"}}}}`
			req, _, err := codec.DecodeRequest(structure.Call{Model: "gpt-4o", ClientCodec: "openai_chat"}, &structure.Wire{Body: []byte(body)})
			if err != nil {
				t.Fatal(err)
			}
			got := gjson.GetBytes(req.Language.ProviderOptions["openai"], "strictJsonSchema").Raw
			if got != tc.want {
				t.Fatalf("providerOptions.openai.strictJsonSchema = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestChatParallelToolCallsAndHostedOnlyToolsFromResponses(t *testing.T) {
	eng := convert.NewDefault()
	respCodec, err := eng.Codec("openai_responses")
	if err != nil {
		t.Fatal(err)
	}
	chatCodec, err := eng.Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name             string
		responsesBody    string
		wantTools        bool
		wantPTC          string
		wantToolChoice   string
		wantWebSearchOpt bool
	}{
		{
			name:          "no tools with parallel_tool_calls true and tool_choice auto",
			responsesBody: `{"model":"gpt-5","input":[{"role":"user","content":"hi"}],"tool_choice":"auto","parallel_tool_calls":true}`,
		},
		{
			name:          "no tools with parallel_tool_calls false",
			responsesBody: `{"model":"gpt-5","input":[{"role":"user","content":"hi"}],"tool_choice":"auto","parallel_tool_calls":false}`,
		},
		{
			name:          "empty tools array with parallel_tool_calls false",
			responsesBody: `{"model":"gpt-5","input":[{"role":"user","content":"hi"}],"tools":[],"parallel_tool_calls":false}`,
		},
		{
			name:             "web_search only with parallel_tool_calls true and tool_choice auto",
			responsesBody:    `{"model":"gpt-5","input":[{"role":"user","content":"news"}],"tools":[{"type":"web_search","search_context_size":"low"}],"tool_choice":"auto","parallel_tool_calls":true}`,
			wantWebSearchOpt: true,
		},
		{
			name:          "non-function hosted tools only (apply_patch, code_interpreter) omits empty tools, tool_choice, parallel_tool_calls",
			responsesBody: `{"model":"gpt-5","input":[{"role":"user","content":"edit"}],"tools":[{"type":"apply_patch"},{"type":"code_interpreter","container":{"type":"auto"}}],"tool_choice":"auto","parallel_tool_calls":true}`,
		},
		{
			name:           "function tool retains tools, tool_choice, and parallel_tool_calls false",
			responsesBody:  `{"model":"gpt-5","input":[{"role":"user","content":"weather"}],"tools":[{"type":"function","name":"get_weather","parameters":{"type":"object","properties":{"city":{"type":"string"}}}}],"tool_choice":"auto","parallel_tool_calls":false}`,
			wantTools:      true,
			wantPTC:        "false",
			wantToolChoice: `"auto"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, _, err := respCodec.DecodeRequest(structure.Call{
				Model:       "gpt-5",
				Endpoint:    docrules.OpenAIResponses,
				ClientCodec: "openai_responses",
			}, &structure.Wire{Body: []byte(tc.responsesBody)})
			if err != nil {
				t.Fatalf("DecodeRequest: %v", err)
			}
			w, _, err := chatCodec.EncodeRequest(structure.Call{
				Model:       "gpt-4o",
				Endpoint:    docrules.OpenAIChat,
				ClientCodec: "openai_responses",
				WriteModel:  true,
			}, req)
			if err != nil {
				t.Fatalf("EncodeRequest: %v", err)
			}
			out := gjson.ParseBytes(w.Body)
			if got := out.Get("tools").Exists(); got != tc.wantTools {
				t.Fatalf("tools exists = %v, want %v; body=%s", got, tc.wantTools, w.Body)
			}
			if got := out.Get("parallel_tool_calls").Raw; got != tc.wantPTC {
				t.Fatalf("parallel_tool_calls = %q, want %q; body=%s", got, tc.wantPTC, w.Body)
			}
			if got := out.Get("tool_choice").Raw; got != tc.wantToolChoice {
				t.Fatalf("tool_choice = %q, want %q; body=%s", got, tc.wantToolChoice, w.Body)
			}
			if got := out.Get("web_search_options").Exists(); got != tc.wantWebSearchOpt {
				t.Fatalf("web_search_options exists = %v, want %v; body=%s", got, tc.wantWebSearchOpt, w.Body)
			}
			if vs := docrules.CheckBody(docrules.OpenAIChat, "", w.Header, w.Body); len(vs) > 0 {
				t.Fatalf("docrules violations: %v\nbody=%s", docrules.Join(vs), w.Body)
			}
		})
	}
}

func TestFitsEndpointChatParallelToolCallsAndEmptyTools(t *testing.T) {
	endpoints := []string{
		docrules.OpenAIChat,
		docrules.XAIChat,
		"azure.conversation.chat_completions.create",
		docrules.InfiniAIChat,
		docrules.QianfanChat,
	}
	for _, ep := range endpoints {
		t.Run(ep, func(t *testing.T) {
			if openaichat.FitsEndpoint(ep, []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"parallel_tool_calls":true}`)) {
				t.Fatalf("%s: FitsEndpoint must reject parallel_tool_calls without tools", ep)
			}
			if openaichat.FitsEndpoint(ep, []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"parallel_tool_calls":false,"tools":[]}`)) {
				t.Fatalf("%s: FitsEndpoint must reject parallel_tool_calls with empty tools", ep)
			}
			if openaichat.FitsEndpoint(ep, []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"tools":[]}`)) {
				t.Fatalf("%s: FitsEndpoint must reject empty tools array", ep)
			}
			if openaichat.FitsEndpoint(ep, []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"tool_choice":"auto"}`)) {
				t.Fatalf("%s: FitsEndpoint must reject orphan tool_choice without tools", ep)
			}
			if !openaichat.FitsEndpoint(ep, []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"parallel_tool_calls":null}`)) {
				t.Fatalf("%s: FitsEndpoint should allow null parallel_tool_calls without tools", ep)
			}
			if !openaichat.FitsEndpoint(ep, []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}],"parallel_tool_calls":false}`)) {
				t.Fatalf("%s: FitsEndpoint should allow parallel_tool_calls with non-empty tools", ep)
			}
		})
	}
}
