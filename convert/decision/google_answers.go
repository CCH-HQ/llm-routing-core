// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package decision

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

func decodeGoogleAnswers(result *composite.DecisionResponse, questions []composite.DecisionQuestion, root gjson.Result) error {
	answers := root.Get("answers")
	blocked := root.Get("prompt_feedback.block_reason").Str != ""
	if !answers.IsObject() && (!blocked || (answers.Exists() && answers.Type != gjson.Null)) {
		return fmt.Errorf("evaluation decode response: answers must be an object keyed by question key")
	}
	keys := googleQuestionKeys(questions)
	for i, question := range questions {
		answer := answers.Get(gjsonKey(keys[i]))
		if blocked || !answer.Exists() {
			result.Answers[question.Name] = v4.DecisionModelAnswer{Type: v4.DecisionModelAnswerTypeRefusal}
			continue
		}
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
			if p, ok := out.Probabilities[choice]; ok && len(out.Probabilities) > 1 {
				n := float64(len(out.Probabilities))
				SetConfidence(result, question.Name, (p-1/n)/(1-1/n))
			}
		case "score":
			out.Type = v4.DecisionModelAnswerTypeScore
			out.Score = number(answer.Get("score"))
			out.Probabilities = objectProbabilities(answer.Get("probabilities"))
			if confidence, ok := levelSpreadConfidence(question, out.Probabilities); ok {
				SetConfidence(result, question.Name, confidence)
			}
		default:
			out.Type = v4.DecisionModelAnswerTypeRefusal
		}
		result.Answers[question.Name] = out
	}
	return nil
}

func levelSpreadConfidence(question composite.DecisionQuestion, probabilities map[string]float64) (float64, bool) {
	levels, err := question.Levels()
	n := len(levels)
	if err != nil || n < 2 || len(probabilities) == 0 {
		return 0, false
	}
	p := make([]float64, n)
	for key, value := range probabilities {
		index, err := strconv.Atoi(key)
		if err != nil || index < 0 || index >= n {
			return 0, false
		}
		p[index] = value
	}
	m := 0
	for i := range p {
		if p[i] > p[m] {
			m = i
		}
	}
	spread, uniform := 0.0, 0.0
	for i := range p {
		spread += p[i] * math.Abs(float64(i-m))
		uniform += math.Abs(float64(i) - float64(n-1)/2)
	}
	uniform /= float64(n)
	return math.Max(0, 1-spread/uniform), true
}

type googleResponseWire struct {
	Answers        *orderedObject  `json:"answers"`
	Usage          googleUsageWire `json:"usage"`
	PromptFeedback *orderedObject  `json:"prompt_feedback,omitempty"`
}

type googleUsageWire struct {
	TotalInputTokens  int64 `json:"total_input_tokens"`
	TotalOutputTokens int64 `json:"total_output_tokens"`
	TotalTokens       int64 `json:"total_tokens"`
}

func missingGoogleMember(question, member string) error {
	return fmt.Errorf("encode evaluation response: the answer to question %q has no %s, which a Gemini Decisions answer requires", question, member)
}

func encodeGoogleResponse(usage Usage, questions []composite.DecisionQuestion, result *composite.DecisionResponse) ([]byte, error) {
	out := googleResponseWire{Answers: &orderedObject{}}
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
			if answer.Probability == nil {
				return nil, missingGoogleMember(question.Name, "probability")
			}
			wire.set("type", "noul")
			wire.set("noul", *answer.Probability)
			wire.set("confidence", math.Max(*answer.Probability, 1-*answer.Probability))
		case v4.DecisionModelQuestionTypeChoice:
			options, err := question.Options()
			if err != nil {
				return nil, err
			}
			wire.set("type", "choice")
			wire.set("choice", deref(answer.Choice))
			probabilities := &orderedObject{}
			for _, option := range options {
				if p, ok := answer.Probabilities[option.Value]; ok {
					probabilities.set(option.Value, p)
				}
			}
			wire.set("probabilities", probabilities)
			p, ok := answer.Probabilities[deref(answer.Choice)]
			if !ok {
				return nil, missingGoogleMember(question.Name, "probability of the chosen option")
			}
			wire.set("confidence", p)
		case v4.DecisionModelQuestionTypeScore:
			levels, err := question.Levels()
			if err != nil {
				return nil, err
			}
			wire.set("type", "score")
			wire.set("score", answer.Score)
			legend := &orderedObject{}
			probabilities := &orderedObject{}
			highest, found := 0.0, false
			for index, level := range levels {
				text, err := levelLegend(level)
				if err != nil {
					return nil, err
				}
				legend.set(strconv.Itoa(index), text)
				if p, ok := answer.Probabilities[strconv.Itoa(index)]; ok {
					probabilities.set(strconv.Itoa(index), p)
					highest, found = math.Max(highest, p), true
				}
			}
			if !found || answer.Score == nil {
				return nil, missingGoogleMember(question.Name, "score or level probabilities")
			}
			wire.set("legend", legend)
			wire.set("probabilities", probabilities)
			wire.set("confidence", highest)
		default:
			return nil, fmt.Errorf("encode evaluation response: question %q has unknown type %q", question.Name, question.Type)
		}
		out.Answers.set(question.Name, wire)
	}
	if len(out.Answers.keys) == 0 && len(questions) > 0 {
		out.PromptFeedback = &orderedObject{}
		out.PromptFeedback.set("block_reason", "other")
		out.PromptFeedback.set("block_reason_message", "The upstream model declined to answer every question.")
	}
	out.Usage.TotalInputTokens = usage.InputTokens
	out.Usage.TotalOutputTokens = usage.Unbilled["output_tokens"] + usage.OutputTokens
	out.Usage.TotalTokens = out.Usage.TotalInputTokens + out.Usage.TotalOutputTokens
	return json.Marshal(out)
}
