// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat

import (
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

// ReadStreamOutput handles read stream output.
func ReadStreamOutput(_ string, data []byte) []structure.OutputFragment {
	if !gjson.ValidBytes(data) {
		return nil
	}
	root := gjson.Parse(jsonview.Of(data))
	var out []structure.OutputFragment
	root.Get("choices").ForEach(func(position, choice gjson.Result) bool {
		index := choice.Get("index").Raw
		if index == "" {
			index = position.Raw
		}
		prefix := "choice/" + index
		delta := choice.Get("delta")
		if text := delta.Get("content"); text.Type == gjson.String && text.Str != "" {
			out = append(out, structure.OutputFragment{Key: prefix + "/text", Kind: structure.OutputText, Text: text.Str})
		}
		if text, ok := reasoningText(delta); ok {
			out = append(out, structure.OutputFragment{Key: prefix + "/reasoning", Kind: structure.OutputReasoning, Text: text})
		}
		delta.Get("tool_calls").ForEach(func(callPosition, call gjson.Result) bool {
			callIndex := call.Get("index").Raw
			if callIndex == "" {
				callIndex = callPosition.Raw
			}
			fn := call.Get("function")
			out = append(out, structure.OutputFragment{
				Key:  prefix + "/tool/" + callIndex,
				Kind: structure.OutputToolCall,
				Name: fn.Get("name").String(),
				Text: fn.Get("arguments").String(),
			})
			return true
		})
		return true
	})
	return out
}
