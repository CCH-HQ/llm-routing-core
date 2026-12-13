package anthropic

import (
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
)

var _ protocol.StreamOutputReader = (*Adapter)(nil)

// ReadStreamOutput handles read stream output.
func (a *Adapter) ReadStreamOutput(_ string, data []byte) []protocol.StreamOutputFragment {
	if !jsonfacts.Readable(data) {
		return nil
	}
	root := gjson.Parse(jsonfacts.BodyView(data))
	key := "block/" + root.Get("index").Raw
	switch root.Get("type").String() {
	case "content_block_start":
		block := root.Get("content_block")
		switch block.Get("type").String() {
		case "text":
			return []protocol.StreamOutputFragment{{Key: key, Type: canonical.ContentTypeText, Text: block.Get("text").String()}}
		case "thinking":
			return []protocol.StreamOutputFragment{{Key: key, Type: canonical.ContentTypeReasoning, Text: block.Get("thinking").String()}}
		case "tool_use", "server_tool_use":
			return []protocol.StreamOutputFragment{{Key: key, Type: canonical.ContentTypeToolCall, Name: block.Get("name").String()}}
		}
	case "content_block_delta":
		delta := root.Get("delta")
		switch delta.Get("type").String() {
		case "text_delta":
			return []protocol.StreamOutputFragment{{Key: key, Type: canonical.ContentTypeText, Text: delta.Get("text").String()}}
		case "thinking_delta":
			return []protocol.StreamOutputFragment{{Key: key, Type: canonical.ContentTypeReasoning, Text: delta.Get("thinking").String()}}
		case "input_json_delta":
			return []protocol.StreamOutputFragment{{Key: key, Type: canonical.ContentTypeToolCall, Text: delta.Get("partial_json").String()}}
		}
	}
	return nil
}
