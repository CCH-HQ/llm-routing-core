// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package decision

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

const (
	cloudflareClefMaxQuestions = 64
	cloudflareClefMaxImages    = 4
)

var cloudflareClefQuestionKey = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)

func cloudflareClefMediaType(mediaType string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "image/png":
		return "image/png", true
	case "image/jpeg", "image/jpg":
		return "image/jpeg", true
	case "image/webp":
		return "image/webp", true
	default:
		return "", false
	}
}

func cloudflareClefBodyModel(model string) string {
	trimmed := strings.TrimSpace(model)
	lower := strings.ToLower(trimmed)
	switch lower {
	case "clef", "@cf/cloudflare/clef", "cloudflare/clef":
		return "clef"
	case "clef-flash", "@cf/cloudflare/clef-flash", "cloudflare/clef-flash":
		return "clef-flash"
	default:
		return ""
	}
}

func decodeCloudflareClefRequest(root gjson.Result) (*composite.DecisionRequest, error) {
	req := &composite.DecisionRequest{Ext: &composite.RequestExt{DecisionFacts: &ext.DecisionFacts{}}}
	if images := root.Get("images"); images.Exists() && images.Type != gjson.Null {
		if !images.IsArray() {
			return nil, fmt.Errorf("evaluation decode request: images must be an array of base64 image data URIs")
		}
		items := images.Array()
		if len(items) > cloudflareClefMaxImages {
			return nil, fmt.Errorf("evaluation decode request: images accepts at most %d images, got %d", cloudflareClefMaxImages, len(items))
		}
		for i, item := range items {
			if item.Type != gjson.String {
				return nil, fmt.Errorf("evaluation decode request: images[%d] must be a base64 data URI string", i)
			}
			part, err := cloudflareClefImagePart(item.Str)
			if err != nil {
				return nil, fmt.Errorf("evaluation decode request: images[%d]: %w", i, err)
			}
			req.State = append(req.State, part)
		}
	}
	state := root.Get("state")
	switch {
	case state.Type == gjson.String:
		req.State = append(req.State, textPart(state.Str))
	case state.IsObject() || state.IsArray():
		req.State = append(req.State, v4.DecisionModelStatePart{Type: v4.DecisionModelStatePartTypeJSON, Value: json.RawMessage(state.Raw)})
	default:
		return nil, fmt.Errorf("evaluation decode request: state must be a string, an object or an array")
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

func cloudflareClefImagePart(raw string) (v4.DecisionModelStatePart, error) {
	rest, isData := strings.CutPrefix(raw, "data:")
	if !isData {
		return v4.DecisionModelStatePart{}, fmt.Errorf("image must be a base64 data URI")
	}
	meta, data, found := strings.Cut(rest, ",")
	if !found || data == "" {
		return v4.DecisionModelStatePart{}, fmt.Errorf("image data URI has no base64 payload")
	}
	rawMediaType, encoding, hasEncoding := strings.Cut(meta, ";")
	if !hasEncoding || !strings.EqualFold(strings.TrimSpace(encoding), "base64") {
		return v4.DecisionModelStatePart{}, fmt.Errorf("image data URI must be base64-encoded")
	}
	mediaType, ok := cloudflareClefMediaType(rawMediaType)
	if !ok {
		return v4.DecisionModelStatePart{}, fmt.Errorf("unsupported image MIME type %q; expected image/png, image/jpeg or image/webp", rawMediaType)
	}
	return v4.DecisionModelStatePart{
		Type:      v4.DecisionModelStatePartTypeFile,
		Data:      &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data},
		MediaType: &mediaType,
	}, nil
}

func encodeCloudflareClefRequest(model string, req *composite.DecisionRequest) ([]byte, error) {
	facts, err := req.DecisionFactsOf()
	if err != nil {
		return nil, err
	}
	questions, err := req.OrderedQuestions()
	if err != nil {
		return nil, err
	}
	if len(questions) < 1 || len(questions) > cloudflareClefMaxQuestions {
		return nil, &structure.UnsupportedError{
			Field:  "questions",
			Reason: fmt.Sprintf("Cloudflare Workers AI Clef takes 1 to %d questions per request, and the request has %d", cloudflareClefMaxQuestions, len(questions)),
		}
	}
	if err := InstructionImageUnsupported(questions, "Cloudflare Workers AI Clef"); err != nil {
		return nil, err
	}
	images, err := cloudflareClefImages(req.State, questions)
	if err != nil {
		return nil, err
	}
	var state any
	if facts.InputItems != nil {
		state, err = cloudflareClefItemsState(req.State, facts.InputItems)
	} else {
		state = cloudflareClefState(req.State)
	}
	if err != nil {
		return nil, err
	}
	wireQuestions := &orderedObject{}
	for _, question := range questions {
		if !cloudflareClefQuestionKey.MatchString(question.Name) {
			return nil, &structure.UnsupportedError{
				Field:  "questions",
				Reason: fmt.Sprintf("question %q does not match Cloudflare Workers AI Clef question key rules ([A-Za-z0-9_.-], 1..100 chars)", question.Name),
			}
		}
		wire, err := cloudflareClefQuestion(question)
		if err != nil {
			return nil, err
		}
		wireQuestions.set(question.Name, wire)
	}
	out := &orderedObject{}
	if bodyModel := cloudflareClefBodyModel(model); bodyModel != "" {
		out.set("model", bodyModel)
	}
	out.set("state", state)
	out.set("questions", wireQuestions)
	if len(images) > 0 {
		out.set("images", images)
	}
	return json.Marshal(out)
}

func cloudflareClefImages(state []v4.DecisionModelStatePart, questions []composite.DecisionQuestion) ([]string, error) {
	var images []string
	for _, part := range state {
		if part.Type != v4.DecisionModelStatePartTypeFile {
			continue
		}
		reference, err := stringProviderOption(part.ProviderOptions, typeSafeProviderNamespace, optionAssetReference)
		if err != nil {
			return nil, err
		}
		if reference != "" && questionsMention(questions, reference) {
			return nil, &structure.UnsupportedError{
				Field:  "questions",
				Reason: fmt.Sprintf("the TypeSafe SystemOne image %q is referenced from a question, and Cloudflare Workers AI Clef takes images in top-level images[] before state", reference),
			}
		}
		data, mediaType, ok := inlineImage(part)
		if !ok {
			return nil, routingerr.Build(routingerr.KindUnprocessable,
				"the selected model is served by Cloudflare Workers AI Clef, which accepts inline base64 image data URIs only, and the gateway does not download image URLs: send the image as a base64 data URL or use a model that serves OpenAI Decisions").
				WithAllowFailover(false).Err()
		}
		normType, ok := cloudflareClefMediaType(mediaType)
		if !ok {
			return nil, routingerr.Build(routingerr.KindUnprocessable,
				fmt.Sprintf("the selected model is served by Cloudflare Workers AI Clef, which accepts PNG, JPEG and WebP images, and the image is %s: convert it to PNG, JPEG or WebP or use a model that serves OpenAI Decisions", mediaType)).
				WithAllowFailover(false).Err()
		}
		images = append(images, "data:"+normType+";base64,"+data)
	}
	if len(images) > cloudflareClefMaxImages {
		return nil, &structure.UnsupportedError{
			Field:  "images",
			Reason: fmt.Sprintf("Cloudflare Workers AI Clef accepts at most %d images per request, and the request has %d", cloudflareClefMaxImages, len(images)),
		}
	}
	return images, nil
}

func cloudflareClefState(state []v4.DecisionModelStatePart) any {
	var kept []v4.DecisionModelStatePart
	for _, part := range state {
		if part.Type != v4.DecisionModelStatePartTypeFile {
			kept = append(kept, part)
		}
	}
	if len(kept) == 1 && kept[0].Type == v4.DecisionModelStatePartTypeJSON {
		return kept[0].Value
	}
	texts := make([]string, 0, len(kept))
	for _, part := range kept {
		texts = append(texts, partText(part))
	}
	return strings.Join(texts, "\n")
}

func cloudflareClefItemsState(state []v4.DecisionModelStatePart, items []ext.DecisionInputItem) (any, error) {
	type span struct {
		item  ext.DecisionInputItem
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
		spanParts := state[next:end]
		spans = append(spans, span{item: item, parts: spanParts})
		next = end
		if item.Type != ext.DecisionInputItemTypeMessage || item.Role == nil || *item.Role != ext.DecisionInputItemRoleUser {
			plain = false
		}
		for j := range spanParts {
			if isRefusalPart(item, j) {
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
				if part.Type == v4.DecisionModelStatePartTypeFile {
					continue
				}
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
			values := make([]any, 0, len(s.parts))
			for j, part := range s.parts {
				switch {
				case part.Type == v4.DecisionModelStatePartTypeFile:
					continue
				case isRefusalPart(s.item, j):
					values = append(values, map[string]string{"refusal": partText(part)})
				default:
					values = append(values, partText(part))
				}
			}
			if len(values) == 0 {
				return ""
			}
			if len(values) == 1 {
				if text, ok := values[0].(string); ok {
					return text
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

func cloudflareClefQuestion(question composite.DecisionQuestion) (*orderedObject, error) {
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
		if err := cloudflareClefLimits.options(question.Name, len(options)); err != nil {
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
		if err := cloudflareClefLimits.levels(question.Name, len(levels)); err != nil {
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

func checkCloudflareClefEnvelope(root gjson.Result) error {
	errs := root.Get("errors")
	if errs.IsArray() && len(errs.Array()) > 0 {
		first := errs.Array()[0]
		code := first.Get("code").Raw
		msg := strings.TrimSpace(first.Get("message").Str)
		if code != "" && msg != "" {
			return fmt.Errorf("evaluation decode response: cloudflare api error %s: %s", code, msg)
		}
		if msg != "" {
			return fmt.Errorf("evaluation decode response: cloudflare api error: %s", msg)
		}
		return fmt.Errorf("evaluation decode response: cloudflare api returned errors")
	}
	if success := root.Get("success"); success.Exists() && success.Type == gjson.False {
		return fmt.Errorf("evaluation decode response: cloudflare api returned success=false")
	}
	return nil
}

func readCloudflareClefFacts(body []byte) (*Facts, error) {
	if err := structure.CheckUTF8("response body", body); err != nil {
		return nil, fmt.Errorf("evaluation decode response: %w", err)
	}
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("evaluation decode response: body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	if !root.IsObject() {
		return nil, fmt.Errorf("evaluation decode response: body is not a JSON object")
	}
	if err := checkCloudflareClefEnvelope(root); err != nil {
		return nil, err
	}
	result := root.Get("result")
	if !result.IsObject() {
		return nil, fmt.Errorf("evaluation decode response: result must be a JSON object")
	}
	model, err := optionalString(result, "model")
	if err != nil {
		return nil, err
	}
	facts := &Facts{Model: model}
	usage := result.Get("usage")
	if !usage.Exists() || usage.Type == gjson.Null {
		return facts, nil
	}
	if !usage.IsObject() {
		return nil, fmt.Errorf("evaluation decode response: result.usage is not an object")
	}
	billed, present, err := tokenCount(usage, "input_tokens")
	if err != nil {
		return nil, err
	}
	if !present {
		billed, _, err = tokenCount(usage, "prompt_tokens")
		if err != nil {
			return nil, err
		}
	}
	facts.InputTokens = billed
	for _, spec := range []struct{ wire, key string }{
		{wire: "output_tokens", key: "output_tokens"},
		{wire: "completion_tokens", key: "output_tokens"},
		{wire: "total_tokens", key: "total_tokens"},
	} {
		if facts.Unbilled != nil {
			if _, exists := facts.Unbilled[spec.key]; exists {
				continue
			}
		}
		n, ok, err := tokenCount(usage, spec.wire)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if facts.Unbilled == nil {
			facts.Unbilled = map[string]int64{}
		}
		facts.Unbilled[spec.key] = n
	}
	return facts, nil
}

func decodeCloudflareClefAnswers(result *composite.DecisionResponse, questions []composite.DecisionQuestion, root gjson.Result) error {
	if !root.IsObject() {
		return fmt.Errorf("evaluation decode response: body is not a JSON object")
	}
	if err := checkCloudflareClefEnvelope(root); err != nil {
		return err
	}
	answers := root.Get("result.answers")
	if !answers.IsObject() {
		return fmt.Errorf("evaluation decode response: result.answers must be an object keyed by question name")
	}
	for _, question := range questions {
		answer := answers.Get(gjsonKey(question.Name))
		if !answer.Exists() {
			result.Answers[question.Name] = v4.DecisionModelAnswer{Type: v4.DecisionModelAnswerTypeRefusal}
			continue
		}
		decodeSystemOneAnswer(result, question, answer)
	}
	return nil
}

type cloudflareClefResponseEnvelope struct {
	Result   json.RawMessage `json:"result"`
	Success  bool            `json:"success"`
	Errors   []any           `json:"errors"`
	Messages []any           `json:"messages"`
}

func encodeCloudflareClefResponse(model string, usage Usage, questions []composite.DecisionQuestion, result *composite.DecisionResponse) ([]byte, error) {
	inner, err := encodeSystemOneResponse(model, usage, questions, result)
	if err != nil {
		return nil, err
	}
	return json.Marshal(cloudflareClefResponseEnvelope{
		Result:   json.RawMessage(inner),
		Success:  true,
		Errors:   []any{},
		Messages: []any{},
	})
}
