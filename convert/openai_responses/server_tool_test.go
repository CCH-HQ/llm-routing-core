// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses_test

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

func gatewayCall() *ext.ServerToolCall {
	return &ext.ServerToolCall{
		ID: "srvtoolu_abc", Kind: ext.ServerToolCallKindWebSearch, Name: structure.Ptr("web_search"), Action: structure.Ptr("search"),
		Input: json.RawMessage(`{"query":"claude code hub"}`), ExecutedBy: ext.ServerToolCallExecutedByGateway,
		Sources: []string{"https://example.com/a"}, Encrypted: structure.Ptr("cchp_blob"),
	}
}

func gatewayCitation(start, end int64) ext.Citation {
	return ext.Citation{URL: structure.Ptr("https://example.com/a"), Title: structure.Ptr("Result A"), EncryptedIndex: structure.Ptr("cchp_index"), Anchor: &ext.CitationAnchor{Start: start, End: end}}
}

var itemIDs = map[string]json.RawMessage{"openai": json.RawMessage(`{"itemId":"ws_cchp_abc","carrierItemId":"rs_cchp_abc"}`)}

func codec(t *testing.T) *convert.Codec {
	t.Helper()
	c, err := convert.NewDefault().Codec("openai_responses")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestEncodeGatewayWebSearchCall(t *testing.T) {
	resp := &composite.Response{Kind: composite.KindLanguage, Language: &composite.LanguageResponse{Content: []composite.Content{
		{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr("srvtoolu_abc"), ToolName: structure.Ptr("web_search"), Input: structure.Ptr(`{"query":"claude code hub"}`), ProviderExecuted: structure.Ptr(true), ProviderMetadata: itemIDs}, Ext: &composite.PartExt{ServerToolCall: gatewayCall()}},
		{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr("srvtoolu_abc"), ToolName: structure.Ptr("web_search"), Result: json.RawMessage(`{}`), ProviderExecuted: structure.Ptr(true)}, Ext: &composite.PartExt{ServerToolResult: &ext.ServerToolResult{CallID: "srvtoolu_abc", Kind: ext.ServerToolResultKindWebSearch, ExecutedBy: ext.ServerToolResultExecutedByGateway}}},
		{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeText, Text: structure.Ptr("CCHP is a gateway. Done.")}, Ext: &composite.PartExt{Citation: []ext.Citation{gatewayCitation(0, 17)}}},
		{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeSource, SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeURL), ID: structure.Ptr("https://example.com/a"), URL: structure.Ptr("https://example.com/a")}},
	}}}
	resp.Language.FinishReason = v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop}
	w, _, err := codec(t).EncodeResponse(structure.Call{Model: "m"}, resp)
	if err != nil {
		t.Fatal(err)
	}
	output := gjson.GetBytes(w.Body, "output")
	if got := output.Get("#.type").Raw; got != `["web_search_call","reasoning","message"]` {
		t.Fatalf("output types = %s body = %s", got, w.Body)
	}
	call := output.Get("0")
	if call.Get("id").String() != "ws_cchp_abc" || call.Get("status").String() != "completed" || call.Get("action.type").String() != "search" ||
		call.Get("action.query").String() != "claude code hub" || call.Get("action.sources").Raw != `[{"type":"url","url":"https://example.com/a"}]` {
		t.Fatalf("web_search_call = %s", call.Raw)
	}
	if carrier := output.Get("1"); carrier.Get("id").String() != "rs_cchp_abc" || carrier.Get("encrypted_content").String() != "cchp_blob" || carrier.Get("summary").Raw != "[]" {
		t.Fatalf("carrier = %s", carrier.Raw)
	}
	anns := output.Get("2.content.0.annotations")
	if len(anns.Array()) != 1 || anns.Get("0.type").String() != "url_citation" || anns.Get("0.start_index").Int() != 0 || anns.Get("0.end_index").Int() != 17 {
		t.Fatalf("annotations = %s", anns.Raw)
	}
}

func TestEncodeGatewayWebSearchCallStream(t *testing.T) {
	enc, err := codec(t).NewStreamEncoder(structure.Call{Model: "m", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	part := func(p v4.LanguageModelStreamPart, x *composite.StreamExt) *composite.StreamEvent {
		return &composite.StreamEvent{LanguageModelStreamPart: p, Ext: x}
	}
	started := gatewayCall()
	started.Sources, started.Encrypted = nil, nil
	events := []*composite.StreamEvent{
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("srvtoolu_abc"), ToolName: structure.Ptr("web_search"), ProviderExecuted: structure.Ptr(true), ProviderMetadata: itemIDs}, &composite.StreamExt{ServerToolCall: started}),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("srvtoolu_abc"), Delta: structure.Ptr(`{"query":"claude code hub"}`)}, nil),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputEnd, ID: structure.Ptr("srvtoolu_abc")}, nil),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr("srvtoolu_abc"), ToolName: structure.Ptr("web_search"), Input: structure.Ptr(`{"query":"claude code hub"}`), ProviderExecuted: structure.Ptr(true), ProviderMetadata: itemIDs}, &composite.StreamExt{ServerToolCall: gatewayCall()}),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextStart, ID: structure.Ptr("1")}, nil),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: structure.Ptr("1"), Delta: structure.Ptr("CCHP is a gateway")}, nil),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeSource, SourceType: structure.Ptr(v4.LanguageModelStreamPartSourceTypeURL), ID: structure.Ptr("https://example.com/a"), URL: structure.Ptr("https://example.com/a")}, &composite.StreamExt{Citation: []ext.Citation{gatewayCitation(0, 17)}}),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: structure.Ptr("1"), Delta: structure.Ptr(". Done.")}, nil),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextEnd, ID: structure.Ptr("1")}, nil),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop}}, nil),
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
	order := []string{
		`"item":{"id":"ws_cchp_abc","status":"in_progress","type":"web_search_call"}`,
		`"type":"response.web_search_call.in_progress"`,
		`"type":"response.web_search_call.searching"`,
		`"type":"response.web_search_call.completed"`,
		`"action":{"query":"claude code hub","sources":[{"type":"url","url":"https://example.com/a"}],"type":"search"}`,
		`"encrypted_content":"cchp_blob","id":"rs_cchp_abc"`,
		`"type":"response.output_text.annotation.added"`,
		`"type":"response.completed"`,
	}
	last := -1
	for _, marker := range order {
		i := strings.Index(out, marker)
		if i < 0 || i < last {
			t.Fatalf("stream missing or misordered %q:\n%s", marker, out)
		}
		last = i
	}
	for _, f := range frames {
		if gjson.Get(f, "type").String() == "response.output_text.annotation.added" {
			if a := gjson.Get(f, "annotation"); a.Get("start_index").Int() != 0 || a.Get("end_index").Int() != 17 {
				t.Fatalf("annotation = %s", a.Raw)
			}
		}
	}
	completed := gjson.Get(frames[len(frames)-1], "response.output")
	if got := completed.Get("#.type").Raw; got != `["web_search_call","reasoning","message"]` {
		t.Fatalf("completed output = %s", completed.Raw)
	}
}

func TestResponseReasoningMergeKeepsLaterEncryptedContent(t *testing.T) {
	reasoning := func(text string, metadata string) composite.Content {
		return composite.Content{LanguageModelContent: v4.LanguageModelContent{
			Type: v4.LanguageModelContentTypeReasoning, Text: structure.Ptr(text),
			ProviderMetadata: map[string]json.RawMessage{"openai": json.RawMessage(metadata)},
		}}
	}
	resp := &composite.Response{Kind: composite.KindLanguage, Language: &composite.LanguageResponse{
		Content: []composite.Content{
			reasoning("first", `{"itemId":"rs_two_parts"}`),
			reasoning("second", `{"itemId":"rs_two_parts","reasoningEncryptedContent":"encrypted"}`),
		},
	}}
	wire, _, err := codec(t).EncodeResponse(structure.Call{Model: "gpt-4o"}, resp)
	if err != nil {
		t.Fatal(err)
	}
	doc := gjson.ParseBytes(wire.Body)
	if doc.Get("output.#").Int() != 1 || doc.Get("output.0.encrypted_content").String() != "encrypted" ||
		doc.Get("output.0.summary.#").Int() != 2 {
		t.Fatalf("incomplete merged reasoning item: %s", wire.Body)
	}
}
