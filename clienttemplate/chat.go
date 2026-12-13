// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clienttemplate

import (
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

type chatAdapter struct{}

func (chatAdapter) EndpointID() string        { return EndpointOpenAIChat }
func (chatAdapter) TraceProtocol() string     { return "openaicompat" }
func (chatAdapter) EntriesKey() string        { return "messages" }
func (chatAdapter) ContentKey() string        { return "content" }
func (chatAdapter) ContinuationField() string { return "" }

func (chatAdapter) ExtractModel(_ string, doc *jsondoc.Doc) (ModelSpec, error) {
	return extractBodyModel(doc)
}

func (chatAdapter) ReplaceModelPath(_ ModelSpec, origPath, _ string) string {
	return origPath
}

func (chatAdapter) ExtractResponseID(mergedResp *jsondoc.Doc) string {
	if mergedResp == nil {
		return ""
	}
	return mergedResp.Root().Get("id").Str()
}

func (chatAdapter) IsModelOutputEntry(entry jsondoc.Value) bool {
	return entry.IsObject() && entry.Get("role").Equal("assistant")
}

func (chatAdapter) ExtractResponseItems(mergedResp *jsondoc.Doc) ([]respHistoryItem, error) {
	if mergedResp == nil || !mergedResp.Root().IsObject() {
		return nil, newError(ErrCodeOutputShapeUnexplained, "", "chat completions response is not a JSON object")
	}
	choices := mergedResp.Root().Get("choices")
	if !choices.IsArray() || choices.Len() == 0 {
		return nil, newError(ErrCodeOutputShapeUnexplained, "/choices", "chat completions response missing choices[0]")
	}
	msg := choices.Index(0).Get("message")
	if !msg.IsObject() {
		return nil, newError(ErrCodeOutputShapeUnexplained, "/choices/0/message", "chat completions response missing choices[0].message")
	}
	var fields []orderedKV
	hasRole := false
	for k, v := range msg.Members() {
		if k == "role" {
			hasRole = true
		}
		fields = append(fields, orderedKV{Key: k, Raw: v.Raw()})
	}
	if !hasRole {
		fields = append([]orderedKV{{Key: "role", Raw: marshalJSONString("assistant")}}, fields...)
	}
	raw := marshalOrderedObject(fields)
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

func (chatAdapter) AllowConstantOutputField(_, blockType, field string, val jsondoc.Value) bool {
	if blockType == "" {
		switch field {
		case "role":
			return val.Equal("assistant")
		case "refusal", "annotations", "tool_calls", "audio":
			return isNullOrEmptyArray(val)
		}
		return false
	}
	return field == "type" && (val.Equal("text") || val.Equal(blockType))
}

func (chatAdapter) ExtractTextFromBlock(block jsondoc.Value) (string, string, bool) {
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
