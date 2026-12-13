// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clienttemplate

import (
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

type responsesAdapter struct{}

func (responsesAdapter) EndpointID() string        { return EndpointOpenAIResponses }
func (responsesAdapter) TraceProtocol() string     { return "openairesponses" }
func (responsesAdapter) EntriesKey() string        { return "input" }
func (responsesAdapter) ContentKey() string        { return "content" }
func (responsesAdapter) ContinuationField() string { return "previous_response_id" }

func (responsesAdapter) ExtractModel(_ string, doc *jsondoc.Doc) (ModelSpec, error) {
	return extractBodyModel(doc)
}

func (responsesAdapter) ReplaceModelPath(_ ModelSpec, origPath, _ string) string {
	return origPath
}

func (responsesAdapter) ExtractResponseID(mergedResp *jsondoc.Doc) string {
	if mergedResp == nil {
		return ""
	}
	root := mergedResp.Root()
	if id := root.Get("id").Str(); id != "" {
		return id
	}
	return root.Get("response").Get("id").Str()
}

func (responsesAdapter) IsModelOutputEntry(entry jsondoc.Value) bool {
	if !entry.IsObject() {
		return false
	}
	typ := entry.Get("type").Str()
	role := entry.Get("role").Str()
	if typ == "" && role != "" {
		typ = "message"
	}
	switch typ {
	case "message":
		return role == "assistant"
	case "reasoning", "function_call", "custom_tool_call", "web_search_call",
		"file_search_call", "code_interpreter_call", "computer_call",
		"local_shell_call", "mcp_call", "shell_call", "apply_patch_call",
		"image_generation_call", "compaction":
		return true
	default:
		return false
	}
}

func (responsesAdapter) ExtractResponseItems(mergedResp *jsondoc.Doc) ([]respHistoryItem, error) {
	if mergedResp == nil || !mergedResp.Root().IsObject() {
		return nil, newError(ErrCodeOutputShapeUnexplained, "", "responses payload is not a JSON object")
	}
	root := mergedResp.Root()
	output := root.Get("output")
	if !output.Exists() {
		if inner := root.Get("response"); inner.IsObject() {
			output = inner.Get("output")
		}
	}
	if !output.IsArray() {
		return nil, newError(ErrCodeOutputShapeUnexplained, "/output", "responses payload missing output array")
	}
	var items []respHistoryItem
	for elem := range output.Elements() {
		if !elem.IsObject() {
			continue
		}
		typ := elem.Get("type").Str()
		if typ == "" && elem.Get("role").Exists() {
			typ = "message"
		}
		rawCopy := append([]byte(nil), elem.Raw()...)
		doc, err := jsondoc.New(rawCopy)
		if err != nil {
			return nil, err
		}
		items = append(items, respHistoryItem{
			SourceType: typ,
			Raw:        rawCopy,
			Value:      doc.Root(),
		})
	}
	return items, nil
}

func (responsesAdapter) AllowConstantOutputField(itemType, blockType, field string, val jsondoc.Value) bool {
	if blockType == "" {
		switch field {
		case "type":
			return val.Equal(itemType) || (itemType == "message" && val.Equal("message"))
		case "role":
			return itemType == "message" && val.Equal("assistant")
		case "status":
			return val.Equal("completed")
		case "summary":
			return itemType == "reasoning" && isNullOrEmptyArray(val)
		}
		return false
	}
	switch field {
	case "type":
		return val.Equal("output_text") || val.Equal("text") || val.Equal(blockType)
	case "annotations", "logprobs":
		return isNullOrEmptyArray(val)
	}
	return false
}

func (responsesAdapter) ExtractTextFromBlock(block jsondoc.Value) (string, string, bool) {
	if !block.IsObject() {
		return "", "", false
	}
	switch block.Get("type").Str() {
	case "input_text", "output_text", "text", "summary_text":
		t := block.Get("text")
		if t.IsString() {
			return t.Str(), "text", true
		}
	}
	return "", "", false
}
