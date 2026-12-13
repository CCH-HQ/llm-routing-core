// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

var evaluationContentKeys = []string{"questions", "state"}

type evaluationOption struct {
	Value       any    `json:"value"`
	Label       string `json:"label,omitempty"`
	Description string `json:"description,omitempty"`
}

type evaluationQuestionInput struct {
	Choices []evaluationOption `json:"choices,omitempty"`
	Levels  []evaluationOption `json:"levels,omitempty"`
	True    string             `json:"true,omitempty"`
	False   string             `json:"false,omitempty"`
}

type evaluationProbability struct {
	Value       any     `json:"value"`
	Label       string  `json:"label,omitempty"`
	Probability float64 `json:"probability"`
}

func encodeJSON(v any) json.RawMessage {
	encoded, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return encoded
}

func finiteNumber(v gjson.Result) (float64, bool) {
	if v.Type != gjson.Number || math.IsInf(v.Num, 0) || math.IsNaN(v.Num) {
		return 0, false
	}
	return v.Num, true
}

func scalarOf(v gjson.Result) any {
	switch v.Type {
	case gjson.String:
		return v.Str
	case gjson.True, gjson.False:
		return v.Type == gjson.True
	case gjson.Number:
		if n, ok := finiteNumber(v); ok {
			return n
		}
	}
	return nil
}

func looseText(v gjson.Result) string {
	switch {
	case v.Type == gjson.String:
		return v.Str
	case v.IsObject() || v.IsArray():
		return v.Get("@ugly").Raw
	case !present(v):
		return ""
	default:
		return v.Raw
	}
}

func setNumber(meta map[string]any, key string, v gjson.Result) {
	if n, ok := finiteNumber(v); ok {
		meta[key] = n
	}
}

func setChoice(block *Block, choice gjson.Result) {
	switch choice.Type {
	case gjson.String:
		block.Meta["choice"], block.Text = choice.Str, choice.Str
	case gjson.True, gjson.False:
		block.Meta["choice"], block.Text = choice.Type == gjson.True, choice.Raw
	}
}

func evaluationRequest(root gjson.Result, base string) []Block {
	var out []Block
	input := root.Get("input")
	switch {
	case input.Type == gjson.String:
		out = append(out, Block{Type: BlockUserInput, Role: "user", Text: input.Str, Path: at(base, "input")})
	case input.IsObject():
		out = append(out, interactionsContent(input, "user", at(base, "input"))...)
	}
	each(input, func(i int, item gjson.Result) {
		if !item.Get("content").Exists() && interactionsContentBlock(item.Get("type").String()) {
			out = append(out, interactionsContent(item, "user", at(base, "input", i))...)
			return
		}
		out = append(out, responsesStandardItem(item, "message", "user", at(base, "input", i))...)
	})
	if state := root.Get("state"); present(state) {

		block := Block{Type: BlockUserInput, Role: "user", Text: state.Str, Path: at(base, "state")}
		if state.Type != gjson.String {
			block.Text = strings.TrimSpace(state.Get("@pretty").Raw)
			block.Meta = map[string]any{"format": "json"}
		}
		out = append(out, block)
	}
	questions := root.Get("questions")
	switch {
	case questions.IsArray():
		each(questions, func(i int, q gjson.Result) {
			out = append(out, decisionQuestion(q, i, at(base, "questions", i)))
		})
	case questions.IsObject():
		questions.ForEach(func(name, q gjson.Result) bool {
			out = append(out, systemOneQuestion(name.String(), q, at(base, "questions", name.String())))
			return true
		})
	}
	return out
}

func decisionQuestion(q gjson.Result, index int, path string) Block {
	if !q.IsObject() {
		return Block{Type: BlockUnknown, Role: "user", Output: previewRaw(q), Meta: map[string]any{"index": index}, Path: path}
	}
	typ := q.Get("type").String()
	var input evaluationQuestionInput
	switch typ {
	case "choice":
		each(q.Get("choices"), func(_ int, choice gjson.Result) {
			input.Choices = append(input.Choices, evaluationOption{Value: scalarOf(choice.Get("value")), Description: choice.Get("description").String()})
		})
	case "score":
		each(q.Get("levels"), func(i int, level gjson.Result) {
			input.Levels = append(input.Levels, evaluationOption{Value: i, Label: level.Get("label").String(), Description: level.Get("description").String()})
		})
	}
	return questionBlock(q.Get("name").String(), q.Get("instructions").String(), input, map[string]any{"questionType": typ, "index": index}, path)
}

func systemOneQuestion(name string, q gjson.Result, path string) Block {
	if !q.IsObject() {
		return Block{Type: BlockUnknown, Role: "user", Name: name, Output: previewRaw(q), Path: path}
	}
	typ := q.Get("type").String()
	criteria := q.Get("criteria")
	var input evaluationQuestionInput
	switch {
	case typ == "noul" && criteria.IsObject():
		criteria.ForEach(func(key, text gjson.Result) bool {
			switch key.String() {
			case "true", "true_description":
				input.True = looseText(text)
			case "false", "false_description":
				input.False = looseText(text)
			}
			return true
		})
	case typ == "choice" && criteria.IsObject():
		criteria.ForEach(func(option, text gjson.Result) bool {
			input.Choices = append(input.Choices, evaluationOption{Value: option.String(), Description: looseText(text)})
			return true
		})
	case typ == "score":
		each(criteria, func(i int, text gjson.Result) {
			input.Levels = append(input.Levels, evaluationOption{Value: i, Description: looseText(text)})
		})
	}
	return questionBlock(name, instructionsText(q.Get("instructions")), input, map[string]any{"questionType": typ}, path)
}

func instructionsText(v gjson.Result) string {
	if v.IsObject() && v.Get("type").Str == "text" {
		return v.Get("text").String()
	}
	if blocks := v.Array(); v.IsArray() && len(blocks) > 0 && blocks[0].Get("type").Str == "text" {
		var b strings.Builder
		for _, block := range blocks {
			b.WriteString(block.Get("text").String())
		}
		return b.String()
	}
	return looseText(v)
}

func questionBlock(name, instructions string, input evaluationQuestionInput, meta map[string]any, path string) Block {
	block := Block{Type: BlockEvaluationQuestion, Role: "user", Name: name, Text: instructions, Meta: meta, Path: path}
	if len(input.Choices) > 0 || len(input.Levels) > 0 || input.True != "" || input.False != "" {
		block.Input = encodeJSON(input)
	}
	return block
}

func evaluationResponse(root, request gjson.Result, base string) []Block {
	var out []Block
	answers := root.Get("answers")
	answersBase := base
	if !answers.Exists() {
		if wrapped := root.Get("result.answers"); wrapped.IsObject() {
			answers = wrapped
			answersBase = at(base, "result")
		}
	}
	switch {
	case answers.IsArray():
		questions := request.Get("questions")
		each(answers, func(i int, answer gjson.Result) {
			name := answer.Get("name").Str
			if name == "" && questions.IsArray() {
				name = questions.Get(strconv.Itoa(i) + ".name").Str
			}
			out = append(out, decisionAnswer(answer, name, i, at(answersBase, "answers", i)))
		})
	case answers.IsObject():
		answers.ForEach(func(name, answer gjson.Result) bool {
			out = append(out, systemOneAnswer(name.String(), answer, at(answersBase, "answers", name.String())))
			return true
		})
	}

	if feedback := root.Get("prompt_feedback"); feedback.Get("block_reason").Str != "" {
		out = append(out, Block{
			Type: BlockRefusal, Role: "assistant", Text: feedback.Get("block_reason_message").String(),
			Meta: map[string]any{"blockReason": feedback.Get("block_reason").Str}, Path: at(base, "prompt_feedback"),
		})
	}
	return out
}

func decisionAnswer(answer gjson.Result, name string, index int, path string) Block {
	typ := answer.Get("type").String()
	block := Block{Type: BlockEvaluationAnswer, Role: "assistant", Name: name, Meta: map[string]any{"answerType": typ, "index": index}, Path: path}
	switch typ {
	case "predicate":
		setNumber(block.Meta, "probability", answer.Get("probability"))
	case "choice":
		setChoice(&block, answer.Get("choice"))
		setNumber(block.Meta, "confidence", answer.Get("confidence"))
		block.Output = decisionDistribution(answer.Get("probabilities"))
	case "score":
		setNumber(block.Meta, "score", answer.Get("score"))
		setNumber(block.Meta, "confidence", answer.Get("confidence"))
		block.Output = decisionDistribution(answer.Get("probabilities"))
	case "refusal":
		block.Meta["refusal"] = true
	default:
		return Block{Type: BlockUnknown, Role: "assistant", Name: name, Output: previewRaw(answer), Meta: map[string]any{"itemType": typ, "index": index}, Path: path}
	}
	return block
}

func decisionDistribution(probabilities gjson.Result) json.RawMessage {
	var items []evaluationProbability
	each(probabilities, func(_ int, item gjson.Result) {
		probability, ok := finiteNumber(item.Get("probability"))
		if !ok {
			return
		}
		items = append(items, evaluationProbability{Value: scalarOf(item.Get("value")), Label: item.Get("label").String(), Probability: probability})
	})
	if len(items) == 0 {
		return nil
	}
	return encodeJSON(items)
}

func systemOneAnswer(name string, answer gjson.Result, path string) Block {
	typ := answer.Get("type").String()
	block := Block{Type: BlockEvaluationAnswer, Role: "assistant", Name: name, Meta: map[string]any{"answerType": typ}, Path: path}
	switch typ {
	case "noul":
		setNumber(block.Meta, "probability", answer.Get("noul"))
		setNumber(block.Meta, "confidence", answer.Get("confidence"))
	case "choice":
		setChoice(&block, answer.Get("choice"))
		setNumber(block.Meta, "confidence", answer.Get("confidence"))
		block.Output = systemOneDistribution(answer.Get("probabilities"), gjson.Result{}, false)
	case "score":
		setNumber(block.Meta, "score", answer.Get("score"))
		setNumber(block.Meta, "confidence", answer.Get("confidence"))
		block.Output = systemOneDistribution(answer.Get("probabilities"), answer.Get("legend"), true)
	default:
		return Block{Type: BlockUnknown, Role: "assistant", Name: name, Output: previewRaw(answer), Meta: map[string]any{"itemType": typ}, Path: path}
	}
	return block
}

func systemOneDistribution(probabilities, legend gjson.Result, levels bool) json.RawMessage {
	if !probabilities.IsObject() {
		return nil
	}
	labels := map[string]string{}
	if legend.IsObject() {
		legend.ForEach(func(key, text gjson.Result) bool {
			labels[key.String()] = looseText(text)
			return true
		})
	}
	var items []evaluationProbability
	probabilities.ForEach(func(key, value gjson.Result) bool {
		probability, ok := finiteNumber(value)
		if !ok {
			return true
		}
		item := evaluationProbability{Value: key.String(), Label: labels[key.String()], Probability: probability}
		if levels {
			if level, err := strconv.Atoi(key.String()); err == nil {
				item.Value = level
			}
		}
		items = append(items, item)
		return true
	})
	if len(items) == 0 {
		return nil
	}
	return encodeJSON(items)
}

func evaluationUsage(root gjson.Result) *Usage {
	u := root.Get("usage")
	if !u.IsObject() {
		u = root.Get("result.usage")
	}
	if !u.IsObject() {
		return nil
	}
	inputTokens := u.Get("input_tokens").Int()
	if !u.Get("input_tokens").Exists() && u.Get("prompt_tokens").Exists() {
		inputTokens = u.Get("prompt_tokens").Int()
	}
	outputTokens := u.Get("output_tokens").Int()
	if !u.Get("output_tokens").Exists() && u.Get("completion_tokens").Exists() {
		outputTokens = u.Get("completion_tokens").Int()
	}
	usage := &Usage{
		InputTokens:      inputTokens,
		OutputTokens:     outputTokens,
		TotalTokens:      u.Get("total_tokens").Int(),
		ReasoningTokens:  u.Get("output_tokens_details.reasoning_tokens").Int(),
		CacheReadTokens:  u.Get("input_tokens_details.cached_tokens").Int(),
		CacheWriteTokens: u.Get("input_tokens_details.cache_write_tokens").Int(),
	}
	if !u.Get("total_tokens").Exists() {
		usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	}
	return usage
}
