// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const messagesRequest = `{
  "model": "claude-sonnet-4-5",
  "max_tokens": 32000,
  "thinking": {"type": "enabled", "budget_tokens": 8000},
  "system": [{"type": "text", "text": "You are Claude Code."}, {"type": "text", "text": "Project rules", "cache_control": {"type": "ephemeral"}}],
  "messages": [
    {"role": "user", "content": [{"type": "text", "text": "read a.go"}]},
    {"role": "assistant", "content": [
      {"type": "thinking", "thinking": "need the file", "signature": "sig-1"},
      {"type": "tool_use", "id": "toolu_1", "name": "Read", "input": {"file_path": "a.go"}}
    ]},
    {"role": "user", "content": [
      {"type": "tool_result", "tool_use_id": "toolu_1", "content": "package a"},
      {"type": "text", "text": "now explain", "cache_control": {"type": "ephemeral"}}
    ]}
  ],
  "tools": [
    {"name": "Read", "description": "read a file", "input_schema": {"type": "object", "properties": {"file_path": {"type": "string"}}, "required": ["file_path"]}},
    {"type": "web_search_20250305", "name": "web_search", "max_uses": 5}
  ],
  "tool_choice": {"type": "auto"}
}`

func TestMessagesRequestRoundTrip(t *testing.T) {
	codec, err := convert.NewDefault().Codec("anthropic_messages")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{Model: "claude-sonnet-4-5", ClientCodec: "anthropic_messages"}
	req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(messagesRequest)})
	if err != nil {
		t.Fatal(err)
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("canonical request invalid: %v", err)
	}
	if got := *req.Language.MaxOutputTokens; got != 24000 {
		t.Fatalf("maxOutputTokens excludes the thinking budget: got %d", got)
	}
	w, warnings, err := codec.EncodeRequest(call, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings: %+v", warnings)
	}
	in, out := gjson.Parse(messagesRequest), gjson.ParseBytes(w.Body)
	for _, p := range []string{"system", "messages", "tools", "tool_choice", "thinking", "max_tokens"} {
		if !jsonEqual(t, in.Get(p).Raw, out.Get(p).Raw) {
			t.Fatalf("%s differs:\n in %s\nout %s", p, in.Get(p).Raw, out.Get(p).Raw)
		}
	}
}

func TestMessagesRequestFromChatClient(t *testing.T) {
	e := convert.NewDefault()
	chat, err := e.Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	messages, err := e.Codec("anthropic_messages")
	if err != nil {
		t.Fatal(err)
	}
	body := `{"model":"claude-sonnet-4-5","messages":[{"role":"system","content":"s"},{"role":"user","content":"u"},{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{\"a\":1}"}}]},{"role":"tool","tool_call_id":"c1","content":"r"}],"reasoning_effort":"medium","max_tokens":1000,"temperature":0.3}`
	call := structure.Call{Model: "claude-sonnet-4-5", ClientCodec: "openai_chat"}
	req, _, err := chat.DecodeRequest(call, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	w, warnings, err := messages.EncodeRequest(call, req)
	if err != nil {
		t.Fatal(err)
	}
	out := gjson.ParseBytes(w.Body)
	if out.Get("system.0.text").String() != "s" || out.Get("messages.#").Int() != 3 {
		t.Fatalf("messages: %s", w.Body)
	}
	if out.Get("messages.2.content.0.type").String() != "tool_result" || out.Get("messages.1.content.0.input.a").Int() != 1 {
		t.Fatalf("tool turn: %s", w.Body)
	}

	if out.Get("thinking.type").String() != "enabled" || out.Get("thinking.budget_tokens").Int() != 19200 || out.Get("max_tokens").Int() != 20200 {
		t.Fatalf("thinking: %s", w.Body)
	}
	if out.Get("temperature").Exists() || len(warnings) == 0 {
		t.Fatalf("temperature must be dropped with thinking: %s %+v", w.Body, warnings)
	}
}

func TestDecodePromptKeepsSystemMessagesInPlaceAndWarnsOnUncarriedBlocks(t *testing.T) {
	codec, err := convert.NewDefault().Codec("anthropic_messages")
	if err != nil {
		t.Fatal(err)
	}
	body := `{"model":"claude-sonnet-4-5","max_tokens":64,"system":"top",
	  "messages":[
	    {"role":"user","content":[{"type":"text","text":"u1"},{"type":"future_block","value":1}]},
	    {"role":"system","content":"mid string"},
	    {"role":"system","clear_at":"next_user_message","content":[
	      {"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"q","input_schema":{"type":"object"}}}},
	      {"type":"tool_removal","tool":{"type":"tool_reference","name":"t"}},
	      {"type":"text","text":"mid block","cache_control":{"type":"ephemeral"}}]},
	    {"role":"system","content":[]},
	    {"role":"system","content":[],"output_config":{"effort":"low"}},
	    {"role":"assistant","content":[{"type":"mcp_tool_listing","server_name":"s","tools":[]},{"type":"text","text":"a1"}]},
	    {"role":"assistant","content":[{"type":"mcp_tool_listing","server_name":"s","tools":[]}]},
	    {"role":"user","content":"u2"}
	  ]}`
	call := structure.Call{Model: "claude-sonnet-4-5", ClientCodec: "anthropic_messages"}
	req, warnings, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("canonical request invalid: %v", err)
	}
	var got []string
	for _, m := range req.Language.Prompt {
		entry := string(m.Role)
		if m.System != "" {
			entry += ":" + m.System
		}
		got = append(got, entry)
	}
	want := []string{"system:top", "user", "system:mid string", "system:mid block", "system", "assistant", "user"}
	if len(got) != len(want) {
		t.Fatalf("prompt = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("prompt = %v, want %v", got, want)
		}
	}
	midBlock := `{"cacheControl":{"type":"ephemeral"},"toolChanges":[{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"q","input_schema":{"type":"object"}}},"beforeText":true},{"type":"tool_removal","toolName":"t","beforeText":true}],"clearAt":"next_user_message"}`
	if po := string(req.Language.Prompt[3].ProviderOptions["anthropic"]); !jsonEqual(t, midBlock, po) {
		t.Fatalf("mid-conversation system providerOptions.anthropic = %s, want %s", po, midBlock)
	}
	if po := string(req.Language.Prompt[4].ProviderOptions["anthropic"]); !jsonEqual(t, `{"effort":"low"}`, po) {
		t.Fatalf("effort-only system providerOptions.anthropic = %s, want {\"effort\":\"low\"}", po)
	}
	var features []string
	tolerated := 0
	for _, w := range warnings {

		if w.Feature == structure.FeatureDecodeTolerated {
			if w.Message != structure.TolerateDropped {
				t.Fatalf("tolerated warning = %+v, want %s", w, structure.TolerateDropped)
			}
			tolerated++
			continue
		}
		if w.Type != "unsupported" {
			t.Fatalf("warning = %+v, want type unsupported", w)
		}
		features = append(features, w.Feature)
	}
	wantFeatures := []string{
		"messages[].content[].future_block",
		"messages[].content[].mcp_tool_listing", "messages[].content[].mcp_tool_listing",
	}
	if len(features) != len(wantFeatures) || tolerated != len(wantFeatures) {
		t.Fatalf("warnings = %v (tolerated %d), want %v", features, tolerated, wantFeatures)
	}
	for i := range wantFeatures {
		if features[i] != wantFeatures[i] {
			t.Fatalf("warnings = %v, want %v", features, wantFeatures)
		}
	}
}

func TestMidConversationSystemMessagesRoundTrip(t *testing.T) {
	codec, err := convert.NewDefault().Codec("anthropic_messages")
	if err != nil {
		t.Fatal(err)
	}
	body := `{"model":"claude-sonnet-4-5","max_tokens":64,
	  "system":[{"type":"text","text":"top"}],
	  "messages":[
	    {"role":"user","content":[{"type":"text","text":"u1"}]},
	    {"role":"system","content":[{"type":"text","text":"tools changed"},{"type":"tool_addition","tool":{"type":"tool_reference","name":"lookup"}},{"type":"tool_removal","tool":{"type":"tool_reference","name":"weather"}}]},
	    {"role":"assistant","content":[{"type":"text","text":"a1"}]},
	    {"role":"user","content":[{"type":"text","text":"u2"}]},
	    {"role":"system","clear_at":"next_user_message","content":[{"type":"text","text":"one line","cache_control":{"type":"ephemeral"}}]},
	    {"role":"system","content":[],"output_config":{"effort":"low"}}
	  ]}`
	call := structure.Call{Model: "claude-sonnet-4-5", ClientCodec: "anthropic_messages"}
	req, warnings, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("decode warnings: %+v", warnings)
	}
	w, warnings, err := codec.EncodeRequest(call, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("encode warnings: %+v", warnings)
	}
	in, out := gjson.Parse(body), gjson.ParseBytes(w.Body)
	for _, p := range []string{"system", "messages"} {
		if !jsonEqual(t, in.Get(p).Raw, out.Get(p).Raw) {
			t.Fatalf("%s differs:\n in %s\nout %s", p, in.Get(p).Raw, out.Get(p).Raw)
		}
	}
	wantBeta := "mid-conversation-system-2026-04-07,mid-conversation-tool-changes-2026-07-01,mid-conversation-system-clear-at-2026-08-21,mid-conversation-output-config-2026-07-01"
	if got := w.Header.Get("anthropic-beta"); got != wantBeta {
		t.Fatalf("anthropic-beta = %q, want %q", got, wantBeta)
	}
}

func TestToolResultContentRoundTrip(t *testing.T) {
	codec, err := convert.NewDefault().Codec("anthropic_messages")
	if err != nil {
		t.Fatal(err)
	}
	content := `[{"type":"text","text":"map"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}},` +
		`{"type":"image","source":{"type":"url","url":"https://example.com/m.png"}},` +
		`{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"BBBB"}},` +
		`{"type":"document","source":{"type":"url","url":"https://example.com/r.pdf"}},` +
		`{"type":"tool_reference","tool_name":"lookup"}]`
	body := `{"model":"claude-sonnet-4-5","max_tokens":64,"messages":[` +
		`{"role":"user","content":[{"type":"text","text":"q"}]},` +
		`{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"map","input":{}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":` + content + `}]}]}`
	call := structure.Call{Model: "claude-sonnet-4-5", ClientCodec: "anthropic_messages"}
	req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(body)})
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
	if got := gjson.GetBytes(w.Body, "messages.2.content.0.content").Raw; !jsonEqual(t, content, got) {
		t.Fatalf("tool result content differs:\n in %s\nout %s", content, got)
	}
	if got := w.Header.Get("anthropic-beta"); got != "pdfs-2024-09-25" {
		t.Fatalf("anthropic-beta = %q, want pdfs-2024-09-25", got)
	}
}

func TestInitialSystemMessageOptions(t *testing.T) {
	e := convert.NewDefault()
	chat, err := e.Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	messages, err := e.Codec("anthropic_messages")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{Model: "claude-sonnet-4-5", ClientCodec: "openai_chat"}
	req, _, err := chat.DecodeRequest(call, &structure.Wire{Body: []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"system","content":"s"},{"role":"user","content":"u"}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	req.Language.Prompt[0].ProviderOptions = map[string]json.RawMessage{"anthropic": json.RawMessage(`{"clearAt":"next_user_message","toolChanges":[{"type":"tool_addition","toolName":"f"}]}`)}
	w, warnings, err := messages.EncodeRequest(call, req)
	if err != nil {
		t.Fatal(err)
	}
	out := gjson.ParseBytes(w.Body)
	if out.Get("system").Raw != `[{"type":"text","text":"s"}]` || out.Get("messages.#").Int() != 1 {
		t.Fatalf("body: %s", w.Body)
	}
	if len(warnings) != 2 {
		t.Fatalf("warnings = %+v, want the tool change and the clearAt warnings", warnings)
	}
	req.Language.Prompt[0].ProviderOptions = map[string]json.RawMessage{"anthropic": json.RawMessage(`{"effort":"extreme"}`)}
	if _, _, err := messages.EncodeRequest(call, req); err == nil {
		t.Fatal("an effort outside the AI SDK enum encoded")
	}
}

func TestToolResultIsErrorFollowsOutputType(t *testing.T) {
	codec, err := convert.NewDefault().Codec("anthropic_messages")
	if err != nil {
		t.Fatal(err)
	}
	options := `{"prompt":[` +
		`{"role":"user","content":[{"type":"text","text":"q"}]},` +
		`{"role":"assistant","content":[{"type":"tool-call","toolCallId":"c1","toolName":"f","input":{}},{"type":"tool-call","toolCallId":"c2","toolName":"f","input":{}}]},` +
		`{"role":"tool","content":[` +
		`{"type":"tool-result","toolCallId":"c1","toolName":"f","output":{"type":"execution-denied","reason":"User declined."}},` +
		`{"type":"tool-result","toolCallId":"c2","toolName":"f","output":{"type":"error-text","value":"boom"}}]}]}`
	req, err := composite.DecodeRequest(composite.KindLanguage, "claude-sonnet-4-5", []byte(options))
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{Model: "claude-sonnet-4-5", Endpoint: "anthropic.conversation.anthropic_messages.create", ClientCodec: "anthropic_messages"}
	w, _, err := codec.EncodeRequest(call, req)
	if err != nil {
		t.Fatal(err)
	}
	denied := gjson.GetBytes(w.Body, "messages.2.content.0")
	if denied.Get("content").String() != "User declined." || denied.Get("is_error").Exists() {
		t.Fatalf("execution-denied tool result = %s, want the reason without is_error", denied.Raw)
	}
	if failed := gjson.GetBytes(w.Body, "messages.2.content.1"); !failed.Get("is_error").Bool() {
		t.Fatalf("error-text tool result = %s, want is_error", failed.Raw)
	}
}

func TestApplyMaxTokensRespectsThinkingBudgetAndModelCap(t *testing.T) {
	codec, err := convert.NewDefault().Codec("anthropic_messages")
	if err != nil {
		t.Fatal(err)
	}
	// claude-sonnet-4-5 has maxOutputTokens=64000. Set a thinking budget of 64000 and maxOutputTokens=4096:
	// the cap clamps max_tokens to 64000, and the post-cap invariant guard must shrink thinking.budget_tokens
	// to 63999 so max_tokens > thinking.budget_tokens always holds.
	body := `{"model":"claude-sonnet-4-5","max_tokens":70000,"thinking":{"type":"enabled","budget_tokens":64000},"messages":[{"role":"user","content":"hi"}]}`
	call := structure.Call{Model: "claude-sonnet-4-5", Endpoint: "anthropic.conversation.anthropic_messages.create", ClientCodec: "anthropic_messages"}
	req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	want := int64(4096)
	req.Language.MaxOutputTokens = &want
	w, warnings, err := codec.EncodeRequest(call, req)
	if err != nil {
		t.Fatal(err)
	}
	out := gjson.ParseBytes(w.Body)
	maxTokens := out.Get("max_tokens").Int()
	budget := out.Get("thinking.budget_tokens").Int()
	if maxTokens != 64000 {
		t.Fatalf("max_tokens = %d, want 64000 (model cap); body=%s", maxTokens, w.Body)
	}
	if budget != 63999 || maxTokens <= budget {
		t.Fatalf("thinking.budget_tokens = %d, max_tokens = %d, want budget < max_tokens (63999); body=%s", budget, maxTokens, w.Body)
	}
	if len(warnings) == 0 {
		t.Fatalf("expected compatibility warning when adjusting thinking.budget_tokens; body=%s", w.Body)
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

func TestStructuredOutputBetaRequiresStrictTool(t *testing.T) {
	codec, err := convert.NewDefault().Codec("anthropic_messages")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{Model: "claude-sonnet-4-5", Endpoint: "anthropic.conversation.anthropic_messages.create"}
	for _, tc := range []struct {
		strict string
		want   bool
	}{{"", false}, {`"strict":false,`, false}, {`"strict":true,`, true}} {
		req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(`{
			"messages":[{"role":"user","content":"hello"}],
			"tools":[{` + tc.strict + `"name":"lookup","input_schema":{"type":"object","properties":{}}}]
		}`)})
		if err != nil {
			t.Fatal(err)
		}
		wire, _, err := codec.EncodeRequest(call, req)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(wire.Header.Get("Anthropic-Beta"), "structured-outputs-2025-11-13"); got != tc.want {
			t.Errorf("strict=%q: structured output beta present=%v, want %v (headers=%v)", tc.strict, got, tc.want, wire.Header)
		}
	}
}
