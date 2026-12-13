// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages_test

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
	}
}

func gatewayResult() *ext.ServerToolResult {
	return &ext.ServerToolResult{
		CallID: "srvtoolu_abc", Kind: ext.ServerToolResultKindWebSearch, ExecutedBy: ext.ServerToolResultExecutedByGateway,
		Results: []ext.ServerToolResultResults{{URL: "https://example.com/a", Title: structure.Ptr("Result A"), Encrypted: structure.Ptr("cchp_blob")}},
	}
}

func gatewayCitation(start, end int64) ext.Citation {
	return ext.Citation{
		URL: structure.Ptr("https://example.com/a"), Title: structure.Ptr("Result A"), CitedText: structure.Ptr("Result A snippet"),
		EncryptedIndex: structure.Ptr("cchp_index"), Anchor: &ext.CitationAnchor{Start: start, End: end},
	}
}

func codec(t *testing.T) *convert.Codec {
	t.Helper()
	c, err := convert.NewDefault().Codec("anthropic_messages")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestEncodeGatewayServerToolBlocks(t *testing.T) {
	resp := &composite.Response{Kind: composite.KindLanguage, Language: &composite.LanguageResponse{
		Content: []composite.Content{
			{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr("srvtoolu_abc"), ToolName: structure.Ptr("web_search"), Input: structure.Ptr(`{"query":"claude code hub"}`), ProviderExecuted: structure.Ptr(true)}, Ext: &composite.PartExt{ServerToolCall: gatewayCall()}},
			{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr("srvtoolu_abc"), ToolName: structure.Ptr("web_search"), Result: json.RawMessage(`{}`), ProviderExecuted: structure.Ptr(true)}, Ext: &composite.PartExt{ServerToolResult: gatewayResult()}},
			{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeText, Text: structure.Ptr("CCHP is a gateway. Done.")}, Ext: &composite.PartExt{Citation: []ext.Citation{gatewayCitation(0, 17)}}},
			{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeSource, SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeURL), ID: structure.Ptr("https://example.com/a"), URL: structure.Ptr("https://example.com/a")}},
		},
	}}
	resp.Language.FinishReason = v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop}
	w, _, err := codec(t).EncodeResponse(structure.Call{Model: "m"}, resp)
	if err != nil {
		t.Fatal(err)
	}
	content := gjson.GetBytes(w.Body, "content")
	if got := content.Get("#.type").Raw; got != `["server_tool_use","web_search_tool_result","text","text"]` {
		t.Fatalf("content types = %s body = %s", got, w.Body)
	}
	if use := content.Get("0"); use.Get("id").String() != "srvtoolu_abc" || use.Get("name").String() != "web_search" || use.Get("input.query").String() != "claude code hub" {
		t.Fatalf("server_tool_use = %s", use.Raw)
	}
	result := content.Get("1")
	if result.Get("tool_use_id").String() != "srvtoolu_abc" || result.Get("content.0.type").String() != "web_search_result" ||
		result.Get("content.0.url").String() != "https://example.com/a" || result.Get("content.0.encrypted_content").String() != "cchp_blob" {
		t.Fatalf("web_search_tool_result = %s", result.Raw)
	}
	cited := content.Get("2")
	if cited.Get("text").String() != "CCHP is a gateway" || cited.Get("citations.0.type").String() != "web_search_result_location" ||
		cited.Get("citations.0.encrypted_index").String() != "cchp_index" || cited.Get("citations.0.cited_text").String() != "Result A snippet" {
		t.Fatalf("cited text = %s", cited.Raw)
	}
	if tail := content.Get("3"); tail.Get("text").String() != ". Done." || tail.Get("citations").Type != gjson.Null || !tail.Get("citations").Exists() {
		t.Fatalf("tail text = %s", tail.Raw)
	}
}

func TestEncodeGatewayServerToolError(t *testing.T) {
	failed := gatewayResult()
	failed.Results, failed.ErrorCode = nil, structure.Ptr("url_not_accessible")
	fetch := &ext.ServerToolResult{CallID: "srvtoolu_f", Kind: ext.ServerToolResultKindWebFetch, ExecutedBy: ext.ServerToolResultExecutedByGateway,
		Document: &ext.ServerToolResultDocument{URL: "https://example.com/p", Title: structure.Ptr("Page"), Text: structure.Ptr("body")}}
	resp := &composite.Response{Kind: composite.KindLanguage, Language: &composite.LanguageResponse{Content: []composite.Content{
		{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr("srvtoolu_abc"), ToolName: structure.Ptr("web_search"), Result: json.RawMessage(`{}`)}, Ext: &composite.PartExt{ServerToolResult: failed}},
		{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr("srvtoolu_f"), ToolName: structure.Ptr("web_fetch"), Result: json.RawMessage(`{}`)}, Ext: &composite.PartExt{ServerToolResult: fetch}},
	}}}
	resp.Language.FinishReason = v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop}
	w, _, err := codec(t).EncodeResponse(structure.Call{Model: "m"}, resp)
	if err != nil {
		t.Fatal(err)
	}
	content := gjson.GetBytes(w.Body, "content")
	if e := content.Get("0.content"); e.Get("type").String() != "web_search_tool_result_error" || e.Get("error_code").String() != "unavailable" {
		t.Fatalf("search error = %s", e.Raw)
	}
	doc := content.Get("1")
	if doc.Get("type").String() != "web_fetch_tool_result" || doc.Get("content.type").String() != "web_fetch_result" ||
		doc.Get("content.content.source.data").String() != "body" || doc.Get("content.content.source.media_type").String() != "text/plain" {
		t.Fatalf("web_fetch_tool_result = %s", doc.Raw)
	}
}

func TestEncodeGatewayServerToolStream(t *testing.T) {
	enc, err := codec(t).NewStreamEncoder(structure.Call{Model: "m", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	part := func(p v4.LanguageModelStreamPart, x *composite.StreamExt) *composite.StreamEvent {
		return &composite.StreamEvent{LanguageModelStreamPart: p, Ext: x}
	}
	callExt := &composite.StreamExt{ServerToolCall: gatewayCall()}
	events := []*composite.StreamEvent{
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("srvtoolu_abc"), ToolName: structure.Ptr("web_search"), ProviderExecuted: structure.Ptr(true)}, callExt),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("srvtoolu_abc"), Delta: structure.Ptr(`{"query":"claude code hub"}`)}, nil),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputEnd, ID: structure.Ptr("srvtoolu_abc")}, nil),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr("srvtoolu_abc"), ToolName: structure.Ptr("web_search"), Input: structure.Ptr(`{"query":"claude code hub"}`), ProviderExecuted: structure.Ptr(true)}, callExt),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolResult, ToolCallID: structure.Ptr("srvtoolu_abc"), ToolName: structure.Ptr("web_search"), Result: json.RawMessage(`{}`), ProviderExecuted: structure.Ptr(true)}, &composite.StreamExt{ServerToolResult: gatewayResult()}),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextStart, ID: structure.Ptr("1")}, nil),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: structure.Ptr("1"), Delta: structure.Ptr("CCHP is a gateway")}, nil),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeSource, SourceType: structure.Ptr(v4.LanguageModelStreamPartSourceTypeURL), ID: structure.Ptr("https://example.com/a"), URL: structure.Ptr("https://example.com/a")}, &composite.StreamExt{Citation: []ext.Citation{gatewayCitation(0, 17)}}),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: structure.Ptr("1"), Delta: structure.Ptr(". Done.")}, nil),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextEnd, ID: structure.Ptr("1")}, nil),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop}}, nil),
	}
	var b strings.Builder
	for _, ev := range events {
		frames, err := enc.Encode(ev)
		if err != nil {
			t.Fatalf("encode %s: %v", ev.Type, err)
		}
		for _, f := range frames {
			b.WriteString(string(f.Data))
			b.WriteString("\n")
		}
	}
	out := b.String()
	order := []string{
		`"content_block":{"id":"srvtoolu_abc","input":{},"name":"web_search","type":"server_tool_use"}`,
		`"partial_json":"{\"query\":\"claude code hub\"}"`,
		`"type":"web_search_tool_result"`,
		`"text":"CCHP is a gateway"`,
		`"type":"citations_delta"`,
		`"text":". Done."`,
		`"type":"message_stop"`,
	}
	last := -1
	for _, marker := range order {
		i := strings.Index(out, marker)
		if i < 0 || i < last {
			t.Fatalf("stream missing or misordered %q:\n%s", marker, out)
		}
		last = i
	}
	if strings.Count(out, `"type":"server_tool_use"`) != 1 {
		t.Fatalf("server_tool_use written more than once:\n%s", out)
	}
}
