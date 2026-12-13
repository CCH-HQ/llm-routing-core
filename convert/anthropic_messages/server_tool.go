// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages

import (
	"encoding/json"
	"sort"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func gatewayCallInput(call *ext.ServerToolCall) json.RawMessage {
	if len(call.Input) == 0 {
		return json.RawMessage("{}")
	}
	return call.Input
}

func gatewayCallName(call *ext.ServerToolCall) string {
	switch call.Kind {
	case ext.ServerToolCallKindWebSearch:
		return "web_search"
	case ext.ServerToolCallKindWebFetch:
		return "web_fetch"
	}
	return structure.Deref(call.Name)
}

func gatewayCallBlock(call *ext.ServerToolCall) map[string]any {
	return map[string]any{"type": "server_tool_use", "id": call.ID, "name": gatewayCallName(call), "input": gatewayCallInput(call)}
}

func gatewayResultBlock(result *ext.ServerToolResult) map[string]any {
	typ := "web_search_tool_result"
	if result.Kind == ext.ServerToolResultKindWebFetch {
		typ = "web_fetch_tool_result"
	}
	return map[string]any{"type": typ, "tool_use_id": result.CallID, "content": gatewayResultContent(result)}
}

func gatewayResultContent(result *ext.ServerToolResult) any {
	code := structure.Deref(result.ErrorCode)
	if result.Kind == ext.ServerToolResultKindWebFetch {
		if code != "" || result.Document == nil {
			if code == "invalid_tool_input" || code == "" {
				code = "invalid_input"
			}
			return map[string]any{"type": "web_fetch_tool_result_error", "error_code": code}
		}
		doc := result.Document
		mediaType := structure.Deref(doc.MediaType)
		if mediaType == "" {
			mediaType = "text/plain"
		}
		document := map[string]any{"type": "document", "source": map[string]any{"type": "text", "media_type": mediaType, "data": structure.Deref(doc.Text)}}
		if t := structure.Deref(doc.Title); t != "" {
			document["title"] = t
		}
		out := map[string]any{"type": "web_fetch_result", "url": doc.URL, "content": document}
		if at := structure.Deref(doc.RetrievedAt); at != "" {
			out["retrieved_at"] = at
		}
		return out
	}
	if code != "" {
		if code == "url_not_allowed" || code == "url_not_accessible" {
			code = "unavailable"
		}
		return map[string]any{"type": "web_search_tool_result_error", "error_code": code}
	}
	items := make([]map[string]any, 0, len(result.Results))
	for _, r := range result.Results {
		item := map[string]any{"type": "web_search_result", "url": r.URL, "title": structure.Deref(r.Title), "encrypted_content": structure.Deref(r.Encrypted)}
		if age := structure.Deref(r.PageAge); age != "" {
			item["page_age"] = age
		}
		items = append(items, item)
	}
	return items
}

func gatewayCitation(c ext.Citation) map[string]any {
	return map[string]any{
		"type":            "web_search_result_location",
		"url":             structure.Deref(c.URL),
		"title":           structure.Deref(c.Title),
		"cited_text":      structure.Deref(c.CitedText),
		"encrypted_index": structure.Deref(c.EncryptedIndex),
	}
}

func textBlocks(x *structure.Exchange, text string, cits []ext.Citation) ([]map[string]any, map[string]bool, bool) {
	var gateway []ext.Citation
	var native []any
	var seenURLs map[string]bool
	audited := false
	for _, c := range cits {
		if u := structure.Deref(c.URL); u != "" {
			if seenURLs == nil {
				seenURLs = map[string]bool{}
			}
			seenURLs[u] = true
		}
		switch {
		case structure.IsGatewayCitation(c):
			gateway = append(gateway, c)
		case structure.IsAnthropicCitation(c.Native):
			native = append(native, json.RawMessage(c.Native))
		default:
			audited = true
			if x != nil {
				x.AuditLossy("content[].citations", "anthropic citations require native document_index or encrypted_index")
			}
		}
	}
	if len(gateway) == 0 {
		if len(native) > 0 {
			return []map[string]any{{"type": "text", "text": text, "citations": native}}, seenURLs, audited
		}
		return []map[string]any{plainTextBlock(text)}, seenURLs, audited
	}
	type span struct {
		start, end int
		cits       []any
	}
	located := make([]span, 0, len(gateway))
	for _, c := range gateway {
		start, end := structure.AnchorSpan(c, text)
		located = append(located, span{start: start, end: end, cits: []any{gatewayCitation(c)}})
	}
	sort.SliceStable(located, func(i, j int) bool { return located[i].start < located[j].start })
	spans := make([]span, 0, len(located))
	for _, s := range located {
		if n := len(spans); n > 0 && spans[n-1].start == s.start && spans[n-1].end == s.end {
			spans[n-1].cits = append(spans[n-1].cits, s.cits...)
			continue
		}
		spans = append(spans, s)
	}
	runes := []rune(text)
	var out []map[string]any
	pos := 0
	for _, s := range spans {
		start, end := max(s.start, pos), max(s.end, pos)
		if start > pos {
			out = append(out, plainTextBlock(string(runes[pos:start])))
		}
		out = append(out, map[string]any{"type": "text", "text": string(runes[start:end]), "citations": s.cits})
		pos = end
	}
	if pos < len(runes) {
		out = append(out, plainTextBlock(string(runes[pos:])))
	}
	return out, seenURLs, audited
}

func plainTextBlock(text string) map[string]any {
	return map[string]any{"type": "text", "text": text, "citations": nil}
}
