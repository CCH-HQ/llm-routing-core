// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat_test

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func assistantReasoningContent(t *testing.T, model, options string) gjson.Result {
	t.Helper()
	codec, err := convert.NewDefault().Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	req, err := composite.DecodeRequest(composite.KindLanguage, model, []byte(options))
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := codec.EncodeRequest(structure.Call{Model: model, Endpoint: "openai.conversation.chat_completions.create", ClientCodec: "openai_chat"}, req)
	if err != nil {
		t.Fatal(err)
	}
	if role := gjson.GetBytes(w.Body, "messages.1.role").String(); role != "assistant" {
		t.Fatalf("messages.1.role = %q, want assistant; body=%s", role, w.Body)
	}
	return gjson.GetBytes(w.Body, "messages.1.reasoning_content")
}

func assistantHistory(parts, fields string) string {
	return `{"prompt":[{"role":"user","content":[{"type":"text","text":"first"}]},` +
		`{"role":"assistant","content":[` + parts + `]},` +
		`{"role":"user","content":[{"type":"text","text":"second"}]}]` + fields + `}`
}

func TestAssistantReasoningWritesReasoningContent(t *testing.T) {
	options := assistantHistory(`{"type":"reasoning","text":"step one"},{"type":"reasoning","text":""},{"type":"reasoning","text":"step two"},{"type":"text","text":"answer"}`, "")
	if got := assistantReasoningContent(t, "kimi-k2", options); got.String() != "step one\nstep two" {
		t.Fatalf("reasoning_content = %s, want the reasoning parts joined", got.Raw)
	}
	if got := assistantReasoningContent(t, "kimi-k2", assistantHistory(`{"type":"text","text":"answer"}`, "")); got.Exists() {
		t.Fatalf("reasoning_content = %s, want none without reasoning", got.Raw)
	}
}

func TestDeepSeekV4AssistantHistoryCarriesBlankReasoningContent(t *testing.T) {
	answer := `{"type":"text","text":"answer"}`
	cases := []struct {
		name, model, fields string
		want                gjson.Result
	}{
		{"V4 reasoning", "deepseek-v4-pro", `,"reasoning":"low"`, gjson.Result{Type: gjson.String, Str: " "}},
		{"V4 ext reasoning effort", "deepseek-v4-flash", `,"ext":{"ReasoningConfig":{"effort":"low"}}`, gjson.Result{Type: gjson.String, Str: " "}},
		{"ext thinking mode", "deepseek-v4-pro", `,"ext":{"ReasoningConfig":{"mode":"enabled","budgetTokens":1024}}`, gjson.Result{Type: gjson.String, Str: " "}},
		{"thinking disabled", "deepseek-v4-pro", `,"ext":{"ReasoningConfig":{"mode":"disabled"}}`, gjson.Result{}},
		{"reasoning none", "deepseek-v4-pro", `,"reasoning":"none"`, gjson.Result{}},
		{"no reasoning", "deepseek-v4-pro", "", gjson.Result{}},
		{"other model", "deepseek-chat", `,"reasoning":"low"`, gjson.Result{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := assistantReasoningContent(t, tc.model, assistantHistory(answer, tc.fields))
			if got.Exists() != tc.want.Exists() || got.String() != tc.want.String() {
				t.Fatalf("reasoning_content = %s, want %q (exists=%v)", got.Raw, tc.want.Str, tc.want.Exists())
			}
		})
	}

	options := assistantHistory(`{"type":"reasoning","text":"prior reasoning"},`+answer, `,"reasoning":"low"`)
	if got := assistantReasoningContent(t, "deepseek-v4-pro", options); got.String() != "prior reasoning" {
		t.Fatalf("reasoning_content = %s, want the prior reasoning", got.Raw)
	}
}

func TestXAIChatAssistantToolCallWithReasoningKeepsEmptyStringContent(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	raw := assistantHistory(
		`{"type":"reasoning","text":"check weather"},{"type":"tool-call","toolCallId":"call_1","toolName":"get_weather","input":{"city":"Paris"}}`,
		"",
	)
	req, err := composite.DecodeRequest(composite.KindLanguage, "grok-4", []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	xaiWire, _, err := codec.EncodeRequest(structure.Call{Model: "grok-4", Endpoint: "xai.conversation.chat_completions.create", ClientCodec: "anthropic_messages"}, req)
	if err != nil {
		t.Fatal(err)
	}
	if c := gjson.GetBytes(xaiWire.Body, "messages.1.content"); c.Type != gjson.String || c.String() != "" {
		t.Fatalf("xai messages[1].content = %s (%v), want empty string", c.Raw, c.Type)
	}
	oaiWire, _, err := codec.EncodeRequest(structure.Call{Model: "gpt-4o", Endpoint: "openai.conversation.chat_completions.create", ClientCodec: "anthropic_messages"}, req)
	if err != nil {
		t.Fatal(err)
	}
	if c := gjson.GetBytes(oaiWire.Body, "messages.1.content"); c.Type != gjson.Null {
		t.Fatalf("openai messages[1].content = %s (%v), want null", c.Raw, c.Type)
	}
}
