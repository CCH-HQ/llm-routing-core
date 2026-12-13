package openairesponses

import (
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
)

var _ protocol.StreamOutputReader = (*Adapter)(nil)

// ReadStreamOutput handles read stream output.
func (a *Adapter) ReadStreamOutput(eventType string, data []byte) []protocol.StreamOutputFragment {
	if !jsonfacts.Readable(data) {
		return nil
	}
	root := gjson.Parse(jsonfacts.BodyView(data))
	typ := root.Get("type").String()
	if typ == "" {
		typ = eventType
	}
	itemKey := "item/" + root.Get("item_id").String()
	switch typ {
	case "response.output_text.delta", "response.refusal.delta":
		return []protocol.StreamOutputFragment{{
			Key:  itemKey + "/" + root.Get("content_index").Raw,
			Type: canonical.ContentTypeText,
			Text: root.Get("delta").String(),
		}}
	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta", "response.reasoning.delta":
		return []protocol.StreamOutputFragment{{Key: "reasoning/" + root.Get("item_id").String(), Type: canonical.ContentTypeReasoning, Text: root.Get("delta").String()}}
	case "response.output_item.added":
		item := root.Get("item")
		switch item.Get("type").String() {
		case "function_call":
			return []protocol.StreamOutputFragment{{Key: "item/" + item.Get("id").String(), Type: canonical.ContentTypeToolCall, Name: item.Get("name").String(), Text: item.Get("arguments").String()}}
		case "custom_tool_call":
			return []protocol.StreamOutputFragment{{Key: "item/" + item.Get("id").String(), Type: canonical.ContentTypeToolCall, Name: item.Get("name").String(), Text: item.Get("input").String()}}
		}
	case "response.function_call_arguments.delta", "response.custom_tool_call_input.delta":
		return []protocol.StreamOutputFragment{{Key: itemKey, Type: canonical.ContentTypeToolCall, Text: root.Get("delta").String()}}
	}
	return nil
}
