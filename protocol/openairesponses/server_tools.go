package openairesponses

import (
	"encoding/json"
	"fmt"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

type webSearchAction struct {
	Type    string                  `json:"type"`
	Query   string                  `json:"query,omitempty"`
	URL     string                  `json:"url,omitempty"`
	Sources []webSearchActionSource `json:"sources,omitempty"`
}

type webSearchActionSource struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

func webSearchCallAction(call *canonical.ServerToolCall) (json.RawMessage, error) {
	var input map[string]any
	if len(call.Input) > 0 {
		if err := sonic.Unmarshal(call.Input, &input); err != nil {
			return nil, fmt.Errorf("responses encode web_search_call: input: %w", err)
		}
	}
	action := webSearchAction{Type: "search"}
	if call.Kind == canonical.ServerToolWebFetch || call.Action == "open_page" {
		action.Type = "open_page"
		action.URL, _ = input["url"].(string)
	} else {
		action.Query, _ = input["query"].(string)
		for _, source := range call.Sources {
			action.Sources = append(action.Sources, webSearchActionSource{Type: "url", URL: source})
		}
	}
	return sonic.Marshal(action)
}

func webSearchCallItemID(call *canonical.ServerToolCall) string {
	if call.ExecutedBy == canonical.ServerToolExecutedByGateway {
		return canonical.GatewayResponsesCallItemID(call.ID)
	}
	return call.ID
}

func serverToolOutputItems(call *canonical.ServerToolCall) ([]responseOutputItem, error) {
	if call.NativeProtocol == "openairesponses" && len(call.Native) > 0 {
		var native responseOutputItem
		if err := sonic.Unmarshal(call.Native, &native); err != nil {
			return nil, fmt.Errorf("responses encode web_search_call: native: %w", err)
		}
		return []responseOutputItem{native}, nil
	}
	action, err := webSearchCallAction(call)
	if err != nil {
		return nil, err
	}
	items := []responseOutputItem{{
		ID:     webSearchCallItemID(call),
		Type:   "web_search_call",
		Status: "completed",
		Action: action,
	}}
	if call.Encrypted != "" {
		items = append(items, responseOutputItem{
			ID:               canonical.GatewayResponsesCarrierItemID(call.ID),
			Type:             "reasoning",
			Summary:          json.RawMessage(`[]`),
			EncryptedContent: call.Encrypted,
		})
	}
	return items, nil
}

func (e *streamEncoder) handleServerTool(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	out, err := e.ensureCreated()
	if err != nil {
		return nil, err
	}
	closed, err := e.flushCurrentItem("completed")
	if err != nil {
		return nil, err
	}
	out = append(out, closed...)
	for _, block := range evt.ContentDelta {
		call := block.ServerToolCall
		if block.Type != canonical.ContentTypeServerToolCall || call == nil {
			continue
		}
		if evt.HasSubEvent(canonical.SubEventServerToolStarted) {
			started, err := e.startWebSearchCall(call)
			if err != nil {
				return nil, err
			}
			out = append(out, started...)
			continue
		}
		finished, err := e.finishWebSearchCall(call)
		if err != nil {
			return nil, err
		}
		out = append(out, finished...)
	}
	return out, nil
}

func (e *streamEncoder) startWebSearchCall(call *canonical.ServerToolCall) ([]protocol.EncodedStreamEvent, error) {
	itemID := webSearchCallItemID(call)
	e.webSearchItemID = itemID
	e.webSearchOutputIndex = e.nextOutputIndex
	e.nextOutputIndex++
	added, err := emit("response.output_item.added", map[string]any{
		"type":            "response.output_item.added",
		"sequence_number": e.nextSeq(),
		"output_index":    e.webSearchOutputIndex,
		"item":            map[string]any{"id": itemID, "type": "web_search_call", "status": "in_progress"},
	})
	if err != nil {
		return nil, err
	}
	out := []protocol.EncodedStreamEvent{added}
	for _, name := range []string{"response.web_search_call.in_progress", "response.web_search_call.searching"} {
		evt, err := emit(name, map[string]any{
			"type":            name,
			"sequence_number": e.nextSeq(),
			"item_id":         itemID,
			"output_index":    e.webSearchOutputIndex,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, evt)
	}
	return out, nil
}

func (e *streamEncoder) finishWebSearchCall(call *canonical.ServerToolCall) ([]protocol.EncodedStreamEvent, error) {
	itemID := webSearchCallItemID(call)
	if e.webSearchItemID != itemID {

		started, err := e.startWebSearchCall(call)
		if err != nil {
			return nil, err
		}
		finished, err := e.finishWebSearchCall(call)
		if err != nil {
			return nil, err
		}
		return append(started, finished...), nil
	}
	action, err := webSearchCallAction(call)
	if err != nil {
		return nil, err
	}
	completed, err := emit("response.web_search_call.completed", map[string]any{
		"type":            "response.web_search_call.completed",
		"sequence_number": e.nextSeq(),
		"item_id":         itemID,
		"output_index":    e.webSearchOutputIndex,
	})
	if err != nil {
		return nil, err
	}
	item := map[string]any{"id": itemID, "type": "web_search_call", "status": "completed", "action": action}
	done, err := emit("response.output_item.done", map[string]any{
		"type":            "response.output_item.done",
		"sequence_number": e.nextSeq(),
		"output_index":    e.webSearchOutputIndex,
		"item":            item,
	})
	if err != nil {
		return nil, err
	}
	e.outputsSnapshot = append(e.outputsSnapshot, item)
	e.webSearchItemID = ""
	out := []protocol.EncodedStreamEvent{completed, done}
	if call.Encrypted == "" {
		return out, nil
	}
	carrier := map[string]any{
		"id":                canonical.GatewayResponsesCarrierItemID(call.ID),
		"type":              "reasoning",
		"summary":           []any{},
		"encrypted_content": call.Encrypted,
	}
	index := e.nextOutputIndex
	e.nextOutputIndex++
	for _, name := range []string{"response.output_item.added", "response.output_item.done"} {
		evt, err := emit(name, map[string]any{
			"type":            name,
			"sequence_number": e.nextSeq(),
			"output_index":    index,
			"item":            carrier,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, evt)
	}
	e.outputsSnapshot = append(e.outputsSnapshot, carrier)
	return out, nil
}

func (e *streamEncoder) handleCitations(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	item := e.current
	if item == nil || item.kind != streamItemMessage || !item.textOpened {
		return nil, nil
	}
	var out []protocol.EncodedStreamEvent
	for _, citation := range evt.Citations {
		annotation, ok := streamAnnotation(citation, item.textBuffer.String())
		if !ok {
			continue
		}
		added, err := emit("response.output_text.annotation.added", map[string]any{
			"type":             "response.output_text.annotation.added",
			"sequence_number":  e.nextSeq(),
			"item_id":          item.itemID,
			"output_index":     item.outputIndex,
			"content_index":    0,
			"annotation_index": len(item.annotations),
			"annotation":       annotation,
		})
		if err != nil {
			return nil, err
		}
		item.annotations = append(item.annotations, annotation)
		out = append(out, added)
	}
	return out, nil
}

func streamAnnotation(citation canonical.Citation, text string) (map[string]any, bool) {
	if citation.SourceProtocol == "openairesponses" && len(citation.Raw) > 0 {
		var raw map[string]any
		if sonic.Unmarshal(citation.Raw, &raw) != nil {
			return nil, false
		}
		return raw, true
	}
	if citation.URL == "" {
		return nil, false
	}
	end := len([]rune(text))
	start := end
	if citation.HasRange {
		start = end - (citation.EndIndex - citation.StartIndex)
	}
	if start < 0 {
		start = 0
	}
	return map[string]any{
		"type":        "url_citation",
		"url":         citation.URL,
		"title":       citation.Title,
		"start_index": start,
		"end_index":   end,
	}, true
}

func hasServerToolBlocks(evt *canonical.StreamEvent) bool {
	for _, block := range evt.ContentDelta {
		if block.Type == canonical.ContentTypeServerToolCall || block.Type == canonical.ContentTypeServerToolResult {
			return true
		}
	}
	return false
}
