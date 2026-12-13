// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package decision

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

const (
	HeaderTypeSafeImages      = "TypeSafe-Danger-Zone-Images"
	HeaderTypeSafeLongContext = "TypeSafe-Danger-Zone-Long-Context"
)

const (
	systemOneRequestContextTokens  = 64_000
	systemOneQuestionContextTokens = 32_000

	systemOneImageTokens = 1_600
)

const (
	optionAssetReference = "reference"
	optionAssetFormat    = "format"
)

const generatedReferencePrefix = "cchp-image-"

func decodeSystemOneRequest(root gjson.Result) (*composite.DecisionRequest, error) {
	req := &composite.DecisionRequest{Ext: &composite.RequestExt{DecisionFacts: &ext.DecisionFacts{}}}
	state := root.Get("state")
	switch {
	case state.Type == gjson.String:
		req.State = []v4.DecisionModelStatePart{textPart(state.Str)}
	case state.IsObject() || state.IsArray():
		req.State = []v4.DecisionModelStatePart{{Type: v4.DecisionModelStatePartTypeJSON, Value: json.RawMessage(state.Raw)}}
	default:
		return nil, fmt.Errorf("evaluation decode request: state must be a string, an object or an array")
	}
	if assets := root.Get("assets"); assets.Exists() && assets.Type != gjson.Null {
		if !assets.IsObject() {
			return nil, fmt.Errorf("evaluation decode request: assets must be an object keyed by reference")
		}
		var assetErr error
		assets.ForEach(func(reference, asset gjson.Result) bool {
			part, err := systemOneAssetPart(reference.Str, asset)
			if err != nil {
				assetErr = err
				return false
			}
			req.State = append(req.State, part)
			return true
		})
		if assetErr != nil {
			return nil, assetErr
		}
	}
	questions := root.Get("questions")
	if !questions.IsObject() {
		return nil, fmt.Errorf("evaluation decode request: questions must be an object keyed by question name")
	}
	ordered := []composite.DecisionQuestion{}
	var decodeErr error
	questions.ForEach(func(name, q gjson.Result) bool {
		question := composite.DecisionQuestion{Name: name.Str, Facts: ext.DecisionQuestionFacts{Named: true}}
		question.Instructions = rawOrNull(q.Get("instructions"))
		criteria := q.Get("criteria")
		switch q.Get("type").Str {
		case "noul":
			question.Type = v4.DecisionModelQuestionTypeBoolean
			if criteria.Exists() && criteria.Type != gjson.Null {
				question.Criteria = json.RawMessage(criteria.Raw)
			}
		case "choice":
			question.Type = v4.DecisionModelQuestionTypeChoice
			question.Criteria = rawOrNull(criteria)
		case "score":
			question.Type = v4.DecisionModelQuestionTypeScore
			question.Criteria = rawOrNull(criteria)
		case "box":
			decodeErr = routingerr.Build(routingerr.KindUnprocessable,
				fmt.Sprintf("question %q is a TypeSafe SystemOne box question, which only a model served by TypeSafe SystemOne can answer: remove the box question or use a model served by TypeSafe SystemOne", name.Str)).
				WithReason(routingerr.ReasonEvaluationBoxQuestion).
				WithAllowFailover(false).Err()
			return false
		default:
			decodeErr = fmt.Errorf("evaluation decode request: question %q has unknown type %q", name.Str, q.Get("type").Str)
			return false
		}
		ordered = append(ordered, question)
		return true
	})
	if decodeErr != nil {
		return nil, decodeErr
	}
	if err := req.SetQuestions(ordered); err != nil {
		return nil, fmt.Errorf("evaluation decode request: %w", err)
	}
	return req, nil
}

func systemOneAssetPart(reference string, asset gjson.Result) (v4.DecisionModelStatePart, error) {
	if t := asset.Get("type"); t.Exists() && t.Str != "image" {
		return v4.DecisionModelStatePart{}, fmt.Errorf("evaluation decode request: assets[%q].type must be image", reference)
	}
	if asset.Get("part").Exists() {
		return v4.DecisionModelStatePart{}, routingerr.New(routingerr.KindInvalidParam,
			fmt.Sprintf("assets[%q].part names a multipart part, but the request is not multipart/form-data", reference))
	}
	data := asset.Get("data_base64").Str
	if data == "" {
		return v4.DecisionModelStatePart{}, fmt.Errorf("evaluation decode request: assets[%q] has no data_base64", reference)
	}
	format := asset.Get("format").Str
	mediaType, ok := systemOneMediaType(format)
	if !ok {
		return v4.DecisionModelStatePart{}, fmt.Errorf("evaluation decode request: assets[%q].format %q is not png, jpg or jpeg", reference, format)
	}
	part := v4.DecisionModelStatePart{
		Type:      v4.DecisionModelStatePartTypeFile,
		Data:      &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data},
		MediaType: &mediaType,
	}
	part.ProviderOptions = setProviderOption(part.ProviderOptions, typeSafeProviderNamespace, optionAssetReference, reference)
	part.ProviderOptions = setProviderOption(part.ProviderOptions, typeSafeProviderNamespace, optionAssetFormat, format)
	return part, nil
}

func systemOneMediaType(format string) (string, bool) {
	switch format {
	case "png":
		return "image/png", true
	case "jpg", "jpeg":
		return "image/jpeg", true
	}
	return "", false
}

func systemOneFormat(mediaType string) (string, bool) {
	switch strings.ToLower(mediaType) {
	case "image/png":
		return "png", true
	case "image/jpeg", "image/jpg":
		return "jpg", true
	}
	return "", false
}

func encodeSystemOneRequest(model string, req *composite.DecisionRequest) ([]byte, error) {
	facts, err := req.DecisionFactsOf()
	if err != nil {
		return nil, err
	}
	references, assets, err := systemOneAssets(req.State)
	if err != nil {
		return nil, err
	}
	out := &orderedObject{}
	out.set("model", model)
	var state any
	if facts.InputItems != nil {
		state, err = systemOneItemsState(req.State, facts.InputItems, references)
	} else {
		state, err = systemOneState(req.State, references)
	}
	if err != nil {
		return nil, err
	}
	out.set("state", state)
	questions, err := req.OrderedQuestions()
	if err != nil {
		return nil, err
	}
	if err := InstructionImageUnsupported(questions, "TypeSafe SystemOne"); err != nil {
		return nil, err
	}
	wireQuestions := &orderedObject{}
	for _, question := range questions {
		wire, err := systemOneQuestion(question)
		if err != nil {
			return nil, err
		}
		wireQuestions.set(question.Name, wire)
	}
	out.set("questions", wireQuestions)
	if len(assets.keys) > 0 {
		out.set("assets", assets)
	}
	return json.Marshal(out)
}

func systemOneQuestion(question composite.DecisionQuestion) (*orderedObject, error) {
	wire := &orderedObject{}
	switch question.Type {
	case v4.DecisionModelQuestionTypeBoolean:
		wire.set("type", "noul")
		wire.set("instructions", question.Instructions)
		whenTrue, whenFalse, err := question.BooleanCriteria()
		if err != nil {
			return nil, err
		}
		if whenTrue != nil || whenFalse != nil {
			criteria := &orderedObject{}
			criteria.set("true", whenTrue)
			criteria.set("false", whenFalse)
			wire.set("criteria", criteria)
		}
	case v4.DecisionModelQuestionTypeChoice:
		wire.set("type", "choice")
		wire.set("instructions", question.Instructions)
		options, err := question.Options()
		if err != nil {
			return nil, err
		}
		if err := systemOneLimits.options(question.Name, len(options)); err != nil {
			return nil, err
		}
		criteria := &orderedObject{}
		for _, option := range options {
			criteria.set(option.Value, option.Description)
		}
		wire.set("criteria", criteria)
	case v4.DecisionModelQuestionTypeScore:
		wire.set("type", "score")
		wire.set("instructions", question.Instructions)
		levels, err := question.Levels()
		if err != nil {
			return nil, err
		}
		if err := systemOneLimits.levels(question.Name, len(levels)); err != nil {
			return nil, err
		}
		criteria := make([]any, 0, len(levels))
		for _, level := range levels {
			criterion, err := levelCriterion(level, question.Facts.LevelLabels != nil)
			if err != nil {
				return nil, err
			}
			criteria = append(criteria, criterion)
		}
		wire.set("criteria", criteria)
	default:
		return nil, fmt.Errorf("evaluation encode request: question %q has unknown type %q", question.Name, question.Type)
	}
	return wire, nil
}

func systemOneAssets(state []v4.DecisionModelStatePart) (map[int]string, *orderedObject, error) {
	references := map[int]string{}
	assets := &orderedObject{}
	for i, part := range state {
		if part.Type != v4.DecisionModelStatePartTypeFile {
			continue
		}
		data, mediaType, ok := inlineImage(part)
		if !ok {
			return nil, nil, routingerr.Build(routingerr.KindUnprocessable,
				"the selected model is served by TypeSafe SystemOne, which takes image bytes, and the gateway does not download image URLs: send the image as a base64 data URL or use a model that serves OpenAI Decisions").
				WithAllowFailover(false).Err()
		}
		reference, err := stringProviderOption(part.ProviderOptions, typeSafeProviderNamespace, optionAssetReference)
		if err != nil {
			return nil, nil, err
		}
		format, err := stringProviderOption(part.ProviderOptions, typeSafeProviderNamespace, optionAssetFormat)
		if err != nil {
			return nil, nil, err
		}
		if format == "" {
			if format, ok = systemOneFormat(mediaType); !ok {
				return nil, nil, routingerr.Build(routingerr.KindUnprocessable,
					fmt.Sprintf("the selected model is served by TypeSafe SystemOne, which accepts PNG and JPEG images, and the image is %s: convert it to PNG or JPEG or use a model that serves OpenAI Decisions", mediaType)).
					WithAllowFailover(false).Err()
			}
		}
		if reference == "" {
			sum := sha256.Sum256([]byte(data))
			reference = generatedReferencePrefix + hex.EncodeToString(sum[:8]) + "-" + strconv.Itoa(i)
		}
		references[i] = reference
		asset := &orderedObject{}
		asset.set("type", "image")
		asset.set("format", format)
		asset.set("data_base64", data)
		assets.set(reference, asset)
	}
	return references, assets, nil
}

func systemOneState(state []v4.DecisionModelStatePart, references map[int]string) (any, error) {
	var kept []v4.DecisionModelStatePart
	generated := false
	for i, part := range state {
		if part.Type != v4.DecisionModelStatePartTypeFile {
			kept = append(kept, part)
			continue
		}
		if strings.HasPrefix(references[i], generatedReferencePrefix) {
			generated = true
		}
	}
	if generated {
		out := make([]any, 0, len(state))
		for i, part := range state {
			switch part.Type {
			case v4.DecisionModelStatePartTypeFile:
				if strings.HasPrefix(references[i], generatedReferencePrefix) {
					out = append(out, references[i])
				}
			case v4.DecisionModelStatePartTypeJSON:
				out = append(out, part.Value)
			default:
				out = append(out, partText(part))
			}
		}
		return out, nil
	}
	if len(kept) == 1 && kept[0].Type == v4.DecisionModelStatePartTypeJSON {
		return kept[0].Value, nil
	}
	texts := make([]string, 0, len(kept))
	for _, part := range kept {
		texts = append(texts, partText(part))
	}
	return strings.Join(texts, "\n"), nil
}

func systemOneItemsState(state []v4.DecisionModelStatePart, items []ext.DecisionInputItem, references map[int]string) (any, error) {
	type span struct {
		item  ext.DecisionInputItem
		start int
		parts []v4.DecisionModelStatePart
	}
	spans := make([]span, 0, len(items))
	next := 0
	plain := true
	for i, item := range items {
		end := next + int(item.Parts)
		if item.Parts < 0 || end > len(state) {
			return nil, fmt.Errorf("evaluation encode request: ext.DecisionFacts.inputItems[%d] covers more parts than state has", i)
		}
		spans = append(spans, span{item: item, start: next, parts: state[next:end]})
		next = end
		if item.Type != ext.DecisionInputItemTypeMessage || item.Role == nil || *item.Role != ext.DecisionInputItemRoleUser {
			plain = false
		}
		for _, part := range state[next-int(item.Parts) : next] {
			if part.Type == v4.DecisionModelStatePartTypeFile {
				plain = false
			}
		}
	}
	if next != len(state) {
		return nil, fmt.Errorf("evaluation encode request: ext.DecisionFacts.inputItems covers %d of %d state parts", next, len(state))
	}
	if plain {
		texts := make([]string, 0, len(spans))
		for _, s := range spans {
			var b strings.Builder
			for _, part := range s.parts {
				b.WriteString(partText(part))
			}
			texts = append(texts, b.String())
		}
		if len(texts) == 1 {
			return texts[0], nil
		}
		return texts, nil
	}
	out := make([]*orderedObject, 0, len(spans))
	for _, s := range spans {
		entry := &orderedObject{}
		content := func() any {
			if len(s.parts) == 1 && s.parts[0].Type != v4.DecisionModelStatePartTypeFile && !isRefusalPart(s.item, 0) {
				return partText(s.parts[0])
			}
			values := make([]any, 0, len(s.parts))
			for j, part := range s.parts {
				switch {
				case part.Type == v4.DecisionModelStatePartTypeFile:
					values = append(values, references[s.start+j])
				case isRefusalPart(s.item, j):
					values = append(values, map[string]string{"refusal": partText(part)})
				default:
					values = append(values, partText(part))
				}
			}
			return values
		}
		switch s.item.Type {
		case ext.DecisionInputItemTypeMessage:
			entry.set("role", string(*s.item.Role))
			entry.set("content", content())
			setOptional(entry, "phase", s.item.Phase)
		case ext.DecisionInputItemTypeFunctionCall, ext.DecisionInputItemTypeCustomToolCall:
			entry.set("type", string(s.item.Type))
			setOptional(entry, "call_id", s.item.CallID)
			setOptional(entry, "namespace", s.item.Namespace)
			setOptional(entry, "name", s.item.Name)
			field := "arguments"
			if s.item.Type == ext.DecisionInputItemTypeCustomToolCall {
				field = "input"
			}
			entry.set(field, content())
		default:
			entry.set("type", string(s.item.Type))
			setOptional(entry, "call_id", s.item.CallID)
			entry.set("output", content())
		}
		out = append(out, entry)
	}
	return out, nil
}

func isRefusalPart(item ext.DecisionInputItem, index int) bool {
	return index < len(item.PartTypes) && item.PartTypes[index] == ext.DecisionInputItemPartTypesRefusal
}

// SystemOneHeaders handles system one headers.
func SystemOneHeaders(req *composite.DecisionRequest) http.Header {
	headers := http.Header{}
	if req == nil {
		return headers
	}
	stateTokens := int64(0)
	for _, part := range req.State {
		if part.Type == v4.DecisionModelStatePartTypeFile {
			headers.Set(HeaderTypeSafeImages, "true")
			stateTokens += systemOneImageTokens
			continue
		}
		stateTokens += charTokens(len(partText(part)))
	}
	total, largest := stateTokens, int64(0)
	for _, question := range req.Questions {
		tokens := charTokens(len(question.Instructions) + len(question.Criteria))
		total += tokens
		largest = max(largest, tokens)
	}
	if total > systemOneRequestContextTokens || stateTokens+largest > systemOneQuestionContextTokens {
		headers.Set(HeaderTypeSafeLongContext, "true")
	}
	return headers
}

func charTokens(chars int) int64 {
	return int64((chars + 3) / 4)
}
