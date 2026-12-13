// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clienttemplate

import (
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

type anthropicAdapter struct{}

func (anthropicAdapter) EndpointID() string        { return EndpointAnthropicMessages }
func (anthropicAdapter) TraceProtocol() string     { return "anthropic" }
func (anthropicAdapter) EntriesKey() string        { return "messages" }
func (anthropicAdapter) ContentKey() string        { return "content" }
func (anthropicAdapter) ContinuationField() string { return "" }

func (anthropicAdapter) ExtractModel(_ string, doc *jsondoc.Doc) (ModelSpec, error) {
	return extractBodyModel(doc)
}

func (anthropicAdapter) ReplaceModelPath(_ ModelSpec, origPath, _ string) string {
	return origPath
}

func (anthropicAdapter) ExtractResponseID(mergedResp *jsondoc.Doc) string {
	if mergedResp == nil {
		return ""
	}
	return mergedResp.Root().Get("id").Str()
}

func (anthropicAdapter) IsModelOutputEntry(entry jsondoc.Value) bool {
	return entry.IsObject() && entry.Get("role").Equal("assistant")
}

func (anthropicAdapter) ExtractResponseItems(mergedResp *jsondoc.Doc) ([]respHistoryItem, error) {
	if mergedResp == nil || !mergedResp.Root().IsObject() {
		return nil, newError(ErrCodeOutputShapeUnexplained, "", "anthropic response is not a JSON object")
	}
	root := mergedResp.Root()
	role := root.Get("role").Str()
	if role == "" {
		role = "assistant"
	}
	content := root.Get("content")
	if !content.Exists() {
		return nil, newError(ErrCodeOutputShapeUnexplained, "/content", "anthropic response missing content")
	}
	raw := marshalOrderedObject([]orderedKV{
		{Key: "role", Raw: marshalJSONString(role)},
		{Key: "content", Raw: content.Raw()},
	})
	doc, err := jsondoc.New(raw)
	if err != nil {
		return nil, err
	}
	return []respHistoryItem{{
		SourceType: "message",
		Raw:        raw,
		Value:      doc.Root(),
	}}, nil
}

func (anthropicAdapter) AllowConstantOutputField(_, blockType, field string, val jsondoc.Value) bool {
	if blockType == "" {
		return field == "role" && val.Equal("assistant")
	}
	switch field {
	case "type":
		return val.Equal("text") || val.Equal(blockType)
	case "citations":
		return isNullOrEmptyArray(val)
	}
	return false
}

func (anthropicAdapter) ExtractTextFromBlock(block jsondoc.Value) (string, string, bool) {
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
