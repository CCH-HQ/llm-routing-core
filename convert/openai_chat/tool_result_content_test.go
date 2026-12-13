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

func TestContentToolResultCarriesTextOnly(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	options := `{"prompt":[` +
		`{"role":"user","content":[{"type":"text","text":"q"}]},` +
		`{"role":"assistant","content":[{"type":"tool-call","toolCallId":"c1","toolName":"f","input":{}}]},` +
		`{"role":"tool","content":[{"type":"tool-result","toolCallId":"c1","toolName":"f","output":{"type":"content","value":[` +
		`{"type":"text","text":"shot"},` +
		`{"type":"file","mediaType":"image/png","data":{"type":"data","data":"iVBORw0KGgo="}},` +
		`{"type":"file","mediaType":"application/pdf","data":{"type":"data","data":"JVBERi0="}},` +
		`{"type":"custom","providerOptions":{"anthropic":{"type":"tool-reference","toolName":"lookup"}}}]}}]}]}`
	req, err := composite.DecodeRequest(composite.KindLanguage, "gpt-4o", []byte(options))
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := codec.EncodeRequest(structure.Call{Model: "gpt-4o", Endpoint: "openai.conversation.chat_completions.create", ClientCodec: "openai_chat"}, req)
	if err != nil {
		t.Fatal(err)
	}
	want := "shot\n" +
		"[image omitted: OpenAI Chat Completions tool messages carry text only]\n" +
		"[file omitted: OpenAI Chat Completions tool messages carry text only]\n" +
		`{"type":"custom","providerOptions":{"anthropic":{"type":"tool-reference","toolName":"lookup"}}}`
	if got := gjson.GetBytes(w.Body, `messages.#(role=="tool").content`).String(); got != want {
		t.Fatalf("tool message content =\n%s\nwant\n%s", got, want)
	}
}
