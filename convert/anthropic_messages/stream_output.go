// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages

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
	key := "block/" + root.Get("index").Raw
	switch root.Get("type").String() {
	case "content_block_start":
		block := root.Get("content_block")
		switch block.Get("type").String() {
		case "text":
			return []structure.OutputFragment{{Key: key, Kind: structure.OutputText, Text: block.Get("text").String()}}
		case "thinking":
			return []structure.OutputFragment{{Key: key, Kind: structure.OutputReasoning, Text: block.Get("thinking").String()}}
		case "tool_use", "server_tool_use":
			return []structure.OutputFragment{{Key: key, Kind: structure.OutputToolCall, Name: block.Get("name").String()}}
		}
	case "content_block_delta":
		delta := root.Get("delta")
		switch delta.Get("type").String() {
		case "text_delta":
			return []structure.OutputFragment{{Key: key, Kind: structure.OutputText, Text: delta.Get("text").String()}}
		case "thinking_delta":
			return []structure.OutputFragment{{Key: key, Kind: structure.OutputReasoning, Text: delta.Get("thinking").String()}}
		case "input_json_delta":
			return []structure.OutputFragment{{Key: key, Kind: structure.OutputToolCall, Text: delta.Get("partial_json").String()}}
		}
	}
	return nil
}
