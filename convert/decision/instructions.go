// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package decision

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func decodeInstructionParts(parts gjson.Result) (text string, raw json.RawMessage, err error) {
	var b strings.Builder
	for i, part := range parts.Array() {
		piece := ""
		switch part.Get("type").Str {
		case "input_text":
			piece = part.Get("text").Str
		case "input_json":
			data := part.Get("data")
			if !data.IsObject() && !data.IsArray() {
				return "", nil, fmt.Errorf("instructions[%d].data must be an object or an array", i)
			}
			piece = string(compactJSON(data.Raw))
		case "input_image":
			continue
		default:
			return "", nil, fmt.Errorf("instructions[%d] has unknown part type %q", i, part.Get("type").Str)
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(piece)
	}
	return b.String(), compactJSON(parts.Raw), nil
}

func compactJSON(raw string) json.RawMessage {
	var out bytes.Buffer
	if err := json.Compact(&out, []byte(raw)); err != nil {
		return json.RawMessage(raw)
	}
	return out.Bytes()
}

// InstructionImageUnsupported handles instruction image unsupported.
func InstructionImageUnsupported(questions []composite.DecisionQuestion, target string) error {
	for _, question := range questions {
		if len(question.Facts.InstructionParts) == 0 {
			continue
		}
		for _, part := range gjson.ParseBytes(question.Facts.InstructionParts).Array() {
			if part.Get("type").Str == "input_image" {
				return &structure.UnsupportedError{
					Field:  "questions[].instructions",
					Reason: fmt.Sprintf("question %q has an image in its instructions, and %s question instructions are text only", question.Name, target),
				}
			}
		}
	}
	return nil
}
