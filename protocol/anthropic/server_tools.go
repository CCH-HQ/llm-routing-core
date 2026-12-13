package anthropic

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

const (
	blockServerToolUse       = "server_tool_use"
	blockWebSearchToolResult = "web_search_tool_result"
	blockWebFetchToolResult  = "web_fetch_tool_result"
)

type webSearchResultWire struct {
	Type             string `json:"type"`
	URL              string `json:"url"`
	Title            string `json:"title"`
	EncryptedContent string `json:"encrypted_content"`
	PageAge          string `json:"page_age,omitempty"`
}

type serverToolErrorWire struct {
	Type      string `json:"type"`
	ErrorCode string `json:"error_code"`
}

type webFetchResultWire struct {
	Type        string               `json:"type"`
	URL         string               `json:"url"`
	RetrievedAt string               `json:"retrieved_at,omitempty"`
	Content     webFetchDocumentWire `json:"content"`
}

type webFetchDocumentWire struct {
	Type   string                `json:"type"`
	Source webFetchDocSourceWire `json:"source"`
	Title  string                `json:"title,omitempty"`
}

type webFetchDocSourceWire struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

func serverToolKindOfName(name string) canonical.ServerToolKind {
	switch name {
	case "web_search":
		return canonical.ServerToolWebSearch
	case "web_fetch":
		return canonical.ServerToolWebFetch
	default:
		return ""
	}
}

func decodeServerToolBlock(b anthropicContentBlock) (canonical.ContentBlock, bool) {
	switch b.Type {
	case blockServerToolUse:
		kind := serverToolKindOfName(b.Name)
		if kind == "" {
			return canonical.ContentBlock{}, false
		}
		action := "search"
		if kind == canonical.ServerToolWebFetch {
			action = "open_page"
		}
		native, err := sonic.Marshal(b)
		if err != nil {
			return canonical.ContentBlock{}, false
		}
		return canonical.ContentBlock{
			Type: canonical.ContentTypeServerToolCall,
			ServerToolCall: &canonical.ServerToolCall{
				ID:             b.ID,
				Kind:           kind,
				Name:           b.Name,
				Input:          validJSONOrNil(b.Input),
				Action:         action,
				ExecutedBy:     canonical.ServerToolExecutedByUpstream,
				Native:         native,
				NativeProtocol: "anthropic",
			},
		}, true
	case blockWebSearchToolResult, blockWebFetchToolResult:
		native, err := sonic.Marshal(b)
		if err != nil {
			return canonical.ContentBlock{}, false
		}
		result := &canonical.ServerToolResult{
			CallID:         b.ToolUseID,
			Kind:           canonical.ServerToolWebSearch,
			ExecutedBy:     canonical.ServerToolExecutedByUpstream,
			Native:         native,
			NativeProtocol: "anthropic",
		}
		if b.Type == blockWebFetchToolResult {
			result.Kind = canonical.ServerToolWebFetch
			decodeWebFetchContent(b.Content, result)
		} else {
			decodeWebSearchContent(b.Content, result)
		}
		return canonical.ContentBlock{Type: canonical.ContentTypeServerToolResult, ServerToolResult: result}, true
	default:
		return canonical.ContentBlock{}, false
	}
}

func validJSONOrNil(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || !json.Valid(raw) {
		return nil
	}
	return append(json.RawMessage(nil), raw...)
}

func decodeWebSearchContent(raw json.RawMessage, result *canonical.ServerToolResult) {
	var items []webSearchResultWire
	if sonic.Unmarshal(raw, &items) == nil {
		for _, item := range items {
			result.Results = append(result.Results, canonical.WebResult{
				URL:       item.URL,
				Title:     item.Title,
				PageAge:   item.PageAge,
				Encrypted: item.EncryptedContent,
			})
		}
		return
	}
	var failure serverToolErrorWire
	if sonic.Unmarshal(raw, &failure) == nil && failure.ErrorCode != "" {
		result.ErrorCode = failure.ErrorCode
	}
}

func decodeWebFetchContent(raw json.RawMessage, result *canonical.ServerToolResult) {
	var probe struct {
		Type      string `json:"type"`
		ErrorCode string `json:"error_code"`
	}
	if sonic.Unmarshal(raw, &probe) != nil {
		return
	}
	if probe.ErrorCode != "" {
		result.ErrorCode = probe.ErrorCode
		return
	}
	var fetched webFetchResultWire
	if sonic.Unmarshal(raw, &fetched) != nil {
		return
	}
	result.Document = &canonical.WebDocument{
		URL:         fetched.URL,
		Title:       fetched.Content.Title,
		MediaType:   fetched.Content.Source.MediaType,
		Text:        fetched.Content.Source.Data,
		RetrievedAt: fetched.RetrievedAt,
	}
}

func isServerToolBlock(cb canonical.ContentBlock) bool {
	return cb.Type == canonical.ContentTypeServerToolCall || cb.Type == canonical.ContentTypeServerToolResult
}

func nativeServerToolBlock(cb canonical.ContentBlock) (anthropicContentBlock, bool) {
	var native json.RawMessage
	switch {
	case cb.ServerToolCall != nil && cb.ServerToolCall.NativeProtocol == "anthropic":
		native = cb.ServerToolCall.Native
	case cb.ServerToolResult != nil && cb.ServerToolResult.NativeProtocol == "anthropic":
		native = cb.ServerToolResult.Native
	}
	if len(native) == 0 {
		return anthropicContentBlock{}, false
	}
	var block anthropicContentBlock
	if sonic.Unmarshal(native, &block) != nil {
		return anthropicContentBlock{}, false
	}
	return block, true
}

func encodeServerToolBlock(cb canonical.ContentBlock) (anthropicContentBlock, error) {
	if native, ok := nativeServerToolBlock(cb); ok {
		return native, nil
	}
	if call := cb.ServerToolCall; call != nil {
		input := call.Input
		if len(input) == 0 {
			input = json.RawMessage(`{}`)
		}
		return anthropicContentBlock{Type: blockServerToolUse, ID: call.ID, Name: serverToolName(call.Kind, call.Name), Input: input}, nil
	}
	result := cb.ServerToolResult
	if result == nil {
		return anthropicContentBlock{}, fmt.Errorf("anthropic encode server tool block: empty block")
	}
	content, err := serverToolResultContent(result)
	if err != nil {
		return anthropicContentBlock{}, err
	}
	blockType := blockWebSearchToolResult
	if result.Kind == canonical.ServerToolWebFetch {
		blockType = blockWebFetchToolResult
	}
	return anthropicContentBlock{Type: blockType, ToolUseID: result.CallID, Content: content}, nil
}

func serverToolName(kind canonical.ServerToolKind, name string) string {
	if kind == canonical.ServerToolWebFetch {
		return "web_fetch"
	}
	if kind == canonical.ServerToolWebSearch {
		return "web_search"
	}
	return name
}

func serverToolResultContent(result *canonical.ServerToolResult) (json.RawMessage, error) {
	if result.Kind == canonical.ServerToolWebFetch {
		if result.ErrorCode != "" || result.Document == nil {
			code := result.ErrorCode
			if code == "invalid_tool_input" || code == "" {
				code = "invalid_input"
			}
			return sonic.Marshal(serverToolErrorWire{Type: "web_fetch_tool_result_error", ErrorCode: code})
		}
		doc := result.Document
		mediaType := doc.MediaType
		if mediaType == "" {
			mediaType = "text/plain"
		}
		return sonic.Marshal(webFetchResultWire{
			Type:        "web_fetch_result",
			URL:         doc.URL,
			RetrievedAt: doc.RetrievedAt,
			Content: webFetchDocumentWire{
				Type:   "document",
				Source: webFetchDocSourceWire{Type: "text", MediaType: mediaType, Data: doc.Text},
				Title:  doc.Title,
			},
		})
	}
	if result.ErrorCode != "" {
		code := result.ErrorCode
		if code == "url_not_allowed" || code == "url_not_accessible" {
			code = "unavailable"
		}
		return sonic.Marshal(serverToolErrorWire{Type: "web_search_tool_result_error", ErrorCode: code})
	}
	items := make([]webSearchResultWire, 0, len(result.Results))
	for _, item := range result.Results {
		items = append(items, webSearchResultWire{
			Type:             "web_search_result",
			URL:              item.URL,
			Title:            item.Title,
			EncryptedContent: item.Encrypted,
			PageAge:          item.PageAge,
		})
	}
	return sonic.Marshal(items)
}

func citationRaw(citation canonical.Citation) (json.RawMessage, bool) {
	if len(citation.Raw) == 0 {
		return nil, false
	}
	switch citation.SourceProtocol {
	case "anthropic", canonical.CitationSourceGateway:
		return citation.Raw, true
	default:
		return nil, false
	}
}

func encodeTextWithCitations(cb canonical.ContentBlock) ([]anthropicContentBlock, error) {
	var ranged []canonical.Citation
	for _, citation := range cb.Citations {
		if citation.SourceProtocol == canonical.CitationSourceGateway && citation.HasRange {
			ranged = append(ranged, citation)
		}
	}
	if len(ranged) == 0 {
		block := anthropicContentBlock{Type: "text", Text: cb.Text}
		citations, err := encodeAnthropicCitations(cb.Citations)
		if err != nil {
			return nil, err
		}
		block.Citations = citations
		return []anthropicContentBlock{block}, nil
	}
	sort.SliceStable(ranged, func(i, j int) bool { return ranged[i].StartIndex < ranged[j].StartIndex })
	runes := []rune(cb.Text)
	var out []anthropicContentBlock
	pos := 0
	for i := 0; i < len(ranged); {
		start, end := canonical.CitationSpan(ranged[i], cb.Text)
		if start < pos {
			start = pos
		}
		if end < start {
			end = start
		}
		group := []canonical.Citation{ranged[i]}
		j := i + 1
		for j < len(ranged) && ranged[j].StartIndex == ranged[i].StartIndex && ranged[j].EndIndex == ranged[i].EndIndex {
			group = append(group, ranged[j])
			j++
		}
		if start > pos {
			out = append(out, anthropicContentBlock{Type: "text", Text: string(runes[pos:start])})
		}
		citations, err := encodeAnthropicCitations(group)
		if err != nil {
			return nil, err
		}
		out = append(out, anthropicContentBlock{Type: "text", Text: string(runes[start:end]), Citations: citations})
		pos = end
		i = j
	}
	if pos < len(runes) {
		out = append(out, anthropicContentBlock{Type: "text", Text: string(runes[pos:])})
	}
	return out, nil
}

func (e *anthropicStreamEncoder) encodeServerToolEvent(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	var out []protocol.EncodedStreamEvent
	for _, cb := range evt.ContentDelta {
		switch {
		case cb.Type == canonical.ContentTypeServerToolCall && cb.ServerToolCall != nil:
			call := cb.ServerToolCall
			if call.ID == e.serverToolID {
				continue
			}
			e.serverToolID = call.ID
			out = append(out, e.openBlock("server_tool", map[string]any{
				"type":  blockServerToolUse,
				"id":    call.ID,
				"name":  serverToolName(call.Kind, call.Name),
				"input": map[string]any{},
			})...)
			input := string(call.Input)
			if input == "" {
				input = "{}"
			}
			out = append(out, e.blockDelta(map[string]any{"type": "input_json_delta", "partial_json": input}))
			out = append(out, e.closeOpenBlock()...)
		case cb.Type == canonical.ContentTypeServerToolResult && cb.ServerToolResult != nil:
			block, err := encodeServerToolBlock(cb)
			if err != nil {
				return nil, err
			}
			out = append(out, e.openBlock("server_tool", map[string]any{
				"type":        block.Type,
				"tool_use_id": block.ToolUseID,
				"content":     block.Content,
			})...)
			out = append(out, e.closeOpenBlock()...)
		}
	}
	return out, nil
}

func (e *anthropicStreamEncoder) encodeCitations(evt *canonical.StreamEvent) []protocol.EncodedStreamEvent {
	if !e.blockOpen || e.blockKind != anthropicBlockText {
		return nil
	}
	var out []protocol.EncodedStreamEvent
	for _, citation := range evt.Citations {
		raw, ok := citationRaw(citation)
		if !ok {
			continue
		}
		out = append(out, e.blockDelta(map[string]any{"type": "citations_delta", "citation": raw}))
	}
	if len(out) == 0 {
		return nil
	}
	return append(out, e.closeOpenBlock()...)
}

func hasServerToolContent(evt *canonical.StreamEvent) bool {
	for _, cb := range evt.ContentDelta {
		if isServerToolBlock(cb) {
			return true
		}
	}
	return false
}
