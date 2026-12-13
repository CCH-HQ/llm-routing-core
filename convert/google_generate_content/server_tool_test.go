// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent_test

import (
	"encoding/json"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func geminiCodec(t *testing.T) *convert.Codec {
	t.Helper()
	c, err := convert.NewDefault().Codec("google_generate_content")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func gatewayCallExt() *ext.ServerToolCall {
	return &ext.ServerToolCall{ID: "srvtoolu_abc", Kind: ext.ServerToolCallKindWebSearch, ExecutedBy: ext.ServerToolCallExecutedByGateway, Input: json.RawMessage(`{"query":"claude code hub"}`)}
}

func gatewayResultExt() *ext.ServerToolResult {
	return &ext.ServerToolResult{CallID: "srvtoolu_abc", Kind: ext.ServerToolResultKindWebSearch, ExecutedBy: ext.ServerToolResultExecutedByGateway,
		Results: []ext.ServerToolResultResults{{URL: "https://example.com/a", Title: structure.Ptr("Result A")}, {URL: "https://example.com/b"}}}
}

func gatewayCitation(start, end int64) ext.Citation {
	return ext.Citation{URL: structure.Ptr("https://example.com/a"), Title: structure.Ptr("Result A"), Anchor: &ext.CitationAnchor{Start: start, End: end}}
}

func TestEncodeGatewayGrounding(t *testing.T) {
	resp := &composite.Response{Kind: composite.KindLanguage, Language: &composite.LanguageResponse{Content: []composite.Content{
		{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr("srvtoolu_abc"), ToolName: structure.Ptr("web_search"), Input: structure.Ptr(`{"query":"claude code hub"}`), ProviderExecuted: structure.Ptr(true)}, Ext: &composite.PartExt{ServerToolCall: gatewayCallExt()}},
		{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr("srvtoolu_abc"), ToolName: structure.Ptr("web_search"), Result: json.RawMessage(`{}`), ProviderExecuted: structure.Ptr(true)}, Ext: &composite.PartExt{ServerToolResult: gatewayResultExt()}},
		{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeText, Text: structure.Ptr("Héllo. ")}},
		{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeText, Text: structure.Ptr("CCHP is a gateway. Done.")}, Ext: &composite.PartExt{Citation: []ext.Citation{gatewayCitation(0, 17)}}},
	}}}
	resp.Language.FinishReason = v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop}
	w, _, err := geminiCodec(t).EncodeResponse(structure.Call{Model: "m"}, resp)
	if err != nil {
		t.Fatal(err)
	}
	cand := gjson.GetBytes(w.Body, "candidates.0")
	if got := cand.Get("content.parts.#.text").Raw; got != `["Héllo. ","CCHP is a gateway. Done."]` {
		t.Fatalf("parts = %s", cand.Get("content.parts").Raw)
	}
	g := cand.Get("groundingMetadata")
	if g.Get("webSearchQueries").Raw != `["claude code hub"]` || len(g.Get("groundingChunks").Array()) != 2 || g.Get("groundingChunks.0.web.uri").String() != "https://example.com/a" {
		t.Fatalf("grounding = %s", g.Raw)
	}

	seg := g.Get("groundingSupports.0.segment")
	if seg.Get("startIndex").Int() != 8 || seg.Get("endIndex").Int() != 25 || seg.Get("text").String() != "CCHP is a gateway" || g.Get("groundingSupports.0.groundingChunkIndices").Raw != "[0]" {
		t.Fatalf("support = %s", g.Get("groundingSupports").Raw)
	}
}

func TestEncodeGatewayGroundingStream(t *testing.T) {
	enc, err := geminiCodec(t).NewStreamEncoder(structure.Call{Model: "m", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	part := func(p v4.LanguageModelStreamPart, x *composite.StreamExt) *composite.StreamEvent {
		return &composite.StreamEvent{LanguageModelStreamPart: p, Ext: x}
	}
	callExt := &composite.StreamExt{ServerToolCall: gatewayCallExt()}
	events := []*composite.StreamEvent{
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("srvtoolu_abc"), ToolName: structure.Ptr("web_search"), ProviderExecuted: structure.Ptr(true)}, callExt),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr("srvtoolu_abc"), ToolName: structure.Ptr("web_search"), Input: structure.Ptr(`{"query":"claude code hub"}`), ProviderExecuted: structure.Ptr(true)}, callExt),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolResult, ToolCallID: structure.Ptr("srvtoolu_abc"), ToolName: structure.Ptr("web_search"), Result: json.RawMessage(`{}`), ProviderExecuted: structure.Ptr(true)}, &composite.StreamExt{ServerToolResult: gatewayResultExt()}),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: structure.Ptr("1"), Delta: structure.Ptr("CCHP is a gateway")}, nil),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeSource, SourceType: structure.Ptr(v4.LanguageModelStreamPartSourceTypeURL), ID: structure.Ptr("https://example.com/a"), URL: structure.Ptr("https://example.com/a")}, &composite.StreamExt{Citation: []ext.Citation{gatewayCitation(0, 17)}}),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: structure.Ptr("1"), Delta: structure.Ptr(". Done.")}, nil),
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
	if len(frames) != 3 {
		t.Fatalf("frames = %v (gateway calls and results must not produce parts)", frames)
	}
	g := gjson.Get(frames[len(frames)-1], "candidates.0.groundingMetadata")
	seg := g.Get("groundingSupports.0.segment")
	if g.Get("webSearchQueries").Raw != `["claude code hub"]` || seg.Get("text").String() != "CCHP is a gateway" || seg.Get("startIndex").Int() != 0 || seg.Get("endIndex").Int() != 17 {
		t.Fatalf("grounding = %s", g.Raw)
	}
}

func TestDecodeSnakeCaseHostedTools(t *testing.T) {
	body := `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"tools":[{"google_search":{}},{"url_context":{}}]}`
	req, _, err := geminiCodec(t).DecodeRequest(structure.Call{Model: "m", ClientCodec: "google_generate_content"}, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	tools := req.Language.Tools
	if len(tools) != 2 || structure.Deref(tools[0].ID) != "google.google_search" || structure.Deref(tools[1].ID) != "google.url_context" {
		t.Fatalf("tools = %+v", tools)
	}
}

// TestStreamDecodeEmptyThoughtSignatureAndInterruptedPartialArgs 验证 BE-040:
//  1. Gemini 2.5/3 思考流末尾携带空文本 {"thought":true,"text":"","thoughtSignature":"sig_end"} 时,
//     签名归属到 ReasoningDelta(若思考块未开则先开 ReasoningStart),绝不丢失或错挂到 TextDelta;
//  2. Vertex 流式函数调用(partialArgs / willContinue:true)在流截断 Close() 时闭合 ToolInputEnd 并发出 Interrupted:true 的 ToolCall。
func TestStreamDecodeEmptyThoughtSignatureAndInterruptedPartialArgs(t *testing.T) {
	dec, err := geminiCodec(t).NewStreamDecoder(structure.Call{
		Endpoint:  "google.conversation.gemini_generate_content.create",
		Streaming: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var events []*composite.StreamEvent
	for _, chunk := range []string{
		`{"candidates":[{"content":{"role":"model","parts":[{"thought":true,"text":"thinking step"}]}}]}`,
		`{"candidates":[{"content":{"role":"model","parts":[{"thought":true,"text":"","thoughtSignature":"c2lnX2VuZA=="}]}}]}`,
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"final answer"}]},"finishReason":"STOP"}]}`,
	} {
		ps, decErr := dec.Decode(structure.Frame{Data: []byte(chunk)})
		if decErr != nil {
			t.Fatalf("decode chunk: %v", decErr)
		}
		events = append(events, ps...)
	}
	tail, err := dec.Close()
	if err != nil {
		t.Fatalf("close: %v", err)
	}
	events = append(events, tail...)

	sawSigOnReasoning := false
	for _, ev := range events {
		if ev.Type == v4.LanguageModelStreamPartTypeTextDelta && len(ev.ProviderMetadata) > 0 {
			t.Fatalf("thoughtSignature leaked onto TextDelta: %+v", ev)
		}
		if ev.Type == v4.LanguageModelStreamPartTypeReasoningDelta && string(ev.ProviderMetadata["google"]) != "" {
			if gjson.GetBytes(ev.ProviderMetadata["google"], "thoughtSignature").String() == "c2lnX2VuZA==" {
				sawSigOnReasoning = true
			}
		}
	}
	if !sawSigOnReasoning {
		t.Fatalf("expected trailing empty thoughtSignature on ReasoningDelta, got events: %+v", events)
	}

	// Vertex partialArgs 截断流:Close() 发出 ToolInputEnd 与 Interrupted:true 的 ToolCall。
	decTrunc, err := geminiCodec(t).NewStreamDecoder(structure.Call{
		Endpoint:  "vertex.conversation.gemini_generate_content.create",
		Streaming: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var truncEvents []*composite.StreamEvent
	ps, err := decTrunc.Decode(structure.Frame{Data: []byte(
		`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"id":"vcall_1","name":"lookup","partialArgs":[{"jsonPath":"$.city","stringValue":"Tok","willContinue":true}],"willContinue":true}}]}}]}`,
	)})
	if err != nil {
		t.Fatalf("decode partialArgs: %v", err)
	}
	truncEvents = append(truncEvents, ps...)
	closedTrunc, err := decTrunc.Close()
	if err != nil {
		t.Fatalf("close partialArgs: %v", err)
	}
	truncEvents = append(truncEvents, closedTrunc...)

	sawInputEnd := false
	var interruptedCall *composite.StreamEvent
	for _, ev := range truncEvents {
		if ev.Type == v4.LanguageModelStreamPartTypeToolInputEnd && structure.Deref(ev.ID) == "vcall_1" {
			sawInputEnd = true
		}
		if ev.Type == v4.LanguageModelStreamPartTypeToolCall && structure.Deref(ev.ToolCallID) == "vcall_1" {
			interruptedCall = ev
		}
	}
	if !sawInputEnd || interruptedCall == nil || !interruptedCall.Interrupted {
		t.Fatalf("expected ToolInputEnd and Interrupted ToolCall on truncated Vertex partialArgs, got %+v", truncEvents)
	}
}
