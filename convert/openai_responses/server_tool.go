// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"encoding/json"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func webSearchAction(call *ext.ServerToolCall) map[string]any {
	if call.Kind == ext.ServerToolCallKindWebFetch || structure.Deref(call.Action) == "open_page" {
		return map[string]any{"type": "open_page", "url": structure.CallInput(call, "url")}
	}
	action := map[string]any{"type": "search", "query": structure.CallInput(call, "query")}
	if len(call.Sources) > 0 {
		sources := make([]map[string]any, 0, len(call.Sources))
		for _, url := range call.Sources {
			sources = append(sources, map[string]any{"type": "url", "url": url})
		}
		action["sources"] = sources
	}
	return action
}

func (d Dialect) gatewayCallItemID(md map[string]json.RawMessage) string {
	if id := gjson.GetBytes(md[d.Namespace], "itemId").String(); id != "" {
		return id
	}
	return newItemID("ws")
}

func (d Dialect) gatewayCarrier(call *ext.ServerToolCall, md map[string]json.RawMessage) map[string]any {
	encrypted := structure.Deref(call.Encrypted)
	if encrypted == "" {
		return nil
	}
	id := gjson.GetBytes(md[d.Namespace], "carrierItemId").String()
	if id == "" {
		id = newItemID("rs")
	}
	return map[string]any{"id": id, "type": "reasoning", "summary": []any{}, "encrypted_content": encrypted}
}

func (d Dialect) gatewayCallItems(call *ext.ServerToolCall, md map[string]json.RawMessage) []map[string]any {
	items := []map[string]any{{"id": d.gatewayCallItemID(md), "type": "web_search_call", "status": "completed", "action": webSearchAction(call)}}
	if carrier := d.gatewayCarrier(call, md); carrier != nil {
		items = append(items, carrier)
	}
	return items
}

func urlCitation(c ext.Citation, start, end int) map[string]any {
	return map[string]any{"type": "url_citation", "url": structure.Deref(c.URL), "title": structure.Deref(c.Title), "start_index": start, "end_index": end}
}
