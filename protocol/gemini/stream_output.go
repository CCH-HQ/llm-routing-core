package gemini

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
	root.Get("candidates").ForEach(func(position, candidate gjson.Result) bool {
		index := candidate.Get("index").Raw
		if index == "" {
			index = position.Raw
		}
		prefix := "candidate/" + index
		candidate.Get("content.parts").ForEach(func(_, part gjson.Result) bool {
			call := firstObject(part.Get("functionCall"), part.Get("function_call"))
			text := part.Get("text").String()
			switch {
			case part.Get("thought").Type == gjson.True:
				out = append(out, protocol.StreamOutputFragment{Key: prefix + "/reasoning", Type: canonical.ContentTypeReasoning, Text: text})
			case text != "":
				out = append(out, protocol.StreamOutputFragment{Key: prefix + "/text", Type: canonical.ContentTypeText, Text: text})
			case call.Exists():
				out = append(out, protocol.StreamOutputFragment{
					Type: canonical.ContentTypeToolCall,
					Name: call.Get("name").String(),
					Text: geminiCanonicalMapJSON(call.Get("args")),
				})
			}
			return true
		})
		return true
	})
	return out
}
