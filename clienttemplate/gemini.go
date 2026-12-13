// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clienttemplate

import (
	"net/url"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

type geminiAdapter struct{}

func (geminiAdapter) EndpointID() string        { return EndpointGeminiGenerate }
func (geminiAdapter) TraceProtocol() string     { return "gemini" }
func (geminiAdapter) EntriesKey() string        { return "contents" }
func (geminiAdapter) ContentKey() string        { return "parts" }
func (geminiAdapter) ContinuationField() string { return "" }

func (geminiAdapter) ExtractModel(path string, _ *jsondoc.Doc) (ModelSpec, error) {
	prefix, model, suffix, ok := splitGeminiModelPath(path)
	if !ok {
		return ModelSpec{}, newError(ErrCodeTurnFormUnexplained, "", "gemini path missing models/{model} segment: "+path)
	}
	return ModelSpec{
		Location:      "path",
		RecordedModel: model,
		PathPrefix:    prefix,
		PathSuffix:    suffix,
	}, nil
}

func (geminiAdapter) ReplaceModelPath(spec ModelSpec, origPath, newModel string) string {
	if newModel == "" || newModel == spec.RecordedModel {
		return origPath
	}
	cleanModel := strings.TrimPrefix(newModel, "models/")
	if spec.PathPrefix != "" || spec.PathSuffix != "" {
		return spec.PathPrefix + url.PathEscape(cleanModel) + spec.PathSuffix
	}
	if prefix, _, suffix, ok := splitGeminiModelPath(origPath); ok {
		return prefix + url.PathEscape(cleanModel) + suffix
	}
	return origPath
}

func splitGeminiModelPath(path string) (prefix, model, suffix string, ok bool) {
	const marker = "/models/"
	idx := strings.LastIndex(path, marker)
	var modelStart int
	if idx >= 0 {
		modelStart = idx + len(marker)
	} else if strings.HasPrefix(path, "models/") {
		modelStart = len("models/")
	} else {
		return "", "", "", false
	}
	rest := path[modelStart:]
	endRel := strings.IndexAny(rest, ":/")
	if endRel < 0 {
		endRel = len(rest)
	}
	if endRel == 0 {
		return "", "", "", false
	}
	rawModel := rest[:endRel]
	decoded, err := url.PathUnescape(rawModel)
	if err != nil {
		decoded = rawModel
	}
	return path[:modelStart], decoded, rest[endRel:], true
}

func (geminiAdapter) ExtractResponseID(mergedResp *jsondoc.Doc) string {
	if mergedResp == nil {
		return ""
	}
	return mergedResp.Root().Get("responseId").Str()
}

func (geminiAdapter) IsModelOutputEntry(entry jsondoc.Value) bool {
	return entry.IsObject() && entry.Get("role").Equal("model")
}

func (geminiAdapter) ExtractResponseItems(mergedResp *jsondoc.Doc) ([]respHistoryItem, error) {
	if mergedResp == nil || !mergedResp.Root().IsObject() {
		return nil, newError(ErrCodeOutputShapeUnexplained, "", "gemini response is not a JSON object")
	}
	candidates := mergedResp.Root().Get("candidates")
	if !candidates.IsArray() || candidates.Len() == 0 {
		return nil, newError(ErrCodeOutputShapeUnexplained, "/candidates", "gemini response missing candidates[0]")
	}
	content := candidates.Index(0).Get("content")
	if !content.IsObject() {
		return nil, newError(ErrCodeOutputShapeUnexplained, "/candidates/0/content", "gemini response missing candidates[0].content")
	}
	var fields []orderedKV
	hasRole := false
	for k, v := range content.Members() {
		if k == "role" {
			hasRole = true
		}
		fields = append(fields, orderedKV{Key: k, Raw: v.Raw()})
	}
	if !hasRole {
		fields = append([]orderedKV{{Key: "role", Raw: marshalJSONString("model")}}, fields...)
	}
	raw := marshalOrderedObject(fields)
	doc, err := jsondoc.New(raw)
	if err != nil {
		return nil, err
	}
	return []respHistoryItem{{
		SourceType: "content",
		Raw:        raw,
		Value:      doc.Root(),
	}}, nil
}

func (geminiAdapter) AllowConstantOutputField(_, blockType, field string, val jsondoc.Value) bool {
	if blockType == "" {
		return field == "role" && val.Equal("model")
	}
	if field == "thought" && val.Kind() == jsondoc.False {
		return true
	}
	return false
}

func (geminiAdapter) ExtractTextFromBlock(block jsondoc.Value) (string, string, bool) {
	if !block.IsObject() {
		return "", "", false
	}
	t := block.Get("text")
	if t.IsString() && !block.Get("thought").Exists() {
		return t.Str(), "text", true
	}
	if t.IsString() {
		if b, ok := block.Get("thought").Bool(); !ok || !b {
			return t.Str(), "text", true
		}
	}
	return "", "", false
}
