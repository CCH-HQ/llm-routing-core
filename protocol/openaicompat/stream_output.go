package openaicompat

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
	var out []protocol.StreamOutputFragment
	root.Get("choices").ForEach(func(position, choice gjson.Result) bool {
		index := choice.Get("index").Raw
		if index == "" {
			index = position.Raw
		}
		prefix := "choice/" + index
		delta := choice.Get("delta")
		if text := delta.Get("content"); text.Type == gjson.String && text.String() != "" {
			out = append(out, protocol.StreamOutputFragment{Key: prefix + "/text", Type: canonical.ContentTypeText, Text: text.String()})
		}
		reasoning := delta.Get("reasoning_content")
		if reasoning.Type != gjson.String || reasoning.String() == "" {
			reasoning = delta.Get("reasoning")
		}
		if reasoning.Type == gjson.String && reasoning.String() != "" {
			out = append(out, protocol.StreamOutputFragment{Key: prefix + "/reasoning", Type: canonical.ContentTypeReasoning, Text: reasoning.String()})
		}
		delta.Get("tool_calls").ForEach(func(callPosition, call gjson.Result) bool {
			callIndex := call.Get("index").Raw
			if callIndex == "" {
				callIndex = callPosition.Raw
			}
			fn := call.Get("function")
			out = append(out, protocol.StreamOutputFragment{
				Key:  prefix + "/tool/" + callIndex,
				Type: canonical.ContentTypeToolCall,
				Name: fn.Get("name").String(),
				Text: fn.Get("arguments").String(),
			})
			return true
		})
		return true
	})
	return out
}
