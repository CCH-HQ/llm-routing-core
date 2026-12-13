// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

// ReadStreamOutput handles read stream output.
func ReadStreamOutput(event string, data []byte) []structure.OutputFragment {
	if !gjson.ValidBytes(data) {
		return nil
	}
	root := gjson.Parse(jsonview.Of(data))
	typ := root.Get("type").String()
	if typ == "" {
		typ = event
	}
	itemKey := "item/" + root.Get("item_id").String()
	switch typ {
	case "response.output_text.delta", "response.refusal.delta":
		return []structure.OutputFragment{{Key: itemKey + "/" + root.Get("content_index").Raw, Kind: structure.OutputText, Text: root.Get("delta").String()}}
	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta", "response.reasoning.delta":
		return []structure.OutputFragment{{Key: "reasoning/" + root.Get("item_id").String(), Kind: structure.OutputReasoning, Text: root.Get("delta").String()}}
	case "response.output_item.added":
		item := root.Get("item")
		switch item.Get("type").String() {
		case "function_call":
			return []structure.OutputFragment{{Key: "item/" + item.Get("id").String(), Kind: structure.OutputToolCall, Name: item.Get("name").String(), Text: item.Get("arguments").String()}}
		case "custom_tool_call":
			return []structure.OutputFragment{{Key: "item/" + item.Get("id").String(), Kind: structure.OutputToolCall, Name: item.Get("name").String(), Text: item.Get("input").String()}}
		}
	case "response.function_call_arguments.delta", "response.custom_tool_call_input.delta":
		return []structure.OutputFragment{{Key: itemKey, Kind: structure.OutputToolCall, Text: root.Get("delta").String()}}
	}
	return nil
}
