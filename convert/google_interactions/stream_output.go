// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googleinteractions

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
	v := gjson.Parse(jsonview.Of(data))
	eventType := v.Get("event_type").String()
	if eventType == "" {
		eventType = event
	}
	key := "step/" + v.Get("index").Raw
	switch eventType {
	case "step.start":
		s := v.Get("step")
		switch s.Get("type").String() {
		case stepFunctionCall:
			return []structure.OutputFragment{{Key: key, Kind: structure.OutputToolCall, Name: s.Get("name").String()}}
		case stepModelOutput:
			if text := s.Get("content.0.text").String(); text != "" {
				return []structure.OutputFragment{{Key: key, Kind: structure.OutputText, Text: text}}
			}
		case stepThought:
			var out []structure.OutputFragment
			for _, item := range s.Get("summary").Array() {
				if t := item.Get("text").String(); t != "" {
					out = append(out, structure.OutputFragment{Key: key, Kind: structure.OutputReasoning, Text: t})
				}
			}
			return out
		}
	case "step.delta":
		d := v.Get("delta")
		switch d.Get("type").String() {
		case "text":
			return []structure.OutputFragment{{Key: key, Kind: structure.OutputText, Text: d.Get("text").String()}}
		case "thought_summary":
			return []structure.OutputFragment{{Key: key, Kind: structure.OutputReasoning, Text: d.Get("content.text").String()}}
		case "arguments_delta":
			if args := d.Get("arguments"); args.Type == gjson.String && args.Str != "" {
				return []structure.OutputFragment{{Key: key, Kind: structure.OutputToolCall, Text: args.Str}}
			}
		}
	}
	return nil
}
