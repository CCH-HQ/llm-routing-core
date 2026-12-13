// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"encoding/json"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

const gatewayCitationType = "web_search_result_location"

var unnamedHostedTools = map[string]string{
	"google.google_search": "web_search",
	"google.url_context":   "web_fetch",
}

func adapterOfClientFormat(format canonical.ClientFormat) string {
	for name, p := range protocols {
		if p.format == format {
			return name
		}
	}
	return ""
}

func webToolKind(kind string) (canonical.ServerToolKind, bool) {
	switch canonical.ServerToolKind(kind) {
	case canonical.ServerToolWebSearch, canonical.ServerToolWebFetch:
		return canonical.ServerToolKind(kind), true
	}
	return "", false
}

func compositeServerCall(c *canonical.ServerToolCall, keepNative bool) *ext.ServerToolCall {
	x := &ext.ServerToolCall{ID: c.ID, Kind: ext.ServerToolCallKind(c.Kind), ExecutedBy: ext.ServerToolCallExecutedBy(c.ExecutedBy), Input: c.Input, Sources: c.Sources}
	if c.Name != "" {
		x.Name = ptr(c.Name)
	}
	if c.Action != "" {
		x.Action = ptr(c.Action)
	}
	if c.Encrypted != "" {
		x.Encrypted = ptr(c.Encrypted)
	}
	if keepNative {
		x.Native = c.Native
	}
	return x
}

func oldServerCall(x *ext.ServerToolCall, kind canonical.ServerToolKind, nativeProtocol string) *canonical.ServerToolCall {
	c := &canonical.ServerToolCall{ID: x.ID, Kind: kind, Name: deref(x.Name), Input: x.Input, Action: deref(x.Action), ExecutedBy: string(x.ExecutedBy), Sources: x.Sources, Encrypted: deref(x.Encrypted)}
	if len(x.Native) > 0 {
		c.Native, c.NativeProtocol = x.Native, nativeProtocol
	}
	return c
}

func compositeServerResult(r *canonical.ServerToolResult, keepNative bool) *ext.ServerToolResult {
	x := &ext.ServerToolResult{CallID: r.CallID, Kind: ext.ServerToolResultKind(r.Kind), ExecutedBy: ext.ServerToolResultExecutedBy(r.ExecutedBy)}
	if r.ErrorCode != "" {
		x.ErrorCode = ptr(r.ErrorCode)
	}
	for _, w := range r.Results {
		x.Results = append(x.Results, ext.ServerToolResultResults{URL: w.URL, RefID: optional(w.RefID), Title: optional(w.Title), Snippet: optional(w.Snippet), PageAge: optional(w.PageAge), Encrypted: optional(w.Encrypted)})
	}
	if d := r.Document; d != nil {
		x.Document = &ext.ServerToolResultDocument{URL: d.URL, Title: optional(d.Title), MediaType: optional(d.MediaType), Text: optional(d.Text), RetrievedAt: optional(d.RetrievedAt)}
	}
	if keepNative {
		x.Native = r.Native
	}
	return x
}

func oldServerResult(x *ext.ServerToolResult, kind canonical.ServerToolKind, nativeProtocol string) *canonical.ServerToolResult {
	r := &canonical.ServerToolResult{CallID: x.CallID, Kind: kind, ErrorCode: deref(x.ErrorCode), ExecutedBy: string(x.ExecutedBy)}
	for _, w := range x.Results {
		r.Results = append(r.Results, canonical.WebResult{RefID: deref(w.RefID), URL: w.URL, Title: deref(w.Title), Snippet: deref(w.Snippet), PageAge: deref(w.PageAge), Encrypted: deref(w.Encrypted)})
	}
	if d := x.Document; d != nil {
		r.Document = &canonical.WebDocument{URL: d.URL, Title: deref(d.Title), MediaType: deref(d.MediaType), Text: deref(d.Text), RetrievedAt: deref(d.RetrievedAt)}
	}
	if len(x.Native) > 0 {
		r.Native, r.NativeProtocol = x.Native, nativeProtocol
	}
	return r
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func serverToolName(name string, kind canonical.ServerToolKind) string {
	if name != "" {
		return name
	}
	return string(kind)
}

func gatewayCallMetadata(c *canonical.ServerToolCall) map[string]json.RawMessage {
	kv := map[string]any{"itemId": canonical.GatewayResponsesCallItemID(c.ID)}
	if c.Encrypted != "" {
		kv["carrierItemId"] = canonical.GatewayResponsesCarrierItemID(c.ID)
	}
	return options("openai", kv)
}

func resultValue(x *ext.ServerToolResult) json.RawMessage {
	return mustRaw(map[string]any{"results": x.Results, "document": x.Document, "errorCode": x.ErrorCode})
}

func gatewayContent(b canonical.ContentBlock) (composite.Content, bool) {
	switch {
	case b.Type == canonical.ContentTypeServerToolCall && b.ServerToolCall != nil && b.ServerToolCall.ExecutedBy == canonical.ServerToolExecutedByGateway:
		c := b.ServerToolCall
		input := c.Input
		if len(input) == 0 {
			input = json.RawMessage("{}")
		}
		return composite.Content{
			LanguageModelContent: v4.LanguageModelContent{
				Type: v4.LanguageModelContentTypeToolCall, ToolCallID: ptr(c.ID), ToolName: ptr(serverToolName(c.Name, c.Kind)), Input: ptr(string(input)),
				ProviderExecuted: ptr(true), ProviderMetadata: gatewayCallMetadata(c),
			},
			Ext: &composite.PartExt{ServerToolCall: compositeServerCall(c, false)},
		}, true
	case b.Type == canonical.ContentTypeServerToolResult && b.ServerToolResult != nil && b.ServerToolResult.ExecutedBy == canonical.ServerToolExecutedByGateway:
		x := compositeServerResult(b.ServerToolResult, false)
		return composite.Content{
			LanguageModelContent: v4.LanguageModelContent{
				Type: v4.LanguageModelContentTypeToolResult, ToolCallID: ptr(x.CallID), ToolName: ptr(string(x.Kind)), Result: resultValue(x),
				ProviderExecuted: ptr(true),
			},
			Ext: &composite.PartExt{ServerToolResult: x},
		}, true
	}
	return composite.Content{}, false
}

func oldGatewayContent(c composite.Content) (canonical.ContentBlock, bool) {
	if c.Ext == nil {
		return canonical.ContentBlock{}, false
	}
	switch {
	case c.Type == v4.LanguageModelContentTypeToolCall && c.Ext.ServerToolCall != nil && c.Ext.ServerToolCall.ExecutedBy == ext.ServerToolCallExecutedByGateway:
		kind, ok := webToolKind(string(c.Ext.ServerToolCall.Kind))
		if !ok {
			return canonical.ContentBlock{}, false
		}
		return canonical.ContentBlock{Type: canonical.ContentTypeServerToolCall, ServerToolCall: oldServerCall(c.Ext.ServerToolCall, kind, "")}, true
	case c.Type == v4.LanguageModelContentTypeToolResult && c.Ext.ServerToolResult != nil && c.Ext.ServerToolResult.ExecutedBy == ext.ServerToolResultExecutedByGateway:
		kind, ok := webToolKind(string(c.Ext.ServerToolResult.Kind))
		if !ok {
			return canonical.ContentBlock{}, false
		}
		return canonical.ContentBlock{Type: canonical.ContentTypeServerToolResult, ServerToolResult: oldServerResult(c.Ext.ServerToolResult, kind, "")}, true
	}
	return canonical.ContentBlock{}, false
}

func oldServerToolPart(p composite.AssistantPart, format canonical.ClientFormat) (canonical.ContentBlock, bool) {
	if p.Ext == nil {
		return canonical.ContentBlock{}, false
	}
	protocol := adapterOfClientFormat(format)
	switch {
	case p.Type == v4.LanguageModelMessageAssistantContentTypeToolCall && p.Ext.ServerToolCall != nil:
		kind, ok := webToolKind(string(p.Ext.ServerToolCall.Kind))
		if !ok {
			return canonical.ContentBlock{}, false
		}
		return canonical.ContentBlock{Type: canonical.ContentTypeServerToolCall, ServerToolCall: oldServerCall(p.Ext.ServerToolCall, kind, protocol)}, true
	case p.Type == v4.LanguageModelMessageAssistantContentTypeToolResult && p.Ext.ServerToolResult != nil:
		kind, ok := webToolKind(string(p.Ext.ServerToolResult.Kind))
		if !ok {
			return canonical.ContentBlock{}, false
		}
		return canonical.ContentBlock{Type: canonical.ContentTypeServerToolResult, ServerToolResult: oldServerResult(p.Ext.ServerToolResult, kind, protocol)}, true
	}
	return canonical.ContentBlock{}, false
}

func serverToolAssistantPart(b canonical.ContentBlock) []composite.AssistantPart {
	switch {
	case b.Type == canonical.ContentTypeServerToolCall && b.ServerToolCall != nil:
		c := b.ServerToolCall
		input := c.Input
		if len(input) == 0 {
			input = json.RawMessage("{}")
		}
		p := v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeToolCall, ToolCallID: ptr(c.ID), ToolName: ptr(serverToolName(c.Name, c.Kind)), Input: input, ProviderExecuted: ptr(true)}
		if c.NativeProtocol == "anthropic" {
			p.ProviderOptions = options("anthropic", map[string]any{"blockType": gjson.GetBytes(c.Native, "type").String()})
		}
		return []composite.AssistantPart{{LanguageModelMessageAssistantContent: p, Ext: &composite.PartExt{ServerToolCall: compositeServerCall(c, true)}}}
	case b.Type == canonical.ContentTypeServerToolResult && b.ServerToolResult != nil:
		r := b.ServerToolResult
		x := compositeServerResult(r, true)
		output := &v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeJSON, Value: resultValue(x)}
		p := v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeToolResult, ToolCallID: ptr(r.CallID), ToolName: ptr(string(r.Kind)), Output: output}
		if r.NativeProtocol == "anthropic" {
			output.Value = json.RawMessage(gjson.GetBytes(r.Native, "content").Raw)
			p.ProviderOptions = options("anthropic", map[string]any{"blockType": gjson.GetBytes(r.Native, "type").String()})
		}
		return []composite.AssistantPart{{LanguageModelMessageAssistantContent: p, Ext: &composite.PartExt{ServerToolResult: x}}}
	}
	return nil
}

func gatewayCitation(c canonical.Citation) ext.Citation {
	e := ext.Citation{URL: optional(c.URL), Title: optional(c.Title), CitedText: optional(c.CitedText)}
	if idx := gjson.GetBytes(c.Raw, "encrypted_index"); idx.Type == gjson.String {
		e.EncryptedIndex = ptr(idx.Str)
	}
	if c.HasRange {
		e.Anchor = &ext.CitationAnchor{Start: int64(c.StartIndex), End: int64(c.EndIndex)}
	}
	return e
}

func isGatewayCitation(e ext.Citation) bool {
	return len(e.Native) == 0 && e.Location == nil && (e.Anchor != nil || e.EncryptedIndex != nil)
}

func oldGatewayCitation(e ext.Citation) canonical.Citation {
	c := canonical.Citation{Type: gatewayCitationType, URL: deref(e.URL), Title: deref(e.Title), CitedText: deref(e.CitedText), SourceProtocol: canonical.CitationSourceGateway}
	if e.Anchor != nil {
		c.StartIndex, c.EndIndex, c.HasRange = int(e.Anchor.Start), int(e.Anchor.End), true
	}
	c.Raw = mustRaw(map[string]any{"type": gatewayCitationType, "url": c.URL, "title": c.Title, "cited_text": c.CitedText, "encrypted_index": deref(e.EncryptedIndex)})
	return c
}
