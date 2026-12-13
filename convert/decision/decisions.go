// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package decision

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

const (
	optionSafetyIdentifier      = "safetyIdentifier"
	optionPromptCacheKey        = "promptCacheKey"
	optionPromptCacheOptions    = "promptCacheOptions"
	optionImageDetail           = "imageDetail"
	optionPromptCacheBreakpoint = "promptCacheBreakpoint"
)

func decodeDecisionsRequest(root gjson.Result) (*composite.DecisionRequest, error) {
	req := &composite.DecisionRequest{Ext: &composite.RequestExt{DecisionFacts: &ext.DecisionFacts{}}}
	if id := root.Get("safety_identifier"); id.Type == gjson.String {
		req.ProviderOptions = setProviderOption(req.ProviderOptions, openAIProviderNamespace, optionSafetyIdentifier, id.Str)
	}
	if key := root.Get("prompt_cache_key"); key.Type == gjson.String {
		req.ProviderOptions = setProviderOption(req.ProviderOptions, openAIProviderNamespace, optionPromptCacheKey, key.Str)
	}
	if cache := root.Get("prompt_cache_options"); cache.IsObject() {
		req.ProviderOptions = setProviderOption(req.ProviderOptions, openAIProviderNamespace, optionPromptCacheOptions, json.RawMessage(cache.Raw))
	}
	input := root.Get("input")
	switch {
	case input.Type == gjson.String:
		req.State = []v4.DecisionModelStatePart{textPart(input.Str)}
	case input.IsArray():
		req.State = []v4.DecisionModelStatePart{}
		items := []ext.DecisionInputItem{}
		for i, item := range input.Array() {
			parts, facts, err := decodeDecisionsItem(item)
			if err != nil {
				return nil, fmt.Errorf("evaluation decode request: input[%d]: %w", i, err)
			}
			req.State = append(req.State, parts...)
			items = append(items, facts)
		}
		req.Ext.DecisionFacts.InputItems = items
	default:
		return nil, fmt.Errorf("evaluation decode request: input must be a string or an array of input items")
	}
	questions := root.Get("questions")
	if !questions.IsArray() {
		return nil, fmt.Errorf("evaluation decode request: questions must be an array")
	}
	ordered := []composite.DecisionQuestion{}
	for i, q := range questions.Array() {
		question, err := decodeDecisionsQuestion(i, q)
		if err != nil {
			return nil, err
		}
		ordered = append(ordered, question)
	}
	if err := req.SetQuestions(ordered); err != nil {
		return nil, fmt.Errorf("evaluation decode request: %w", err)
	}
	return req, nil
}

func decodeDecisionsQuestion(index int, q gjson.Result) (composite.DecisionQuestion, error) {
	question := composite.DecisionQuestion{Name: q.Get("name").Str, Facts: ext.DecisionQuestionFacts{Named: q.Get("name").Type == gjson.String}}
	if !question.Facts.Named {
		question.Name = unnamedQuestionPrefix + strconv.Itoa(index)
	}
	if instructions := q.Get("instructions"); instructions.IsArray() {
		text, raw, err := decodeInstructionParts(instructions)
		if err != nil {
			return question, fmt.Errorf("evaluation decode request: questions[%d]: %w", index, err)
		}
		question.Instructions, question.Facts.InstructionParts = composite.DecisionText(text), raw
	} else {
		question.Instructions = composite.DecisionText(instructions.Str)
	}
	switch q.Get("type").Str {
	case "predicate":
		question.Type = v4.DecisionModelQuestionTypeBoolean
	case "choice":
		question.Type = v4.DecisionModelQuestionTypeChoice
		criteria := &orderedObject{}
		for _, choice := range q.Get("choices").Array() {
			value := choice.Get("value")
			text := choiceValueText(value)
			if value.IsBool() {
				question.Facts.BooleanValues = append(question.Facts.BooleanValues, ext.DecisionQuestionFactsBooleanValues(text))
			}
			criteria.set(text, optionalText(choice.Get("description").Str))
		}
		question.Criteria = mustJSON(criteria)
	case "score":
		question.Type = v4.DecisionModelQuestionTypeScore
		levels := q.Get("levels").Array()
		criteria := make([]json.RawMessage, 0, len(levels))
		labels := make([]string, 0, len(levels))
		for _, level := range levels {
			criteria = append(criteria, optionalText(level.Get("description").Str))
			labels = append(labels, level.Get("label").Str)
		}
		question.Criteria = mustJSON(criteria)
		question.Facts.LevelLabels = labels
	default:
		return question, fmt.Errorf("evaluation decode request: questions[%d] has unknown type %q", index, q.Get("type").Str)
	}
	return question, nil
}

func decodeDecisionsItem(item gjson.Result) ([]v4.DecisionModelStatePart, ext.DecisionInputItem, error) {
	itemType := item.Get("type")
	facts := ext.DecisionInputItem{Type: ext.DecisionInputItemTypeMessage}
	if itemType.Exists() {
		if itemType.Type != gjson.String {
			return nil, facts, fmt.Errorf("type is not a string")
		}
		facts.Type = ext.DecisionInputItemType(itemType.Str)
		if !facts.Type.Valid() {
			return nil, facts, fmt.Errorf("unknown input item type %q", itemType.Str)
		}
	}
	setString := func(dst **string, path string) {
		if v := item.Get(path); v.Type == gjson.String {
			s := v.Str
			*dst = &s
		}
	}
	var parts []v4.DecisionModelStatePart
	switch facts.Type {
	case ext.DecisionInputItemTypeMessage:
		typed := itemType.Exists()
		facts.Typed = &typed
		role := ext.DecisionInputItemRole(item.Get("role").Str)
		if !role.Valid() {
			return nil, facts, fmt.Errorf("unknown message role %q", item.Get("role").Str)
		}
		facts.Role = &role
		setString(&facts.Phase, "phase")
		content, partTypes, stringContent, err := decodeDecisionsContent(item.Get("content"))
		if err != nil {
			return nil, facts, fmt.Errorf("content: %w", err)
		}
		parts, facts.PartTypes = content, partTypes
		if stringContent {
			facts.StringContent = &stringContent
		}
	case ext.DecisionInputItemTypeFunctionCall, ext.DecisionInputItemTypeCustomToolCall:
		field := "arguments"
		if facts.Type == ext.DecisionInputItemTypeCustomToolCall {
			field = "input"
		}
		value := item.Get(field)
		if value.Type != gjson.String {
			return nil, facts, fmt.Errorf("%s must be a string", field)
		}
		parts = []v4.DecisionModelStatePart{textPart(value.Str)}
		setString(&facts.CallID, "call_id")
		setString(&facts.Name, "name")
		setString(&facts.Namespace, "namespace")
		setString(&facts.ID, "id")
		setString(&facts.Status, "status")
	case ext.DecisionInputItemTypeFunctionCallOutput, ext.DecisionInputItemTypeCustomToolCallOutput:
		content, partTypes, stringContent, err := decodeDecisionsContent(item.Get("output"))
		if err != nil {
			return nil, facts, fmt.Errorf("output: %w", err)
		}
		parts, facts.PartTypes = content, partTypes
		if stringContent {
			facts.StringContent = &stringContent
		}
		setString(&facts.CallID, "call_id")
		setString(&facts.ID, "id")
		setString(&facts.Status, "status")
	}
	facts.Parts = int64(len(parts))
	return parts, facts, nil
}

func decodeDecisionsContent(content gjson.Result) ([]v4.DecisionModelStatePart, []ext.DecisionInputItemPartTypes, bool, error) {
	if content.Type == gjson.String {
		return []v4.DecisionModelStatePart{textPart(content.Str)}, nil, true, nil
	}
	if !content.IsArray() {
		return nil, nil, false, fmt.Errorf("must be a string or an array of parts")
	}
	parts := []v4.DecisionModelStatePart{}
	partTypes := []ext.DecisionInputItemPartTypes{}
	for i, wire := range content.Array() {
		partType := ext.DecisionInputItemPartTypes(wire.Get("type").Str)
		var part v4.DecisionModelStatePart
		switch partType {
		case ext.DecisionInputItemPartTypesInputText, ext.DecisionInputItemPartTypesOutputText:
			part = textPart(wire.Get("text").Str)
		case ext.DecisionInputItemPartTypesRefusal:
			part = textPart(wire.Get("refusal").Str)
		case ext.DecisionInputItemPartTypesInputJSON:

			data := wire.Get("data")
			if !data.IsObject() && !data.IsArray() {
				return nil, nil, false, fmt.Errorf("[%d].data must be an object or an array", i)
			}
			part = v4.DecisionModelStatePart{Type: v4.DecisionModelStatePartTypeJSON, Value: json.RawMessage(data.Raw)}
		case ext.DecisionInputItemPartTypesInputImage:
			part = imagePart(wire.Get("image_url").Str)
			if detail := wire.Get("detail"); detail.Type == gjson.String {
				part.ProviderOptions = setProviderOption(part.ProviderOptions, openAIProviderNamespace, optionImageDetail, detail.Str)
			}
		default:
			return nil, nil, false, fmt.Errorf("[%d] has unknown part type %q", i, wire.Get("type").Str)
		}
		if wire.Get("prompt_cache_breakpoint").IsObject() {
			part.ProviderOptions = setProviderOption(part.ProviderOptions, openAIProviderNamespace, optionPromptCacheBreakpoint, true)
		}
		parts = append(parts, part)
		partTypes = append(partTypes, partType)
	}
	return parts, partTypes, false, nil
}

type decisionsQuestionWire struct {
	Type string `json:"type"`
	Name string `json:"name,omitempty"`

	Instructions any                   `json:"instructions"`
	Choices      []decisionsChoiceWire `json:"choices,omitempty"`
	Levels       []decisionsLevelWire  `json:"levels,omitempty"`
}

type decisionsChoiceWire struct {
	Value       any    `json:"value"`
	Description string `json:"description,omitempty"`
}

type decisionsLevelWire struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

func encodeDecisionsRequest(model string, req *composite.DecisionRequest) ([]byte, error) {
	facts, err := req.DecisionFactsOf()
	if err != nil {
		return nil, err
	}
	questions, err := req.OrderedQuestions()
	if err != nil {
		return nil, err
	}
	out := &orderedObject{}
	out.set("model", model)
	input, err := decisionsInput(req.State, facts.InputItems, questions)
	if err != nil {
		return nil, err
	}
	out.set("input", input)
	wireQuestions := make([]decisionsQuestionWire, 0, len(questions))
	for _, question := range questions {
		wire, err := decisionsQuestion(question)
		if err != nil {
			return nil, err
		}
		wireQuestions = append(wireQuestions, wire)
	}
	out.set("questions", wireQuestions)
	if safety, err := openAIOption(req.ProviderOptions, optionSafetyIdentifier); err != nil {
		return nil, err
	} else if safety != "" {
		out.set("safety_identifier", safety)
	}
	if key, err := openAIOption(req.ProviderOptions, optionPromptCacheKey); err != nil {
		return nil, err
	} else if key != "" {
		out.set("prompt_cache_key", key)
	}
	cacheOptions, err := providerOption(req.ProviderOptions, openAIProviderNamespace, optionPromptCacheOptions)
	if err != nil {
		return nil, err
	}
	if cacheOptions.IsObject() {
		out.set("prompt_cache_options", json.RawMessage(cacheOptions.Raw))
	}
	return json.Marshal(out)
}

func decisionsQuestion(question composite.DecisionQuestion) (decisionsQuestionWire, error) {
	instructions, err := predicateInstructions(question)
	if err != nil {
		return decisionsQuestionWire{}, err
	}
	wire := decisionsQuestionWire{Name: question.Name, Instructions: instructions}
	if len(question.Facts.InstructionParts) > 0 {
		wire.Instructions = question.Facts.InstructionParts
	}
	switch question.Type {
	case v4.DecisionModelQuestionTypeBoolean:
		wire.Type = "predicate"
	case v4.DecisionModelQuestionTypeChoice:
		wire.Type = "choice"
		options, err := question.Options()
		if err != nil {
			return wire, err
		}
		if err := decisionsLimits.options(question.Name, len(options)); err != nil {
			return wire, err
		}
		for _, option := range options {
			var value any = option.Value
			if question.BooleanValue(option.Value) {
				value = option.Value == "true"
			}
			description, err := composite.DecisionInputText(option.Description)
			if err != nil {
				return wire, err
			}
			wire.Choices = append(wire.Choices, decisionsChoiceWire{Value: value, Description: description})
		}
	case v4.DecisionModelQuestionTypeScore:
		wire.Type = "score"
		levels, err := question.Levels()
		if err != nil {
			return wire, err
		}
		if err := decisionsLimits.levels(question.Name, len(levels)); err != nil {
			return wire, err
		}
		for _, level := range levels {
			description, err := composite.DecisionInputText(level.Description)
			if err != nil {
				return wire, err
			}
			wire.Levels = append(wire.Levels, decisionsLevelWire{Label: level.Label, Description: description})
		}
	default:
		return wire, fmt.Errorf("evaluation encode request: question %q has unknown type %q", question.Name, question.Type)
	}
	return wire, nil
}

func decisionsInput(state []v4.DecisionModelStatePart, items []ext.DecisionInputItem, questions []composite.DecisionQuestion) (any, error) {
	if items != nil {
		return decisionsItems(state, items)
	}
	if len(state) == 1 && state[0].Type != v4.DecisionModelStatePartTypeFile {
		return partText(state[0]), nil
	}
	content := make([]*orderedObject, 0, len(state))
	for _, part := range state {
		if part.Type == v4.DecisionModelStatePartTypeFile {
			reference, err := stringProviderOption(part.ProviderOptions, typeSafeProviderNamespace, optionAssetReference)
			if err != nil {
				return nil, err
			}
			if reference != "" {
				if questionsMention(questions, reference) {
					return nil, routingerr.Build(routingerr.KindUnprocessable,
						fmt.Sprintf("the TypeSafe SystemOne image %q is referenced from a question, and OpenAI Decisions takes images only in its input: reference the image from state only, or use a model served by TypeSafe SystemOne", reference)).
						WithReason(routingerr.ReasonEvaluationImageQuestionReference).
						WithAllowFailover(false).Err()
				}
				content = append(content, decisionsTextPart("input_text", reference+":", nil))
			}
		}
		wire, err := decisionsPart(part, "")
		if err != nil {
			return nil, err
		}
		content = append(content, wire)
	}
	message := &orderedObject{}
	message.set("type", "message")
	message.set("role", "user")
	message.set("content", content)
	return []*orderedObject{message}, nil
}

func decisionsItems(state []v4.DecisionModelStatePart, items []ext.DecisionInputItem) ([]*orderedObject, error) {
	out := make([]*orderedObject, 0, len(items))
	next := 0
	for i, item := range items {
		end := next + int(item.Parts)
		if item.Parts < 0 || end > len(state) {
			return nil, fmt.Errorf("evaluation encode request: ext.DecisionFacts.inputItems[%d] covers more parts than state has", i)
		}
		parts := state[next:end]
		next = end
		wire := &orderedObject{}
		switch item.Type {
		case ext.DecisionInputItemTypeMessage:
			if item.Typed == nil || *item.Typed {
				wire.set("type", "message")
			}
			if item.Role == nil {
				return nil, fmt.Errorf("evaluation encode request: ext.DecisionFacts.inputItems[%d] is a message without a role", i)
			}
			wire.set("role", string(*item.Role))
			content, err := decisionsContent(parts, item)
			if err != nil {
				return nil, err
			}
			wire.set("content", content)
			if item.Phase != nil {
				wire.set("phase", *item.Phase)
			}
		case ext.DecisionInputItemTypeFunctionCall, ext.DecisionInputItemTypeCustomToolCall:
			if len(parts) != 1 || parts[0].Type != v4.DecisionModelStatePartTypeText {
				return nil, fmt.Errorf("evaluation encode request: ext.DecisionFacts.inputItems[%d] is a %s without its text", i, item.Type)
			}
			wire.set("type", string(item.Type))
			setOptional(wire, "id", item.ID)
			setOptional(wire, "call_id", item.CallID)
			setOptional(wire, "namespace", item.Namespace)
			setOptional(wire, "name", item.Name)
			field := "arguments"
			if item.Type == ext.DecisionInputItemTypeCustomToolCall {
				field = "input"
			}
			wire.set(field, *parts[0].Text)
			setOptional(wire, "status", item.Status)
		case ext.DecisionInputItemTypeFunctionCallOutput, ext.DecisionInputItemTypeCustomToolCallOutput:
			wire.set("type", string(item.Type))
			setOptional(wire, "id", item.ID)
			setOptional(wire, "call_id", item.CallID)
			output, err := decisionsContent(parts, item)
			if err != nil {
				return nil, err
			}
			wire.set("output", output)
			setOptional(wire, "status", item.Status)
		default:
			return nil, fmt.Errorf("evaluation encode request: ext.DecisionFacts.inputItems[%d] has unknown type %q", i, item.Type)
		}
		out = append(out, wire)
	}
	if next != len(state) {
		return nil, fmt.Errorf("evaluation encode request: ext.DecisionFacts.inputItems covers %d of %d state parts", next, len(state))
	}
	return out, nil
}

func decisionsContent(parts []v4.DecisionModelStatePart, item ext.DecisionInputItem) (any, error) {
	if item.StringContent != nil && *item.StringContent {
		if len(parts) != 1 {
			return nil, fmt.Errorf("evaluation encode request: a string %s content covers %d parts", item.Type, len(parts))
		}
		return partText(parts[0]), nil
	}
	content := make([]*orderedObject, 0, len(parts))
	for i, part := range parts {
		partType := ""
		if i < len(item.PartTypes) {
			partType = string(item.PartTypes[i])
		}
		wire, err := decisionsPart(part, partType)
		if err != nil {
			return nil, err
		}
		content = append(content, wire)
	}
	return content, nil
}

func decisionsPart(part v4.DecisionModelStatePart, partType string) (*orderedObject, error) {
	breakpoint, err := providerOption(part.ProviderOptions, openAIProviderNamespace, optionPromptCacheBreakpoint)
	if err != nil {
		return nil, err
	}
	switch part.Type {
	case v4.DecisionModelStatePartTypeText, v4.DecisionModelStatePartTypeJSON:
		if partType == string(ext.DecisionInputItemPartTypesInputJSON) && part.Type == v4.DecisionModelStatePartTypeJSON {
			wire := &orderedObject{}
			wire.set("type", partType)
			wire.set("data", part.Value)
			return wire, nil
		}
		if partType == "" {
			partType = string(ext.DecisionInputItemPartTypesInputText)
		}
		return decisionsTextPart(partType, partText(part), &breakpoint), nil
	case v4.DecisionModelStatePartTypeFile:
		url, err := imageURL(part)
		if err != nil {
			return nil, err
		}
		detail, err := openAIOption(part.ProviderOptions, optionImageDetail)
		if err != nil {
			return nil, err
		}
		wire := &orderedObject{}
		wire.set("type", "input_image")
		wire.set("image_url", url)
		if detail != "" {
			wire.set("detail", detail)
		}
		if breakpoint.Bool() {
			wire.set("prompt_cache_breakpoint", map[string]string{"mode": "explicit"})
		}
		return wire, nil
	}
	return nil, fmt.Errorf("evaluation encode request: state part has unknown type %q", part.Type)
}

func decisionsTextPart(partType, text string, breakpoint *gjson.Result) *orderedObject {
	wire := &orderedObject{}
	wire.set("type", partType)
	if partType == string(ext.DecisionInputItemPartTypesRefusal) {
		wire.set("refusal", text)
	} else {
		wire.set("text", text)
	}
	if breakpoint != nil && breakpoint.Bool() && partType == string(ext.DecisionInputItemPartTypesInputText) {
		wire.set("prompt_cache_breakpoint", map[string]string{"mode": "explicit"})
	}
	return wire
}

func setOptional(wire *orderedObject, key string, value *string) {
	if value != nil {
		wire.set(key, *value)
	}
}

func imageURL(part v4.DecisionModelStatePart) (string, error) {
	if part.MediaType != nil && !strings.HasPrefix(strings.ToLower(*part.MediaType), "image") {
		return "", &structure.UnsupportedError{
			Field:  "input",
			Reason: fmt.Sprintf("OpenAI Decisions takes text and images only, and the input has %s media", *part.MediaType),
		}
	}
	if data, mediaType, ok := inlineImage(part); ok {
		return "data:" + mediaType + ";base64," + data, nil
	}
	if part.Data != nil && part.Data.Type == v4.SharedFileDataTypeURL && part.Data.URL != nil {
		return *part.Data.URL, nil
	}
	return "", routingerr.New(routingerr.KindUnprocessable, "OpenAI Decisions takes images as base64 data URLs or HTTP(S) URLs: the image file part has neither inline data nor a URL")
}
