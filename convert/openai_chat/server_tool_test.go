// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func chatCodec(t *testing.T) *convert.Codec {
	t.Helper()
	c, err := convert.NewDefault().Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func gatewayCitation(start, end int64) ext.Citation {
	return ext.Citation{URL: structure.Ptr("https://example.com/a"), Title: structure.Ptr("Result A"), EncryptedIndex: structure.Ptr("cchp_index"), Anchor: &ext.CitationAnchor{Start: start, End: end}}
}

func TestWebSearchOptionsRoundTrip(t *testing.T) {
	c := chatCodec(t)
	body := `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"web_search_options":{"search_context_size":"low","user_location":{"type":"approximate","approximate":{"country":"US","city":"Austin"}}}}`
	call := structure.Call{Model: "gpt-4o", ClientCodec: "openai_chat"}
	req, _, err := c.DecodeRequest(call, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	tools := req.Language.Tools
	if len(tools) != 1 || tools[0].Type != v4.LanguageModelCallOptionsToolsTypeProvider || structure.Deref(tools[0].ID) != "openai.web_search" || tools[0].Name != "web_search" {
		t.Fatalf("tools = %+v", tools)
	}
	args := gjson.ParseBytes(tools[0].Args)
	if args.Get("search_context_size").String() != "low" || args.Get("user_location.type").String() != "approximate" || args.Get("user_location.country").String() != "US" || args.Get("user_location.approximate").Exists() {
		t.Fatalf("args = %s", tools[0].Args)
	}
	w, _, err := c.EncodeRequest(call, req)
	if err != nil {
		t.Fatal(err)
	}
	opts := gjson.GetBytes(w.Body, "web_search_options")
	if opts.Get("search_context_size").String() != "low" || opts.Get("user_location.type").String() != "approximate" || opts.Get("user_location.approximate.city").String() != "Austin" {
		t.Fatalf("web_search_options = %s", w.Body)
	}
	if gjson.GetBytes(w.Body, "tools").Exists() {
		t.Fatalf("only the hosted search must not write an empty tools array: %s", w.Body)
	}
}

func TestEncodeGatewayCitations(t *testing.T) {
	resp := &composite.Response{Kind: composite.KindLanguage, Language: &composite.LanguageResponse{Content: []composite.Content{
		{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr("srvtoolu_abc"), ToolName: structure.Ptr("web_search"), Input: structure.Ptr(`{"query":"q"}`), ProviderExecuted: structure.Ptr(true)},
			Ext: &composite.PartExt{ServerToolCall: &ext.ServerToolCall{ID: "srvtoolu_abc", Kind: ext.ServerToolCallKindWebSearch, ExecutedBy: ext.ServerToolCallExecutedByGateway, Input: json.RawMessage(`{"query":"q"}`)}}},
		{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeText, Text: structure.Ptr("Intro. ")}},
		{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeText, Text: structure.Ptr("CCHP is a gateway. Done.")}, Ext: &composite.PartExt{Citation: []ext.Citation{gatewayCitation(0, 17)}}},
		{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeSource, SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeURL), ID: structure.Ptr("https://example.com/a"), URL: structure.Ptr("https://example.com/a")}},
	}}}
	resp.Language.FinishReason = v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop}
	w, _, err := chatCodec(t).EncodeResponse(structure.Call{Model: "m"}, resp)
	if err != nil {
		t.Fatal(err)
	}
	msg := gjson.GetBytes(w.Body, "choices.0.message")
	if msg.Get("content").String() != "Intro. CCHP is a gateway. Done." || msg.Get("tool_calls").Exists() {
		t.Fatalf("message = %s", msg.Raw)
	}
	anns := msg.Get("annotations")
	if len(anns.Array()) != 1 || anns.Get("0.url_citation.url").String() != "https://example.com/a" ||
		anns.Get("0.url_citation.start_index").Int() != 7 || anns.Get("0.url_citation.end_index").Int() != 24 {
		t.Fatalf("annotations = %s", anns.Raw)
	}
}

func TestEncodeGatewayCitationsStream(t *testing.T) {
	enc, err := chatCodec(t).NewStreamEncoder(structure.Call{Model: "m", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	part := func(p v4.LanguageModelStreamPart, x *composite.StreamExt) *composite.StreamEvent {
		return &composite.StreamEvent{LanguageModelStreamPart: p, Ext: x}
	}
	callExt := &composite.StreamExt{ServerToolCall: &ext.ServerToolCall{ID: "srvtoolu_abc", Kind: ext.ServerToolCallKindWebSearch, ExecutedBy: ext.ServerToolCallExecutedByGateway}}
	events := []*composite.StreamEvent{
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("srvtoolu_abc"), ToolName: structure.Ptr("web_search"), ProviderExecuted: structure.Ptr(true)}, callExt),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr("srvtoolu_abc"), ToolName: structure.Ptr("web_search"), Input: structure.Ptr(`{}`), ProviderExecuted: structure.Ptr(true)}, callExt),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: structure.Ptr("1"), Delta: structure.Ptr("CCHP is a gateway")}, nil),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeSource, SourceType: structure.Ptr(v4.LanguageModelStreamPartSourceTypeURL), ID: structure.Ptr("https://example.com/a"), URL: structure.Ptr("https://example.com/a")}, &composite.StreamExt{Citation: []ext.Citation{gatewayCitation(0, 17)}}),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: structure.Ptr("1"), Delta: structure.Ptr(". Done.")}, nil),
	}
	var frames []string
	for _, ev := range events {
		fs, err := enc.Encode(ev)
		if err != nil {
			t.Fatalf("encode %s: %v", ev.Type, err)
		}
		for _, f := range fs {
			frames = append(frames, string(f.Data))
		}
	}
	out := strings.Join(frames, "\n")
	if strings.Contains(out, "tool_calls") {
		t.Fatalf("gateway calls must not reach the client:\n%s", out)
	}
	found := false
	for _, f := range frames {
		if a := gjson.Get(f, "choices.0.delta.annotations.0.url_citation"); a.Exists() {
			found = true
			if a.Get("start_index").Int() != 0 || a.Get("end_index").Int() != 17 {
				t.Fatalf("annotation = %s", a.Raw)
			}
		}
	}
	if !found {
		t.Fatalf("stream has no annotation:\n%s", out)
	}
}
