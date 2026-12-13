// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clienttemplate

import (
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

type interactionsAdapter struct{}

func (interactionsAdapter) EndpointID() string        { return EndpointGoogleInteractions }
func (interactionsAdapter) TraceProtocol() string     { return "google_interactions" }
func (interactionsAdapter) EntriesKey() string        { return "input" }
func (interactionsAdapter) ContentKey() string        { return "content" }
func (interactionsAdapter) ContinuationField() string { return "previous_interaction_id" }

func (interactionsAdapter) ExtractModel(_ string, doc *jsondoc.Doc) (ModelSpec, error) {
	return extractBodyModel(doc)
}

func (interactionsAdapter) ReplaceModelPath(_ ModelSpec, origPath, _ string) string {
	return origPath
}

func (interactionsAdapter) ExtractResponseID(mergedResp *jsondoc.Doc) string {
	if mergedResp == nil {
		return ""
	}
	return mergedResp.Root().Get("id").Str()
}

func (interactionsAdapter) IsModelOutputEntry(entry jsondoc.Value) bool {
	if !entry.IsObject() {
		return false
	}
	if entry.Get("role").Equal("model") || entry.Get("role").Equal("assistant") {
		return true
	}
	switch entry.Get("type").Str() {
	case "model_output", "thought", "function_call", "processing_call", "processing_result",
		"google_search_call", "google_search_result",
		"code_execution_call", "code_execution_result",
		"url_context_call", "url_context_result",
		"file_search_call", "file_search_result",
		"google_maps_call", "google_maps_result",
		"mcp_server_tool_call", "mcp_server_tool_result":
		return true
	default:
		return false
	}
}

func (interactionsAdapter) ExtractResponseItems(mergedResp *jsondoc.Doc) ([]respHistoryItem, error) {
	if mergedResp == nil || !mergedResp.Root().IsObject() {
		return nil, newError(ErrCodeOutputShapeUnexplained, "", "interactions response is not a JSON object")
	}
	root := mergedResp.Root()
	arr := root.Get("steps")
	if !arr.IsArray() {
		arr = root.Get("outputs")
	}
	if !arr.IsArray() {
		return nil, newError(ErrCodeOutputShapeUnexplained, "/steps", "interactions response missing steps/outputs array")
	}
	var items []respHistoryItem
	for elem := range arr.Elements() {
		if !elem.IsObject() {
			continue
		}
		typ := elem.Get("type").Str()
		if typ == "" && elem.Get("role").Exists() {
			typ = "role_turn"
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

func (interactionsAdapter) AllowConstantOutputField(itemType, blockType, field string, val jsondoc.Value) bool {
	if blockType == "" {
		switch field {
		case "type":
			return val.Equal(itemType) || val.Equal("model_output")
		case "role":
			return val.Equal("model") || val.Equal("assistant")
		case "summary":
			return itemType == "thought" && isNullOrEmptyArray(val)
		}
		return false
	}
	switch field {
	case "type":
		return val.Equal("text") || val.Equal(blockType)
	case "annotations":
		return isNullOrEmptyArray(val)
	}
	return false
}

func (interactionsAdapter) ExtractTextFromBlock(block jsondoc.Value) (string, string, bool) {
	if !block.IsObject() {
		return "", "", false
	}
	if block.Get("type").Equal("text") {
		t := block.Get("text")
		if t.IsString() {
			return t.Str(), "text", true
		}
	}
	return "", "", false
}
