// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent

import (
	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

var sortedSonic = sonic.Config{SortMapKeys: true}.Froze()

// ReadStreamOutput handles read stream output.
func ReadStreamOutput(_ string, data []byte) []structure.OutputFragment {
	if !gjson.ValidBytes(data) {
		return nil
	}
	root := gjson.Parse(jsonview.Of(data))
	var out []structure.OutputFragment
	root.Get("candidates").ForEach(func(position, candidate gjson.Result) bool {
		index := candidate.Get("index").Raw
		if index == "" {
			index = position.Raw
		}
		prefix := "candidate/" + index
		candidate.Get("content.parts").ForEach(func(_, part gjson.Result) bool {
			call := part.Get("functionCall")
			if !call.IsObject() {
				call = part.Get("function_call")
			}
			text := part.Get("text").String()
			switch {
			case part.Get("thought").Type == gjson.True:
				out = append(out, structure.OutputFragment{Key: prefix + "/reasoning", Kind: structure.OutputReasoning, Text: text})
			case text != "":
				out = append(out, structure.OutputFragment{Key: prefix + "/text", Kind: structure.OutputText, Text: text})
			case call.IsObject():
				out = append(out, structure.OutputFragment{Kind: structure.OutputToolCall, Name: call.Get("name").String(), Text: sortedArgs(call.Get("args"))})
			}
			return true
		})
		return true
	})
	return out
}

func sortedArgs(v gjson.Result) string {
	if !v.IsObject() {
		return "null"
	}
	var decoded map[string]any
	if err := sonic.UnmarshalString(v.Raw, &decoded); err != nil {
		return "null"
	}
	out, err := sortedSonic.Marshal(decoded)
	if err != nil {
		return "null"
	}
	return string(out)
}
