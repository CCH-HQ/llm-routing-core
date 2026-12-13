// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package decision

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type orderedObject struct {
	keys   []string
	values []any
}

func (o *orderedObject) set(key string, value any) {
	o.keys = append(o.keys, key)
	o.values = append(o.values, value)
}

// MarshalJSON handles marshal JSON.
func (o *orderedObject) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteByte('{')
	for i, key := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		name, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(o.values[i])
		if err != nil {
			return nil, err
		}
		b.Write(name)
		b.WriteByte(':')
		b.Write(value)
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("decision: marshal %T: %v", v, err))
	}
	return b
}

// NewDecisionResponse constructs and initializes a decision response.
func NewDecisionResponse() *composite.DecisionResponse {
	return &composite.DecisionResponse{DecisionModelResult: v4.DecisionModelResult{
		Answers:  map[string]v4.DecisionModelAnswer{},
		Warnings: []v4.SharedWarning{},
	}}
}

// SetConfidence handles set confidence.
func SetConfidence(result *composite.DecisionResponse, name string, confidence float64) {
	if result.Ext == nil {
		result.Ext = &composite.ResponseExt{}
	}
	if result.Ext.DecisionResultFacts == nil {
		result.Ext.DecisionResultFacts = &ext.DecisionResultFacts{}
	}
	if result.Ext.DecisionResultFacts.Confidence == nil {
		result.Ext.DecisionResultFacts.Confidence = map[string]float64{}
	}
	result.Ext.DecisionResultFacts.Confidence[name] = confidence
}

func confidenceOf(result *composite.DecisionResponse, name string) *float64 {
	if result.Ext == nil || result.Ext.DecisionResultFacts == nil {
		return nil
	}
	c, ok := result.Ext.DecisionResultFacts.Confidence[name]
	if !ok {
		return nil
	}
	return &c
}

// DecodeAnswers decodes answers from wire format.
func DecodeAnswers(format string, body []byte, req *composite.DecisionRequest) (*composite.DecisionResponse, error) {
	if err := structure.CheckUTF8("response body", body); err != nil {
		return nil, fmt.Errorf("evaluation decode response: %w", err)
	}
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("evaluation decode response: body is not valid JSON")
	}
	questions, err := req.OrderedQuestions()
	if err != nil {
		return nil, err
	}
	answers := gjson.GetBytes(body, "answers")
	result := NewDecisionResponse()
	switch format {
	case FormatDecisions:
		if !answers.IsArray() {
			return nil, fmt.Errorf("evaluation decode response: answers must be an array")
		}
		wire := answers.Array()
		for i, question := range questions {
			if i >= len(wire) {
				result.Answers[question.Name] = v4.DecisionModelAnswer{Type: v4.DecisionModelAnswerTypeRefusal}
				continue
			}
			decodeDecisionsAnswer(result, question, wire[i])
		}
	case FormatSystemOne:
		if !answers.IsObject() {
			return nil, fmt.Errorf("evaluation decode response: answers must be an object keyed by question name")
		}
		for _, question := range questions {
			answer := answers.Get(gjsonKey(question.Name))
			if !answer.Exists() {

				result.Answers[question.Name] = v4.DecisionModelAnswer{Type: v4.DecisionModelAnswerTypeRefusal}
				continue
			}
			decodeSystemOneAnswer(result, question, answer)
		}
	case FormatGoogle:
		if err := decodeGoogleAnswers(result, questions, gjson.ParseBytes(body)); err != nil {
			return nil, err
		}
	case FormatCloudflareClef:
		if err := decodeCloudflareClefAnswers(result, questions, gjson.ParseBytes(body)); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("evaluation decode response: unknown format %q", format)
	}
	for _, question := range questions {
		if err := checkAnswer(result, question); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func checkAnswer(result *composite.DecisionResponse, question composite.DecisionQuestion) error {
	answer := result.Answers[question.Name]
	if answer.Type == v4.DecisionModelAnswerTypeRefusal {
		return nil
	}
	values := []*float64{answer.Probability, answer.Score, confidenceOf(result, question.Name)}
	for _, p := range answer.Probabilities {
		values = append(values, &p)
	}
	for _, v := range values {
		if v != nil && (math.IsNaN(*v) || math.IsInf(*v, 0)) {
			return fmt.Errorf("evaluation decode response: question %q has a value that is not a finite number", question.Name)
		}
	}
	if question.Type != v4.DecisionModelQuestionTypeScore {
		return nil
	}
	levels, err := question.Levels()
	if err != nil {
		return err
	}
	for key := range answer.Probabilities {
		index, err := strconv.Atoi(key)
		if err != nil || index < 0 || index >= len(levels) || strconv.Itoa(index) != key {
			return fmt.Errorf("evaluation decode response: question %q has probabilities for levels it does not have", question.Name)
		}
	}
	return nil
}

func gjsonKey(name string) string {
	replacer := strings.NewReplacer(`\`, `\\`, ".", `\.`, "*", `\*`, "?", `\?`, "|", `\|`, "#", `\#`, "@", `\@`)
	return replacer.Replace(name)
}

func decodeDecisionsAnswer(result *composite.DecisionResponse, question composite.DecisionQuestion, answer gjson.Result) {
	out := v4.DecisionModelAnswer{}
	switch answer.Get("type").Str {
	case "predicate":
		out.Type = v4.DecisionModelAnswerTypeBoolean
		out.Probability = number(answer.Get("probability"))
	case "choice":
		out.Type = v4.DecisionModelAnswerTypeChoice
		choice := choiceValueText(answer.Get("choice"))
		out.Choice = &choice
		out.Probabilities = probabilities(answer.Get("probabilities"), func(p gjson.Result) string { return choiceValueText(p.Get("value")) })
	case "score":
		out.Type = v4.DecisionModelAnswerTypeScore
		out.Score = number(answer.Get("score"))
		out.Probabilities = probabilities(answer.Get("probabilities"), func(p gjson.Result) string { return strconv.FormatInt(p.Get("value").Int(), 10) })
	default:
		out.Type = v4.DecisionModelAnswerTypeRefusal
	}
	if c := number(answer.Get("confidence")); c != nil {
		SetConfidence(result, question.Name, *c)
	}
	result.Answers[question.Name] = out
}

func probabilities(items gjson.Result, key func(gjson.Result) string) map[string]float64 {
	if !items.IsArray() || len(items.Array()) == 0 {
		return nil
	}
	out := map[string]float64{}
	for _, p := range items.Array() {
		out[key(p)] = p.Get("probability").Num
	}
	return out
}

func decodeSystemOneAnswer(result *composite.DecisionResponse, question composite.DecisionQuestion, answer gjson.Result) {
	out := v4.DecisionModelAnswer{}
	switch answer.Get("type").Str {
	case "noul":
		out.Type = v4.DecisionModelAnswerTypeBoolean
		out.Probability = number(answer.Get("noul"))
	case "choice":
		out.Type = v4.DecisionModelAnswerTypeChoice
		choice := answer.Get("choice").Str
		out.Choice = &choice
		out.Probabilities = objectProbabilities(answer.Get("probabilities"))
	case "score":
		out.Type = v4.DecisionModelAnswerTypeScore
		out.Score = number(answer.Get("score"))
		out.Probabilities = objectProbabilities(answer.Get("probabilities"))
	default:
		out.Type = v4.DecisionModelAnswerTypeRefusal
	}
	if c := number(answer.Get("confidence")); c != nil {
		SetConfidence(result, question.Name, *c)
	}
	result.Answers[question.Name] = out
}

func objectProbabilities(items gjson.Result) map[string]float64 {
	if !items.IsObject() {
		return nil
	}
	out := map[string]float64{}
	items.ForEach(func(key, value gjson.Result) bool {
		out[key.Str] = value.Num
		return true
	})
	if len(out) == 0 {
		return nil
	}
	return out
}

func number(v gjson.Result) *float64 {
	if v.Type != gjson.Number {
		return nil
	}
	n := v.Num
	return &n
}

type Usage struct {
	InputTokens  int64
	OutputTokens int64
	Unbilled     map[string]int64
}

type ResponseInput struct {
	Body    []byte
	Format  string
	Model   string
	Request *composite.DecisionRequest
	Result  *composite.DecisionResponse
	Usage   Usage
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(target string, in ResponseInput) ([]byte, error) {
	if in.Format == target {
		if len(in.Body) == 0 {
			return nil, fmt.Errorf("encode evaluation response: response has no evaluation body")
		}
		return in.Body, nil
	}
	if in.Request == nil {
		return nil, fmt.Errorf("encode evaluation response: converting %s to %s needs the request questions", in.Format, target)
	}
	answers := in.Result
	if answers == nil {
		if in.Format == FormatProjected {
			return nil, fmt.Errorf("encode evaluation response: the converted evaluation has no answers")
		}
		decoded, err := DecodeAnswers(in.Format, in.Body, in.Request)
		if err != nil {
			return nil, err
		}
		answers = decoded
	}
	questions, err := in.Request.OrderedQuestions()
	if err != nil {
		return nil, err
	}
	if len(answers.Answers) != len(questions) {
		return nil, fmt.Errorf("encode evaluation response: %d answers for %d questions", len(answers.Answers), len(questions))
	}
	switch target {
	case FormatDecisions:
		return encodeDecisionsResponse(in.Model, in.Usage, questions, answers)
	case FormatSystemOne:
		return encodeSystemOneResponse(in.Model, in.Usage, questions, answers)
	case FormatGoogle:
		return encodeGoogleResponse(in.Usage, questions, answers)
	case FormatCloudflareClef:
		return encodeCloudflareClefResponse(in.Model, in.Usage, questions, answers)
	}
	return nil, fmt.Errorf("encode evaluation response: unknown format %q", target)
}

type decisionsResponseWire struct {
	Model   string           `json:"model"`
	Answers []*orderedObject `json:"answers"`
	Usage   decisionsUsage   `json:"usage"`
}

type decisionsUsage struct {
	InputTokens        int64 `json:"input_tokens"`
	InputTokensDetails struct {
		CachedTokens     int64 `json:"cached_tokens"`
		CacheWriteTokens int64 `json:"cache_write_tokens"`
	} `json:"input_tokens_details"`
	OutputTokens        int64 `json:"output_tokens"`
	OutputTokensDetails struct {
		ReasoningTokens int64 `json:"reasoning_tokens"`
	} `json:"output_tokens_details"`
	TotalTokens int64 `json:"total_tokens"`
}

func encodeDecisionsResponse(model string, usage Usage, questions []composite.DecisionQuestion, result *composite.DecisionResponse) ([]byte, error) {
	out := decisionsResponseWire{Model: model, Answers: make([]*orderedObject, 0, len(questions))}
	for _, question := range questions {
		answer, ok := result.Answers[question.Name]
		if !ok {
			return nil, fmt.Errorf("encode evaluation response: question %q has no answer", question.Name)
		}
		wire := &orderedObject{}
		var name any
		if question.Facts.Named {
			name = question.Name
		}
		switch {
		case answer.Type == v4.DecisionModelAnswerTypeRefusal:
			wire.set("type", "refusal")
			wire.set("name", name)
		case question.Type == v4.DecisionModelQuestionTypeBoolean:
			wire.set("type", "predicate")
			wire.set("name", name)
			wire.set("probability", answer.Probability)
		case question.Type == v4.DecisionModelQuestionTypeChoice:
			options, err := question.Options()
			if err != nil {
				return nil, err
			}
			wire.set("type", "choice")
			wire.set("name", name)
			wire.set("choice", decisionsChoiceValue(question, deref(answer.Choice)))
			probabilities := make([]*orderedObject, 0, len(answer.Probabilities))
			for _, option := range options {
				p, ok := answer.Probabilities[option.Value]
				if !ok {
					continue
				}
				item := &orderedObject{}
				item.set("value", decisionsChoiceValue(question, option.Value))
				item.set("probability", p)
				probabilities = append(probabilities, item)
			}
			wire.set("probabilities", probabilities)
			wire.set("confidence", confidenceOf(result, question.Name))
		case question.Type == v4.DecisionModelQuestionTypeScore:
			levels, err := question.Levels()
			if err != nil {
				return nil, err
			}
			wire.set("type", "score")
			wire.set("name", name)
			wire.set("score", answer.Score)
			probabilities := make([]*orderedObject, 0, len(answer.Probabilities))
			for index, level := range levels {
				p, ok := answer.Probabilities[strconv.Itoa(index)]
				if !ok {
					continue
				}
				item := &orderedObject{}
				item.set("value", index)
				item.set("label", level.Label)
				item.set("probability", p)
				probabilities = append(probabilities, item)
			}
			if len(probabilities) != len(answer.Probabilities) {
				return nil, fmt.Errorf("encode evaluation response: question %q has probabilities for levels it does not have", question.Name)
			}
			wire.set("probabilities", probabilities)
			wire.set("confidence", confidenceOf(result, question.Name))
		default:
			return nil, fmt.Errorf("encode evaluation response: question %q has unknown type %q", question.Name, question.Type)
		}
		out.Answers = append(out.Answers, wire)
	}
	out.Usage.InputTokens = usage.InputTokens
	out.Usage.OutputTokens = usage.Unbilled["output_tokens"] + usage.OutputTokens
	out.Usage.InputTokensDetails.CachedTokens = usage.Unbilled["input_tokens_details.cached_tokens"]
	out.Usage.InputTokensDetails.CacheWriteTokens = usage.Unbilled["input_tokens_details.cache_write_tokens"]
	out.Usage.OutputTokensDetails.ReasoningTokens = usage.Unbilled["output_tokens_details.reasoning_tokens"]
	out.Usage.TotalTokens = out.Usage.InputTokens + out.Usage.OutputTokens
	return json.Marshal(out)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func decisionsChoiceValue(question composite.DecisionQuestion, value string) any {
	if question.BooleanValue(value) {
		return value == "true"
	}
	return value
}

type systemOneResponseWire struct {
	Model   string         `json:"model"`
	Answers *orderedObject `json:"answers"`
	Usage   struct {
		InputTokens  int64 `json:"input_tokens"`
		OutputTokens int64 `json:"output_tokens"`
	} `json:"usage"`
}

func encodeSystemOneResponse(model string, usage Usage, questions []composite.DecisionQuestion, result *composite.DecisionResponse) ([]byte, error) {
	out := systemOneResponseWire{Model: model, Answers: &orderedObject{}}
	for _, question := range questions {
		answer, ok := result.Answers[question.Name]
		if !ok {
			return nil, fmt.Errorf("encode evaluation response: question %q has no answer", question.Name)
		}
		if answer.Type == v4.DecisionModelAnswerTypeRefusal {
			continue
		}
		wire := &orderedObject{}
		switch question.Type {
		case v4.DecisionModelQuestionTypeBoolean:
			wire.set("type", "noul")
			wire.set("noul", answer.Probability)
		case v4.DecisionModelQuestionTypeChoice:
			options, err := question.Options()
			if err != nil {
				return nil, err
			}
			wire.set("type", "choice")
			wire.set("choice", deref(answer.Choice))
			wire.set("confidence", confidenceOf(result, question.Name))
			probabilities := &orderedObject{}
			for _, option := range options {
				if p, ok := answer.Probabilities[option.Value]; ok {
					probabilities.set(option.Value, p)
				}
			}
			wire.set("probabilities", probabilities)
		case v4.DecisionModelQuestionTypeScore:
			levels, err := question.Levels()
			if err != nil {
				return nil, err
			}
			wire.set("type", "score")
			wire.set("score", answer.Score)
			wire.set("confidence", confidenceOf(result, question.Name))
			legend := &orderedObject{}
			probabilities := &orderedObject{}
			for index, level := range levels {
				text, err := levelLegend(level)
				if err != nil {
					return nil, err
				}
				legend.set(strconv.Itoa(index), text)
				if p, ok := answer.Probabilities[strconv.Itoa(index)]; ok {
					probabilities.set(strconv.Itoa(index), p)
				}
			}
			wire.set("legend", legend)
			wire.set("probabilities", probabilities)
		default:
			return nil, fmt.Errorf("encode evaluation response: question %q has unknown type %q", question.Name, question.Type)
		}
		out.Answers.set(question.Name, wire)
	}
	out.Usage.InputTokens = usage.InputTokens
	out.Usage.OutputTokens = usage.Unbilled["output_tokens"] + usage.OutputTokens
	return json.Marshal(out)
}

func levelLegend(level composite.DecisionLevel) (string, error) {
	description, err := composite.DecisionInputText(level.Description)
	if err != nil {
		return "", err
	}
	if description != "" {
		return description, nil
	}
	return level.Label, nil
}
