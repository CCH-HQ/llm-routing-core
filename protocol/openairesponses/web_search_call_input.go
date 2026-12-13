package openairesponses

import (
	"encoding/json"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

const (
	webSearchCallItemType = "web_search_call"

	protocolName = "openairesponses"
)

// DecodeWebSearchCallInput decodes web search call input from wire format.
func DecodeWebSearchCallInput(raw json.RawMessage) canonical.ContentBlock {
	item := gjson.ParseBytes(raw)
	id := item.Get("id").String()
	action := item.Get("action")
	call := &canonical.ServerToolCall{
		ID:             id,
		Kind:           canonical.ServerToolWebSearch,
		Name:           "web_search",
		Action:         action.Get("type").String(),
		ExecutedBy:     canonical.ServerToolExecutedByUpstream,
		Native:         append(json.RawMessage(nil), raw...),
		NativeProtocol: protocolName,
	}
	input := map[string]string{"query": action.Get("query").String()}
	if call.Action == "open_page" || call.Action == "find_in_page" {
		call.Kind = canonical.ServerToolWebFetch
		input = map[string]string{"url": action.Get("url").String()}
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		panic("openairesponses: encode web_search_call input: " + err.Error())
	}
	call.Input = encoded
	if _, gateway := canonical.GatewayCallIDOfResponsesItem(id); gateway {
		call.ExecutedBy = canonical.ServerToolExecutedByGateway
	}
	return canonical.ContentBlock{Type: canonical.ContentTypeServerToolCall, ItemID: id, ServerToolCall: call}
}

func nativeWebSearchCallItem(block canonical.ContentBlock) (json.RawMessage, bool) {
	call := block.ServerToolCall
	if block.Type != canonical.ContentTypeServerToolCall || call == nil || call.NativeProtocol != protocolName || len(call.Native) == 0 {
		return nil, false
	}
	return call.Native, true
}
