// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"errors"
	"net/http"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

// The gateway re-encodes through the older canonical form; the Responses-only features of an OpenAI Responses request
// are recorded at decode so that re-encode refuses what it would drop or remap. Persistent reasoning and the clock tool
// survive a same-format re-encode; video references and video / clock / deadline items do not, so only an unchanged
// forward carries them.
func TestResponsesOnlyFeaturesAcrossTheBridge(t *testing.T) {
	responses := bindTo(t, openairesponses.NewAdapter(), "openai.conversation.responses.create")
	decode := func(body string) *canonical.Request {
		t.Helper()
		req, err := responses.DecodeRequest([]byte(body), http.Header{"Content-Type": []string{"application/json"}})
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		return req
	}
	refused := func(t *testing.T, err error, field string) {
		t.Helper()
		var ue *structure.UnsupportedError
		if !errors.As(err, &ue) || ue.Field != field {
			t.Fatalf("err = %v, want conversion_unsupported on %s", err, field)
		}
	}

	persistent := decode(`{"model":"gpt-6.3-astra","input":"hi","reasoning":{"experimental":{"persistent":{"deadline":"24h"}}},"tools":[{"type":"clock"}]}`)
	if err := convert.RefuseResponsesOnlyEncode(persistent.ResponsesOnly, convert.OpenAIResponsesCodec, "openai", true); err != nil {
		t.Fatalf("same-format re-encode refused: %v", err)
	}
	body, err := responses.EncodeRequest(persistent)
	if err != nil {
		t.Fatal(err)
	}
	if got := gjson.GetBytes(body, "reasoning.experimental.persistent.deadline").String(); got != "24h" {
		t.Fatalf("re-encoded reasoning = %s", gjson.GetBytes(body, "reasoning").Raw)
	}
	if got := gjson.GetBytes(body, "tools.0.type").String(); got != "clock" {
		t.Fatalf("re-encoded tools = %s", gjson.GetBytes(body, "tools").Raw)
	}
	for _, target := range []string{"openai_chat", "anthropic_messages", "xai_responses"} {
		refused(t, convert.RefuseResponsesOnlyEncode(persistent.ResponsesOnly, target, "openai", true), "reasoning.experimental")
	}
	// Responses-format endpoints of other vendors (DashScope alibaba, PPIO, TokenHub, Ark bytedance) do not run it.
	for _, namespace := range []string{"alibaba", "ppio", "tokenhub", "bytedance"} {
		refused(t, convert.RefuseResponsesOnlyEncode(persistent.ResponsesOnly, convert.OpenAIResponsesCodec, namespace, true), "reasoning.experimental")
	}

	codex := decode(`{"model":"gpt-6.3-astra","input":"hi","reasoning":{"effort":"disabled"}}`)
	if err := convert.RefuseResponsesOnlyEncode(codex.ResponsesOnly, convert.OpenAIResponsesCodec, "openai", true); err != nil {
		t.Fatalf("same-format re-encode refused: %v", err)
	}
	if body, err := responses.EncodeRequest(codex); err != nil || gjson.GetBytes(body, "reasoning.effort").String() != "disabled" {
		t.Fatalf("re-encoded effort = %s (%v)", gjson.GetBytes(body, "reasoning").Raw, err)
	}
	refused(t, convert.RefuseResponsesOnlyEncode(codex.ResponsesOnly, "anthropic_messages", "openai", true), "reasoning.effort")

	video := decode(`{"model":"gpt-6.3-astra","tools":[{"type":"video_read","execution":"client"}],"input":[{"role":"user","content":[` +
		`{"type":"input_video_reference","execution":"client","video_id":"v1"}]}]}`)
	refused(t, convert.RefuseResponsesOnlyEncode(video.ResponsesOnly, convert.OpenAIResponsesCodec, "openai", true), "input[].content[](type=input_video_reference)")
	refused(t, convert.RefuseResponsesOnlyEncode(video.ResponsesOnly, "openai_chat", "openai", true), "tools[](type=video_read)")

	items := decode(`{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_text","text":"go"}]},` +
		`{"type":"reasoning_deadline","id":"rd_1","deadline":"2026-12-13T00:00:00Z","reason":"activated"}]}`)
	refused(t, convert.RefuseResponsesOnlyEncode(items.ResponsesOnly, convert.OpenAIResponsesCodec, "openai", true), "input[](type=reasoning_deadline)")

	plain := decode(`{"model":"gpt-6.3-astra","input":"hi","reasoning":{"effort":"high"}}`)
	if plain.ResponsesOnly != nil {
		t.Fatalf("ordinary request marked: %+v", plain.ResponsesOnly)
	}
}
